package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
)

// daemonFixture is one syncgo daemon pushing its own local directory's
// changes out to a peer directory served by a real in-process SSH/SFTP
// server (the same server production code talks to, standing in for the
// peer device's already-running sshd — research.md's SSH transport
// decision).
type daemonFixture struct {
	Daemon    *daemon.Daemon
	LocalDir  string
	RemoteDir string
}

func newUS1DaemonFixture(t *testing.T, extraIgnore []string) daemonFixture {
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
	cfg.Trigger = config.TriggerWatch
	cfg.Transport = config.TransportSSH
	cfg.Remote = config.Remote{
		Host:            host,
		Port:            port,
		RemoteDirectory: remoteDir,
		User:            "syncgo-test",
		IdentityFile:    keyPath,
		KnownHosts:      knownHostsPath,
	}
	cfg.Ignore = append(cfg.Ignore, extraIgnore...)

	d, err := daemon.New(cfg, logging.Default())
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}
	t.Cleanup(func() { _ = d.Transport.Close() })

	return daemonFixture{Daemon: d, LocalDir: localDir, RemoteDir: remoteDir}
}

func writeKnownHosts(t *testing.T, dir, addr string, hostKey ssh.PublicKey) string {
	t.Helper()
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, hostKey)

	path := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("writing known_hosts: %v", err)
	}
	return path
}

func waitForFile(t *testing.T, path, wantContent string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		got, err := os.ReadFile(path)
		if err == nil && string(got) == wantContent {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s to contain %q", path, wantContent)
}

func waitForAbsence(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s to be removed", path)
}

func TestUS1_InitialFullMirror(t *testing.T) {
	fx := newUS1DaemonFixture(t, nil)
	if err := os.WriteFile(filepath.Join(fx.LocalDir, "pre-existing.txt"), []byte("already here"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := fx.Daemon.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(fx.RemoteDir, "pre-existing.txt"))
	if err != nil {
		t.Fatalf("reading mirrored file: %v", err)
	}
	if string(got) != "already here" {
		t.Errorf("mirrored content = %q, want %q", got, "already here")
	}
}

func TestUS1_WatchModePropagatesCreateEditDeleteRename(t *testing.T) {
	fx := newUS1DaemonFixture(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go fx.Daemon.Run(ctx)
	time.Sleep(100 * time.Millisecond) // let the watcher attach

	localPath := filepath.Join(fx.LocalDir, "note.txt")
	remotePath := filepath.Join(fx.RemoteDir, "note.txt")

	if err := os.WriteFile(localPath, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	waitForFile(t, remotePath, "hello", 5*time.Second)

	if err := os.WriteFile(localPath, []byte("hello, edited"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	waitForFile(t, remotePath, "hello, edited", 5*time.Second)

	renamedLocal := filepath.Join(fx.LocalDir, "renamed.txt")
	renamedRemote := filepath.Join(fx.RemoteDir, "renamed.txt")
	if err := os.Rename(localPath, renamedLocal); err != nil {
		t.Fatalf("os.Rename() error = %v", err)
	}
	waitForFile(t, renamedRemote, "hello, edited", 5*time.Second)

	if err := os.Remove(renamedLocal); err != nil {
		t.Fatalf("os.Remove() error = %v", err)
	}
	waitForAbsence(t, renamedRemote, 5*time.Second)
}

func TestUS1_IgnoredFilesNeverTransferred(t *testing.T) {
	fx := newUS1DaemonFixture(t, []string{"*.tmp"})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go fx.Daemon.Run(ctx)
	time.Sleep(100 * time.Millisecond)

	if err := os.WriteFile(filepath.Join(fx.LocalDir, "scratch.tmp"), []byte("ignore me"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// A non-ignored file proves the daemon is alive and would have
	// delivered scratch.tmp if it weren't filtered.
	if err := os.WriteFile(filepath.Join(fx.LocalDir, "keep.txt"), []byte("keep me"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	waitForFile(t, filepath.Join(fx.RemoteDir, "keep.txt"), "keep me", 5*time.Second)

	if _, err := os.Stat(filepath.Join(fx.RemoteDir, "scratch.tmp")); !os.IsNotExist(err) {
		t.Error("ignored file scratch.tmp was transferred")
	}
}
