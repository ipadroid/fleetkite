package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
)

// QuickConnectInput 描述临时快速连接所需的目标地址、认证方式、主机指纹确认与可选入库参数。
type QuickConnectInput struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	User               string `json:"user"`
	AuthType           string `json:"auth_type"` // "password" | "key" | "credential" | "agent"
	Password           string `json:"password,omitempty"`
	KeyPath            string `json:"key_path,omitempty"`
	KeyPassphrase      string `json:"key_passphrase,omitempty"`
	CredentialID       int64  `json:"credential_id,omitempty"`
	TrustHostKey       bool   `json:"trust_host_key,omitempty"`
	TrustedFingerprint string `json:"trusted_fingerprint,omitempty"`
	SaveToInventory    bool   `json:"save_to_inventory,omitempty"`
	SaveName           string `json:"save_name,omitempty"`
	Language           string `json:"language,omitempty"`
}

// QuickConnectResult 描述临时快速连接的建连结果；首次遇到未知主机密钥时返回 RequiresTrust=true 与指纹供用户显式确认。
type QuickConnectResult struct {
	URL           string `json:"url,omitempty"`
	HostID        int64  `json:"host_id"`
	Name          string `json:"name"`
	IP            string `json:"ip"`
	Port          int    `json:"port"`
	User          string `json:"user"`
	RequiresTrust bool   `json:"requires_trust,omitempty"`
	HostKeyType   string `json:"host_key_type,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
}

// parseQuickConnectAddress 支持解析 "user@host:port"、"host:port"、"[::1]:2222" 或纯主机地址。
func parseQuickConnectAddress(raw string) (user, host string, port int, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", 0, errors.New("host address is required")
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", "", 0, errors.New("host address cannot contain whitespace")
	}
	trimmed = strings.TrimPrefix(trimmed, "ssh://")
	if idx := strings.LastIndex(trimmed, "@"); idx >= 0 {
		user = strings.TrimSpace(trimmed[:idx])
		trimmed = strings.TrimSpace(trimmed[idx+1:])
	}
	if trimmed == "" {
		return "", "", 0, errors.New("host address is required")
	}
	if strings.HasPrefix(trimmed, "[") {
		if h, p, splitErr := net.SplitHostPort(trimmed); splitErr == nil {
			parsedPort, convErr := strconv.Atoi(p)
			if convErr != nil || parsedPort < 1 || parsedPort > 65535 {
				return "", "", 0, errors.New("port must be between 1 and 65535")
			}
			return user, h, parsedPort, nil
		}
		if strings.HasSuffix(trimmed, "]") {
			return user, strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]"), 0, nil
		}
		return "", "", 0, errors.New("invalid IPv6 host address")
	}
	// 单冒号形式按 host:port 解析；多冒号且无方括号视为裸 IPv6。
	if strings.Count(trimmed, ":") == 1 {
		h, p, splitErr := net.SplitHostPort(trimmed)
		if splitErr != nil || h == "" {
			return "", "", 0, errors.New("invalid host:port format")
		}
		parsedPort, convErr := strconv.Atoi(p)
		if convErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", "", 0, errors.New("port must be between 1 and 65535")
		}
		return user, h, parsedPort, nil
	}
	return user, trimmed, 0, nil
}

func expandQuickKeyPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "~/") || trimmed == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if trimmed == "~" {
			return home, nil
		}
		return filepath.Join(home, trimmed[2:]), nil
	}
	return trimmed, nil
}

func dialAdhocSSH(ctx context.Context, cfg util.SSHConfig, endpoint string) (*util.SSHClient, string, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	client, err := util.NewSSHClientWithContext(ctx, cfg)
	var unknown *util.UnknownHostKeyError
	if errors.As(err, &unknown) {
		err = fmt.Errorf("unverified SSH host key (%s %s); verify it before connecting: %w", unknown.KeyType, unknown.Fingerprint, err)
	}
	return client, endpoint, err
}

// StartQuickConnectTab 建立免入库（或可选同步入库）的临时 SSH 会话，严格保留已知主机指纹校验。
func (a *App) StartQuickConnectTab(input QuickConnectInput) (QuickConnectResult, error) {
	if a.sdk == nil {
		return QuickConnectResult{}, errors.New("SDK not initialized")
	}
	parsedUser, parsedHost, parsedPort, err := parseQuickConnectAddress(input.Host)
	if err != nil {
		return QuickConnectResult{}, err
	}

	port := input.Port
	if port <= 0 {
		port = parsedPort
	}
	if port <= 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return QuickConnectResult{}, errors.New("port must be between 1 and 65535")
	}

	user := strings.TrimSpace(input.User)
	if user == "" {
		user = parsedUser
	}
	if user == "" {
		if defaults, gerr := a.sdk.Store().GetGlobalConfig(); gerr == nil && strings.TrimSpace(defaults.DefaultUser) != "" {
			user = strings.TrimSpace(defaults.DefaultUser)
		} else {
			user = "root"
		}
	}

	cfg := util.SSHConfig{
		Host:               parsedHost,
		Port:               port,
		User:               user,
		Timeout:            10 * time.Second,
		StrictHostKeyCheck: true,
	}

	authType := strings.TrimSpace(input.AuthType)
	if authType == "" {
		switch {
		case input.CredentialID > 0:
			authType = "credential"
		case strings.TrimSpace(input.KeyPath) != "":
			authType = "key"
		case input.Password != "":
			authType = "password"
		default:
			authType = "agent"
		}
	}

	switch authType {
	case "credential":
		if input.CredentialID <= 0 {
			return QuickConnectResult{}, errors.New("select an SSH credential")
		}
		cred, cerr := a.sdk.Store().GetSSHCredential(input.CredentialID)
		if cerr != nil {
			return QuickConnectResult{}, cerr
		}
		if strings.TrimSpace(input.User) == "" && parsedUser == "" && strings.TrimSpace(cred.User) != "" {
			cfg.User = strings.TrimSpace(cred.User)
		}
		cfg.Password = cred.Password
		cfg.KeyPassphrase = cred.KeyPassphrase
		cfg.UseSSHAgent = cred.UseSSHAgent
		if strings.TrimSpace(cred.KeyPath) != "" {
			kp, kerr := expandQuickKeyPath(cred.KeyPath)
			if kerr != nil {
				return QuickConnectResult{}, kerr
			}
			cfg.KeyPath = kp
		}
	case "password":
		if input.Password == "" {
			return QuickConnectResult{}, errors.New("SSH password is required")
		}
		cfg.Password = input.Password
	case "key":
		kp, kerr := expandQuickKeyPath(input.KeyPath)
		if kerr != nil {
			return QuickConnectResult{}, kerr
		}
		if kp == "" {
			return QuickConnectResult{}, errors.New("SSH private key path is required")
		}
		cfg.KeyPath = kp
		cfg.KeyPassphrase = input.KeyPassphrase
	case "agent":
		cfg.UseSSHAgent = true
	default:
		return QuickConnectResult{}, errors.New("unsupported SSH auth type")
	}

	probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 若用户已显式确认未知主机指纹，先持久化到 known_hosts 再进行握手。
	if input.TrustHostKey {
		fp := strings.TrimSpace(input.TrustedFingerprint)
		if fp == "" {
			return QuickConnectResult{}, errors.New("host key fingerprint is required to trust this server")
		}
		if err := cfg.TrustHostKey(probeCtx, fp); err != nil {
			return QuickConnectResult{}, err
		}
	}

	probeClient, err := util.NewSSHClientWithContext(probeCtx, cfg)
	if err != nil {
		var unknown *util.UnknownHostKeyError
		if errors.As(err, &unknown) {
			return QuickConnectResult{
				IP:            cfg.Host,
				Port:          cfg.Port,
				User:          cfg.User,
				Name:          strings.TrimSpace(input.SaveName),
				RequiresTrust: true,
				HostKeyType:   unknown.KeyType,
				Fingerprint:   unknown.Fingerprint,
			}, nil
		}
		return QuickConnectResult{}, err
	}
	_ = probeClient.Close()

	lang := input.Language
	if lang != "en" {
		lang = "zh"
	}

	displayName := strings.TrimSpace(input.SaveName)
	if displayName == "" {
		displayName = cfg.Host
	}

	if input.SaveToInventory {
		hostRecord := &sdk.Host{
			Name: displayName,
			IP:   cfg.Host,
			Port: cfg.Port,
			User: cfg.User,
		}
		switch authType {
		case "credential":
			hostRecord.AuthMode = "credential"
			hostRecord.CredentialID = input.CredentialID
		case "password":
			hostRecord.AuthMode = "host"
			hostRecord.Password = input.Password
		case "key":
			hostRecord.AuthMode = "host"
			hostRecord.KeyPath = strings.TrimSpace(input.KeyPath)
		default:
			hostRecord.AuthMode = "host"
		}
		savedID, serr := a.sdk.CreateHost(hostRecord)
		if serr != nil {
			return QuickConnectResult{}, serr
		}
		tabURL, terr := a.StartTerminalTab(savedID, lang)
		if terr != nil {
			return QuickConnectResult{}, terr
		}
		return QuickConnectResult{
			URL:    tabURL,
			HostID: savedID,
			Name:   displayName,
			IP:     cfg.Host,
			Port:   cfg.Port,
			User:   cfg.User,
		}, nil
	}

	server, err := a.ensureTerminalServer()
	if err != nil {
		return QuickConnectResult{}, err
	}
	endpoint := cfg.User + "@" + net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	if displayName != "" && displayName != cfg.Host {
		endpoint = displayName + " · " + endpoint
	}
	tabURL, err := server.issueAdhoc(cfg, endpoint, lang)
	if err != nil {
		return QuickConnectResult{}, err
	}
	return QuickConnectResult{
		URL:    tabURL,
		HostID: 0,
		Name:   displayName,
		IP:     cfg.Host,
		Port:   cfg.Port,
		User:   cfg.User,
	}, nil
}
