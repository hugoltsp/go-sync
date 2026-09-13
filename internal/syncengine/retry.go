package syncengine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/transport"
)

// ErrAlreadyInFlight is returned by TransferWithRetry when relPath is
// already being transferred by another in-progress call (FR-003) —
// e.g. a one-shot `syncgo sync` racing a running daemon's own cycle over
// the same file.
var ErrAlreadyInFlight = errors.New("transfer already in flight for this path")

// RetryPolicy bounds how many times a failed transfer is retried and how
// long to wait between attempts (FR-010).
type RetryPolicy struct {
	MaxAttempts int
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
}

// DefaultRetryPolicy is a reasonable default: 3 attempts, starting at
// 500ms and doubling, capped at 5s.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 3, BaseBackoff: 500 * time.Millisecond, MaxBackoff: 5 * time.Second}
}

func (p RetryPolicy) backoff(attempt int) time.Duration {
	d := p.BaseBackoff
	for i := 1; i < attempt; i++ {
		d *= 2
		if d > p.MaxBackoff {
			return p.MaxBackoff
		}
	}
	return d
}

// TransferWithRetry attempts TransferFile up to policy.MaxAttempts times
// with backoff between attempts (FR-010). A connection error triggers an
// explicit reconnect attempt before retrying (FR-012), rather than
// hammering a dead connection. If every attempt fails, the FileRecord is
// marked failed and the error is returned so the caller can log it to
// the dedicated error record (FR-011/FR-019).
func (tr *Transferer) TransferWithRetry(ctx context.Context, relPath string, policy RetryPolicy) error {
	if !tr.tryBeginTransfer(relPath) {
		if tr.Logger != nil {
			tr.Logger.Warn("transfer skipped: already in flight", slog.String("path", relPath))
		}
		return ErrAlreadyInFlight
	}
	defer tr.endTransfer(relPath)

	startedAt := time.Now()
	var lastErr error

	for attempt := 1; attempt <= policy.MaxAttempts; attempt++ {
		rec, ok := tr.Index.Get(relPath)
		if !ok {
			rec = &index.FileRecord{Path: relPath, SyncStatus: index.StatusPending}
		}
		rec.AttemptCount = attempt
		tr.Index.Put(rec)

		err := tr.TransferFile(ctx, relPath)
		if err == nil {
			return nil
		}
		lastErr = err

		if tr.Logger != nil {
			tr.Logger.Warn("transfer attempt failed", slog.String("path", relPath), slog.Int("attempt", attempt), slog.Any("error", err))
		}

		if attempt == policy.MaxAttempts {
			break
		}

		if errors.Is(err, transport.ErrConnection) {
			if connectErr := tr.reconnectWithBackoff(ctx, policy); connectErr != nil {
				lastErr = connectErr
				break
			}
			continue
		}

		select {
		case <-time.After(policy.backoff(attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	tr.markFailed(relPath, lastErr, time.Since(startedAt))
	return lastErr
}

// reconnectWithBackoff retries Connect a few times with backoff — used
// when a transfer failed because the connection dropped (FR-012).
func (tr *Transferer) reconnectWithBackoff(ctx context.Context, policy RetryPolicy) error {
	var lastErr error
	for attempt := 1; attempt <= policy.MaxAttempts; attempt++ {
		if err := tr.Transport.Connect(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-time.After(policy.backoff(attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return lastErr
}

// markFailed records that relPath exhausted every retry attempt without
// verifying (FR-011): the FileRecord is marked failed, with an explicit,
// visible error — it is never marked synced. elapsed is the total time
// since the first attempt started, logged alongside the failure so a
// failed transfer is diagnosable from logs alone exactly as a successful
// one is (FR-009).
func (tr *Transferer) markFailed(relPath string, err error, elapsed time.Duration) {
	rec, ok := tr.Index.Get(relPath)
	if !ok {
		rec = &index.FileRecord{Path: relPath}
	}
	rec.SyncStatus = index.StatusFailed
	if err != nil {
		rec.LastError = err.Error()
		rec.LastErrorType = ClassifyTransferError(err)
	}
	tr.Index.Put(rec)

	if tr.Logger != nil {
		tr.Logger.Error("transfer failed after all retries",
			slog.String("path", relPath), slog.Any("error", err), slog.Int64("duration_ms", elapsed.Milliseconds()))
	}
}

// ClassifyTransferError maps a transfer error to one of the error types
// data-model.md's ErrorRecordEntry expects (FR-019), so status output
// and the error log show a stable category rather than free-form text.
func ClassifyTransferError(err error) string {
	switch {
	case errors.Is(err, transport.ErrChecksumMismatch):
		return "checksum_mismatch"
	case errors.Is(err, transport.ErrConnection):
		return "connection_error"
	case errors.Is(err, transport.ErrIO):
		return "io_error"
	default:
		return "unknown"
	}
}
