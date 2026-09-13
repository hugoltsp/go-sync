package syncengine

import "github.com/hugoltsp/go-sync/internal/index"

// correlateRenames matches a removed path against a brand-new path in
// the same reconciliation batch that has the exact same content hash and
// size — content, not path, is the signal that says "this is the same
// file that moved" (FR-001; Clarifications 2026-09-11: a content-
// unchanged rename must be propagated as a single rename, never a
// delete+create). On a match, the index entry is moved in place
// (preserving IntegrityChecksum) rather than deleted and recreated.
func correlateRenames(results []evalResult, idx *index.Index) []RenamePair {
	var removedCandidates []evalResult
	var newCandidates []evalResult

	for _, r := range results {
		switch {
		case r.removed:
			removedCandidates = append(removedCandidates, r)
		case !r.existed && r.changed:
			// A brand-new path (never tracked before) is a rename
			// candidate; a path that already existed and merely
			// changed content is a real modification, not a rename.
			newCandidates = append(newCandidates, r)
		}
	}

	var renames []RenamePair
	matchedNew := make(map[int]bool)

	for _, removedRec := range removedCandidates {
		for j, newRec := range newCandidates {
			if matchedNew[j] {
				continue
			}
			if newRec.size == removedRec.size && newRec.detectionHash == removedRec.detectionHash {
				matchedNew[j] = true
				renames = append(renames, RenamePair{OldPath: removedRec.path, NewPath: newRec.path})

				if rec, ok := idx.Rename(removedRec.path, newRec.path); ok {
					// The rename itself still needs to be applied on
					// the remote side before it's trustworthy there,
					// so it goes back to pending even though its
					// content (and therefore checksum) is unchanged.
					rec.SyncStatus = index.StatusPending
					idx.Put(rec)
				}
				break
			}
		}
	}

	return renames
}
