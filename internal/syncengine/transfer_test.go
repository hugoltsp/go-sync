package syncengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport"
	sshtransport "github.com/hugoltsp/go-sync/internal/transport/ssh"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
)

func splitAddr(addr string) (string, int, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

func acceptAnyKey(want ssh.PublicKey) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if string(key.Marshal()) != string(want.Marshal()) {
			return fmt.Errorf("host key mismatch")
		}
		return nil
	}
}

// rootedTransport prefixes every remote path with root — mirroring
// test/integration's helper, kept local here to avoid a test-only
// cross-package dependency for a two-line wrapper.
type rootedTransport struct {
	inner transport.Transport
	root  string
}

func (r *rootedTransport) Connect(ctx context.Context) error { return r.inner.Connect(ctx) }
func (r *rootedTransport) Close() error                      { return r.inner.Close() }
func (r *rootedTransport) IsConnected() bool                 { return r.inner.IsConnected() }
func (r *rootedTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	return r.inner.SendFile(ctx, localPath, filepath.Join(r.root, remotePath), off)
}
func (r *rootedTransport) ReceiveFile(ctx context.Context, remotePath, localTempPath string, off int64) error {
	return r.inner.ReceiveFile(ctx, filepath.Join(r.root, remotePath), localTempPath, off)
}
func (r *rootedTransport) RemoteFileSize(ctx context.Context, remotePath string) (int64, bool, error) {
	return r.inner.RemoteFileSize(ctx, filepath.Join(r.root, remotePath))
}
func (r *rootedTransport) RemoteModTime(ctx context.Context, remotePath string) (time.Time, bool, error) {
	return r.inner.RemoteModTime(ctx, filepath.Join(r.root, remotePath))
}
func (r *rootedTransport) Delete(ctx context.Context, remotePath string) error {
	return r.inner.Delete(ctx, filepath.Join(r.root, remotePath))
}
func (r *rootedTransport) Rename(ctx context.Context, oldPath, newPath string) error {
	return r.inner.Rename(ctx, filepath.Join(r.root, oldPath), filepath.Join(r.root, newPath))
}

func newConnectedSSHFixture(t *testing.T) (transport.Transport, string) {
	t.Helper()
	remoteDir := t.TempDir()
	keyDir := t.TempDir()

	keyPath, clientPub, err := sshtest.NewClientKeyFile(keyDir)
	if err != nil {
		t.Fatalf("NewClientKeyFile() error = %v", err)
	}
	server, cleanup, err := sshtest.Start(clientPub)
	if err != nil {
		t.Fatalf("sshtest.Start() error = %v", err)
	}
	t.Cleanup(cleanup)

	host, port, err := splitAddr(server.Addr)
	if err != nil {
		t.Fatalf("splitAddr() error = %v", err)
	}

	client := sshtransport.New(sshtransport.Config{
		Host:            host,
		Port:            port,
		User:            "syncgo-test",
		PrivateKeyPath:  keyPath,
		HostKeyCallback: acceptAnyKey(server.HostPublicKey),
	})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return &rootedTransport{inner: client, root: remoteDir}, remoteDir
}

func TestTransferFile_VerifiesAndMarksSynced(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("hello, world"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, remoteDir := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	if err := tr.TransferFile(context.Background(), "a.txt"); err != nil {
		t.Fatalf("TransferFile() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(remoteDir, "a.txt"))
	if err != nil {
		t.Fatalf("reading remote file: %v", err)
	}
	if string(got) != "hello, world" {
		t.Errorf("remote content = %q, want %q", got, "hello, world")
	}

	rec, ok := idx.Get("a.txt")
	if !ok {
		t.Fatal("FileRecord not found after transfer")
	}
	if rec.SyncStatus != index.StatusSynced {
		t.Errorf("SyncStatus = %q, want synced", rec.SyncStatus)
	}
	if rec.IntegrityChecksum == "" {
		t.Error("IntegrityChecksum was not set after a verified transfer")
	}

	if _, err := os.Stat(filepath.Join(remoteDir, "a.txt.part")); !os.IsNotExist(err) {
		t.Error("temp .part file should not remain after a successful transfer")
	}
}

// TestTransferFile_EmitsStartedAndVerifiedLogs proves a normal (fast)
// transfer produces exactly one "transfer started" line and one "transfer
// verified" line — with the fields contracts/transfer-log-events.md
// documents, including a duration on the completion event (FR-007,
// FR-009) — and, since it completes well within one progress-tick
// interval, zero "transfer progress" lines (FR-008's no-flooding rule).
func TestTransferFile_EmitsStartedAndVerifiedLogs(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("hello, world"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	var buf bytes.Buffer
	logger, err := logging.New(&buf, "debug")
	if err != nil {
		t.Fatalf("logging.New() error = %v", err)
	}
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, logger)

	if err := tr.TransferFile(context.Background(), "a.txt"); err != nil {
		t.Fatalf("TransferFile() error = %v", err)
	}

	out := buf.String()
	startedCount := strings.Count(out, `"msg":"transfer started"`)
	if startedCount != 1 {
		t.Errorf("transfer started lines = %d, want 1; log: %s", startedCount, out)
	}
	verifiedCount := strings.Count(out, `"msg":"transfer verified"`)
	if verifiedCount != 1 {
		t.Errorf("transfer verified lines = %d, want 1; log: %s", verifiedCount, out)
	}
	if strings.Count(out, `"msg":"transfer progress"`) != 0 {
		t.Errorf("expected zero transfer progress lines for a fast transfer, log: %s", out)
	}
	for _, want := range []string{
		`"path":"a.txt"`,
		`"direction":"send"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log output missing %s, got: %s", want, out)
		}
	}
	if !strings.Contains(out, `"duration_ms":`) {
		t.Errorf("transfer verified line missing duration_ms, got: %s", out)
	}
}

// TestTransferFile_SlowTransfer_EmitsProgressLogs proves a transfer that
// takes longer than one progress-tick interval produces at least one
// "transfer progress" line while it's running (FR-008).
func TestTransferFile_SlowTransfer_EmitsProgressLogs(t *testing.T) {
	originalInterval := transferProgressTickInterval
	transferProgressTickInterval = 20 * time.Millisecond
	defer func() { transferProgressTickInterval = originalInterval }()

	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("slow content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	var buf bytes.Buffer
	logger, err := logging.New(&buf, "debug")
	if err != nil {
		t.Fatalf("logging.New() error = %v", err)
	}
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	delaying := &delayingTransport{Transport: client, entered: make(chan struct{}, 1), release: make(chan struct{})}
	tr := NewTransferer(localDir, idx, delaying, logger)

	done := make(chan error, 1)
	go func() { done <- tr.TransferFile(context.Background(), "a.txt") }()

	select {
	case <-delaying.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the transfer to enter SendFile")
	}
	time.Sleep(80 * time.Millisecond) // let a handful of ticks fire
	close(delaying.release)

	if err := <-done; err != nil {
		t.Fatalf("TransferFile() error = %v", err)
	}

	if strings.Count(buf.String(), `"msg":"transfer progress"`) == 0 {
		t.Errorf("expected at least one transfer progress line for a slow transfer, log: %s", buf.String())
	}
}

func TestTransferFile_ChecksumMismatch_NeverMarksSynced(t *testing.T) {
	// Simulate a corrupted-in-transit scenario by writing different
	// content into the "remote" location after SendFile but before this
	// test's assertions — instead, more directly, we exercise the real
	// mismatch path by having the destination already contain different
	// content at the .part path is not representative; instead we assert
	// the mismatch branch via a fake failing transport wrapper.
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("original"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client, _ := newConnectedSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, &corruptingTransport{Transport: client}, nil)

	err := tr.TransferFile(context.Background(), "a.txt")
	if err == nil {
		t.Fatal("TransferFile() should fail on checksum mismatch")
	}
	if !errors.Is(err, transport.ErrChecksumMismatch) {
		t.Errorf("error = %v, want wrapping ErrChecksumMismatch", err)
	}

	rec, ok := idx.Get("a.txt")
	if ok && rec.SyncStatus == index.StatusSynced {
		t.Error("file must never be marked synced after a checksum mismatch")
	}
}

// corruptingTransport wraps a real Transport but corrupts the bytes
// written on SendFile, simulating an in-flight corruption that the
// read-back verification in TransferFile must catch.
type corruptingTransport struct {
	transport.Transport
}

func (c *corruptingTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	tmp, err := os.CreateTemp("", "corrupt-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString("this is definitely not the original content"); err != nil {
		return err
	}
	tmp.Close()
	return c.Transport.SendFile(ctx, tmp.Name(), remotePath, off)
}
