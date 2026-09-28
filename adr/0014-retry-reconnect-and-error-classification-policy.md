# 0014. Retry policy distinguishes reconnect-then-retry from plain retry by error classification

## Status
Accepted

## Context
Transfers fail for different reasons. A transient I/O error on one attempt might succeed on a
plain retry. A dropped connection won't — retrying the same operation over a dead connection
just wastes attempts and time; what's needed first is a fresh connection, then a retry.

## Decision
- `transport/errors.go` defines sentinel errors (`ErrChecksumMismatch`, `ErrConnection`,
  `ErrIO`) specifically so the sync engine can tell these failure modes apart via `errors.Is`
  (callers wrap with `fmt.Errorf("...: %w", err)` to preserve the chain).
- `TransferWithRetry` retries up to `policy.MaxAttempts` times with backoff between attempts. If
  a failure is `ErrConnection`, it calls `reconnectWithBackoff` (which itself retries `Connect`
  with backoff) before the next transfer attempt, instead of immediately retrying against the
  same dead connection.
- If every attempt is exhausted, `ClassifyTransferError` maps the final error to a stable
  category (`checksum_mismatch` / `connection_error` / `io_error` / `unknown`) for
  `data-model.md`'s `ErrorRecordEntry`, so status output and the error log show a consistent
  category rather than free-form error text.

## Consequences
- A new failure mode that needs different retry behavior (e.g. "the peer is out of disk space")
  should get its own sentinel error in `transport/errors.go` and a branch in
  `TransferWithRetry`/`ClassifyTransferError`, rather than being lumped into `ErrIO`.
- Any new `Transport` implementation must return these sentinel errors (wrapped) for the
  matching failure conditions, or this classification silently stops working for it.

## References
- `internal/transport/errors.go`
- `internal/syncengine/retry.go` (`TransferWithRetry`, `reconnectWithBackoff`, `ClassifyTransferError`)
- `specs/002-fix-resync-loop-logging/data-model.md` (`ErrorRecordEntry`)
- FR-010, FR-011, FR-012, FR-019
- Constitution (error wrapping conventions)
