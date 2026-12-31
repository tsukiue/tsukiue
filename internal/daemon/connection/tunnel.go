package connection

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"tsukiue/internal/address"
	"tsukiue/internal/identifier"
)

type TunnelInfo struct {
	ID             string       `json:"id"`
	UUID           string       `json:"uuid"`
	ConnectionID   string       `json:"connection_id"`
	ConnectionUUID string       `json:"connection_uuid"`
	LocalPort      int          `json:"local_port"`
	RemotePort     int          `json:"remote_port"`
	Status         StatusTunnel `json:"status"`
}

func (c *Connection) tunnelInfo(t *Tunnel) TunnelInfo {
	return TunnelInfo{ID: t.ID, UUID: t.UUID, ConnectionID: c.ID, ConnectionUUID: c.UUID,
		LocalPort: t.LocalPort, RemotePort: t.RemotePort, Status: t.Status}
}

func (m *Manager) ListTunnels() []TunnelInfo {
	out := make([]TunnelInfo, 0)
	for _, c := range m.List() {
		tunnels := c.Tunnels()
		c.mu.Lock()
		for _, t := range tunnels {
			out = append(out, c.tunnelInfo(t))
		}
		c.mu.Unlock()
	}
	return out
}

// resolveTunnel 在 tunnelMu 保护下调用。优先匹配完整 UUID。
func (m *Manager) resolveTunnel(ref string) (*Connection, *Tunnel, error) {
	var owner *Connection
	var match *Tunnel
	var ids []string

	for _, c := range m.List() {
		c.mu.Lock()
		if t := c.tunnels[ref]; t != nil {
			c.mu.Unlock()
			return c, t, nil
		}

		for _, t := range c.tunnels {
			if t.ID == ref {
				owner, match = c, t
				ids = append(ids, t.UUID)
			}
		}
		c.mu.Unlock()
	}

	switch len(ids) {
	case 0:
		return nil, nil, fmt.Errorf("tunnel %q not found", ref)
	case 1:
		return owner, match, nil
	default:
		slices.Sort(ids)
		return nil, nil, fmt.Errorf("ambiguous tunnel ID %q, specify a UUID: %s", ref, strings.Join(ids, ", "))
	}
}

func (m *Manager) CreateTunnel(ref string, local, remote int) (TunnelInfo, error) {
	return m.CreateNamedTunnel(ref, "", local, remote)
}

func (m *Manager) CreateNamedTunnel(ref, id string, local, remote int) (TunnelInfo, error) {
	name, err := identifier.NameOrRandom(id)
	if err != nil {
		return TunnelInfo{}, err
	}

	if err := address.ValidatePort(local); err != nil {
		return TunnelInfo{}, err
	}

	if err := address.ValidatePort(remote); err != nil {
		return TunnelInfo{}, err
	}

	c, err := m.Resolve(ref)
	if err != nil {
		return TunnelInfo{}, err
	}

	t := &Tunnel{
		ID:         name,
		UUID:       identifier.NewUUID(),
		connection: c,
		LocalPort:  local,
		RemotePort: remote,
	}

	m.tunnelMu.Lock()
	c.mu.Lock()

	c.tunnels[t.UUID] = t
	t.Status = StatusTunnelWaiting
	if err := c.saveLocked(); err != nil {
		delete(c.tunnels, t.UUID)
		c.mu.Unlock()
		m.tunnelMu.Unlock()
		return TunnelInfo{}, err
	}
	c.startTunnelLocked(t)

	run := t.run

	c.mu.Unlock()
	m.tunnelMu.Unlock()

	return c.startedTunnel(t, run)
}

func (c *Connection) startedTunnel(t *Tunnel, run *tunnelRun) (TunnelInfo, error) {
	if run != nil {
		select {
		case <-run.ready:
		case <-run.done:
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.tunnelInfo(t), nil
}

func (m *Manager) TunnelAction(ref, action, policy string, timeout time.Duration) (TunnelInfo, error) {
	m.tunnelMu.Lock()
	c, t, err := m.resolveTunnel(ref)
	if err != nil {
		m.tunnelMu.Unlock()
		return TunnelInfo{}, err
	}

	c.mu.Lock()
	if action == "start" && t.run != nil {
		state := t.Status
		c.mu.Unlock()
		m.tunnelMu.Unlock()
		return TunnelInfo{}, fmt.Errorf("tunnel is %s", state)
	}
	old := t.Status
	switch action {
	case "start":
		t.Status = StatusTunnelWaiting
	case "stop":
		t.Status = StatusTunnelStopped
	case "remove":
		delete(c.tunnels, t.UUID)
	}
	if action != "show" {
		err = c.saveLocked()
		t.Status = old
		if err != nil {
			c.tunnels[t.UUID] = t
			c.mu.Unlock()
			m.tunnelMu.Unlock()
			return TunnelInfo{}, err
		}
	}
	m.tunnelMu.Unlock()
	run := t.run

	switch action {
	case "show":
	case "start":
		c.startTunnelLocked(t)
		run = t.run
		c.mu.Unlock()

		return c.startedTunnel(t, run)
	case "stop", "remove":
		if run == nil {
			t.Status = StatusTunnelStopped
			break
		}

		if t.Status != StatusTunnelStopping {
			t.Status = StatusTunnelStopping
			close(run.drain)
		}

		if action == "remove" || policy == "immediate" {
			run.cancel()
			c.mu.Unlock()
			<-run.done
			c.mu.Lock()
		} else if policy == "timeout" {
			go func() {
				select {
				case <-run.done:
				case <-time.After(timeout):
					run.cancel()
				}
			}()
		}
	default:
		c.mu.Unlock()
		return TunnelInfo{}, fmt.Errorf("unknown tunnel action %q", action)
	}

	info := c.tunnelInfo(t)
	c.mu.Unlock()
	return info, nil
}
