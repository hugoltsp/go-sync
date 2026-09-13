# Implementation Plan: Fix Re-Sync Duplication Loop & Improve Transfer Logging

**Branch**: `002-fix-resync-loop-logging` | **Date**: 2026-09-13 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/002-fix-resync-loop-logging/spec.md`

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

The daemon's own `.part` transfer artifacts (`internal/syncengine/transfer.go:53`) are
currently indistinguishable from real content once the destination writer places them
inside the paired directory, so a device's own `Scan`/`Reconcile`/fsnotify watcher picks
them up as new/changed and, in bidirectional mode, pushes them back to the peer — which
writes *its own* `.part` suffix on top, repeating indefinitely and leaving duplicate
artifacts behind (the reported bug). The fix is to make `watcher.IgnoreMatcher` — the
single mechanism already gating all three of those code paths — unconditionally exclude
the `*.part` suffix, the same way it already excludes the `.syncgo` state dir, the error
log, and the config file. Layered on top: an age-gated cleanup pass (folded into
`Engine.Scan`) that removes orphaned `.part` files already left behind by the bug, and a
lightweight in-memory in-flight-transfer guard in `Transferer` to stop a one-shot
`syncgo sync` from racing a running daemon on the same path. Separately, transfer
start/progress/completion events are added to the existing structured log stream
(`log/slog`), with progress obtained by polling the peer's `.part` file size rather than
changing the `Transport` interface; completion events (success and failure alike) carry
a duration, and the same started/completion events are also wired into conflict
resolution's pull path (`conflict.go`), which previously logged nothing at all. See
research.md (including its post-analysis addendum, §6) for the full decision record.

## Technical Context

**Language/Version**: Go 1.26.0 toolchain (module requires 1.23+, per go.mod)

**Primary Dependencies**: Standard library (`log/slog`, `sync`, `time`, `path/filepath`)
plus already-vendored `github.com/fsnotify/fsnotify` (watcher). No new dependency is
introduced by this feature.

**Storage**: `internal/index`'s single atomically-written JSON file per paired directory
— unchanged schema (research.md §5); no database.

**Testing**: `go test` (table-driven, `TestX_ConditionY_ResultZ`), unit tests colocated
per package, integration tests under `test/integration` using real in-process SSH/HTTPS
servers (`sshtest/`, `httptest/`) — no mocks, per existing project convention.

**Target Platform**: Cross-platform (Linux, macOS, Windows) — no new platform-specific
code introduced (file mtime/removal via stdlib `os`, already used cross-platform
elsewhere in the codebase).

**Project Type**: Single Go module — CLI (`cmd/syncgo`) + daemon, both thin callers over
`internal/` library packages (existing structure, unchanged).

**Performance Goals**: No new full-tree walk (cleanup rides the walk `Engine.Scan`
already performs every cycle); progress polling is one `RemoteFileSize` call per 2s tick
per active transfer — negligible relative to the transfer itself.

**Constraints**: Must not weaken constitution Principle VI (rename-to-final-name only
after checksum verification stays untouched); must not modify the `transport.Transport`
interface (keeps `contracts/transport.md` and its contract test suite, plus both
transport implementations, out of this change's blast radius — research.md §4).

**Scale/Scope**: Matches the existing project's stated scale (up to several thousand
files per paired directory; individual files up to tens of GB, per `transfer.go`'s
existing resume-support comments). No change to that envelope.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Assessment |
|---|---|
| I. Library-First | PASS — all new logic lives in `internal/syncengine` (ignore-rule wiring point, cleanup, in-flight guard, progress logging hook) and `internal/daemon` (always-excluded pattern list); no logic added to `cmd/syncgo` that isn't also a library call. |
| II. CLI & Daemon Interface | PASS — the fix and cleanup run inside `RunOnce`, already shared by `syncgo sync` and the daemon loop; no new CLI surface is required (Clarifications 2026-09-13 explicitly scoped progress visibility to logs only, not a new `syncgo status` field). |
| III. Test-First | PASS (gate on tasks/implementation) — tasks.md must sequence a failing test before each of: `.part` exclusion in Scan/Reconcile/Watcher, stale-artifact cleanup, the in-flight guard, and each new log event. |
| IV. Integration Testing | PASS — the two-peer ping-pong/duplication scenario (User Story 1) and the log-event shape (User Story 2) both need `test/integration` coverage per quickstart.md, since the bug is a cross-device seam issue by nature. |
| V. Observability, Simplicity & Idiomatic Go | PASS — this feature *is* the observability improvement (structured `transfer started`/`progress`/`verified`/`failed` events); design avoids new abstractions (no new interfaces, no new config knobs) per YAGNI/KISS — see research.md's rejected alternatives. |
| VI. Data Consistency & Integrity (highest priority) | PASS — rename-after-verify is untouched; cleanup only ever removes files matching the `.part` suffix rule (never an indexed/tracked file) and only once stale, specifically to avoid destructively interfering with a peer's legitimate in-flight write (research.md §2). |
| VII. Performance (subordinate to VI) | PASS — cleanup adds no new tree walk; progress polling is bounded and stops with the transfer; the in-flight guard is O(1) per transfer. Nothing here trades away a Principle VI guarantee for speed. |

No violations — Complexity Tracking is not needed.

## Project Structure

### Documentation (this feature)

```text
specs/002-fix-resync-loop-logging/
├── plan.md               # This file (/speckit-plan command output)
├── research.md           # Phase 0 output
├── data-model.md         # Phase 1 output
├── quickstart.md         # Phase 1 output
├── contracts/            # Phase 1 output
│   ├── part-suffix-exclusion.md
│   └── transfer-log-events.md
└── tasks.md              # Phase 2 output (/speckit-tasks command)
```

### Source Code (repository root)

Existing single-module Go project layout (`cmd/syncgo` + `internal/`); no new
directories. Files this feature touches:

```text
internal/daemon/
└── daemon.go             # append "*.part" to the always-excluded pattern list

internal/syncengine/
├── engine.go              # fold stale-.part cleanup into Scan()'s walk
├── transfer.go            # emit "transfer started"/progress-ticker/completion events
│                          # (success completion gains duration_ms — research.md §6.1)
├── retry.go                # extend the exhausted-retries log line with duration_ms
├── conflict.go              # emit "transfer started"(direction=receive)/completion
│                          # events from pullRemote — no progress ticker (research.md §6.2)
├── engine_test.go          # new cases: .part excluded, stale cleanup, fresh .part kept
├── transfer_test.go        # new cases: in-flight guard, log event fields/shape
├── retry_test.go           # new case: failure log line carries duration_ms
└── conflict_test.go         # new case: pullRemote emits started + completion logs

internal/watcher/
└── watcher_test.go         # new case: Watcher never emits an Event for a "*.part" path
                           # (research.md §6.3 — closes the one call site left untested)

test/integration/
└── (extend an existing us1_/us3_ file, or add one) — two-peer duplication/ping-pong
    scenario (User Story 1, covering both poll and watch triggers — research.md §6.3)
    and end-to-end log-event assertions (User Story 2)
```

**Structure Decision**: Reuse the existing project structure exactly as documented in
CLAUDE.md's package dependency flow — no new packages, no new top-level directories. All
new behavior lands in `internal/syncengine` (where `Engine` and `Transferer` already
live) and a small, additive change in `internal/daemon` (where the always-excluded
pattern list is already built), consistent with Principle I (sync logic lives in
library packages, not the CLI/daemon entrypoints).

## Complexity Tracking

Not applicable — the Constitution Check above found no violations.
