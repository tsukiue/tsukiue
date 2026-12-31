package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"tsukiue/internal/address"
	"tsukiue/internal/buildinfo"
	"tsukiue/internal/daemon"
	"tsukiue/internal/daemon/connection"
	"tsukiue/internal/identifier"
	"tsukiue/internal/ipc"
	"tsukiue/internal/ui"

	"github.com/spf13/cobra"
)

func init() {
	group := &cobra.Command{Use: "tunnel", Short: "Manage local SSH port forwarding"}
	group.PersistentFlags().Bool("json", false, "Output tunnel details as JSON")
	for _, spec := range []struct{ use, short string }{
		{"create <connection>", "Create and start a local tunnel"},
		{"list", "List tunnels across all connections"},
		{"show <id-or-uuid>", "Inspect a tunnel"},
		{"start <id-or-uuid>", "Start a tunnel"},
		{"stop <id-or-uuid>", "Stop accepting new connections"},
		{"remove <id-or-uuid>", "Close active streams and remove a tunnel"},
	} {
		cmd := &cobra.Command{Use: spec.use, Short: spec.short, Args: cobra.ExactArgs(1), RunE: runTunnelCommand}
		switch cmd.Name() {
		case "list":
			cmd.Args = cobra.NoArgs
		case "create":
			cmd.Flags().StringP("id", "I", "", "Tunnel ID (auto-generated if omitted)")
			cmd.Flags().StringP("local", "L", "", "Local and remote ports, e.g. 8080:3000")
			cmd.MarkFlagRequired("local")
		case "stop":
			cmd.Flags().String("shutdown-policy", "graceful", "graceful, immediate or timeout")
			cmd.Flags().Int("shutdown-timeout", 30, "Seconds before forcing closure with timeout policy")
		}

		group.AddCommand(cmd)
	}
	group.AddCommand(newRenameCommand("tunnel"))
	rootCmd.AddCommand(group)
}

func runTunnelCommand(cmd *cobra.Command, args []string) error {
	action := cmd.Name()
	var params daemon.TunnelParams

	if len(args) > 0 {
		params.Ref = args[0]
	}

	switch action {
	case "create":
		if cmd.Flags().Changed("id") {
			params.ID, _ = cmd.Flags().GetString("id")
			if err := identifier.ValidateName(params.ID); err != nil {
				return fmt.Errorf("invalid tunnel ID: %w", err)
			}
		}

		value, _ := cmd.Flags().GetString("local")
		local, remote, ok := strings.Cut(value, ":")
		l, localErr := strconv.Atoi(local)
		r, remoteErr := strconv.Atoi(remote)

		if !ok || localErr != nil || remoteErr != nil || address.ValidatePort(l) != nil || address.ValidatePort(r) != nil {
			return fmt.Errorf("expected -L localPort:remotePort with ports from 1 to 65535")
		}

		params.Local, params.Remote = l, r
	case "stop":
		params.Policy, _ = cmd.Flags().GetString("shutdown-policy")
		params.Timeout, _ = cmd.Flags().GetInt("shutdown-timeout")
	}

	var tunnels []connection.TunnelInfo
	var info connection.TunnelInfo
	var result any = &info

	if action == "list" {
		result = &tunnels
	}

	if err := ipc.Call(cmd.Context(), "daemon.tunnel."+action, params, result); err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	outputJSON, _ := cmd.Flags().GetBool("json")
	if outputJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(result)
	}

	if action == "remove" {
		fmt.Fprintf(out, "Removed tunnel %s (%s)\n", info.ID, info.UUID)
		return nil
	}

	if action != "list" {
		tunnels = []connection.TunnelInfo{info}
	}

	renderTunnels(out, tunnels)
	return nil
}

func renderTunnels(w io.Writer, tunnels []connection.TunnelInfo) {
	fmt.Fprintf(w, "Tsukiue %s %s\n\nTunnels\n", buildinfo.Version, buildinfo.Codename)
	if len(tunnels) == 0 {
		fmt.Fprintln(w, "  "+ui.MutedStyle.Render("None"))
	}
	for i, t := range tunnels {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, ui.LabelStyle.Render("ID")+ui.ValueStyle.Render(t.ID))
		fmt.Fprintln(w, ui.LabelStyle.Render("UUID")+t.UUID)
		fmt.Fprintln(w, ui.LabelStyle.Render("Connection")+t.ConnectionID+" "+ui.MutedStyle.Render(t.ConnectionUUID))
		fmt.Fprintf(w, "%s127.0.0.1:%d → 127.0.0.1:%d\n", ui.LabelStyle.Render("Forward"), t.LocalPort, t.RemotePort)
		fmt.Fprintln(w, ui.LabelStyle.Render("Status")+renderTunnelStatus(t.Status))
	}
}
