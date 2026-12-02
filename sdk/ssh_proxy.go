package sdk

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"github.com/ipadroid/fleetkite/config"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/net/proxy"
)

type SSHProxySettings struct {
	Protocol    string `json:"protocol"`
	Address     string `json:"address"`
	Username    string `json:"username"`
	HasPassword bool   `json:"has_password"`
	JumpHostID  int64  `json:"jump_host_id,omitempty"`
}

type SSHProxyInput struct {
	Protocol     string `json:"protocol"`
	Address      string `json:"address"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	KeepPassword bool   `json:"keep_password"`
	JumpHostID   int64  `json:"jump_host_id"`
}

func (m *InventoryManager) GetSSHProxy(id int64) (SSHProxySettings, error) {
	p, err := m.store.GetSSHProxy(id)
	if p.Protocol == "ssh_jump" {
		jumpID, _ := strconv.ParseInt(p.Address, 10, 64)
		return SSHProxySettings{Protocol: p.Protocol, JumpHostID: jumpID}, err
	}
	return SSHProxySettings{Protocol: p.Protocol, Address: p.Address, Username: p.Username, HasPassword: p.Password != ""}, err
}

func (m *InventoryManager) SaveSSHProxy(id int64, input SSHProxyInput) error {
	if input.Protocol == "" {
		return m.store.SaveSSHProxy(id, store.SSHProxy{}, false)
	}
	if input.Protocol == "ssh_jump" {
		if input.JumpHostID <= 0 {
			return fmt.Errorf("select an asset to use as the SSH jump host")
		}
		if _, err := m.jumpHostIDs(id, input.JumpHostID); err != nil {
			return err
		}
		return m.store.SaveSSHProxy(id, store.SSHProxy{Protocol: input.Protocol, Address: strconv.FormatInt(input.JumpHostID, 10)}, false)
	}
	switch input.Protocol {
	case "socks5", "http", "https":
	default:
		return fmt.Errorf("unsupported SSH proxy protocol")
	}
	address := strings.TrimSpace(input.Address)
	host, port, err := net.SplitHostPort(address)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number < 1 || number > 65535 || host == "" || len(host) > 253 ||
		strings.ContainsAny(host, "/\\@?#[]") || strings.IndexFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("enter a proxy address as host:port (use brackets for IPv6)")
	}
	if len(input.Username) > 255 || len(input.Password) > 255 || strings.Contains(input.Username, ":") ||
		(input.Username == "" && input.Password != "") {
		return fmt.Errorf("invalid SSH proxy credentials")
	}
	return m.store.SaveSSHProxy(id, store.SSHProxy{Protocol: input.Protocol,
		Address: net.JoinHostPort(host, strconv.Itoa(number)), Username: input.Username, Password: input.Password},
		input.KeepPassword && input.Password == "")
}

func (m *InventoryManager) sshProxyDialer(id int64) (func(context.Context, string, string) (net.Conn, error), error) {
	p, err := m.store.GetSSHProxy(id)
	if err != nil || p.Protocol == "" || p.Protocol == "ssh_jump" {
		return nil, err
	}
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		conn, err := dialSSHProxy(ctx, network, target, p)
		if err != nil {
			return nil, fmt.Errorf("SSH proxy %s: %w", p.Address, err)
		}
		return conn, nil
	}, nil
}

func (m *InventoryManager) jumpHostIDs(target, firstJump int64) ([]int64, error) {
	const maxHops = 8
	seen := map[int64]bool{target: true}
	var ids []int64
	for id := firstJump; id != 0; {
		if seen[id] || len(ids) == maxHops {
			return nil, fmt.Errorf("SSH jump chain is cyclic or exceeds %d endpoints", maxHops)
		}
		seen[id] = true
		ids = append(ids, id)
		route, err := m.store.GetSSHProxy(id)
		if err != nil {
			return nil, fmt.Errorf("SSH jump asset %d: %w", id, err)
		}
		switch route.Protocol {
		case "ssh_jump":
			id, err = strconv.ParseInt(route.Address, 10, 64)
			if err != nil || id <= 0 {
				return nil, fmt.Errorf("invalid SSH jump asset reference")
			}
		case "":
			id = 0
		default:
			return nil, fmt.Errorf("SSH jump assets must use direct SSH or another SSH jump asset")
		}
	}
	slices.Reverse(ids)
	return ids, nil
}

func (m *InventoryManager) resolveAssetJump(hostID int64, cache map[int64]store.SSHCredential) (*[]config.SSHJump, error) {
	route, err := m.store.GetSSHProxy(hostID)
	if err != nil || route.Protocol != "ssh_jump" {
		return nil, err
	}
	first, err := strconv.ParseInt(route.Address, 10, 64)
	if err != nil || first <= 0 {
		return nil, fmt.Errorf("invalid SSH jump asset reference")
	}
	ids, err := m.jumpHostIDs(hostID, first)
	if err != nil {
		return nil, err
	}
	defaults, err := m.store.GetGlobalConfig()
	if err != nil {
		return nil, err
	}
	global := config.GlobalConfig{DefaultPort: defaults.DefaultPort, DefaultUser: defaults.DefaultUser,
		DefaultPassword: defaults.DefaultPassword, DefaultKeyPath: defaults.DefaultKeyPath}
	jumps := make([]config.SSHJump, 0, len(ids))
	for _, id := range ids {
		host, err := m.store.GetHost(id)
		if err != nil {
			return nil, err
		}
		server, err := m.resolveAssetAuth(*host, cache)
		if err != nil {
			return nil, err
		}
		server = global.EffectiveServer(server)
		keyPath, err := expandAssetKeyPath(server.KeyPath)
		if err != nil {
			return nil, err
		}
		jumps = append(jumps, config.SSHJump{IP: server.IP, Port: server.Port, User: server.User,
			Password: server.Password, KeyPath: keyPath, KeyPassphrase: server.KeyPassphrase, UseSSHAgent: server.UseSSHAgent})
	}
	return &jumps, nil
}

func dialSSHProxy(ctx context.Context, network, target string, p store.SSHProxy) (net.Conn, error) {
	dialer := &net.Dialer{}
	if p.Protocol == "socks5" {
		var auth *proxy.Auth
		if p.Username != "" {
			auth = &proxy.Auth{User: p.Username, Password: p.Password}
		}
		d, err := proxy.SOCKS5("tcp", p.Address, auth, dialer)
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, network, target)
	}
	var dial = dialer.DialContext
	if p.Protocol == "https" {
		dial = (&tls.Dialer{NetDialer: dialer, Config: &tls.Config{MinVersion: tls.VersionTLS12}}).DialContext
	}
	raw, err := dial(ctx, "tcp", p.Address)
	if err != nil {
		return nil, err
	}
	conn, err := connectHTTPProxy(ctx, raw, target, p)
	if err != nil {
		_ = raw.Close()
	}
	return conn, err
}

func connectHTTPProxy(ctx context.Context, raw net.Conn, target string, p store.SSHProxy) (net.Conn, error) {
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := raw.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if p.Username != "" {
		credentials := base64.StdEncoding.EncodeToString([]byte(p.Username + ":" + p.Password))
		request.Header.Set("Proxy-Authorization", "Basic "+credentials)
	}
	if err := request.Write(raw); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(io.LimitReader(raw, 64<<10))
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return nil, fmt.Errorf("invalid CONNECT response")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("CONNECT refused (HTTP %d)", response.StatusCode)
	}
	buffered := make([]byte, reader.Buffered())
	if _, err := io.ReadFull(reader, buffered); err != nil {
		return nil, err
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	if len(buffered) == 0 {
		return raw, nil
	}
	return &proxyTunnel{Conn: raw, reader: io.MultiReader(bytes.NewReader(buffered), raw)}, nil
}

type proxyTunnel struct {
	net.Conn
	reader io.Reader
}

func (c *proxyTunnel) Read(p []byte) (int, error) { return c.reader.Read(p) }
