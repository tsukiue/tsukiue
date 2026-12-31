package ssh

import (
	"context"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/charmbracelet/log"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// 每次握手单独持有 Agent 连接，认证结束或请求取消时释放。
type agentAuth struct {
	ctx        context.Context
	socket     string
	conn       net.Conn
	stop       func() bool
	tried      bool
	filesTried bool
}

func (a *agentAuth) close() {
	if a.conn != nil {
		a.stop()
		a.conn.Close()
	}
}

// Agent 返回的 signer 在签名时仍要访问 socket，因此连接需要保留到握手结束。
func (a *agentAuth) signers() ([]ssh.Signer, error) {
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(a.ctx, "unix", a.socket)
	if err != nil {
		return nil, err
	}

	a.conn = conn
	a.stop = context.AfterFunc(a.ctx, func() { conn.Close() })

	// 快速探测 Agent，避免失效的 socket 长时间阻塞文件认证。
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		return nil, err
	}

	keys, err := agent.NewClient(conn).Signers()
	if err != nil {
		return nil, err
	}

	// 签名可能需要用户确认，给它比查询密钥列表更长的等待时间。
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, err
	}

	return keys, nil
}

// next 可能在同一次握手里被多次调用。Agent 和默认私钥各尝试一轮，
// 避免服务器拒绝密钥后重复提交同一组凭据。
func (a *agentAuth) next(auth *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
	if !slices.Contains(auth.AllowedMethods, "publickey") || a.filesTried || len(auth.PartialSuccessMethods) > 0 {
		return nil, nil
	}

	if !a.tried {
		a.tried = true
		keys, err := a.signers()
		if err == nil && len(keys) > 0 {
			log.Debug("Trying SSH Agent", "keys", len(keys))
			return ssh.PublicKeys(keys...), nil
		}

		log.Debug("SSH Agent unavailable or empty", "err", err)
	}

	if err := a.ctx.Err(); err != nil {
		return nil, err
	}

	// Agent 没有可用密钥或认证失败时，才读取默认私钥文件。
	a.filesTried = true
	log.Debug("Trying default SSH private keys")
	method, err := loadPrivateKey("")
	if err != nil {
		return nil, fmt.Errorf("SSH Agent authentication unavailable or unsuccessful: %w", err)
	}

	return method, nil
}
