package connection

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh/agent"
)

func testAgent(t *testing.T, cfg Config, key ed25519.PrivateKey, identity string, consumeSession func()) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket fixture")
	}

	dir, err := os.MkdirTemp("", "tsa")
	if err != nil {
		t.Fatal(err)
	}

	defer os.RemoveAll(dir)
	cfg.AgentSocket = filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", cfg.AgentSocket)
	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()
	ring := agent.NewKeyring()
	var calls atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			calls.Add(1)
			agent.ServeAgent(ring, conn)
			conn.Close()
		}
	}()
	dial := func(cfg Config, success bool) {
		t.Helper()
		client, err := cfg.dial(t.Context())
		if client != nil {
			client.Close()
			consumeSession()
		}

		if (err == nil) != success {
			t.Fatalf("expected success=%t, got %v", success, err)
		}
	}

	if err := ring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}

	// 暂时移走默认私钥，确认认证成功只能来自 Agent。
	moved := identity + ".saved"
	if err := os.Rename(identity, moved); err != nil {
		t.Fatal(err)
	}

	dial(cfg, true)

	disabled := cfg
	disabled.NoAgent = true
	dial(disabled, false)

	explicit := cfg
	explicit.Identity = identity
	dial(explicit, false)
	if calls.Load() != 1 {
		t.Fatal("unexpected agent access")
	}

	// 恢复默认私钥，分别覆盖 Agent 为空、密钥被拒绝和 socket 不存在的情况。
	if err := os.Rename(moved, identity); err != nil {
		t.Fatal(err)
	}

	if err := ring.RemoveAll(); err != nil {
		t.Fatal(err)
	}

	dial(cfg, true)

	_, wrong, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	if err := ring.Add(agent.AddedKey{PrivateKey: wrong}); err != nil {
		t.Fatal(err)
	}

	dial(cfg, true)

	cfg.AgentSocket += ".missing"
	dial(cfg, true)
}
