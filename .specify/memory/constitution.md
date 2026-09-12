<!--
Sync Impact Report
Version change: 1.1.0 → 1.2.0
Modified principles:
  - V. Observability, Simplicity & Idiomatic Go: unchanged wording, one clause inserted
    into the existing structured-logging sentence (now also mentions per-file checksum +
    verification result in logs)
Added principles:
  - VI. Data Consistency & Integrity (Highest Priority) — checksum requirements, post-
    transfer verification, retry-then-fail-loudly, detection-hash vs integrity-hash split
  - VII. Performance (Subordinate to Data Consistency) — caching, controlled parallelism,
    index-scan scalability, all explicitly bounded by Principle VI's guarantees
Added sections: none new at the top level; Additional Constraints gained ten new bullets
  (security/credentials, connection reliability, idempotency, transport abstraction,
  linting, error-handling idioms, concurrency idioms, project layout, testing conventions,
  godoc documentation) and one existing bullet (cross-platform) had a clause inserted for
  path/permission handling; Governance gained one new paragraph stating the explicit
  priority ordering between Principles VI and VII and the rest of the document
Removed sections: none
Templates requiring updates:
  - .specify/templates/plan-template.md ⚠ pending manual review (verify Constitution Check
    gate covers the two new principles, especially the Principle VI checksum/verification
    gate for any feature touching file transfer)
  - .specify/templates/spec-template.md ✅ no principle-specific references
  - .specify/templates/tasks-template.md ✅ no principle-specific references
  - .specify/templates/checklist-template.md ✅ no principle-specific references
Follow-up TODOs: none
-->

# go-sync Constitution
<!-- go-sync: a Go CLI tool and a companion daemon that keep things in sync. -->

## Core Principles

### I. Library-First
Every capability starts as a standalone Go package under an internal or importable module
path, independent of the CLI or daemon entry point. Packages MUST be self-contained,
independently testable via `go test`, and documented with package-level doc comments.
No package exists solely to organize code with no clear, independently usable purpose.
The CLI and the daemon are both thin adapters over these packages — they MUST NOT contain
sync logic that isn't also reachable and testable as a library call.

**Rationale**: go-sync ships two front ends (CLI and daemon) from one codebase. Keeping
sync logic in plain Go packages, rather than embedded in `main` or command handlers,
is what makes it possible to test, reuse, and evolve that logic without duplicating it
across both front ends.

### II. CLI & Daemon Interface
Every user-facing capability MUST be reachable from the CLI, and every capability the
daemon runs in the background MUST be exposed for one-shot invocation from the CLI as
well. The CLI follows a text in/out protocol: input via stdin or flags/args, results to
stdout, diagnostics and errors to stderr. Every command that produces structured output
MUST support both a human-readable format and a `--json` (or equivalent) machine-readable
format. The daemon MUST expose a control/status surface (e.g., a CLI subcommand or local
socket) rather than requiring users to inspect logs or process state directly.

**Rationale**: A sync tool is inspected and scripted as often as it's run interactively.
A consistent, scriptable text protocol and a first-class way to query daemon state keep
both usage modes trustworthy and automatable.

### III. Test-First (NON-NEGOTIABLE)
TDD is mandatory for all new behavior: tests are written first, reviewed and approved,
confirmed to fail, and only then is the implementation written. The Red-Green-Refactor
cycle MUST be followed strictly — no implementation commit lands without a preceding
failing test that it makes pass. This applies to library packages, CLI commands, and
daemon behaviors alike.

**Rationale**: Sync tools fail silently and expensively (lost, duplicated, or corrupted
data) when behavior drifts from intent. Writing the test first forces the intended
behavior to be stated before it can be accidentally violated by the implementation.

### IV. Integration Testing
Integration tests are required, beyond unit tests, wherever go-sync crosses a boundary:
- Contract tests for any new library package's public API
- Tests covering the CLI-to-daemon control/status contract whenever it changes
- Tests covering the actual sync protocol against real or faithfully simulated
  filesystems, network endpoints, or external stores it synchronizes with
- Tests for any shared schema (config file format, wire protocol, on-disk state) whenever
  that schema changes

**Rationale**: Most real-world sync bugs live at the seams — between CLI and daemon,
between go-sync and the filesystem/network it syncs against, or across a schema change —
not inside a single function, so those seams are where testing effort must concentrate.

### V. Observability, Simplicity & Idiomatic Go
The daemon MUST emit structured logs (with timestamps and severity) for every sync
operation it performs — including the checksum of each transferred file and the result of
its verification — so behavior can be reconstructed after the fact without a debugger.
The CLI MUST surface errors with enough context to act on them, not just a bare failure.
Beyond that, the project follows YAGNI: implementations start as simple as the current
requirement allows, speculative abstractions and unused configuration knobs are not added
ahead of need, and added complexity (a new dependency, a new abstraction layer, a new
concurrency primitive) MUST be justified against a concrete, current requirement. The
project also follows KISS: given two designs that satisfy the same requirement, the
simpler one MUST be chosen; indirection, generics, or a new interface are introduced only
once a concrete second use case needs them, never in anticipation of one. All Go code
MUST additionally be idiomatic: follow Effective Go and standard community conventions —
errors are returned values (not control flow via panic/recover for expected failures),
interfaces are small and defined at the point of use, package names are short and free of
stutter, and `gofmt`/`go vet` cleanliness is non-negotiable.

**Rationale**: A background daemon that silently gets sync wrong is worse than one that
fails loudly, and unnecessary complexity in a sync tool multiplies the ways it can get
sync wrong. Structured logs make the daemon's behavior debuggable after the fact; YAGNI
keeps the surface area small enough to actually reason about. KISS reinforces the same
goal at the design-choice level, and idiomatic Go keeps the codebase readable to any Go
developer without go-sync-specific context.

### VI. Data Consistency & Integrity (Highest Priority)
Every synced file MUST have a content checksum computed to detect corruption or tampering.
SHA-256 is the required default; BLAKE3 MAY be adopted as a performance-driven alternative
only after evaluation, but a non-cryptographic hash (e.g. CRC32) MUST NEVER be used for
integrity verification. After a file is transferred, the checksum MUST be recomputed on the
destination side from the bytes actually written to disk, and compared against the checksum
computed at the source before sending. A file MUST NOT enter the "synced" state in the local
index until the destination checksum matches the source checksum; on mismatch it remains
marked pending/failed. On mismatch, the system MUST automatically retransmit the file, up to
a configurable maximum number of attempts (e.g. 3), applying backoff between attempts. If
the checksum still mismatches after the maximum attempts, the system MUST log an explicit
error and reflect it in status output (e.g. `syncgo status`) — it MUST NEVER hide the
failure or mark the file as synced incorrectly. The lightweight hash used to decide "has
this file changed and does it need to be resent?" (which MAY be cached by mtime + size) is
a distinct concept from the post-transfer integrity checksum above, which is always
recomputed from actual on-disk content, never from cache.

**Rationale**: A sync tool that silently loses or corrupts data is worse than useless — it
is actively dangerous, because users trust it to be a faithful copy. Verifying before
trusting, and failing loudly rather than silently, is the one guarantee this project cannot
compromise on. This is why Data Consistency & Integrity is this constitution's
highest-priority principle: no other principle, and no optimization introduced under any
other principle (performance, parallelism, caching), may be implemented in a way that
reduces these guarantees.

### VII. Performance (Subordinate to Data Consistency)
Performance work is welcome, but only within the guarantees of Principle VI. The
lightweight change-detection hash MAY be cached by mtime + file size to avoid rereading and
rehashing unchanged files, reducing I/O cost in large directories — this cache MUST NEVER
be used for, or substituted for, the post-transfer integrity checksum (Principle VI), which
is always recomputed. Multiple files MAY be transferred and verified in parallel via a
configurable worker pool, provided each file individually still passes checksum
verification before being marked synced. State/index scanning MUST scale reasonably with
the number of files — avoid recomputing the entire directory from scratch every cycle when
watch mode is active.

**Rationale**: Large directories make naive full-rescans and unbounded rehashing
prohibitively slow, so caching and parallelism are necessary — but only in the parts of the
pipeline (change detection, scheduling) where speed cannot compromise the correctness
guarantees Principle VI establishes for the parts that actually decide whether a file is
trusted as synced.

## Additional Constraints

- The project targets a single `go.mod` module; dependencies are added only when the
  standard library genuinely cannot cover the need, and each new dependency MUST be
  justified in the PR that introduces it.
- Code MUST pass `gofmt -l` (no diff) and `go vet` cleanly before merge; a linter
  configuration, if adopted, is enforced the same way.
- Code MUST follow idiomatic Go conventions (Effective Go, standard project layout,
  error-as-value handling, small purpose-built interfaces) rather than patterns carried
  over from other languages.
- go-sync MUST remain cross-platform wherever the standard library allows it (at minimum
  Linux, macOS, Windows), adjusting for differences in file paths and permissions across
  platforms, unless a specific feature is explicitly scoped to one platform, in which case
  that scoping is documented at the point it's introduced.
- The daemon MUST shut down gracefully on termination signals (finishing or safely
  aborting in-flight sync operations) and MUST be safe under concurrent access from
  multiple CLI invocations.
- Security: credentials MUST NEVER be stored in plaintext; SSH transport MUST use the
  user's existing SSH keys, and HTTP(S) transport MUST use properly protected certificates
  or tokens; plain HTTP without TLS MUST NEVER be a valid transport option.
- Connection reliability: the system MUST automatically reconnect with exponential backoff
  if a transport connection (SSH or HTTP) drops.
- Idempotency: running sync repeatedly with no changes in the directory MUST NOT trigger
  unnecessary transfers or checksum recomputation.
- Transport abstraction: transport MUST be abstracted behind a small, consumer-defined
  `Transport` interface — the sync engine package defines the minimal interface it needs
  (accept interfaces, return structs) rather than depending on a concrete transport type —
  so SSH, HTTP(S), and future transports can be supported without rewriting the sync
  engine.
- Linting: the project MUST run clean under `go vet` and an aggregating linter (e.g.
  `golangci-lint`, including `staticcheck`) as part of the build pipeline.
- Error handling: errors that add context MUST be wrapped with `fmt.Errorf("...: %w", err)`
  to preserve the chain so `errors.Is`/`errors.As` work correctly; `panic`/`recover` MUST
  NEVER be used for normal flow control, reserved only for truly unrecoverable conditions
  (e.g. invalid internal configuration); checksum-mismatch, transport-connection, and I/O
  failures MUST have their own sentinel/typed errors where that allows callers to handle
  them differently.
- Concurrency: goroutines, channels, and `context.Context` MUST be used correctly for
  cancellation and timeouts — daemon shutdown MUST propagate cancellation to the watcher,
  sync engine, and open connections with no goroutine leaks; `sync.Mutex`/`sync.RWMutex`
  are used only where needed, preferring channels for orchestration when that makes the
  design clearer.
- Project layout: the project follows a predictable structure (`cmd/syncgo` for the
  binary, `internal/` for code not intended for external reuse) rather than a single
  monolithic `main` package.
- Testing conventions: tests use table-driven style with the standard `testing` package,
  descriptive names (`TestX_ConditionY_ResultZ`), and MUST cover the critical consistency
  paths from Principle VI (checksum verification, retransmission, conflicts).
- Documentation: every exported identifier (function, type, method) MUST have a godoc
  comment beginning with the identifier's own name, per standard Go convention.

## Development Workflow

- All changes land through pull requests; direct pushes to `main` are not used for
  feature work.
- Every PR MUST demonstrate the Test-First cycle (Principle III) in its commits or
  description, and MUST pass `gofmt`, `go vet`, and the full test suite (unit and
  integration) before merge.
- Code review MUST explicitly check new or changed behavior against the Core Principles
  above; a reviewer who cannot verify compliance requests changes rather than approving.
- Any deviation from a Core Principle MUST be called out explicitly in the PR description
  with its justification, rather than left implicit.

## Governance

This constitution supersedes any other stated practice or convention for go-sync.
Amendments are made by editing this file via a PR that states the change and its
rationale; the PR description records the resulting version bump per the policy below.

Versioning policy (semantic versioning applied to this document):
- MAJOR: backward-incompatible removal or redefinition of a Core Principle or governance
  rule.
- MINOR: a new principle or section is added, or existing guidance is materially expanded.
- PATCH: wording, typo, or clarification fixes that don't change a rule's meaning.

Every PR/review MUST verify compliance with this constitution; unjustified complexity
MUST be flagged in review rather than merged. Use each feature's own planning artifacts
(spec, plan) for runtime development guidance beyond what this document covers.

Priority ordering: Data Consistency & Integrity (Principle VI) takes precedence over
Performance (Principle VII), which takes precedence over all other requirements in this
document. No optimization — performance, parallelism, or caching — introduced under any
principle may be implemented in a way that reduces the integrity guarantees Principle VI
establishes.

**Version**: 1.2.0 | **Ratified**: 2026-09-11 | **Last Amended**: 2026-09-11
