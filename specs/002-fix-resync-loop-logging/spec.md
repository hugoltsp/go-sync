# Feature Specification: Fix Re-Sync Duplication Loop & Improve Transfer Logging

**Feature Branch**: `002-fix-resync-loop-logging`

**Created**: 2026-09-13

**Status**: Draft

**Input**: User description: "precisamos corrigir alguns bugs e fazer algumas
melhorias: 1 - o daemon está preso num loop infinito de re-sincronização que duplica
o arquivo a cada ciclo. Isso é, arquivos .part temporarios, isso ocorre principalmente
com arquivos grandes cujo intervalo de sincronização e menor do que o de tempo de
conclusao da escrita em processos de sync bidirecional. 2 - ter melhor logs, mostrando
o progresso da transferencia, inicio e fim, pode mostrar o checksum tambem e o nome do
arquivo"

## Clarifications

### Session 2026-09-13

- Q: Does the fix need to detect *any* file that's still being written locally (e.g., a user manually copying a huge video into the synced folder), or is it scoped to the sync tool's own in-flight transfer artifacts (the .part files it creates during a transfer)? → A: Own transfer artifacts only — scope the fix to how the sync engine treats its own .part files during transfer and reconciliation. Detecting arbitrary, sync-external file writes (e.g., a user directly copying a large file into the folder) is out of scope for this feature.
- Q: Should the fix also clean up leftover duplicate/.part-suffixed files that the current buggy loop has already left behind in existing synced folders, or is cleanup of pre-existing garbage left to the user/operator? → A: Auto-clean on startup — when the daemon starts, it detects and removes orphaned/stale transfer artifacts left in the synced tree (e.g., .part files with no active transfer, or duplicate-suffix chains) so operators don't have to manually hunt for and delete them after upgrading.
- Q: Should transfer progress also be queryable live through the CLI/status surface (e.g., "syncgo status" showing what's transferring right now), or is writing it to the daemon's log stream sufficient? → A: Logs only — progress, start, and completion events are written to the daemon's structured log stream; extending the CLI/status surface to show live in-flight transfer progress is out of scope for this feature.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Large files sync once, without duplication (Priority: P1)

An operator syncs a directory containing large files between two paired devices in
bidirectional mode, with a sync interval shorter than the time it takes to fully write
a large file. Today this traps the daemon in a re-sync loop that keeps duplicating the
file instead of settling once the transfer completes.

**Why this priority**: This is a data-integrity and correctness bug — it can leave the
synced directory full of duplicate/partial files and burn bandwidth/CPU indefinitely.
It directly violates the project's top-priority guarantee that a file is only ever
marked synced once, from verified bytes.

**Independent Test**: Configure a short sync interval, start bidirectional sync, and
transfer a file large enough that writing it takes longer than one interval. Confirm
exactly one correct final copy exists on each device with no duplicate/partial
leftovers, across many elapsed sync cycles.

**Acceptance Scenarios**:

1. **Given** a large file is mid-write when a sync cycle starts, **When** that cycle
   scans the directory, **Then** the in-progress file is not treated as a new/changed
   synchronizable file and is not transferred until it is fully written and verified.
2. **Given** a sync interval shorter than the time needed to fully transfer a large
   file, **When** several sync cycles elapse while the transfer is still running,
   **Then** the file is transferred exactly once, with no duplicate or partial copies
   created on either device.
3. **Given** bidirectional sync is enabled, **When** a device receives a file that is
   still being written, **Then** that device does not treat the in-progress content as
   new/changed and does not transfer it back to the source.
4. **Given** a synced folder contains orphaned duplicate/.part-suffixed artifacts left
   over from the bug prior to this fix, **When** the daemon starts, **Then** it detects
   and removes those stale artifacts without requiring manual operator cleanup.

---

### User Story 2 - Transfer visibility in logs (Priority: P2)

An operator watching the daemon's logs wants to see, for each file, when a transfer
started, its progress while running, and how it ended — including the file name and
checksum — so they can monitor activity and diagnose problems without extra tooling.

**Why this priority**: Improves operability and is what would have made the P1 bug
visible/diagnosable sooner; it's an enhancement layered on existing structured logging,
not a correctness fix, so it's secondary to P1.

**Independent Test**: Trigger a sync with a mix of small and large files; confirm the
logs contain a start entry, periodic progress entries for the large/slow transfer, and
a completion entry (with checksum and outcome) for every file, without flooding the log
for the small/fast ones.

**Acceptance Scenarios**:

1. **Given** a sync cycle transfers a file, **When** the transfer begins, **Then** a
   log entry is emitted with the file name, direction, and start time.
2. **Given** a transfer is large or slow enough to cross a reasonable duration/size
   threshold, **When** it is in progress, **Then** periodic progress log entries are
   emitted (e.g., bytes/percentage transferred) without flooding the log for ordinary
   fast transfers.
3. **Given** a transfer finishes, **When** it succeeds, **Then** a log entry reports the
   file name, checksum, and success; **When** it fails, **Then** a log entry reports the
   file name and failure reason.

---

### Edge Cases

- A file is renamed or deleted while it is still mid-transfer.
- Two devices modify the same file concurrently while an earlier version is mid-transfer.
- A network interruption occurs mid-transfer of a large file — no partial or duplicate
  file should ever be left visible under the final name.
- An extremely large file causes a transfer to span many sync cycles in a row (not just
  one extra cycle).
- Many small, fast transfers run alongside one large, slow one — progress logging for
  the large transfer must not drown out or flood the log with entries for the small ones.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST NOT scan, index, or otherwise treat an in-progress (not yet
  complete) transfer artifact as a synchronizable file subject to change detection.
- **FR-002**: System MUST exclude in-progress transfer artifacts from being counted as
  "new" or "changed" during a sync cycle, no matter how many cycles elapse while the
  transfer is still running.
- **FR-003**: System MUST NOT start a new transfer of a file that is already being
  transferred (in either direction) until the in-flight transfer completes (success,
  failure, or cancellation).
- **FR-004**: A destination device MUST only make a transferred file visible under its
  final name after the full content has been written and its integrity checksum
  verified — partial content must never be readable under the final filename.
- **FR-005**: When a file's transfer duration exceeds the configured sync interval, the
  system MUST still produce exactly one final synced copy on each device, with no
  duplicate, partial, or chained-suffix copies left behind.
- **FR-006**: In bidirectional sync mode, receiving an in-progress transfer artifact
  MUST NOT cause the receiving device to trigger a reverse transfer of that same content
  back to the source.
- **FR-007**: System MUST log the start of each file transfer, including at minimum the
  file name, sync direction, and start time.
- **FR-008**: System MUST log periodic progress for transfers that exceed a reasonable
  duration/size threshold, without flooding the log for many small/fast transfers.
- **FR-009**: System MUST log the completion of each file transfer, including file name,
  integrity checksum, outcome (success/failure), and duration.
- **FR-010**: Log output MUST be sufficient for an operator to reconstruct, after the
  fact and without additional tooling, which files were transferred, when, and whether
  integrity verification passed.
- **FR-011**: On startup, system MUST detect and remove orphaned/stale transfer
  artifacts already present in the synced directory (e.g., leftover .part files with no
  active transfer, or duplicate-suffix chains produced by the pre-fix loop) without
  requiring manual operator cleanup.

### Key Entities

- **Transfer**: An in-progress file-transfer operation between two devices — file path,
  direction, start time, bytes/percentage complete, and status.
- **Sync Cycle**: One reconciliation pass in which the daemon compares local state
  against the index and the paired device to decide what needs transferring.
- **In-Progress Artifact**: The temporary, not-yet-verified representation of a file
  while it is being transferred; it is not itself a synchronizable file.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Syncing a large file whose transfer takes longer than the configured sync
  interval results in exactly one final file on each device, with zero duplicate or
  partial copies, across repeated test runs (100% pass rate over multiple elapsed cycles).
- **SC-002**: Bidirectional sync of a slow-writing large file never triggers a reverse
  ("ping-pong") transfer of the same file before the original transfer completes.
- **SC-003**: An operator can determine, from logs alone, the filename, start time,
  checksum, and completion status of every file transfer performed in a sync session.
- **SC-004**: Diagnosing why a specific file did or did not sync takes an operator under
  2 minutes using log inspection alone, with no debugger or source reading required.
- **SC-005**: No temporary-suffix or duplicate-suffix files remain in the synced
  directory tree after a sync session completes successfully.
- **SC-006**: After upgrading to the fixed version and starting the daemon once, zero
  orphaned transfer artifacts remain from before the fix, across previously affected
  synced directories.

## Assumptions

- "Better logs" extends the existing structured logging (timestamps, severity, per-file
  checksum) already in place, rather than introducing a separate logging system.
- Exact progress-logging cadence (time-based vs. percentage-based, threshold size) is an
  implementation detail to be decided during planning, not fixed by this spec.
- Both paired devices run the same (fixed) daemon behavior; mixed old/new version
  compatibility during rollout is out of scope for this spec.
- The fix must preserve the existing data-integrity guarantee (checksum verification
  before marking a file synced) — it must resolve the loop without weakening that
  guarantee.
- Scope is limited to the sync tool's own in-flight transfer artifacts (the temporary
  representation it creates while a transfer is in progress). Detecting or deferring
  sync of arbitrary files that a user is writing directly into the synced folder
  through means outside the sync tool's own transfer process is out of scope for this
  feature.
- Transfer progress visibility (User Story 2) is delivered via the daemon's log stream
  only. Extending the CLI/status surface (e.g., `syncgo status`) to show live in-flight
  transfer progress is out of scope for this feature.
