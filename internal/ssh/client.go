package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/charmbracelet/log"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func CreateClient(ctx context.Context, path, user, host string, port int) (*ssh.Client, error) {
	return CreateClientWithAgent(ctx, path, user, host, port, os.Getenv("SSH_AUTH_SOCK"))
}

// CreateClientWithAgent 使用调用方指定的 Agent。显式指定私钥时只使用该文件。
func CreateClientWithAgent(ctx context.Context, path, user, host string, port int, socket string) (*ssh.Client, error) {
	address := net.JoinHostPort(host, strconv.Itoa(port))

	if path != "" || socket == "" {
		config, err := CreateClientConfig(path, user, address)
		if err != nil {
			return nil, fmt.Errorf("failed to create client config: %w", err)
		}

		return dialWithTimeout(ctx, address, config)
	}

	config, err := hostConfig(user, address)
	if err != nil {
		return nil, fmt.Errorf("failed to create client config: %w", err)
	}

	auth := &agentAuth{ctx: ctx, socket: socket}
	defer auth.close()

	config.AuthCallback = auth.next

	return dialWithTimeout(ctx, address, config)
}

// CreateClientConfig 构造使用本地私钥认证的 SSH 配置。
func CreateClientConfig(path, user, addr string) (*ssh.ClientConfig, error) {
	method, err := loadPrivateKey(path)
	if err != nil {
		return nil, fmt.Errorf("failed to load private key: %w", err)
	}

	config, err := hostConfig(user, addr)
	if err != nil {
		return nil, err
	}

	config.Auth = []ssh.AuthMethod{method}
	return config, nil
}

// 两种认证方式共用相同的主机密钥校验规则。
func hostConfig(user, addr string) (*ssh.ClientConfig, error) {
	callback, err := loadKnownHosts()
	if err != nil {
		return nil, fmt.Errorf("failed to load known_hosts: %w", err)
	}

	log.Debug("Looking up SSH host keys", "address", addr)
	hostKeys, err := lookupHostKeys(addr, callback)
	if err != nil {
		return nil, fmt.Errorf("failed to find known key for %s: %w", addr, err)
	}

	algorithms, err := selectHostKeyAlgorithms(hostKeys)
	if err != nil {
		return nil, fmt.Errorf("failed to select host key algorithms: %w", err)
	}

	log.Debug("Selected SSH host key algorithms", "address", addr, "knownKeys", len(hostKeys), "algorithms", algorithms)
	return &ssh.ClientConfig{
		User:              user,
		HostKeyCallback:   callback,
		HostKeyAlgorithms: algorithms,
		Timeout:           10 * time.Second,
	}, nil
}

func lookupHostKeys(addr string, callback ssh.HostKeyCallback) ([]knownhosts.KnownKey, error) {
	ed25519PublicKey, _, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		return nil, fmt.Errorf("failed to generate ed25519 key: %w", err)
	}

	publicKey, err := ssh.NewPublicKey(ed25519PublicKey)

	if err != nil {
		return nil, fmt.Errorf("failed to create a ssh public key: %w", err)
	}

	err = callback(addr, &net.TCPAddr{}, publicKey)

	var keyErr *knownhosts.KeyError

	if err == nil {
		return nil, fmt.Errorf("unexpected match for temporary host key")
	}

	if !errors.As(err, &keyErr) {
		return nil, err
	}

	if len(keyErr.Want) == 0 {
		return nil, err
	}

	return keyErr.Want, nil
}

func hostKeyAlgorithms(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{
			ssh.KeyAlgoRSASHA256,
			ssh.KeyAlgoRSASHA512,
		}
	}

	return []string{key.Type()}
}

func selectHostKeyAlgorithms(keys []knownhosts.KnownKey) ([]string, error) {
	candidates := make(map[string]struct{})

	for _, knownKey := range keys {
		algorithms := hostKeyAlgorithms(knownKey.Key)

		for _, algorithm := range algorithms {
			candidates[algorithm] = struct{}{}
		}
	}

	var algorithms []string

	for _, algorithm := range ssh.SupportedAlgorithms().HostKeys {
		if _, ok := candidates[algorithm]; ok {
			algorithms = append(algorithms, algorithm)
		}
	}

	if len(algorithms) == 0 {
		return nil, fmt.Errorf("no supported host key algorithms")
	}

	return algorithms, nil
}

// 处理 ssh.Dial 的超时问题，ssh 并不存在 DialTimeout 函数，
// 所以需要手动处理。handshake 和 TCP connection 采用共用的
func dialWithTimeout(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	if config.Timeout < 0 {
		return nil, fmt.Errorf("invalid ssh connection timeout")
	}

	timeout := config.Timeout
	if config.Timeout == 0 {
		timeout = 10 * time.Second
	}

	deadline := time.Now().Add(timeout)

	// 通过 net.Dialer 创建一个存在 Deadline 的建立器
	d := net.Dialer{
		Deadline: deadline,
	}

	log.Debug("Dialing SSH server", "address", address, "timeout", timeout)
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}

	// conn.SetDeadline 并不一定创建成功，例如连接已经关闭等等
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() {
		conn.Close()
	})

	log.Debug("Starting SSH handshake", "address", address)
	c, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if !stop() {
		if err == nil {
			c.Close()
		}

		log.Debug("SSH handshake canceled", "address", address, "err", ctx.Err())
		return nil, ctx.Err()
	}

	if err != nil {
		return nil, fmt.Errorf("SSH handshake with %s failed: %w", address, err)
	}

	// 握手完成后清除 deadline，防止影响后续正常的隧道读写
	if err := conn.SetDeadline(time.Time{}); err != nil {
		// 这里只用关闭 NewClientConn 返回的新 conn `c`，
		// 这个新 conn 已经接管了 d.Dial 的 conn，关闭它同样也会关闭原有的 d.Dial -> conn
		c.Close()
		return nil, err
	}

	log.Debug("SSH handshake completed", "address", address)
	return ssh.NewClient(c, chans, reqs), nil
}

func loadKnownHosts() (ssh.HostKeyCallback, error) {
	homeDir, err := os.UserHomeDir()

	if err != nil {
		return nil, fmt.Errorf("failed to read home dir: %w", err)
	}

	knownhostsFile := filepath.Join(homeDir, ".ssh", "known_hosts")

	log.Debug("Loading SSH known hosts", "path", knownhostsFile)
	callback, err := knownhosts.New(knownhostsFile)

	if err != nil {
		return nil, fmt.Errorf("failed to create a host key callback: %w", err)
	}

	return callback, nil
}

// 获取 Private Key，如果 path 为空就尝试获取默认路径
// 例如 .ssh 目录下的 id_ed25519、id_ecdsa、id_rsa
func loadPrivateKey(path string) (ssh.AuthMethod, error) {
	if path != "" {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("check identity file: %w", err)
		}

		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("identity must be a regular file: %s", path)
		}
	}

	paths := []string{path}

	if path == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to read home dir: %w", err)
		}

		sshDir := filepath.Join(homeDir, ".ssh")
		paths = []string{
			filepath.Join(sshDir, "id_ed25519"),
			filepath.Join(sshDir, "id_ecdsa"),
			filepath.Join(sshDir, "id_rsa"),
		}
	}

	var signers []ssh.Signer
	var failures []error

	for _, keyPath := range paths {
		data, err := os.ReadFile(keyPath)
		if err != nil {
			failures = append(failures, fmt.Errorf("failed to read private key %s: %w", keyPath, err))
			continue
		}

		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			failures = append(failures, fmt.Errorf("failed to parse private key %s: %w", keyPath, err))
			continue
		}

		signers = append(signers, signer)
	}

	if len(signers) == 0 {
		return nil, fmt.Errorf("no usable SSH private key: %w", errors.Join(failures...))
	}

	log.Debug("Loaded SSH signing keys", "count", len(signers))
	return ssh.PublicKeys(signers...), nil
}
