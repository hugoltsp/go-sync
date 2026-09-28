# 0010. Post-transfer verification reads back the destination over the Transport, rather than a remote RPC

## Status
Accepted

## Context
Constitution Principle VI requires the integrity checksum be "recomputed from bytes actually
written to disk" before a file is ever marked synced. When the destination is a separate peer
process (over SSH or HTTP), there's no way to ask that peer to compute a hash on our behalf —
this design has no remote-execution RPC of any kind, by design (the `Transport` interface is
deliberately limited to file operations: send/receive/size/modtime/delete/rename).

## Decision
`verifyRemote` reads the just-written destination bytes back over the same `Transport`
(`Transport.ReceiveFile`) into a local temp file, and hashes that local copy with
`checksum.SHA256File`. This is the transport-agnostic way to satisfy "verified from bytes
actually on disk" when the disk in question belongs to a different process: read exactly what's
there, and hash it locally, using the same code path (`SHA256File`) as every other checksum in
this codebase.

## Consequences
- Never treat a successful `SendFile`/`ReceiveFile` call alone as proof of correctness — the
  read-back and re-hash step is mandatory, not an optional extra check.
- Adding a new `Transport` implementation must not add a shortcut (e.g. "trust the transport's
  own success return value") around this read-back — every implementation goes through the same
  `verifyRemote` path.

## References
- `internal/syncengine/transfer.go` (`TransferFile`, `verifyRemote`)
- Constitution Principle VI
- FR-009
