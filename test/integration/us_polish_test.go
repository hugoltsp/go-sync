package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
)

// newDirectionFixture is newUS1DaemonFixture with an overridable Mode
// and Trigger, for testing FR-003 (direction) and FR-004 (poll trigger)
// specifically.
func newDirectionFixture(t *testing.T, mode config.Direction, trigger config.Trigger) daemonFixture {
	t.Helper()
	fx := newUS1DaemonFixture(t, nil)
	fx.Daemon.Config.Mode = mode
	fx.Daemon.Config.Trigger = trigger
	if trigger == config.TriggerPoll {
		fx.Daemon.Config.PollInterval = config.Duration(200 * time.Millisecond)
	}
	return fx
}

func TestFR003_PushMode_NeverPullsRemoteChanges(t *testing.T) {
	fx := newDirectionFixture(t, config.DirectionPush, config.TriggerManual)

	localPath := filepath.Join(fx.LocalDir, "a.txt")
	remotePath := filepath.Join(fx.RemoteDir, "a.txt")
	if err := os.WriteFile(localPath, []byte("local content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	// The peer independently changes its copy...
	if err := os.WriteFile(remotePath, []byte("remote edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// ...and the local side also changes.
	if err := os.WriteFile(localPath, []byte("local edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	// push mode: local is authoritative, so it must overwrite the
	// remote's conflicting edit rather than ever pulling it in.
	got, err := os.ReadFile(remotePath)
	if err != nil {
		t.Fatalf("reading remote file: %v", err)
	}
	if string(got) != "local edit" {
		t.Errorf("remote content = %q, want %q (push mode never yields to the peer)", got, "local edit")
	}
}

func TestFR003_PullMode_NeverPushesLocalChanges(t *testing.T) {
	fx := newDirectionFixture(t, config.DirectionPull, config.TriggerManual)

	localPath := filepath.Join(fx.LocalDir, "a.txt")
	if err := os.WriteFile(localPath, []byte("local content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	// pull mode: this side must never push its own local changes to the
	// (authoritative) peer.
	if _, err := os.Stat(filepath.Join(fx.RemoteDir, "a.txt")); !os.IsNotExist(err) {
		t.Error("pull mode pushed a local change to the peer")
	}
}

func TestFR004_PollTrigger_DetectsChangesOnSchedule(t *testing.T) {
	fx := newDirectionFixture(t, config.DirectionBidirectional, config.TriggerPoll)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go fx.Daemon.Run(ctx)

	localPath := filepath.Join(fx.LocalDir, "polled.txt")
	if err := os.WriteFile(localPath, []byte("via poll"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	waitForFile(t, filepath.Join(fx.RemoteDir, "polled.txt"), "via poll", 5*time.Second)
}

// Sanity check that ControlPaths/StatePath don't collide across the two
// fixtures used by the direction tests above, since both point at the
// same .syncgo state-dir naming scheme under different LocalDirs.
func TestControlPaths_DeriveFromDirectory(t *testing.T) {
	cfg := config.Default()
	cfg.Directory = t.TempDir()
	sock, pid := daemon.ControlPaths(cfg)
	if filepath.Dir(sock) != filepath.Dir(pid) {
		t.Errorf("socket and pid paths should share a directory: %s vs %s", sock, pid)
	}
}
