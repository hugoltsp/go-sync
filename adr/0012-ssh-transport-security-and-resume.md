# 0012. SSH transport: key-pair auth, known_hosts verification, sftp-native resume

## Status
Accepted

## Context
The SSH transport needs to authenticate safely (no plaintext credentials — constitution:
credentials are never stored in plaintext) and resume large-file transfers without inventing a
bespoke wire protocol.

## Decision
The `ssh` package authenticates with key-pair auth only (no password auth) and verifies the
peer's host key against a `known_hosts` file to guard against MITM. It uses `pkg/sftp`, which
provides native seek/resume support, rather than building resume logic on top of a plain SSH
session's stdin/stdout streaming.

`HostKeyCallback` exists to override host-key verification only for tests (an in-process test
server whose key isn't in any real `known_hosts` file); production configs should leave it nil
and set `KnownHostsPath` instead.

## Consequences
- Don't add password-based auth as a convenience option — key-pair auth is the only supported
  mechanism, by design.
- Any change to host-key handling must keep production's default (verify against
  `KnownHostsPath`) intact; `HostKeyCallback` overrides are for tests only.

## References
- `internal/transport/ssh/ssh.go` (package doc, `Config.HostKeyCallback`)
- `specs/001-lan-directory-sync/research.md`
- Constitution (credentials never stored in plaintext)
