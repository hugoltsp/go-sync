// Package integration holds cross-package contract and end-to-end tests
// that exercise real local servers and real filesystems — no mocks
// (constitution Principle IV: Integration Testing).
package integration

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hugoltsp/go-sync/internal/transport"
)

// ContractFixture is what a concrete Transport implementation's test setup
// hands to RunTransportContractSuite: an already-Connected client, and the
// real on-disk directory its server is serving (so the suite can assert
// against actual bytes on disk, not through the Transport itself).
type ContractFixture struct {
	Client    transport.Transport
	RemoteDir string
}

// RunTransportContractSuite runs the same table-driven behavioral contract
// (contracts/transport.md) against any Transport implementation. Both the
// SSH and HTTP(S) transports must pass this identically.
func RunTransportContractSuite(t *testing.T, newFixture func(t *testing.T) ContractFixture) {
	t.Helper()
	ctx := context.Background()

	t.Run("SendFile transfers full content", func(t *testing.T) {
		fx := newFixture(t)
		localPath := writeLocalFile(t, "hello, syncgo")

		if err := fx.Client.SendFile(ctx, localPath, "sent.txt", 0); err != nil {
			t.Fatalf("SendFile() error = %v", err)
		}
		assertRemoteContent(t, fx.RemoteDir, "sent.txt", "hello, syncgo")
	})

	t.Run("SendFile resumes from offset", func(t *testing.T) {
		fx := newFixture(t)
		full := "0123456789ABCDEF"
		firstHalf, secondHalf := full[:8], full[8:]
		_ = secondHalf
		localPath := writeLocalFile(t, full)

		writeRemoteFile(t, fx.RemoteDir, "resumed.txt", firstHalf)
		if err := fx.Client.SendFile(ctx, localPath, "resumed.txt", int64(len(firstHalf))); err != nil {
			t.Fatalf("SendFile() resume error = %v", err)
		}
		assertRemoteContent(t, fx.RemoteDir, "resumed.txt", full)
	})

	t.Run("ReceiveFile transfers full content", func(t *testing.T) {
		fx := newFixture(t)
		writeRemoteFile(t, fx.RemoteDir, "toreceive.txt", "content from peer")
		localPath := filepath.Join(t.TempDir(), "received.txt")

		if err := fx.Client.ReceiveFile(ctx, "toreceive.txt", localPath, 0); err != nil {
			t.Fatalf("ReceiveFile() error = %v", err)
		}
		assertLocalContent(t, localPath, "content from peer")
	})

	t.Run("ReceiveFile resumes from offset", func(t *testing.T) {
		fx := newFixture(t)
		full := "abcdefghijklmnop"
		firstHalf := full[:6]
		writeRemoteFile(t, fx.RemoteDir, "resume_recv.txt", full)

		localPath := filepath.Join(t.TempDir(), "partial.txt")
		if err := os.WriteFile(localPath, []byte(firstHalf), 0o600); err != nil {
			t.Fatalf("seeding partial local file: %v", err)
		}

		if err := fx.Client.ReceiveFile(ctx, "resume_recv.txt", localPath, int64(len(firstHalf))); err != nil {
			t.Fatalf("ReceiveFile() resume error = %v", err)
		}
		assertLocalContent(t, localPath, full)
	})

	t.Run("RemoteFileSize reports existing and missing files", func(t *testing.T) {
		fx := newFixture(t)
		writeRemoteFile(t, fx.RemoteDir, "sized.txt", "12345")

		size, exists, err := fx.Client.RemoteFileSize(ctx, "sized.txt")
		if err != nil {
			t.Fatalf("RemoteFileSize() error = %v", err)
		}
		if !exists || size != 5 {
			t.Errorf("RemoteFileSize() = (%d, %v), want (5, true)", size, exists)
		}

		_, exists, err = fx.Client.RemoteFileSize(ctx, "does-not-exist.txt")
		if err != nil {
			t.Fatalf("RemoteFileSize() for missing file error = %v", err)
		}
		if exists {
			t.Error("RemoteFileSize() reported exists=true for a missing file")
		}
	})

	t.Run("RemoteModTime reports existing and missing files", func(t *testing.T) {
		fx := newFixture(t)
		writeRemoteFile(t, fx.RemoteDir, "timed.txt", "12345")

		modTime, exists, err := fx.Client.RemoteModTime(ctx, "timed.txt")
		if err != nil {
			t.Fatalf("RemoteModTime() error = %v", err)
		}
		if !exists || modTime.IsZero() {
			t.Errorf("RemoteModTime() = (%v, %v), want a non-zero time and exists=true", modTime, exists)
		}

		_, exists, err = fx.Client.RemoteModTime(ctx, "does-not-exist.txt")
		if err != nil {
			t.Fatalf("RemoteModTime() for missing file error = %v", err)
		}
		if exists {
			t.Error("RemoteModTime() reported exists=true for a missing file")
		}
	})

	t.Run("Delete removes the remote file", func(t *testing.T) {
		fx := newFixture(t)
		writeRemoteFile(t, fx.RemoteDir, "todelete.txt", "bye")

		if err := fx.Client.Delete(ctx, "todelete.txt"); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if _, err := os.Stat(filepath.Join(fx.RemoteDir, "todelete.txt")); !os.IsNotExist(err) {
			t.Errorf("file still exists after Delete(), stat err = %v", err)
		}
	})

	t.Run("Rename moves the file without changing content", func(t *testing.T) {
		fx := newFixture(t)
		writeRemoteFile(t, fx.RemoteDir, "old_name.txt", "unchanged content")

		if err := fx.Client.Rename(ctx, "old_name.txt", "new_name.txt"); err != nil {
			t.Fatalf("Rename() error = %v", err)
		}
		if _, err := os.Stat(filepath.Join(fx.RemoteDir, "old_name.txt")); !os.IsNotExist(err) {
			t.Error("old path still exists after Rename()")
		}
		assertRemoteContent(t, fx.RemoteDir, "new_name.txt", "unchanged content")
	})

	t.Run("IsConnected reflects connect/close state", func(t *testing.T) {
		fx := newFixture(t)
		if !fx.Client.IsConnected() {
			t.Error("IsConnected() = false immediately after a successful Connect()")
		}
		if err := fx.Client.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		if fx.Client.IsConnected() {
			t.Error("IsConnected() = true after Close()")
		}
	})

	t.Run("operations after Close report a connection error", func(t *testing.T) {
		fx := newFixture(t)
		if err := fx.Client.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		localPath := writeLocalFile(t, "irrelevant")

		err := fx.Client.SendFile(ctx, localPath, "wont-arrive.txt", 0)
		if err == nil {
			t.Fatal("SendFile() after Close() should fail")
		}
		if !errors.Is(err, transport.ErrConnection) {
			t.Errorf("SendFile() after Close() error = %v, want wrapping ErrConnection", err)
		}
	})
}

func writeLocalFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "local.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing local fixture file: %v", err)
	}
	return path
}

func writeRemoteFile(t *testing.T, remoteDir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(remoteDir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("seeding remote fixture file: %v", err)
	}
}

func assertRemoteContent(t *testing.T, remoteDir, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(remoteDir, name))
	if err != nil {
		t.Fatalf("reading remote file %s: %v", name, err)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Errorf("remote file %s content = %q, want %q", name, got, want)
	}
}

func assertLocalContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading local file %s: %v", path, err)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Errorf("local file %s content = %q, want %q", path, got, want)
	}
}
