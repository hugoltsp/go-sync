package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInitCommand_WritesConfig_RefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	syncDir := t.TempDir()
	configPath := filepath.Join(dir, "syncgo.yaml")

	root := NewRootCommand()
	root.SetArgs([]string{
		"init",
		"--config", configPath,
		"--directory", syncDir,
		"--host", "192.168.1.42",
		"--remote-directory", "/remote",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("init command error = %v", err)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("config file not written: %v", err)
	}

	// Second run must refuse to overwrite.
	root2 := NewRootCommand()
	root2.SetArgs([]string{"init", "--config", configPath, "--directory", syncDir})
	root2.SilenceErrors = true
	root2.SilenceUsage = true
	if err := root2.Execute(); err == nil {
		t.Fatal("second init command should have refused to overwrite the existing config")
	}
}
