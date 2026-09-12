# Data Model: LAN Directory Sync

Entities below correspond to the spec's Key Entities section, expressed as the fields
each needs and the rules that constrain them. Types are indicative (for planning), not
final Go struct definitions — those are an implementation-phase concern.

## PairedDirectory

The sync relationship between a local directory and the directory on the one other
device it is paired with. One instance manages exactly one `PairedDirectory` (spec
Assumption: single pair per instance).

| Field | Type | Notes |
|---|---|---|
| `LocalPath` | path | Directory being synced locally. |
| `RemoteHost` | string | Address of the paired device. |
| `RemotePath` | path | Corresponding directory on the paired device. |
| `Direction` | enum: `push`, `pull`, `bidirectional` | FR-003. |
| `Trigger` | enum: `watch`, `poll`, `manual` | FR-004. |
| `PollInterval` | duration | Used only when `Trigger = poll`. |
| `ConflictStrategy` | enum: `latest_wins`, `keep_both` | FR-007; default `latest_wins` (spec Assumption). |
| `IgnorePatterns` | []string | Gitignore-style patterns; FR-005. |
| `TransportKind` | enum: `ssh`, `http` | FR-008/FR-009; user-selected. |
| `TransportConfig` | transport-specific | Credentials/connection details — see contracts/transport.md. |

**Validation rules**:
- `LocalPath` must exist and be a directory the process can read/write.
- Exactly one of `push`/`pull`/`bidirectional`; `push`/`pull` additionally require
  knowing which side is authoritative (not modeled further here — a plan-level detail).
- `IgnorePatterns` are compiled once at load and re-evaluated per file event; a pattern
  change is applied prospectively only (Clarifications 2026-09-11).

## FileRecord

Per-file tracked state within a `PairedDirectory`. Keyed by relative path within the
synced directory.

| Field | Type | Notes |
|---|---|---|
| `Path` | relative path | Key. |
| `Size` | int64 | Last known size — an invalidation key deciding whether `DetectionHash` needs recomputing, not itself a change signal (FR-002). |
| `ModTime` | timestamp | Last known modification time — same invalidation-key role as `Size` (FR-002). |
| `DetectionHash` | SHA-256 hex | Content hash from the last scan. Recomputed only when `Size`/`ModTime` differ from their last recorded values; a file is only treated as actually changed when this hash differs from the newly computed one — so a `touch` with no content change is never mistaken for a real change (FR-002). Distinct from `IntegrityChecksum` below. |
| `IntegrityChecksum` | SHA-256 hex | Set only after a successful post-transfer verification (FR-009); never set from a cache. |
| `SyncStatus` | enum: `pending`, `synced`, `failed` | FR-011; drives what `syncgo status` reports (FR-016). |
| `LastError` | string, nullable | Human-readable reason, set when `SyncStatus = failed`. |
| `AttemptCount` | int | Attempts made for the current pending transfer; reset to 0 on success. |

**Change-detection algorithm** (FR-002): on a watcher event or scan pass for `Path`,
compare its current `(Size, ModTime)` to the recorded values. If unchanged, the file is
untouched — stop, no hashing needed. If either differs, recompute the content hash and
compare it to the stored `DetectionHash`: if it matches, update `Size`/`ModTime` (so the
next scan short-circuits again) but do NOT treat this as a change requiring transfer; if
it differs, this is a real content change — update `DetectionHash` and proceed to
transfer. `Size`/`ModTime` are purely a cheap pre-filter for deciding when to recompute
the hash; the hash comparison is what actually decides "changed" per FR-002.

**State transitions**:
- `pending → pending`: transfer attempted, checksum mismatch, attempts remain — retry
  scheduled with backoff (FR-010).
- `pending → synced`: transfer attempted, destination checksum matches source
  (FR-009); `IntegrityChecksum` and `AttemptCount = 0` recorded.
- `pending → failed`: attempts exhausted, checksum still mismatched (FR-011). A file in
  `failed` state is retried again only on the next detected change or explicit
  `syncgo sync` invocation, which resets `AttemptCount`.
- A file is never marked `synced` directly from a cached/skipped check — only from a
  transfer whose destination content was just verified.

**Identity/uniqueness**: `Path` is unique within a `PairedDirectory`'s index. A rename
updates a `FileRecord`'s `Path` in place (Clarifications 2026-09-11: renames are a single
logical operation, not delete+create), preserving `IntegrityChecksum` when content did
not change.

## TransferAttempt

A single attempt to move one file from source to destination.

| Field | Type | Notes |
|---|---|---|
| `FilePath` | relative path | References a `FileRecord`. |
| `AttemptNumber` | int | 1-based. |
| `StartedAt` / `FinishedAt` | timestamp | For logging/observability (constitution Principle V). |
| `SourceChecksum` | SHA-256 hex | Computed before sending. |
| `DestChecksum` | SHA-256 hex | Recomputed on the destination from bytes on disk (FR-009) — never cached. |
| `Outcome` | enum: `success`, `checksum_mismatch`, `connection_error`, `io_error` | Drives retry vs. terminal-failure logic and error-log entries. |

## Conflict

A detected case where the same file changed on both sides since the last sync (FR-007).

| Field | Type | Notes |
|---|---|---|
| `FilePath` | relative path | |
| `LocalModTime` / `RemoteModTime` | timestamp | Used by `latest_wins`. |
| `Strategy` | enum: `latest_wins`, `keep_both` | From `PairedDirectory.ConflictStrategy`. |
| `Outcome` | enum: `kept_local`, `kept_remote`, `kept_both` | Result actually applied. |
| `KeptBothSuffix` | string, nullable | Set only when `Outcome = kept_both` (e.g. `.conflict-<timestamp>`). |

## ErrorRecordEntry

A logged occurrence of a transfer that ultimately failed (FR-019), written to the
dedicated error record (`.syncgo-errors.log`, FR-020/FR-021).

| Field | Type | Notes |
|---|---|---|
| `Timestamp` | timestamp | Required minimum field per FR-019. |
| `FilePath` | relative path | Required minimum field per FR-019. |
| `ErrorType` | enum: `checksum_mismatch`, `connection_error`, `io_error` | Required minimum field per FR-019. |
| `Detail` | string | Free-text context (e.g. underlying error message). |
| `AttemptNumber` | int | Which attempt this was. |

**Invariants**:
- The file this record is written to MUST be excluded from sync (FR-020) unconditionally
  — not via the user's configurable `IgnorePatterns`, so it can never be forgotten.
- A write to this file MUST NOT itself be surfaced to the watcher as a change requiring
  a sync cycle (FR-021).
