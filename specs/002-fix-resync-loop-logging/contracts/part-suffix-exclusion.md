# Contract: `.part` suffix exclusion

## Scope

Governs how any file whose name ends in `.part` inside a paired directory is treated by
the sync engine, the watcher, and daemon startup — this is the behavioral contract that
resolves FR-001, FR-002, FR-005, FR-006, and FR-011.

## Rules

1. **Always excluded from sync, unconditionally.** A path whose base name matches the
   glob `*.part` is never scanned, indexed, transferred, or reported as changed, by
   either device, in any sync direction or trigger mode (watch, poll, manual/`syncgo
   sync`). This exclusion is layered on top of — not a replacement for — the user's own
   `ignore:` config and `.syncignore` file, the same way the `.syncgo` state directory,
   the error-log file, and the config file itself are already unconditionally excluded
   (`internal/daemon/daemon.go:86-97`). A user cannot re-include `*.part` files by
   omitting or overriding their `ignore:` list.
2. **Not visible under this name to a normal `syncgo status` or directory listing as
   "synced content."** A `.part` file is always either (a) a transfer actively in
   progress, or (b) a stale orphan pending cleanup (see rule 3) — never a file the index
   tracks in `pending`/`synced`/`failed` state.
3. **Swept up automatically when stale.** On any full scan (`Engine.Scan`, run at daemon
   startup, on every poll tick, and by one-shot `syncgo sync`), a `.part` file whose
   modification time is more than 1 hour old is deleted from local disk as an orphaned
   artifact. A `.part` file younger than that is left alone (it may be a legitimate,
   currently-running transfer from the peer device).
4. **User-created files literally named `*.part` are also excluded.** This is a known,
   accepted narrowing of scope: since the exclusion is name-based, a user who
   deliberately places a real file ending in `.part` inside the synced directory will
   find it never syncs and, if left untouched for over an hour, is deleted. This mirrors
   how `*.tmp` is already a default (user-overridable-in-principle, but here
   unconditional) ignore pattern for the same class of "obviously transient" filenames.

## Non-goals

- This contract does not attempt to detect or defer sync of a file that is still being
  written by something *other than this sync tool's own transfer mechanism* (e.g., a
  user's editor or another application slowly writing a large file directly into the
  synced folder under its real, final name). See spec.md's Clarifications
  (2026-09-13) — explicitly out of scope for this feature.
- This contract does not change the `Transport` interface or either transport
  implementation's wire format; `.part` remains purely a local-filesystem naming
  convention between `Transferer` and the destination writers.
