package connection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	transport "tsukiue/internal/ssh"

	"github.com/charmbracelet/log"
	"golang.org/x/crypto/ssh"
)

// Start 启动一次手动连接，后续意外掉线才应用自动重连策略。
func (c *Connection) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.done != nil {
		return fmt.Errorf("connection is %s", c.state)
	}

	if err := c.setEnabledLocked(true); err != nil {
		return err
	}
	c.launch(nil)
	return nil
}

// launch 在首次发布实例前或持锁时调用。每次运行只有一个协程负责更换 SSH 会话。
func (c *Connection) launch(client *ssh.Client) {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	c.lastError = ""
	c.state = "connecting"

	if client != nil {
		c.state = "connected"
	}

	go c.run(ctx, client)
}

func (c *Connection) setEnabledLocked(enabled bool) error {
	old := c.enabled
	c.enabled = enabled
	if err := c.saveLocked(); err != nil {
		c.enabled = old
		return err
	}
	return nil
}

// Disable 记录用户主动停止；daemon 退出时仅调用 Stop。
func (c *Connection) Disable() error {
	c.mu.Lock()
	if err := c.setEnabledLocked(false); err != nil {
		c.mu.Unlock()
		return err
	}
	c.stopLocked()
	return nil
}

func (c *Connection) Stop() {
	c.mu.Lock()
	c.stopLocked()
}

// stopLocked 在等待运行协程前释放锁。
func (c *Connection) stopLocked() {
	done := c.done

	if done == nil {
		c.state = "stopped"
		c.lastError = ""
		c.mu.Unlock()
		return
	}

	c.state = "stopping"
	c.cancel()
	c.mu.Unlock()
	<-done
}

func (c *Connection) run(ctx context.Context, client *ssh.Client) {
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.state = "disconnected"

		if ctx.Err() != nil {
			c.state = "stopped"
			c.lastError = ""
		}

		c.cancel()
		close(c.done)
		c.done = nil
		c.cancel = nil
	}()

	cfg := c.config
	retrying := client == nil && cfg.AutoReconnect
	delay := time.Second

	for {
		if client == nil {
			var err error
			client, err = cfg.dial(ctx)

			if err != nil {
				c.recordFailure(err)

				if !retrying || !retryable(err) {
					return
				}

				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}

				delay = min(2*delay, 30*time.Second)
				continue
			}
		}

		if ctx.Err() != nil {
			client.Close()
			return
		}

		err := c.serve(ctx, client)
		if ctx.Err() != nil {
			return
		}

		c.recordFailure(err)
		if !cfg.AutoReconnect {
			return
		}

		retrying = true
		delay = time.Second
		client = nil
		c.mu.Lock()

		if ctx.Err() == nil {
			c.state = "reconnecting"
		}

		c.mu.Unlock()
	}
}

func retryable(err error) bool {
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (c *Connection) recordFailure(err error) {
	if err == nil {
		err = io.EOF
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.state == "stopping" {
		return
	}

	c.lastError = err.Error()
	log.Warn("SSH session interrupted", "uuid", c.UUID, "err", err)
}

// 每个 SSH 会话独立管理转发任务，断线后先禁止新增任务再等待退出。
type session struct {
	ctx      context.Context
	client   *ssh.Client
	slots    chan struct{}
	workers  sync.WaitGroup
	channels sync.WaitGroup
}

func (c *Connection) serve(ctx context.Context, client *ssh.Client) error {
	sessionCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { client.Close() })
	active := &session{ctx: sessionCtx, client: client, slots: make(chan struct{}, 16)}
	c.mu.Lock()
	if ctx.Err() == nil {
		c.session = active
		c.state = "connected"
		c.lastError = ""
		for _, t := range c.tunnels {
			if t.Status == StatusTunnelWaiting || t.Status == StatusTunnelRunning {
				c.startTunnelLocked(t)
			}
		}
	}
	c.mu.Unlock()

	// 探测只属于当前 SSH 会话，重连前等待旧探测退出。
	keepaliveDone := make(chan error, 1)
	go func() {
		keepaliveDone <- keepAlive(sessionCtx, client, 30*time.Second, 30*time.Second)
	}()

	err := client.Wait()
	stop()
	c.mu.Lock()
	c.session = nil
	cancel()
	c.mu.Unlock()
	client.Close()
	active.workers.Wait()
	active.channels.Wait()

	if probeErr := <-keepaliveDone; probeErr != nil {
		return probeErr
	}

	return err
}

type tunnelRun struct {
	cancel context.CancelFunc
	drain  chan struct{}
	ready  chan struct{}
	done   chan struct{}
}

func (c *Connection) startTunnelLocked(t *Tunnel) {
	active := c.session
	if active == nil || c.state != "connected" {
		t.Status = StatusTunnelWaiting
		return
	}
	ctx, cancel := context.WithCancel(active.ctx)
	run := &tunnelRun{cancel: cancel, drain: make(chan struct{}), ready: make(chan struct{}), done: make(chan struct{})}
	t.run = run
	t.Status = StatusTunnelStarting
	active.workers.Go(func() {
		defer cancel()
		c.runTunnel(ctx, active, t, run)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case t.Status == StatusTunnelStopping:
			t.Status = StatusTunnelStopped
		case active.ctx.Err() != nil:
			t.Status = StatusTunnelWaiting
		default:
			t.Status = StatusTunnelDisconnected
		}
		t.run = nil
		close(run.done)
	})
}

func (c *Connection) runTunnel(ctx context.Context, active *session, t *Tunnel, run *tunnelRun) {
	delay := time.Second
	ready := run.ready
	for ctx.Err() == nil {
		err := transport.ServeLocalTunnel(ctx, active.client, t.LocalPort, t.RemotePort, active.slots, &active.channels, run.drain, func(net.Addr) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if ctx.Err() == nil && t.Status != StatusTunnelStopping {
				t.Status = StatusTunnelRunning
				delay = time.Second
				if ready != nil {
					close(ready)
					ready = nil
				}
			}
		})
		c.mu.Lock()
		if ctx.Err() != nil || t.Status == StatusTunnelStopping {
			c.mu.Unlock()
			return
		}
		if !c.config.AutoReconnect {
			c.mu.Unlock()
			log.Warn("Tunnel disconnected", "uuid", t.UUID, "err", err)
			return
		}
		t.Status = StatusTunnelReconnecting
		if ready != nil {
			close(ready)
			ready = nil
		}
		c.mu.Unlock()
		log.Warn("Retrying tunnel listener", "uuid", t.UUID, "delay", delay, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-run.drain:
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, 30*time.Second)
	}
}
