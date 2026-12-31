package connection

import (
	"fmt"
	"github.com/google/uuid"
	"tsukiue/internal/identifier"
)

type RenameResult struct {
	Previous string `json:"previous_id"`
	ID       string `json:"id"`
	UUID     string `json:"uuid"`
}

func (c *Connection) Name() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ID
}

// 连接名称同时用于 Manager 查找和 Connection 快照，写入时同时持有两把锁。
func (m *Manager) RenameConnection(ref, name string) (RenameResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.resolveLocked(ref)
	if err != nil {
		return RenameResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.renameLocked(&c.ID, c.UUID, name)
}

func (m *Manager) RenameTunnel(ref, name string) (RenameResult, error) {
	m.tunnelMu.Lock()
	defer m.tunnelMu.Unlock()
	c, t, err := m.resolveTunnel(ref)
	if err != nil {
		return RenameResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.renameLocked(&t.ID, t.UUID, name)
}

func (c *Connection) renameLocked(id *string, key, name string) (RenameResult, error) {
	if err := identifier.Validate(name); err != nil {
		return RenameResult{}, err
	}
	if uuid.Validate(name) == nil && len(name) == 36 {
		return RenameResult{}, fmt.Errorf("ID cannot be a UUID")
	}
	result := RenameResult{Previous: *id, ID: name, UUID: key}
	if *id == name {
		return result, nil
	}
	*id = name
	if err := c.saveLocked(); err != nil {
		*id = result.Previous
		return RenameResult{}, err
	}
	return result, nil
}
