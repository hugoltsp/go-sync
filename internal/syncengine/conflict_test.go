package syncengine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/index"
)

// seedSyncedFile transfers relPath once (via TransferFile) so both sides
// start from a known common state, as a real conflict always builds on
// top of some prior successful sync.
func seedSyncedFile(t *testing.T, tr *Transferer, relPath, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tr.Root, relPath), []byte(content), 0o600); err != nil {
		t.Fatalf("seeding local file: %v", err)
	}
	if err := tr.TransferFile(context.Background(), relPath); err != nil {
		t.Fatalf("seed TransferFile() error = %v", err)
	}
}

func TestDetectConflict_BothSidesChanged_ReturnsTrue(t *testing.T) {
	client, remoteDir := newConnectedSSHFixture(t)
	localDir := t.TempDir()
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	seedSyncedFile(t, tr, "a.txt", "original")

	// Local changes...
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("local edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// ...and the peer independently changes too, without going through
	// this side's Transferer at all (simulating the peer's own daemon).
	if err := os.WriteFile(filepath.Join(remoteDir, "a.txt"), []byte("remote edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	conflicted, err := tr.DetectConflict(context.Background(), "a.txt")
	if err != nil {
		t.Fatalf("DetectConflict() error = %v", err)
	}
	if !conflicted {
		t.Error("DetectConflict() = false, want true when both sides diverged")
	}
}

func TestDetectConflict_OnlyRemoteChanged_StillTrue(t *testing.T) {
	// Detection is content-based, not "did I also change locally" —
	// any divergence from the last-synced checksum on the peer's side
	// is what DetectConflict reports; ResolveConflict is what decides
	// what to do about it.
	client, remoteDir := newConnectedSSHFixture(t)
	localDir := t.TempDir()
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	seedSyncedFile(t, tr, "a.txt", "original")
	if err := os.WriteFile(filepath.Join(remoteDir, "a.txt"), []byte("remote edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	conflicted, err := tr.DetectConflict(context.Background(), "a.txt")
	if err != nil {
		t.Fatalf("DetectConflict() error = %v", err)
	}
	if !conflicted {
		t.Error("DetectConflict() = false, want true")
	}
}

func TestResolveConflict_LatestWins_RemoteNewer_PullsRemote(t *testing.T) {
	client, remoteDir := newConnectedSSHFixture(t)
	localDir := t.TempDir()
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	seedSyncedFile(t, tr, "a.txt", "original")

	localPath := filepath.Join(localDir, "a.txt")
	remotePath := filepath.Join(remoteDir, "a.txt")

	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	if err := os.WriteFile(localPath, []byte("local edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	os.Chtimes(localPath, past, past)
	if err := os.WriteFile(remotePath, []byte("remote edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	os.Chtimes(remotePath, future, future)

	result, err := tr.ResolveConflict(context.Background(), "a.txt", config.ConflictLatestWins)
	if err != nil {
		t.Fatalf("ResolveConflict() error = %v", err)
	}
	if result.Outcome != OutcomeKeptRemote {
		t.Errorf("Outcome = %q, want kept_remote", result.Outcome)
	}

	got, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("reading local file: %v", err)
	}
	if string(got) != "remote edit" {
		t.Errorf("local content after resolution = %q, want the newer remote content", got)
	}

	rec, ok := idx.Get("a.txt")
	if !ok || rec.SyncStatus != index.StatusSynced {
		t.Errorf("expected a.txt to be marked synced after pulling the winning version, got %+v", rec)
	}
}

func TestResolveConflict_LatestWins_LocalNewer_KeepsLocal(t *testing.T) {
	client, remoteDir := newConnectedSSHFixture(t)
	localDir := t.TempDir()
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	seedSyncedFile(t, tr, "a.txt", "original")

	localPath := filepath.Join(localDir, "a.txt")
	remotePath := filepath.Join(remoteDir, "a.txt")
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	os.WriteFile(remotePath, []byte("remote edit"), 0o600)
	os.Chtimes(remotePath, past, past)
	os.WriteFile(localPath, []byte("local edit"), 0o600)
	os.Chtimes(localPath, future, future)

	result, err := tr.ResolveConflict(context.Background(), "a.txt", config.ConflictLatestWins)
	if err != nil {
		t.Fatalf("ResolveConflict() error = %v", err)
	}
	if result.Outcome != OutcomeKeptLocal {
		t.Errorf("Outcome = %q, want kept_local", result.Outcome)
	}
	// kept_local means the caller (daemon.apply) still needs to push —
	// ResolveConflict itself doesn't transfer in this case.
	got, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("reading local file: %v", err)
	}
	if string(got) != "local edit" {
		t.Errorf("local content = %q, should be untouched by kept_local", got)
	}
}

func TestResolveConflict_KeepBoth_PreservesBothVersions(t *testing.T) {
	client, remoteDir := newConnectedSSHFixture(t)
	localDir := t.TempDir()
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	tr := NewTransferer(localDir, idx, client, nil)

	seedSyncedFile(t, tr, "a.txt", "original")

	localPath := filepath.Join(localDir, "a.txt")
	remotePath := filepath.Join(remoteDir, "a.txt")
	if err := os.WriteFile(localPath, []byte("local edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(remotePath, []byte("remote edit"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := tr.ResolveConflict(context.Background(), "a.txt", config.ConflictKeepBoth)
	if err != nil {
		t.Fatalf("ResolveConflict() error = %v", err)
	}
	if result.Outcome != OutcomeKeptBoth {
		t.Fatalf("Outcome = %q, want kept_both", result.Outcome)
	}
	if result.NewPath == "" || result.NewPath == "a.txt" {
		t.Fatalf("NewPath = %q, want a distinct suffixed path", result.NewPath)
	}

	// Original path now holds the peer's version.
	got, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("reading original path: %v", err)
	}
	if string(got) != "remote edit" {
		t.Errorf("original path content = %q, want the pulled remote content", got)
	}

	// The local version survives under the new suffixed name, pending
	// its own push to the peer.
	renamedContent, err := os.ReadFile(filepath.Join(localDir, result.NewPath))
	if err != nil {
		t.Fatalf("reading renamed path: %v", err)
	}
	if string(renamedContent) != "local edit" {
		t.Errorf("renamed path content = %q, want the preserved local edit", renamedContent)
	}

	rec, ok := idx.Get(result.NewPath)
	if !ok || rec.SyncStatus != index.StatusPending {
		t.Errorf("expected the renamed path to be pending its own push, got %+v", rec)
	}
}
