# 0008. The index is a single JSON file, not a database

## Status
Accepted

## Context
Per-file sync state (`FileRecord`) needs to persist across daemon restarts and be safe for
concurrent use within one process. The target scale is a paired directory with up to a few
thousand files, not a workload that needs indexed queries, transactions, or concurrent
multi-process writers.

## Decision
`Index` persists all `FileRecord`s as one JSON file, written atomically, guarded by an in-process
mutex for concurrent access. No embedded or external database.

## Consequences
- If a future requirement pushes well past "a few thousand files" (e.g. very large trees, or a
  need for concurrent multi-process access to the same index), that's a reason to revisit this
  decision — but don't add database machinery preemptively (YAGNI/KISS) while the current scale
  target holds.

## References
- `internal/index/index.go` (package doc)
- `specs/001-lan-directory-sync/data-model.md`
- Constitution (YAGNI/KISS)
