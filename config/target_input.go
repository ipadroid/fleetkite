package config

import (
	"fmt"
	"strings"
	"time"
)

// Read known options in declaration order. Preserve explicit false and reject
// malformed inputs without placing credentials or other raw values in errors.
type inputFields struct {
	data map[string]any
	err  error
}

func (f *inputFields) fail(err error) {
	if f.err == nil {
		f.err = err
	}
}

func field[T any](f *inputFields, key string) T {
	var zero T
	if raw, exists := f.data[key]; exists {
		if value, ok := raw.(T); ok {
			return value
		}
		f.fail(fmt.Errorf("%s must be of type %T", key, zero))
	}
	return zero
}

func (f *inputFields) text(key string) string { return field[string](f, key) }

func (f *inputFields) flag(key string) bool { return field[bool](f, key) }

func (f *inputFields) optionalFlag(key string) *bool {
	if _, ok := f.data[key]; !ok {
		return nil
	}
	v := f.flag(key)
	return &v
}

func (f *inputFields) port(key string) int {
	if _, ok := f.data[key]; !ok {
		return 0
	}
	v := field[int](f, key)
	if v < 1 || v > 65535 {
		f.fail(fmt.Errorf("%s must be between 1 and 65535", key))
	}
	return v
}

func (f *inputFields) list(key string) []string {
	v, err := parseStrings(key, f.data[key])
	f.fail(err)
	return v
}

func (f *inputFields) positiveDuration(key string) string {
	if _, ok := f.data[key]; !ok {
		return ""
	}
	v := f.text(key)
	if d, err := time.ParseDuration(v); err != nil || d <= 0 {
		f.fail(fmt.Errorf("%s must be a positive duration", key))
	}
	return v
}

func section[T any](f *inputFields, key string, decode func(*inputFields) T) *T {
	raw, exists := f.data[key]
	if !exists {
		return nil
	}
	data, ok := raw.(map[string]any)
	if !ok {
		f.fail(fmt.Errorf("%s must be an object", key))
		return nil
	}
	child := inputFields{data: data}
	result := decode(&child)
	if child.err != nil {
		f.fail(fmt.Errorf("%s.%w", key, child.err))
	}
	return &result
}

func parseGlobalConfig(f *inputFields) GlobalConfig {
	g := GlobalConfig{
		DefaultPort:          f.port("default_port"),
		DefaultUser:          f.text("default_user"),
		DefaultPassword:      f.text("default_password"),
		DefaultRootPassword:  f.text("default_root_password"),
		DefaultKeyPath:       f.text("default_key_path"),
		DefaultKeyPassphrase: f.text("default_key_passphrase"),
		UseSSHAgent:          f.flag("use_ssh_agent"),
		StrictHostKeyCheck:   f.optionalFlag("strict_host_key_check"),
		KnownHostsPath:       f.text("known_hosts_path"),
		LogFile:              f.text("log_file"),
		LogLevel:             f.text("log_level"),
		MaxLogSize:           int64(field[int](f, "max_log_size")),
		MaxLogFiles:          field[int](f, "max_log_files"),
		Become:               f.flag("become"),
		BecomeMethod:         f.text("become_method"),
		BecomeUser:           f.text("become_user"),
		BecomePassword:       f.text("become_password"),
	}
	if raw, ok := f.data["proxy_jump"]; ok {
		jumps, err := parseSSHJumps(raw)
		f.fail(err)
		g.ProxyJump = jumps
	}
	g.TransferSecurity = section(f, "transfer_security", func(s *inputFields) TransferSecurityConfig {
		return TransferSecurityConfig{
			AllowPathTraversal: s.flag("allow_path_traversal"),
			RequireAbsolute:    s.flag("require_absolute"),
			MaxFileSize:        int64(field[int](s, "max_file_size")),
			AllowedDirectories: s.list("allowed_directories"),
		}
	})
	g.InventoryScript = section(f, "inventory_script", func(s *inputFields) InventoryScriptConfig {
		timeout := field[int](s, "timeout")
		if timeout < 0 || int64(timeout) > maxDurationSeconds {
			s.fail(fmt.Errorf("timeout is outside the supported duration range"))
		}
		return InventoryScriptConfig{
			Timeout:           int64(timeout),
			MaxOutputSize:     int64(field[int](s, "max_output_size")),
			AllowSubdirs:      s.flag("allow_subdirs"),
			AllowedDirs:       s.list("allowed_dirs"),
			RequireExecutable: s.flag("require_executable"),
		}
	})
	g.ConnectionPool = section(f, "connection_pool", func(s *inputFields) ConnectionPoolConfig {
		return ConnectionPoolConfig{
			MaxIdleTime:     s.positiveDuration("max_idle_time"),
			MaxPoolSize:     field[int](s, "max_pool_size"),
			CleanupInterval: s.positiveDuration("cleanup_interval"),
		}
	})
	g.Sensitive = section(f, "sensitive", func(s *inputFields) SensitiveConfig {
		return SensitiveConfig{Keywords: s.list("keywords"), Patterns: s.list("patterns")}
	})
	return g
}

func parseServer(data map[string]any) (Server, error) {
	f := inputFields{data: data}
	s := Server{
		IP:              f.text("ip"),
		Port:            f.port("port"),
		User:            f.text("user"),
		Password:        f.text("password"),
		KeyPath:         f.text("key_path"),
		KeyPassphrase:   f.text("key_passphrase"),
		RootPassword:    f.text("root_password"),
		ExplicitSSHAuth: f.flag("explicit_ssh_auth"),
		UseSSHAgent:     f.optionalFlag("use_ssh_agent"),
		Connection:      ReadConnection(data),
		Groups:          f.list("groups"),
		Vars:            field[map[string]any](&f, "vars"),
	}
	if strings.TrimSpace(s.IP) == "" {
		f.fail(fmt.Errorf("ip is required"))
	}
	f.fail(ValidateConnection(s.Connection))
	if raw, ok := data["proxy_jump"]; ok {
		jumps, err := parseSSHJumps(raw)
		f.fail(err)
		s.ProxyJump = &jumps
	}
	return s, f.err
}

func parseTargetInventory(cfg *Config, raw map[string]any) error {
	f := inputFields{data: raw}
	if g := section(&f, "global", parseGlobalConfig); g != nil {
		cfg.Global = *g
	}
	if f.err != nil {
		return f.err
	}
	servers, err := parseObjects("servers", raw["servers"], parseServer)
	if err != nil {
		return err
	}
	inventory, err := ParseInventory(raw["inventory"])
	if err != nil {
		return fmt.Errorf("inventory.%w", err)
	}
	cfg.Servers, cfg.Inventory = servers, inventory
	return nil
}
