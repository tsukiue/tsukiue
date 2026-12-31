package connection

import (
	"os"
	"path/filepath"
	"testing"

	"tsukiue/internal/identifier"
)

func TestSavedTunnelIntent(t *testing.T) {
	dir := t.TempDir()
	id := identifier.NewUUID()
	file := filepath.Join(dir, id+".json")
	cfg := Config{User: "test", Host: "localhost", Port: 22, AutoReconnect: true, Identity: filepath.Join(dir, "test key")}
	c := &Connection{ID: "silent-moon", UUID: id, config: cfg, file: file, state: "stopped", tunnels: make(map[string]*Tunnel)}
	m := NewManager()
	m.connections[id] = c
	if err := c.Disable(); err != nil {
		t.Fatal(err)
	}
	first, err := m.CreateNamedTunnel(id, "web-server", 8080, 80)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.CreateTunnel(id, 8081, 81)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.TunnelAction(second.UUID, "stop", "immediate", 0); err != nil {
		t.Fatal(err)
	}
	m.Close()
	fresh := NewManager()
	if err := fresh.Restore(dir); err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	got, err := fresh.Resolve(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.state != "stopped" || got.config != cfg {
		t.Fatal("connection settings changed")
	}
	firstGot, err := fresh.TunnelAction(first.UUID, "show", "", 0)
	if err != nil || firstGot != first || firstGot.ID != "web-server" {
		t.Fatal(firstGot, err)
	}
	secondGot, err := fresh.TunnelAction(second.UUID, "show", "", 0)
	if err != nil || secondGot.Status != StatusTunnelStopped {
		t.Fatal(secondGot, err)
	}
	if err := fresh.Remove(got); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("configuration still present")
	}
	if err := got.Start(); err == nil {
		t.Fatal("stale connection restarted")
	}
}

func TestInvalidStore(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	if err := m.Restore(dir); err == nil {
		t.Fatal("accepted invalid configuration")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "{" {
		t.Fatal("damaged config overwritten")
	}
	c := &Connection{file: filepath.Join(dir, "missing", "test.json"), enabled: true, tunnels: make(map[string]*Tunnel)}
	m.connections["test"] = c
	if err := c.Disable(); err == nil || !c.enabled {
		t.Fatal("failed write changed enabled state")
	}
	if _, err := m.CreateTunnel("test", 8080, 80); err == nil || len(c.tunnels) != 0 {
		t.Fatal("failed write registered tunnel")
	}
}
