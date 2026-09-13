package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
	"golang.org/x/crypto/ssh/knownhosts"
)

// TestConfigFile_InsideSyncedDirectory_NeverSynced is a regression test:
// when syncgo.yaml itself lives inside the directory being synced (a
// common, natural setup — `syncgo init` writes it there by default), it
// must never be transferred. Each side's config is inherently device-
// specific (different remote host/port/credentials); syncing it would
// let one side silently overwrite the other's pairing settings with its
// own, corrupting both.
func TestConfigFile_InsideSyncedDirectory_NeverSynced(t *testing.T) {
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
	knownHostsPath := filepath.Join(keyDir, "known_hosts")
	line := knownhosts.Line([]string{knownhosts.Normalize(server.Addr)}, server.HostPublicKey)
	if err := os.WriteFile(knownHostsPath, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("writing known_hosts: %v", err)
	}
	cfg := config.Default()
	cfg.Directory = localDir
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

	// The config file lives INSIDE the synced directory — exactly what
	// `syncgo init`'s default (--config syncgo.yaml, run from inside the
	// directory being synced) produces.
	configPath := filepath.Join(localDir, "syncgo.yaml")
	if err := cfg.SaveAs(configPath); err != nil {
		t.Fatalf("SaveAs() error = %v", err)
	}

	loaded, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	d, err := daemon.New(loaded, nil)
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}
	t.Cleanup(func() { _ = d.Transport.Close() })

	// Also create an ordinary file, to confirm the daemon is otherwise
	// working and not just failing silently.
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := d.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(remoteDir, "syncgo.yaml")); !os.IsNotExist(err) {
		t.Error("syncgo.yaml was synced to the peer — it must always be excluded")
	}
	if _, err := os.Stat(filepath.Join(remoteDir, "a.txt")); err != nil {
		t.Errorf("the ordinary file a.txt should still have been synced: %v", err)
	}
}
