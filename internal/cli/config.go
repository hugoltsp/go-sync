package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/hugoltsp/go-sync/internal/config"
)

// newConfigCommand implements `syncgo config show|set` (FR-017,
// contracts/cli.md).
func newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "View or change configuration",
	}
	cmd.AddCommand(newConfigShowCommand(), newConfigSetCommand())
	return cmd
}

func newConfigShowCommand() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the effective configuration (secrets redacted)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}
			// Redacted, always — even here (FR-018): secrets are never
			// printed in plaintext.
			out, err := yaml.Marshal(cfg.Redacted())
			if err != nil {
				return fmt.Errorf("marshaling config: %w", err)
			}
			fmt.Fprint(cmd.OutOrStdout(), string(out))
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}

func newConfigSetCommand() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Change one configuration field and save it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}

			if err := setConfigField(cfg, args[0], args[1]); err != nil {
				return err
			}

			if err := cfg.Validate(); err != nil {
				return fmt.Errorf("invalid configuration after setting %s: %w", args[0], err)
			}
			if err := cfg.Save(); err != nil {
				return fmt.Errorf("saving config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s set\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}

// setConfigField supports the config keys a user is realistically
// expected to change day-to-day. A full reflection-based "set any field"
// implementation would accept keys the config schema doesn't actually
// have, trading a clear error now for a confusing one later — an
// explicit key list is simpler and safer (YAGNI/KISS).
func setConfigField(cfg *config.Config, key, value string) error {
	switch key {
	case "mode":
		cfg.Mode = config.Direction(value)
	case "trigger":
		cfg.Trigger = config.Trigger(value)
	case "poll_interval":
		d, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("invalid poll_interval %q: %w", value, err)
		}
		cfg.PollInterval = config.Duration(d)
	case "transport":
		cfg.Transport = config.TransportKind(value)
	case "conflict_resolution":
		cfg.ConflictResolution = config.ConflictStrategy(value)
	case "log_level":
		cfg.LogLevel = value
	case "remote.host":
		cfg.Remote.Host = value
	case "remote.port":
		port, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("invalid remote.port %q: %w", value, err)
		}
		cfg.Remote.Port = port
	case "remote.local_port":
		port, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("invalid remote.local_port %q: %w", value, err)
		}
		cfg.Remote.LocalPort = port
	case "remote.remote_directory":
		cfg.Remote.RemoteDirectory = value
	case "remote.user":
		cfg.Remote.User = value
	case "remote.identity_file":
		cfg.Remote.IdentityFile = value
	case "remote.known_hosts":
		cfg.Remote.KnownHosts = value
	case "remote.auth_token":
		cfg.Remote.AuthToken = value
	default:
		return fmt.Errorf("unknown or unsupported config key %q", key)
	}
	return nil
}
