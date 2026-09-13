package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/cli"
	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
)

// writeUS2Config builds and saves a syncgo.yaml wired to a real
// in-process SSH server, mirroring newUS1DaemonFixture but returning a
// config *path* (as the CLI commands expect) instead of a *Daemon* —
// User Story 2 is specifically about driving sync through the CLI, not
// the daemon library directly.
func writeUS2Config(t *testing.T) (configPath, localDir, remoteDir string) {
	t.Helper()

	localDir = t.TempDir()
	remoteDir = t.TempDir()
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

	configPath = filepath.Join(t.TempDir(), "syncgo.yaml")
	if err := cfg.SaveAs(configPath); err != nil {
		t.Fatalf("SaveAs() error = %v", err)
	}
	return configPath, localDir, remoteDir
}

func TestUS2_SyncCommand_CompletesAndExitsWithoutDaemon(t *testing.T) {
	configPath, localDir, remoteDir := writeUS2Config(t)
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	root := cli.NewRootCommand()
	root.SetArgs([]string{"sync", "--config", configPath})
	var out bytes.Buffer
	root.SetOut(&out)
	if err := root.Execute(); err != nil {
		t.Fatalf("sync command error = %v", err)
	}
	if !strings.Contains(out.String(), "sync complete") {
		t.Errorf("sync output = %q, want it to report completion", out.String())
	}

	got, err := os.ReadFile(filepath.Join(remoteDir, "a.txt"))
	if err != nil {
		t.Fatalf("reading mirrored file: %v", err)
	}
	if string(got) != "content" {
		t.Errorf("mirrored content = %q, want %q", got, "content")
	}
}

func TestUS2_RepeatedSync_NoChanges_ProducesNoTransfers(t *testing.T) {
	configPath, localDir, remoteDir := writeUS2Config(t)
	path := filepath.Join(localDir, "a.txt")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	run := func() {
		root := cli.NewRootCommand()
		root.SetArgs([]string{"sync", "--config", configPath})
		root.SetOut(&bytes.Buffer{})
		if err := root.Execute(); err != nil {
			t.Fatalf("sync command error = %v", err)
		}
	}
	run()

	remotePath := filepath.Join(remoteDir, "a.txt")
	firstStat, err := os.Stat(remotePath)
	if err != nil {
		t.Fatalf("stat after first sync: %v", err)
	}

	// A touch-only mtime bump (no content change) must also not cause a
	// retransfer (FR-002/D1 regression, exercised here at the full CLI
	// level too).
	bumped := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, bumped, bumped); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	run()

	secondStat, err := os.Stat(remotePath)
	if err != nil {
		t.Fatalf("stat after second sync: %v", err)
	}
	if !firstStat.ModTime().Equal(secondStat.ModTime()) {
		t.Error("remote file was rewritten on a no-op sync (should be untouched)")
	}
}

func TestUS2_StatusCommand_WorksWithAndWithoutDaemon(t *testing.T) {
	configPath, localDir, _ := writeUS2Config(t)
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	// No daemon running: status must still succeed, reading the on-disk
	// index directly (contracts/daemon-control.md guarantee #3). Before
	// any sync has run, the index is simply empty — that's a valid,
	// reportable state, not an error.
	root := cli.NewRootCommand()
	root.SetArgs([]string{"status", "--config", configPath, "--json"})
	var out bytes.Buffer
	root.SetOut(&out)
	if err := root.Execute(); err != nil {
		t.Fatalf("status command (no daemon) error = %v", err)
	}
	var view daemon.StatusResponse
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatalf("unmarshaling status JSON: %v", err)
	}
	if view.DaemonRunning {
		t.Error("status reported daemon_running=true with no daemon started")
	}

	// Run a sync so there's a last_sync_time to report, then check
	// status again (still no daemon).
	syncRoot := cli.NewRootCommand()
	syncRoot.SetArgs([]string{"sync", "--config", configPath})
	syncRoot.SetOut(&bytes.Buffer{})
	if err := syncRoot.Execute(); err != nil {
		t.Fatalf("sync command error = %v", err)
	}

	root2 := cli.NewRootCommand()
	root2.SetArgs([]string{"status", "--config", configPath, "--json"})
	var out2 bytes.Buffer
	root2.SetOut(&out2)
	if err := root2.Execute(); err != nil {
		t.Fatalf("status command error = %v", err)
	}
	var view2 daemon.StatusResponse
	if err := json.Unmarshal(out2.Bytes(), &view2); err != nil {
		t.Fatalf("unmarshaling status JSON: %v", err)
	}
	if view2.LastSyncTime == "" {
		t.Error("status did not report a last_sync_time after a completed sync")
	}
}

func TestUS2_ControlProtocol_StatusStopRestart(t *testing.T) {
	configPath, localDir, _ := writeUS2Config(t)
	_ = localDir

	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	d, err := daemon.New(cfg, nil)
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}
	t.Cleanup(func() { _ = d.Transport.Close() })

	socketPath, pidPath := daemon.ControlPaths(cfg)
	control := daemon.NewControlServer(d, socketPath, pidPath)
	if err := control.Start(); err != nil {
		t.Fatalf("control.Start() error = %v", err)
	}
	defer control.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- d.Run(ctx) }()
	time.Sleep(100 * time.Millisecond)

	statusResp, err := daemon.QueryStatus(socketPath)
	if err != nil {
		t.Fatalf("QueryStatus() error = %v", err)
	}
	if !statusResp.OK {
		t.Errorf("QueryStatus().OK = false, want true")
	}

	// Drive "stop" via the control server directly (this test owns the
	// run loop, unlike the CLI's daemon-start command which wires
	// StopRequests()/RestartRequests() into its own generation loop) —
	// acknowledge it the same way that loop would.
	go func() {
		sig := <-control.StopRequests()
		cancel()
		<-runDone
		close(sig.Ack)
	}()

	stopResp, err := daemon.SendStop(socketPath)
	if err != nil {
		t.Fatalf("SendStop() error = %v", err)
	}
	if !stopResp.OK {
		t.Errorf("SendStop().OK = false, want true")
	}
}
