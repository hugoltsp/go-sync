// Package syncengine decides what needs to be sent, received, deleted,
// or renamed between two paired devices, and resolves conflicts. It
// depends only on internal/transport's Transport interface — never on a
// concrete SSH or HTTP type (constitution: Transport abstraction).
package syncengine

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hugoltsp/go-sync/internal/checksum"
	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/watcher"
)

// partStaleThreshold bounds how old an orphaned in-flight transfer
// artifact (a PartSuffix-suffixed file) must be before Scan removes it.
// Long enough that no plausible LAN transfer of even a very large file is
// ever mistaken for garbage; short enough that artifacts abandoned by a
// crash (or by this bug, before this fix) are swept up automatically
// (research.md §2).
const partStaleThreshold = 1 * time.Hour

// Engine tracks one paired directory's local side: its index, its
// ignore rules, and the root path they apply to.
type Engine struct {
	Root   string
	Index  *index.Index
	Ignore *watcher.IgnoreMatcher
	Logger *slog.Logger
}

// New creates an Engine rooted at root. logger may be nil.
func New(root string, idx *index.Index, ignore *watcher.IgnoreMatcher, logger *slog.Logger) *Engine {
	return &Engine{Root: root, Index: idx, Ignore: ignore, Logger: logger}
}

// RenamePair is a detected rename: the same content hash disappearing
// from OldPath and appearing at NewPath in the same reconciliation batch
// (FR-001; Clarifications 2026-09-11).
type RenamePair struct {
	OldPath string
	NewPath string
}

// evalResult is Reconcile's internal record of what happened to one path
// during a single reconciliation pass.
type evalResult struct {
	path          string
	existed       bool
	removed       bool
	changed       bool
	detectionHash string
	size          int64
}

// Reconcile re-evaluates every path in paths (relative, slash-separated)
// against the index and the real filesystem, applying data-model.md's
// change-detection algorithm to each, then correlates removals against
// new arrivals by content hash to detect renames before returning what
// the caller (internal/syncengine's transfer/delete logic, T023) must
// actually do:
//   - transfers: paths whose content must be sent (new or really changed)
//   - deletes: remote paths that must be removed
//   - renames: remote renames to apply instead of a delete+full-resend
func (e *Engine) Reconcile(paths []string) (transfers []string, deletes []string, renames []RenamePair, err error) {
	seen := make(map[string]bool, len(paths))
	var results []evalResult

	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true

		res, evalErr := e.evaluate(p)
		if evalErr != nil {
			return nil, nil, nil, evalErr
		}
		if res == nil {
			continue // ignored path
		}
		results = append(results, *res)
	}

	renames = correlateRenames(results, e.Index)

	renamed := make(map[string]bool, len(renames)*2)
	for _, r := range renames {
		renamed[r.OldPath] = true
		renamed[r.NewPath] = true
	}

	for _, res := range results {
		if renamed[res.path] {
			continue
		}
		switch {
		case res.removed:
			deletes = append(deletes, res.path)
			e.Index.Delete(res.path)
		case res.changed:
			transfers = append(transfers, res.path)
		}
	}

	return transfers, deletes, renames, nil
}

// evaluate applies the change-detection algorithm to one path, updating
// the index in place for anything other than a removal (removals are
// left in the index by evaluate so correlateRenames can still see the
// content hash they had; Reconcile deletes them afterward once it knows
// they weren't actually a rename).
func (e *Engine) evaluate(relPath string) (*evalResult, error) {
	absPath := filepath.Join(e.Root, relPath)

	info, statErr := os.Lstat(absPath)
	existingRec, existed := e.Index.Get(relPath)

	if os.IsNotExist(statErr) {
		if !existed {
			return nil, nil // never tracked, nothing to do
		}
		return &evalResult{
			path:          relPath,
			existed:       true,
			removed:       true,
			detectionHash: existingRec.DetectionHash,
			size:          existingRec.Size,
		}, nil
	}
	if statErr != nil {
		return nil, statErr
	}
	if info.IsDir() {
		return nil, nil
	}
	if e.Ignore != nil && e.Ignore.Match(relPath, false) {
		return nil, nil
	}

	var last checksum.LastKnown
	if existed {
		last = checksum.LastKnown{Size: existingRec.Size, ModTime: existingRec.ModTime, Hash: existingRec.DetectionHash}
	}

	detected, err := checksum.Detect(absPath, info.Size(), info.ModTime(), last)
	if err != nil {
		return nil, err
	}

	changed := !existed || existingRec.DetectionHash != detected.Hash

	rec := &index.FileRecord{
		Path:          relPath,
		Size:          info.Size(),
		ModTime:       info.ModTime(),
		DetectionHash: detected.Hash,
	}
	if existed {
		rec.IntegrityChecksum = existingRec.IntegrityChecksum
		rec.AttemptCount = existingRec.AttemptCount
		rec.SyncStatus = existingRec.SyncStatus
	}
	if changed {
		rec.SyncStatus = index.StatusPending
		rec.AttemptCount = 0
	}
	e.Index.Put(rec)

	return &evalResult{
		path:          relPath,
		existed:       existed,
		changed:       changed,
		detectionHash: detected.Hash,
		size:          info.Size(),
	}, nil
}

// Scan walks the entire tree under Root, reconciling every file it finds
// plus every index entry that has vanished since the last scan — this is
// what the initial full sync (FR-006) and periodic/manual full passes
// use, as opposed to the incremental per-event Reconcile the watcher
// drives.
func (e *Engine) Scan() (transfers []string, deletes []string, renames []RenamePair, err error) {
	found := make(map[string]bool)

	walkErr := filepath.WalkDir(e.Root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(e.Root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if e.Ignore != nil && e.Ignore.Match(rel, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(rel, PartSuffix) {
			// A syncgo-owned in-flight transfer artifact: never
			// synchronizable content (contracts/part-suffix-
			// exclusion.md), so it's never added to found — but if it's
			// old enough to be an orphan rather than a peer's currently-
			// active write, sweep it up (data-model.md's orphan-cleanup
			// rule; FR-011).
			if info, statErr := d.Info(); statErr == nil && time.Since(info.ModTime()) > partStaleThreshold {
				if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) && e.Logger != nil {
					// Best-effort: never fail the whole scan over a
					// cleanup miss (e.g. permission error, or the file
					// vanished between the walk's stat and this Remove).
					e.Logger.Warn("removing orphaned .part artifact failed", slog.String("path", rel), slog.Any("error", removeErr))
				}
			}
			return nil
		}
		if e.Ignore != nil && e.Ignore.Match(rel, false) {
			return nil
		}
		found[rel] = true
		return nil
	})
	if walkErr != nil {
		return nil, nil, nil, walkErr
	}

	for _, rec := range e.Index.All() {
		found[rec.Path] = true // ensure vanished files are still reconciled
	}

	paths := make([]string, 0, len(found))
	for p := range found {
		paths = append(paths, p)
	}
	return e.Reconcile(paths)
}
