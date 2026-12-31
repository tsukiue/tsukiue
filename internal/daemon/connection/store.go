package connection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"tsukiue/internal/address"
	"tsukiue/internal/identifier"

	"github.com/google/uuid"
)

// 磁盘只保存用户的启动意图。SSH 会话、临时错误和密钥内容不参与序列化。
type savedConnection struct {
	Version int           `json:"version"`
	ID      string        `json:"id"`
	UUID    string        `json:"uuid"`
	Enabled bool          `json:"enabled"`
	Config  Config        `json:"config"`
	Tunnels []savedTunnel `json:"tunnels"`
}

type savedTunnel struct {
	ID      string `json:"id"`
	UUID    string `json:"uuid"`
	Local   int    `json:"local_port"`
	Remote  int    `json:"remote_port"`
	Enabled bool   `json:"enabled"`
}

func (c *Connection) saveLocked() error {
	if c.removed {
		return errors.New("connection has been removed")
	}
	if c.file == "" {
		return nil
	}
	data := savedConnection{Version: 1, ID: c.ID, UUID: c.UUID, Enabled: c.enabled, Config: c.config, Tunnels: make([]savedTunnel, 0, len(c.tunnels))}
	for _, t := range c.tunnels {
		enabled := t.Status != StatusTunnelStopped && t.Status != StatusTunnelStopping
		data.Tunnels = append(data.Tunnels, savedTunnel{ID: t.ID, UUID: t.UUID, Local: t.LocalPort, Remote: t.RemotePort, Enabled: enabled})
	}
	if err := writeConfig(c.file, data); err != nil {
		return fmt.Errorf("save connection %s: %w", c.ID, err)
	}
	return nil
}

func writeConfig(path string, data savedConnection) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func readConfig(path string) (*Connection, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer f.Close()
	var data savedConnection
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()

	if err := dec.Decode(&data); err != nil {
		return nil, err
	}

	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("unexpected trailing data")
	}

	if data.Version != 1 || uuid.Validate(data.UUID) != nil || filepath.Base(path) != data.UUID+".json" {
		return nil, errors.New("invalid connection UUID or unsupported version")
	}

	if err := identifier.Validate(data.ID); err != nil {
		return nil, err
	}

	cfg := data.Config
	if err := address.ValidateUser(cfg.User); err != nil {
		return nil, err
	}

	if err := address.ValidateHost(cfg.Host); err != nil {
		return nil, err
	}

	if err := address.ValidatePort(cfg.Port); err != nil {
		return nil, err
	}

	if cfg.AgentSocket != "" && !filepath.IsAbs(cfg.AgentSocket) {
		return nil, errors.New("agent socket must be absolute")
	}

	// 用户重新登录后，Agent 的 socket 路径可能变化。仅在原路径消失时尝试当前环境。
	if cfg.AgentSocket != "" && !cfg.NoAgent && cfg.Identity == "" {
		if _, err := os.Stat(cfg.AgentSocket); errors.Is(err, os.ErrNotExist) {
			if current := os.Getenv("SSH_AUTH_SOCK"); filepath.IsAbs(current) {
				cfg.AgentSocket = current
			}
		}
	}

	if cfg.Identity != "" && !filepath.IsAbs(cfg.Identity) {
		return nil, errors.New("identity must be absolute")
	}

	c := &Connection{ID: data.ID, UUID: data.UUID, config: cfg, file: path, enabled: data.Enabled, state: "stopped", tunnels: make(map[string]*Tunnel)}
	for _, saved := range data.Tunnels {
		if uuid.Validate(saved.UUID) != nil || c.tunnels[saved.UUID] != nil || identifier.Validate(saved.ID) != nil || address.ValidatePort(saved.Local) != nil || address.ValidatePort(saved.Remote) != nil {
			return nil, fmt.Errorf("invalid tunnel %q", saved.ID)
		}

		t := &Tunnel{ID: saved.ID, UUID: saved.UUID, LocalPort: saved.Local, RemotePort: saved.Remote, connection: c, Status: StatusTunnelStopped}
		if saved.Enabled {
			t.Status = StatusTunnelWaiting
		}

		c.tunnels[t.UUID] = t
	}

	return c, nil
}

// Restore 仅在取得 daemon 锁后、开始接收 IPC 请求前调用。
func (m *Manager) Restore(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	loaded := make(map[string]*Connection)
	seen := make(map[string]bool)

	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}

		if !e.Type().IsRegular() {
			return fmt.Errorf("expected regular file: %s", e.Name())
		}

		c, err := readConfig(filepath.Join(dir, e.Name()))
		if err != nil {
			return fmt.Errorf("load %s: %w", e.Name(), err)
		}

		for id := range c.tunnels {
			if seen[id] {
				return fmt.Errorf("duplicate tunnel UUID %s", id)
			}

			seen[id] = true
		}

		loaded[c.UUID] = c
	}

	m.directory = dir
	m.connections = loaded

	for _, c := range loaded {
		if c.enabled {
			c.launch(nil)
		}
	}

	return nil
}

func (m *Manager) Remove(c *Connection) error {
	m.mu.Lock()
	c.mu.Lock()

	if m.connections[c.UUID] != c {
		c.mu.Unlock()
		m.mu.Unlock()

		return errors.New("connection not found")
	}

	if c.file != "" {
		if err := os.Remove(c.file); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.mu.Unlock()
			m.mu.Unlock()

			return err
		}
	}

	c.removed = true
	delete(m.connections, c.UUID)

	c.mu.Unlock()
	m.mu.Unlock()

	c.Stop()
	return nil
}
