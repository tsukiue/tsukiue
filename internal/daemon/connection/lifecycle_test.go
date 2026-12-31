package connection

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSessionLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	server := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, public ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(public.Marshal(), signer.PublicKey().Marshal()) {
			return nil, fmt.Errorf("unexpected key")
		}
		return nil, nil
	}}
	server.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	line := knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey())
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sessions := make(chan *ssh.ServerConn, 8)
	go func() {
		for {
			tcp, err := listener.Accept()
			if err != nil {
				return
			}
			peer, channels, requests, err := ssh.NewServerConn(tcp, server)
			if err == nil {
				go ssh.DiscardRequests(requests)
				go echoChannels(channels)
				sessions <- peer
			}
		}
	}()
	next := func(t *testing.T) *ssh.ServerConn {
		t.Helper()
		select {
		case peer := <-sessions:
			return peer
		case <-time.After(3 * time.Second):
			t.Fatal("expected SSH connection")
			return nil
		}
	}
	t.Run("SSH Agent", func(t *testing.T) {
		testAgent(t, Config{User: "test", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}, key, filepath.Join(dir, "id_ed25519"), func() { next(t) })
	})
	stateDir := t.TempDir()
	manager := NewManager()
	if err := manager.Restore(stateDir); err != nil {
		t.Fatal(err)
	}
	cfg := Config{User: "test", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}
	original, err := manager.ConnectNamed(t.Context(), "production", cfg)
	if err != nil {
		t.Fatal(err)
	}
	next(t)
	manager.Close()
	restored := NewManager()
	if err := restored.Restore(stateDir); err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	next(t)
	recovered, err := restored.Resolve(original.UUID)
	if err != nil || recovered.ID != "production" {
		t.Fatalf("could not restore connection: %v", err)
	}
	restored.Close()

	for _, auto := range []bool{false, true} {
		c := &Connection{config: Config{User: "test", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, AutoReconnect: auto},
			tunnels: map[string]*Tunnel{"a": {ID: "a", Status: StatusTunnelWaiting}, "b": {ID: "b", Status: StatusTunnelStopped}}}
		if auto {
			c.config.Identity = filepath.Join(home, "custom key")
			if err := os.Rename(filepath.Join(dir, "id_ed25519"), c.config.Identity); err != nil {
				t.Fatal(err)
			}
		} else {
			cfg := c.config
			cfg.Identity = filepath.Join(home, "missing")
			if client, err := cfg.dial(t.Context()); err == nil {
				client.Close()
				t.Fatal("explicit missing identity fell back to the default key")
			}
		}
		defer c.Stop()
		check := func(state string, tunnel StatusTunnel) {
			t.Helper()
			deadline := time.Now().Add(3 * time.Second)
			for {
				got, _, why, ts := c.Snapshot()
				if got == state && ts[0].Status == tunnel && ts[1].Status == StatusTunnelStopped {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("wanted %s/%s, got %s/%s/%s: %s", state, tunnel, got, ts[0].Status, ts[1].Status, why)
				}
				time.Sleep(time.Millisecond * 5)
			}
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		peer := next(t)
		check("connected", StatusTunnelRunning)
		checkForwarding(t, c)
		peer.Close()
		if auto {
			next(t)
			check("connected", StatusTunnelRunning)
		} else {
			check("disconnected", StatusTunnelWaiting)
		}
		c.Stop()
		check("stopped", StatusTunnelWaiting)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		peer = next(t)
		check("connected", StatusTunnelRunning)
		if auto {
			listener.Close()
			peer.Close()
			check("reconnecting", StatusTunnelWaiting)
		}
		c.Stop()
		check("stopped", StatusTunnelWaiting)
	}
}

func echoChannels(channels <-chan ssh.NewChannel) {
	for request := range channels {
		channel, requests, err := request.Accept()
		if err != nil {
			continue
		}
		go ssh.DiscardRequests(requests)
		go func() {
			defer channel.Close()
			io.Copy(channel, channel)
		}()
	}
}

func checkForwarding(t *testing.T, c *Connection) {
	t.Helper()
	m := NewManager()
	m.connections["parent"] = c
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr()
	probe.Close()
	info, err := m.CreateTunnel("parent", addr.(*net.TCPAddr).Port, 3000)
	if err != nil || info.Status != StatusTunnelRunning {
		t.Fatal(info, err)
	}
	stream, err := net.DialTimeout("tcp", addr.String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(3 * time.Second))
	echo := func() {
		if _, err := io.WriteString(stream, "hello"); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 5)
		if _, err := io.ReadFull(stream, data); err != nil || string(data) != "hello" {
			t.Fatal(string(data), err)
		}
	}
	echo()
	if _, err := m.RenameConnection("parent", "new-parent"); err != nil {
		t.Fatal(err)
	}
	renamed, err := m.RenameTunnel(info.UUID, "new-tunnel")
	if err != nil || renamed.UUID != info.UUID {
		t.Fatal(renamed, err)
	}
	info.ID = renamed.ID
	echo()

	if _, err := m.TunnelAction(info.ID, "stop", "graceful", 0); err != nil {
		t.Fatal(err)
	}
	echo()
	info, err = m.TunnelAction(info.UUID, "stop", "immediate", 0)
	if err != nil || info.Status != StatusTunnelStopped {
		t.Fatal(info, err)
	}
	info, err = m.TunnelAction(info.ID, "start", "", 0)
	if err != nil || info.Status != StatusTunnelRunning {
		t.Fatal(info, err)
	}
	if _, err := m.TunnelAction(info.UUID, "remove", "", 0); err != nil {
		t.Fatal(err)
	}
}
