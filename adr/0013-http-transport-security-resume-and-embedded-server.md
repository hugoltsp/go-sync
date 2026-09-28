# 0013. HTTP transport: mandatory TLS, explicit-offset resume, and a per-side embedded server

## Status
Accepted

## Context
Unlike SSH, which relies on the OS's own `sshd` already running on the peer, there is no
pre-existing server for the HTTP transport to push into — each side has to run its own server so
the peer can reach it. Plain HTTP without TLS is never an acceptable transport option
(constitution). Resumable transfer also needs to work identically for both upload and download,
which native HTTP Range semantics don't provide symmetrically.

## Decision
- `daemon.New` constructs an embedded HTTP(S) server (`buildHTTPServer`) whenever
  `cfg.Transport == config.TransportHTTP`, on both sides — this is specific to HTTP; SSH needs no
  equivalent because the OS's `sshd` already serves that role.
- The `http` package makes TLS mandatory, with either mutual-TLS client certificates or a
  pre-shared bearer token for authentication.
- Resumable transfer uses an explicit byte offset passed by the caller, rather than relying on
  HTTP Range semantics — so the same offset contract holds for both upload and download instead
  of two different mechanisms.
- When no CA is pinned (`cfg.Remote.TLS == nil`), `buildTLSConfig` sets
  `tlsConfig.InsecureSkipVerify = true`: the channel is still fully TLS-encrypted, but without a
  shared CA there's no locally-known certificate to verify the peer's identity against.
  Authentication instead comes from the bearer token (a simpler alternative to mTLS). A
  deployment that wants server-identity verification too sets `remote.tls.ca_cert`.

## Consequences
- Never add a plaintext (non-TLS) HTTP listener mode, even behind a flag — this is a hard
  constitutional constraint, not a default that can be relaxed.
- `InsecureSkipVerify` here is a deliberate, compensated-for tradeoff (bearer-token auth
  substitutes for certificate-based peer identity) — don't "fix" it by removing the bearer-token
  requirement, and don't treat the flag itself as a red flag in isolation without checking that
  compensating control is still in place.
- A resumable-transfer change must preserve the explicit-offset contract for both directions;
  don't special-case Range headers for one direction only.

## References
- `internal/daemon/daemon.go` (`New`, embedded server construction)
- `internal/daemon/build.go` (`buildTLSConfig`)
- `internal/transport/http/server.go` (package doc)
- `specs/001-lan-directory-sync/research.md` ("daemon exposes an embedded HTTP server", "a
  simpler alternative to mTLS")
- Constitution (plain HTTP is never a valid transport option)
