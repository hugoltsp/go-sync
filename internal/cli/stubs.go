package cli

import "github.com/spf13/cobra"

// newDaemonCommand groups the daemon control subcommands, each
// implemented in internal/cli/daemon.go.
func newDaemonCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Control the background sync daemon",
	}
	cmd.AddCommand(newDaemonStartCommand(), newDaemonStopCommand(), newDaemonStatusCommand(), newDaemonRestartCommand())
	return cmd
}
