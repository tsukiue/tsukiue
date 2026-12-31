package daemon

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"time"
	"tsukiue/internal/buildinfo"
	"tsukiue/internal/daemon/connection"
	"tsukiue/internal/ipc"

	"github.com/charmbracelet/log"
)

// TunnelStatus 描述单个 Tunnel 的状态快照信息。
type TunnelStatus struct {
	LocalPort  int                     `json:"local_port"`
	RemotePort int                     `json:"remote_port"`
	ID         string                  `json:"id"`
	UUID       string                  `json:"uuid"`
	Status     connection.StatusTunnel `json:"status"`
}

// DaemonConnectionStatus 描述单个 SSH Connection 及其下属 Tunnel 的状态快照信息。
type DaemonConnectionStatus struct {
	Status        string         `json:"status"`
	AutoReconnect bool           `json:"auto_reconnect"`
	LastError     string         `json:"last_error,omitempty"`
	ID            string         `json:"id"`
	UUID          string         `json:"uuid"`
	Tunnels       []TunnelStatus `json:"tunnels"`
}

// DaemonStatus 描述后台守护进程当前运行状态的快照信息。
type DaemonStatus struct {
	PID             int                      `json:"pid"`
	Version         string                   `json:"version"`
	Codename        string                   `json:"codename,omitempty"`
	ProtocolVersion int                      `json:"protocol_version"`
	StartedAt       time.Time                `json:"started_at"`
	Uptime          time.Duration            `json:"uptime"`
	OS              string                   `json:"os"`
	Arch            string                   `json:"arch"`
	GoVersion       string                   `json:"go_version"`
	CaptureAt       time.Time                `json:"capture_at"`
	Connections     []DaemonConnectionStatus `json:"connections"`
}

// Status 根据当前实际运行情况构造并返回 Daemon 状态快照。
func (d *Daemon) Status() DaemonStatus {
	var startedAt time.Time
	var uptime time.Duration
	var conns []*connection.Connection

	if d != nil {
		if !d.startedAt.IsZero() {
			startedAt = d.startedAt
			uptime = max(time.Since(d.startedAt), 0)
		}

		if d.connections != nil {
			conns = d.connections.List()
		}
	}

	return DaemonStatus{
		PID:             os.Getpid(),
		Version:         buildinfo.Version,
		Codename:        buildinfo.Codename,
		ProtocolVersion: ipc.ProtocolVersion,
		StartedAt:       startedAt,
		Uptime:          uptime,
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		GoVersion:       runtime.Version(),
		CaptureAt:       time.Now(),
		Connections:     buildConnectionStatuses(conns),
	}
}

func buildConnectionStatuses(conns []*connection.Connection) []DaemonConnectionStatus {
	statuses := make([]DaemonConnectionStatus, 0, len(conns))
	for _, conn := range conns {
		if conn == nil {
			continue
		}

		statuses = append(statuses, connectionStatus(conn))
	}
	return statuses
}

func connectionStatus(conn *connection.Connection) DaemonConnectionStatus {
	state, auto, lastError, tunnels := conn.Snapshot()
	tunnelStatuses := make([]TunnelStatus, 0, len(tunnels))
	for _, tunnel := range tunnels {
		if tunnel == nil {
			continue
		}

		tunnelStatuses = append(tunnelStatuses, TunnelStatus{
			ID:         tunnel.ID,
			UUID:       tunnel.UUID,
			Status:     tunnel.Status,
			LocalPort:  tunnel.LocalPort,
			RemotePort: tunnel.RemotePort,
		})
	}

	return DaemonConnectionStatus{Status: state, AutoReconnect: auto, LastError: lastError, ID: conn.Name(), UUID: conn.UUID, Tunnels: tunnelStatuses}
}

type ConnectionShowParams struct {
	Ref string `json:"ref" ipc:"required"`
}

func (d *Daemon) HandleConnectionShow(_ context.Context, params json.RawMessage) (any, *ipc.RPCError) {
	query, rpcErr := ipc.ParseParams[ConnectionShowParams](params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if d == nil || d.connections == nil {
		return nil, &ipc.RPCError{Code: ipc.ErrCodeInternal, Message: "daemon connection manager is not initialized"}
	}
	conn, err := d.connections.Resolve(query.Ref)
	if err != nil {
		return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: err.Error()}
	}
	return connectionStatus(conn), nil
}

// HandleStatus 处理 daemon.status 状态查询请求。
func (d *Daemon) HandleStatus(
	ctx context.Context,
	params json.RawMessage,
) (any, *ipc.RPCError) {
	log.Debug("Handling IPC request", "method", "daemon.status")
	if d == nil {
		return nil, &ipc.RPCError{
			Code:    ipc.ErrCodeInternal,
			Message: "daemon is not initialized",
		}
	}

	return d.Status(), nil
}
