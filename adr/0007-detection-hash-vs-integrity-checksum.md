# 0007. Detection hash (cached) and integrity checksum (never cached) are kept as distinct fields

## Status
Accepted

## Context
Two different questions need two different answers. "Has this file changed since the last scan,
and does it need to be resent?" (FR-002) should be cheap — recomputing a SHA-256 over every file
on every scan doesn't scale. "Is this file actually synced?" must never be answered from a cache:
constitution Principle VI requires a file only be marked synced once its destination content is
verified, from bytes actually written to disk, to match the source. Conflating the two — e.g.
reusing a cached hash as proof of a successful transfer — would silently violate that guarantee.

## Decision
- `Size`/`ModTime` are a cheap invalidation key only: `checksum.Detect` returns the cached hash
  unchanged, with no I/O, when both match the last known values; otherwise it rehashes from disk.
  They are never themselves the change signal — only the hash comparison is.
- `FileRecord` (`internal/index/index.go`) keeps `DetectionHash` and `IntegrityChecksum` as
  separate fields. `DetectionHash` is the cached content hash reused across scans.
  `IntegrityChecksum` is set only after a successful post-transfer verification and is never
  populated from a cache.

## Consequences
- Never collapse these two fields into one, and never populate `IntegrityChecksum` from
  `DetectionHash` (or any other cached value) as a shortcut — that's exactly the failure mode
  Principle VI exists to prevent.
- A future performance optimization (e.g. skipping a rehash) may cache more aggressively around
  `DetectionHash`, but must never touch how `IntegrityChecksum` is computed.

## References
- `internal/checksum/checksum.go` (package doc, `Detect`)
- `internal/index/index.go` (`FileRecord`)
- FR-002, FR-009
- Constitution Principle VI
