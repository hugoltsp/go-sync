# Contract: Transport

The `internal/transport` package defines a single small interface that `internal/
syncengine` depends on. Neither the sync engine, the watcher, nor the checksum logic may
depend on anything SSH- or HTTP-specific — only on this contract (constitution Principle
I / Additional Constraints "Transport abstraction").

## Interface shape

```text
Transport interface {
    Connect(ctx context.Context) error
    Close() error
    IsConnected() bool

    SendFile(ctx context.Context, localPath, remotePath string, resumeFromOffset int64) error
    ReceiveFile(ctx context.Context, remotePath, localTempPath string, resumeFromOffset int64) error
    RemoteFileSize(ctx context.Context, remotePath string) (int64, bool, error) // size, exists
    RemoteModTime(ctx context.Context, remotePath string) (time.Time, bool, error) // modTime, exists
    Delete(ctx context.Context, remotePath string) error
    Rename(ctx context.Context, oldRemotePath, newRemotePath string) error
}
```

This is a planning-level contract (method names/signatures may be refined during
implementation); the behavioral guarantees below are what both implementations
(`internal/transport/ssh`, `internal/transport/http`) MUST uphold identically.

## Behavioral guarantees (both implementations)

1. **Connect/Close/IsConnected**: `Connect` must be safely retryable after a failure or
   a `Close`; `IsConnected` must reflect live connection state, used to drive FR-012's
   automatic-reconnect loop.
2. **RemoteModTime**: added so conflict resolution (FR-007, `internal/syncengine/conflict.go`)
   can compare "which side changed more recently" without a remote-execution RPC —
   SFTP's `Stat` and HTTP's `Last-Modified` header both expose this natively.
3. **SendFile/ReceiveFile resumability**: given a non-zero `resumeFromOffset`, both
   implementations must continue writing from that offset rather than restarting from
   byte 0 (research.md "Large-file transfer & resumability"). Neither method computes or
   checks the integrity checksum itself — that happens one layer up in `syncengine`,
   after the write completes, from the bytes actually on disk (constitution Principle
   VI). This keeps the checksum gate transport-agnostic (FR-010).
4. **Authentication**: `Connect` is where transport-specific auth happens (SSH key pair
   + `known_hosts`, or HTTP mTLS/bearer token). Neither method signature above exposes
   credentials to the caller — they are configured into the `Transport` implementation
   at construction time from `PairedDirectory.TransportConfig`, never logged (Additional
   Constraints: security).
5. **Errors**: connection-related failures MUST be distinguishable from I/O failures
   (e.g. via sentinel/typed errors — constitution Additional Constraints: error
   handling), so `syncengine` can decide "retry the transfer" vs. "attempt reconnect
   first, then retry."
6. **Cross-platform paths**: `remotePath`/`localTempPath` are always passed as
   forward-slash-normalized relative paths at this layer; each implementation is
   responsible for adapting to the destination OS's path conventions.

## Contract tests (`test/integration/`)

Both `ssh` and `http` implementations run against the *same* table-driven contract test
suite (a real local SSH server and a real local HTTPS server spun up in-process for
tests — no mocks), asserting: connect/close/reconnect behavior, resumed transfer
continuing from the right offset, delete, rename, and error-type distinguishability on a
forced connection drop.
