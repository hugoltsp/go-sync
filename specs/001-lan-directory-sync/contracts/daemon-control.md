# Contract: Daemon Control Surface

Satisfies constitution Principle II's requirement that the daemon expose a control/
status surface rather than requiring users to inspect logs or process state directly.

## Transport

- Linux/macOS: Unix domain socket at a per-config path (e.g. next to `syncgo.yaml`).
- Windows: a named pipe, or a loopback-only TCP port if a named pipe proves impractical
  during implementation (decision left open at the plan level — both satisfy the same
  contract below; whichever is chosen, it MUST NOT be reachable from outside the local
  machine).
- A PID file is written alongside, for a cheap liveness pre-check before attempting a
  control-socket connection.

## Message shape (JSON-over-length-prefixed-frames, or JSON-Lines — implementation
detail; the payload shapes below are the actual contract)

**Request**:
```json
{ "command": "status" | "stop" | "restart" }
```

**Response** (`status`):
```json
{
  "ok": true,
  "last_sync_time": "2026-09-11T10:00:00Z",
  "pending_files": ["path/one.txt"],
  "failed_files": [
    { "path": "path/two.bin", "error_type": "checksum_mismatch" }
  ]
}
```

**Response** (`stop`/`restart`):
```json
{ "ok": true }
```
or, on failure:
```json
{ "ok": false, "error": "human-readable message" }
```

## Guarantees

1. `stop` MUST NOT return `{"ok": true}` until the daemon has actually propagated
   cancellation to the watcher, sync engine, and any open transport connections, and
   they have finished (or safely aborted) any in-flight work — this is what `syncgo
   daemon stop` waits on before exiting (constitution Additional Constraints: graceful
   shutdown).
2. `status` reads live in-memory state from the running daemon (not just the on-disk
   index), so it can reflect an in-progress transfer's `pending` state accurately.
3. If no daemon is reachable at the control socket/pipe, `syncgo daemon status` and
   `syncgo status` fall back to reading the on-disk index and error record directly and
   report `daemon_running: false`, rather than failing outright.
