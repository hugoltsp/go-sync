package syncengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hugoltsp/go-sync/internal/checksum"
	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
)

// ConflictOutcome records how a detected conflict was resolved.
type ConflictOutcome string

const (
	OutcomeKeptLocal  ConflictOutcome = "kept_local"
	OutcomeKeptRemote ConflictOutcome = "kept_remote"
	OutcomeKeptBoth   ConflictOutcome = "kept_both"
)

// DetectConflict checks whether relPath changed on the peer since the
// last time this side synced it (FR-007): if the peer's current content
// no longer matches this side's last-known IntegrityChecksum, both sides
// have diverged from the last common state — resolved by resolveConflict
// rather than blindly overwritten.
//
// This only applies to files this side has synced before; a brand-new
// local file has nothing to conflict with yet.
func (tr *Transferer) DetectConflict(ctx context.Context, relPath string) (bool, error) {
	rec, ok := tr.Index.Get(relPath)
	if !ok || rec.IntegrityChecksum == "" {
		return false, nil
	}

	remotePath := tr.remotePath(relPath)
	_, exists, err := tr.Transport.RemoteFileSize(ctx, remotePath)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil // peer's copy was deleted, not a content conflict
	}

	verifyFile, err := os.CreateTemp("", "syncgo-conflict-check-*")
	if err != nil {
		return false, err
	}
	verifyPath := verifyFile.Name()
	verifyFile.Close()
	defer os.Remove(verifyPath)

	if err := tr.Transport.ReceiveFile(ctx, remotePath, verifyPath, 0); err != nil {
		return false, err
	}
	remoteHash, err := checksum.SHA256File(verifyPath)
	if err != nil {
		return false, err
	}

	return remoteHash != rec.IntegrityChecksum, nil
}

// ConflictResult is what ResolveConflict decided and did. NewPath is only
// set for OutcomeKeptBoth: the path the local (renamed-aside) version now
// lives under, which the caller must still push to the peer as a normal
// transfer — everything else about the resolution is already applied.
type ConflictResult struct {
	Outcome ConflictOutcome
	NewPath string
}

// ResolveConflict applies strategy to a detected conflict on relPath: for
// latest_wins, the more recently modified side is transferred as-is (the
// stale side is simply overwritten by the normal transfer flow, so this
// function's job is only to decide *whether* the local copy proceeds to
// transfer, or should instead pull the remote copy down). For keep_both,
// the local (losing, by convention) side is renamed with a suffix before
// the normal transfer proceeds, so neither version is lost.
func (tr *Transferer) ResolveConflict(ctx context.Context, relPath string, strategy config.ConflictStrategy) (ConflictResult, error) {
	switch strategy {
	case config.ConflictKeepBoth:
		return tr.keepBoth(ctx, relPath)
	case config.ConflictLatestWins:
		return tr.latestWins(ctx, relPath)
	default:
		return ConflictResult{}, fmt.Errorf("unsupported conflict strategy %q", strategy)
	}
}

func (tr *Transferer) latestWins(ctx context.Context, relPath string) (ConflictResult, error) {
	localInfo, err := os.Stat(filepath.Join(tr.Root, relPath))
	if err != nil {
		return ConflictResult{}, err
	}

	remoteModTime, exists, err := tr.Transport.RemoteModTime(ctx, tr.remotePath(relPath))
	if err != nil {
		return ConflictResult{}, err
	}
	if !exists || localInfo.ModTime().After(remoteModTime) {
		// Local is newer (or the remote vanished mid-check): let the
		// normal transfer flow push local's content out, overwriting
		// the remote's conflicting version.
		return ConflictResult{Outcome: OutcomeKeptLocal}, nil
	}

	// Remote is newer: pull it down instead of overwriting it, and mark
	// the record synced against that content so the normal transfer
	// flow for this cycle doesn't then push local's stale version back
	// out.
	if err := tr.pullRemote(ctx, relPath); err != nil {
		return ConflictResult{}, err
	}
	return ConflictResult{Outcome: OutcomeKeptRemote}, nil
}

// pullRemote is a receive-direction transfer: it writes straight to the
// final local path (no PartSuffix staging, since — unlike a send — there
// is no peer daemon that could otherwise mistake an in-progress artifact
// for real content on this side), so it gets started/completion logging
// but never a "transfer progress" tick (research.md §6.2; contracts/
// transfer-log-events.md's direction note).
func (tr *Transferer) pullRemote(ctx context.Context, relPath string) error {
	localPath := filepath.Join(tr.Root, relPath)

	startedAt := time.Now()
	if tr.Logger != nil {
		var sizeBytes int64
		if remoteSize, exists, sizeErr := tr.Transport.RemoteFileSize(ctx, tr.remotePath(relPath)); sizeErr == nil && exists {
			sizeBytes = remoteSize
		}
		tr.Logger.Info("transfer started", logging.TransferStartedFields(relPath, "receive", sizeBytes, 1)...)
	}

	if err := tr.Transport.ReceiveFile(ctx, tr.remotePath(relPath), localPath, 0); err != nil {
		return err
	}
	hash, err := checksum.SHA256File(localPath)
	if err != nil {
		return err
	}

	info, err := os.Stat(localPath)
	if err != nil {
		return err
	}

	rec, ok := tr.Index.Get(relPath)
	if !ok {
		rec = &index.FileRecord{Path: relPath}
	}
	rec.Size = info.Size()
	rec.ModTime = info.ModTime()
	rec.DetectionHash = hash
	rec.IntegrityChecksum = hash
	rec.SyncStatus = index.StatusSynced
	rec.AttemptCount = 0
	tr.Index.Put(rec)

	if tr.Logger != nil {
		tr.Logger.Info("transfer verified", logging.TransferFields(relPath, hash, "success", 1, time.Since(startedAt))...)
	}
	return nil
}

// keepBoth preserves both conflicting versions: the local copy is
// renamed aside with a suffix (to be pushed to the peer under its new
// name on a later cycle), and the peer's current version is pulled down
// to take the original path's place — so afterward, both this side and
// the peer end up holding both versions, neither one silently lost.
func (tr *Transferer) keepBoth(ctx context.Context, relPath string) (ConflictResult, error) {
	suffix := fmt.Sprintf(".conflict-%d", time.Now().Unix())
	renamedRel := relPath + suffix

	localPath := filepath.Join(tr.Root, relPath)
	renamedLocalPath := filepath.Join(tr.Root, renamedRel)
	if err := os.Rename(localPath, renamedLocalPath); err != nil {
		return ConflictResult{}, fmt.Errorf("renaming local conflicting copy: %w", err)
	}

	if rec, ok := tr.Index.Get(relPath); ok {
		tr.Index.Delete(relPath)
		rec.Path = renamedRel
		rec.SyncStatus = index.StatusPending
		rec.AttemptCount = 0
		tr.Index.Put(rec)
	} else {
		tr.Index.Put(&index.FileRecord{Path: renamedRel, SyncStatus: index.StatusPending})
	}

	if err := tr.pullRemote(ctx, relPath); err != nil {
		return ConflictResult{}, fmt.Errorf("pulling peer's version to keep both: %w", err)
	}

	return ConflictResult{Outcome: OutcomeKeptBoth, NewPath: renamedRel}, nil
}
