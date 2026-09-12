# Phase 0 Research: LAN Directory Sync

All items below were decided from the feature spec, the project constitution, and the
original technical brief supplied with the feature description — no unresolved
`NEEDS CLARIFICATION` markers remain in the Technical Context.

## Language & runtime

- **Decision**: Go 1.23.
- **Rationale**: `log/slog` (constitution-mandated structured logging) requires Go
  1.21+; 1.23 is the current stable toolchain and has no relevant breaking changes for
  this project.
- **Alternatives considered**: Pinning to 1.21 minimum instead of a specific version —
  rejected; pinning the toolchain in `go.mod` gives reproducible CI/lint results, which
  the constitution's build-pipeline gate depends on.

## SSH/SFTP transport

- **Decision**: `golang.org/x/crypto/ssh` for the SSH transport/auth layer,
  `github.com/pkg/sftp` for the file transfer protocol on top of it.
- **Rationale**: Both are the de facto standard, actively maintained Go SSH/SFTP
  libraries; SFTP natively supports seeking/resuming a partial transfer, which matters
  for the 20GB+ file requirement (SC-009). Key-pair auth and `known_hosts` verification
  are handled by the same library, satisfying FR-008/RNF10-style security requirements
  without hand-rolling crypto.
- **Alternatives considered**: Shelling out to the system `ssh`/`scp`/`rsync` binaries —
  rejected: it reintroduces a runtime dependency the constitution's cross-platform
  requirement (Windows has no built-in `ssh` historically) and idiomatic-Go requirements
  both argue against; hand-rolling SFTP — rejected as unjustified complexity (YAGNI).

## HTTP(S) transport

- **Decision**: Stdlib `net/http` + `crypto/tls` only, no third-party HTTP framework.
  TLS is mandatory (no plaintext HTTP listener option). Client authentication via mTLS
  (client certificate) or a pre-shared bearer token, both configurable. Large-file
  support via chunked PUT requests carrying an explicit byte offset, so a dropped
  connection can resume from the last acknowledged offset instead of restarting.
- **Rationale**: The constitution's Additional Constraints explicitly prefer the
  standard library when it's sufficient, and it is here — this project doesn't need
  routing middleware, just a small fixed set of endpoints (upload chunk, download chunk,
  connectivity check). This keeps the HTTP transport's dependency footprint at zero
  beyond the stdlib.
- **Alternatives considered**: A third-party HTTP router/framework — rejected, no
  routing complexity justifies it; WebSocket-based streaming — rejected as unnecessary
  complexity over plain chunked HTTP requests for this access pattern.

## Filesystem watching

- **Decision**: `github.com/fsnotify/fsnotify`, with a short debounce window per file
  path to collapse bursts of write events (e.g. an editor doing multiple small writes)
  into a single change before it's handed to the sync engine.
- **Rationale**: The only realistic, actively maintained, cross-platform (Linux/macOS/
  Windows) filesystem-event library for Go; reimplementing OS-specific watch APIs
  directly would be pure unjustified duplication.
- **Alternatives considered**: Polling-only (no watch mode) — rejected, FR-004 requires
  a real watch-mode trigger, not just polling.

## CLI framework

- **Decision**: `github.com/spf13/cobra` for the command tree (`syncgo init`,
  `syncgo daemon start|stop|status|restart`, `syncgo sync`, `syncgo status`,
  `syncgo config show|set`).
- **Rationale**: The CLI surface (FR-011–FR-015 in the original brief) has real nested
  subcommands, per-command flags, and generated help/usage text. `cobra` is the
  community-idiomatic choice for exactly this shape and is explicitly referenced in the
  constitution's own conventions expectations; reimplementing subcommand dispatch and
  help generation on top of the stdlib `flag` package would be a bigger, less idiomatic
  surface for no real benefit — this is a case where YAGNI argues *for* the dependency,
  not against it.
- **Alternatives considered**: Stdlib `flag` package with hand-rolled subcommand
  dispatch — rejected as more code, less idiomatic, and no accompanying help/usage
  generation; `urfave/cli` — a reasonable alternative, `cobra` chosen for wider ecosystem
  familiarity.

## Configuration parsing

- **Decision**: `gopkg.in/yaml.v3` unmarshaling directly into a plain Go config struct,
  with manual validation and defaulting.
- **Rationale**: The config surface is one file, one shape (`syncgo.yaml`), with no
  requirement for environment-variable overlays, multiple config sources, or live
  reload. `viper` brings all of that in whether or not it's used — unjustified
  complexity under YAGNI/KISS.
- **Alternatives considered**: `github.com/spf13/viper` — rejected for the reason
  above; hand-rolled YAML parsing — rejected, re-implementing a YAML parser is
  substantially more code than importing a mature one, so YAGNI doesn't apply the same
  way it does to `viper`'s extra features.

## Sync state / index storage

- **Decision**: A single JSON file per paired directory (e.g. `.syncgo/state.json`),
  loaded into memory at startup, updated incrementally from watcher/sync-engine events,
  and persisted via atomic write (write to a temp file, then rename).
- **Rationale**: Target scale is a few thousand files (spec SC-009) — comfortably held
  in memory with no indexed-query needs that would justify an embedded database.
- **Alternatives considered**: `bbolt` or SQLite (`mattn/go-sqlite3` or
  `modernc.org/sqlite`) — rejected as premature for this scale (YAGNI); would also add
  either a CGO dependency or a larger pure-Go dependency for no capability this feature
  actually needs.

## Large-file (20GB+) transfer & resumability

- **Decision**: Both transports write incoming file data to a `<name>.part` temp file
  in the destination directory. On the SSH/SFTP side, `pkg/sftp` seeks/resumes a
  partial upload natively. On the HTTP(S) side, the client sends chunked PUTs carrying
  an explicit offset, and the server appends at that offset (rejecting mismatched
  offsets, which forces a resume-from-last-acknowledged instead of silent corruption).
  In both cases, the `.part` file is only renamed to its final name after the full-file
  SHA-256 checksum (constitution Principle VI) is recomputed from the complete
  written-to-disk content and matches the source's checksum.
- **Rationale**: This is exactly how FR-014 ("an interrupted transfer must not leave a
  partial file marked as synced") is satisfied for large files without weakening the
  checksum gate for the sake of resumability — the two are independent: resumability is
  a performance/reliability concern (Principle VII, subordinate), the final checksum
  gate is Principle VI and is never skipped or partial.
- **Alternatives considered**: Always re-transferring the whole file from byte 0 on any
  interruption — rejected as unacceptable given SC-009's 20GB+ file sizes (a dropped
  connection near the end of a 20GB transfer would otherwise cost another full transfer).

## Change-detection cache vs. integrity checksum

- **Decision**: Each `FileRecord` stores a `DetectionHash` (content hash) alongside
  `Size`/`ModTime`. `Size`/`ModTime` are used only as a cheap invalidation key: if
  neither changed since the last scan, the file is skipped with no hashing at all. If
  either changed, the content is rehashed and compared against the stored
  `DetectionHash` — only an actual hash mismatch is treated as a real change requiring
  transfer (satisfying FR-002's "not just modification time or size"); a `touch`-only
  mtime bump with identical content updates the cached `Size`/`ModTime` but is not
  queued for transfer. This `DetectionHash` is a separate value from the post-transfer
  `IntegrityChecksum` (constitution Principle VI): the integrity checksum is computed
  fresh from disk content only when (a) a file is actually about to be transferred, and
  (b) immediately after every transfer completes, on the receiving side, from the bytes
  actually written — never reused from `DetectionHash`, and never cached.
- **Rationale**: This is the constitution's explicit RNF06/Principle VI split — a
  lighter, cacheable signal (`Size`/`ModTime` gating a cached hash) decides "does this
  need attention," while the integrity check that gates the "synced" state is never
  cached or skipped. Using `Size`/`ModTime` alone as the change signal (no hash at all)
  would violate FR-002 outright, since two different content states can share a size,
  and a mtime bump alone doesn't imply content changed.
- **Alternatives considered**: Using `(size, modTime)` alone as the change signal, with
  no stored content hash — rejected, directly contradicts FR-002. Hashing file content
  on every scan cycle regardless of whether `Size`/`ModTime` changed — rejected, defeats
  the point of the cache and contradicts constitution Principle VII (RNF07).

## Conflict resolution

- **Decision**: Default strategy is "most recent change wins" (by modification time),
  configurable to a "keep both" strategy that renames the losing side's version with a
  suffix (e.g. `.conflict-<timestamp>`) instead of discarding it.
- **Rationale**: Matches the spec's documented Assumption and the original brief's
  `conflict_resolution: latest_wins | keep_both | manual` config field; "keep both"
  gives a lossless fallback for users who don't trust automatic resolution for a given
  directory.
- **Alternatives considered**: A full three-way merge — rejected as out of scope (this
  is a file-mirroring tool, not a version-control merge tool); "manual" mode is noted as
  a possible future config value but not required by any FR in the current spec, so it
  is not built in v1.

## Daemon control / status surface

- **Decision**: A small JSON-over-local-transport control protocol — a Unix domain
  socket on Linux/macOS, a named pipe or loopback TCP port on Windows — used by
  `syncgo daemon status|stop|restart` and `syncgo status` to talk to a running daemon
  process, plus a PID file for basic liveness checks.
- **Rationale**: Constitution Principle II requires the daemon to expose a control/
  status surface rather than making users inspect logs or process state directly; a
  small local RPC is the simplest mechanism that works identically enough across all
  three target platforms.
- **Alternatives considered**: A full HTTP admin API on localhost — rejected as more
  surface than needed for a handful of local control commands; reading/writing a shared
  status file only (no live control channel) — insufficient for `stop`/`restart`, which
  need to signal a running process, not just report state.

## systemd/launchd service installation

- **Decision**: Explicitly deferred, not built in this feature. `syncgo daemon start`
  runs in the foreground or detaches itself; installing as a system service is left as
  documented future work (matches the original brief's own "v1.1" suggestion), and no
  FR in the current spec requires it.
- **Rationale**: Not in scope per spec.md; adding it now would be unrequested scope
  expansion (YAGNI).
