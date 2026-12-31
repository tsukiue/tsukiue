package connection

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestKeepAlive(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}

	server := &ssh.ServerConfig{NoClientAuth: true}
	server.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	requests := make(chan *ssh.Request, 4)
	go func() {
		tcp, err := listener.Accept()
		if err != nil {
			return
		}
		defer tcp.Close()

		peer, _, incoming, err := ssh.NewServerConn(tcp, server)
		if err != nil {
			return
		}
		defer peer.Close()

		for req := range incoming {
			select {
			case requests <- req:
			case <-t.Context().Done():
				return
			}
		}
	}()

	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()),
		Timeout:         time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- keepAlive(ctx, client, 5*time.Millisecond, 500*time.Millisecond)
	}()

	// 先拒绝、再接受，确认两种响应都允许继续探测。
	for _, accepted := range []bool{false, true} {
		select {
		case req := <-requests:
			if req.Type != "keepalive@openssh.com" || !req.WantReply {
				t.Fatalf("unexpected request: %v", req)
			}
			if err := req.Reply(accepted, nil); err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("missing keepalive request")
		}
	}

	// 第三次故意不响应，验证探测会主动结束 SSH 会话。
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected timeout, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("keepalive did not time out")
	}

	closed := make(chan struct{})
	go func() {
		client.Wait()
		close(closed)
	}()

	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("SSH session still open")
	}
}
