package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/logging"
)

// newSyncCommand implements `syncgo sync` (FR-015, contracts/cli.md): one
// full reconciliation pass, independent of whether a daemon is running,
// then exit — it never leaves a background process behind.
func newSyncCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Run a single one-time sync pass and exit",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}

			logger, err := logging.New(cmd.ErrOrStderr(), cfg.LogLevel)
			if err != nil {
				return err
			}

			d, err := daemon.New(cfg, logger)
			if err != nil {
				return fmt.Errorf("initializing sync: %w", err)
			}
			defer d.Transport.Close()

			if err := d.RunOnce(cmd.Context()); err != nil {
				return fmt.Errorf("sync failed: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "sync complete")
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}
