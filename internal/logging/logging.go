// Package logging configures syncgo's structured logging (constitution
// Principle V: Observability, Simplicity & Idiomatic Go).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

// New builds a slog.Logger writing structured (JSON) logs to w at the given
// level ("debug", "info", "warn", "error" — case-insensitive).
func New(w io.Writer, level string) (*slog.Logger, error) {
	lvl, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lvl})
	return slog.New(handler), nil
}

// Default returns a logger writing to stderr at info level — used where no
// configured logger is available yet (e.g. before config is loaded).
func Default() *slog.Logger {
	logger, _ := New(os.Stderr, "info")
	return logger
}

// ParseLevel converts syncgo.yaml's log_level string into a slog.Level.
func ParseLevel(level string) (slog.Level, error) {
	switch level {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unknown log level %q: must be debug, info, warn, or error", level)
	}
}

// TransferFields returns structured slog attributes for a completed
// transfer, always including the file's checksum, verification result,
// and duration (constitution Principle V; FR-009) so behavior can be
// reconstructed after the fact without a debugger — on success or
// failure alike.
func TransferFields(path, checksum, outcome string, attempt int, elapsed time.Duration) []any {
	return []any{
		slog.String("path", path),
		slog.String("checksum", checksum),
		slog.String("outcome", outcome),
		slog.Int("attempt", attempt),
		slog.Int64("duration_ms", elapsed.Milliseconds()),
	}
}

// TransferStartedFields returns structured slog attributes for a
// transfer's start event (FR-007). direction is "send" or "receive".
func TransferStartedFields(path, direction string, sizeBytes int64, attempt int) []any {
	return []any{
		slog.String("path", path),
		slog.String("direction", direction),
		slog.Int64("size_bytes", sizeBytes),
		slog.Int("attempt", attempt),
	}
}

// TransferProgressFields returns structured slog attributes for one
// progress tick of an in-progress transfer (FR-008). percent is clamped
// to [0, 100] even if bytesDone momentarily exceeds bytesTotal.
func TransferProgressFields(path string, bytesDone, bytesTotal int64, elapsed time.Duration) []any {
	var percent int64
	if bytesTotal > 0 {
		percent = bytesDone * 100 / bytesTotal
	}
	if percent > 100 {
		percent = 100
	}
	if percent < 0 {
		percent = 0
	}
	return []any{
		slog.String("path", path),
		slog.Int64("bytes_done", bytesDone),
		slog.Int64("bytes_total", bytesTotal),
		slog.Int64("percent", percent),
		slog.Int64("elapsed_ms", elapsed.Milliseconds()),
	}
}
