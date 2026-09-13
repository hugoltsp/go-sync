package daemon

import (
	"testing"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/syncengine"
)

func baseTestConfig(t *testing.T, ignore []string) *config.Config {
	t.Helper()
	return &config.Config{
		Directory:          t.TempDir(),
		Mode:               config.DirectionBidirectional,
		Trigger:            config.TriggerManual,
		Transport:          config.TransportSSH,
		Remote:             config.Remote{Host: "localhost", RemoteDirectory: "/remote"},
		ConflictResolution: config.ConflictLatestWins,
		ErrorLog:           config.ErrorLog{Path: ".syncgo-errors.log", MaxSizeMB: 10},
		Ignore:             ignore,
	}
}

// TestNew_AlwaysExcludesPartSuffix proves the daemon's ignore matcher
// unconditionally excludes syncgo's own in-flight transfer artifacts
// (contracts/part-suffix-exclusion.md rule 1), regardless of what the
// user's own ignore config does or doesn't say.
func TestNew_AlwaysExcludesPartSuffix(t *testing.T) {
	tests := []struct {
		name   string
		ignore []string
	}{
		{name: "nil user ignore list", ignore: nil},
		{name: "user ignore list without .part", ignore: []string{"*.tmp", ".git/"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := baseTestConfig(t, tt.ignore)

			d, err := New(cfg, nil)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			partPath := "foo.txt" + syncengine.PartSuffix
			if !d.Engine.Ignore.Match(partPath, false) {
				t.Errorf("Ignore.Match(%q) = false, want true (must be unconditionally excluded)", partPath)
			}
		})
	}
}
