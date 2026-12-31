package connection

import (
	"cmp"
	"context"
	"slices"
	"sync"
)

// StatusTunnel 表示 Tunnel 当前所处的生命周期状态。
type StatusTunnel string

const (
	StatusTunnelStopping     StatusTunnel = "stopping"
	StatusTunnelStopped      StatusTunnel = "stopped"
	StatusTunnelStarting     StatusTunnel = "starting"
	StatusTunnelRunning      StatusTunnel = "running"
	StatusTunnelDisconnected StatusTunnel = "disconnected"
	StatusTunnelWaiting      StatusTunnel = "waiting"
	StatusTunnelFailed       StatusTunnel = "failed"
	StatusTunnelReconnecting StatusTunnel = "reconnecting"
)

type Tunnel struct {
	ID         string
	UUID       string
	Status     StatusTunnel
	connection *Connection
	LocalPort  int
	RemotePort int
	run        *tunnelRun
}

type Connection struct {
	ID        string
	UUID      string
	mu        sync.Mutex
	config    Config
	file      string
	enabled   bool
	removed   bool
	state     string
	lastError string
	cancel    context.CancelFunc
	done      chan struct{}
	session   *session
	tunnels   map[string]*Tunnel
}

// Snapshot 在同一把锁下复制连接和转发状态。
func (c *Connection) Snapshot() (string, bool, string, []*Tunnel) {
	c.mu.Lock()
	defer c.mu.Unlock()

	tunnels := make([]*Tunnel, 0, len(c.tunnels))
	for _, tunnel := range c.tunnels {
		if tunnel == nil {
			continue
		}
		snapshot := *tunnel
		tunnels = append(tunnels, &snapshot)
	}

	slices.SortFunc(tunnels, func(a, b *Tunnel) int {
		if res := cmp.Compare(a.ID, b.ID); res != 0 {
			return res
		}
		return cmp.Compare(a.UUID, b.UUID)
	})

	return c.state, c.config.AutoReconnect, c.lastError, tunnels
}

func (c *Connection) Tunnels() []*Tunnel {
	if c == nil {
		return nil
	}

	_, _, _, tunnels := c.Snapshot()
	return tunnels
}
