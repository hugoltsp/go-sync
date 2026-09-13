package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
)

// newLoggingDaemonFixture is newUS1DaemonFixture's single-daemon SSH
// setup with one difference: an injectable, capturable logger, instead of
// logging.Default() (which writes to os.Stderr) — needed so this file's
// tests can assert on the actual JSON log lines a real daemon produces
// end-to-end (spec.md User Story 2; SC-003).
func newLoggingDaemonFixture(t *testing.T, logger *slog.Logger) daemonFixture {
	t.Helper()

	localDir := t.TempDir()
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

	host, port := splitHostPort(t, server.Addr)
	knownHostsPath := writeKnownHosts(t, keyDir, server.Addr, server.HostPublicKey)

	cfg := config.Default()
	cfg.Directory = localDir
	cfg.Mode = config.DirectionBidirectional
	cfg.Trigger = config.TriggerManual
	cfg.Transport = config.TransportSSH
	cfg.Remote = config.Remote{
		Host:            host,
		Port:            port,
		RemoteDirectory: remoteDir,
		User:            "syncgo-test",
		IdentityFile:    keyPath,
		KnownHosts:      knownHostsPath,
	}

	d, err := daemon.New(cfg, logger)
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}
	t.Cleanup(func() { _ = d.Transport.Close() })

	return daemonFixture{Daemon: d, LocalDir: localDir, RemoteDir: remoteDir}
}

// transferLogEvent is the subset of contracts/transfer-log-events.md's
// fields these tests need to assert on.
type transferLogEvent struct {
	Msg        string `json:"msg"`
	Path       string `json:"path"`
	Direction  string `json:"direction"`
	DurationMs *int64 `json:"duration_ms"`
}

// TestUS5_TransferLogs_StartedAndCompletionForEveryFile proves a real
// daemon → Transferer stack produces exactly one "transfer started" line
// and one terminal (verified) line per transferred file, and that the
// terminal line always carries duration_ms — end to end, not just at the
// syncengine unit level (spec.md SC-003; contracts/transfer-log-
// events.md).
//
// This test deliberately does not try to force a real multi-second
// transfer to also prove a "transfer progress" line fires: that would
// need either gigabytes of synthetic data or a rate-limited transport
// this package has no way to inject into a real daemon.Daemon (the
// production 2-second tick interval is an unexported var, only reachable
// from within internal/syncengine). That specific timing property is
// already proven deterministically at the unit level by
// TestTransferFile_SlowTransfer_EmitsProgressLogs in
// internal/syncengine/transfer_test.go, which controls the tick interval
// directly (tasks.md T019/T020's noted mechanism gap).
func TestUS5_TransferLogs_StartedAndCompletionForEveryFile(t *testing.T) {
	var buf bytes.Buffer
	logger, err := logging.New(&buf, "debug")
	if err != nil {
		t.Fatalf("logging.New() error = %v", err)
	}
	fx := newLoggingDaemonFixture(t, logger)

	if err := os.WriteFile(filepath.Join(fx.LocalDir, "small.txt"), []byte("small file content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(fx.LocalDir, "larger.bin"), largeDeterministicContent(4*1024*1024), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	started := map[string]int{}
	terminal := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var ev transferLogEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("unmarshaling log line %q: %v", line, err)
		}
		switch ev.Msg {
		case "transfer started":
			started[ev.Path]++
			if ev.Direction != "send" {
				t.Errorf("transfer started for %s has direction = %q, want send", ev.Path, ev.Direction)
			}
		case "transfer verified":
			terminal[ev.Path]++
			if ev.DurationMs == nil {
				t.Errorf("transfer verified for %s missing duration_ms", ev.Path)
			}
		case "transfer failed after all retries":
			terminal[ev.Path]++
			t.Errorf("unexpected transfer failure for %s", ev.Path)
		}
	}

	for _, path := range []string{"small.txt", "larger.bin"} {
		if started[path] != 1 {
			t.Errorf("transfer started count for %s = %d, want 1", path, started[path])
		}
		if terminal[path] != 1 {
			t.Errorf("terminal event count for %s = %d, want 1", path, terminal[path])
		}
	}
}

// TestUS5_TransferLogs_FastTransferEmitsNoProgressLines proves the
// no-flooding guarantee (FR-008) holds end to end: a transfer that
// completes well within one tick interval never produces a "transfer
// progress" line.
func TestUS5_TransferLogs_FastTransferEmitsNoProgressLines(t *testing.T) {
	var buf bytes.Buffer
	logger, err := logging.New(&buf, "debug")
	if err != nil {
		t.Fatalf("logging.New() error = %v", err)
	}
	fx := newLoggingDaemonFixture(t, logger)

	if err := os.WriteFile(filepath.Join(fx.LocalDir, "small.txt"), []byte("tiny"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	if strings.Contains(buf.String(), `"msg":"transfer progress"`) {
		t.Errorf("expected zero transfer progress lines for a fast transfer, got: %s", buf.String())
	}
}
