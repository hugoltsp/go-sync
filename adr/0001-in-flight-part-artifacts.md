# 0001. In-flight transfer artifacts use a `.part` suffix, unconditionally excluded and orphan-swept

## Status
Accepted

## Context
Two daemons sync the same directory, each independently scanning the filesystem, running
incremental reconcile, and watching for fsnotify events. `Transferer.TransferFile` writes a
send to a staging path (`remotePath+PartSuffix`) before renaming it into place once verified.
If either side's scan, reconcile, or watcher ever treated that staging file as regular content,
it would discover the other side's in-progress artifact and push it back — producing an
unbounded duplication loop (see `contracts/part-suffix-exclusion.md`). This is also the root
cause the "fix resync loop" feature (`specs/002-fix-resync-loop-logging/`) was built to close.

Artifacts can also be orphaned outright: a crash mid-transfer (or this bug, before the fix)
could leave a `.part` file behind with no daemon still writing to it.

## Decision
- `PartSuffix = ".part"` (`internal/syncengine/transfer.go`) is the single source of truth for
  what an in-flight artifact looks like.
- `daemon.New` unconditionally appends `"*"+syncengine.PartSuffix` to the ignore patterns,
  independent of the user's own `ignore:` config — the same way the state dir and error log are
  unconditionally excluded (see [0002](0002-always-excluded-sync-paths.md)).
- `Engine.Scan` never adds a `.part`-suffixed path to `found`, so it's never treated as
  synchronizable content, on either side.
- `Engine.Scan` also sweeps up orphaned `.part` files: if a `.part` file's mtime is older than
  `partStaleThreshold` (1 hour — long enough that no plausible LAN transfer of even a very large
  file is mistaken for garbage, short enough that crash-abandoned artifacts don't linger), it's
  removed. Removal failures are logged but never fail the whole scan (best-effort: a permission
  error or a file that vanished between stat and remove shouldn't abort reconciliation).
- Receive-direction transfers (`Transferer.pullRemote`) never use `.part` staging at all: there's
  no peer daemon on this side that could mistake an in-progress write for content, so there's
  nothing to stage against.
- Test code (`internal/watcher/watcher_test.go`) hardcodes the literal `.part` pattern rather
  than importing `syncengine.PartSuffix`, specifically to avoid an import cycle between
  `watcher` and `syncengine`.

## Consequences
- Any future change to how transfers are staged must keep `PartSuffix` as the one place this
  pattern is defined, and must keep both `daemon.New`'s exclusion and `Engine.Scan`'s
  never-synced check in sync with it — a drift between the two would reopen the duplication
  loop this decision closes.
- The 1-hour threshold is a judgment call, not a measured constant; if transfer sizes/link
  speeds change significantly, revisit `partStaleThreshold` in `internal/syncengine/engine.go`.
- The watcher test's hardcoded `.part` literal is a known, deliberate duplication — if
  `PartSuffix`'s value ever changes, that test must be updated by hand.

## References
- `internal/daemon/daemon.go` (`New`, ignore pattern construction)
- `internal/syncengine/engine.go` (`partStaleThreshold`, `Scan`)
- `internal/syncengine/transfer.go` (`PartSuffix`)
- `internal/syncengine/conflict.go` (`pullRemote`)
- `internal/watcher/watcher_test.go`
- `specs/002-fix-resync-loop-logging/contracts/part-suffix-exclusion.md`
- `specs/002-fix-resync-loop-logging/data-model.md` ("`.part` is an always-excluded pattern",
  orphan-cleanup rule)
- FR-011
