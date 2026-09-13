// Package config loads, validates, and defaults syncgo's PairedDirectory
// configuration (syncgo.yaml).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

// Direction controls which side of a pair is treated as authoritative.
type Direction string

const (
	DirectionPush          Direction = "push"
	DirectionPull          Direction = "pull"
	DirectionBidirectional Direction = "bidirectional"
)

// Trigger controls how sync cycles are initiated.
type Trigger string

const (
	TriggerWatch  Trigger = "watch"
	TriggerPoll   Trigger = "poll"
	TriggerManual Trigger = "manual"
)

// TransportKind selects which Transport implementation a pair uses.
type TransportKind string

const (
	TransportSSH  TransportKind = "ssh"
	TransportHTTP TransportKind = "http"
)

// ConflictStrategy selects how same-file conflicts are resolved.
//
// "manual" is intentionally not supported in v1 (see research.md's Conflict
// resolution decision): only latest_wins and keep_both are built.
type ConflictStrategy string

const (
	ConflictLatestWins ConflictStrategy = "latest_wins"
	ConflictKeepBoth   ConflictStrategy = "keep_both"
)

// Duration wraps time.Duration so it can be unmarshaled from YAML strings
// like "5s".
type Duration time.Duration

// String implements fmt.Stringer.
func (d Duration) String() string { return time.Duration(d).String() }

// UnmarshalYAML parses a duration string like "5s" per yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("parsing duration %q: %w", value.Value, err)
	}
	*d = Duration(parsed)
	return nil
}

// MarshalYAML writes the duration back out as a string like "5s".
func (d Duration) MarshalYAML() (interface{}, error) {
	return time.Duration(d).String(), nil
}

// TLSConfig holds the HTTP(S) transport's mTLS material.
type TLSConfig struct {
	ClientCert string `yaml:"client_cert,omitempty"`
	ClientKey  string `yaml:"client_key,omitempty"`
	CACert     string `yaml:"ca_cert,omitempty"`
}

// Remote describes the paired device and how to reach/authenticate to it.
type Remote struct {
	Host            string `yaml:"host"`
	RemoteDirectory string `yaml:"remote_directory"`

	// SSH-specific.
	Port         int    `yaml:"port,omitempty"`
	User         string `yaml:"user,omitempty"`
	IdentityFile string `yaml:"identity_file,omitempty"`
	KnownHosts   string `yaml:"known_hosts,omitempty"`

	// HTTP-specific.
	AuthToken string     `yaml:"auth_token,omitempty"`
	TLS       *TLSConfig `yaml:"tls,omitempty"`

	// LocalPort overrides the port this side's own embedded HTTP(S)
	// server listens on (default: same as Port, the port used to reach
	// the peer). Two real devices never need this — each binds Port
	// independently on its own machine — but it lets two instances run
	// side by side on one machine (e.g. local development/testing).
	LocalPort int `yaml:"local_port,omitempty"`
}

// ErrorLog configures the dedicated transfer-error record (FR-019/020/021).
type ErrorLog struct {
	Path      string `yaml:"path"`
	MaxSizeMB int    `yaml:"max_size_mb"`
}

// Config is the root syncgo.yaml document — one PairedDirectory (data-model.md).
type Config struct {
	Directory          string           `yaml:"directory"`
	Mode               Direction        `yaml:"mode"`
	Trigger            Trigger          `yaml:"trigger"`
	PollInterval       Duration         `yaml:"poll_interval,omitempty"`
	Transport          TransportKind    `yaml:"transport"`
	Remote             Remote           `yaml:"remote"`
	ConflictResolution ConflictStrategy `yaml:"conflict_resolution"`
	ErrorLog           ErrorLog         `yaml:"error_log"`
	Ignore             []string         `yaml:"ignore,omitempty"`
	LogLevel           string           `yaml:"log_level"`

	// path is the file this Config was loaded from/will be saved to. Not
	// serialized.
	path string `yaml:"-"`
}

// Default returns a Config pre-filled with the project's documented
// defaults, ready to be customized before being written out by Init.
func Default() *Config {
	return &Config{
		Directory:          ".",
		Mode:               DirectionBidirectional,
		Trigger:            TriggerWatch,
		PollInterval:       Duration(5 * time.Second),
		Transport:          TransportSSH,
		ConflictResolution: ConflictLatestWins,
		ErrorLog: ErrorLog{
			Path:      ".syncgo-errors.log",
			MaxSizeMB: 10,
		},
		Ignore:   []string{"*.tmp", ".git/", "node_modules/"},
		LogLevel: "info",
	}
}

// Path returns the file this Config was loaded from or last saved to.
func (c *Config) Path() string { return c.path }

// Load reads and validates a Config from path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}

	cfg := Default()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing config %s: %w", path, err)
	}
	cfg.path = path

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validating config %s: %w", path, err)
	}
	return cfg, nil
}

// Save writes the config to its Path atomically (temp file + rename).
func (c *Config) Save() error {
	if c.path == "" {
		return fmt.Errorf("config has no path set")
	}
	return c.SaveAs(c.path)
}

// SaveAs writes the config to path atomically, then remembers that path.
func (c *Config) SaveAs(path string) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".syncgo-config-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp config file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once renamed

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp config file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("renaming temp config file into place: %w", err)
	}

	c.path = path
	return nil
}

// Validate checks the config against the rules in data-model.md's
// PairedDirectory validation rules.
func (c *Config) Validate() error {
	info, err := os.Stat(c.Directory)
	if err != nil {
		return fmt.Errorf("directory %q: %w", c.Directory, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("directory %q is not a directory", c.Directory)
	}

	switch c.Mode {
	case DirectionPush, DirectionPull, DirectionBidirectional:
	default:
		return fmt.Errorf("mode %q must be one of push, pull, bidirectional", c.Mode)
	}

	switch c.Trigger {
	case TriggerWatch, TriggerManual:
	case TriggerPoll:
		if time.Duration(c.PollInterval) <= 0 {
			return fmt.Errorf("trigger poll requires a positive poll_interval")
		}
	default:
		return fmt.Errorf("trigger %q must be one of watch, poll, manual", c.Trigger)
	}

	switch c.Transport {
	case TransportSSH, TransportHTTP:
	default:
		return fmt.Errorf("transport %q must be one of ssh, http", c.Transport)
	}

	switch c.ConflictResolution {
	case ConflictLatestWins, ConflictKeepBoth:
	default:
		return fmt.Errorf("conflict_resolution %q must be one of latest_wins, keep_both", c.ConflictResolution)
	}

	if c.Remote.Host == "" {
		return fmt.Errorf("remote.host is required")
	}
	if c.Remote.RemoteDirectory == "" {
		return fmt.Errorf("remote.remote_directory is required")
	}

	if c.ErrorLog.Path == "" {
		return fmt.Errorf("error_log.path is required")
	}

	return nil
}

// Redacted returns a copy of c with secret fields blanked out, safe to
// print or log (FR-018).
func (c *Config) Redacted() *Config {
	cp := *c
	if cp.Remote.AuthToken != "" {
		cp.Remote.AuthToken = "***REDACTED***"
	}
	if cp.Remote.TLS != nil {
		tlsCopy := *cp.Remote.TLS
		if tlsCopy.ClientKey != "" {
			tlsCopy.ClientKey = "***REDACTED***"
		}
		cp.Remote.TLS = &tlsCopy
	}
	return &cp
}
