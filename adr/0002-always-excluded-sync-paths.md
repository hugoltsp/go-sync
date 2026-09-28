# 0002. syncgo's own state dir and the config file are always excluded from sync

## Status
Accepted

## Context
Two independently-configured peers sync one directory. syncgo keeps its own bookkeeping (index,
control socket, PID file) inside a `.syncgo` state dir under the paired directory, and — when the
config file happens to live inside that same directory — each side's config carries
device-specific settings (remote host/port, credentials) that must never leak to the other side.
The error log (`cfg.ErrorLog.Path`) has the same problem: it's this device's own operational
record, not shared content.

## Decision
`daemon.New` unconditionally appends the state dir, the error log path, and (if the config file
resolves to a path inside the synced directory) the config file's relative path to the ignore
patterns — independent of, and prior to, the user's own `ignore:` list and `.syncignore` file.
None of these three can be un-excluded by user configuration.

## Consequences
- Any new syncgo-internal file (another piece of daemon bookkeeping, say) that must live inside
  the paired directory needs the same unconditional-exclusion treatment, not a default ignore
  pattern a user could override.
- This is the same pattern the `.part` artifact exclusion follows — see
  [0001](0001-in-flight-part-artifacts.md).

## References
- `internal/daemon/daemon.go` (`stateDir`, `New`'s ignore pattern construction)
- FR-020
