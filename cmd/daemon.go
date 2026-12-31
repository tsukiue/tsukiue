package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	"tsukiue/internal/buildinfo"
	"tsukiue/internal/daemon"
	"tsukiue/internal/format"
	"tsukiue/internal/ipc"
	"tsukiue/internal/ui"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Starting background daemon",
	// RunE: func(cmd *cobra.Command, args []string) error {
	// 	return fmt.Errorf("daemon command is under refactoring for v0.2")
	// },
}

var (
	attachDaemonWhenRunning bool
	statusOutputJSON        bool
)

var daemonStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the background daemon",
	RunE: func(cmd *cobra.Command, args []string) error {
		log.Debug("Ensuring daemon is running")

		started, err := daemon.EnsureRunning(cmd.Context())
		if err != nil {
			return err
		}

		log.Debug("Daemon start check completed", "started", started)

		if !started {
			log.Info("Daemon is already running")
			log.Info("You can use:\n\ttsukiue daemon attach\tto attach the daemon\n\ttsukiue daemon status\tto check the daemon status\n\ttsukiue daemon stop  \tto stop the background daemon")
			return nil
		}

		log.Info("Daemon running successfully!")

		return nil
	},
}

var daemonStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the background daemon",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		held, err := daemon.IsLocked()
		if err != nil {
			log.Error("Failed to check daemon lock", "err", err)
			return fmt.Errorf("failed to check daemon lock: %w", err)
		}

		if !held {
			log.Info("Daemon is not running")
			return nil
		}

		log.Debug("Stopping daemon...")
		if err := ipc.Call(cmd.Context(), "daemon.stop", nil, nil); err != nil {
			log.Error("Failed to stop daemon", "err", err)
			return fmt.Errorf("failed to stop daemon: %w", err)
		}

		log.Debug("Waiting for daemon to stop...")
		if err := daemon.WaitStopped(cmd.Context()); err != nil {
			log.Error("Failed to wait for daemon to stop", "err", err)
			return fmt.Errorf("failed to wait for daemon to stop: %w", err)
		}

		log.Info("Daemon stopped successfully")
		return nil
	},
}

var daemonStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check the running status of background daemons",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		held, err := daemon.IsLocked()
		if err != nil {
			log.Error("Failed to check daemon lock", "err", err)
			return fmt.Errorf("failed to check daemon lock: %w", err)
		}

		var status *daemon.DaemonStatus
		if held {
			log.Debug("Checking daemon status...")

			var s daemon.DaemonStatus
			if err := ipc.Call(cmd.Context(), "daemon.status", nil, &s); err != nil {
				log.Error("Failed to get daemon status", "err", err)
				return fmt.Errorf("failed to get daemon status: %w", err)
			}

			status = &s
			log.Debug("Daemon Status", "status", *status)
		} else {
			log.Debug("Daemon is not running")
		}

		if statusOutputJSON {
			if status == nil {
				return errors.New("daemon is not running")
			}

			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			if err := enc.Encode(status); err != nil {
				return fmt.Errorf("failed to encode daemon status: %w", err)
			}

			return nil
		}

		// TODO: 输出格式化的 Daemon Status
		renderDaemonStatus(cmd.OutOrStdout(), status)

		return nil
	},
}

func renderDaemonStatus(w io.Writer, status *daemon.DaemonStatus) {
	fmt.Fprintf(w, "Tsukiue %s %s", buildinfo.Version, buildinfo.Codename)
	if DebugMode && buildinfo.BuildTime != "" {
		fmt.Fprintf(w, " (BuildTime: %s)", buildinfo.BuildTime)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "\nDaemon\n")
	if status == nil {
		fmt.Fprintln(w, lipgloss.JoinHorizontal(
			lipgloss.Left,
			ui.LabelStyle.Render("Status"),
			ui.ErrorStyle.Render("Stopped"),
		))
		fmt.Fprintln(w, lipgloss.JoinHorizontal(
			lipgloss.Left,
			ui.LabelStyle.Render("IPC"),
			ui.ErrorStyle.Render("Disconnect"),
		))

		return
	}

	fmt.Fprintln(w, lipgloss.JoinHorizontal(
		lipgloss.Left,
		ui.LabelStyle.Render("Status"),
		ui.SuccessStyle.Render("Running"),
	))
	fmt.Fprintln(w, lipgloss.JoinHorizontal(
		lipgloss.Left,
		ui.LabelStyle.Render("PID"),
		strconv.Itoa(status.PID),
	))
	fmt.Fprintln(w, lipgloss.JoinHorizontal(
		lipgloss.Left,
		ui.LabelStyle.Render("Uptime"),
		fmt.Sprintf("%s (as of %s)",
			format.Uptime(status.Uptime),
			status.CaptureAt.Format(time.TimeOnly),
		),
	))
	fmt.Fprintln(w, lipgloss.JoinHorizontal(
		lipgloss.Left,
		ui.LabelStyle.Render("IPC"),
		ui.SuccessStyle.Render("Connected"),
	))

	fmt.Fprintf(w, "\nConnections\n")
	if len(status.Connections) == 0 {
		fmt.Fprintf(w, "  %s\n", ui.MutedStyle.Render("None"))
		return
	}

	for _, conn := range status.Connections {
		fmt.Fprintf(w, "  %s %s %s %s %s\n",
			ui.MutedStyle.Render("ID:"),
			conn.ID,
			ui.MutedStyle.Render("UUID:"),
			fmt.Sprintf("%s...", format.ShortUUID(conn.UUID)), renderConnectionState(conn.Status),
		)
		for i, tunnel := range conn.Tunnels {
			branch := "├─"
			if i == len(conn.Tunnels)-1 {
				branch = "└─"
			}
			forward := ""
			if tunnel.LocalPort > 0 && tunnel.RemotePort > 0 {
				forward = fmt.Sprintf("%d → %d  ", tunnel.LocalPort, tunnel.RemotePort)
			}
			fmt.Fprintf(w, "    %s %s  %s  %s%s\n",
				ui.MutedStyle.Render(branch), ui.ValueStyle.Render(tunnel.ID),
				ui.MutedStyle.Render(format.ShortUUID(tunnel.UUID)+"..."),
				forward, renderTunnelStatus(tunnel.Status))
		}
	}
}

var daemonAttachCmd = &cobra.Command{
	Use:   "attach",
	Short: "attach the started daemon",
	RunE: func(cmd *cobra.Command, args []string) error {
		log.Debug("Attaching daemon...")
		return nil
	},
}

var daemonPingCmd = &cobra.Command{
	Use:   "ping",
	Short: "Ping the background daemon",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		log.Debug("Pinging daemon...")

		if err := ipc.Ping(cmd.Context()); err != nil {
			log.Error("Failed to ping daemon", "err", err)
			return fmt.Errorf("failed to ping daemon: %w", err)
		}

		log.Info("pong")
		return nil
	},
}

var daemonServeCmd = &cobra.Command{
	Use:    "serve",
	Hidden: true,
	RunE: func(cmd *cobra.Command, args []string) (runErr error) {
		log.Debug("Acquiring daemon lock...")
		lock, locked, err := daemon.TryLock()
		if err != nil {
			return err
		}

		if !locked {
			log.Info("Daemon is already running\n")
			log.Info("You can use:\n\ttsukiue daemon attach\tto attach the daemon\n\ttsukiue daemon status\tto check the daemon status\n\ttsukiue daemon stop  \tto stop the background daemon")
			return nil
		}

		defer func() {
			if err := lock.Unlock(); err != nil {
				runErr = errors.Join(runErr, err)
			}
		}()

		signalCtx, stop := signal.NotifyContext(
			cmd.Context(),
			os.Interrupt,
			syscall.SIGTERM,
		)
		defer stop()

		daemonCtx, cancel := context.WithCancel(signalCtx)
		defer cancel()

		d := daemon.New(cancel)
		defer d.Close()
		if err := d.Restore(); err != nil {
			return fmt.Errorf("restore connections: %w", err)
		}
		log.Debug("Initializing daemon router...")
		router, err := d.NewRouter()
		if err != nil {
			return fmt.Errorf("failed to initialize daemon router: %w", err)
		}

		log.Debug("Starting IPC listener...")
		listener, err := ipc.Listen()
		if err != nil {
			return fmt.Errorf("failed to initialize IPC listener: %w", err)
		}

		log.Info("Daemon started", "pid", os.Getpid())

		if err := ipc.Serve(daemonCtx, listener, router); err != nil {
			return fmt.Errorf("daemon IPC server failed: %w", err)
		}
		log.Info("Daemon stopped", "pid", os.Getpid())
		return nil
	},
}

func init() {
	daemonStartCmd.Flags().BoolVarP(&attachDaemonWhenRunning, "attach", "a", false, "Attach directly when running a daemon process")
	daemonStatusCmd.Flags().BoolVar(&statusOutputJSON, "json", false, "Output daemon status as JSON")

	daemonCmd.AddCommand(daemonStartCmd)
	daemonCmd.AddCommand(daemonStopCmd)
	daemonCmd.AddCommand(daemonStatusCmd)
	daemonCmd.AddCommand(daemonAttachCmd)
	daemonCmd.AddCommand(daemonPingCmd)
	daemonCmd.AddCommand(daemonServeCmd)

	rootCmd.AddCommand(daemonCmd)
}
