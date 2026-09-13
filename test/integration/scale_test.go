package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hugoltsp/go-sync/internal/index"
	syncenginepkg "github.com/hugoltsp/go-sync/internal/syncengine"
	transportpkg "github.com/hugoltsp/go-sync/internal/transport"
)

// TestSC009_LargeFile_ResumesAfterInterruption stands in for SC-009's
// "individual files as large as 20GB+ transfer and verify reliably"
// requirement, scaled down to a size this test suite can run in
// seconds rather than the tens of minutes an actual 20GB transfer would
// take in CI — the chunked/resumable mechanism being exercised
// (SendFile with a non-zero resumeFromOffset, verified by a fresh
// checksum read back from disk) is identical regardless of file size;
// only the byte count differs. A literal 20GB run is exactly what
// quickstart.md's manual validation step covers instead.
func TestSC009_LargeFile_ResumesAfterInterruption(t *testing.T) {
	const fileSize = 8 * 1024 * 1024 // 8MB: big enough to have a meaningful "partway through", small enough to run fast.
	const interruptAt = 3 * 1024 * 1024

	localDir := t.TempDir()
	localPath := filepath.Join(localDir, "big.bin")
	hasher := sha256.New()
	f, err := os.Create(localPath)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := io.CopyN(io.MultiWriter(f, hasher), randReader(t), fileSize); err != nil {
		t.Fatalf("writing fixture file: %v", err)
	}
	f.Close()
	wantChecksum := hex.EncodeToString(hasher.Sum(nil))

	fx := newSSHFixture(t)
	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	interrupting := &interruptOnceTransport{Transport: fx.Client, interruptAfterBytes: interruptAt}
	tr := syncenginepkg.NewTransferer(localDir, idx, interrupting, nil)
	remoteDir := fx.RemoteDir

	if err := tr.TransferWithRetry(context.Background(), "big.bin", syncenginepkg.RetryPolicy{
		MaxAttempts: 2, BaseBackoff: 10 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
	}); err != nil {
		t.Fatalf("TransferWithRetry() error = %v", err)
	}
	if !interrupting.resumedFromNonZeroOffset {
		t.Error("expected the retried attempt to resume from a non-zero offset, not restart from byte 0")
	}

	gotBytes, err := os.ReadFile(filepath.Join(remoteDir, "big.bin"))
	if err != nil {
		t.Fatalf("reading remote file: %v", err)
	}
	if len(gotBytes) != fileSize {
		t.Fatalf("remote file size = %d, want %d", len(gotBytes), fileSize)
	}
	gotChecksum := hex.EncodeToString(sha256Sum(gotBytes))
	if gotChecksum != wantChecksum {
		t.Error("remote file content does not match the source after a resumed transfer")
	}

	rec, ok := idx.Get("big.bin")
	if !ok || rec.SyncStatus != index.StatusSynced {
		t.Errorf("expected big.bin to be marked synced, got %+v", rec)
	}
}

// TestSC009_ManyFiles_ScanStaysResponsive covers the other half of
// SC-009: the system should stay responsive tracking/scanning
// directories with up to a few thousand files. It seeds 2,000 small
// files and asserts a full Scan() completes well within a
// user-noticeable delay, and correctly classifies all of them.
func TestSC009_ManyFiles_ScanStaysResponsive(t *testing.T) {
	const fileCount = 2000

	dir := t.TempDir()
	for i := 0; i < fileCount; i++ {
		path := filepath.Join(dir, "file-"+itoa(i)+".txt")
		if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}

	idx := index.New(filepath.Join(t.TempDir(), "state.json"))
	engine := syncenginepkg.New(dir, idx, nil, nil)

	start := time.Now()
	transfers, deletes, renames, err := engine.Scan()
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(transfers) != fileCount {
		t.Errorf("Scan() found %d pending transfers, want %d", len(transfers), fileCount)
	}
	if len(deletes) != 0 || len(renames) != 0 {
		t.Errorf("unexpected deletes/renames on a first scan: %v / %v", deletes, renames)
	}
	if elapsed > 5*time.Second {
		t.Errorf("Scan() of %d files took %s, want well under 5s", fileCount, elapsed)
	}

	// A second scan with nothing changed must be fast and produce zero
	// pending transfers (idempotency at scale, FR-013).
	start = time.Now()
	transfers2, _, _, err := engine.Scan()
	elapsed2 := time.Since(start)
	if err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	if len(transfers2) != 0 {
		t.Errorf("second Scan() found %d unexpected pending transfers", len(transfers2))
	}
	if elapsed2 > 5*time.Second {
		t.Errorf("second Scan() of %d files took %s, want well under 5s", fileCount, elapsed2)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

func randReader(t *testing.T) io.Reader {
	t.Helper()
	return rand.Reader
}

func sha256Sum(b []byte) []byte {
	h := sha256.New()
	h.Write(b)
	return h.Sum(nil)
}

// interruptOnceTransport lets exactly interruptAfterBytes of the first
// SendFile through, then fails — simulating a dropped connection
// partway through a large transfer — and records whether the retried
// attempt resumed from a non-zero offset.
type interruptOnceTransport struct {
	transportpkg.Transport
	interruptAfterBytes      int64
	interrupted              bool
	resumedFromNonZeroOffset bool
}

func (i *interruptOnceTransport) SendFile(ctx context.Context, localPath, remotePath string, off int64) error {
	if off > 0 {
		i.resumedFromNonZeroOffset = true
	}
	if !i.interrupted {
		i.interrupted = true
		f, err := os.Open(localPath)
		if err != nil {
			return err
		}
		defer f.Close()
		truncated, err := os.CreateTemp("", "truncated-*")
		if err != nil {
			return err
		}
		defer os.Remove(truncated.Name())
		if _, err := io.CopyN(truncated, f, i.interruptAfterBytes); err != nil {
			return err
		}
		truncated.Close()
		// Write only the partial content, then report failure — as if
		// the connection dropped after this much made it through.
		if err := i.Transport.SendFile(ctx, truncated.Name(), remotePath, off); err != nil {
			return err
		}
		return fmt.Errorf("%w: simulated drop after %d bytes", transportpkg.ErrConnection, i.interruptAfterBytes)
	}
	return i.Transport.SendFile(ctx, localPath, remotePath, off)
}
