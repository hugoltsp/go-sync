package logging

import (
	"bytes"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseLevel_TableDriven(t *testing.T) {
	tests := []struct {
		name    string
		level   string
		want    slog.Level
		wantErr bool
	}{
		{name: "debug", level: "debug", want: slog.LevelDebug},
		{name: "info", level: "info", want: slog.LevelInfo},
		{name: "empty defaults to info", level: "", want: slog.LevelInfo},
		{name: "warn", level: "warn", want: slog.LevelWarn},
		{name: "error", level: "error", want: slog.LevelError},
		{name: "unknown fails", level: "verbose", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseLevel(tt.level)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseLevel(%q) error = %v, wantErr %v", tt.level, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Errorf("ParseLevel(%q) = %v, want %v", tt.level, got, tt.want)
			}
		})
	}
}

func TestNew_WritesJSONWithChecksumField(t *testing.T) {
	var buf bytes.Buffer
	logger, err := New(&buf, "info")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	logger.Info("transfer verified", TransferFields("a.txt", "abc123", "success", 1, 250*time.Millisecond)...)

	out := buf.String()
	if !strings.Contains(out, "abc123") {
		t.Errorf("log output missing checksum field, got: %s", out)
	}
	if !strings.Contains(out, "\"outcome\":\"success\"") {
		t.Errorf("log output missing outcome field, got: %s", out)
	}
}

// TestTransferFields_IncludesDuration proves the completion-event fields
// carry a duration regardless of outcome (FR-009; contracts/transfer-log-
// events.md — success and failure alike must be able to answer "how long
// did this take" from a single log line).
func TestTransferFields_IncludesDuration(t *testing.T) {
	var buf bytes.Buffer
	logger, err := New(&buf, "info")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	logger.Info("transfer verified", TransferFields("a.txt", "abc123", "success", 1, 1500*time.Millisecond)...)

	out := buf.String()
	if !strings.Contains(out, "\"duration_ms\":1500") {
		t.Errorf("log output missing duration_ms field, got: %s", out)
	}
}

// TestTransferStartedFields proves the "transfer started" event carries
// the fields contracts/transfer-log-events.md documents (FR-007).
func TestTransferStartedFields(t *testing.T) {
	var buf bytes.Buffer
	logger, err := New(&buf, "info")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	logger.Info("transfer started", TransferStartedFields("a.txt", "send", 4096, 2)...)

	out := buf.String()
	for _, want := range []string{
		`"path":"a.txt"`,
		`"direction":"send"`,
		`"size_bytes":4096`,
		`"attempt":2`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log output missing %s, got: %s", want, out)
		}
	}
}

// TestTransferProgressFields proves the "transfer progress" event carries
// the fields contracts/transfer-log-events.md documents (FR-008), with
// percent clamped to [0, 100] even if bytesDone momentarily exceeds
// bytesTotal.
func TestTransferProgressFields(t *testing.T) {
	tests := []struct {
		name        string
		bytesDone   int64
		bytesTotal  int64
		wantPercent string
	}{
		{name: "midway", bytesDone: 50, bytesTotal: 200, wantPercent: `"percent":25`},
		{name: "clamped above total", bytesDone: 250, bytesTotal: 200, wantPercent: `"percent":100`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger, err := New(&buf, "info")
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			logger.Info("transfer progress", TransferProgressFields("a.txt", tt.bytesDone, tt.bytesTotal, 4*time.Second)...)

			out := buf.String()
			for _, want := range []string{
				`"path":"a.txt"`,
				`"bytes_done":` + strconv.FormatInt(tt.bytesDone, 10),
				`"bytes_total":` + strconv.FormatInt(tt.bytesTotal, 10),
				tt.wantPercent,
				`"elapsed_ms":4000`,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("log output missing %s, got: %s", want, out)
				}
			}
		})
	}
}
