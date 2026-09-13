---

description: "Task list for feature implementation"
---

# Tasks: Fix Re-Sync Duplication Loop & Improve Transfer Logging

**Input**: Design documents from `/specs/002-fix-resync-loop-logging/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md (all present)

**Tests**: Included and REQUIRED — constitution Principle III (Test-First, NON-NEGOTIABLE)
mandates a failing test before implementation for all new behavior. Every implementation
task below has a preceding test task; write and confirm-red each test before its paired
implementation task.

**Organization**: Tasks are grouped by user story (spec.md) to enable independent
implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (US1, US2)
- File paths are exact and repo-relative

---

## Phase 1: Setup

**Purpose**: Confirm a clean baseline before making any change (no new dependencies or
scaffolding are needed — this feature adds no new package, per plan.md's Structure
Decision).

- [ ] T001 Confirm baseline is green: run `go build ./cmd/syncgo`, `go vet ./...`,
      `gofmt -l .` (must print nothing), and `go test ./... -race -timeout 5m` from the
      repo root, per CLAUDE.md's Commands. Do not proceed until this passes.

**Checkpoint**: Repo builds and tests pass before any change is made.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The single low-level building block both this feature's `.part` handling
(User Story 1) and daemon wiring depend on — a shared, single source of truth for the
transfer-artifact suffix, replacing the literal `".part"` currently hardcoded in
`internal/syncengine/transfer.go:53`.

**⚠️ CRITICAL**: T002 must be complete before any User Story 1 task.

- [ ] T002 Add an exported `PartSuffix = ".part"` constant to
      `internal/syncengine/transfer.go` (next to the `Transferer` type), and replace the
      literal `remotePath + ".part"` in `TransferFile` with
      `remotePath + PartSuffix`. No behavior change yet — this only establishes the
      single definition that T004 (engine cleanup), T006 (daemon ignore pattern), and
      T003/T005 tests will reference, per data-model.md's rule on the `.part`-suffix
      exclusion.

**Checkpoint**: `PartSuffix` exists and `transfer.go` compiles unchanged in behavior —
User Story 1 work can begin.

---

## Phase 3: User Story 1 - Large files sync once, without duplication (Priority: P1) 🎯 MVP

**Goal**: Stop the daemon's own `.part` transfer artifacts from ever being treated as
new/changed content by either device's scan, incremental reconcile, or filesystem
watcher — closing the duplication/ping-pong loop — and self-heal any `.part` artifacts
already left behind by the bug, without weakening the existing checksum-before-rename
guarantee.

**Independent Test**: Per quickstart.md §2 — run two paired daemons with a poll interval
shorter than a large file's transfer time; confirm the file lands exactly once on each
device with zero `.part`/duplicate leftovers across many elapsed cycles, and (quickstart
§3) confirm a manually-planted stale `.part` file is swept up on the next run while a
fresh one is left alone.

### Tests for User Story 1 ⚠️ (write first, confirm they FAIL before implementing)

- [ ] T003 [P] [US1] Add `TestNew_AlwaysExcludesPartSuffix` to a new file
      `internal/daemon/daemon_test.go`: build a `config.Config` with `Ignore: nil` (and,
      in a second table case, an explicit user `Ignore` list that does *not* include
      `.part`), call `daemon.New`, and assert `d.Engine.Ignore.Match("foo.txt"+syncengine.PartSuffix, false)`
      is `true` in both cases — proving the exclusion is unconditional, not dependent on
      user config (contracts/part-suffix-exclusion.md rule 1).
- [ ] T004 [P] [US1] Add three table-driven cases to `internal/syncengine/engine_test.go`:
      `TestScan_PartSuffixFile_NeverReportedAsTransfer` (a `name.bin.part` file in
      `Engine.Root` is never returned in `Scan`'s `transfers`/found set, regardless of
      how many times `Scan` runs), `TestScan_StalePartFile_RemovedFromDisk` (a
      `.part` file with `os.Chtimes` set more than 1 hour in the past is removed from
      disk by `Scan`), and `TestScan_FreshPartFile_NotRemoved` (a `.part` file with the
      current mtime survives `Scan` untouched) — per data-model.md's orphan-cleanup
      rule.
- [ ] T005 [US1] Add `TestTransferWithRetry_SkipsWhenPathAlreadyInFlight` to
      `internal/syncengine/retry_test.go`: using the real in-process SSH test transport
      (`sshtest`, matching this package's existing no-mocks convention), wrap it in a
      small test-local `delayingTransport` (mirrors the existing `rootedTransport`
      pattern in `transfer_test.go`) whose `SendFile` sleeps briefly before delegating;
      start `TransferWithRetry` for a path in one goroutine, and once it's observably
      in flight, call `TransferWithRetry` again for the *same* path from the test
      goroutine — assert the second call returns immediately without invoking
      `SendFile` a second time (e.g. via a call counter on the fake), then assert the
      first call still completes and verifies normally.

### Implementation for User Story 1

- [ ] T006 [US1] In `internal/daemon/daemon.go`'s `New` function, append
      `"*"+syncengine.PartSuffix` to the `patterns` slice (same unconditional-append
      block that already adds `stateDir+"/"`, `cfg.ErrorLog.Path`, and the config file
      path, around `daemon.go:86-97`) — makes T003 pass.
- [ ] T007 [US1] In `internal/syncengine/engine.go`'s `Scan`, inside the
      `filepath.WalkDir` callback, after computing `rel` and before the existing
      `d.IsDir()`/`Ignore.Match` branches: if `!d.IsDir()` and
      `strings.HasSuffix(rel, PartSuffix)`, stat the file's mtime and, if
      `time.Since(modTime) > partStaleThreshold` (new unexported constant,
      `1 * time.Hour`, per research.md §2/data-model.md), remove it via `os.Remove`
      (log-and-continue on error, never fail the scan); in either case (removed or
      still-fresh) `return nil` without adding it to `found` — makes T004 pass.
- [ ] T008 [US1] In `internal/syncengine/transfer.go`, add an unexported in-flight
      registry to `Transferer` (`inFlightMu sync.Mutex`, `inFlight map[string]struct{}`)
      and two unexported helper methods, `tryBeginTransfer(relPath string) bool` (returns
      false if already present, else inserts and returns true) and
      `endTransfer(relPath string)` (deletes the entry) — data-model.md's
      `InFlightTransfer` guard (fields beyond the path aren't needed for the guard
      itself; T010 adds the richer struct for progress logging).
- [ ] T009 [US1] In `internal/syncengine/retry.go`'s `TransferWithRetry`, call
      `tr.tryBeginTransfer(relPath)` before the attempt loop; if it returns `false`, log
      `"transfer skipped: already in flight"` (path, attempt) at `Warn` level and return
      a sentinel error (e.g. a new `ErrAlreadyInFlight` in `internal/syncengine`) without
      calling `TransferFile`; otherwise `defer tr.endTransfer(relPath)` around the
      existing loop — makes T005 pass.

**Checkpoint**: User Story 1 is fully functional and independently testable — run
quickstart.md §2 and §3 manually, and `go test ./internal/daemon/... ./internal/syncengine/... -race`.

---

## Phase 4: User Story 2 - Transfer visibility in logs (Priority: P2)

**Goal**: Every file transfer emits a start event, periodic progress while it's slow
enough to be worth watching, and a completion event (success or failure) carrying the
file name, checksum, and duration — sufficient to reconstruct what happened from logs
alone, without flooding logs for small/fast transfers.

**Independent Test**: Per quickstart.md §1/§2 — trigger a sync with a mix of small and
large files and confirm, from the JSON log stream alone, a `transfer started` line and a
terminal (`transfer verified` or `transfer failed after all retries`) line exist for
every file, `transfer progress` lines appear only for the large/slow one, and every line
carries the fields in contracts/transfer-log-events.md.

### Tests for User Story 2 ⚠️ (write first, confirm they FAIL before implementing)

- [ ] T010 [P] [US2] Add `TestTransferStartedFields` and `TestTransferProgressFields` to
      `internal/logging/logging_test.go`: assert the new helpers (T012) return the exact
      slog attribute sets documented in contracts/transfer-log-events.md (`path`,
      `direction`, `size_bytes`, `attempt` for start; `path`, `bytes_done`,
      `bytes_total`, `percent`, `elapsed_ms` for progress, with `percent` clamped to
      [0,100] when `bytes_done` would otherwise exceed `bytes_total`).
- [ ] T011 [US2] Add two cases to `internal/syncengine/transfer_test.go`, using a
      `bytes.Buffer`-backed JSON logger (`logging.New(&buf, "debug")`, matching this
      package's existing logger-construction pattern) and the real SSH test transport:
      `TestTransferFile_EmitsStartedAndVerifiedLogs` (a normal small-file transfer
      produces exactly one `transfer started` line and one `transfer verified` line,
      parsed from `buf`, with the fields from T010) and
      `TestTransferFile_SlowTransfer_EmitsProgressLogs` (using the `delayingTransport`
      helper from T005 with a delay long enough to cross one tick, assert at least one
      `transfer progress` line appears between them, and that a transfer finishing
      before the first tick — the existing fast-path test,
      `TestTransferFile_VerifiesAndMarksSynced` — still emits zero `transfer progress`
      lines).
- [ ] T012 [US2] Add `TestTransferWithRetry_FailureLogIncludesDuration` to
      `internal/syncengine/retry_test.go`: assert the final `"transfer failed after all
      retries"` log line (existing test fixture from
      `TestTransferWithRetry_ChecksumMismatch_RetriesThenMarksFailed`) now also carries
      a `duration_ms` field greater than zero.

### Implementation for User Story 2

- [ ] T013 [P] [US2] Add `TransferStartedFields(path, direction string, sizeBytes int64,
      attempt int) []any` and `TransferProgressFields(path string, bytesDone,
      bytesTotal int64, elapsed time.Duration) []any` to `internal/logging/logging.go`,
      following the existing `TransferFields` shape (`percent` computed and clamped to
      [0,100] inside the helper) — makes T010 pass.
- [ ] T014 [US2] In `internal/syncengine/transfer.go`'s `TransferFile`: log `"transfer
      started"` (via T013's `TransferStartedFields`) immediately before calling
      `tr.Transport.SendFile`; start a `time.Ticker` (2 seconds) in a goroutine that,
      on each tick, calls `tr.Transport.RemoteFileSize(ctx, tempRemote)` and logs
      `"transfer progress"` (via `TransferProgressFields`) if the file still exists
      remotely; stop the ticker (and the goroutine) via a `defer` immediately after
      `SendFile` returns, before checksum verification — makes T011 pass.
- [ ] T015 [US2] In `internal/syncengine/retry.go`: record `startedAt := time.Now()` at
      the top of `TransferWithRetry`, and pass `time.Since(startedAt)` through to
      `markFailed` (extend its signature, or compute and log alongside its existing call
      site) so the final `"transfer failed after all retries"` line includes
      `duration_ms` — makes T012 pass.

**Checkpoint**: User Stories 1 AND 2 both work independently — run
`go test ./internal/logging/... ./internal/syncengine/... -race` and quickstart.md §1/§2's
log inspection steps.

---

## Phase 5: Polish & Cross-Cutting Concerns

**Purpose**: End-to-end confidence that the fix holds across the real transport/process
boundary the bug was reported on, not just at the unit level.

- [ ] T016 [P] Add `test/integration/us4_resync_dedup_test.go`: two in-process paired
      daemons (mirroring the setup in `test/integration/us1_daemon_test.go`/
      `us3_daemon_test.go`), bidirectional mode, a poll interval shorter than a
      deliberately slow/large test file's transfer time; assert exactly one final copy
      lands on each side with no `*.part`/duplicate-suffix files left in either tree
      after settling (spec.md SC-001, SC-002, SC-005), and that a pre-planted stale
      `.part` file (`os.Chtimes` backdated) is gone after one `RunOnce` while a fresh one
      survives it (SC-006).
- [ ] T017 [P] Add `test/integration/us5_transfer_logging_test.go`: one daemon
      transferring a mix of a small and an artificially slow large file, asserting via a
      captured JSON log stream that every transferred file has a `transfer started` line
      and exactly one terminal line, the slow file has `transfer progress` lines and the
      fast one has none, and every line's fields match
      contracts/transfer-log-events.md (spec.md SC-003, SC-004).
- [ ] T018 Run the full quickstart.md validation guide end-to-end (§1, §2, §3) and the
      full suite once more — `go vet ./...`, `gofmt -l .`, `go test ./... -race -timeout 5m`
      — to confirm nothing regressed outside this feature's own tests.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies — start immediately.
- **Foundational (Phase 2)**: Depends on Setup — BLOCKS User Story 1 (T002 is a direct
  prerequisite of T004, T006, T007).
- **User Story 1 (Phase 3)**: Depends on Foundational. Independent of User Story 2.
- **User Story 2 (Phase 4)**: Depends only on Setup (Phase 1) — does not depend on
  Phase 2 or Phase 3. Listed second because it's P2, but could be implemented first or
  in parallel by a second developer.
- **Polish (Phase 5)**: Depends on both User Story 1 and User Story 2 being complete
  (T016 exercises US1, T017 exercises US2, T018 exercises both).

### Within Each User Story

- Tests (T003-T005, T010-T012) MUST be written and confirmed failing before their
  paired implementation task (T006-T009, T013-T015).
- T008 (in-flight registry fields) before T009 (wiring it into `TransferWithRetry`).
- T013 (logging helpers) before T014/T015 (call sites that use them).

### Parallel Opportunities

- T003 and T004 (different files: `internal/daemon/daemon_test.go` vs.
  `internal/syncengine/engine_test.go`) can run in parallel.
- T010 (`internal/logging/logging_test.go`) can run in parallel with any US1 task —
  User Story 2 has no dependency on User Story 1.
- T013 is `[P]` (`internal/logging/logging.go`, independent of every other in-progress
  file in this feature).
- T016 and T017 (different files) can run in parallel once their respective stories are
  done.

---

## Parallel Example: User Story 1

```bash
# Launch US1's tests together (different files):
Task: "Add TestNew_AlwaysExcludesPartSuffix to internal/daemon/daemon_test.go"
Task: "Add Scan .part-file test cases to internal/syncengine/engine_test.go"
```

## Parallel Example: Foundational vs. User Story 2

```bash
# T002 (Foundational, blocks US1) and T010/T013 (US2, independent) can proceed together:
Task: "Add PartSuffix constant to internal/syncengine/transfer.go"
Task: "Add TransferStartedFields/TransferProgressFields tests to internal/logging/logging_test.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1: Setup (T001).
2. Phase 2: Foundational (T002) — blocks US1.
3. Phase 3: User Story 1 (T003-T009).
4. **STOP and VALIDATE**: quickstart.md §2 and §3 manually, plus
   `go test ./internal/daemon/... ./internal/syncengine/... -race`. This alone resolves
   the reported bug (duplication/ping-pong loop) — User Story 2 is a pure logging
   enhancement layered on top.

### Incremental Delivery

1. Setup + Foundational → ready.
2. User Story 1 → validate independently → this is the MVP fix for the reported bug.
3. User Story 2 → validate independently → adds the requested log visibility.
4. Phase 5 → integration-level confidence across both stories together.

### Parallel Team Strategy

Because User Story 2 depends only on Setup (not on Foundational or User Story 1), two
developers can work simultaneously after T001: one on T002 → US1 (T003-T009), the other
on US2 (T010-T015) directly — they touch different functions within shared files
(`transfer.go`, `retry.go`) but not the same lines, so keep commits small and rebase
frequently to avoid merge friction on those two files specifically.

---

## Notes

- [P] tasks = different files (or, within `transfer.go`/`retry.go`, called out
  explicitly above where two stories touch the same file on different functions —
  treat those as sequential within that file even though the stories are otherwise
  independent).
- Every test task must be run and observed failing before its paired implementation
  task is started (constitution Principle III).
- Commit after each task or logical group.
- Stop at either story's checkpoint to validate independently before continuing.
