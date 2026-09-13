// Package transport defines the small, consumer-defined interface that
// abstracts how syncgo moves bytes and metadata between two paired
// devices (contracts/transport.md). The sync engine depends only on this
// interface, never on SSH- or HTTP-specific details (constitution:
// Transport abstraction).
package transport

import (
	"context"
	"time"
)

// Transport is implemented by each concrete transport (SSH/SFTP,
// HTTP(S)). Implementations must be safe to Connect again after a Close
// or a failure.
//
// Neither SendFile nor ReceiveFile compute or check the integrity
// checksum themselves — that happens one layer up, in the sync engine,
// after the write completes, from the bytes actually on disk
// (constitution Principle VI). This keeps the checksum gate
// transport-agnostic.
type Transport interface {
	// Connect establishes (or re-establishes) the connection, performing
	// whatever authentication the implementation requires.
	Connect(ctx context.Context) error

	// Close releases the connection. Safe to call multiple times.
	Close() error

	// IsConnected reports whether the transport currently has a live
	// connection, without performing network I/O.
	IsConnected() bool

	// SendFile transfers the local file at localPath to remotePath on the
	// peer. If resumeFromOffset > 0, the implementation resumes writing
	// from that byte offset instead of restarting from zero.
	SendFile(ctx context.Context, localPath, remotePath string, resumeFromOffset int64) error

	// ReceiveFile transfers remotePath from the peer into the local file
	// at localTempPath. If resumeFromOffset > 0, the implementation
	// resumes writing from that byte offset.
	ReceiveFile(ctx context.Context, remotePath, localTempPath string, resumeFromOffset int64) error

	// RemoteFileSize reports the size of remotePath on the peer, and
	// whether it exists at all — used to decide a resume offset.
	RemoteFileSize(ctx context.Context, remotePath string) (size int64, exists bool, err error)

	// RemoteModTime reports remotePath's modification time on the peer,
	// and whether it exists — used by conflict resolution (FR-007) to
	// compare "which side changed more recently" without needing a
	// remote-execution RPC.
	RemoteModTime(ctx context.Context, remotePath string) (modTime time.Time, exists bool, err error)

	// Delete removes remotePath on the peer.
	Delete(ctx context.Context, remotePath string) error

	// Rename moves oldRemotePath to newRemotePath on the peer without
	// re-transferring content.
	Rename(ctx context.Context, oldRemotePath, newRemotePath string) error
}
