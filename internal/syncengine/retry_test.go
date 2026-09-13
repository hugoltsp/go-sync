package syncengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport"
)

func fastTestPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 3, BaseBackoff: 5 * time.Millisecond, MaxBackoff: 20 * time.Millisecond}
}

func TestTransferWithRetry_ChecksumMismatch_RetriesThenMarksFailed(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, &corruptingTransport{Transport: client}, nil)

	err := tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy())
	if err == nil {
		t.Fatal("TransferWithRetry() should fail when every attempt corrupts the content")
	}
	if !errors.Is(err, transport.ErrChecksumMismatch) {
		t.Errorf("error = %v, want wrapping ErrChecksumMismatch", err)
	}

	rec, ok := idx.Get("a.txt")
	if !ok {
		t.Fatal("FileRecord not found")
	}
	if rec.SyncStatus != index.StatusFailed {
		t.Errorf("SyncStatus = %q, want failed (FR-011: never marked synced after exhausting retries)", rec.SyncStatus)
	}
	if rec.LastErrorType != "checksum_mismatch" {
		t.Errorf("LastErrorType = %q, want checksum_mismatch", rec.LastErrorType)
	}
	if rec.AttemptCount != 3 {
		t.Errorf("AttemptCount = %d, want 3 (policy.MaxAttempts)", rec.AttemptCount)
	}
}

// TestTransferWithRetry_FailureLogIncludesDuration proves the final
// "transfer failed after all retries" log line carries a duration,
// exactly as a successful completion does (FR-009; contracts/transfer-
// log-events.md).
func TestTransferWithRetry_FailureLogIncludesDuration(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	var buf bytes.Buffer
	logger, err := logging.New(&buf, "debug")
	if err != nil {
		t.Fatalf("logging.New() error = %v", err)
	}
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, &corruptingTransport{Transport: client}, logger)

	if err := tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy()); err == nil {
		t.Fatal("TransferWithRetry() should fail when every attempt corrupts the content")
	}

	out := buf.String()
	if !strings.Contains(out, `"msg":"transfer failed after all retries"`) {
		t.Fatalf("expected a transfer failed log line, got: %s", out)
	}
	if !strings.Contains(out, `"duration_ms":`) {
		t.Errorf("transfer failed log line missing duration_ms, got: %s", out)
	}
}

func TestTransferWithRetry_SucceedsOnLaterAttempt(t *testing.T) {
	// A transport that fails the first attempt (corrupting) and succeeds
	// afterward — proves a file recovers from a transient failure
	// without being marked failed.
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	flaky := &flakyOnceTransport{Transport: client}
	tr := NewTransferer(localDir, idx, flaky, nil)

	if err := tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy()); err != nil {
		t.Fatalf("TransferWithRetry() error = %v", err)
	}

	rec, ok := idx.Get("a.txt")
	if !ok || rec.SyncStatus != index.StatusSynced {
		t.Errorf("expected the file to end up synced after recovering, got %+v", rec)
	}
}

func TestTransferWithRetry_ConnectionError_ReconnectsBeforeRetrying(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, remoteDir := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	dropOnce := &dropConnectionOnceTransport{Transport: client}
	tr := NewTransferer(localDir, idx, dropOnce, nil)

	if err := tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy()); err != nil {
		t.Fatalf("TransferWithRetry() error = %v", err)
	}
	if !dropOnce.reconnected {
		t.Error("expected a Connect() call after the simulated connection drop")
	}

	got, err := os.ReadFile(filepath.Join(remoteDir, "a.txt"))
	if err != nil {
		t.Fatalf("reading remote file: %v", err)
	}
	if string(got) != "original" {
		t.Errorf("remote content = %q, want %q", got, "original")
	}
}

// TestTransferWithRetry_SkipsWhenPathAlreadyInFlight proves a second
// attempt to transfer a path that's already mid-transfer is rejected
// immediately, without invoking SendFile a second time, rather than
// racing the first attempt (FR-003; data-model.md's InFlightTransfer
// guard).
func TestTransferWithRetry_SkipsWhenPathAlreadyInFlight(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	delaying := &delayingTransport{Transport: client, entered: make(chan struct{}, 1), release: make(chan struct{})}
	tr := NewTransferer(localDir, idx, delaying, nil)

	firstErr := make(chan error, 1)
	go func() {
		firstErr <- tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy())
	}()

	select {
	case <-delaying.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first transfer to become in-flight")
	}

	secondErr := tr.TransferWithRetry(context.Background(), "a.txt", fastTestPolicy())
	if !errors.Is(secondErr, ErrAlreadyInFlight) {
		t.Errorf("second TransferWithRetry() error = %v, want ErrAlreadyInFlight", secondErr)
	}
	if got := atomic.LoadInt32(&delaying.calls); got != 1 {
		t.Errorf("SendFile call count = %d after the skipped second attempt, want 1 (no second send)", got)
	}

	close(delaying.release)
	if err := <-firstErr; err != nil {
		t.Errorf("first TransferWithRetry() error = %v, want nil", err)
	}

	rec, ok := idx.Get("a.txt")
	if !ok || rec.SyncStatus != index.StatusSynced {
		t.Errorf("expected the file to end up synced after the first transfer completes, got %+v", rec)
	}
}

// delayingTransport blocks SendFile after entering it, until the test
// closes release — used to deterministically make a transfer observably
// "in flight" without relying on a fixed sleep.
type delayingTransport struct {
	transport.Transport
	entered chan struct{}
	release chan struct{}
	calls   int32
}

func (d *delayingTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	atomic.AddInt32(&d.calls, 1)
	select {
	case d.entered <- struct{}{}:
	default:
	}
	<-d.release
	return d.Transport.SendFile(ctx, localPath, remotePath, off)
}

// flakyOnceTransport corrupts exactly the first SendFile, then behaves
// normally.
type flakyOnceTransport struct {
	transport.Transport
	failed bool
}

func (f *flakyOnceTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	if !f.failed {
		f.failed = true
		tmp, err := os.CreateTemp("", "flaky-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		tmp.WriteString("corrupted")
		tmp.Close()
		return f.Transport.SendFile(ctx, tmp.Name(), remotePath, off)
	}
	return f.Transport.SendFile(ctx, localPath, remotePath, off)
}

// dropConnectionOnceTransport simulates a connection that drops on the
// first SendFile call and must be reconnected before the next attempt
// succeeds (FR-012).
type dropConnectionOnceTransport struct {
	transport.Transport
	failed      bool
	reconnected bool
}

func (d *dropConnectionOnceTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	if !d.failed {
		d.failed = true
		return fmt.Errorf("%w: simulated drop", transport.ErrConnection)
	}
	return d.Transport.SendFile(ctx, localPath, remotePath, off)
}

func (d *dropConnectionOnceTransport) Connect(ctx context.Context) error {
	d.reconnected = true
	return d.Transport.Connect(ctx)
}
