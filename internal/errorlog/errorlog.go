// Package errorlog implements the dedicated transfer-error record
// (FR-019/020/021, data-model.md's ErrorRecordEntry): every transfer
// failure gets one line, the file is always excluded from sync, and
// writing to it never itself triggers a sync cycle.
package errorlog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// Entry is one logged transfer failure.
type Entry struct {
	Timestamp     time.Time `json:"timestamp"`
	FilePath      string    `json:"file_path"`
	ErrorType     string    `json:"error_type"`
	Detail        string    `json:"detail,omitempty"`
	AttemptNumber int       `json:"attempt_number,omitempty"`
}

// Log appends Entries to a single file, rotating it once when it grows
// past maxSizeMB (a single ".1" generation — a full rotating-log library
// is more than FR-019's "kept in check" requirement needs, YAGNI).
type Log struct {
	path         string
	maxSizeBytes int64

	mu sync.Mutex
}

// New creates a Log writing to path, rotating once it exceeds maxSizeMB
// (0 disables rotation).
func New(path string, maxSizeMB int) *Log {
	return &Log{path: path, maxSizeBytes: int64(maxSizeMB) * 1024 * 1024}
}

// Append records one failed-transfer entry (FR-019: at minimum a
// timestamp, the affected file, and the error type — all present here).
func (l *Log) Append(e Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := l.rotateIfNeeded(); err != nil {
		return fmt.Errorf("rotating error log: %w", err)
	}

	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening error log %s: %w", l.path, err)
	}
	defer f.Close()

	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshaling error log entry: %w", err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("writing error log entry: %w", err)
	}
	return nil
}

func (l *Log) rotateIfNeeded() error {
	if l.maxSizeBytes <= 0 {
		return nil
	}
	info, err := os.Stat(l.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() < l.maxSizeBytes {
		return nil
	}
	rotated := l.path + ".1"
	_ = os.Remove(rotated)
	return os.Rename(l.path, rotated)
}

// ReadAll parses every entry currently in the log file (not counting
// rotated generations), for `syncgo status`/tests. A missing file is
// treated as zero entries.
func ReadAll(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opening error log %s: %w", path, err)
	}
	defer f.Close()

	var entries []Entry
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("parsing error log entry: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, scanner.Err()
}
