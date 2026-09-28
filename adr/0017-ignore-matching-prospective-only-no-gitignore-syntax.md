# 0017. Ignore matching is prospective-only and deliberately not full gitignore syntax

## Status
Accepted

## Context
Two separate temptations exist here. First, implementing full gitignore syntax (negation,
directory-relative anchoring, `**` semantics, etc.) is significantly more than this feature
needs (FR-005) — the standard library's `path/filepath.Match` covers the patterns actually
required. Second, if a user's ignore patterns change while a file is already synced, naively
re-evaluating that file against the new patterns could retroactively "un-sync" it — a separate
correctness question the matcher itself has no business deciding (Clarifications 2026-09-11).

## Decision
`IgnoreMatcher` uses only `path/filepath.Match` (YAGNI on full gitignore syntax). It reports only
the *current* match state for a path — it never remembers past state or infers what should happen
to an already-synced file when patterns change. That decision belongs to the caller (the sync
engine), which must never use a pattern-change to retroactively undo an already-synced file.

## Consequences
- Don't extend `IgnoreMatcher` toward full gitignore syntax unless a concrete requirement
  justifies the added complexity.
- Any caller that reacts to ignore-pattern changes must apply the "prospective only" rule itself
  — `IgnoreMatcher` won't protect against retroactively un-syncing a file for you.

## References
- `internal/watcher/ignore.go` (`IgnoreMatcher`)
- FR-005
- Clarifications 2026-09-11
