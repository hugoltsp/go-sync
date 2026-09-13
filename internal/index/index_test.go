package index

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoad_MissingFile_ReturnsEmptyIndex(t *testing.T) {
	dir := t.TempDir()
	idx, err := Load(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(idx.All()) != 0 {
		t.Errorf("Load() of missing file should be empty, got %d records", len(idx.All()))
	}
}

func TestSaveAndLoad_RoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	idx := New(path)
	idx.Put(&FileRecord{
		Path:              "a.txt",
		Size:              5,
		ModTime:           time.Now().Truncate(time.Second),
		DetectionHash:     "hash-a",
		IntegrityChecksum: "hash-a",
		SyncStatus:        StatusSynced,
	})
	if err := idx.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	rec, ok := loaded.Get("a.txt")
	if !ok {
		t.Fatal("Get(a.txt) not found after round trip")
	}
	if rec.SyncStatus != StatusSynced {
		t.Errorf("SyncStatus = %q, want synced", rec.SyncStatus)
	}
}

func TestRename_PreservesChecksums(t *testing.T) {
	idx := New(filepath.Join(t.TempDir(), "state.json"))
	idx.Put(&FileRecord{
		Path:              "old.txt",
		DetectionHash:     "h1",
		IntegrityChecksum: "h1",
		SyncStatus:        StatusSynced,
	})

	rec, ok := idx.Rename("old.txt", "new.txt")
	if !ok {
		t.Fatal("Rename() returned ok=false")
	}
	if rec.Path != "new.txt" {
		t.Errorf("renamed record Path = %q, want new.txt", rec.Path)
	}
	if rec.IntegrityChecksum != "h1" {
		t.Errorf("renamed record lost IntegrityChecksum: got %q", rec.IntegrityChecksum)
	}
	if _, ok := idx.Get("old.txt"); ok {
		t.Error("old path still present in index after rename")
	}
}

func TestPendingAndFailed_FilterByStatus(t *testing.T) {
	idx := New(filepath.Join(t.TempDir(), "state.json"))
	idx.Put(&FileRecord{Path: "p.txt", SyncStatus: StatusPending})
	idx.Put(&FileRecord{Path: "f.txt", SyncStatus: StatusFailed})
	idx.Put(&FileRecord{Path: "s.txt", SyncStatus: StatusSynced})

	if got := len(idx.Pending()); got != 1 {
		t.Errorf("Pending() len = %d, want 1", got)
	}
	if got := len(idx.Failed()); got != 1 {
		t.Errorf("Failed() len = %d, want 1", got)
	}
}
