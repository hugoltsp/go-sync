package checksum

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSHA256File_MatchesKnownDigest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	got, err := SHA256File(path)
	if err != nil {
		t.Fatalf("SHA256File() error = %v", err)
	}
	// echo -n hello | sha256sum
	want := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got != want {
		t.Errorf("SHA256File() = %q, want %q", got, want)
	}
}

func TestDetect_UnchangedSizeAndModTime_SkipsRehash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	last := LastKnown{Size: info.Size(), ModTime: info.ModTime(), Hash: "cached-hash"}

	result, err := Detect(path, info.Size(), info.ModTime(), last)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if result.Recomputed {
		t.Error("Detect() recomputed the hash despite unchanged size/modTime")
	}
	if result.Hash != "cached-hash" {
		t.Errorf("Detect().Hash = %q, want cached-hash (reused, not recomputed)", result.Hash)
	}
}

func TestDetect_TouchWithoutContentChange_HashStillMatches(t *testing.T) {
	// This is the FR-002 regression case: bumping mtime alone (e.g. `touch`)
	// must not be mistaken for a real content change once the caller
	// compares the recomputed hash against the previously stored one.
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	infoBefore, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	firstHash, err := SHA256File(path)
	if err != nil {
		t.Fatalf("SHA256File() error = %v", err)
	}
	last := LastKnown{Size: infoBefore.Size(), ModTime: infoBefore.ModTime(), Hash: firstHash}

	// Bump mtime without changing content.
	bumped := infoBefore.ModTime().Add(time.Second)
	if err := os.Chtimes(path, bumped, bumped); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	infoAfter, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	result, err := Detect(path, infoAfter.Size(), infoAfter.ModTime(), last)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if !result.Recomputed {
		t.Fatal("Detect() should have recomputed the hash after mtime changed")
	}
	if result.Hash != last.Hash {
		t.Errorf("Detect().Hash = %q, want %q (content unchanged, so hash must match)", result.Hash, last.Hash)
	}
}

func TestDetect_RealContentChange_HashDiffers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	infoBefore, _ := os.Stat(path)
	firstHash, _ := SHA256File(path)
	last := LastKnown{Size: infoBefore.Size(), ModTime: infoBefore.ModTime(), Hash: firstHash}

	if err := os.WriteFile(path, []byte("hello world, changed"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	infoAfter, _ := os.Stat(path)

	result, err := Detect(path, infoAfter.Size(), infoAfter.ModTime(), last)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if result.Hash == last.Hash {
		t.Error("Detect().Hash should differ after a real content change")
	}
}
