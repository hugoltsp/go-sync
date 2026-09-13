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

Emitted at most once every 2 seconds while a transfer is running (never for a transfer
that completes before its first tick — see research.md §4). Stops the moment the
transfer attempt finishes.

| Field | Type | Description |
|---|---|---|
| `path` | string | Relative file path |
| `bytes_done` | int64 | Bytes confirmed written on the destination so far (via `RemoteFileSize`) |
| `bytes_total` | int64 | Local source file size |
| `percent` | int | `bytes_done * 100 / bytes_total`, clamped to [0, 100] |
| `elapsed_ms` | int64 | Milliseconds since `transfer started` |

### `transfer verified` (existing, unchanged shape)

Already emitted on success (`internal/syncengine/transfer.go:101`, via
`logging.TransferFields`): `path`, `checksum`, `outcome="success"`, `attempt`. This
feature adds no new fields here — it is documented for completeness since it's the
terminal event of the same sequence as the two above.

### `transfer failed after all retries` (existing, extended)

Already emitted on exhausted retries (`internal/syncengine/retry.go:123`). Extended to
include the same `path` and add `duration_ms` (elapsed since the *first* attempt's
`transfer started` event), so a failed transfer is diagnosable from logs alone (SC-003,
SC-004) exactly as a successful one is.

## Guarantees

- Every transfer attempt that starts (a `transfer started` line is emitted) is followed,
  eventually, by exactly one terminal event: `transfer verified` (from `transfer.go`,
  per-attempt success) or, after the whole retry budget is exhausted, `transfer failed
  after all retries` (from `retry.go`). An operator can always pair a `started` line with
  its outcome by `path` and attempt number.
- `transfer progress` lines are purely informational (never required to reconstruct
  outcome or checksum — that's always in the terminal event) and may be safely ignored by
  any consumer that only cares about final state.
