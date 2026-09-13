package syncengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/index"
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
