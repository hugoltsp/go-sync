# 0004. Transfers log start/progress/completion with duration, so behavior is reconstructable from logs alone

## Status
Accepted

## Context
Constitution Principle V requires that a transfer's behavior be reconstructable from structured
logs alone, without a debugger, on success or failure alike. A single "transfer verified" line
at the end tells an operator a transfer happened, but not that a large transfer is currently in
progress, how far along it is, or how long a failed transfer had been running before it gave up.

## Decision
- `TransferFile` logs a "transfer started" event (path, direction, size, attempt) before sending.
- While a send-direction transfer runs, a background goroutine (`reportSendProgress`) polls the
  peer's in-progress `.part` artifact size every `transferProgressTickInterval` (2s in
  production; overridable as a package var so tests can shorten it instead of sleeping multiple
  real seconds per assertion) and logs a "transfer progress" line, until the transfer's `done`
  channel is closed — which happens immediately after `SendFile` returns, success or error, so no
  tick can fire after the transfer has actually finished.
- Receive-direction transfers (`pullRemote`) log "transfer started" and "transfer verified" but
  never a progress tick — see [0001](0001-in-flight-part-artifacts.md)'s note that receives don't
  stage through a `.part` file the way sends do, so there's no separate in-progress artifact to
  poll the size of.
- Both success (`TransferFields`) and exhausted-retry failure (`markFailed`) logs include the
  elapsed duration since the first attempt started, so a failed transfer is exactly as
  diagnosable from logs as a successful one.

## Consequences
- Any new transfer path (a third transport direction, say) should follow the same
  started/progress/completion shape rather than inventing a new log event vocabulary — see
  `specs/002-fix-resync-loop-logging/contracts/transfer-log-events.md` for the event contract.
- `transferProgressTickInterval` being a `var` rather than a `const` is intentional so tests can
  override it; production code must never rely on being able to change it at runtime for any
  other reason.

## References
- `internal/syncengine/transfer.go` (`transferProgressTickInterval`, `reportSendProgress`,
  `TransferFile`)
- `internal/syncengine/retry.go` (`markFailed`)
- `internal/syncengine/conflict.go` (`pullRemote`)
- `internal/logging/logging.go` (`TransferFields`, `TransferStartedFields`, `TransferProgressFields`)
- `specs/002-fix-resync-loop-logging/contracts/transfer-log-events.md`
- `specs/002-fix-resync-loop-logging/research.md` §6.2
- FR-007, FR-008, FR-009
- Constitution Principle V
