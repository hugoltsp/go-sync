# Phase 1 Data Model: Fix Re-Sync Duplication Loop & Improve Transfer Logging

This feature introduces no changes to the on-disk schema (`internal/index`'s persisted
`FileRecord` JSON, per research.md §5) and no new persisted entity. It introduces one
new *runtime-only* entity and two new rules applied to existing entities.

## Existing entity (unchanged, referenced for context)

### FileRecord (`internal/index/index.go`)

Persisted per-file sync state. No fields added or changed by this feature.

| Field | Type | Notes |
|---|---|---|
| Path | string | Relative, slash-separated |
| Size, ModTime | int64, time.Time | Cache-invalidation key for DetectionHash only |
| DetectionHash | string | Lightweight change-detection hash |
| IntegrityChecksum | string | SHA-256, set only after verified transfer |
| SyncStatus | pending / synced / failed | |
| LastError, LastErrorType, AttemptCount | | |

## New runtime-only entity

### InFlightTransfer (not persisted)

Tracks one transfer while it is actively running, for two purposes: the in-flight guard
(spec FR-003) and progress logging (FR-007–009). Lives only in `Transferer`'s memory
(a mutex-guarded map); never written to `state.json`, never survives a process restart.

| Field | Type | Notes |
|---|---|---|
| Path | string | Relative path being transferred; the map key |
| Direction | string | "send" or "receive" (matches which side initiated) |
| StartedAt | time.Time | For the "transfer started" log line and elapsed-time in progress lines |
| TotalBytes | int64 | Local source file size at the moment the transfer started |

**Lifecycle**: created immediately before `Transport.SendFile` is called; removed
immediately after `SendFile` returns (success or error), in the same `TransferWithRetry`
attempt that created it. A path already present when a new attempt would start is treated
as "already in flight" — the new attempt is skipped and logged, not queued or blocked
(research.md §3).

**Validation rules**:
- At most one `InFlightTransfer` per `Path` at any time (enforced by the guard itself,
  not by validating input — the map's presence check *is* the rule).
- `TotalBytes` is read once, from the local file, before the transfer starts; it is never
  refreshed mid-transfer (a source file changing size mid-transfer is an existing,
  separate concern already handled by checksum verification after the fact — out of
  scope for this feature per the Assumptions in spec.md).

## New rules on existing behavior

### Rule: `.part` is an always-excluded pattern

Applied in `daemon.New`, in the same unconditional-append step that already excludes the
`.syncgo` state dir, the error-log path, and the config file (`internal/daemon/daemon.go:86-97`).
The pattern is `"*.part"`, compiled through the existing `watcher.IgnoreMatcher` (bare
name, no `/`) — so it matches a file named `X.part` at any depth, including a chain like
`X.ext.part.part` (a single trailing `.part` suffix is sufficient for `filepath.Match` to
match the whole chained name, since `*` matches any run of non-separator characters
including embedded dots). This is *not* user-configurable and is not affected by a user's
own `ignore:` list in `syncgo.yaml` — see contracts/part-suffix-exclusion.md.

### Rule: orphaned `.part` artifact cleanup

Applied inside `Engine.Scan()`'s walk (`internal/syncengine/engine.go`), for a path that
is excluded *specifically* because it matches the `.part`-suffix rule above: if
`time.Since(fileInfo.ModTime()) > partStaleThreshold` (constant, 1 hour — research.md
§2), the file is removed from local disk. A removal failure is logged as a warning and
does not fail the scan. This rule never applies to paths excluded for any *other* reason
(state dir, error log, config file, user ignore patterns) — only to the `.part`-suffix
match specifically, since those are the only artifacts this feature's cleanup is
responsible for.
