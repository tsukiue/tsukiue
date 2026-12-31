package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"tsukiue/internal/buildinfo"
	"tsukiue/internal/daemon/connection"
	"tsukiue/internal/ui"

	"tsukiue/internal/daemon"
	"tsukiue/internal/ipc"

	"github.com/spf13/cobra"
)

func init() {
	group := &cobra.Command{Use: "connection", Short: "Manage SSH connections"}
	var outputJSON bool
	show := &cobra.Command{
		Use:   "show <id-or-uuid>",
		Short: "Show one SSH connection and its tunnels",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var status daemon.DaemonConnectionStatus
			params := daemon.ConnectionShowParams{Ref: args[0]}

			if err := ipc.Call(cmd.Context(), "daemon.connection.show", params, &status); err != nil {
				return fmt.Errorf("failed to query connection: %w", err)
			}

			out := cmd.OutOrStdout()
			if outputJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(status)
			}

			renderConnectionStatus(out, status)
			return nil
		},
	}

	show.Flags().BoolVar(&outputJSON, "json", false, "Output connection details as JSON")
	list := &cobra.Command{
		Use:   "list",
		Short: "List all SSH connections",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var status daemon.DaemonStatus
			if err := ipc.Call(cmd.Context(), "daemon.status", nil, &status); err != nil {
				return fmt.Errorf("failed to list connections: %w", err)
			}
			out := cmd.OutOrStdout()

			asJSON, _ := cmd.Flags().GetBool("json")
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(status.Connections)
			}
			fmt.Fprintf(out, "Tsukiue %s %s\n\nConnections\n", buildinfo.Version, buildinfo.Codename)
			if len(status.Connections) == 0 {
				fmt.Fprintln(out, "  "+ui.MutedStyle.Render("None"))
			}
			for i, conn := range status.Connections {
				if i > 0 {
					fmt.Fprintln(out)
				}
				renderConnectionSummary(out, conn)
			}
			return nil
		},
	}
	list.Flags().Bool("json", false, "Output connections as JSON")
	group.AddCommand(list, show)

	for _, action := range []string{"start", "stop", "remove"} {
		group.AddCommand(&cobra.Command{
			Use:   action + " <id-or-uuid>",
			Short: map[string]string{"start": "Start a saved SSH connection", "stop": "Stop SSH and retain the connection", "remove": "Delete the connection and its saved tunnels"}[action],
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				var status daemon.DaemonConnectionStatus
				params := daemon.ConnectionShowParams{Ref: args[0]}
				if err := ipc.Call(cmd.Context(), "daemon.connection."+action, params, &status); err != nil {
					return err
				}

				if action == "remove" {
					fmt.Fprintf(cmd.OutOrStdout(), "Removed connection %s (%s)\n", status.ID, status.UUID)
					return nil
				}
				renderConnectionStatus(cmd.OutOrStdout(), status)
				return nil
			},
		})
	}
	group.AddCommand(newRenameCommand("connection"))
	rootCmd.AddCommand(group)
}

func renderConnectionSummary(w io.Writer, status daemon.DaemonConnectionStatus) {
	fmt.Fprintln(w, ui.LabelStyle.Render("ID")+ui.ValueStyle.Render(status.ID))
	fmt.Fprintln(w, ui.LabelStyle.Render("UUID")+status.UUID)
	fmt.Fprintln(w, ui.LabelStyle.Render("Status")+renderConnectionState(status.Status))
	fmt.Fprintf(w, "%s%t\n", ui.LabelStyle.Render("Auto retry"), status.AutoReconnect)
	if status.LastError != "" {
		fmt.Fprintln(w, ui.LabelStyle.Render("Last error")+ui.ErrorStyle.Render(status.LastError))
	}
	fmt.Fprintf(w, "%s%d\n", ui.LabelStyle.Render("Tunnels"), len(status.Tunnels))
}

func renderConnectionStatus(w io.Writer, status daemon.DaemonConnectionStatus) {
	fmt.Fprintf(w, "Tsukiue %s %s\n", buildinfo.Version, buildinfo.Codename)
	fmt.Fprintln(w, "\nConnection")
	renderConnectionSummary(w, status)

	fmt.Fprintln(w, "\nTunnels")
	if len(status.Tunnels) == 0 {
		fmt.Fprintln(w, "  "+ui.MutedStyle.Render("None"))
		return
	}
	for i, tunnel := range status.Tunnels {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, ui.LabelStyle.Render("ID")+ui.ValueStyle.Render(tunnel.ID))
		fmt.Fprintln(w, ui.LabelStyle.Render("UUID")+tunnel.UUID)
		fmt.Fprintln(w, ui.LabelStyle.Render("Status")+renderTunnelStatus(tunnel.Status))
	}
}

func renderTunnelStatus(status connection.StatusTunnel) string {
	style := ui.MutedStyle
	switch status {
	case connection.StatusTunnelRunning:
		style = ui.SuccessStyle
	case connection.StatusTunnelFailed, connection.StatusTunnelDisconnected:
		style = ui.ErrorStyle
	case connection.StatusTunnelStarting, connection.StatusTunnelStopping,
		connection.StatusTunnelWaiting, connection.StatusTunnelReconnecting:
		style = ui.WarningStyle
	}
	return style.Render(string(status))
}

func renderConnectionState(state string) string {
	switch state {
	case "connected":
		return ui.SuccessStyle.Render(state)
	case "disconnected":
		return ui.ErrorStyle.Render(state)
	case "connecting", "reconnecting", "stopping":
		return ui.WarningStyle.Render(state)
	default:
		return ui.MutedStyle.Render(state)
	}
}
