// Package index persists the per-file sync state (data-model.md's
// FileRecord) for a paired directory as a single JSON file on disk,
// written atomically (constitution: no database — YAGNI/KISS for the
// target scale of a few thousand files).
package index

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SyncStatus is the lifecycle state of a FileRecord (data-model.md).
type SyncStatus string

const (
	StatusPending SyncStatus = "pending"
	StatusSynced  SyncStatus = "synced"
	StatusFailed  SyncStatus = "failed"
)

// FileRecord is the per-file tracked state within a paired directory.
//
// Size/ModTime are only an invalidation key deciding whether DetectionHash
// needs recomputing — never themselves the change signal (FR-002).
// DetectionHash and IntegrityChecksum are deliberately distinct fields:
// DetectionHash is a cached content hash reused across scans;
// IntegrityChecksum is set only after a successful post-transfer
// verification and is never populated from a cache (constitution
// Principle VI).
type FileRecord struct {
	Path              string     `json:"path"`
	Size              int64      `json:"size"`
	ModTime           time.Time  `json:"mod_time"`
	DetectionHash     string     `json:"detection_hash"`
	IntegrityChecksum string     `json:"integrity_checksum,omitempty"`
	SyncStatus        SyncStatus `json:"sync_status"`
	LastError         string     `json:"last_error,omitempty"`
	LastErrorType     string     `json:"last_error_type,omitempty"`
	AttemptCount      int        `json:"attempt_count"`
}

// Index is the in-memory, disk-backed set of FileRecords for one paired
// directory. Safe for concurrent use.
type Index struct {
	mu           sync.RWMutex
	path         string
	Records      map[string]*FileRecord `json:"records"`
	LastSyncTime time.Time              `json:"last_sync_time,omitempty"`
}

// SetLastSyncTime records when a full reconciliation pass last
// completed (FR-016), persisted the next time Save is called.
func (idx *Index) SetLastSyncTime(t time.Time) {
	idx.mu.Lock()
	idx.LastSyncTime = t
	idx.mu.Unlock()
}

// GetLastSyncTime returns the last recorded sync time, or the zero Time
// if none has been recorded yet.
func (idx *Index) GetLastSyncTime() time.Time {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.LastSyncTime
}

// New creates an empty Index that will persist to path.
func New(path string) *Index {
	return &Index{path: path, Records: make(map[string]*FileRecord)}
}

// Load reads an Index from path. A missing file is treated as an empty,
// freshly-initialized index (first run).
func Load(path string) (*Index, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return New(path), nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading index %s: %w", path, err)
	}

	idx := New(path)
	if err := json.Unmarshal(data, idx); err != nil {
		return nil, fmt.Errorf("parsing index %s: %w", path, err)
	}
	if idx.Records == nil {
		idx.Records = make(map[string]*FileRecord)
	}
	return idx, nil
}

// Save writes the index to disk atomically (temp file + rename).
func (idx *Index) Save() error {
	idx.mu.RLock()
	data, err := json.MarshalIndent(idx, "", "  ")
	idx.mu.RUnlock()
	if err != nil {
		return fmt.Errorf("marshaling index: %w", err)
	}

	dir := filepath.Dir(idx.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating index directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".syncgo-index-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp index file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing temp index file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp index file: %w", err)
	}
	if err := os.Rename(tmpPath, idx.path); err != nil {
		return fmt.Errorf("renaming temp index file into place: %w", err)
	}
	return nil
}

// Get returns the FileRecord for path, if any.
func (idx *Index) Get(path string) (*FileRecord, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	rec, ok := idx.Records[path]
	return rec, ok
}

// Put inserts or replaces the FileRecord for its Path.
func (idx *Index) Put(rec *FileRecord) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.Records[rec.Path] = rec
}

// Delete removes the FileRecord for path, if present.
func (idx *Index) Delete(path string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	delete(idx.Records, path)
}

// Rename moves a FileRecord from oldPath to newPath in place, preserving
// its IntegrityChecksum and DetectionHash (Clarifications 2026-09-11:
// renames are a single logical operation, not delete+create).
func (idx *Index) Rename(oldPath, newPath string) (*FileRecord, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	rec, ok := idx.Records[oldPath]
	if !ok {
		return nil, false
	}
	delete(idx.Records, oldPath)
	rec.Path = newPath
	idx.Records[newPath] = rec
	return rec, true
}

// All returns a snapshot slice of every FileRecord currently tracked.
func (idx *Index) All() []*FileRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]*FileRecord, 0, len(idx.Records))
	for _, rec := range idx.Records {
		out = append(out, rec)
	}
	return out
}

// Pending returns every FileRecord currently in the pending state.
func (idx *Index) Pending() []*FileRecord {
	return idx.byStatus(StatusPending)
}

// Failed returns every FileRecord currently in the failed state.
func (idx *Index) Failed() []*FileRecord {
	return idx.byStatus(StatusFailed)
}

func (idx *Index) byStatus(status SyncStatus) []*FileRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	var out []*FileRecord
	for _, rec := range idx.Records {
		if rec.SyncStatus == status {
			out = append(out, rec)
		}
	}
	return out
}
