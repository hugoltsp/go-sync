---

description: "Task list for feature implementation"
---

# Tasks: Fix Re-Sync Duplication Loop & Improve Transfer Logging

**Input**: Design documents from `/specs/002-fix-resync-loop-logging/`

**Prerequisites**: plan.md, spec.md, research.md (incl. §6 addendum), data-model.md,
contracts/, quickstart.md (all present)

**Tests**: Included and REQUIRED — constitution Principle III (Test-First, NON-NEGOTIABLE)
mandates a failing test before implementation for all new behavior. Every implementation
task below that introduces new behavior has a preceding test task; write and confirm-red
each test before its paired implementation task. (T002 is the one exception: a pure,
behavior-preserving rename of an existing literal to a named constant, with nothing new
to observe — see its own note below.)

**Organization**: Tasks are grouped by user story (spec.md) to enable independent
implementation and testing of each story.

**Revision note**: this version closes three gaps `/speckit-analyze` found in the first
pass — receive-direction transfers had no logging at all (T014/T018, new), the
fsnotify/watch-mode code path had no test coverage (T005, new; T019 broadened), and a
successful transfer's completion log was missing a duration field (T011/T012/T015/T016,
expanded). See research.md §6 for the decisions behind each. Task IDs below are a full
renumbering of the original list — no task from the first pass keeps its old ID.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (US1, US2)
- File paths are exact and repo-relative

---

## Phase 1: Setup

**Purpose**: Confirm a clean baseline before making any change (no new dependencies or
scaffolding are needed — this feature adds no new package, per plan.md's Structure
Decision).

- [X] T001 Confirm baseline is green: run `go build ./cmd/syncgo`, `go vet ./...`,
      `gofmt -l .` (must print nothing), and `go test ./... -race -timeout 5m` from the
      repo root, per CLAUDE.md's Commands. Do not proceed until this passes.

**Checkpoint**: Repo builds and tests pass before any change is made.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The single low-level building block User Story 1 depends on — a shared,
single source of truth for the transfer-artifact suffix, replacing the literal `".part"`
currently hardcoded in `internal/syncengine/transfer.go:53`.

**⚠️ CRITICAL**: T002 must be complete before any User Story 1 task.

- [X] T002 Add an exported `PartSuffix = ".part"` constant to
      `internal/syncengine/transfer.go` (next to the `Transferer` type), and replace the
      literal `remotePath + ".part"` in `TransferFile` with
      `remotePath + PartSuffix`. No behavior change (same string value) — this only
      establishes the single definition T004/T005 (tests), T007/T008 (engine cleanup +
      daemon ignore pattern implementation) all reference, per data-model.md's rule on
      the `.part`-suffix exclusion. No preceding test: this step changes no observable
      behavior, so there is nothing new for a test to fail on (Principle III targets
      *new behavior*); correctness is verified transitively by T003/T004's assertions.

**Checkpoint**: `PartSuffix` exists and `transfer.go` compiles unchanged in behavior —
User Story 1 work can begin.

---

## Phase 3: User Story 1 - Large files sync once, without duplication (Priority: P1) 🎯 MVP

**Goal**: Stop the daemon's own `.part` transfer artifacts from ever being treated as
new/changed content by either device's scan, incremental reconcile, or filesystem
watcher — closing the duplication/ping-pong loop in **both** poll and watch trigger
modes — and self-heal any `.part` artifacts already left behind by the bug, without
weakening the existing checksum-before-rename guarantee.

**Independent Test**: Per quickstart.md §2 — run two paired daemons with a poll interval
shorter than a large file's transfer time; confirm the file lands exactly once on each
device with zero `.part`/duplicate leftovers across many elapsed cycles, and (quickstart
§3) confirm a manually-planted stale `.part` file is swept up on the next run while a
fresh one is left alone. Also confirm the same holds under `trigger: watch` (T019).

### Tests for User Story 1 ⚠️ (write first, confirm they FAIL before implementing)

- [X] T003 [P] [US1] Add `TestNew_AlwaysExcludesPartSuffix` to a new file
      `internal/daemon/daemon_test.go`: build a `config.Config` with `Ignore: nil` (and,
      in a second table case, an explicit user `Ignore` list that does *not* include
      `.part`), call `daemon.New`, and assert `d.Engine.Ignore.Match("foo.txt"+syncengine.PartSuffix, false)`
      is `true` in both cases — proving the exclusion is unconditional, not dependent on
      user config (contracts/part-suffix-exclusion.md rule 1). Depends on T002.
- [X] T004 [P] [US1] Add three table-driven cases to `internal/syncengine/engine_test.go`:
      `TestScan_PartSuffixFile_NeverReportedAsTransfer` (a `name.bin`+`PartSuffix` file in
      `Engine.Root` is never returned in `Scan`'s `transfers`/found set, regardless of
      how many times `Scan` runs), `TestScan_StalePartFile_RemovedFromDisk` (a
      `.part` file with `os.Chtimes` set more than 1 hour in the past is removed from
      disk by `Scan`), and `TestScan_FreshPartFile_NotRemoved` (a `.part` file with the
      current mtime survives `Scan` untouched) — per data-model.md's orphan-cleanup
      rule. Depends on T002.
- [X] T005 [P] [US1] Add `TestWatcher_NeverEmitsEventForPartSuffixPath` to
      `internal/watcher/watcher_test.go`: create a `Watcher` over a temp dir with an
      `IgnoreMatcher` compiled from `[]string{"*"+syncengine.PartSuffix}` (matching what
      `daemon.New` now builds), trigger both a file *create* and a subsequent *write* to
      a path ending in `PartSuffix`, and assert `Events()` never emits anything for it
      within a short timeout — while a sibling non-`.part` file's event still comes
      through. Closes the one call site (research.md §1/§6.3) that previously had no
      test at all. Depends on T002.
- [X] T006 [US1] Add `TestTransferWithRetry_SkipsWhenPathAlreadyInFlight` to
      `internal/syncengine/retry_test.go`: using the real in-process SSH test transport
      (`sshtest`, matching this package's existing no-mocks convention), wrap it in a
      small test-local `delayingTransport` (mirrors the existing `rootedTransport`
      pattern in `transfer_test.go`) whose `SendFile` sleeps briefly before delegating;
      start `TransferWithRetry` for a path in one goroutine, and once it's observably
      in flight, call `TransferWithRetry` again for the *same* path from the test
      goroutine — assert the second call returns immediately without invoking
      `SendFile` a second time (e.g. via a call counter on the fake), then assert the
      first call still completes and verifies normally. (This `delayingTransport` helper
      is reused by T012 in User Story 2's phase.)

### Implementation for User Story 1

- [X] T007 [US1] In `internal/daemon/daemon.go`'s `New` function, append
      `"*"+syncengine.PartSuffix` to the `patterns` slice (same unconditional-append
      block that already adds `stateDir+"/"`, `cfg.ErrorLog.Path`, and the config file
      path, around `daemon.go:86-97`) — makes T003 pass, and (via the shared
      `IgnoreMatcher` instance also handed to `watcher.New`) makes T005 pass too.
- [X] T008 [US1] In `internal/syncengine/engine.go`'s `Scan`, inside the
      `filepath.WalkDir` callback, after computing `rel` and before the existing
      `d.IsDir()`/`Ignore.Match` branches: if `!d.IsDir()` and
      `strings.HasSuffix(rel, PartSuffix)`, stat the file's mtime and, if
      `time.Since(modTime) > partStaleThreshold` (new unexported constant,
      `1 * time.Hour`, per research.md §2/data-model.md), remove it via `os.Remove`
      (log-and-continue on error, never fail the scan); in either case (removed or
      still-fresh) `return nil` without adding it to `found` — makes T004 pass.
- [X] T009 [US1] In `internal/syncengine/transfer.go`, add an unexported in-flight
      registry to `Transferer` (`inFlightMu sync.Mutex`, `inFlight map[string]struct{}`)
      and two unexported helper methods, `tryBeginTransfer(relPath string) bool` (returns
      false if already present, else inserts and returns true) and
      `endTransfer(relPath string)` (deletes the entry) — data-model.md's
      `InFlightTransfer` guard.
- [X] T010 [US1] In `internal/syncengine/retry.go`'s `TransferWithRetry`, call
      `tr.tryBeginTransfer(relPath)` before the attempt loop; if it returns `false`, log
      `"transfer skipped: already in flight"` (path, attempt) at `Warn` level and return
      a sentinel error (e.g. a new `ErrAlreadyInFlight` in `internal/syncengine`) without
      calling `TransferFile`; otherwise `defer tr.endTransfer(relPath)` around the
      existing loop — makes T006 pass.

**Checkpoint**: User Story 1 is fully functional and independently testable — run
quickstart.md §2 and §3 manually (both poll and watch triggers), and
`go test ./internal/daemon/... ./internal/syncengine/... ./internal/watcher/... -race`.

---

## Phase 4: User Story 2 - Transfer visibility in logs (Priority: P2)

**Goal**: Every file transfer — whether this device is sending (the normal push path) or
receiving (a conflict-resolution pull) — emits a start event, periodic progress while
it's slow enough to be worth watching (send-direction only, per research.md §6.2), and a
completion event carrying the file name, checksum, outcome, and duration, regardless of
whether it succeeded or failed. Sufficient to reconstruct what happened from logs alone,
without flooding logs for small/fast transfers.

**Independent Test**: Per quickstart.md §1/§2 — trigger a sync with a mix of small and
large files and confirm, from the JSON log stream alone, a `transfer started` line and a
terminal (`transfer verified` or `transfer failed after all retries`) line exist for
every file, every terminal line carries `duration_ms` regardless of outcome,
`transfer progress` lines appear only for the large/slow send, and every line carries the
fields in contracts/transfer-log-events.md. Additionally, trigger a same-file conflict
between two peers and confirm the pulled-down side logs a `direction="receive"`
started/completion pair.

### Tests for User Story 2 ⚠️ (write first, confirm they FAIL before implementing)

- [X] T011 [P] [US2] Add `TestTransferStartedFields`, `TestTransferProgressFields`, and
      `TestTransferFields_IncludesDuration` to `internal/logging/logging_test.go`: assert
      the new/updated helpers (T015) return the exact slog attribute sets documented in
      contracts/transfer-log-events.md — `path`, `direction`, `size_bytes`, `attempt` for
      start; `path`, `bytes_done`, `bytes_total`, `percent`, `elapsed_ms` for progress
      (`percent` clamped to [0,100] when `bytes_done` would otherwise exceed
      `bytes_total`); and `path`, `checksum`, `outcome`, `attempt`, `duration_ms` (> 0
      for a non-zero `elapsed`) for the extended `TransferFields`.
- [X] T012 [US2] Add three cases to `internal/syncengine/transfer_test.go`, using a
      `bytes.Buffer`-backed JSON logger (`logging.New(&buf, "debug")`, matching this
      package's existing logger-construction pattern) and the real SSH test transport:
      `TestTransferFile_EmitsStartedAndVerifiedLogs` (a normal small-file transfer
      produces exactly one `transfer started` line and one `transfer verified` line,
      parsed from `buf`, with the fields from T011, including `duration_ms > 0` on the
      `transfer verified` line), `TestTransferFile_SlowTransfer_EmitsProgressLogs`
      (using the `delayingTransport` helper from T006 with a delay long enough to cross
      one tick, assert at least one `transfer progress` line appears between them), and
      confirming the existing fast-path test (`TestTransferFile_VerifiesAndMarksSynced`)
      still emits zero `transfer progress` lines. Depends on T006 (shared
      `delayingTransport` helper) and T011 (field shapes).
- [X] T013 [US2] Add `TestTransferWithRetry_FailureLogIncludesDuration` to
      `internal/syncengine/retry_test.go`: assert the final `"transfer failed after all
      retries"` log line (existing test fixture from
      `TestTransferWithRetry_ChecksumMismatch_RetriesThenMarksFailed`) now also carries
      a `duration_ms` field greater than zero.
- [X] T014 [P] [US2] Add `TestPullRemote_EmitsStartedAndVerifiedLogs` to a new file
      `internal/syncengine/conflict_test.go`: using the same `bytes.Buffer`-backed JSON
      logger pattern as T012 and the real SSH test transport, exercise `latestWins`'s
      pull branch (remote newer than local) and assert exactly one `transfer started`
      line with `direction="receive"` and one `transfer verified` line with
      `duration_ms > 0` are emitted, and that **no** `transfer progress` line ever
      appears for it (research.md §6.2). Depends on T011 (field shapes).

### Implementation for User Story 2

- [X] T015 [P] [US2] In `internal/logging/logging.go`: add
      `TransferStartedFields(path, direction string, sizeBytes int64, attempt int) []any`
      and `TransferProgressFields(path string, bytesDone, bytesTotal int64, elapsed
      time.Duration) []any` (percent computed and clamped to [0,100] inside the helper),
      following the existing `TransferFields` shape; and extend `TransferFields`'s own
      signature with a new `elapsed time.Duration` parameter that adds a `duration_ms`
      attribute to its returned slice — makes T011 pass. This is a breaking signature
      change to an existing function with exactly one call site today
      (`transfer.go:101`); T016 updates that call site in the same change.
- [X] T016 [US2] In `internal/syncengine/transfer.go`'s `TransferFile`: record
      `startedAt := time.Now()` and log `"transfer started"` (via T015's
      `TransferStartedFields`, `direction="send"`) immediately before calling
      `tr.Transport.SendFile`; start a `time.Ticker` (2 seconds) in a goroutine that, on
      each tick, calls `tr.Transport.RemoteFileSize(ctx, tempRemote)` and logs
      `"transfer progress"` (via `TransferProgressFields`) if the file still exists
      remotely; stop the ticker (and the goroutine) via a `defer` immediately after
      `SendFile` returns, before checksum verification; update the existing
      `logging.TransferFields` call at the end to pass `time.Since(startedAt)` — makes
      T012 pass.
- [X] T017 [US2] In `internal/syncengine/retry.go`: record `startedAt := time.Now()` at
      the top of `TransferWithRetry`, and pass `time.Since(startedAt)` through to
      `markFailed` (extend its signature) so the final `"transfer failed after all
      retries"` line includes `duration_ms` — makes T013 pass.
- [X] T018 [P] [US2] In `internal/syncengine/conflict.go`'s `pullRemote`: record
      `startedAt := time.Now()` and log `"transfer started"` (via T015's
      `TransferStartedFields`, `direction="receive"`, `attempt=1`) immediately before
      `tr.Transport.ReceiveFile`; after the checksum is computed and the record marked
      synced, log `"transfer verified"` via the extended `logging.TransferFields`
      (`outcome="success"`, `time.Since(startedAt)`) — makes T014 pass. No progress
      ticker (research.md §6.2).

**Checkpoint**: User Stories 1 AND 2 both work independently — run
`go test ./internal/logging/... ./internal/syncengine/... -race` and quickstart.md §1/§2's
log inspection steps, including the conflict-resolution pull scenario.

---

## Phase 5: Polish & Cross-Cutting Concerns

**Purpose**: End-to-end confidence that the fix holds across the real transport/process
boundary the bug was reported on, not just at the unit level.

- [X] T019 [P] Add `test/integration/us4_resync_dedup_test.go`: two in-process paired
      daemons (mirroring the setup in `test/integration/us1_daemon_test.go`/
      `us3_daemon_test.go`), bidirectional mode, a poll interval shorter than a
      deliberately slow/large test file's transfer time; assert exactly one final copy
      lands on each side with no `*.part`/duplicate-suffix files left in either tree
      after settling (spec.md SC-001, SC-002, SC-005), and that a pre-planted stale
      `.part` file (`os.Chtimes` backdated) is gone after one `RunOnce` while a fresh one
      survives it (SC-006). **Run the same scenario twice: once with `trigger: poll`,
      once with `trigger: watch`** (research.md §6.3) — both must show zero duplicates.
      The mechanism for "deliberately slow/large" must be specified in the test itself
      (e.g. a fixed synthetic file size chosen to reliably exceed one poll interval on
      CI hardware, or a small integration-local rate-limiting wrapper around the test
      transport/file writer) since `test/integration` cannot reach the unexported
      `delayingTransport` helper from `internal/syncengine`.
- [X] T020 [P] Add `test/integration/us5_transfer_logging_test.go`: one daemon
      transferring a mix of a small and an artificially slow large file (same
      slow-transfer mechanism as T019), asserting via a captured JSON log stream that
      every transferred file has a `transfer started` line and exactly one terminal
      line carrying `duration_ms`, the slow file has `transfer progress` lines and the
      fast one has none, and every line's fields match
      contracts/transfer-log-events.md (spec.md SC-003, SC-004).
- [X] T021 Run the full quickstart.md validation guide end-to-end (§1, §2, §3) and the
      full suite once more — `go vet ./...`, `gofmt -l .`, `go test ./... -race -timeout 5m`
      — to confirm nothing regressed outside this feature's own tests.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies — start immediately.
- **Foundational (Phase 2)**: Depends on Setup — BLOCKS User Story 1 (T002 is a direct
  prerequisite of T003, T004, T005, T007, T008).
- **User Story 1 (Phase 3)**: Depends on Foundational. Independent of User Story 2 in
  behavior; T012 (US2) has a test-infrastructure-only dependency on T006 (US1) — see
  below.
- **User Story 2 (Phase 4)**: Depends only on Setup (Phase 1) for its *implementation*
  tasks — does not depend on Phase 2 or Phase 3 functionally. T012 specifically reuses a
  test helper (`delayingTransport`) introduced by T006, so that one test task must follow
  T006 even though the behavior it tests does not depend on User Story 1.
- **Polish (Phase 5)**: Depends on both User Story 1 and User Story 2 being complete
  (T019 exercises US1 under both triggers, T020 exercises US2, T021 exercises both).

### Within Each User Story

- Tests (T003-T006, T011-T014) MUST be written and confirmed failing before their
  paired implementation task (T007-T010, T015-T018).
- T009 (in-flight registry fields) before T010 (wiring it into `TransferWithRetry`).
- T015 (logging helpers, including the extended `TransferFields`) before T016, T017,
  T018 (call sites that use them).
- T016 and T009/T010 touch the same file (`transfer.go`/`retry.go`) on different
  functions — sequence them within that file even though the stories are otherwise
  independent (see Notes).

### Parallel Opportunities

- T003, T004, and T005 (different files: `internal/daemon/daemon_test.go`,
  `internal/syncengine/engine_test.go`, `internal/watcher/watcher_test.go`) can run in
  parallel once T002 is done.
- T011 (`internal/logging/logging_test.go`) and T014 (`internal/syncengine/conflict_test.go`)
  can run in parallel with any US1 task — their underlying behavior has no dependency on
  User Story 1 (T014 does depend on T011's field shapes, not on anything in US1).
- T015 is `[P]` (`internal/logging/logging.go`, independent of every other in-progress
  file in this feature).
- T018 is `[P]` relative to T016/T017 (different file, `conflict.go` vs.
  `transfer.go`/`retry.go`), though both depend on T015.
- T019 and T020 (different files) can run in parallel once their respective stories are
  done.

---

## Parallel Example: User Story 1

```bash
# Launch US1's tests together (different files, after T002):
Task: "Add TestNew_AlwaysExcludesPartSuffix to internal/daemon/daemon_test.go"
Task: "Add Scan .part-file test cases to internal/syncengine/engine_test.go"
Task: "Add TestWatcher_NeverEmitsEventForPartSuffixPath to internal/watcher/watcher_test.go"
```

## Parallel Example: Foundational vs. User Story 2

```bash
# T002 (Foundational, blocks US1) and T011/T015 (US2, independent) can proceed together:
Task: "Add PartSuffix constant to internal/syncengine/transfer.go"
Task: "Add TransferStartedFields/TransferProgressFields/TransferFields-duration tests to internal/logging/logging_test.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1: Setup (T001).
2. Phase 2: Foundational (T002) — blocks US1.
3. Phase 3: User Story 1 (T003-T010).
4. **STOP and VALIDATE**: quickstart.md §2 and §3 manually (both poll and watch), plus
   `go test ./internal/daemon/... ./internal/syncengine/... ./internal/watcher/... -race`.
   This alone resolves the reported bug (duplication/ping-pong loop) — User Story 2 is a
   pure logging enhancement layered on top.

### Incremental Delivery

1. Setup + Foundational → ready.
2. User Story 1 → validate independently → this is the MVP fix for the reported bug.
3. User Story 2 → validate independently → adds the requested log visibility, including
   the previously-silent conflict-resolution pull path.
4. Phase 5 → integration-level confidence across both stories together, under both
   trigger modes.

### Parallel Team Strategy

Because User Story 2's implementation tasks depend only on Setup (not on Foundational or
User Story 1), two developers can work simultaneously after T001: one on T002 → US1
(T003-T010), the other on US2 (T011, T013-T018 directly; T012 waits on T006) — they touch
different functions within shared files (`transfer.go`, `retry.go`) but not the same
lines, so keep commits small and rebase frequently to avoid merge friction on those two
files specifically.

---

## Notes

- [P] tasks = different files (or, within `transfer.go`/`retry.go`, called out
  explicitly above where two stories touch the same file on different functions —
  treat those as sequential within that file even though the stories are otherwise
  independent).
- Every test task must be run and observed failing before its paired implementation
  task is started (constitution Principle III) — except T002, which is a pure,
  behavior-preserving refactor with nothing new to fail a test on (see its own note).
- Commit after each task or logical group.
- Stop at either story's checkpoint to validate independently before continuing.
- Not addressed here (left as documented, low-severity items from `/speckit-analyze`,
  safe to defer): spec.md's FR-001/FR-002 wording overlap, FR-011's "on startup" wording
  vs. the broader "every scan" behavior actually implemented (research.md §2 already
  documents and justifies the broadening), and FR-004 having no dedicated task because
  it's already satisfied by existing, untouched code.
