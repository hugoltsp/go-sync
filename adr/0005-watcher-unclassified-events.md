# 0005. Watcher events are unclassified; the sync engine re-derives the real change

## Status
Accepted

## Context
`Watcher` could try to classify each fsnotify event as create/modify/delete/rename itself. But
the sync engine already has to re-derive the real classification independently anyway: it
compares the filesystem against the index and correlates removals with arrivals by content hash
to detect renames (see [0009](0009-rename-detection-by-content-hash.md)), which fsnotify's raw
event type cannot tell it on its own (a rename can arrive as separate create/delete events, or a
single rename event, depending on OS and timing).

## Decision
`Event` carries only a `Path` — "something changed here, re-evaluate it" — and nothing else.
Classification is entirely the sync engine's job, driven by `data-model.md`'s change-detection
algorithm, not the watcher's.

## Consequences
- Don't add a `Kind`/`Op` field to `Event` to shortcut this — the sync engine's re-derivation is
  the actual source of truth for what happened, and a watcher-supplied classification would
  either be redundant or, worse, a second thing that could disagree with it.
- This keeps `Watcher` simple (KISS): it only needs to debounce and dedupe raw filesystem noise,
  not understand sync semantics.

## References
- `internal/watcher/watcher.go` (`Event`)
- `specs/002-fix-resync-loop-logging/data-model.md` (change-detection algorithm)
