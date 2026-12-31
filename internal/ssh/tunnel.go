package ssh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"

	"github.com/charmbracelet/log"
	"golang.org/x/crypto/ssh"
)

// 启动一个 Tunnel 服务
// 每次运行只会启动一个服务直到出现错误
func StartLocalTunnel(
	ctx context.Context,
	client *ssh.Client,
	localPort, remotePort int,
	slots chan struct{},
	dialWG *sync.WaitGroup,
	drain <-chan struct{},
) error {
	return ServeLocalTunnel(ctx, client, localPort, remotePort, slots, dialWG, drain, func(addr net.Addr) {
		fmt.Printf("Local listening on %s\n", addr)
	})
}

// ServeLocalTunnel 在监听成功后通知调用方。
func ServeLocalTunnel(ctx context.Context, client *ssh.Client, localPort, remotePort int,
	slots chan struct{}, dialWG *sync.WaitGroup, drain <-chan struct{}, ready func(net.Addr)) error {
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx) // tunnelCtx

	// 必须先 cancel 再 Wait，goroutine 要靠 ctx 退出，反过来会死锁
	// graceful 退出路径已经提前 Wait 过已有连接，这里主要是给 cancelled / 错误路径收尾
	defer func() {
		cancel()
		wg.Wait()
	}()

	localAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort))
	remoteAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(remotePort))

	localListener, err := net.Listen("tcp", localAddr)

	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", localAddr, err)
	}

	ready(localListener.Addr())

	// Accept 不感知 ctx，只能通过关闭 Listener 来打断它
	wg.Go(func() {
		select {
		case <-ctx.Done():
		case <-drain:
		}

		log.Debug("Closing tunnel listener", "local", localAddr, "remote", remoteAddr, "canceled", ctx.Err() != nil)
		localListener.Close()
	})

	drained := func() bool {
		select {
		case <-drain:
			return true
		default:
			return false
		}
	}

	for {
		localConn, err := localListener.Accept()

		if err != nil {
			// Context 取消会关闭 Listener，属于主动退出
			if ctx.Err() != nil {
				return nil
			}

			// 只有 Listener 被关闭且 drain 已触发才是优雅退出，
			// 避免 drain 期间的真实网络错误被忽略
			if errors.Is(err, net.ErrClosed) && drained() {
				break
			}

			return fmt.Errorf("failed to accept a connection in local listener: %w", err)
		}

		// drain 后 Accept 恰好返回的连接不再接管，直接关闭
		if drained() {
			localConn.Close()
			break
		}

		wg.Go(func() {
			peer := localConn.RemoteAddr().String()
			log.Debug("Accepted tunnel connection", "peer", peer, "remote", remoteAddr)
			err := handleConnection(ctx, client, localConn, remoteAddr, slots, dialWG)

			if err != nil {
				log.Warn("Tunnel forwarding failed", "peer", peer, "remote", remoteAddr, "err", err)
			} else {
				log.Debug("Tunnel connection closed", "peer", peer, "remote", remoteAddr)
			}
		})
	}

	log.Debug("Draining tunnel connections", "local", localAddr)
	wg.Wait()
	log.Debug("Tunnel drained", "local", localAddr)
	return nil
}
