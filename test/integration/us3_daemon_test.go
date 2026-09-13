package integration

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/cli"
	"github.com/hugoltsp/go-sync/internal/errorlog"
)

// TestUS3_FailedTransfer_WritesErrorLogEntry covers Acceptance Scenario
// 6: a transfer failure (forced here via a genuinely read-only remote
// directory — a real permission error, not a mock) is recorded in the
// dedicated error record with a timestamp, path, and error type; that
// record is itself never synced (FR-020) and never queues its own sync
// cycle (FR-021).
func TestUS3_FailedTransfer_WritesErrorLogEntry(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root: permission checks used to force this failure don't apply")
	}

	fx := newUS1DaemonFixture(t, nil)
	if err := os.Chmod(fx.RemoteDir, 0o500); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(fx.RemoteDir, 0o700) })

	localPath := filepath.Join(fx.LocalDir, "a.txt")
	if err := os.WriteFile(localPath, []byte("content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	// RunOnce, not Run: a single deterministic pass is enough to force
	// and observe the failure without racing a background watch loop.
	_ = fx.Daemon.RunOnce(context.Background())

	rec, ok := fx.Daemon.Index.Get("a.txt")
	if !ok {
		t.Fatal("FileRecord for a.txt not found after a failed sync")
	}
	if rec.SyncStatus == "synced" {
		t.Fatal("a.txt must not be marked synced when every attempt failed")
	}

	errorLogPath := filepath.Join(fx.LocalDir, ".syncgo-errors.log")
	entries, err := errorlog.ReadAll(errorLogPath)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one error log entry after a forced failure")
	}
	entry := entries[len(entries)-1]
	if entry.FilePath != "a.txt" {
		t.Errorf("entry.FilePath = %q, want a.txt", entry.FilePath)
	}
	if entry.ErrorType == "" {
		t.Error("entry.ErrorType is empty, want a classified error type")
	}
	if entry.Timestamp.IsZero() {
		t.Error("entry.Timestamp is zero")
	}

	// FR-020: the error log itself must never be synced, even once the
	// remote directory is writable again.
	if err := os.Chmod(fx.RemoteDir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	_ = fx.Daemon.RunOnce(context.Background())
	if _, err := os.Stat(filepath.Join(fx.RemoteDir, ".syncgo-errors.log")); !os.IsNotExist(err) {
		t.Error("the error log file was synced to the remote side")
	}

	// FR-021: the error log is tracked in the index at all only if
	// something else added it — writing to it must not have queued
	// itself as a pending file to sync.
	if _, tracked := fx.Daemon.Index.Get(".syncgo-errors.log"); tracked {
		t.Error("the error log's own write was tracked as a file needing sync")
	}
}

func TestErrorLog_RotatesPastMaxSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "errors.log")
	log := errorlog.New(path, 1) // 1MB — the smallest unit New accepts

	// Each entry's Detail is padded to ~100KB, so a dozen of them cross
	// the 1MB threshold well within the test's time budget.
	bigDetail := strings.Repeat("x", 100*1024)
	for i := 0; i < 12; i++ {
		if err := log.Append(errorlog.Entry{Timestamp: time.Now(), FilePath: "f.txt", ErrorType: "io_error", Detail: bigDetail}); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
	}

	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("expected a rotated %s.1 file to exist: %v", path, err)
	}
}

func TestUS3_NoPlaintextSecretsInStatusOrConfig(t *testing.T) {
	configPath, localDir, _ := writeUS2Config(t)
	_ = localDir

	root := cli.NewRootCommand()
	root.SetArgs([]string{"config", "set", "remote.auth_token", "super-secret-token-value", "--config", configPath})
	root.SetOut(&bytes.Buffer{})
	if err := root.Execute(); err != nil {
		t.Fatalf("config set error = %v", err)
	}

	showRoot := cli.NewRootCommand()
	showRoot.SetArgs([]string{"config", "show", "--config", configPath})
	var out bytes.Buffer
	showRoot.SetOut(&out)
	if err := showRoot.Execute(); err != nil {
		t.Fatalf("config show error = %v", err)
	}
	if strings.Contains(out.String(), "super-secret-token-value") {
		t.Errorf("config show printed the secret token in plaintext: %s", out.String())
	}
}
