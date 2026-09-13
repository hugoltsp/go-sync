# Quickstart: validating the re-sync loop fix and transfer logging

Prerequisites: this feature implemented per plan.md/tasks.md; Go 1.23+ toolchain;
repo built via `go build ./cmd/syncgo`.

## 1. Automated validation (primary)

```sh
go vet ./...
gofmt -l .                                    # must print nothing
go test ./... -race -timeout 5m               # full unit + integration suite
go test ./internal/syncengine/... -run TestEngine -v
go test ./internal/daemon/... -v
go test ./test/integration/... -run TestUS -v # story-level integration coverage
```

Expect new/updated table-driven tests (added under Phase 2/3, per constitution
Principle III — written before the corresponding fix) covering, at minimum:
- A `.part`-suffixed path is excluded by `Engine.Scan`, `Engine.Reconcile`, and
  `Watcher`'s fsnotify filtering (contracts/part-suffix-exclusion.md rule 1).
- A stale (>1h old) `.part` file is removed by `Engine.Scan`; a fresh one is not
  (rule 3).
- `TransferWithRetry` rejects/skips a second concurrent attempt on the same path while
  one is already in flight (data-model.md's `InFlightTransfer` guard).
- The `transfer started`/`transfer progress`/`transfer verified`/`transfer failed after
  all retries` log events are emitted with the fields in
  contracts/transfer-log-events.md, and no `transfer progress` line is emitted for a
  transfer that completes before the first 2s tick.

## 2. Manual end-to-end validation (the reported bug)

Reproduces User Story 1's acceptance scenarios directly, using two local paired
directories to simulate two devices (matching how `test/integration`'s existing
`us1_daemon_test.go`/`us3_daemon_test.go` set up in-process peers).

1. Configure a short sync interval (`trigger: poll`, `poll_interval: 1s`) and
   `mode: bidirectional` in both peers' `syncgo.yaml`, pointed at each other over the
   local transport of your choice (SSH or HTTP — either exercises the same fix, since
   both destination writers use the same `.part` convention).
2. Start both daemons: `syncgo daemon start`.
3. Create a large file (large enough that writing/transferring it takes noticeably
   longer than 1 second — e.g., a synthetic ~500MB file written with a throttled `dd` or
   copied from a slow source) inside device A's synced directory.
4. While the transfer is still running (multiple 1s poll cycles will elapse before it
   completes), inspect device B's synced directory: **expect no `*.part` file to ever
   appear in `syncgo status` output or be treated as a new/changed file by device B's own
   log lines** — it should only become visible, once, under its final name after
   verification.
5. Once complete, inspect both directories: **expect exactly one copy of the file on
   each device**, byte-identical, with no `.part`, `.part.part`, or other duplicate
   artifact left behind anywhere in the tree.
6. Tail both daemons' logs during step 3–5: **expect a `transfer started` line, periodic
   `transfer progress` lines (roughly every 2s while the large transfer runs), and a
   final `transfer verified` line** with the file's path and checksum — sufficient to
   narrate the whole transfer from logs alone (SC-003).

## 3. Manual validation (legacy cleanup)

1. Stop the daemon. Manually create a fake orphaned artifact:
   `touch -d '2 hours ago' <synced-dir>/leftover.bin.part` (or equivalent on your
   platform) to simulate a `.part` file abandoned by the pre-fix bug.
2. Start the daemon (or run `syncgo sync` once).
3. **Expect `leftover.bin.part` to be gone** after that single run, with no operator
   action beyond starting/running the tool (FR-011, SC-006).
4. Repeat with a `.part` file whose mtime is a few seconds old (simulating a genuinely
   in-progress peer transfer): **expect it to survive** that same run.
