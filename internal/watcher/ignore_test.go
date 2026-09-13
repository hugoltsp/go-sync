package watcher

import "testing"

func TestIgnoreMatcher_TableDriven(t *testing.T) {
	m, err := NewIgnoreMatcher([]string{"*.tmp", ".git/", "node_modules/"})
	if err != nil {
		t.Fatalf("NewIgnoreMatcher() error = %v", err)
	}

	tests := []struct {
		name    string
		path    string
		isDir   bool
		matches bool
	}{
		{name: "matches extension pattern", path: "scratch.tmp", matches: true},
		{name: "nested file matches extension pattern", path: "sub/dir/scratch.tmp", matches: true},
		{name: "unrelated file does not match", path: "report.txt", matches: false},
		{name: "dir pattern matches the directory itself", path: ".git", isDir: true, matches: true},
		{name: "dir pattern matches contents beneath it", path: ".git/config", matches: true},
		{name: "dir pattern matches nested contents", path: "node_modules/pkg/index.js", matches: true},
		{name: "file merely named like the dir pattern is not itself excluded", path: ".git", isDir: false, matches: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.Match(tt.path, tt.isDir); got != tt.matches {
				t.Errorf("Match(%q, isDir=%v) = %v, want %v", tt.path, tt.isDir, got, tt.matches)
			}
		})
	}
}

// TestIgnoreMatcher_ProspectiveOnly documents and verifies the
// Clarifications 2026-09-11 / FR-005 semantics: the matcher only ever
// reports the current match state. It is deliberately stateless — it
// has no memory of what a path matched "before" — so a change in
// patterns can only ever affect future evaluations, never retroactively
// re-evaluate history. This test asserts that guarantee at the matcher
// level: swapping the pattern set changes the *next* Match() result but
// cannot reach back and undo anything the caller already decided based
// on a prior Match() call.
func TestIgnoreMatcher_ProspectiveOnly(t *testing.T) {
	before, err := NewIgnoreMatcher([]string{"*.log"})
	if err != nil {
		t.Fatalf("NewIgnoreMatcher() error = %v", err)
	}
	if before.Match("app.tmp", false) {
		t.Fatal("app.tmp should not match before *.tmp is added")
	}

	// Simulate an edited exclusion pattern (a new matcher built from the
	// updated pattern list) — this is what happens on the *next*
	// evaluation of app.tmp, never retroactively to the Match() call
	// above, since IgnoreMatcher keeps no history of past decisions.
	after, err := NewIgnoreMatcher([]string{"*.log", "*.tmp"})
	if err != nil {
		t.Fatalf("NewIgnoreMatcher() error = %v", err)
	}
	if !after.Match("app.tmp", false) {
		t.Fatal("app.tmp should match once *.tmp is added — this is the new, prospective evaluation")
	}

	// The earlier matcher, representing the state at the time app.tmp was
	// last synced, is untouched by the new pattern list.
	if before.Match("app.tmp", false) {
		t.Fatal("the pre-change matcher must not be affected by a later pattern-set update")
	}
}

func TestNewIgnoreMatcher_InvalidPattern_ReturnsError(t *testing.T) {
	if _, err := NewIgnoreMatcher([]string{"[unterminated"}); err == nil {
		t.Fatal("NewIgnoreMatcher() should reject a malformed glob pattern")
	}
}

func TestLoadIgnoreFile_MissingFile_ReturnsNilNoError(t *testing.T) {
	patterns, err := LoadIgnoreFile("/nonexistent/.syncignore")
	if err != nil {
		t.Fatalf("LoadIgnoreFile() error = %v", err)
	}
	if patterns != nil {
		t.Errorf("LoadIgnoreFile() for missing file = %v, want nil", patterns)
	}
}
