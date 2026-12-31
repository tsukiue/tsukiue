package connection

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"tsukiue/internal/identifier"
	tsukiuessh "tsukiue/internal/ssh"
)

type Manager struct {
	directory   string
	connections map[string]*Connection
	mu          sync.RWMutex
	closing     bool
	tunnelMu    sync.Mutex // 串行化跨连接查找和增删
}

// Config 保存首次连接和后续重连共用的参数。
type Config struct {
	User          string `json:"user"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	AutoReconnect bool   `json:"auto_reconnect"`
	AgentSocket   string `json:"agent_socket,omitempty"`
	NoAgent       bool   `json:"no_agent,omitempty"`
	Identity      string `json:"identity"`
}

// 首次连接和后续重连都遵循创建连接时指定的认证方式。
func (cfg Config) dial(ctx context.Context) (*ssh.Client, error) {
	socket := cfg.AgentSocket
	if cfg.NoAgent || cfg.Identity != "" {
		socket = ""
	}

	return tsukiuessh.CreateClientWithAgent(ctx, cfg.Identity, cfg.User, cfg.Host, cfg.Port, socket)
}

func NewManager() *Manager {
	return &Manager{
		connections: make(map[string]*Connection),
	}
}

func (m *Manager) Connect(ctx context.Context, config Config) (*Connection, error) {
	return m.ConnectNamed(ctx, "", config)
}

// ConnectNamed 在拨号前校验 ID，避免为无效请求建立 SSH 会话。
func (m *Manager) ConnectNamed(ctx context.Context, id string, config Config) (*Connection, error) {
	name, err := identifier.NameOrRandom(id)
	if err != nil {
		return nil, err
	}

	m.mu.RLock()
	closing := m.closing
	m.mu.RUnlock()

	if closing {
		return nil, fmt.Errorf("connection manager is closing")
	}

	client, err := config.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create ssh client: %w", err)
	}

	connection := &Connection{
		ID:      name,
		UUID:    identifier.NewUUID(),
		config:  config,
		tunnels: make(map[string]*Tunnel),
	}

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		client.Close()
		return nil, fmt.Errorf("connection manager is closing")
	}
	connection.enabled = true
	if m.directory != "" {
		connection.file = filepath.Join(m.directory, connection.UUID+".json")
		if err := connection.saveLocked(); err != nil {
			m.mu.Unlock()
			client.Close()
			return nil, err
		}
	}
	connection.launch(client)
	m.connections[connection.UUID] = connection

	m.mu.Unlock()

	return connection, nil
}

// List 返回当前管理器中所有连接的有序列表副本。
func (m *Manager) List() []*Connection {
	if m == nil {
		return nil
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	conns := make([]*Connection, 0, len(m.connections))
	for _, conn := range m.connections {
		if conn == nil {
			continue
		}
		conns = append(conns, conn)
	}

	slices.SortFunc(conns, func(a, b *Connection) int {
		if res := cmp.Compare(a.ID, b.ID); res != 0 {
			return res
		}
		return cmp.Compare(a.UUID, b.UUID)
	})

	return conns
}

// Resolve 优先匹配完整 UUID，重名时列出可供选择的 UUID。
func (m *Manager) Resolve(ref string) (*Connection, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.resolveLocked(ref)
}

func (m *Manager) resolveLocked(ref string) (*Connection, error) {
	if conn := m.connections[ref]; conn != nil {
		return conn, nil
	}
	var match *Connection
	var ids []string
	for _, conn := range m.connections {
		if conn != nil && conn.ID == ref {
			match = conn
			ids = append(ids, conn.UUID)
		}
	}
	switch len(ids) {
	case 0:
		return nil, fmt.Errorf("connection %q not found", ref)
	case 1:
		return match, nil
	default:
		slices.Sort(ids)
		return nil, fmt.Errorf("ambiguous connection ID %q, specify a UUID: %s", ref, strings.Join(ids, ", "))
	}
}

// Close 在 IPC 停止接收请求后结束后台会话。
func (m *Manager) Close() {
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, conn := range m.List() {
		wg.Go(conn.Stop)
	}
	wg.Wait()
}
