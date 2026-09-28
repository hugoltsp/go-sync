// Package checksum computes the two distinct hashes syncgo keeps
// separate: a cacheable detection hash, and the post-transfer integrity
// checksum. See adr/0007-detection-hash-vs-integrity-checksum.md.
package checksum

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"
)

// SHA256File computes the SHA-256 hex digest of the file at path, reading
// its actual on-disk content. Used both for the source checksum before
// sending and the destination integrity check after receiving (FR-009) —
// callers must not cache this result across calls.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("opening %s for checksum: %w", path, err)
	}
	defer f.Close()
	return SHA256Reader(f)
}

// SHA256Reader computes the SHA-256 hex digest of everything read from r.
func SHA256Reader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", fmt.Errorf("hashing content: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// DetectionResult is the outcome of a detection-hash lookup: the current
// content hash for a file, and whether it had to be recomputed.
type DetectionResult struct {
	Hash       string
	Recomputed bool
}

// LastKnown is what the index (data-model.md's FileRecord) remembers about
// a file from the previous scan.
type LastKnown struct {
	Size    int64
	ModTime time.Time
	Hash    string // DetectionHash from the last scan; may be empty (never seen).
}

// Detect implements data-model.md's change-detection algorithm: Size and
// ModTime are a cheap invalidation key, never themselves the change
// signal. See adr/0007-detection-hash-vs-integrity-checksum.md.
func Detect(path string, size int64, modTime time.Time, last LastKnown) (DetectionResult, error) {
	if size == last.Size && modTime.Equal(last.ModTime) && last.Hash != "" {
		return DetectionResult{Hash: last.Hash, Recomputed: false}, nil
	}

	hash, err := SHA256File(path)
	if err != nil {
		return DetectionResult{}, err
	}
	return DetectionResult{Hash: hash, Recomputed: true}, nil
}
