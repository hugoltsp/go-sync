package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "syncgo.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("writing test config: %v", err)
	}
	return path
}

func TestLoad_ValidConfig_Succeeds(t *testing.T) {
	dir := t.TempDir()
	body := "directory: \"" + dir + "\"\n" +
		"mode: bidirectional\n" +
		"trigger: watch\n" +
		"transport: ssh\n" +
		"conflict_resolution: latest_wins\n" +
		"error_log:\n" +
		"  path: \".syncgo-errors.log\"\n" +
		"  max_size_mb: 10\n" +
		"remote:\n" +
		"  host: 192.168.1.42\n" +
		"  remote_directory: /home/user/synced\n"
	path := writeConfig(t, dir, body)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Mode != DirectionBidirectional {
		t.Errorf("Mode = %q, want bidirectional", cfg.Mode)
	}
	if cfg.Remote.Host != "192.168.1.42" {
		t.Errorf("Remote.Host = %q, want 192.168.1.42", cfg.Remote.Host)
	}
}

func TestLoad_InvalidMode_Fails(t *testing.T) {
	dir := t.TempDir()
	body := "directory: \"" + dir + "\"\n" +
		"mode: sideways\n" +
		"trigger: watch\n" +
		"transport: ssh\n" +
		"conflict_resolution: latest_wins\n" +
		"error_log:\n  path: \".syncgo-errors.log\"\n  max_size_mb: 10\n" +
		"remote:\n  host: 192.168.1.42\n  remote_directory: /home/user/synced\n"
	path := writeConfig(t, dir, body)

	if _, err := Load(path); err == nil {
		t.Fatal("Load() error = nil, want error for invalid mode")
	}
}

func TestValidate_TableDriven(t *testing.T) {
	base := func(dir string) *Config {
		c := Default()
		c.Directory = dir
		c.Remote.Host = "host"
		c.Remote.RemoteDirectory = "/remote"
		return c
	}

	tests := []struct {
		name    string
		mutate  func(c *Config)
		wantErr bool
	}{
		{name: "valid defaults", mutate: func(c *Config) {}, wantErr: false},
		{name: "bad mode", mutate: func(c *Config) { c.Mode = "sideways" }, wantErr: true},
		{name: "bad trigger", mutate: func(c *Config) { c.Trigger = "never" }, wantErr: true},
		{
			name: "poll trigger requires interval",
			mutate: func(c *Config) {
				c.Trigger = TriggerPoll
				c.PollInterval = 0
			},
			wantErr: true,
		},
		{
			name: "poll trigger with interval is valid",
			mutate: func(c *Config) {
				c.Trigger = TriggerPoll
				c.PollInterval = Duration(time.Second)
			},
			wantErr: false,
		},
		{name: "bad transport", mutate: func(c *Config) { c.Transport = "carrier-pigeon" }, wantErr: true},
		{name: "bad conflict strategy", mutate: func(c *Config) { c.ConflictResolution = "manual" }, wantErr: true},
		{name: "missing remote host", mutate: func(c *Config) { c.Remote.Host = "" }, wantErr: true},
	}

	dir := t.TempDir()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := base(dir)
			tt.mutate(c)
			err := c.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRedacted_HidesSecrets(t *testing.T) {
	c := Default()
	c.Remote.AuthToken = "super-secret-token"
	c.Remote.TLS = &TLSConfig{ClientKey: "secret-key-material"}

	redacted := c.Redacted()
	if redacted.Remote.AuthToken == c.Remote.AuthToken {
		t.Error("Redacted() did not redact AuthToken")
	}
	if redacted.Remote.TLS.ClientKey == c.Remote.TLS.ClientKey {
		t.Error("Redacted() did not redact TLS.ClientKey")
	}
	// Original must be untouched.
	if c.Remote.AuthToken != "super-secret-token" {
		t.Error("Redacted() mutated the original config")
	}
}

func TestSaveAs_RoundTrips(t *testing.T) {
	dir := t.TempDir()
	c := Default()
	c.Directory = dir
	c.Remote.Host = "192.168.1.42"
	c.Remote.RemoteDirectory = "/remote"

	path := filepath.Join(dir, "syncgo.yaml")
	if err := c.SaveAs(path); err != nil {
		t.Fatalf("SaveAs() error = %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load() after SaveAs() error = %v", err)
	}
	if loaded.Remote.Host != c.Remote.Host {
		t.Errorf("round-tripped Remote.Host = %q, want %q", loaded.Remote.Host, c.Remote.Host)
	}
}
