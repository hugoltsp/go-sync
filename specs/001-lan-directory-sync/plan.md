# Implementation Plan: LAN Directory Sync

**Branch**: `001-lan-directory-sync` | **Date**: 2026-09-11 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/001-lan-directory-sync/spec.md`

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

Build `syncgo`, a single Go binary that mirrors a directory between exactly two paired
devices on the same local network, runnable either as a one-shot CLI command or as a
long-lived daemon. Files are transferred over a pluggable, encrypted `Transport`
(SSH/SFTP and HTTP(S) both implemented behind the same interface), and every transfer is
gated by a mandatory SHA-256 checksum recomputed from the bytes actually written to disk —
a file is never marked synced until that checksum matches the source, per the
constitution's highest-priority Data Consistency & Integrity principle. Detection of
"did this file change" is decoupled from that integrity check: a cheap mtime+size cache
avoids rehashing unchanged files, while the post-transfer integrity checksum is always
recomputed from real content. Large individual files (up to 20GB+) are supported via
chunked, resumable transfers that still only mark a file synced after a full-file
checksum match against a temp-file-then-rename write path, so an interrupted transfer
never leaves a corrupted file marked as synced.

## Technical Context

**Language/Version**: Go 1.23 (stdlib `log/slog` requires 1.21+; 1.23 is the current
stable toolchain as of this plan)

**Primary Dependencies**:
- `golang.org/x/crypto/ssh` + `github.com/pkg/sftp` — SSH/SFTP transport
- `net/http` + `crypto/tls` (stdlib) — HTTP(S) transport
- `github.com/fsnotify/fsnotify` — filesystem watch mode
- `github.com/spf13/cobra` — CLI command tree (`syncgo init|daemon|sync|status|config`,
  several with subcommands)
- `gopkg.in/yaml.v3` — `syncgo.yaml` config parsing (plain parser, not `viper` — see
  research.md for why)
- `log/slog` (stdlib) — structured logging
- `crypto/sha256` (stdlib) — integrity checksums

**Storage**: No database. Per-paired-directory sync state (the file index) is a single
JSON file on disk, written atomically (temp file + rename); the dedicated transfer-error
record is a separate rotating log file (`.syncgo-errors.log`) per FR-019/FR-020.

**Testing**: Go stdlib `testing`, table-driven, colocated `_test.go` files per package;
cross-package integration/contract tests under `test/integration/` (real localhost
SSH/HTTP servers, temp directories, no mocks for the Transport contract per the
constitution's Integration Testing principle).

**Target Platform**: Linux, macOS, Windows (cross-platform per constitution; daemon
installation as a `systemd`/`launchd` service is explicitly deferred, matching the spec's
scope).

**Project Type**: Single Go project — one binary, CLI + daemon share the same `internal/`
packages (Library-First).

**Performance Goals**: Propagate a change made on one device to the other within ~5
seconds under watch-mode triggering (spec SC-001); avoid full directory rescans on every
watch-mode cycle (constitution Principle VII / RNF09).

**Constraints**: Exactly one device pair per running instance; sync direction, trigger,
and conflict strategy are all configurable; transport must be encrypted and authenticated,
selectable by the user; every transfer is checksum-gated per constitution Principle VI —
no optimization introduced anywhere in this plan may weaken that gate.

**Scale/Scope**: Directories with up to a few thousand files; individual files as large
as 20GB+ (spec SC-009) must transfer and verify reliably via chunked/resumable transfer.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Status | How this plan satisfies it |
|---|---|---|
| I. Library-First | PASS | All sync logic (watcher, index, sync engine, transport, checksum, error log) lives in `internal/` packages; `cmd/syncgo` is a thin adapter that both the CLI commands and the daemon process call into. |
| II. CLI & Daemon Interface | PASS | Every daemon-run capability (sync, status) is also reachable as a one-shot CLI command (FR-015, FR-016); `syncgo status --json` planned alongside human-readable output; daemon exposes a local control/status surface (see contracts/daemon-control.md) rather than requiring log inspection. |
| III. Test-First (NON-NEGOTIABLE) | PASS (process gate) | Enforced at task/implementation time, not by this plan's structure; tasks.md will sequence a failing test before each implementation task. |
| IV. Integration Testing | PASS | `test/integration/` covers the Transport contract (both SSH and HTTP(S) against real local servers), the CLI↔daemon control contract, and full checksum/retry/conflict scenarios against real temp-directory filesystems. |
| V. Observability, Simplicity & Idiomatic Go | PASS | `log/slog` structured logs include per-file checksum + verification result; state storage is a plain JSON file rather than an embedded database (YAGNI/KISS — thousands of files fit comfortably in memory); layout and error handling follow Effective Go conventions (see research.md). |
| VI. Data Consistency & Integrity (Highest Priority) | PASS | SHA-256 recomputed from bytes on disk after every transfer (FR-009); no "synced" state until it matches; automatic retry with backoff (FR-010); explicit non-silent failure after max retries (FR-011); detection cache (mtime+size) is never substituted for the integrity checksum. |
| VII. Performance (Subordinate to Data Consistency) | PASS | mtime+size cache for change detection only; bounded worker pool for parallel transfers, each still individually checksum-gated; incremental index updates from watcher events avoid full rescans; none of this changes when/how the integrity checksum is computed. |
| Additional Constraints | PASS | Single `go.mod`; every new dependency justified in research.md; `gofmt`/`go vet`/`golangci-lint` clean is a build-pipeline gate; cross-platform; graceful daemon shutdown via `context.Context` cancellation; credentials never in plaintext; reconnect with exponential backoff; `Transport` is a small, consumer-defined interface; `cmd/syncgo` + `internal/` layout; table-driven tests; godoc on exported identifiers. |

No violations identified — the Complexity Tracking section below is not applicable.

**Post-Phase 1 re-check**: data-model.md, contracts/, and quickstart.md introduce no new
technology choices or shortcuts beyond what's captured above — the checksum gate in
data-model.md's `FileRecord`/`TransferAttempt` state transitions and the transport
contract's explicit separation of resumability from checksum verification both reinforce
Principle VI rather than compromise it. Still PASS, no new violations.

## Project Structure

### Documentation (this feature)

```text
specs/001-lan-directory-sync/
├── plan.md              # This file (/speckit-plan command output)
├── research.md          # Phase 0 output (/speckit-plan command)
├── data-model.md        # Phase 1 output (/speckit-plan command)
├── quickstart.md        # Phase 1 output (/speckit-plan command)
├── contracts/           # Phase 1 output (/speckit-plan command)
│   ├── transport.md
│   ├── cli.md
│   └── daemon-control.md
└── tasks.md             # Phase 2 output (/speckit-tasks command - NOT created by /speckit-plan)
```

### Source Code (repository root)

```text
cmd/
└── syncgo/
    └── main.go        # Entrypoint: wires cobra root command, starts CLI or daemon

internal/
├── cli/                # cobra command definitions: init, daemon, sync, status, config
├── config/             # syncgo.yaml loading, validation, defaults
├── watcher/            # fsnotify wrapper + debounce + ignore-pattern matching
├── index/              # on-disk JSON file index/state (FileRecord), atomic writes
├── checksum/           # SHA-256 integrity hashing + content-based detection hash
│                       # (cached/invalidated by mtime+size, never mtime+size alone)
├── syncengine/         # diff/decision logic, transfer-then-verify, retry/reconnect,
│                       # conflict resolution — sequential per reconciliation batch in
│                       # v1; a bounded worker pool for parallel transfers (Principle
│                       # VII) is a documented, deliberately deferred follow-up, not a
│                       # correctness requirement
├── transport/          # Transport interface
│   ├── ssh/            # SSH/SFTP implementation (+ sshtest/ in-process test server)
│   └── http/           # HTTP(S) implementation, chunked/resumable (+ httptest/)
├── daemon/             # process lifecycle, control socket, signal handling
├── errorlog/           # dedicated transfer-error record (FR-019/020/021), rotation
└── logging/            # log/slog setup

test/
└── integration/        # Transport contract tests, CLI<->daemon contract,
                         # end-to-end sync/checksum/conflict scenarios
```

Unit tests are colocated as `_test.go` files inside each `internal/...` package, per Go
convention — there is no separate top-level `tests/` tree for unit tests.

**Structure Decision**: Single project, Go-idiomatic layout (`cmd/` + `internal/`) as
mandated by the constitution's Additional Constraints. This is a deliberate departure
from the generic template's `src/{models,services,cli,lib}` + top-level `tests/` shape,
which is not how idiomatic Go projects are organized.

## Complexity Tracking

*No constitution violations were identified for this feature — this section is not
applicable.*
