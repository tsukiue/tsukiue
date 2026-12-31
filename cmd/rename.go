package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/spf13/cobra"
	"tsukiue/internal/daemon"
	"tsukiue/internal/daemon/connection"
	"tsukiue/internal/ipc"
)

func newRenameCommand(kind string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rename <id-or-uuid> <new-id>",
		Short: "Rename a " + kind + " without interrupting it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := daemon.RenameParams{Ref: args[0], ID: args[1]}
			var result connection.RenameResult
			if err := ipc.Call(cmd.Context(), "daemon."+kind+".rename", params, &result); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}
			fmt.Fprintf(out, "%s → %s  (%s)\n", result.Previous, result.ID, result.UUID)
			return nil
		},
	}
	if kind == "connection" {
		cmd.Flags().Bool("json", false, "Output rename result as JSON")
	}
	return cmd
}
