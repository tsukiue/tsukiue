package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"tsukiue/internal/address"
	"tsukiue/internal/daemon"
	"tsukiue/internal/identifier"
	"tsukiue/internal/ipc"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

var (
	autoReconnect bool
	connectionID  string
	sshPort       int
)

var connectCmd = &cobra.Command{
	Use:   "connect <host>",
	Short: "Establish a connection to a target server",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		log.Debug("Validating connect arguments", "target", args[0], "port", sshPort, "id", connectionID)

		if err := address.ValidatePort(sshPort); err != nil {
			log.Error("Invalid SSH Connection Port", "port", sshPort, "err", err)
			return fmt.Errorf("invalid ssh port: %w", err)
		}

		if cmd.Flags().Changed("id") {
			if err := identifier.ValidateName(connectionID); err != nil {
				log.Error("Invalid SSH Connection ID", "ID", connectionID, "err", err)
				return fmt.Errorf("invalid connection id: %w", err)
			}
		}

		target := args[0]

		user, host, hostErr := address.ParseTarget(target)

		if hostErr != nil {
			log.Error("Invalid host", "host", target, "err", hostErr)
			return fmt.Errorf("invalid host: %w", hostErr)
		}

		identity, err := cmd.Flags().GetString("identity")
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("identity") {
			if identity == "" {
				return fmt.Errorf("--identity requires a private key path")
			}
			if strings.HasPrefix(filepath.ToSlash(identity), "~/") {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("resolve home directory: %w", err)
				}
				identity = filepath.Join(home, identity[2:])
			}
			identity, err = filepath.Abs(identity)
			if err != nil {
				return fmt.Errorf("resolve identity path: %w", err)
			}
		}

		noAgent, err := cmd.Flags().GetBool("no-agent")
		if err != nil {
			return err
		}

		// daemon 可能由另一个终端启动，使用当前 CLI 的 Agent 路径。
		var socket string
		if identity == "" && !noAgent {
			if path := os.Getenv("SSH_AUTH_SOCK"); path != "" {
				socket, err = filepath.Abs(path)
				if err != nil {
					return fmt.Errorf("resolve SSH_AUTH_SOCK: %w", err)
				}
			}
		}

		log.Debug("Ensuring daemon is running")

		started, err := daemon.EnsureRunning(cmd.Context())
		if err != nil {
			return err
		}

		log.Debug("Daemon is available", "started", started)

		if started {
			log.Info("Daemon started")
		}

		log.Debug("Preparing to establish a connection", "target", target, "port", sshPort, "user", user, "host", host)

		params := daemon.ConnectParams{
			ID:            connectionID,
			User:          user,
			Host:          host,
			Port:          sshPort,
			AutoReconnect: autoReconnect,
			Identity:      identity,
			AgentSocket:   socket,
			NoAgent:       noAgent,
		}

		log.Info("Connecting over SSH", "host", host, "port", sshPort)
		startedAt := time.Now()

		var result daemon.ConnectResult

		if err := ipc.Call(cmd.Context(), "daemon.connection.connect", params, &result); err != nil {
			log.Debug("Connection request failed", "elapsed", time.Since(startedAt))
			return fmt.Errorf("failed to connect to %s on port %d: %w", host, sshPort, err)
		}

		log.Debug("IPC request succeeded", "method", "daemon.connection.connect")

		log.Info("Connection successful", "uuid", result.UUID, "elapsed", time.Since(startedAt))
		fmt.Printf("\n\tYour New Connection: %s", result.ID)
		fmt.Printf("\n\tCreate a tunnel: tsukiue tunnel create %s -L 8080:3000\n\n", result.ID)

		return nil
	},
}

func init() {
	connectCmd.Flags().Bool("no-agent", false, "Skip SSH Agent and use private key files")
	connectCmd.Flags().StringP("identity", "i", "", "SSH private key file (use only this key)")
	connectCmd.MarkFlagFilename("identity")
	connectCmd.Flags().BoolVar(&autoReconnect, "auto-reconnect", false, "Reconnect after an unexpected SSH disconnect")
	connectCmd.Flags().IntVarP(&sshPort, "port", "P", 22, "SSH Connection Port")
	connectCmd.Flags().StringVarP(&connectionID, "id", "I", "", "SSH Connection ID (auto-generated if omitted)")

	rootCmd.AddCommand(connectCmd)
}
