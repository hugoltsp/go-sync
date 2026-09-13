package syncengine

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/hugoltsp/go-sync/internal/checksum"
	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/transport"
)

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
}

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
	tempRemote := remotePath + ".part"

	sourceChecksum, err := checksum.SHA256File(absLocal)
	if err != nil {
		return fmt.Errorf("%w: computing source checksum for %s: %v", transport.ErrIO, relPath, err)
	}

	// Resume a prior partial attempt rather than restarting from byte 0:
	// large files (SC-009, 20GB+) shouldn't pay for a full retransfer
	// just because one retry attempt dropped near the end.
	resumeOffset := int64(0)
	if localInfo, statErr := os.Stat(absLocal); statErr == nil {
		if partialSize, exists, sizeErr := tr.Transport.RemoteFileSize(ctx, tempRemote); sizeErr == nil && exists && partialSize <= localInfo.Size() {
			resumeOffset = partialSize
		}
	}

	if err := tr.Transport.SendFile(ctx, absLocal, tempRemote, resumeOffset); err != nil {
		return err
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
		tr.Logger.Info("transfer verified", logging.TransferFields(relPath, destChecksum, "success", 1)...)
	}
	return nil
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
