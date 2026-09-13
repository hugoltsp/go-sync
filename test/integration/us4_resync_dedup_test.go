package integration

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/logging"
)

// freeTCPPort returns an OS-assigned free TCP port on 127.0.0.1, the same
// "listen on :0, read back the port, close" pattern already used by
// sshtest.Start and the daemon's own control-socket fallback
// (internal/daemon/control.go).
func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

// twoPeerFixture is two real, independent syncgo daemons over HTTP(S),
// each with its own embedded server, bidirectionally paired with each
// other — the actual production topology. This matters specifically for
// the duplication/ping-pong bug: a single daemon pushing into a bare
// directory (as most other integration fixtures in this package do)
// cannot reproduce it, because there is no second daemon on the other
// side to independently rediscover and push back a .part artifact.
type twoPeerFixture struct {
	A, B       *daemon.Daemon
	DirA, DirB string
}

func newTwoPeerFixture(t *testing.T, trigger config.Trigger, pollInterval time.Duration) *twoPeerFixture {
	t.Helper()
	dirA := t.TempDir()
	dirB := t.TempDir()
	portA := freeTCPPort(t)
	portB := freeTCPPort(t)

	build := func(dir string, ownPort, peerPort int) *daemon.Daemon {
		cfg := config.Default()
		cfg.Directory = dir
		cfg.Mode = config.DirectionBidirectional
		cfg.Trigger = trigger
		if trigger == config.TriggerPoll {
			cfg.PollInterval = config.Duration(pollInterval)
		}
		cfg.Transport = config.TransportHTTP
		cfg.Remote = config.Remote{
			Host:      "127.0.0.1",
			Port:      peerPort,
			LocalPort: ownPort,
		}
		d, err := daemon.New(cfg, logging.Default())
		if err != nil {
			t.Fatalf("daemon.New() error = %v", err)
		}
		t.Cleanup(func() { _ = d.Transport.Close() })
		return d
	}

	return &twoPeerFixture{
		A:    build(dirA, portA, portB),
		B:    build(dirB, portB, portA),
		DirA: dirA,
		DirB: dirB,
	}
}

// run starts both daemons' continuous loops and gives their embedded
// HTTP(S) servers a moment to bind before the caller starts writing
// files.
func (fx *twoPeerFixture) run(ctx context.Context) {
	go func() { _ = fx.A.Run(ctx) }()
	go func() { _ = fx.B.Run(ctx) }()
	time.Sleep(150 * time.Millisecond)
}

// largeDeterministicContent returns n bytes of repeating, non-trivial
// content — large enough that hashing it (twice: source, then the
// destination read-back verification) and moving it over loopback TLS
// takes measurably longer than a very short poll interval, so several
// poll/watch cycles plausibly elapse while a transfer is still running,
// without paying for a slow rate-limited transport double (not reachable
// from this package — see tasks.md T019).
func largeDeterministicContent(n int) []byte {
	pattern := []byte("syncgo-us4-resync-dedup-integration-fixture-content-block-")
	return bytes.Repeat(pattern, n/len(pattern)+1)[:n]
}

// assertNoPartArtifacts walks dir and fails the test if any file's name
// contains ".part" anywhere in the tree — covers a lone ".part" file and
// a chained ".part.part" duplicate alike (contracts/part-suffix-
// exclusion.md).
func assertNoPartArtifacts(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.Contains(d.Name(), ".part") {
			t.Errorf("found leftover .part-style artifact: %s", path)
		}
		return nil
	})
}

func waitForFileBytes(t *testing.T, path string, want []byte, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		got, err := os.ReadFile(path)
		if err == nil && bytes.Equal(got, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s to match the expected content", path)
}

func testBidirectionalNoDuplication(t *testing.T, trigger config.Trigger) {
	fx := newTwoPeerFixture(t, trigger, 20*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.run(ctx)

	content := largeDeterministicContent(2 * 1024 * 1024)
	localPath := filepath.Join(fx.DirA, "large.bin")
	if err := os.WriteFile(localPath, content, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	remotePath := filepath.Join(fx.DirB, "large.bin")
	waitForFileBytes(t, remotePath, content, 10*time.Second)

	// Give several more poll/watch cycles a chance to run after the file
	// has landed — this is exactly the window in which the pre-fix bug
	// would have kept re-duplicating it.
	time.Sleep(300 * time.Millisecond)

	gotA, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("reading local file: %v", err)
	}
	if !bytes.Equal(gotA, content) {
		t.Error("source file content changed unexpectedly after sync settled")
	}
	gotB, err := os.ReadFile(remotePath)
	if err != nil {
		t.Fatalf("reading synced file: %v", err)
	}
	if !bytes.Equal(gotB, content) {
		t.Error("destination file content does not match source after sync settled")
	}

	assertNoPartArtifacts(t, fx.DirA)
	assertNoPartArtifacts(t, fx.DirB)
}

// TestUS4_BidirectionalSync_NoDuplicateArtifacts_Poll covers spec.md
// User Story 1 (SC-001, SC-002, SC-005) under trigger: poll — a short
// poll interval racing a nontrivial file transfer must still land exactly
// one final copy on each side, with no .part or duplicate-suffix
// artifacts left behind on either device.
func TestUS4_BidirectionalSync_NoDuplicateArtifacts_Poll(t *testing.T) {
	testBidirectionalNoDuplication(t, config.TriggerPoll)
}

// TestUS4_BidirectionalSync_NoDuplicateArtifacts_Watch is the same
// scenario under trigger: watch — the fsnotify call site research.md
// §1/§6.3 identified as one of three places the fix must reach.
func TestUS4_BidirectionalSync_NoDuplicateArtifacts_Watch(t *testing.T) {
	testBidirectionalNoDuplication(t, config.TriggerWatch)
}

// TestUS4_StalePartFile_RemovedOnRunOnce and
// TestUS4_FreshPartFile_SurvivesRunOnce cover quickstart.md §3 (FR-011,
// SC-006): a single daemon (no peer needed for this scenario) self-heals
// orphaned .part artifacts left behind by the pre-fix bug, without
// touching a genuinely fresh one that might be a peer's legitimate
// in-progress write.
func TestUS4_StalePartFile_RemovedOnRunOnce(t *testing.T) {
	fx := newTwoPeerFixture(t, config.TriggerManual, 0)

	stalePath := filepath.Join(fx.DirA, "leftover.bin.part")
	if err := os.WriteFile(stalePath, []byte("orphaned"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	staleTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stalePath, staleTime, staleTime); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	// TriggerManual's Run() performs one initial RunOnce at startup
	// (which is where the cleanup pass lives); both peers must be up
	// first so that initial pass's Transport.Connect() succeeds.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.run(ctx)

	waitForAbsence(t, stalePath, 5*time.Second)
}

func TestUS4_FreshPartFile_SurvivesRunOnce(t *testing.T) {
	fx := newTwoPeerFixture(t, config.TriggerManual, 0)

	freshPath := filepath.Join(fx.DirA, "inflight.bin.part")
	if err := os.WriteFile(freshPath, []byte("still being written"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.run(ctx)
	time.Sleep(300 * time.Millisecond) // give the initial RunOnce time to complete

	if _, err := os.Stat(freshPath); err != nil {
		t.Errorf("fresh .part file should survive RunOnce, stat err = %v", err)
	}
}
