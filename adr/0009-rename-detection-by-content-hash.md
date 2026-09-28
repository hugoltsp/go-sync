# 0009. Renames are detected by content hash, not path

## Status
Accepted

## Context
Distinguishing "this file was renamed" from "this file was deleted and an unrelated file was
created" requires a signal that survives the path change. Path alone can't do this — the old and
new paths are, by definition, different. Per Clarifications (2026-09-11), a content-unchanged
rename must be propagated to the peer as a single rename operation, never as a delete followed by
a create (which would mean retransferring the whole file's content for no reason, and would
briefly show the file as absent on the peer).

## Decision
`correlateRenames` matches a path that disappeared in the current reconciliation batch against a
brand-new path in the same batch that has the exact same content hash and size. On a match, the
index entry is moved in place (preserving `IntegrityChecksum`) rather than deleted and recreated,
and the pair is applied via `Transferer.ApplyRename` (a remote rename, not a retransfer).

## Consequences
- Any future change to reconciliation must still run rename correlation *before* treating a
  disappeared path as a plain deletion and a new path as a plain new-file transfer — doing
  either first would defeat this detection.
- A file that's renamed *and* modified in the same batch won't correlate (the hash won't match)
  and will correctly be treated as a delete + new transfer instead — that's intentional, not a
  gap.

## References
- `internal/syncengine/rename.go` (`correlateRenames`)
- FR-001
- Clarifications 2026-09-11
