# 0011. Transferer always passes relative paths; each Transport owns resolving them against the peer's root

## Status
Accepted

## Context
A prior bug resolved a remote path twice — once in `Transferer`, once again inside the
transport/server implementation — nesting every synced file under its own path repeatedly (e.g.
`root/root/file`, growing with each sync cycle). The fix was to make path ownership
unambiguous: exactly one layer resolves a relative path against wherever the paired directory
actually lives on the peer.

## Decision
`Transferer` always passes plain, slash-separated *relative* paths to `Transport` methods
(`contracts/transport.md`). Resolving those against the peer's actual root directory is each
`Transport` implementation's own job, never `Transferer`'s — e.g. `ssh.Config.RemoteDirectory`
is where the SSH transport keeps the root it resolves relative paths against internally; callers
must never prepend it themselves.

## Consequences
- A new `Transport` implementation must resolve relative paths against its own configured root
  internally, and must not expect `Transferer` (or any other caller) to have already done so.
- If a "file ends up double-nested" bug reappears, look first for a caller that prepended a root
  path before calling into `Transport` — that's exactly the class of bug this contract exists to
  prevent.

## References
- `internal/syncengine/transfer.go` (`Transferer` doc)
- `internal/transport/ssh/ssh.go` (`Config.RemoteDirectory`)
- `specs/001-lan-directory-sync/contracts/transport.md`
