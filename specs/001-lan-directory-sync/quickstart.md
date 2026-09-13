# Quickstart: Validating LAN Directory Sync

This walks through validating the feature end-to-end once it's implemented. It uses two
directories on the same machine over loopback as a stand-in for two physical devices on
a LAN — the transport contract (contracts/transport.md) doesn't distinguish "two
machines" from "two loopback addresses."

## Prerequisites

- `syncgo` built (`go build ./cmd/syncgo`).
- Two empty directories, e.g. `/tmp/device-a` and `/tmp/device-b`.
- For the SSH transport path: an SSH key pair and a reachable SSH server (or run the
  test suite's in-process test SSH server for a fully local check).
- For the HTTP(S) transport path: `syncgo` generates or is pointed at a TLS certificate
  for the receiving side (see `syncgo init` output).

## 1. Initialize both sides

```sh
cd /tmp/device-a && syncgo init --directory . --transport ssh
cd /tmp/device-b && syncgo init --directory . --transport ssh
```

Edit each `syncgo.yaml` so `remote.host`/`remote.remote_directory` point at the other
side (see contracts/cli.md for `config show|set`).

For the HTTP(S) transport specifically, when both sides run on the same machine (as in
this loopback-based walkthrough), also set `remote.local_port` on each side to a distinct
port for its own embedded server to listen on — otherwise both sides' embedded servers try
to bind the same `remote.port` and collide. Two real devices never need this: each binds
`remote.port` independently on its own machine.

**Expected**: `syncgo config show` on each side prints a valid, non-empty
configuration; any credential fields are redacted, never shown in plaintext (FR-018).

## 2. Start continuous sync (User Story 1)

```sh
syncgo daemon start   # on both device-a and device-b
```

Then:

```sh
echo "hello" > /tmp/device-a/note.txt
```

**Expected**: within a few seconds, `/tmp/device-b/note.txt` exists with the same
content (SC-001). Delete and rename it on device-b; both propagate back to device-a
(Acceptance Scenario 2).

**Expected (initial mirror)**: before making any new change, the very first `daemon
start` already produced a full mirror of whatever pre-existed on the source side
(Acceptance Scenario 3).

## 3. Ignore patterns

Add a `.syncignore` on device-a excluding `*.tmp`, create `scratch.tmp`.

**Expected**: `scratch.tmp` never appears on device-b (SC-008). Confirm via
`syncgo status --json` on device-a that it's not listed as pending or failed — it's
simply not tracked for transfer.

## 4. On-demand sync and status (User Story 2)

```sh
syncgo daemon stop      # on both sides
syncgo sync              # one-shot, on device-a
syncgo status --json    # on device-a
```

**Expected**: `sync` exits after one full pass and does not leave a background process
running. Running `syncgo sync` again immediately produces zero transfers (FR-013) —
verify via the structured log (no transfer log lines on the second run).

## 5. Checksum verification and forced failure (User Story 3)

With both daemons running again, interrupt the transport mid-transfer for a large file
(e.g. drop the network interface or kill the SSH connection while sending a multi-GB
test file) or corrupt a byte on the wire in a test harness.

**Expected**:
- The interrupted file is retried automatically with backoff (FR-010).
- If forced to fail every retry, `syncgo status` shows it under `failed_files` with an
  `error_type` of `checksum_mismatch` or `connection_error`, and `.syncgo-errors.log`
  gains a corresponding entry with a timestamp, the file path, and the error type
  (FR-019).
- The destination never ends up with a `.txt`/binary file matching the *final* name in
  a half-written state — only a `.part` temp file, if anything, is left behind
  (FR-014).
- `.syncgo-errors.log` itself is never copied to the other device (FR-020), and writing
  to it does not trigger another sync cycle (FR-021) — confirm by watching the log for
  an unexpected extra cycle immediately after an error is recorded.

## 6. Conflicting edit

Stop both daemons. Edit the same file's content differently on device-a and device-b.
Start both daemons again.

**Expected**: the conflict resolves per the configured `conflict_resolution` (default
`latest_wins`); with `keep_both` configured instead, both versions exist afterward under
distinct names, and the process does not crash (Acceptance Scenario 5, SC-007).

## 7. Build/lint gate

```sh
gofmt -l .        # must print nothing
go vet ./...      # must be clean
golangci-lint run # must be clean
go test ./...     # unit + integration
```
