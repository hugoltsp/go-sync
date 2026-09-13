package syncengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/index"
)

func newTestEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	idx := index.New(filepath.Join(dir, ".syncgo-state.json"))
	return New(dir, idx, nil, nil), dir
}

func TestScan_NewFile_MarkedPendingForTransfer(t *testing.T) {
	e, dir := newTestEngine(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	transfers, deletes, renames, err := e.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(transfers) != 1 || transfers[0] != "a.txt" {
		t.Errorf("Scan() transfers = %v, want [a.txt]", transfers)
	}
	if len(deletes) != 0 || len(renames) != 0 {
		t.Errorf("Scan() deletes/renames should be empty, got %v / %v", deletes, renames)
	}
}

func TestScan_TouchWithoutContentChange_NoTransfer(t *testing.T) {
	// Regression test for the FR-002/D1 fix: mtime alone must never
	// trigger a transfer.
	e, dir := newTestEngine(t)
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("first Scan() error = %v", err)
	}
	// Mark it synced, as the transfer layer would after verification.
	rec, _ := e.Index.Get("a.txt")
	rec.SyncStatus = index.StatusSynced
	rec.IntegrityChecksum = rec.DetectionHash
	e.Index.Put(rec)

	bumped := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, bumped, bumped); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	transfers, _, _, err := e.Scan()
	if err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	if len(transfers) != 0 {
		t.Errorf("Scan() after mtime-only touch = %v, want no transfers", transfers)
	}
}

func TestScan_RealContentChange_MarkedPending(t *testing.T) {
	e, dir := newTestEngine(t)
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("first Scan() error = %v", err)
	}
	rec, _ := e.Index.Get("a.txt")
	rec.SyncStatus = index.StatusSynced
	e.Index.Put(rec)

	if err := os.WriteFile(path, []byte("hello, world - changed"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	transfers, _, _, err := e.Scan()
	if err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	if len(transfers) != 1 || transfers[0] != "a.txt" {
		t.Errorf("Scan() after real change = %v, want [a.txt]", transfers)
	}
}

func TestScan_DeletedFile_ReportedAsDelete(t *testing.T) {
	e, dir := newTestEngine(t)
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("first Scan() error = %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	_, deletes, _, err := e.Scan()
	if err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	if len(deletes) != 1 || deletes[0] != "a.txt" {
		t.Errorf("Scan() deletes = %v, want [a.txt]", deletes)
	}
	if _, ok := e.Index.Get("a.txt"); ok {
		t.Error("deleted file should no longer be in the index")
	}
}

func TestScan_Rename_DetectedAsRenameNotDeleteCreate(t *testing.T) {
	e, dir := newTestEngine(t)
	oldPath := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(oldPath, []byte("same content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("first Scan() error = %v", err)
	}
	rec, _ := e.Index.Get("old.txt")
	rec.SyncStatus = index.StatusSynced
	rec.IntegrityChecksum = "integrity-abc"
	e.Index.Put(rec)

	newPath := filepath.Join(dir, "new.txt")
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatalf("os.Rename() error = %v", err)
	}

	transfers, deletes, renames, err := e.Scan()
	if err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	if len(deletes) != 0 {
		t.Errorf("rename should not be reported as a delete, got %v", deletes)
	}
	if len(transfers) != 0 {
		t.Errorf("rename should not require a full content transfer, got %v", transfers)
	}
	if len(renames) != 1 || renames[0] != (RenamePair{OldPath: "old.txt", NewPath: "new.txt"}) {
		t.Errorf("renames = %v, want [{old.txt new.txt}]", renames)
	}

	newRec, ok := e.Index.Get("new.txt")
	if !ok {
		t.Fatal("new.txt should be tracked in the index after rename")
	}
	if newRec.IntegrityChecksum != "integrity-abc" {
		t.Errorf("renamed record lost its IntegrityChecksum: got %q", newRec.IntegrityChecksum)
	}
	if _, ok := e.Index.Get("old.txt"); ok {
		t.Error("old.txt should no longer be tracked after rename")
	}
}

// TestScan_PartSuffixFile_NeverReportedAsTransfer proves a syncgo-owned
// in-flight transfer artifact is never treated as a synchronizable file,
// no matter how many scan cycles elapse while it exists on disk
// (contracts/part-suffix-exclusion.md rule 1; FR-001/FR-002).
func TestScan_PartSuffixFile_NeverReportedAsTransfer(t *testing.T) {
	e, dir := newTestEngine(t)
	partPath := filepath.Join(dir, "name.bin"+PartSuffix)
	if err := os.WriteFile(partPath, []byte("partial content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	for i := 0; i < 3; i++ {
		transfers, _, _, err := e.Scan()
		if err != nil {
			t.Fatalf("Scan() #%d error = %v", i, err)
		}
		if len(transfers) != 0 {
			t.Errorf("Scan() #%d transfers = %v, want none", i, transfers)
		}
		if _, ok := e.Index.Get("name.bin" + PartSuffix); ok {
			t.Errorf("Scan() #%d indexed the .part file, want it never tracked", i)
		}
	}
}

// TestScan_StalePartFile_RemovedFromDisk proves an orphaned .part artifact
// older than the staleness threshold is swept up automatically, without
// requiring manual operator cleanup (FR-011, SC-006).
func TestScan_StalePartFile_RemovedFromDisk(t *testing.T) {
	e, dir := newTestEngine(t)
	partPath := filepath.Join(dir, "leftover.bin"+PartSuffix)
	if err := os.WriteFile(partPath, []byte("orphaned"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	staleTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(partPath, staleTime, staleTime); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Errorf("stale .part file should have been removed, stat err = %v", err)
	}
}

// TestScan_FreshPartFile_NotRemoved proves a recent .part file — which may
// be a peer's legitimate, currently-running transfer — is left alone.
func TestScan_FreshPartFile_NotRemoved(t *testing.T) {
	e, dir := newTestEngine(t)
	partPath := filepath.Join(dir, "inflight.bin"+PartSuffix)
	if err := os.WriteFile(partPath, []byte("still being written"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if _, _, _, err := e.Scan(); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if _, err := os.Stat(partPath); err != nil {
		t.Errorf("fresh .part file should survive Scan(), stat err = %v", err)
	}
}
