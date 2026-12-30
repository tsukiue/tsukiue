package connection

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"tsukiue/internal/identifier"
	tsukiuessh "tsukiue/internal/ssh"
)

type Manager struct {
	connections map[string]*Connection
	mu          sync.RWMutex
	closing     bool
}

// Connect 的 Config，包裹 Host、Port 和 User
type Config struct {
	User string
	Host string
	Port int
	// TODO: Identity
}

func NewManager() *Manager {
	return &Manager{
		connections: make(map[string]*Connection),
	}
}

func (m *Manager) Connect(ctx context.Context, config Config) (*Connection, error) {
	m.mu.RLock()
	closing := m.closing
	m.mu.RUnlock()

	if closing {
		return nil, fmt.Errorf("connection manager is closing")
	}

	client, err := tsukiuessh.CreateClient(ctx, "", config.User, config.Host, config.Port)
	if err != nil {
		return nil, fmt.Errorf("failed to create ssh client: %w", err)
	}

	connection := &Connection{
		ID:      identifier.NewName(),
		UUID:    identifier.NewUUID(),
		client:  client,
		tunnels: make(map[string]*Tunnel),
	}

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		client.Close()
		return nil, fmt.Errorf("connection manager is closing")
	}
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
