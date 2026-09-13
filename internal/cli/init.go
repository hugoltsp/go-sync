package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/hugoltsp/go-sync/internal/config"
)

// newInitCommand implements `syncgo init` (contracts/cli.md): generate an
// initial syncgo.yaml, refusing to overwrite one that already exists.
func newInitCommand() *cobra.Command {
	var (
		configPath string
		directory  string
		transport  string
		host       string
		remoteDir  string
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate an initial syncgo.yaml configuration file",
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := os.Stat(configPath); err == nil {
				return fmt.Errorf("refusing to overwrite existing config at %s", configPath)
			}

			cfg := config.Default()
			if directory != "" {
				cfg.Directory = directory
			}
			if transport != "" {
				cfg.Transport = config.TransportKind(transport)
			}
			if host != "" {
				cfg.Remote.Host = host
			}
			if remoteDir != "" {
				cfg.Remote.RemoteDirectory = remoteDir
			}

			if err := cfg.SaveAs(configPath); err != nil {
				return fmt.Errorf("writing config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote config to %s\n", configPath)
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to write the config file")
	cmd.Flags().StringVar(&directory, "directory", "", "directory to sync (default: current directory)")
	cmd.Flags().StringVar(&transport, "transport", "", "transport to use: ssh or http")
	cmd.Flags().StringVar(&host, "host", "", "paired device's address")
	cmd.Flags().StringVar(&remoteDir, "remote-directory", "", "directory to sync on the paired device")
	return cmd
}
