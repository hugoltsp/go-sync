# Phase 0 Research: Fix Re-Sync Duplication Loop & Improve Transfer Logging

## 1. Root cause of the duplication/ping-pong loop

**Decision**: Fix it at the single point that already gates every path the sync engine
considers: `watcher.IgnoreMatcher`. Unconditionally append a `"*.part"` pattern to the
always-excluded pattern list `daemon.New` already builds (alongside the `.syncgo` state
dir, the error-log path, and the config file), rather than adding new logic anywhere
else.

**Why this closes the loop**: `IgnoreMatcher` is consulted from all three places a
`.part` artifact could otherwise be mistaken for real content:
- `Engine.Scan()` (`internal/syncengine/engine.go:194,199`) — the full periodic/startup
  reconciliation pass.
- `Engine.evaluate()` (`internal/syncengine/engine.go:131`) — the per-path check driven
  by both `Scan` and incremental `Reconcile`.
- `Watcher.handleRaw()` (`internal/watcher/watcher.go:108`) — fsnotify event filtering,
  so a `.part` file being written by the *peer's* incoming transfer never even reaches
  the local change queue in watch mode.

Because `remotePath + ".part"` (`internal/syncengine/transfer.go:53`) is written
directly inside the paired directory by both the SSH (`internal/transport/ssh/ssh.go`)
and HTTP (`internal/transport/http/server.go`) destination writers, and only renamed to
the final name after checksum verification (`transfer.go:86`), a single ignore rule
covering that suffix means: neither device's own scan ever treats an in-progress `.part`
artifact as new/changed (FR-001, FR-002), the destination never becomes visible under
its final name until verified — already true today via the rename-after-verify sequence
(FR-004) — and a receiving device never reflexively pushes the artifact back to its
source (FR-006), because it never sees it as a change in the first place.

**Alternatives considered**:
- Teach each of the three call sites above to special-case the `.part` suffix
  independently. Rejected: duplicates the same rule three times and risks missing a
  fourth call site in the future (violates KISS/DRY; `IgnoreMatcher` already exists
  exactly to centralize this kind of rule).
- An in-flight-transfer registry consulted by `Scan`/`Reconcile` instead of a naming
  convention. Rejected as the primary fix: it only helps within one daemon process and
  does nothing for the *peer's* daemon independently re-discovering the same `.part`
  file — which is the actual cross-device ping-pong mechanism reported in the bug. (A
  lightweight version of this idea is still used for FR-003; see §3.)

## 2. Cleaning up artifacts already left behind (FR-011)

**Decision**: Fold cleanup into `Engine.Scan()`'s existing directory walk. When a visited
path is excluded specifically because it matches the `.part` suffix, and its
modification time is older than a fixed staleness threshold, remove it from disk
(best-effort; a removal failure is logged, not fatal to the scan). No separate walk, no
new persisted state.

**Staleness threshold**: a fixed constant, 1 hour. Long enough that no plausible
LAN transfer of even a very large file is ever mistaken for garbage; short enough that
artifacts abandoned by a crash, or produced by this very bug before the fix was deployed,
are swept up automatically the next time any full scan runs (daemon startup, a poll tick,
or a one-shot `syncgo sync` — all of which call the same `RunOnce` → `Scan` path,
consistent with Principle I: library code shared by both front ends).

**Why age-gated, not immediate**: an unconditional "any `.part` file gets deleted"
approach would race the *peer* device's own in-progress write into this same directory
over SSH/HTTP — deleting bytes out from under a currently-active, legitimate transfer.
Gating on age keeps the fix safe under Principle VI (never destructively interfere with
data in a way that could corrupt an in-flight, still-valid operation).

**Alternatives considered**:
- Clean up once at process start only. Rejected: misses artifacts that accumulate while
  an already-running daemon is up (e.g., the *peer* crashed mid-transfer hours into this
  daemon's uptime), and adds a "have I already done this" flag that a per-scan check
  doesn't need.
- A new `syncgo.yaml` knob for the staleness window. Rejected for now (YAGNI) — a fixed,
  generously conservative constant covers the reported problem; a config knob can be
  added later if real deployments need tuning.

## 3. Preventing a file from being transferred twice at once (FR-003)

**Decision**: Add a small in-process guard inside `Transferer`: a mutex-protected set of
relative paths currently being transferred. `TransferWithRetry` checks and registers the
path before starting, and removes it when the attempt (all retries) finishes; a path
already in the set is skipped with a log line rather than started a second time.

**Why**: within one daemon process, `RunOnce`/`Reconcile`/`apply` already run
strictly sequentially (single goroutine; `runWatch`/`runPoll` never execute
concurrently, and `apply` loops over transfers synchronously) — so genuine overlap
today can only come from a separate process (`syncgo sync`) racing an already-running
daemon's own `RunOnce` against the same file, per the constitution's existing "daemon
MUST be safe under concurrent access from multiple CLI invocations" requirement. This
guard directly prevents that specific symptom (double-sending the same file) without
attempting to solve general CLI/daemon concurrency safety end-to-end, which is out of
this feature's scope.

**Alternatives considered**:
- OS-level file locking (e.g., a lock file per synced path, or one global lock). Rejected
  as heavier than the problem calls for — an in-memory guard is enough to stop the one
  failure mode FR-003 describes, and a full cross-process locking scheme would be new
  surface area unjustified by a concrete current requirement (YAGNI).

## 4. Transfer progress/start/completion logging (FR-007–FR-010)

**Decision**: No change to the `transport.Transport` interface. Log a "transfer started"
entry immediately before calling `Transport.SendFile` (file name, direction, source
size, start time). While `SendFile` runs, a ticker goroutine polls the peer's `.part`
file size via the transport's existing `RemoteFileSize` method every 2 seconds and logs
one progress entry per tick (bytes written so far, total, percentage); the ticker is
stopped the moment `SendFile` returns. Completion is logged as it already is on success
(`transfer.go:101`, via `logging.TransferFields`) and extended equivalently on the
existing failure path (`retry.go:123`) to include the same file name/checksum/duration
shape.

**Why this satisfies "no flooding for small/fast transfers" without a separate
threshold**: the ticker is only started once a transfer begins and only fires after 2
elapsed seconds; a transfer that finishes before its first tick (the overwhelming
majority of small files) never produces a progress line at all. This is a natural,
config-free throttle rather than a second size-based knob to reason about (KISS).

**Why polling `RemoteFileSize` instead of instrumenting the transports**: it reuses a
method every `Transport` implementation (SSH, HTTP, and their `sshtest`/`httptest`
fakes) already provides, so `contracts/transport.md` and the transport contract test
suite are untouched. It also reports what has actually landed on the destination's
disk — the number an operator diagnosing a stuck transfer actually wants — rather than
how many bytes the source has merely read into a buffer so far, which is arguably a
closer fit to constitution Principle VI's "verify from bytes actually on disk" spirit
than an in-flight byte-counter would be.

**Alternatives considered**:
- Add a progress-callback parameter to `Transport.SendFile`/`ReceiveFile` and instrument
  each implementation with a counting `io.Reader`. Rejected: a materially larger, and
  interface-breaking, change (touches `ssh/`, `http/`, both test doubles, and the shared
  contract tests) for a marginal accuracy improvement over polling.
- Poll the *local* source file's read progress instead of the remote size. Rejected:
  reports what's been read, not what's been durably written on the other side, which is
  less useful for exactly the "diagnose a stuck transfer" scenario SC-004 targets.

## 5. Scope confirmation from Technical Context

No new dependencies are required (stdlib `time`/`sync`/`path/filepath`, already-vendored
`fsnotify`, already-used `log/slog` cover every decision above). No schema/version bump
to `internal/index`'s on-disk `FileRecord` JSON: in-flight transfer state (§3, §4) is
runtime-only and is never persisted, so there is nothing for `syncgo status` or a daemon
restart to reconcile — an in-flight transfer interrupted by a restart is simply picked
back up as a fresh transfer on the next scan, exactly as today.

## 6. Addendum (post `/speckit-analyze`): closing three coverage gaps

`/speckit-analyze` found three gaps between spec.md and the design above. All three are
resolved by extending the design, not by narrowing the spec:

**6.1 — Completion logging (FR-009) must include duration on success, not just failure.**
§4 above only extended the *failure* completion log with `duration_ms`, leaving the
*success* event (`transfer verified`) unchanged — but FR-009 requires duration on the
completion of *each* transfer, success or failure. **Decision**: track `startedAt :=
time.Now()` at the top of `TransferFile` (the same point the new "transfer started" log
is emitted from §4) and extend the existing `logging.TransferFields` call with an added
`elapsed time.Duration` parameter, so the success log gains `duration_ms` the same way
the failure log already does. No alternative considered beyond this — it's a direct,
minimal fix to close the gap §4 left.

**6.2 — Receive-direction transfers (`conflict.go`'s `pullRemote`) currently log
nothing at all.** §4's design only instruments `Transferer.TransferFile`, which is
always a *send*. But `pullRemote` (used by `latestWins`/`keepBoth` conflict resolution
to pull the peer's version down) is a real content transfer with its own checksum and
index update, and currently emits zero log lines — a pre-existing Principle V gap this
feature is well-positioned to close, especially since contracts/transfer-log-events.md
already declares a `"receive"` value for `direction` that nothing previously produced.
**Decision**: emit `transfer started` (`direction="receive"`) immediately before
`pullRemote`'s `Transport.ReceiveFile` call, and a completion log (reusing the same
extended `logging.TransferFields`, `outcome="success"`, from 6.1) immediately after the
checksum is computed. **No `transfer progress` ticker for pulls**: unlike `TransferFile`,
`pullRemote` writes directly to the final local path with no separate in-progress
artifact (no `.part` staging) to poll — polling the local destination file's size while
it's mid-write would report the same "currently being written to" number `RemoteFileSize`
polling avoids relying on for sends, so it's left out rather than adding a second,
architecturally different progress mechanism for what is, in practice, a rarer code path
(conflict resolution only). This can be revisited later if pulled files turn out to be
large enough in practice for progress visibility to matter (YAGNI for now).

**6.3 — The fsnotify/watch-mode call site (one of §1's three call sites) had no test
coverage.** §1 identified `Watcher.handleRaw()` as one of three places the `*.part`
exclusion needed to reach, but the only integration-level regression test for the
duplication/ping-pong bug (tasks.md's integration test) exercised `trigger: poll` only.
**Decision**: this needs no new *production* code (the fix is the single shared
`IgnoreMatcher` instance from §1, already wired to the watcher) — only test coverage:
a unit test asserting `Watcher` never emits an `Event` for a `*.part` path, plus
broadening the integration test to also run under `trigger: watch`.
