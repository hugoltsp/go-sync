---

description: "Task list for LAN Directory Sync implementation"
---

# Tasks: LAN Directory Sync

**Input**: Design documents from `/specs/001-lan-directory-sync/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: Included and REQUIRED — the project constitution's Principle III (Test-First,
NON-NEGOTIABLE) and Principle IV (Integration Testing) mandate a failing test before each
implementation task and real (non-mocked) integration/contract tests at every boundary.

**Organization**: Tasks are grouped by user story (spec.md priorities P1/P2/P3) to enable
independent implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks)
- **[Story]**: Which user story this task belongs to (US1, US2, US3)
- File paths below follow the layout fixed in plan.md (`cmd/syncgo/`, `internal/...`,
  `test/integration/`)

## Phase 1: Setup

**Purpose**: Project initialization and basic structure

- [ ] T001 Create project structure per plan.md: `cmd/syncgo/`, `internal/{cli,config,watcher,index,checksum,syncengine,transport/ssh,transport/http,daemon,errorlog,logging}/`, `test/integration/`
- [ ] T002 Initialize `go.mod` (module path, Go 1.23) and add pinned dependencies (`golang.org/x/crypto`, `github.com/pkg/sftp`, `github.com/fsnotify/fsnotify`, `github.com/spf13/cobra`, `gopkg.in/yaml.v3`) — depends on T001
- [ ] T003 [P] Configure `.golangci.yml` and a lint script (e.g. `scripts/lint.sh`) running `gofmt -l .`, `go vet ./...`, `golangci-lint run` per the constitution's build-pipeline gate

**Checkpoint**: Repository builds an empty binary; lint/format tooling runs clean on it.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Infrastructure every user story depends on — none of the three stories can
be demonstrated without config, a working transport, an index, and checksums.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [ ] T004 Implement `PairedDirectory` config struct + `yaml.v3` load/validate/defaults (data-model.md) in `internal/config/config.go`
- [ ] T005 [P] Implement `syncgo init` command (writes `syncgo.yaml`, refuses to overwrite an existing one) in `internal/cli/init.go`, wired into `cmd/syncgo/main.go` — depends on T004
- [ ] T006 [P] Implement `internal/logging` package (`log/slog` setup, structured field helpers including checksum + verification result) in `internal/logging/logging.go`
- [ ] T007 [P] Implement `internal/checksum` package: SHA-256 integrity hash function, plus a detection-hash helper that recomputes a content hash only when `(size, modTime)` differ from the last recorded values (FR-002; data-model.md `FileRecord.DetectionHash`) — kept as two distinct functions per constitution Principle VI in `internal/checksum/checksum.go`
- [ ] T008 Implement `internal/index` package: `FileRecord` type (including `DetectionHash` distinct from `IntegrityChecksum`), atomic JSON read/write (data-model.md) in `internal/index/index.go` — depends on T007
- [ ] T009 [P] Define the `Transport` interface (contracts/transport.md) in `internal/transport/transport.go`
- [ ] T010 [P] Define sentinel/typed transport errors (`ErrChecksumMismatch`, `ErrConnection`, `ErrIO`) in `internal/transport/errors.go`
- [ ] T011 [P] Write the shared Transport contract test suite (table-driven, parameterized by implementation, including a resumed-transfer case) in `test/integration/transport_contract_test.go` — depends on T009, T010; MUST fail (no registered implementation) until T012
- [ ] T012 Implement SSH/SFTP transport (key-pair auth, `known_hosts` verification, resumable send/receive) in `internal/transport/ssh/ssh.go`, registered in T011's suite — depends on T009, T010, T011

**Checkpoint**: Foundation ready — user story implementation can now begin.

---

## Phase 3: User Story 1 - Automatic mirrored sync between two paired devices (Priority: P1) 🎯 MVP

**Goal**: Two paired devices stay mirrored automatically — creates, edits, deletes, and
renames on one side show up on the other, files are only ever marked synced after their
checksum verifies, and the first pairing produces a full initial mirror.

**Independent Test**: Pair two devices via SSH, start `syncgo daemon start` on both,
create/edit/delete/rename files on one side and observe them on the other without any
extra command; confirm the very first pairing already produced a complete mirror.

### Tests for User Story 1 ⚠️

> Write these tests FIRST; confirm they fail before implementing.

- [ ] T013 [P] [US1] Integration test: first pairing produces a full initial mirror (Acceptance Scenario 3) in `test/integration/initial_sync_test.go`
- [ ] T014 [P] [US1] Integration test: watch-mode create/edit propagates within a few seconds (Acceptance Scenario 1, SC-001) in `test/integration/watch_propagation_test.go`
- [ ] T015 [P] [US1] Integration test: delete propagates, and a content-unchanged rename propagates as a single rename, never delete+create (Acceptance Scenario 2, FR-001) in `test/integration/rename_delete_test.go`
- [ ] T016 [P] [US1] Integration test: files matching an exclusion pattern are never transferred (Acceptance Scenario 4, SC-008) in `test/integration/ignore_patterns_test.go`
- [ ] T017 [P] [US1] Unit test: an exclusion-status change (pattern edit or matching rename) applies prospectively only, never retroactively (FR-005) in `internal/watcher/ignore_test.go`

### Implementation for User Story 1

- [ ] T018 [P] [US1] Implement fsnotify-based watcher with per-path debounce in `internal/watcher/watcher.go`
- [ ] T019 [P] [US1] Implement gitignore-style ignore-pattern matcher with prospective-only semantics in `internal/watcher/ignore.go` — depends on T017
- [ ] T020 [US1] Implement sync-engine change detection per data-model.md's algorithm — size/mtime as a cheap pre-filter, `DetectionHash` comparison as the actual change decision (FR-002); classify create/modify/delete/rename — in `internal/syncengine/engine.go` — depends on T008, T018, T007
- [ ] T021 [US1] Implement rename-preserving propagation (path update only when content is unchanged) in `internal/syncengine/rename.go` — depends on T020
- [ ] T022 [US1] Implement the initial full-sync pass in `internal/syncengine/initial_sync.go` — depends on T020
- [ ] T023 [US1] Implement transfer-then-verify: send/receive via `Transport`, recompute the destination checksum from disk, mark `FileRecord` synced only on a match (FR-009) in `internal/syncengine/transfer.go` — depends on T012, T020
- [ ] T024 [P] [US1] Implement HTTP(S) transport (TLS-only, mTLS or bearer-token auth, chunked resumable send/receive) in `internal/transport/http/http.go`, registered in T011's suite — depends on T009, T010, T011
- [ ] T025 [US1] Implement `syncgo daemon start` (watch/poll/manual trigger dispatch, graceful shutdown via `context.Context` cancellation) in `internal/cli/daemon.go` + `internal/daemon/daemon.go` — depends on T020, T022
- [ ] T026 [US1] Wire structured logging (per-file checksum + verification result) into the transfer flow — depends on T006, T023

**Checkpoint**: User Story 1 is fully functional and independently testable (MVP).

---

## Phase 4: User Story 2 - On-demand sync and status control (Priority: P2)

**Goal**: Run a single sync without a background daemon, and inspect sync status
(pending/failed/last-sync-time) whether or not a daemon is running.

**Independent Test**: With no daemon running, run `syncgo sync` once and confirm it
fully syncs and exits; run `syncgo status` at any time and confirm it accurately reports
state.

### Tests for User Story 2 ⚠️

- [ ] T027 [P] [US2] Integration test: `syncgo sync` completes one pass and exits without leaving a daemon running (Acceptance Scenario 1) in `test/integration/onetime_sync_test.go`
- [ ] T028 [P] [US2] Integration test: running sync again with no changes produces zero transfers (Acceptance Scenario 2, FR-013, SC-003), including the case where a file's mtime is bumped (e.g. via `touch`) with content left byte-identical — the `DetectionHash` comparison must recognize this as unchanged and still produce zero transfers (FR-002; data-model.md's change-detection algorithm) — in `test/integration/idempotent_sync_test.go`
- [ ] T029 [P] [US2] Integration test: `syncgo status` reports last sync time/pending/errors correctly with and without a running daemon (Acceptance Scenario 3) in `test/integration/status_test.go`
- [ ] T030 [P] [US2] Contract test for the daemon control protocol (`status`/`stop`/`restart` JSON shapes, contracts/daemon-control.md) in `test/integration/daemon_control_test.go`

### Implementation for User Story 2

- [ ] T031 [US2] Implement the daemon control server (Unix socket/named pipe, PID file, `status`/`stop`/`restart` handlers) in `internal/daemon/control.go` — depends on T025
- [ ] T032 [US2] Implement the daemon control client used by CLI commands in `internal/daemon/client.go` — depends on T031
- [ ] T033 [US2] Implement `syncgo sync` (one full pass, then exit) in `internal/cli/sync.go` — depends on T020, T022, T023
- [ ] T034 [US2] Implement `syncgo status` with `--json` and an on-disk-index fallback when no daemon is reachable in `internal/cli/status.go` — depends on T032, T008
- [ ] T035 [P] [US2] Implement `syncgo config show|set` with secret redaction (FR-018) in `internal/cli/config.go` — depends on T004

**Checkpoint**: User Stories 1 and 2 both work independently.

---

## Phase 5: User Story 3 - Safe behavior under failure and conflicting edits (Priority: P3)

**Goal**: Checksum-verified transfers retry automatically and fail loudly (never
silently) when retries are exhausted; dropped connections reconnect and resume without
corrupting data; same-file conflicts resolve per policy; failures are recorded in a
dedicated, self-excluding error log.

**Independent Test**: Force a transfer to fail (drop the connection or corrupt the
transfer) and confirm automatic retry, then a clear terminal failure after the retry
limit; separately, edit the same file on both sides and confirm conflict resolution
without data loss or a crash.

### Tests for User Story 3 ⚠️

- [ ] T036 [P] [US3] Integration test: a checksum-mismatched transfer retries automatically with backoff up to a configured limit (Acceptance Scenario 2) in `test/integration/retry_backoff_test.go`
- [ ] T037 [P] [US3] Integration test: after retries are exhausted, the failure is visible in status and the file is never marked synced (Acceptance Scenario 3, FR-011) in `test/integration/terminal_failure_test.go`
- [ ] T038 [P] [US3] Integration test: a connection dropped mid-transfer reconnects and resumes automatically, never leaving a partial file marked synced (Acceptance Scenario 4, FR-012/FR-014) in `test/integration/reconnect_resume_test.go`
- [ ] T039 [P] [US3] Integration test: the same file edited on both sides resolves per the configured conflict strategy without data loss or a crash (Acceptance Scenario 5, SC-007) in `test/integration/conflict_resolution_test.go`
- [ ] T040 [P] [US3] Integration test: a transfer failure writes a dedicated error-record entry (timestamp, path, error type) that is itself never synced and never triggers its own sync cycle (Acceptance Scenario 6, FR-019/020/021) in `test/integration/error_record_test.go`
- [ ] T041 [P] [US3] Integration test: no credential or secret ever appears in plaintext across logs, status output, or config (Acceptance Scenario 7, SC-005) in `test/integration/no_plaintext_secrets_test.go`

### Implementation for User Story 3

- [ ] T042 [US3] Implement retry-with-backoff on checksum mismatch, capped at a configurable max attempts (FR-010) in `internal/syncengine/retry.go` — depends on T023
- [ ] T043 [US3] Implement terminal-failure handling: mark `FileRecord` failed and surface it explicitly after max attempts (FR-011) in `internal/syncengine/retry.go` — depends on T042
- [ ] T044 [US3] Implement automatic reconnect-with-backoff on a dropped `Transport` connection (FR-012) in `internal/syncengine/reconnect.go` — depends on T012, T024
- [ ] T045 [US3] Implement conflict detection and resolution (`latest_wins` default, `keep_both` alternate) in `internal/syncengine/conflict.go` — depends on T020
- [ ] T046 [US3] Implement `internal/errorlog` package: dedicated rotating error record, unconditionally excluded from sync, whose own writes never trigger a sync cycle in `internal/errorlog/errorlog.go` — depends on T018
- [ ] T047 [US3] Wire error-log writes into the retry/terminal-failure/reconnect paths — depends on T042, T043, T044, T046
- [ ] T048 [US3] Audit all logging/status/config-show code paths to guarantee secret redaction (FR-018) in `internal/logging/`, `internal/cli/config.go` — depends on T006, T035

**Checkpoint**: All three user stories are independently functional.

---

## Phase 6: Polish & Cross-Cutting Concerns

- [ ] T049 [P] Add godoc comments (beginning with the identifier's own name) to every exported identifier across `internal/` and `cmd/syncgo/`
- [ ] T050 [P] Large individual file (20GB+) transfer-and-resume soak test across both transports (SC-009) in `test/integration/large_file_test.go`
- [ ] T051 [P] Run the full `quickstart.md` validation walkthrough end-to-end and fix any gaps it surfaces
- [ ] T052 Final repo-wide `gofmt -l .`, `go vet ./...`, `golangci-lint run` pass; fix any findings
- [ ] T053 [P] Add a top-level `README.md` with build and usage instructions
- [ ] T054 [P] Many-files scale test: populate a paired directory with a few thousand files, confirm initial sync, watch-mode detection, and status queries all stay responsive (no full-directory rescan stalls, per constitution Principle VII) in `test/integration/large_directory_test.go` (SC-009)
- [ ] T055 [P] Implement and test `push`/`pull` direction semantics (FR-003): `push` propagates only local→remote changes, `pull` propagates only remote→local, each ignoring changes on the other side — expand `internal/syncengine/engine.go` and add `test/integration/direction_test.go` — depends on T020 (originally flagged in data-model.md as "not modeled further" and in `/speckit-analyze` finding E2)
- [ ] T056 [P] Implement and test `poll` trigger mode (FR-004): periodic re-scan on `PollInterval` instead of relying on fsnotify events — expand `internal/cli/daemon.go`/`internal/daemon/daemon.go` and add `test/integration/poll_trigger_test.go` — depends on T025 (`/speckit-analyze` finding E3)
- [ ] T057 Add a CI workflow (e.g. `.github/workflows/ci.yml`) running `gofmt -l .`, `go vet ./...`, `golangci-lint run`, and `go test ./...` on every pull request, automating the constitution's build-pipeline gate (`/speckit-analyze` finding E4)
- [ ] T058 [P] Update `spec.md`'s Assumptions to explicitly note that `manual` conflict resolution is out of scope for v1 (only `latest_wins` and `keep_both` are supported), matching the decision already recorded in `research.md`/`data-model.md` (`/speckit-analyze` finding F1)
- [ ] T059 [P] Expand T023's implementation to explicitly name the `.part`-temp-file-then-rename write path it must use to satisfy FR-014, rather than leaving that mechanism implicit (`/speckit-analyze` finding C1)
- [ ] T060 [P] Fix cosmetic Markdown alignment in `plan.md`'s `internal/` tree diagram (trailing whitespace on the `syncengine/`, `errorlog/`, `logging/` lines) (`/speckit-analyze` finding F2)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies — start immediately.
- **Foundational (Phase 2)**: Depends on Setup — BLOCKS all user stories.
- **User Story 1 (Phase 3)**: Depends on Foundational only.
- **User Story 2 (Phase 4)**: Depends on Foundational; T031/T033/T034 additionally depend on US1's daemon (T025) and transfer (T020/T022/T023) tasks, since "sync on demand" and "daemon status" both drive the same underlying engine — but US2 remains a separate, independently demonstrable increment on top of US1.
- **User Story 3 (Phase 5)**: Depends on Foundational; its retry/reconnect tasks (T042, T044) depend on US1's transfer/transport tasks (T023, T012, T024).
- **Polish (Phase 6)**: Depends on all three user stories being complete.

### Parallel Opportunities

- T003 can run alongside T001/T002 once the directories they touch don't overlap.
- Within Foundational: T005, T006, T007, T009, T010, T011 are all `[P]` (distinct files).
- Within US1: all five tests (T013-T017) are `[P]`; T018/T019/T024 are `[P]` implementation tasks.
- Within US2: all four tests (T027-T030) are `[P]`; T035 is a `[P]` implementation task.
- Within US3: all six tests (T036-T041) are `[P]`.
- Once Foundational (Phase 2) is done, US1, US2, and US3 test-writing can start in parallel across contributors — their implementation tasks have the cross-story dependencies noted above.

---

## Parallel Example: User Story 1

```bash
# Tests for User Story 1, launched together:
Task: "Integration test: full initial mirror in test/integration/initial_sync_test.go"
Task: "Integration test: watch-mode propagation in test/integration/watch_propagation_test.go"
Task: "Integration test: delete/rename propagation in test/integration/rename_delete_test.go"
Task: "Integration test: ignore patterns in test/integration/ignore_patterns_test.go"
Task: "Unit test: prospective-only ignore semantics in internal/watcher/ignore_test.go"

# Implementation tasks with no cross-dependency, launched together:
Task: "fsnotify watcher in internal/watcher/watcher.go"
Task: "Ignore-pattern matcher in internal/watcher/ignore.go"
Task: "HTTP(S) transport in internal/transport/http/http.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup
2. Complete Phase 2: Foundational (CRITICAL — blocks all stories)
3. Complete Phase 3: User Story 1
4. **STOP and VALIDATE**: run User Story 1's Independent Test manually (or via T013-T017)
5. Demo the MVP: two paired directories mirroring automatically over SSH

### Incremental Delivery

1. Setup + Foundational → foundation ready (config, index, checksum, SSH transport, logging)
2. + User Story 1 → automatic mirrored sync (MVP)
3. + User Story 2 → on-demand sync and status control
4. + User Story 3 → retries, reconnects, conflict handling, dedicated error log
5. + Polish → godoc, README, 20GB soak test, many-files scale test, direction/poll coverage, CI workflow, doc-consistency fixes, full quickstart validation, final lint pass

### Parallel Team Strategy

With multiple contributors: complete Setup + Foundational together first (it blocks
everything); then one contributor can take US1's watcher/ignore/HTTP-transport tasks
while another takes US2's daemon-control/CLI tasks once US1's core transfer path (T020,
T023) lands, since US2 and US3 both build on it.

---

## Notes

- Tests are REQUIRED here (constitution Principle III/IV) — every implementation task
  above has a corresponding test task that must be written and failing first.
- `[P]` tasks touch different files with no unmet dependency.
- Commit after each task or logical group.
- Stop at any checkpoint to validate a story independently before continuing.
