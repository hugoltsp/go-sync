package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/daemon"
	"github.com/hugoltsp/go-sync/internal/logging"
)

// newDaemonStartCommand implements `syncgo daemon start` (contracts/cli.md):
// runs the continuous sync loop until interrupted or told to stop/restart
// over the control socket, propagating cancellation all the way down for
// a graceful shutdown (constitution Additional Constraints).
//
// This runs in the foreground; detaching into a true background process
// is an OS-specific concern (double-fork on Unix, a Windows service on
// Windows) that no functional requirement in this feature calls for —
// users who want it backgrounded can do so with their shell or a
// process supervisor (YAGNI).
func newDaemonStartCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the sync daemon (runs until interrupted)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}

			logger, err := logging.New(cmd.ErrOrStderr(), cfg.LogLevel)
			if err != nil {
				return err
			}

			socketPath, pidPath := daemon.ControlPaths(cfg)
			baseCtx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			fmt.Fprintf(cmd.OutOrStdout(), "syncgo daemon started (trigger=%s, transport=%s)\n", cfg.Trigger, cfg.Transport)

			for {
				d, err := daemon.New(cfg, logger)
				if err != nil {
					return fmt.Errorf("initializing daemon: %w", err)
				}

				control := daemon.NewControlServer(d, socketPath, pidPath)
				if err := control.Start(); err != nil {
					return fmt.Errorf("starting control server: %w", err)
				}

				restart, err := runOneGeneration(baseCtx, d, control)
				control.Stop()
				if err != nil {
					return err
				}
				if !restart {
					return nil
				}
				// Reload config in case it changed, then loop again.
				if reloaded, err := config.Load(configPath); err == nil {
					cfg = reloaded
				}
			}
		},
	}

	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}

// runOneGeneration runs one Daemon.Run pass to completion, returning
// (true, nil) if it ended because of a "restart" control request (so the
// caller should loop and start a fresh generation), or (false, err) for
// every other reason (base context canceled, "stop" requested, or Run
// returning on its own).
func runOneGeneration(baseCtx context.Context, d *daemon.Daemon, control *daemon.ControlServer) (restart bool, err error) {
	runCtx, cancel := context.WithCancel(baseCtx)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- d.Run(runCtx) }()

	select {
	case <-baseCtx.Done():
		cancel()
		return false, <-done
	case sig := <-control.StopRequests():
		cancel()
		runErr := <-done
		close(sig.Ack)
		return false, runErr
	case sig := <-control.RestartRequests():
		cancel()
		runErr := <-done
		close(sig.Ack)
		return true, runErr
	case runErr := <-done:
		return false, runErr
	}
}

func newDaemonStopCommand() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the running sync daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}
			socketPath, _ := daemon.ControlPaths(cfg)

			resp, err := daemon.SendStop(socketPath)
			if err != nil {
				return fmt.Errorf("no running daemon reachable at %s: %w", socketPath, err)
			}
			if !resp.OK {
				return fmt.Errorf("daemon reported stop failure: %s", resp.Error)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "daemon stopped")
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}

func newDaemonRestartCommand() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart the running sync daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}
			socketPath, _ := daemon.ControlPaths(cfg)

			resp, err := daemon.SendRestart(socketPath)
			if err != nil {
				return fmt.Errorf("no running daemon reachable at %s: %w", socketPath, err)
			}
			if !resp.OK {
				return fmt.Errorf("daemon reported restart failure: %s", resp.Error)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "daemon restarted")
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	return cmd
}

func newDaemonStatusCommand() *cobra.Command {
	var configPath string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether the daemon is running and its current sync state",
		RunE: func(cmd *cobra.Command, args []string) error {
			return printStatus(cmd, configPath, asJSON)
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultConfigPath, "path to the config file")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

// printStatus is shared by `syncgo daemon status` and `syncgo status`
// (contracts/cli.md): both report the same information.
func printStatus(cmd *cobra.Command, configPath string, asJSON bool) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	socketPath, _ := daemon.ControlPaths(cfg)

	view, daemonRunning, err := daemon.GetStatus(socketPath, cfg)
	if err != nil {
		return err
	}

	if asJSON {
		view.DaemonRunning = daemonRunning
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(view)
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "daemon running: %v\n", daemonRunning)
	if view.LastSyncTime != "" {
		fmt.Fprintf(out, "last sync: %s\n", view.LastSyncTime)
	} else {
		fmt.Fprintln(out, "last sync: never")
	}
	fmt.Fprintf(out, "pending files: %d\n", len(view.PendingFiles))
	for _, p := range view.PendingFiles {
		fmt.Fprintf(out, "  - %s\n", p)
	}
	fmt.Fprintf(out, "failed files: %d\n", len(view.FailedFiles))
	for _, f := range view.FailedFiles {
		fmt.Fprintf(out, "  - %s (%s)\n", f.Path, f.ErrorType)
	}
	return nil
}
