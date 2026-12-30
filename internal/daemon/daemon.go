package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"tsukiue/internal/address"
	"tsukiue/internal/daemon/connection"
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
		{method: "daemon.connection.connect", handler: d.HandleConnectCreate},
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
	User string `json:"user" ipc:"required"`
	Host string `json:"host" ipc:"required"`
	Port int    `json:"port" ipc:"required"`
	// TODO: 可以在这里加上 Ideneity 的路径，让 connection 支持读取指定的 identity 文件
}

type ConnectResult struct {
	ID   string `json:"id"`
	UUID string `json:"uuid"`
}

// Validate 分别校验 User、Host 和 Port 的合法性。
func (p ConnectParams) Validate() error {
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
	connection, err := d.connections.Connect(ctx, connection.Config{
		Host: connectParams.Host,
		Port: connectParams.Port,
		User: connectParams.User,
	})
	if err != nil {
		log.Warn("SSH connection failed", "host", connectParams.Host, "port", connectParams.Port, "elapsed", time.Since(startedAt), "err", err)
		return nil, &ipc.RPCError{
			Code:    ipc.ErrCodeInternal,
			Message: err.Error(),
		}
	}

	log.Info("Connection registered", "id", connection.ID, "uuid", connection.UUID,
		"host", connectParams.Host, "port", connectParams.Port, "elapsed", time.Since(startedAt))
	return &ConnectResult{ID: connection.ID, UUID: connection.UUID}, nil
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
