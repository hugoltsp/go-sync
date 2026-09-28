# 0016. The daemon runs in the foreground only; OS backgrounding is left to the shell/supervisor

## Status
Accepted

## Context
`syncgo daemon start` runs the continuous sync loop until interrupted or told to stop/restart
over the control socket. True OS-level backgrounding (a double-fork on Unix, a Windows service
on Windows) is a platform-specific concern, and no functional requirement in this feature calls
for it.

## Decision
The daemon command runs in the foreground only. Users who want it backgrounded do so with their
own shell (`&`, `nohup`, `systemd`, etc.) or a process supervisor.

## Consequences
- Don't add OS-specific daemonization code (double-fork, Windows service registration) unless a
  concrete functional requirement calls for it — this is a deliberate YAGNI decision, not an
  oversight.
- Graceful shutdown (propagating cancellation through the whole run loop) still matters and is
  implemented regardless of foreground/background — that's a separate concern from who forks the
  process.

## References
- `internal/cli/daemon.go` (`newDaemonStartCommand`)
- `specs/001-lan-directory-sync/contracts/cli.md`
