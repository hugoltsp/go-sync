# Architecture Decision Records

Each file documents one design decision: the problem that forced it, what was decided, and what
a future change must preserve. Source comments that used to carry this rationale inline now point
here instead — see each ADR's `## References` for the code it applies to.

| # | Title |
|---|---|
| [0001](0001-in-flight-part-artifacts.md) | In-flight transfer artifacts use a `.part` suffix, unconditionally excluded and orphan-swept |
| [0002](0002-always-excluded-sync-paths.md) | syncgo's own state dir and the config file are always excluded from sync |
| [0003](0003-in-flight-transfer-concurrency-guard.md) | A per-path in-flight guard prevents two concurrent transfers of the same file |
| [0004](0004-transfer-progress-and-duration-logging.md) | Transfers log start/progress/completion with duration, so behavior is reconstructable from logs alone |
| [0005](0005-watcher-unclassified-events.md) | Watcher events are unclassified; the sync engine re-derives the real change |
| [0006](0006-watcher-events-channel-never-closed.md) | The watcher's events channel is never closed, to avoid a send-on-closed-channel panic race |
| [0007](0007-detection-hash-vs-integrity-checksum.md) | Detection hash (cached) and integrity checksum (never cached) are kept as distinct fields |
| [0008](0008-index-as-single-json-file.md) | The index is a single JSON file, not a database |
| [0009](0009-rename-detection-by-content-hash.md) | Renames are detected by content hash, not path |
| [0010](0010-post-transfer-verification-via-readback.md) | Post-transfer verification reads back the destination over the Transport, rather than a remote RPC |
| [0011](0011-transport-relative-path-contract.md) | Transferer always passes relative paths; each Transport owns resolving them against the peer's root |
| [0012](0012-ssh-transport-security-and-resume.md) | SSH transport: key-pair auth, known_hosts verification, sftp-native resume |
| [0013](0013-http-transport-security-resume-and-embedded-server.md) | HTTP transport: mandatory TLS, explicit-offset resume, and a per-side embedded server |
| [0014](0014-retry-reconnect-and-error-classification-policy.md) | Retry policy distinguishes reconnect-then-retry from plain retry by error classification |
| [0015](0015-conflict-resolution-semantics.md) | Conflict resolution: `latest_wins` overwrites via the normal transfer path; `keep_both` renames the local copy aside |
| [0016](0016-foreground-only-daemon.md) | The daemon runs in the foreground only; OS backgrounding is left to the shell/supervisor |
| [0017](0017-ignore-matching-prospective-only-no-gitignore-syntax.md) | Ignore matching is prospective-only and deliberately not full gitignore syntax |
