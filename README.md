# syncgo

`syncgo` mirrors a directory between two paired devices on the same local network — as a
one-shot CLI command or a continuously running daemon — over a pluggable secure transport
(SSH/SFTP or HTTP(S)), with every transfer gated by a SHA-256 checksum verified against the
bytes actually written to disk before a file is ever considered synced.

See [specs/001-lan-directory-sync/spec.md](specs/001-lan-directory-sync/spec.md) for the full
feature specification and [.specify/memory/constitution.md](.specify/memory/constitution.md)
for the project's governing principles.

## Build

```sh
go build ./cmd/syncgo
```

Requires Go 1.23+.

## Quickstart

See [specs/001-lan-directory-sync/quickstart.md](specs/001-lan-directory-sync/quickstart.md)
for a full walkthrough. The short version:

```sh
# On each device, inside the directory you want to sync:
syncgo init --host <peer-address> --remote-directory /path/on/peer --transport ssh

# Edit the generated syncgo.yaml to point at the peer and your SSH key, then:
syncgo daemon start          # continuous sync (Ctrl+C to stop)
# — or —
syncgo sync                   # one-shot sync, no background process
syncgo status                 # last sync time, pending/failed files
```

## Commands

| Command | Purpose |
|---|---|
| `syncgo init` | Generate an initial `syncgo.yaml` |
| `syncgo daemon start\|stop\|status\|restart` | Control the background sync daemon |
| `syncgo sync` | One-shot sync, independent of any daemon |
| `syncgo status` | Current sync state (works with or without a running daemon) |
| `syncgo config show\|set` | View or change configuration (secrets always redacted) |

## Development

```sh
go build ./...
go vet ./...
gofmt -l .            # should print nothing
go test ./...         # unit + integration (real in-process SSH/HTTPS servers, no mocks)
scripts/lint.sh        # gofmt + go vet + golangci-lint (if installed)
```

CI (`.github/workflows/ci.yml`) runs the same checks, plus `go test -race`, on every push
and pull request.

## Project layout

- `cmd/syncgo/` — binary entrypoint
- `internal/config/` — `syncgo.yaml` loading/validation
- `internal/watcher/` — filesystem watching + ignore-pattern matching
- `internal/checksum/` — integrity and change-detection hashing
- `internal/index/` — on-disk sync-state persistence
- `internal/syncengine/` — reconciliation, transfer-then-verify, retry/reconnect, conflicts
- `internal/transport/` — the `Transport` interface, plus `ssh/` and `http/` implementations
- `internal/daemon/` — process lifecycle and the CLI↔daemon control protocol
- `internal/errorlog/` — the dedicated transfer-error record
- `internal/cli/` — the `syncgo` command tree
- `test/integration/` — end-to-end and Transport contract tests

Full design docs live under `specs/001-lan-directory-sync/` (spec, plan, research,
data model, contracts, tasks).
