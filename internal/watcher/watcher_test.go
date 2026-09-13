package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitForEvent(t *testing.T, events <-chan Event, wantPath string, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("events channel closed before seeing %q", wantPath)
			}
			if ev.Path == wantPath {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event on %q", wantPath)
		}
	}
}

func TestWatcher_DetectsFileCreation(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, nil, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Run(ctx)

	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	waitForEvent(t, w.Events(), "new.txt", 2*time.Second)
}

func TestWatcher_IgnoredPathNeverEmitsEvent(t *testing.T) {
	dir := t.TempDir()
	matcher, err := NewIgnoreMatcher([]string{"*.tmp"})
	if err != nil {
		t.Fatalf("NewIgnoreMatcher() error = %v", err)
	}
	w, err := New(dir, matcher, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Run(ctx)

	if err := os.WriteFile(filepath.Join(dir, "scratch.tmp"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// Also create a non-ignored file so we have a positive signal that
	// the watcher is alive and would have delivered scratch.tmp if it
	// weren't filtered.
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	waitForEvent(t, w.Events(), "keep.txt", 2*time.Second)

	select {
	case ev := <-w.Events():
		if ev.Path == "scratch.tmp" {
			t.Fatal("watcher emitted an event for an ignored path")
		}
	case <-time.After(200 * time.Millisecond):
		// No further events — expected.
	}
}

func TestWatcher_DebouncesBurstsIntoOneEvent(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, nil, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Run(ctx)

	path := filepath.Join(dir, "burst.txt")
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(path, []byte{byte(i)}, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	waitForEvent(t, w.Events(), "burst.txt", 2*time.Second)

	select {
	case ev := <-w.Events():
		t.Fatalf("expected the burst to debounce into a single event, got a second one: %+v", ev)
	case <-time.After(300 * time.Millisecond):
		// No second event — the burst was correctly collapsed.
	}
}

// TestWatcher_NeverEmitsEventForPartSuffixPath proves syncgo's own
// in-flight transfer artifacts (a "*.part" suffix, matching what
// daemon.New unconditionally adds to its ignore patterns — see
// syncengine.PartSuffix) never reach a watch-mode daemon's change queue,
// whether the path is freshly created or subsequently written to. This is
// the fsnotify-filtering call site from research.md §1/§6.3 — the pattern
// is hardcoded here (rather than importing internal/syncengine) to avoid
// an import cycle, since syncengine itself imports this package.
func TestWatcher_NeverEmitsEventForPartSuffixPath(t *testing.T) {
	dir := t.TempDir()
	matcher, err := NewIgnoreMatcher([]string{"*.part"})
	if err != nil {
		t.Fatalf("NewIgnoreMatcher() error = %v", err)
	}
	w, err := New(dir, matcher, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Run(ctx)

	partPath := filepath.Join(dir, "incoming.bin.part")
	if err := os.WriteFile(partPath, []byte("chunk one"), 0o600); err != nil {
		t.Fatalf("WriteFile() (create) error = %v", err)
	}
	if err := os.WriteFile(partPath, []byte("chunk one and two"), 0o600); err != nil {
		t.Fatalf("WriteFile() (write) error = %v", err)
	}

	// A sibling non-.part file to confirm the watcher is alive and would
	// have delivered incoming.bin.part if it weren't filtered.
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	waitForEvent(t, w.Events(), "keep.txt", 2*time.Second)

	select {
	case ev := <-w.Events():
		if ev.Path == "incoming.bin.part" {
			t.Fatal("watcher emitted an event for a .part-suffixed path")
		}
	case <-time.After(200 * time.Millisecond):
		// No further events — expected.
	}
}
