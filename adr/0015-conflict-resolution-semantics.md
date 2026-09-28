# 0015. Conflict resolution: `latest_wins` overwrites via the normal transfer path; `keep_both` renames the local copy aside

## Status
Accepted

## Context
When both sides have changed the same file since the last time this side synced it, blindly
pushing local's version would silently discard the peer's changes, and vice versa. `DetectConflict`
identifies this: if the peer's current content no longer matches this side's last-known
`IntegrityChecksum`, both sides have diverged from the last common state. This check only applies
to files this side has synced before — a brand-new local file has nothing to conflict with yet.

## Decision
- `latest_wins`: compare local mtime against the peer's mtime. If local is newer (or the peer's
  copy vanished mid-check), do nothing special — let the normal transfer flow push local's
  content out, overwriting the peer's conflicting version. If the peer is newer, pull it down
  (`pullRemote`) instead, and mark the record synced against that content so the normal transfer
  flow for this cycle doesn't then push local's now-stale version back out.
- `keep_both`: rename the local copy aside with a `.conflict-<unix-timestamp>` suffix (to be
  pushed to the peer under its new name on a later cycle), then pull the peer's current version
  down to take the original path's place. Afterward, both this side and the peer end up holding
  both versions — neither is silently lost.
- `manual` conflict resolution is intentionally out of scope for v1 (see `CLAUDE.md`).

## Consequences
- `latest_wins`'s local-newer branch deliberately does *not* itself perform the transfer — it
  just declines to intervene, trusting the normal transfer flow to do it. Don't duplicate that
  transfer call here.
- Any new conflict strategy must decide, for each branch, whether it needs to call `pullRemote`
  and/or update the index the way these two do — an incomplete implementation risks marking a
  file synced against content it never actually verified.

## References
- `internal/syncengine/conflict.go` (`DetectConflict`, `ResolveConflict`, `latestWins`, `keepBoth`)
- FR-007
- CLAUDE.md ("manual is intentionally out of scope for v1")
