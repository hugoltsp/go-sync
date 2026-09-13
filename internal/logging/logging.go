// Package logging configures syncgo's structured logging (constitution
// Principle V: Observability, Simplicity & Idiomatic Go).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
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
// transfer, always including the file's checksum and verification result
// (constitution Principle V) so behavior can be reconstructed after the
// fact without a debugger.
func TransferFields(path, checksum, outcome string, attempt int) []any {
	return []any{
		slog.String("path", path),
		slog.String("checksum", checksum),
		slog.String("outcome", outcome),
		slog.Int("attempt", attempt),
	}
}
