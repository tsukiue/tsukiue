package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"tsukiue/internal/address"
	"tsukiue/internal/daemon/connection"
	"tsukiue/internal/identifier"
	"tsukiue/internal/ipc"

	"github.com/charmbracelet/log"
)

// Daemon 维护后台守护进程的运行时状态，并提供对应的 IPC 业务处理方法。
type Daemon struct {
	startedAt   time.Time
	cancel      context.CancelFunc
	connections *connection.Manager
}

// New 创建一个新的 Daemon 实例，记录启动时间并保存用于触发优雅退出的 cancel 函数。
func New(cancel context.CancelFunc) *Daemon {
	return &Daemon{
		startedAt:   time.Now(),
		cancel:      cancel,
		connections: connection.NewManager(),
	}
}

// Shutdown 取消 daemon 运行上下文，触发后台服务优雅退出与资源清理。
func (d *Daemon) Shutdown() {
	if d == nil || d.cancel == nil {
		return
	}

	log.Debug("Shutting down daemon...")
	d.cancel()
}

// NewRouter 初始化 IPC Router 并注册所有 daemon 方法路由。
func (d *Daemon) NewRouter() (*ipc.Router, error) {
	if d == nil {
		return nil, errors.New("daemon is nil")
	}

	router := ipc.NewRouter()

	routes := []struct {
		method        string
		handler       ipc.Handler
		afterResponse func()
	}{
		{method: "daemon.ping", handler: d.HandlePing},
		{method: "daemon.status", handler: d.HandleStatus},
		{method: "daemon.stop", handler: d.HandleStop, afterResponse: d.Shutdown},
		{method: "daemon.connection.rename", handler: renameHandler(d.connections.RenameConnection)},
		{method: "daemon.tunnel.rename", handler: renameHandler(d.connections.RenameTunnel)},
		{method: "daemon.connection.remove", handler: d.connectionAction("remove")},
		{method: "daemon.connection.start", handler: d.connectionAction("start")},
		{method: "daemon.connection.stop", handler: d.connectionAction("stop")},
		{method: "daemon.connection.show", handler: d.HandleConnectionShow},
		{method: "daemon.connection.connect", handler: d.HandleConnectCreate},
	}

	for _, action := range []string{"create", "list", "show", "start", "stop", "remove"} {
		if err := router.Register("daemon.tunnel."+action, d.tunnelHandler(action), nil); err != nil {
			return nil, err
		}
	}
	for _, route := range routes {
		if err := router.Register(route.method, route.handler, route.afterResponse); err != nil {
			return nil, fmt.Errorf("register %s handler: %w", route.method, err)
		}
	}

	log.Debug("Daemon IPC router initialized", "routes", len(routes))

	return router, nil
}

// -----------------------------------------------------------------------------------
// Handlers
// -----------------------------------------------------------------------------------

// ConnectParams 描述 daemon.connection.connect 请求的连接目标参数。
type ConnectParams struct {
	ID            string `json:"id,omitempty"`
	User          string `json:"user" ipc:"required"`
	Host          string `json:"host" ipc:"required"`
	Port          int    `json:"port" ipc:"required"`
	AutoReconnect bool   `json:"auto_reconnect,omitempty"`
	AgentSocket   string `json:"agent_socket,omitempty"`
	NoAgent       bool   `json:"no_agent,omitempty"`
	Identity      string `json:"identity,omitempty"`
}

type ConnectResult struct {
	ID   string `json:"id"`
	UUID string `json:"uuid"`
}

// Validate 校验 SSH 目标和认证路径。CLI 与 daemon 的工作目录可能不同。
func (p ConnectParams) Validate() error {
	if p.ID != "" {
		if err := identifier.ValidateName(p.ID); err != nil {
			return err
		}
	}

	if p.AgentSocket != "" && !filepath.IsAbs(p.AgentSocket) {
		return fmt.Errorf("agent socket must be absolute")
	}

	if p.Identity != "" && !filepath.IsAbs(p.Identity) {
		return fmt.Errorf("identity path must be absolute")
	}

	if err := address.ValidateUser(p.User); err != nil {
		return fmt.Errorf("invalid user: %w", err)
	}

	if err := address.ValidateHost(p.Host); err != nil {
		return fmt.Errorf("invalid host: %w", err)
	}

	if err := address.ValidatePort(p.Port); err != nil {
		return fmt.Errorf("invalid port: %w", err)
	}

	return nil
}

// HandleConnectCreate 处理 daemon.connection.connect 连接创建请求。
func (d *Daemon) HandleConnectCreate(
	ctx context.Context,
	params json.RawMessage,
) (any, *ipc.RPCError) {
	log.Debug("Handling IPC request", "method", "daemon.connection.connect")
	if d == nil || d.connections == nil {
		return nil, &ipc.RPCError{
			Code:    ipc.ErrCodeInternal,
			Message: "daemon connection manager is not initialized",
		}
	}

	connectParams, rpcErr := ipc.ParseParams[ConnectParams](params)
	if rpcErr != nil {
		log.Debug("Invalid IPC request params", "method", "daemon.connection.connect", "err", rpcErr)
		return nil, rpcErr
	}

	startedAt := time.Now()
	connection, err := d.connections.ConnectNamed(ctx, connectParams.ID, connection.Config{
		Host:          connectParams.Host,
		Port:          connectParams.Port,
		User:          connectParams.User,
		AutoReconnect: connectParams.AutoReconnect,
		Identity:      connectParams.Identity,
		AgentSocket:   connectParams.AgentSocket,
		NoAgent:       connectParams.NoAgent,
	})
	if err != nil {
		log.Warn("SSH connection failed", "host", connectParams.Host, "port", connectParams.Port, "elapsed", time.Since(startedAt), "err", err)
		return nil, &ipc.RPCError{
			Code:    ipc.ErrCodeInternal,
			Message: err.Error(),
		}
	}

	id := connection.Name()
	log.Info("Connection registered", "id", id, "uuid", connection.UUID,
		"host", connectParams.Host, "port", connectParams.Port, "elapsed", time.Since(startedAt))
	return &ConnectResult{ID: id, UUID: connection.UUID}, nil
}

// HandlePing 处理 daemon.ping 健康检查请求。
func (d *Daemon) HandlePing(
	ctx context.Context,
	params json.RawMessage,
) (any, *ipc.RPCError) {
	log.Debug("Handling IPC request", "method", "daemon.ping")
	return "pong", nil
}

// HandleStop 处理 daemon.stop 停止请求。
// 实际的 Shutdown 由路由的 AfterResponse 回调在响应写回客户端后执行。
func (d *Daemon) HandleStop(
	ctx context.Context,
	params json.RawMessage,
) (any, *ipc.RPCError) {
	log.Debug("Handling IPC request", "method", "daemon.stop")
	if d == nil || d.cancel == nil {
		return nil, &ipc.RPCError{
			Code:    ipc.ErrCodeInternal,
			Message: "daemon shutdown is not configured",
		}
	}

	return "stopping", nil
}

func (d *Daemon) Close() {
	d.connections.Close()
}

func (d *Daemon) connectionAction(action string) ipc.Handler {
	return func(_ context.Context, params json.RawMessage) (any, *ipc.RPCError) {
		query, rpcErr := ipc.ParseParams[ConnectionShowParams](params)
		if rpcErr != nil {
			return nil, rpcErr
		}
		conn, err := d.connections.Resolve(query.Ref)
		if err != nil {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: err.Error()}
		}
		switch action {
		case "start":
			err = conn.Start()
		case "stop":
			err = conn.Disable()
		case "remove":
			err = d.connections.Remove(conn)
		}
		if err != nil {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInternal, Message: err.Error()}
		}
		return connectionStatus(conn), nil
	}
}

func (d *Daemon) Restore() error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	return d.connections.Restore(filepath.Join(dir, "tsukiue", "connections"))
}

type RenameParams struct {
	Ref string `json:"ref" ipc:"required"`
	ID  string `json:"id" ipc:"required"`
}

func renameHandler(rename func(string, string) (connection.RenameResult, error)) ipc.Handler {
	return func(_ context.Context, params json.RawMessage) (any, *ipc.RPCError) {
		p, rpcErr := ipc.ParseParams[RenameParams](params)
		if rpcErr != nil {
			return nil, rpcErr
		}
		result, err := rename(p.Ref, p.ID)
		if err != nil {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: err.Error()}
		}
		return result, nil
	}
}
