package syncengine

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hugoltsp/go-sync/internal/checksum"
	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport"
)

// transferProgressTickInterval is how often a running send-direction
// transfer polls the peer for progress (FR-008). A var, not a const, so
// tests can shorten it rather than sleeping multiple real seconds per
// assertion; production always uses the default below.
var transferProgressTickInterval = 2 * time.Second

// Transferer applies Engine's decisions (transfers, deletes, renames) to
// a peer over a Transport, gated at every step by constitution Principle
// VI: a file is never marked synced until its destination content is
// verified, from the bytes actually on disk, to match the source.
//
// Transferer always passes plain, slash-separated *relative* paths to
// Transport methods (contracts/transport.md) — resolving those against
// wherever the paired directory actually lives on the peer is each
// Transport implementation's own job (e.g. ssh.Config.RemoteDirectory),
// never Transferer's. Conflating the two previously caused remote paths
// to be resolved twice — once by Transferer, once by the transport/
// server — nesting every synced file under its own path repeatedly.
type Transferer struct {
	Root      string
	Index     *index.Index
	Transport transport.Transport
	Logger    *slog.Logger

	inFlightMu sync.Mutex
	inFlight   map[string]struct{}
}

// PartSuffix is appended to a file's remote path while a transfer is in
// progress (TransferFile below), and is the single source of truth for
// recognizing a syncgo-owned in-flight transfer artifact elsewhere in the
// codebase (daemon.New's always-excluded ignore patterns, Engine.Scan's
// orphan cleanup) — see data-model.md's "`.part` is an always-excluded
// pattern" rule.
const PartSuffix = ".part"

// NewTransferer creates a Transferer. logger may be nil.
func NewTransferer(root string, idx *index.Index, t transport.Transport, logger *slog.Logger) *Transferer {
	return &Transferer{Root: root, Index: idx, Transport: t, Logger: logger}
}

// TransferFile sends one local file to the peer and verifies it before
// marking it synced (FR-009). It represents a single attempt — retry
// policy (FR-010/FR-011) is layered on top in retry.go (T042/T043).
//
// The destination checksum is obtained by reading the just-written bytes
// back over the same Transport and hashing them locally: this is what
// "recomputed from the bytes actually written to disk" (constitution
// Principle VI) means when the destination is a separate peer process —
// there is no remote-execution RPC in this design, so reading back the
// real on-disk content is the transport-agnostic way to verify it.
func (tr *Transferer) TransferFile(ctx context.Context, relPath string) error {
	absLocal := filepath.Join(tr.Root, relPath)
	remotePath := tr.remotePath(relPath)
	tempRemote := remotePath + PartSuffix

	sourceChecksum, err := checksum.SHA256File(absLocal)
	if err != nil {
		return fmt.Errorf("%w: computing source checksum for %s: %v", transport.ErrIO, relPath, err)
	}

	var totalBytes int64
	localInfo, statErr := os.Stat(absLocal)
	if statErr == nil {
		totalBytes = localInfo.Size()
	}

	startedAt := time.Now()
	if tr.Logger != nil {
		tr.Logger.Info("transfer started", logging.TransferStartedFields(relPath, "send", totalBytes, 1)...)
	}

	// Resume a prior partial attempt rather than restarting from byte 0:
	// large files (SC-009, 20GB+) shouldn't pay for a full retransfer
	// just because one retry attempt dropped near the end.
	resumeOffset := int64(0)
	if statErr == nil {
		if partialSize, exists, sizeErr := tr.Transport.RemoteFileSize(ctx, tempRemote); sizeErr == nil && exists && partialSize <= totalBytes {
			resumeOffset = partialSize
		}
	}

	var progressDone chan struct{}
	if tr.Logger != nil {
		progressDone = make(chan struct{})
		go tr.reportSendProgress(ctx, relPath, tempRemote, totalBytes, startedAt, progressDone)
	}
	sendErr := tr.Transport.SendFile(ctx, absLocal, tempRemote, resumeOffset)
	if progressDone != nil {
		close(progressDone)
	}
	if sendErr != nil {
		return sendErr
	}

	destChecksum, err := tr.verifyRemote(ctx, tempRemote)
	if err != nil {
		return err
	}

	if destChecksum != sourceChecksum {
		return fmt.Errorf("%w: %s (source=%s dest=%s)", transport.ErrChecksumMismatch, relPath, sourceChecksum, destChecksum)
	}

	// Only now that the content is verified does the temp file become
	// the real file, and only now is the record marked synced —
	// satisfying FR-014 (no partial file ever marked synced).
	if err := tr.Transport.Rename(ctx, tempRemote, remotePath); err != nil {
		return err
	}

	rec, ok := tr.Index.Get(relPath)
	if !ok {
		rec = &index.FileRecord{Path: relPath}
	}
	rec.IntegrityChecksum = destChecksum
	rec.SyncStatus = index.StatusSynced
	rec.AttemptCount = 0
	rec.LastError = ""
	tr.Index.Put(rec)

	if tr.Logger != nil {
		tr.Logger.Info("transfer verified", logging.TransferFields(relPath, destChecksum, "success", 1, time.Since(startedAt))...)
	}
	return nil
}

// reportSendProgress logs one "transfer progress" line per tick while a
// send-direction transfer is running, polling the peer's in-progress
// tempRemote artifact for its current size (FR-008). It returns as soon
// as done is closed, which TransferFile does immediately after SendFile
// returns (success or error) — so no tick ever fires after the transfer
// has actually finished.
func (tr *Transferer) reportSendProgress(ctx context.Context, relPath, tempRemote string, totalBytes int64, startedAt time.Time, done <-chan struct{}) {
	ticker := time.NewTicker(transferProgressTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			bytesDone, _, _ := tr.Transport.RemoteFileSize(ctx, tempRemote)
			tr.Logger.Info("transfer progress", logging.TransferProgressFields(relPath, bytesDone, totalBytes, time.Since(startedAt))...)
		}
	}
}

// verifyRemote reads back tempRemotePath's actual on-disk bytes and
// returns their SHA-256 digest, never relying on any cached value.
func (tr *Transferer) verifyRemote(ctx context.Context, tempRemotePath string) (string, error) {
	verifyFile, err := os.CreateTemp("", "syncgo-verify-*")
	if err != nil {
		return "", fmt.Errorf("%w: creating verification temp file: %v", transport.ErrIO, err)
	}
	verifyPath := verifyFile.Name()
	verifyFile.Close()
	defer os.Remove(verifyPath)

	if err := tr.Transport.ReceiveFile(ctx, tempRemotePath, verifyPath, 0); err != nil {
		return "", err
	}
	return checksum.SHA256File(verifyPath)
}

// DeleteRemote removes relPath on the peer, for entries Reconcile
// classified as a real deletion (not a rename).
func (tr *Transferer) DeleteRemote(ctx context.Context, relPath string) error {
	if err := tr.Transport.Delete(ctx, tr.remotePath(relPath)); err != nil {
		return err
	}
	if tr.Logger != nil {
		tr.Logger.Info("delete propagated", slog.String("path", relPath))
	}
	return nil
}

// ApplyRename applies a detected rename on the peer without
// re-transferring content (FR-001).
func (tr *Transferer) ApplyRename(ctx context.Context, pair RenamePair) error {
	if err := tr.Transport.Rename(ctx, tr.remotePath(pair.OldPath), tr.remotePath(pair.NewPath)); err != nil {
		return err
	}

	if rec, ok := tr.Index.Get(pair.NewPath); ok {
		rec.SyncStatus = index.StatusSynced
		rec.AttemptCount = 0
		tr.Index.Put(rec)
	}
	if tr.Logger != nil {
		tr.Logger.Info("rename propagated", slog.String("old_path", pair.OldPath), slog.String("new_path", pair.NewPath))
	}
	return nil
}

func (tr *Transferer) remotePath(relPath string) string {
	return filepath.ToSlash(relPath)
}

// tryBeginTransfer registers relPath as in-flight and reports true, or
// reports false without registering anything if relPath is already
// in-flight — the guard behind FR-003/data-model.md's InFlightTransfer,
// preventing a second attempt (e.g. a one-shot `syncgo sync` racing a
// running daemon) from transferring the same path concurrently.
func (tr *Transferer) tryBeginTransfer(relPath string) bool {
	tr.inFlightMu.Lock()
	defer tr.inFlightMu.Unlock()
	if tr.inFlight == nil {
		tr.inFlight = make(map[string]struct{})
	}
	if _, exists := tr.inFlight[relPath]; exists {
		return false
	}
	tr.inFlight[relPath] = struct{}{}
	return true
}

// endTransfer releases relPath's in-flight registration.
func (tr *Transferer) endTransfer(relPath string) {
	tr.inFlightMu.Lock()
	defer tr.inFlightMu.Unlock()
	delete(tr.inFlight, relPath)
}
