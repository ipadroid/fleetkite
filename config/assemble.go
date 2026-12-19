package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func processConfig(cfg *Config, configDir, roleWorkspace string) (*Config, error) {
	applyBaseDefaults(cfg, configDir, roleWorkspace)

	if err := loadGroupAndHostVars(cfg, cfg.BaseDir); err != nil {
		return nil, fmt.Errorf("failed to load group_vars/host_vars: %w", err)
	}

	applySecurityDefaults(cfg)

	if cfg.Global.Sensitive != nil {
		plugin.ConfigureSensitiveKeys(cfg.Global.Sensitive.Keywords, cfg.Global.Sensitive.Patterns)
	}

	if err := cfg.resolveTargets(); err != nil {
		return nil, err
	}

	if err := cfg.resolveSSHPaths(); err != nil {
		return nil, err
	}

	if err := cfg.assembleRoles(configDir, roleWorkspace); err != nil {
		return nil, err
	}

	return cfg, nil
}

// applyBaseDefaults 设置工作目录、角色工作区及默认并发数。
func applyBaseDefaults(cfg *Config, configDir, roleWorkspace string) {
	cfg.RoleWorkspace = roleWorkspace
	if configDir != "" {
		cfg.BaseDir, _ = filepath.Abs(configDir)
	} else {
		cfg.BaseDir, _ = os.Getwd()
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 5
	}
}

// applySecurityDefaults 为未显式配置的安全与连接池选项填充默认指针。
func applySecurityDefaults(cfg *Config) {
	if cfg.Global.StrictHostKeyCheck == nil {
		defaultStrict := true
		cfg.Global.StrictHostKeyCheck = &defaultStrict
	}

	if cfg.Global.TransferSecurity == nil {
		cfg.Global.TransferSecurity = &TransferSecurityConfig{
			AllowPathTraversal: false,
			RequireAbsolute:    true,
			MaxFileSize:        100 * 1024 * 1024, // 100MB
			AllowedDirectories: nil,               // An explicit allowlist can restrict destinations.
		}
	}

	if cfg.Global.InventoryScript == nil {
		cfg.Global.InventoryScript = &InventoryScriptConfig{
			Timeout:           30,
			MaxOutputSize:     1024 * 1024, // 1MB
			AllowSubdirs:      false,
			AllowedDirs:       []string{"./", "/opt/scripts", "/usr/local/bin"},
			RequireExecutable: true,
		}
	}

	if cfg.Global.ConnectionPool == nil {
		cfg.Global.ConnectionPool = &ConnectionPoolConfig{
			MaxIdleTime:     "5m",
			MaxPoolSize:     100,
			CleanupInterval: "1m",
		}
	}
}

func (cfg *Config) resolveTargets() error {
	// Expand IP ranges in the Servers list.
	var expandedServers []Server
	for i, s := range cfg.Servers {
		expandedIPs, err := expandIPRange(s.IP)
		if err != nil {
			return fmt.Errorf("servers[%d].ip: %w", i, err)
		}
		for _, ip := range expandedIPs {
			newServer := s
			newServer.IP = ip
			expandedServers = append(expandedServers, newServer)
		}
	}
	cfg.Servers = expandedServers

	if err := cfg.ResolveServersFromInventory(); err != nil {
		return fmt.Errorf("failed to resolve servers from inventory: %w", err)
	}
	return nil
}
