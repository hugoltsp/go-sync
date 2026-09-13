// Package watcher observes the synced directory for changes (fsnotify)
// and applies gitignore-style exclusion patterns.
package watcher

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// IgnoreMatcher decides whether a relative path is excluded from sync,
// per a set of gitignore-style patterns (FR-005), using only the
// standard library's path/filepath.Match — a full gitignore-syntax
// implementation is more than this feature needs (YAGNI).
//
// Pattern changes — and therefore what a given path matches — always
// apply prospectively only: the matcher only ever reports the *current*
// match state for a path; it is the caller's job (see syncengine) to
// never use that to retroactively undo an already-synced file
// (Clarifications 2026-09-11).
type IgnoreMatcher struct {
	patterns []pattern
}

type pattern struct {
	name    string // pattern with any trailing "/" stripped
	dirOnly bool
}

// NewIgnoreMatcher compiles patterns once: a trailing "/" means "match
// this directory (and, by extension, everything under it)"; otherwise
// the pattern matches a file or directory name at any depth, exactly
// like a bare name in a .gitignore file. Patterns containing "/" (other
// than a single trailing one) are matched against the whole relative
// path instead of just the base name.
func NewIgnoreMatcher(patterns []string) (*IgnoreMatcher, error) {
	m := &IgnoreMatcher{}
	for _, raw := range patterns {
		p := strings.TrimSpace(raw)
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		dirOnly := strings.HasSuffix(p, "/")
		name := strings.TrimSuffix(p, "/")

		// Validate the pattern compiles, so a bad pattern fails fast at
		// load time rather than silently never matching.
		if _, err := filepath.Match(name, "probe"); err != nil {
			return nil, err
		}
		m.patterns = append(m.patterns, pattern{name: name, dirOnly: dirOnly})
	}
	return m, nil
}

// Match reports whether relPath (slash-separated, relative to the synced
// directory) currently matches any exclusion pattern. isDir tells Match
// whether relPath itself is a directory, for dirOnly ("foo/") patterns.
func (m *IgnoreMatcher) Match(relPath string, isDir bool) bool {
	relPath = filepath.ToSlash(relPath)
	components := strings.Split(relPath, "/")

	for _, p := range m.patterns {
		if strings.Contains(p.name, "/") {
			if ok, _ := filepath.Match(p.name, relPath); ok {
				return true
			}
			continue
		}

		// Bare name: matches any path component (any depth), like a
		// simple .gitignore entry.
		for i, part := range components {
			ok, _ := filepath.Match(p.name, part)
			if !ok {
				continue
			}
			isLastComponent := i == len(components)-1
			if p.dirOnly {
				// A dirOnly pattern matches when the matched component
				// is an ancestor directory, or is relPath itself and
				// relPath is a directory.
				if !isLastComponent || isDir {
					return true
				}
				continue
			}
			return true
		}
	}
	return false
}

// LoadIgnoreFile reads a .syncignore file (one pattern per line, "#"
// comments, blank lines ignored) and returns its patterns.
func LoadIgnoreFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var patterns []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns, scanner.Err()
}
