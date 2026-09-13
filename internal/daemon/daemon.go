// Package daemon wires together config, the sync engine, and a
// Transport into the run loop shared by `syncgo daemon start` and
// `syncgo sync` (constitution Principle I: both entrypoints are thin
// callers of the same library code).
package daemon

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/errorlog"
	"github.com/hugoltsp/go-sync/internal/index"
	"github.com/hugoltsp/go-sync/internal/logging"
	"github.com/hugoltsp/go-sync/internal/syncengine"
	"github.com/hugoltsp/go-sync/internal/transport"
	httptransport "github.com/hugoltsp/go-sync/internal/transport/http"
	"github.com/hugoltsp/go-sync/internal/watcher"
)

// stateDir is where syncgo keeps its own bookkeeping inside the synced
// directory — always excluded from sync, the same way the error log is
// (FR-020's guarantee extended to our own state, for the same reason:
// syncgo's internal bookkeeping must never itself become "content" to
// mirror).
const stateDir = ".syncgo"

// ControlPaths returns the control-socket and PID-file paths for cfg's
// paired directory, used by both the daemon's own control server and the
// CLI client that talks to it.
func ControlPaths(cfg *config.Config) (socketPath, pidPath string) {
	dir := filepath.Join(cfg.Directory, stateDir)
	return filepath.Join(dir, "control.sock"), filepath.Join(dir, "daemon.pid")
}

// StatePath returns the on-disk index path for cfg's paired directory,
// for callers (like `syncgo status`) that need to read it directly when
// no daemon is reachable.
func StatePath(cfg *config.Config) string {
	return filepath.Join(cfg.Directory, stateDir, "state.json")
}

// Daemon holds everything one running instance needs to reconcile and
// transfer files for its one PairedDirectory.
type Daemon struct {
	Config     *config.Config
	Index      *index.Index
	Engine     *syncengine.Engine
	Transport  transport.Transport
	Transferer *syncengine.Transferer
	Logger     *slog.Logger
	ErrorLog   *errorlog.Log

	httpServer *httptransport.Server // only set when Config.Transport == http
}

// LastSyncTime returns when a reconciliation pass last completed (the
// zero Time if never), for `syncgo status` (FR-016). Persisted in the
// index itself so it survives daemon restarts.
func (d *Daemon) LastSyncTime() time.Time {
	return d.Index.GetLastSyncTime()
}

// New builds a Daemon from cfg: loads (or initializes) the index,
// compiles the ignore matcher (config patterns + .syncignore + syncgo's
// own always-excluded bookkeeping), and constructs the configured
// Transport. It does not connect the transport — call Run or RunOnce for
// that.
func New(cfg *config.Config, logger *slog.Logger) (*Daemon, error) {
	if logger == nil {
		logger = logging.Default()
	}

	statePath := filepath.Join(cfg.Directory, stateDir, "state.json")
	idx, err := index.Load(statePath)
	if err != nil {
		return nil, fmt.Errorf("loading index: %w", err)
	}

	patterns := append([]string{}, cfg.Ignore...)
	patterns = append(patterns, cfg.ErrorLog.Path, stateDir+"/")
	// syncgo's own in-flight transfer artifacts (Transferer.TransferFile's
	// remotePath+PartSuffix staging file) must never be treated as
	// synchronizable content by either side's own scan, incremental
	// reconcile, or fsnotify watcher — otherwise each device's daemon
	// re-discovers the other's in-progress artifact and pushes it back,
	// producing an unbounded duplication loop (contracts/part-suffix-
	// exclusion.md). Unconditional, like the exclusions above: never
	// affected by the user's own `ignore:` list.
	patterns = append(patterns, "*"+syncengine.PartSuffix)
	// The config file is inherently device-specific (each side's remote
	// host/port/credentials differ) — syncing it would let one side
	// silently overwrite the other's pairing settings with its own.
	// Excluded unconditionally, the same way the error log and state
	// dir are, whenever it happens to live inside the synced directory.
	if cfg.Path() != "" {
		if rel, relErr := filepath.Rel(cfg.Directory, cfg.Path()); relErr == nil && !strings.HasPrefix(rel, "..") {
			patterns = append(patterns, filepath.ToSlash(rel))
		}
	}
	if fromFile, err := watcher.LoadIgnoreFile(filepath.Join(cfg.Directory, ".syncignore")); err == nil {
		patterns = append(patterns, fromFile...)
	}
	ignore, err := watcher.NewIgnoreMatcher(patterns)
	if err != nil {
		return nil, fmt.Errorf("compiling ignore patterns: %w", err)
	}

	engine := syncengine.New(cfg.Directory, idx, ignore, logger)

	tr, err := buildTransport(cfg)
	if err != nil {
		return nil, fmt.Errorf("building transport: %w", err)
	}

	transferer := syncengine.NewTransferer(cfg.Directory, idx, tr, logger)

	errLog := errorlog.New(filepath.Join(cfg.Directory, cfg.ErrorLog.Path), cfg.ErrorLog.MaxSizeMB)

	d := &Daemon{
		Config:     cfg,
		Index:      idx,
		Engine:     engine,
		Transport:  tr,
		Transferer: transferer,
		Logger:     logger,
		ErrorLog:   errLog,
	}

	// HTTP is the transport for which no server already exists on the
	// peer (unlike SSH, which relies on the OS's own sshd) — each side
	// must run its own embedded server so the peer can push into it
	// (research.md: "daemon exposes an embedded HTTP server").
	if cfg.Transport == config.TransportHTTP {
		d.httpServer = buildHTTPServer(cfg)
	}

	return d, nil
}

// buildHTTPServer constructs (but does not start) this instance's
// embedded HTTP(S) server for the http transport.
func buildHTTPServer(cfg *config.Config) *httptransport.Server {
	var cert tls.Certificate
	if cfg.Remote.TLS != nil && cfg.Remote.TLS.ClientCert != "" && cfg.Remote.TLS.ClientKey != "" {
		var err error
		cert, err = tls.LoadX509KeyPair(cfg.Remote.TLS.ClientCert, cfg.Remote.TLS.ClientKey)
		if err != nil {
			cert, _ = httptransport.GenerateSelfSignedCert("localhost")
		}
	} else {
		cert, _ = httptransport.GenerateSelfSignedCert("localhost")
	}

	listenPort := cfg.Remote.LocalPort
	if listenPort == 0 {
		listenPort = portOrDefault(cfg.Remote.Port, 8443)
	}
	addr := fmt.Sprintf(":%d", listenPort)
	return httptransport.NewServer(httptransport.ServerConfig{
		Addr:      addr,
		RootDir:   cfg.Directory,
		AuthToken: cfg.Remote.AuthToken,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}},
	})
}

// RunOnce performs exactly one full reconciliation pass: connect if
// needed, scan the directory, apply every transfer/delete/rename, then
// persist the index. This is what `syncgo sync` (T033) calls, and what
// the daemon loop (Run) calls on each poll tick and at startup (FR-006's
// initial full sync).
func (d *Daemon) RunOnce(ctx context.Context) error {
	if !d.Transport.IsConnected() {
		if err := d.Transport.Connect(ctx); err != nil {
			return fmt.Errorf("connecting transport: %w", err)
		}
	}

	transfers, deletes, renames, err := d.Engine.FullSync()
	if err != nil {
		return fmt.Errorf("scanning %s: %w", d.Config.Directory, err)
	}

	d.apply(ctx, transfers, deletes, renames)
	d.Index.SetLastSyncTime(time.Now())
	return d.Index.Save()
}

// Run starts the continuous daemon loop for cfg.Trigger, blocking until
// ctx is canceled. On cancellation it stops the watcher/ticker and closes
// the transport before returning, propagating shutdown all the way down
// (constitution Additional Constraints: graceful daemon shutdown).
func (d *Daemon) Run(ctx context.Context) error {
	defer d.Transport.Close()

	if d.httpServer != nil {
		ln, err := net.Listen("tcp", d.httpServer.Addr())
		if err != nil {
			return fmt.Errorf("starting embedded HTTP server: %w", err)
		}
		if err := d.httpServer.Start(ln); err != nil {
			return fmt.Errorf("starting embedded HTTP server: %w", err)
		}
		defer d.httpServer.Stop()
	}

	if err := d.RunOnce(ctx); err != nil {
		d.Logger.Error("initial full sync failed", "error", err)
	}

	switch d.Config.Trigger {
	case config.TriggerWatch:
		return d.runWatch(ctx)
	case config.TriggerPoll:
		return d.runPoll(ctx)
	case config.TriggerManual:
		<-ctx.Done()
		return nil
	default:
		return fmt.Errorf("unsupported trigger %q", d.Config.Trigger)
	}
}

func (d *Daemon) runPoll(ctx context.Context) error {
	interval := time.Duration(d.Config.PollInterval)
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := d.RunOnce(ctx); err != nil {
				d.Logger.Error("poll sync failed", "error", err)
			}
		}
	}
}

func (d *Daemon) runWatch(ctx context.Context) error {
	w, err := watcher.New(d.Config.Directory, d.Engine.Ignore, 500*time.Millisecond)
	if err != nil {
		return fmt.Errorf("starting watcher: %w", err)
	}
	defer w.Close()
	w.Run(ctx)

	const coalesceWindow = 200 * time.Millisecond

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events():
			if !ok {
				return nil
			}
			batch := []string{ev.Path}
			timer := time.NewTimer(coalesceWindow)
		drain:
			for {
				select {
				case ev2, ok := <-w.Events():
					if !ok {
						break drain
					}
					batch = append(batch, ev2.Path)
				case <-timer.C:
					break drain
				case <-ctx.Done():
					timer.Stop()
					return nil
				}
			}
			timer.Stop()

			if !d.Transport.IsConnected() {
				if err := d.Transport.Connect(ctx); err != nil {
					d.Logger.Error("reconnect failed", "error", err)
					continue
				}
			}

			transfers, deletes, renames, err := d.Engine.Reconcile(batch)
			if err != nil {
				d.Logger.Error("reconcile failed", "error", err)
				continue
			}
			d.apply(ctx, transfers, deletes, renames)
			d.Index.SetLastSyncTime(time.Now())
			if err := d.Index.Save(); err != nil {
				d.Logger.Error("saving index failed", "error", err)
			}
		}
	}
}

func (d *Daemon) apply(ctx context.Context, transfers, deletes []string, renames []syncengine.RenamePair) {
	// FR-003 direction semantics: "pull" means the peer is authoritative
	// and this side never pushes its own local changes out — it only
	// ever receives (over SSH, the peer's sshd already accepts pushes
	// from the other side; over HTTP, this side's own embedded server
	// still accepts incoming pushes regardless of this branch). Local
	// changes are still tracked in the index for bookkeeping, but never
	// propagated outward.
	if d.Config.Mode == config.DirectionPull {
		return
	}

	// "push" means this side is authoritative: never check for or
	// resolve a conflict, since the peer's version is never allowed to
	// win — local always overwrites remote.
	pushOnly := d.Config.Mode == config.DirectionPush

	for _, r := range renames {
		if err := d.Transferer.ApplyRename(ctx, r); err != nil {
			d.Logger.Error("rename failed", "old_path", r.OldPath, "new_path", r.NewPath, "error", err)
			d.recordFailure(r.NewPath, err, "rename")
		}
	}
	for _, p := range deletes {
		if err := d.Transferer.DeleteRemote(ctx, p); err != nil {
			d.Logger.Error("delete failed", "path", p, "error", err)
			d.recordFailure(p, err, "delete")
		}
	}
	for _, p := range transfers {
		conflicted := false
		var err error
		if !pushOnly {
			conflicted, err = d.Transferer.DetectConflict(ctx, p)
			if err != nil {
				d.Logger.Error("conflict check failed", "path", p, "error", err)
			}
		}
		if conflicted {
			result, err := d.Transferer.ResolveConflict(ctx, p, d.Config.ConflictResolution)
			if err != nil {
				d.Logger.Error("conflict resolution failed", "path", p, "error", err)
				d.recordFailure(p, err, "conflict")
				continue
			}
			d.Logger.Info("conflict resolved", "path", p, "strategy", d.Config.ConflictResolution, "outcome", result.Outcome)
			switch result.Outcome {
			case syncengine.OutcomeKeptRemote:
				continue // pullRemote already synced this path; nothing more to push
			case syncengine.OutcomeKeptBoth:
				// The original path now holds the peer's version
				// (pulled in place); the local version was moved aside
				// and is pending under result.NewPath — push it.
				if err := d.Transferer.TransferWithRetry(ctx, result.NewPath, syncengine.DefaultRetryPolicy()); err != nil {
					d.recordFailure(result.NewPath, err, "transfer")
				}
				continue
			case syncengine.OutcomeKeptLocal:
				// Fall through: push local's version as usual.
			}
		}

		if err := d.Transferer.TransferWithRetry(ctx, p, syncengine.DefaultRetryPolicy()); err != nil {
			d.recordFailure(p, err, "transfer")
		}
	}
}

// recordFailure writes one entry to the dedicated error record (FR-019)
// for a transfer/delete/rename that ultimately failed.
func (d *Daemon) recordFailure(path string, err error, op string) {
	if d.ErrorLog == nil {
		return
	}
	entry := errorlog.Entry{
		Timestamp: time.Now(),
		FilePath:  path,
		ErrorType: syncengine.ClassifyTransferError(err),
		Detail:    fmt.Sprintf("%s: %v", op, err),
	}
	if rec, ok := d.Index.Get(path); ok {
		entry.AttemptNumber = rec.AttemptCount
	}
	if logErr := d.ErrorLog.Append(entry); logErr != nil {
		d.Logger.Error("writing to error log failed", "error", logErr)
	}
}
