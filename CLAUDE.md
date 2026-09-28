# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`syncgo` mirrors a directory between two paired devices on the same local network — as a
one-shot CLI command or a continuously running daemon — over a pluggable secure transport
(SSH/SFTP or HTTP(S)), with every transfer gated by a SHA-256 checksum verified against the
bytes actually written to disk before a file is ever considered synced.

Full design docs live under `specs/<NNN-feature-name>/` (spec, plan, research, data-model,
contracts, tasks) — one folder per feature (`001-lan-directory-sync` is the original design;
later folders like `002-fix-resync-loop-logging` are follow-on features/fixes). The project's
governing rules live in `.specify/memory/constitution.md` — read it before making non-trivial
design decisions; the key non-negotiables are summarized below.

Non-obvious design rationale (why a decision was made, not just what it does) lives in
`adr/` as numbered Architecture Decision Records, not as long inline comments — source
comments point to the relevant `adr/NNNN-*.md` instead of restating it. Check `adr/README.md`
for the index before adding a new multi-line "why" comment; prefer adding/extending an ADR and
leaving a short pointer in the code.

## Commands

```sh
go build ./cmd/syncgo        # build the binary
go build ./...
go vet ./...
gofmt -l .                   # must print nothing
go test ./...                # unit + integration (real in-process SSH/HTTPS servers, no mocks)
go test ./... -race -timeout 5m   # what CI runs
go test ./internal/syncengine/... -run TestTransferWithRetry_SucceedsOnLaterAttempt -v  # single test
scripts/lint.sh               # gofmt + go vet + golangci-lint (if installed)
```

CI (`.github/workflows/ci.yml`) runs gofmt, go vet, golangci-lint, and `go test -race` on
every push and PR. go.mod currently pins the `go` directive to 1.26.0.

## Architecture

### Package dependency flow

```
cli  →  daemon  →  syncengine  →  transport (interface)
                 ↘  index, watcher, config, errorlog, logging

transport/ssh, transport/http  implement transport.Transport
```

- `internal/cli/` — the `syncgo` cobra command tree (init, daemon, sync, status, config).
  Commands are thin adapters; they hold no sync logic themselves.
- `internal/daemon/` — `Daemon` wires config + index + syncengine.Engine + a Transport into
  one run loop. `RunOnce` (one full reconciliation pass) is called both by `syncgo sync` and
  by `Run`'s continuous loop (watch/poll/manual triggers), which is the concrete expression
  of "CLI and daemon are both thin callers of the same library code." `control.go` implements
  the CLI↔daemon control protocol (status/stop/restart) over a Unix socket (Windows: loopback
  TCP port + port file).
- `internal/syncengine/` — `Engine.Reconcile`/`FullSync` decide what needs to happen
  (transfer/delete/rename) by comparing the filesystem against the on-disk index and
  correlating removals+arrivals by content hash to detect renames. `Transferer` (transfer.go)
  executes one transfer and verifies it; `retry.go` layers retry-with-backoff and
  reconnect-on-connection-error on top. `conflict.go` resolves same-file conflicts
  (latest_wins / keep_both — "manual" is intentionally out of scope for v1).
  This package depends only on the `transport.Transport` interface, never on a concrete
  SSH/HTTP type.
- `internal/transport/` — defines the small `Transport` interface (Connect, SendFile,
  ReceiveFile, RemoteFileSize, RemoteModTime, Delete, Rename). Neither SendFile nor
  ReceiveFile compute/check checksums themselves — that's always done one layer up, by
  Transferer, from bytes actually on disk. `ssh/` and `http/` are the two implementations,
  each with an in-process test server (`sshtest/`, `httptest/`) used by integration tests
  instead of mocks.
- `internal/config/` — loads/validates/defaults `syncgo.yaml` (direction, trigger,
  transport kind, conflict strategy, ignore patterns, error-log settings). The config file
  is always excluded from sync when it lives inside the paired directory (it's inherently
  device-specific).
- `internal/index/` — `Index` persists per-file `FileRecord`s as one JSON file, written
  atomically, safe for concurrent use. `Size`/`ModTime` are only a cache-invalidation key
  for `DetectionHash`; they are never themselves the change signal.
- `internal/checksum/` — integrity (SHA-256) and lightweight change-detection hashing.
- `internal/watcher/` — fsnotify-based filesystem watching plus ignore-pattern matching
  (config patterns + `.syncignore` + syncgo's own always-excluded state dir).
- `internal/errorlog/` — dedicated, rotating transfer-error log; writing to it never
  itself triggers a sync cycle, and the log file is always excluded from sync.
- `test/integration/` — end-to-end tests and Transport contract tests, organized by user
  story (`us1_*`, `us2_*`, `us3_*`, `us_polish_*`) plus scale and transport-specific tests.

### The two hashes (do not conflate)

- **DetectionHash**: a lightweight, cacheable-by-mtime+size hash used only to decide "has
  this file changed and does it need to be resent?"
- **IntegrityChecksum**: SHA-256, recomputed on the destination from bytes actually written
  to disk after every transfer, compared against the source's checksum. A file only enters
  `StatusSynced` when these match; on mismatch it's retried (bounded, with backoff) and, if
  still mismatched, marked `StatusFailed` and logged — never silently marked synced.

These are deliberately separate fields on `FileRecord` (`internal/index/index.go`) and must
stay that way: the integrity checksum is never populated from a cache.

### Constitution highlights (`.specify/memory/constitution.md`)

These are treated as non-negotiable, in priority order:

1. **Data Consistency & Integrity is the highest-priority principle** — SHA-256 only (no
   CRC32 or other non-cryptographic hash for integrity), post-transfer verification from
   actual disk content, retry-then-fail-loudly, never silently mark a file synced.
   Performance work (caching, parallelism) is welcome but must never compromise this.
2. **Library-first**: sync logic lives in plain, independently testable Go packages under
   `internal/`; the CLI and daemon are thin adapters, never a home for logic that isn't
   also reachable as a library call.
3. **Test-first (TDD)**: failing test before implementation, for all new behavior.
4. Transport is abstracted behind the consumer-defined `Transport` interface; plain HTTP
   without TLS is never a valid transport option; credentials are never stored in plaintext.
5. Errors are wrapped with `fmt.Errorf("...: %w", err)`; `panic`/`recover` is reserved for
   truly unrecoverable conditions, never expected-failure control flow.
6. Idempotency: a repeated sync with no changes must trigger no unnecessary transfers or
   checksum recomputation.

### Testing conventions

Table-driven tests with the standard `testing` package, named `TestX_ConditionY_ResultZ`.
Integration tests use real in-process SSH/HTTPS servers (`sshtest/`, `httptest/`) rather
than mocks. New behavior touching checksum verification, retransmission, or conflicts must
be covered per constitution Principle IV.
