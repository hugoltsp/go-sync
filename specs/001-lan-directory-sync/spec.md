# Feature Specification: LAN Directory Sync

**Feature Branch**: `001-lan-directory-sync`

**Created**: 2026-09-11

**Status**: Draft

**Input**: User description: "Go CLI + daemon application that mirrors a directory between two paired devices on the same local network, transferring files over a pluggable secure channel (SSH or HTTP(S) candidates), with mandatory checksum verification, configurable sync direction/trigger/conflict resolution, ignore patterns, and a dedicated transfer-error log — full detailed requirements provided in Portuguese covering scope, functional requirements (RF01-RF15), acceptance criteria, and configuration example."

## Clarifications

### Session 2026-09-11

- Q: When a file's exclusion status changes (a new ignore pattern starts matching a
  previously-synced file, an existing pattern stops matching one, or a rename changes
  which pattern applies), does the change apply retroactively to already-synced files, or
  only prospectively to future changes? → A: Prospectively only — exclusion changes never
  retroactively remove or add already-synced files; they only take effect for that file
  from that point (or its next change) onward.
- Q: When a file is renamed with no content change, should the rename be preserved as a
  single rename operation on the other device (no re-transfer of content), or is
  delete-then-create acceptable? → A: Rename MUST be preserved as a single logical
  operation on the destination — path updated without re-transferring unchanged content.
- Q: What scale of directory (file count / total size) should the tool be designed to
  handle responsively? → A: File counts stay small-to-medium (up to a few thousand files),
  but individual files can be very large — up to 20GB or more each (e.g. video/movie
  files) — so large single-file transfers must be handled reliably even though total file
  counts remain modest.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Automatic mirrored sync between two paired devices (Priority: P1)

A user pairs two devices on the same local network so that a chosen directory stays
mirrored between them automatically: when a file is created, edited, deleted, or renamed
on either device, that change shows up on the other device without the user having to do
anything else.

**Why this priority**: This is the entire reason the tool exists — without automatic,
trustworthy mirroring, there is no product. Every other capability (manual sync, status
inspection, conflict handling) exists to support or fall back on this core loop.

**Independent Test**: Configure and pair two devices pointing at each other, start the
background sync process on both, then create, edit, delete, and rename files on one side.
Each change can be observed appearing on the other side without any additional command,
and the very first pairing produces a complete initial mirror of both directories.

**Acceptance Scenarios**:

1. **Given** two devices have been paired and are running continuous sync, **When** a file
   is created or edited on one device, **Then** the same file with the same content
   appears on the other device within a few seconds.
2. **Given** two paired devices, **When** a file is deleted or renamed on one device,
   **Then** that deletion or rename is reflected on the other device.
3. **Given** two devices pairing for the first time, **When** the sync process starts,
   **Then** a full initial mirror of the source directory is produced on the other side.
4. **Given** a directory contains files matching a configured exclusion pattern, **When**
   sync runs, **Then** those files are never transferred to the other device.

---

### User Story 2 - On-demand sync and status control (Priority: P2)

A user who doesn't want a continuously running background process — or who wants to check
in on one that is running — can trigger a single sync on demand and inspect the current
sync state (what's pending, what last succeeded, what failed) without digging through raw
logs.

**Why this priority**: Continuous background sync (P1) covers the "set and forget" case,
but users still need a way to operate the tool deliberately: verify setup right after
configuring it, force a sync before stepping away, or check whether something is stuck.
This makes the tool trustworthy enough for daily use on top of the automatic loop.

**Independent Test**: With the background process stopped, run a one-time sync command and
confirm it fully syncs the directory and then exits. Separately, query status at any time
and confirm it accurately reflects the last sync time, any pending files, and any recorded
errors, whether or not the background process is running.

**Acceptance Scenarios**:

1. **Given** a configured but unpaired-yet-idle directory, **When** the user runs the
   one-time sync command, **Then** the directory is synced and the command exits without
   leaving a background process running.
2. **Given** a directory with no changes since the last successful sync, **When** the user
   runs sync again, **Then** no files are transferred.
3. **Given** the user requests status at any time, **When** the status is displayed,
   **Then** it shows the last sync time, any files still pending, and any recorded errors.

---

### User Story 3 - Safe behavior under failure and conflicting edits (Priority: P3)

When something goes wrong — a dropped connection, a corrupted transfer, or the same file
edited on both devices between syncs — the system never silently produces a wrong or
incomplete result. It retries automatically where that's safe, surfaces failures clearly
when retries are exhausted, and resolves conflicting edits according to a predictable,
configurable rule instead of losing data or crashing.

**Why this priority**: This is what makes the automatic mirroring in P1 something a user
can actually trust unattended. It's still valuable as an incremental layer on top of P1/P2
— the tool functions without it under ideal conditions, but real networks and real users
editing on both sides are the norm, not the exception.

**Independent Test**: Force a transfer to fail (e.g., disrupt the connection mid-transfer
or corrupt a transferred file) and confirm the file is retried automatically and, if still
failing after the configured number of attempts, is reported as a clear, visible error and
never marked as successfully synced. Separately, edit the same file on both paired devices
between sync cycles and confirm the conflict is resolved per the configured strategy without
data corruption or a crashed process.

**Acceptance Scenarios**:

1. **Given** a file has been transferred, **When** the destination content is checked
   against the source, **Then** the file is only marked as synced if the two match exactly.
2. **Given** a transferred file's content does not match the source, **When** verification
   fails, **Then** the system automatically retries the transfer up to a configured limit
   with a delay between attempts.
3. **Given** all retry attempts for a file have been exhausted and it still does not match,
   **When** the user checks status, **Then** the failure is clearly visible and the file is
   never marked as synced.
4. **Given** the connection between the two devices drops mid-transfer, **When** the
   connection is restored, **Then** the system reconnects and resumes syncing automatically,
   and the interrupted file is never left marked as synced in a partial state.
5. **Given** the same file was changed on both devices since the last sync, **When** the
   next sync runs, **Then** the conflict is resolved using the configured strategy without
   corrupting data or crashing the process.
6. **Given** a transfer failure occurs, **When** the failure is recorded, **Then** an entry
   with at least a timestamp, the affected file, and the error type is added to a dedicated
   error record that is itself never transferred to the other device and never triggers an
   additional sync cycle on its own.
7. **Given** any logs, status output, or configuration are inspected, **When** credentials
   are involved, **Then** no password or secret ever appears in plaintext.

---

### Edge Cases

- Same file edited on both paired devices between two sync cycles (conflict).
- Connection between devices drops in the middle of a file transfer.
- A file is renamed with no content change: this MUST be propagated as a single rename
  (path update only, no content re-transfer) rather than a delete-plus-create (see FR-001).
- The transfer-error record itself grows large over time and needs to be kept in check
  (e.g., rotated) without disrupting sync.
- A write to the transfer-error record must not be treated as a directory change requiring
  its own sync cycle.
- A file matching an exclusion pattern is renamed to a name that no longer matches, or
  vice versa: its exclusion status is re-evaluated at that point and applied only
  prospectively, never retroactively adding or removing already-synced content (see
  FR-005).
- Two devices' clocks are not perfectly in sync, affecting a "most recent change wins"
  conflict resolution.
- An individual file as large as 20GB or more (e.g. a video file) must transfer and
  verify reliably, both during the initial full mirror and in normal ongoing sync.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST detect files that are created, modified, deleted, or renamed
  within the synced directory. A rename with no content change MUST be propagated to the
  other device as a single rename (updating only the path) rather than as a delete
  followed by a re-transferred create.
- **FR-002**: System MUST use file content — not just modification time or size — to
  determine whether a file actually changed before transferring it.
- **FR-003**: Users MUST be able to configure the sync direction: one-way (one device is
  the source of truth) or two-way (changes on either device propagate to the other).
- **FR-004**: Users MUST be able to configure how sync is triggered: automatically on
  file-system change events, on a periodic interval, or only when manually requested.
- **FR-005**: Users MUST be able to exclude specified files or patterns from being synced.
  A change in a file's exclusion status — whether from an edited exclusion pattern or from
  a rename that changes which pattern applies — MUST take effect prospectively only: it
  MUST NOT retroactively remove already-synced content from, or add historical content to,
  either device, and applies starting from that point (or the file's next change) onward.
- **FR-006**: System MUST perform a full initial sync the first time two devices are
  paired.
- **FR-007**: System MUST resolve conflicts when the same file was changed on both paired
  devices since the last sync, using a configurable resolution strategy.
- **FR-008**: System MUST transfer files between paired devices only over an encrypted,
  authenticated channel, and MUST let users choose which supported secure channel to use.
- **FR-009**: System MUST verify, after every file transfer, that the content received at
  the destination exactly matches what was sent from the source, before that file can be
  considered synced.
- **FR-010**: On a verification mismatch, system MUST automatically retry the transfer, up
  to a configurable maximum number of attempts, with a delay between attempts.
- **FR-011**: If a transfer still fails verification after all retry attempts, system MUST
  record an explicit, visible error and MUST NOT mark that file as synced.
- **FR-012**: If the connection between paired devices is lost, system MUST automatically
  attempt to reconnect and resume syncing without requiring manual intervention.
- **FR-013**: Running a sync when nothing in the directory has changed MUST NOT produce any
  file transfers.
- **FR-014**: An interrupted transfer MUST NOT leave the destination file in a partial or
  corrupted state that is marked as synced.
- **FR-015**: Users MUST be able to trigger a single, one-time sync on demand, independent
  of whether a continuously running background process is active.
- **FR-016**: Users MUST be able to view the current sync status, including the last sync
  time, files still pending, and any recorded errors.
- **FR-017**: Users MUST be able to view and change the tool's configuration.
- **FR-018**: System MUST never expose credentials or secrets in plaintext in logs,
  status output, or configuration files.
- **FR-019**: System MUST record each transfer failure in a dedicated error record
  containing, at minimum, a timestamp, the affected file, and the error type.
- **FR-020**: The dedicated error record MUST never itself be transferred to the paired
  device as part of normal sync.
- **FR-021**: A write to the dedicated error record MUST NOT itself trigger a new sync
  cycle.

### Key Entities

- **Paired Directory**: A local directory on one device that has an active sync
  relationship with a directory on exactly one other device, including its configured
  direction, trigger, and conflict-resolution strategy.
- **File Record**: Per-file tracked state within a paired directory — its path, size,
  last-modified time, a content fingerprint, and its sync status (pending, synced, or
  failed).
- **Transfer Attempt**: A single attempt to move one file from source to destination,
  including its verification outcome and which retry attempt it represents.
- **Conflict**: A detected case where the same file changed on both sides of a pair since
  their last sync, along with how it was resolved.
- **Error Record Entry**: A logged occurrence of a transfer that ultimately failed,
  including its timestamp, affected file, and error type.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A file change made on one paired device is visible on the other device
  within 5 seconds when automatic sync is active.
- **SC-002**: 100% of files marked as synced have destination content that exactly matches
  the source, verified immediately after transfer.
- **SC-003**: Running sync repeatedly with no directory changes results in zero file
  transfers, every time.
- **SC-004**: When a transfer fails after exhausting all retries, that failure is visible
  in status output every time — never silently dropped.
- **SC-005**: No credential or secret ever appears in plaintext across logs, status output,
  or configuration files.
- **SC-006**: A dropped connection between paired devices is automatically recovered and
  syncing resumes without any manual step, every time.
- **SC-007**: A conflicting edit made to the same file on both paired devices is resolved
  according to the configured strategy without data loss beyond that policy and without
  the process crashing, every time.
- **SC-008**: Files matching a configured exclusion pattern are never transferred, every
  time.
- **SC-009**: The system stays responsive tracking and scanning directories with up to a
  few thousand files, and reliably transfers and verifies individual files as large as
  20GB or more, without failing or becoming unresponsive.

## Assumptions

- The two paired devices are on the same local network and can reach each other directly;
  syncing across the internet, through NAT, or via a relay is out of scope for this
  version.
- Each running instance manages exactly one paired relationship (one device paired to one
  other device), not multiple simultaneous pairs or more than two devices.
- Users already have (or can generate) the credentials needed for the chosen secure
  channel (e.g., a key pair or certificate) before pairing two devices.
- "Most recent change wins" is an acceptable default conflict-resolution strategy when the
  user has not configured a different one.
- Resending a full changed file is acceptable for this version; partial/delta transfer of
  just the changed portion of a file is not required.
- File versioning/history and syncing more than two devices are explicitly out of scope for
  this version.
- Conflict resolution ships with exactly two strategies, "most recent change wins" and
  "keep both"; a "manual" (user-adjudicated) strategy is explicitly out of scope for this
  version.
