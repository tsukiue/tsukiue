package connection

import (
	"cmp"
	"slices"

	"golang.org/x/crypto/ssh"
)

// StatusTunnel 表示 Tunnel 当前所处的生命周期状态。
type StatusTunnel string

const (
	StatusTunnelStopping     StatusTunnel = "stopping"
	StatusTunnelStopped      StatusTunnel = "stopped"
	StatusTunnelStarting     StatusTunnel = "starting"
	StatusTunnelRunning      StatusTunnel = "running"
	StatusTunnelWaiting      StatusTunnel = "waiting"
	StatusTunnelFailed       StatusTunnel = "failed"
	StatusTunnelReconnecting StatusTunnel = "reconnecting"
)

type Tunnel struct {
	ID         string
	UUID       string
	Status     StatusTunnel
	connection *Connection
	localPort  int
	remotePort int
}

type Connection struct {
	ID      string
	UUID    string
	client  *ssh.Client
	tunnels map[string]*Tunnel
}

// Tunnels 返回当前连接下所有 Tunnel 的有序列表副本。
func (c *Connection) Tunnels() []*Tunnel {
	if c == nil {
		return nil
	}

	tunnels := make([]*Tunnel, 0, len(c.tunnels))
	for _, tunnel := range c.tunnels {
		if tunnel == nil {
			continue
		}
		tunnels = append(tunnels, tunnel)
	}

	slices.SortFunc(tunnels, func(a, b *Tunnel) int {
		if res := cmp.Compare(a.ID, b.ID); res != 0 {
			return res
		}
		return cmp.Compare(a.UUID, b.UUID)
	})

	return tunnels
}
