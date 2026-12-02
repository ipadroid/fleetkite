package sdk

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk/store"
)

const (
	maxAdHocTargets = 32

	// 固定只读巡检命令：仅使用可移植 POSIX/Linux 工具，不提权、不读取凭据明文、不写入远端。
	inspectionHostnameCommand = "hostname 2>/dev/null || uname -n"
	inspectionSystemCommand   = "uname -srm && (uptime 2>/dev/null || cat /proc/loadavg) && (grep -E '^(PRETTY_NAME|NAME|VERSION_ID)=' /etc/os-release 2>/dev/null || true)"
	inspectionDiskCommand     = "df -hP 2>/dev/null || df -P"
)

// AssetHostKeyStatus describes the pre-connection host key check result for a saved asset.
type AssetHostKeyStatus struct {
	HostID      int64  `json:"host_id"`
	Name        string `json:"name,omitempty"`
	IP          string `json:"ip"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Status      string `json:"status"` // "trusted", "unknown", "mismatch", "unreachable"
	KeyType     string `json:"key_type,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Error       string `json:"error,omitempty"`
}

// AssetHostKeyTrustInput pairs an asset ID with a user-verified SHA256 host key fingerprint.
type AssetHostKeyTrustInput struct {
	HostID      int64  `json:"host_id"`
	Fingerprint string `json:"fingerprint"`
}

func (r *ExecutionRunner) prepareAssetExecutionConfig(ids []int64, plays []config.Play) (*config.Config, time.Duration, error) {
	if len(ids) == 0 || len(ids) > maxAdHocTargets {
		return nil, 0, fmt.Errorf("select between 1 and %d assets", maxAdHocTargets)
	}
	defaults, err := r.sdk.store.GetGlobalConfig()
	if err != nil {
		return nil, 0, err
	}
	strict := true
	cfg := &config.Config{Concurrency: defaults.Concurrency, Global: config.GlobalConfig{
		DefaultPort: defaults.DefaultPort, DefaultUser: defaults.DefaultUser, DefaultPassword: defaults.DefaultPassword,
		DefaultKeyPath: defaults.DefaultKeyPath, StrictHostKeyCheck: &strict, LogLevel: defaults.LogLevel,
	}}
	selected := make(map[int64]bool)
	credentials := make(map[int64]store.SSHCredential)
	for _, id := range ids {
		if selected[id] {
			continue
		}
		host, err := r.sdk.store.GetHost(id)
		if err != nil {
			return nil, 0, fmt.Errorf("asset %d: %w", id, err)
		}
		selected[id] = true
		server, err := r.sdk.Inventory().resolveAssetSSH(*host, credentials)
		if err != nil {
			return nil, 0, err
		}
		cfg.Servers = append(cfg.Servers, server)
	}
	cfg.Plays = plays
	if err := validateExecutionConfig(cfg); err != nil {
		return nil, 0, err
	}
	return cfg, time.Duration(defaults.TimeoutSeconds) * time.Second, nil
}

// StartAdHoc runs a user-entered command on explicitly selected saved assets.
// Project ID zero marks the run as an ad-hoc entry in execution history.
func (r *ExecutionRunner) StartAdHoc(ctx context.Context, ids []int64, command string, onProgress func(Progress)) (int64, error) {
	command = strings.TrimSpace(command)
	if len(command) == 0 || len(command) > 8192 || strings.ContainsRune(command, 0) {
		return 0, fmt.Errorf("enter a command of at most 8192 bytes")
	}
	noBecome := false
	plays := []config.Play{{Name: "Ad hoc", Hosts: "all", Tasks: []config.Task{
		{Name: "Command", Type: "shell", Become: &noBecome, Args: map[string]any{"command": command}},
	}}}
	cfg, timeout, err := r.prepareAssetExecutionConfig(ids, plays)
	if err != nil {
		return 0, err
	}
	return r.startConfigured(ctx, 0, cfg, ExecutionOptions{adHoc: true}, timeout, onProgress)
}

// StartReadOnlyInspection runs fixed, non-privileged, read-only Linux inspection checks on selected saved assets.
// Project ID zero marks the run as an ad-hoc entry in execution history.
func (r *ExecutionRunner) StartReadOnlyInspection(ctx context.Context, ids []int64, onProgress func(Progress)) (int64, error) {
	gatherFacts := false
	noBecome := false
	plays := []config.Play{{
		Name:        "Read-only Linux inspection",
		Hosts:       "all",
		GatherFacts: &gatherFacts,
		Tasks: []config.Task{
			{
				ExecutionID: "inspection/hostname",
				Name:        "Hostname",
				Type:        "shell",
				Become:      &noBecome,
				ChangedWhen: "false",
				Args:        map[string]any{"command": inspectionHostnameCommand},
			},
			{
				ExecutionID: "inspection/system",
				Name:        "System & Load",
				Type:        "shell",
				Become:      &noBecome,
				ChangedWhen: "false",
				Args:        map[string]any{"command": inspectionSystemCommand},
			},
			{
				ExecutionID: "inspection/disk",
				Name:        "Disk",
				Type:        "shell",
				Become:      &noBecome,
				ChangedWhen: "false",
				Args:        map[string]any{"command": inspectionDiskCommand},
			},
		},
	}}
	cfg, timeout, err := r.prepareAssetExecutionConfig(ids, plays)
	if err != nil {
		return 0, err
	}
	return r.startConfigured(ctx, 0, cfg, ExecutionOptions{adHoc: true}, timeout, onProgress)
}

// CheckAssetHostKeys checks known_hosts trust status for up to 32 assets without authenticating to the targets.
func (r *ExecutionRunner) CheckAssetHostKeys(ctx context.Context, ids []int64) ([]AssetHostKeyStatus, error) {
	if len(ids) == 0 || len(ids) > maxAdHocTargets {
		return nil, fmt.Errorf("select between 1 and %d assets", maxAdHocTargets)
	}
	seen := make(map[int64]bool, len(ids))
	hosts := make([]*store.Host, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		host, err := r.sdk.store.GetHost(id)
		if err != nil {
			return nil, fmt.Errorf("asset %d: %w", id, err)
		}
		hosts = append(hosts, host)
	}

	results := make([]AssetHostKeyStatus, len(hosts))
	sem := make(chan struct{}, min(8, len(hosts)))
	var wg sync.WaitGroup
	for i, host := range hosts {
		i, host := i, host
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = AssetHostKeyStatus{
					HostID: host.ID, Name: host.Name, IP: host.IP, Port: host.Port, User: host.User,
					Status: "unreachable", Error: ctx.Err().Error(),
				}
				return
			}
			options, err := r.sdk.Inventory().sshConfigForHost(host)
			if err != nil {
				results[i] = AssetHostKeyStatus{
					HostID: host.ID, Name: host.Name, IP: host.IP, Port: host.Port, User: host.User,
					Status: "unreachable", Error: err.Error(),
				}
				return
			}
			item := AssetHostKeyStatus{
				HostID: host.ID, Name: host.Name, IP: options.Host, Port: options.Port, User: options.User,
			}
			probeCtx, cancel := context.WithTimeout(ctx, options.Timeout)
			defer cancel()
			check, err := options.CheckHostKey(probeCtx)
			if err != nil {
				item.Status = "unreachable"
				item.Error = err.Error()
				results[i] = item
				return
			}
			item.Status = check.Status
			item.KeyType = check.KeyType
			item.Fingerprint = check.Fingerprint
			item.Error = check.Error
			results[i] = item
		}()
	}
	wg.Wait()
	return results, nil
}

// TrustAssetHostKeys verifies and records SHA256 fingerprints without authenticating to the targets.
func (r *ExecutionRunner) TrustAssetHostKeys(ctx context.Context, items []AssetHostKeyTrustInput) error {
	if len(items) == 0 || len(items) > maxAdHocTargets {
		return fmt.Errorf("select between 1 and %d assets", maxAdHocTargets)
	}
	seen := make(map[int64]string, len(items))
	for _, item := range items {
		fp := strings.TrimSpace(item.Fingerprint)
		if prev, ok := seen[item.HostID]; ok {
			if prev != fp {
				return fmt.Errorf("conflicting fingerprints provided for asset %d", item.HostID)
			}
			continue
		}
		seen[item.HostID] = fp
		if err := r.sdk.Inventory().TrustHostKey(ctx, item.HostID, fp); err != nil {
			return fmt.Errorf("asset %d: %w", item.HostID, err)
		}
	}
	return nil
}
