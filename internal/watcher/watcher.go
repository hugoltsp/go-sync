package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Event signals that something happened at Path (relative, slash
// separated, to the watched root) and it should be re-evaluated. The
// watcher deliberately does not classify create/modify/delete/rename
// itself — the sync engine re-derives the real classification from the
// index and a fresh stat/hash of the path (data-model.md's change-
// detection algorithm), so a debounced "something changed here" signal
// is all this layer needs to provide (KISS).
type Event struct {
	Path string
}

// Watcher observes root recursively for filesystem changes via fsnotify,
// collapsing bursts of events per path into one Event after Debounce has
// elapsed with no further activity for that path (research.md).
type Watcher struct {
	root     string
	ignore   *IgnoreMatcher
	debounce time.Duration

	fsw    *fsnotify.Watcher
	events chan Event
	done   chan struct{} // closed by Run's goroutine before it closes events

	mu     sync.Mutex
	timers map[string]*time.Timer
}

// New creates a Watcher over root. ignore may be nil (no exclusions).
// Call Run to start watching; Events() streams debounced results.
func New(root string, ignore *IgnoreMatcher, debounce time.Duration) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("creating fsnotify watcher: %w", err)
	}

	w := &Watcher{
		root:     root,
		ignore:   ignore,
		debounce: debounce,
		fsw:      fsw,
		events:   make(chan Event, 256),
		done:     make(chan struct{}),
		timers:   make(map[string]*time.Timer),
	}

	if err := w.addRecursive(root); err != nil {
		fsw.Close()
		return nil, err
	}
	return w, nil
}

// Events streams debounced change notifications. Not closed on shutdown
// (see Run) — callers select on their own ctx.Done() (as daemon.runWatch
// does) rather than relying on channel closure to detect the end.
func (w *Watcher) Events() <-chan Event { return w.events }

// Close stops watching and releases the underlying fsnotify resources.
func (w *Watcher) Close() error {
	return w.fsw.Close()
}

// Run processes fsnotify events until ctx is done. It never closes
// Events(): a select-based guard on a closed channel would still panic
// if that same closed channel were chosen as the send case (Go does not
// treat "send on a closed channel" as a non-ready select case — it's a
// panic regardless of what else is ready), so done below is the only
// shutdown signal schedule's callback ever needs.
func (w *Watcher) Run(ctx context.Context) {
	go func() {
		defer close(w.done)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-w.fsw.Events:
				if !ok {
					return
				}
				w.handleRaw(ev)
			case _, ok := <-w.fsw.Errors:
				if !ok {
					return
				}
				// Errors are non-fatal to the watch loop; the caller's
				// logger records them at a higher layer (T026).
			}
		}
	}()
}

func (w *Watcher) handleRaw(ev fsnotify.Event) {
	rel, err := filepath.Rel(w.root, ev.Name)
	if err != nil {
		return
	}
	rel = filepath.ToSlash(rel)

	isDir := false
	if info, statErr := os.Lstat(ev.Name); statErr == nil {
		isDir = info.IsDir()
	}

	if w.ignore != nil && w.ignore.Match(rel, isDir) {
		return
	}

	if ev.Op&fsnotify.Create != 0 && isDir {
		// A directory appeared (created, or moved in with existing
		// content) — watch it, and schedule every file already inside
		// it so a moved-in subtree gets picked up.
		_ = w.addRecursive(ev.Name)
		_ = filepath.WalkDir(ev.Name, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			r, relErr := filepath.Rel(w.root, p)
			if relErr != nil {
				return nil
			}
			r = filepath.ToSlash(r)
			if w.ignore != nil && w.ignore.Match(r, false) {
				return nil
			}
			w.schedule(r)
			return nil
		})
		return
	}

	w.schedule(rel)
}

func (w *Watcher) schedule(relPath string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if t, ok := w.timers[relPath]; ok {
		t.Stop()
	}
	w.timers[relPath] = time.AfterFunc(w.debounce, func() {
		w.mu.Lock()
		delete(w.timers, relPath)
		w.mu.Unlock()
		select {
		case w.events <- Event{Path: relPath}:
		case <-w.done:
		}
	})
}

func (w *Watcher) addRecursive(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // vanished mid-walk or permission error; skip
		}
		if !d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(w.root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel != "." && w.ignore != nil && w.ignore.Match(rel, true) {
			return filepath.SkipDir
		}
		return w.fsw.Add(path)
	})
}
