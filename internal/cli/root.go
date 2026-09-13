// Package cli wires syncgo's cobra command tree: init, daemon, sync,
// status, and config (contracts/cli.md). Every capability is reachable
// both as a one-shot command and, where relevant, from the daemon
// (constitution Principle II).
package cli

import (
	"github.com/spf13/cobra"
)

// NewRootCommand builds the top-level `syncgo` command with all
// subcommands attached.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "syncgo",
		Short: "syncgo mirrors a directory between two paired devices on the same LAN",
	}

	root.AddCommand(
		newInitCommand(),
		newDaemonCommand(),
		newSyncCommand(),
		newStatusCommand(),
		newConfigCommand(),
	)
	return root
}

// defaultConfigPath is the config file name syncgo looks for in the
// current directory unless --config overrides it.
const defaultConfigPath = "syncgo.yaml"
