package util

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSHClient wraps the SSH client connection
type SSHClient struct {
	client  *ssh.Client
	parents []*SSHClient
	route   []SSHRouteHop
	done    <-chan struct{}
	closed  atomic.Bool
}

type SSHRouteHop struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

func (c *SSHClient) Route() []SSHRouteHop {
	return append([]SSHRouteHop(nil), c.route...)
}

// SSHConfig 包含 SSH 连接的所有配置选项
type SSHConfig struct {
	Host               string
	Port               int
	User               string
	Password           string
	KeyPath            string
	KeyPassphrase      string
	UseSSHAgent        bool
	ProxyJump          []SSHConfig
	Timeout            time.Duration
	StrictHostKeyCheck bool
	TrustOnFirstUse    bool // Record an unknown key before authenticating; reject changes.
	KnownHostsPath     string
	TrustedFingerprint string // 可选: 信任的指纹
	DialContext        func(context.Context, string, string) (net.Conn, error)
}

func (c SSHConfig) dial(ctx context.Context, addr string) (net.Conn, error) {
	if c.DialContext != nil {
		return c.DialContext(ctx, "tcp", addr)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
}

// NewSSHClient creates a new SSH client with the given credentials
func NewSSHClient(host string, port int, user, password, keyPath string, timeout time.Duration) (*SSHClient, error) {
	// 向后兼容: 默认启用严格主机密钥检查
	return NewSSHClientWithConfig(SSHConfig{
		Host:               host,
		Port:               port,
		User:               user,
		Password:           password,
		KeyPath:            keyPath,
		Timeout:            timeout,
		StrictHostKeyCheck: true,
	})
}

// NewSSHClientWithConfig 使用完整配置创建 SSH 客户端
func NewSSHClientWithConfig(config SSHConfig) (*SSHClient, error) {
	return NewSSHClientWithContext(context.Background(), config)
}
func NewSSHClientWithContext(ctx context.Context, config SSHConfig) (*SSHClient, error) {
	if config.Timeout <= 0 {
		config.Timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, config.Timeout)
	defer cancel()
	dial, parents, err := openSSHRoute(ctx, config)
	if err != nil {
		return nil, err
	}
	config.DialContext = dial
	target, err := dialSSH(ctx, config)
	if err != nil {
		closeSSHParents(parents)
		return nil, err
	}
	target.parents = parents
	for _, hop := range config.ProxyJump {
		target.route = append(target.route, SSHRouteHop{Host: hop.Host, Port: hop.Port, User: hop.User})
	}
	target.route = append(target.route, SSHRouteHop{Host: config.Host, Port: config.Port, User: config.User})
	if len(parents) != 0 {
		go func() {
			<-target.done
			closeSSHParents(parents)
		}()
	}
	return target, nil
}

func closeSSHParents(parents []*SSHClient) {
	for i := len(parents) - 1; i >= 0; i-- {
		_ = parents[i].Close()
	}
}

func openSSHRoute(ctx context.Context, config SSHConfig) (func(context.Context, string, string) (net.Conn, error), []*SSHClient, error) {
	dial := config.DialContext
	var parents []*SSHClient
	for i, hop := range config.ProxyJump {
		hop.Timeout, hop.DialContext = config.Timeout, dial
		hop.StrictHostKeyCheck, hop.TrustOnFirstUse = true, false
		jump, err := dialSSH(ctx, hop)
		if err != nil {
			closeSSHParents(parents)
			return nil, nil, fmt.Errorf("proxy jump %d: %w", i+1, err)
		}
		parents = append(parents, jump)
		dial = jump.client.DialContext
	}
	return dial, parents, nil
}

func sshAuth(ctx context.Context, config SSHConfig) ([]ssh.AuthMethod, func(), error) {
	password, err := Decrypt(config.Password, VaultPassword())
	if err != nil {
		return nil, nil, fmt.Errorf("decrypt SSH password: %w", err)
	}
	var localSigner ssh.Signer
	if config.KeyPath != "" {
		key, err := os.ReadFile(config.KeyPath)
		if err != nil {
			return nil, nil, fmt.Errorf("read SSH private key: %w", err)
		}
		localSigner, err = ssh.ParsePrivateKey(key)
		var encrypted *ssh.PassphraseMissingError
		if errors.As(err, &encrypted) {
			if config.KeyPassphrase == "" {
				return nil, nil, errors.New("SSH private key is encrypted; configure key_passphrase")
			}
			passphrase, decryptErr := Decrypt(config.KeyPassphrase, VaultPassword())
			if decryptErr != nil {
				return nil, nil, fmt.Errorf("decrypt SSH key passphrase: %w", decryptErr)
			}
			localSigner, err = ssh.ParsePrivateKeyWithPassphrase(key, []byte(passphrase))
		}
		if err != nil {
			return nil, nil, fmt.Errorf("parse SSH private key: %w", err)
		}
	}

	var auth []ssh.AuthMethod
	cleanup := func() {}
	if config.UseSSHAgent {
		conn, err := dialSSHAgent(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to SSH agent: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		cleanup = func() { stop(); _ = conn.Close() }
		client := agent.NewClient(conn)
		signers, err := client.Signers()
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("list SSH agent keys: %w", err)
		}
		if localSigner != nil {
			signers = append([]ssh.Signer{localSigner}, signers...)
		}
		if len(signers) > 0 {
			auth = append(auth, ssh.PublicKeys(signers...))
		}
	} else if localSigner != nil {
		auth = append(auth, ssh.PublicKeys(localSigner))
	}
	if password != "" {
		auth = append(auth, ssh.Password(password), ssh.KeyboardInteractive(func(_, _ string, questions []string, echo []bool) ([]string, error) {
			if len(questions) != 1 || len(echo) != 1 || echo[0] || !strings.Contains(strings.ToLower(questions[0]), "password") {
				return nil, errors.New("SSH requires interactive authentication")
			}
			return []string{password}, nil
		}))
	}
	if len(auth) == 0 {
		cleanup()
		return nil, nil, errors.New("no authentication method provided")
	}
	return auth, cleanup, nil
}

func dialSSH(ctx context.Context, config SSHConfig) (*SSHClient, error) {
	authMethods, cleanup, err := sshAuth(ctx, config)
	if err != nil {
		return nil, &sshStageError{"credentials", err}
	}
	defer cleanup()

	// 配置主机密钥回调
	var hostKeyCallback ssh.HostKeyCallback

	if config.StrictHostKeyCheck {
		check, err := loadKnownHosts(config.KnownHostsPath)
		if err != nil {
			return nil, &sshStageError{"host_key", err}
		}
		hostKeyCallback = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			fingerprint := ssh.FingerprintSHA256(key)
			if config.TrustedFingerprint != "" && fingerprint != config.TrustedFingerprint {
				return fmt.Errorf("host key fingerprint mismatch: expected %s, got %s", config.TrustedFingerprint, fingerprint)
			}
			err := check(hostname, remote, key)
			if isUnknownHost(err) {
				if config.TrustOnFirstUse {
					return recordUnknownHostKey(config.Host, config.Port, remote, key, config.KnownHostsPath)
				}
				return &UnknownHostKeyError{Fingerprint: fingerprint, KeyType: key.Type(), cause: err}
			}
			var keyErr *knownhosts.KeyError
			if config.TrustOnFirstUse && errors.As(err, &keyErr) {
				return fmt.Errorf("SSH host key changed; verify the server and update known_hosts: %w", err)
			}
			return err
		}
	} else {
		// 禁用主机密钥验证（仅用于测试或受信任网络）
		hostKeyCallback = ssh.InsecureIgnoreHostKey()
	}
	checkHostKey := hostKeyCallback

	sshConfig := &ssh.ClientConfig{
		User: config.User,
		Auth: authMethods,
		HostKeyCallback: func(host string, addr net.Addr, key ssh.PublicKey) error {
			if err := checkHostKey(host, addr, key); err != nil {
				return &sshStageError{"host_key", err}
			}
			return nil
		},
		Timeout: config.Timeout,
		// 使用现代安全算法
		Config: ssh.Config{
			Ciphers: []string{
				"chacha20-poly1305@openssh.com",
				"aes256-gcm@openssh.com",
				"aes128-gcm@openssh.com",
				"aes256-ctr",
				"aes192-ctr",
				"aes128-ctr",
			},
			MACs: []string{
				"hmac-sha2-512-etm@openssh.com",
				"hmac-sha2-256-etm@openssh.com",
				"hmac-sha2-512",
				"hmac-sha2-256",
			},
			KeyExchanges: []string{
				"curve25519-sha256",
				"curve25519-sha256@libssh.org",
				"ecdh-sha2-nistp521",
				"ecdh-sha2-nistp384",
				"ecdh-sha2-nistp256",
				"diffie-hellman-group14-sha256",
			},
		},
	}

	addr := net.JoinHostPort(config.Host, fmt.Sprintf("%d", config.Port))

	// 创建 SSH 客户端
	raw, err := config.dial(ctx, addr)
	if err != nil {
		return nil, &sshStageError{sshDialStage(err, config.DialContext != nil), err}
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	cc, chans, reqs, err := ssh.NewClientConn(raw, addr, sshConfig)
	stop()
	if ctx.Err() != nil {
		raw.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		raw.Close()
		return nil, &sshStageError{sshHandshakeStage(err), fmt.Errorf("SSH handshake failed: %w", err)}
	}
	client := ssh.NewClient(cc, chans, reqs)

	done := make(chan struct{})
	go func() { client.Wait(); close(done) }()
	return &SSHClient{client: client, done: done}, nil
}

// UnknownHostKeyError carries the server identity observed before authentication.
type UnknownHostKeyError struct {
	Fingerprint string
	KeyType     string
	cause       error
}

func (e *UnknownHostKeyError) Error() string { return e.cause.Error() }
func (e *UnknownHostKeyError) Unwrap() error { return e.cause }

func isUnknownHost(err error) bool {
	var keyErr *knownhosts.KeyError
	return errors.As(err, &keyErr) && len(keyErr.Want) == 0
}

func defaultKnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}

func loadKnownHosts(path string) (ssh.HostKeyCallback, error) {
	if path == "" {
		var err error
		path, err = defaultKnownHostsPath()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create known_hosts directory: %w", err)
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, fmt.Errorf("initialize known_hosts: %w", err)
	}
	return knownhosts.New(path)
}

var knownHostsWriteMu sync.Mutex

// TrustHostKey records an independently verified fingerprint for an unknown host.
func TrustHostKey(ctx context.Context, host string, port int, fingerprint string, timeout time.Duration) error {
	return (SSHConfig{Host: host, Port: port, Timeout: timeout}).TrustHostKey(ctx, fingerprint)
}

// TrustHostKey verifies the remote identity over the same route as an SSH connection.
func (c SSHConfig) TrustHostKey(ctx context.Context, fingerprint string) error {
	if !strings.HasPrefix(fingerprint, "SHA256:") {
		return fmt.Errorf("enter the verified SHA256 fingerprint")
	}
	key, remote, err := c.probeHostKey(ctx)
	if err != nil {
		return err
	}
	if ssh.FingerprintSHA256(key) != fingerprint {
		return fmt.Errorf("the verified fingerprint does not match the host")
	}
	return recordUnknownHostKey(c.Host, c.Port, remote, key, c.KnownHostsPath)
}

func recordUnknownHostKey(host string, port int, remote net.Addr, key ssh.PublicKey, path string) error {
	knownHostsWriteMu.Lock()
	defer knownHostsWriteMu.Unlock()
	check, err := loadKnownHosts(path)
	if err != nil {
		return err
	}
	err = check(net.JoinHostPort(host, fmt.Sprint(port)), remote, key)
	if err == nil {
		return nil
	}
	if !isUnknownHost(err) {
		return fmt.Errorf("known host key changed; verify and update the existing known_hosts entry: %w", err)
	}
	if err := AddKnownHost(host, port, key, path); err != nil {
		return fmt.Errorf("save SSH host key: %w", err)
	}
	return nil
}

// AddKnownHost 手动添加主机到 known_hosts
func AddKnownHost(host string, port int, publicKey ssh.PublicKey, knownHostsPath string) error {
	if knownHostsPath == "" {
		var err error
		knownHostsPath, err = defaultKnownHostsPath()
		if err != nil {
			return err
		}
	}

	// 确保目录存在
	if err := os.MkdirAll(filepath.Dir(knownHostsPath), 0700); err != nil {
		return err
	}

	// 读取现有内容
	content, err := os.ReadFile(knownHostsPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	// 检查是否已存在
	hostKey := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(host, fmt.Sprintf("%d", port)))}, publicKey)
	if strings.Contains(string(content), hostKey) {
		return nil // 已存在
	}

	// 追加新条目
	f, err := os.OpenFile(knownHostsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	prefix := ""
	if len(content) > 0 && content[len(content)-1] != '\n' {
		prefix = "\n"
	}
	_, err = f.WriteString(prefix + hostKey + "\n")
	return err
}

// HostKeyCheckResult records the pre-authentication host key status against known_hosts.
type HostKeyCheckResult struct {
	Status      string `json:"status"` // "trusted", "unknown", "mismatch"
	KeyType     string `json:"key_type,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Error       string `json:"error,omitempty"`
}

// CheckHostKey probes the target server public key over the configured route without
// authenticating to the target, then checks it against known_hosts.
func (c SSHConfig) CheckHostKey(ctx context.Context) (HostKeyCheckResult, error) {
	check, err := loadKnownHosts(c.KnownHostsPath)
	if err != nil {
		return HostKeyCheckResult{}, err
	}
	key, remote, err := c.probeHostKey(ctx)
	if err != nil {
		return HostKeyCheckResult{}, err
	}
	fingerprint := ssh.FingerprintSHA256(key)
	keyType := key.Type()
	err = check(net.JoinHostPort(c.Host, fmt.Sprint(c.Port)), remote, key)
	if err == nil {
		return HostKeyCheckResult{Status: "trusted", KeyType: keyType, Fingerprint: fingerprint}, nil
	}
	if isUnknownHost(err) {
		return HostKeyCheckResult{Status: "unknown", KeyType: keyType, Fingerprint: fingerprint}, nil
	}
	return HostKeyCheckResult{
		Status:      "mismatch",
		KeyType:     keyType,
		Fingerprint: fingerprint,
		Error:       err.Error(),
	}, nil
}

// GetHostKeyFingerprint 获取主机密钥指纹 (用于首次连接时的信任)
func GetHostKeyFingerprint(host string, port int, timeout time.Duration) (string, error) {
	key, _, err := (SSHConfig{Host: host, Port: port, Timeout: timeout}).probeHostKey(context.Background())
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(key), nil
}

func (c SSHConfig) probeHostKey(ctx context.Context) (ssh.PublicKey, net.Addr, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dial, parents, err := openSSHRoute(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	defer closeSSHParents(parents)
	c.DialContext = dial
	addr := net.JoinHostPort(c.Host, fmt.Sprintf("%d", c.Port))
	raw, err := c.dial(ctx, addr)
	if err != nil {
		return nil, nil, err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	var captured ssh.PublicKey
	config := &ssh.ClientConfig{User: "fingerprint-probe", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		captured = key
		return errors.New("fingerprint collected")
	}}
	_, _, _, err = ssh.NewClientConn(raw, addr, config)
	if captured != nil {
		return captured, raw.RemoteAddr(), nil
	}
	return nil, nil, fmt.Errorf("SSH fingerprint probe failed: %w", err)
}

// NewSession creates a new SSH session
func (c *SSHClient) NewSession() (*ssh.Session, error) {
	if c.client == nil {
		return nil, fmt.Errorf("SSH client not initialized")
	}
	return c.client.NewSession()
}

// Close closes the SSH client connection
func (c *SSHClient) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	var err error
	if c.client != nil {
		err = c.client.Close()
	}
	closeSSHParents(c.parents)
	return err
}

// GetClient returns the underlying ssh.Client
func (c *SSHClient) GetClient() *ssh.Client {
	return c.client
}

// IsAlive checks if the SSH connection is still active
func (c *SSHClient) IsAlive() bool {
	if c.client == nil || c.closed.Load() {
		return false
	}
	if c.done != nil {
		select {
		case <-c.done:
			return false
		default:
		}
	}
	return true
}
