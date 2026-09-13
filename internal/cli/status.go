package cli

import (
	"github.com/spf13/cobra"
)

// newStatusCommand implements `syncgo status` (FR-016, contracts/cli.md):
// identical output to `syncgo daemon status`, kept as its own top-level
// command since checking status is common enough to not require typing
// "daemon" first.
func newStatusCommand() *cobra.Command {
	var configPath string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show current sync status (last sync time, pending files, errors)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return printStatus(cmd, configPath, asJSON)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}
