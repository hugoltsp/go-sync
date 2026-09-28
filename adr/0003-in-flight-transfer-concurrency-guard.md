# 0003. A per-path in-flight guard prevents two concurrent transfers of the same file

## Status
Accepted

## Context
A one-shot `syncgo sync` invocation can run while a daemon's own continuous loop is mid-cycle
over the same paired directory, and both could decide to transfer the same path at the same
time. Two concurrent `TransferFile` calls for the same `relPath` would race on the same `.part`
staging file and index record.

## Decision
`Transferer` holds an `inFlight map[string]struct{}` guarded by `inFlightMu`.
`TransferWithRetry` calls `tryBeginTransfer(relPath)` before attempting anything; if the path is
already registered, it returns `ErrAlreadyInFlight` immediately (logged as "transfer skipped:
already in flight") without touching the index or the transport. `endTransfer` releases the
registration via `defer`, so it's released on every exit path — success, exhausted retries, or a
cancelled context.

## Consequences
- This guard is per-`Transferer` (in-process), not cross-process — it stops a daemon's own
  cycle from double-transferring a path, and stops a `sync` invocation from racing that same
  daemon's `Transferer` instance if they share one, but it is not a substitute for the `.part`
  staging file's cross-daemon protection (see [0001](0001-in-flight-part-artifacts.md)), which
  is what protects against two separate *processes* (e.g. two daemons on two devices) writing to
  the same destination concurrently.
- Any new call path into `TransferFile` must go through `TransferWithRetry` (or otherwise honor
  `tryBeginTransfer`/`endTransfer`) to keep this guarantee — calling `TransferFile` directly
  bypasses it.

## References
- `internal/syncengine/transfer.go` (`tryBeginTransfer`, `endTransfer`, `Transferer.inFlight`)
- `internal/syncengine/retry.go` (`ErrAlreadyInFlight`, `TransferWithRetry`)
- `specs/002-fix-resync-loop-logging/data-model.md` (`InFlightTransfer`)
- FR-003
