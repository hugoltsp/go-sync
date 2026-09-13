# Contract: transfer log events

## Scope

The structured (JSON, via `log/slog`) log events any transfer emits to the daemon's
configured log stream, resolving FR-007–FR-010. Consumers: operators tailing/grepping
logs, and any future tooling that parses them — this is the stable shape those consumers
can rely on. No new log destination is introduced; these events go to the same
structured log stream every other daemon log line already uses (constitution Principle
V), not to the separate dedicated error log (`internal/errorlog`), which continues to
record only final, exhausted-retries failures per its existing contract.

## Events

### `transfer started`

Emitted once, immediately before `Transport.SendFile`/`ReceiveFile` is called for a
given attempt.

| Field | Type | Description |
|---|---|---|
| `path` | string | Relative file path |
| `direction` | string | `"send"` or `"receive"` |
| `size_bytes` | int64 | Local source file size at start |
| `attempt` | int | 1-based retry attempt number |

### `transfer progress`

Emitted at most once every 2 seconds while a **send**-direction transfer
(`Transferer.TransferFile`) is running (never for a transfer that completes before its
first tick — see research.md §4). Stops the moment the transfer attempt finishes.
**Receive-direction transfers never emit this event** — see the direction note below.

| Field | Type | Description |
|---|---|---|
| `path` | string | Relative file path |
| `bytes_done` | int64 | Bytes confirmed written on the destination so far (via `RemoteFileSize`) |
| `bytes_total` | int64 | Local source file size |
| `percent` | int | `bytes_done * 100 / bytes_total`, clamped to [0, 100] |
| `elapsed_ms` | int64 | Milliseconds since `transfer started` |

### `transfer verified` (existing, extended)

Already emitted on success (`internal/syncengine/transfer.go:101`, via
`logging.TransferFields`): `path`, `checksum`, `outcome="success"`, `attempt`. Extended
by this feature to also include `duration_ms` (elapsed since this same attempt's
`transfer started` event), so a successful transfer is diagnosable from logs alone
(SC-003, SC-004) exactly as a failed one is (research.md §6.1).

### `transfer failed after all retries` (existing, extended)

Already emitted on exhausted retries (`internal/syncengine/retry.go:123`). Extended to
include the same `path` and add `duration_ms` (elapsed since the *first* attempt's
`transfer started` event), so a failed transfer is diagnosable from logs alone (SC-003,
SC-004) exactly as a successful one is.

## Direction note: `send` vs. `receive`

- **`send`** (`Transferer.TransferFile`, `internal/syncengine/transfer.go`): the normal
  push path. Gets all four events above, including `transfer progress`.
- **`receive`** (`Transferer.pullRemote`, `internal/syncengine/conflict.go`, used by
  conflict resolution's `latestWins`/`keepBoth`): gets `transfer started`
  (`direction="receive"`) and a completion event (`transfer verified` with
  `duration_ms`, extended the same way as the send path — `pullRemote` doesn't retry, so
  it never produces `transfer failed after all retries`; a `ReceiveFile` error is
  returned directly to its caller instead). **No `transfer progress`**: `pullRemote`
  writes straight to the final local path with no separate in-progress artifact to poll,
  unlike a send's remote `.part` file (research.md §6.2).

## Guarantees

- Every transfer attempt that starts (a `transfer started` line is emitted) is followed,
  eventually, by exactly one terminal event: `transfer verified` (from `transfer.go` or
  `conflict.go`, per-attempt/per-pull success) or, after the whole retry budget is
  exhausted on a send, `transfer failed after all retries` (from `retry.go`; pulls have
  no retry loop and surface a plain returned error instead). An operator can always pair
  a `started` line with its outcome by `path`, `direction`, and attempt number.
- `transfer progress` lines are purely informational (never required to reconstruct
  outcome or checksum — that's always in the terminal event) and may be safely ignored by
  any consumer that only cares about final state. They only ever appear for `send`-
  direction transfers.
- Every terminal event (`transfer verified` on either direction, or `transfer failed
  after all retries`) carries `duration_ms`, so "how long did this take" is always
  answerable from a single log line, regardless of outcome or direction.
