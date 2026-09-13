package transport

import "errors"

// Sentinel errors distinguishing why a transfer step failed, so the sync
// engine can decide "retry the transfer" vs. "reconnect, then retry"
// (constitution Additional Constraints: error handling). Wrap these with
// fmt.Errorf("...: %w", ...) to preserve the chain for errors.Is/As.
var (
	// ErrChecksumMismatch means the destination content did not match the
	// source after a transfer (constitution Principle VI / FR-009).
	ErrChecksumMismatch = errors.New("checksum mismatch")

	// ErrConnection means the transport's connection to the peer failed
	// or dropped (FR-012).
	ErrConnection = errors.New("transport connection error")

	// ErrIO means a local or remote filesystem I/O operation failed,
	// distinct from a connection failure.
	ErrIO = errors.New("transport I/O error")
)
