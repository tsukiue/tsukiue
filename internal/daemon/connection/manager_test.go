package connection

import (
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	m := NewManager()
	first := &Connection{ID: "silent-moon", UUID: "first"}
	second := &Connection{ID: "silent-moon", UUID: "second"}
	unique := &Connection{ID: "gentle-river", UUID: "third"}
	for _, c := range []*Connection{first, second, unique} {
		m.connections[c.UUID] = c
	}
	for ref, want := range map[string]*Connection{"gentle-river": unique, "second": second} {
		if got, err := m.Resolve(ref); err != nil || got != want {
			t.Fatalf("Resolve(%q) = %v, %v", ref, got, err)
		}
	}
	for ref, msg := range map[string]string{"silent-moon": "first, second", "unknown": "not found"} {
		if got, err := m.Resolve(ref); got != nil || err == nil || !strings.Contains(err.Error(), msg) {
			t.Fatalf("Resolve(%q) = %v, %v", ref, got, err)
		}
	}
}

func TestGlobalTunnelLookup(t *testing.T) {
	m := NewManager()
	for _, id := range []string{"alice", "bob"} {
		c := &Connection{ID: id, UUID: id, tunnels: make(map[string]*Tunnel)}
		c.tunnels[id+"-uuid"] = &Tunnel{ID: "shared", UUID: id + "-uuid", Status: StatusTunnelWaiting}
		m.connections[id] = c
	}
	if _, err := m.TunnelAction("shared", "stop", "immediate", 0); err == nil || !strings.Contains(err.Error(), "alice-uuid, bob-uuid") {
		t.Fatalf("expected ambiguity: %v", err)
	}
	info, err := m.TunnelAction("bob-uuid", "stop", "immediate", 0)
	if err != nil || info.ConnectionID != "bob" || info.Status != StatusTunnelStopped {
		t.Fatal(info, err)
	}
	if _, err := m.TunnelAction("bob-uuid", "remove", "", 0); err != nil {
		t.Fatal(err)
	}
	info, err = m.TunnelAction("shared", "show", "", 0)
	if err != nil || info.ConnectionID != "alice" || info.Status != StatusTunnelWaiting {
		t.Fatal(info, err)
	}
	if _, err := m.TunnelAction("bob-uuid", "show", "", 0); err == nil {
		t.Fatal("removed tunnel still found")
	}
}
