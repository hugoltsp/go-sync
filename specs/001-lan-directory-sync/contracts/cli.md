# Contract: CLI Commands

All commands are subcommands of `syncgo`. Every command supports `--json` for
machine-readable output alongside the default human-readable output (constitution
Principle II). Exit code `0` on success, non-zero on failure, with the error surfaced on
stderr.

## `syncgo init`

- **Purpose**: FR-011 (original brief) — generate an initial `syncgo.yaml` in the
  current (or `--directory`) directory.
- **Input**: optional flags to pre-fill common fields (`--directory`, `--transport`).
- **Output**: path to the written config file; fails (non-zero exit) if a config
  already exists at that path, without overwriting it.

## `syncgo daemon start|stop|status|restart`

- **Purpose**: control the long-lived background process (FR-004 watch/poll triggers
  run inside it).
- `start`: reads `syncgo.yaml`, begins syncing per the configured trigger; detaches to
  the background unless `--foreground` is passed.
- `stop`: signals a running daemon (via the control surface — see
  contracts/daemon-control.md) to shut down gracefully, propagating cancellation to the
  watcher, sync engine, and any open transport connections (constitution: concurrency).
- `status`: reports whether a daemon is running, and if so, delegates to the same status
  data as `syncgo status` below.
- `restart`: `stop` followed by `start` with the same configuration.

## `syncgo sync`

- **Purpose**: FR-015 — a single, one-time sync, independent of whether a daemon is
  running.
- **Behavior**: performs one full pass (detect changes → transfer → verify → resolve
  conflicts) and exits; does not leave a background process running (spec User Story 2,
  Acceptance Scenario 1). Running it twice with no changes produces zero transfers
  (FR-013/SC-003).

## `syncgo status`

- **Purpose**: FR-016 — show last sync time, pending files, and recorded errors,
  whether or not a daemon is currently running (it reads the on-disk index and error
  record directly if no daemon is reachable).
- **Output fields** (human and `--json`): `last_sync_time`, `pending_files` (list),
  `failed_files` (list, each with its last recorded error type), `daemon_running` (bool).

## `syncgo config show|set`

- **Purpose**: FR-017 — view and change configuration.
- `show`: prints the effective configuration (secrets/tokens redacted per FR-018 — never
  printed in plaintext, even here).
- `set <key> <value>`: updates one config field and rewrites `syncgo.yaml` atomically;
  validates the new value before writing (reusing `PairedDirectory` validation rules from
  data-model.md).
