package config

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// executeInventoryScript runs an external script and parses its JSON output
func executeInventoryScript(scriptPath string) (map[string][]string, error) {
	return executeInventoryScriptWithConfig(scriptPath, DefaultInventoryScriptConfig)
}

// executeInventoryScriptWithConfig 带安全配置的库存脚本执行
func executeInventoryScriptWithConfig(scriptPath string, config InventoryScriptConfig) (map[string][]string, error) {
	// 1. 验证脚本路径
	if err := validateScriptPath(scriptPath, config); err != nil {
		return nil, fmt.Errorf("invalid script path: %w", err)
	}

	// 2. 检查文件权限
	if config.RequireExecutable {
		info, err := os.Stat(scriptPath)
		if err != nil {
			return nil, fmt.Errorf("cannot access script: %w", err)
		}
		if info.Mode()&0111 == 0 {
			return nil, fmt.Errorf("script is not executable: %s", scriptPath)
		}
	}

	// 3. 创建带超时的 context
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(config.Timeout)*time.Second)
	defer cancel()

	// 4. 执行脚本
	cmd := exec.CommandContext(ctx, scriptPath)

	// 设置安全的环境变量
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"LANG=C",
		"LC_ALL=C",
	}

	// 5. 执行并捕获输出
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("script execution timed out after %d seconds", config.Timeout)
		}
		return nil, fmt.Errorf("script error: %w (output: %s)", err, string(output))
	}

	// 6. 验证输出大小
	if int64(len(output)) > config.MaxOutputSize {
		return nil, fmt.Errorf("script output too large: %d bytes (max: %d)",
			len(output), config.MaxOutputSize)
	}

	// 7. 清理输出
	output = bytes.TrimPrefix(output, []byte("\xef\xbb\xbf")) // UTF-8 BOM

	// 8. 解析输出
	var result map[string][]string

	// 尝试 JSON
	if err := json.Unmarshal(output, &result); err == nil {
		return result, nil
	}

	// 尝试 YAML
	if err := yaml.Unmarshal(output, &result); err == nil {
		return result, nil
	}

	return nil, fmt.Errorf("failed to parse script output as JSON or YAML: %s", string(output))
}

// validateScriptPath 验证脚本路径安全性
func validateScriptPath(scriptPath string, config InventoryScriptConfig) error {
	if scriptPath == "" {
		return fmt.Errorf("script path cannot be empty")
	}

	// 清理路径
	cleanPath := filepath.Clean(scriptPath)

	// 检查是否包含路径遍历
	if strings.Contains(cleanPath, "..") {
		return fmt.Errorf("path traversal detected: %s", scriptPath)
	}

	// 检查是否以允许的前缀开头
	if !config.AllowSubdirs {
		if !strings.HasPrefix(scriptPath, "./") && !strings.HasPrefix(scriptPath, "/") {
			return fmt.Errorf("script path must start with ./ or / (got: %s)", scriptPath)
		}
	}

	// 如果指定了允许的目录,检查是否在其中
	if len(config.AllowedDirs) > 0 {
		absPath, err := filepath.Abs(scriptPath)
		if err != nil {
			return fmt.Errorf("cannot resolve absolute path: %w", err)
		}

		allowed := false
		for _, allowedDir := range config.AllowedDirs {
			absAllowed, _ := filepath.Abs(allowedDir)
			if strings.HasPrefix(absPath, absAllowed) {
				allowed = true
				break
			}
		}

		if !allowed {
			return fmt.Errorf("script path '%s' is not within allowed directories: %v",
				scriptPath, config.AllowedDirs)
		}
	}

	// 检查文件扩展名
	validExts := []string{".sh", ".py", ".pl", ".rb", ""}
	ext := filepath.Ext(scriptPath)
	valid := false
	for _, allowedExt := range validExts {
		if ext == allowedExt {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("script extension '%s' is not allowed", ext)
	}

	return nil
}

// DefaultInventoryScriptConfig 默认配置
var DefaultInventoryScriptConfig = InventoryScriptConfig{
	Timeout:           30,
	MaxOutputSize:     1024 * 1024, // 1MB
	AllowSubdirs:      false,
	AllowedDirs:       []string{"./", "/opt/scripts", "/usr/local/bin"},
	RequireExecutable: true,
}

// Load each file by scope. Files with the same stem are applied in directory order.
func loadGroupAndHostVars(cfg *Config, configDir string) error {
	var err error
	cfg.groupVarsFiles, err = loadScopedVarFiles(filepath.Join(configDir, "group_vars"))
	if err != nil {
		return err
	}
	cfg.hostVarsFiles, err = loadScopedVarFiles(filepath.Join(configDir, "host_vars"))
	return err
}

func loadScopedVarFiles(dir string) (map[string]map[string]any, error) {
	scopes := make(map[string]map[string]any)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return scopes, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if entry.IsDir() || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ext)
		if scopes[name] == nil {
			scopes[name] = make(map[string]any)
		}
		if err := loadVarsFromFile(scopes[name], filepath.Join(dir, entry.Name())); err != nil {
			return nil, err
		}
	}
	return scopes, nil
}

// TargetVars returns the static, per-target overrides for both inline and SDK assets.
func (c *Config) TargetVars(server Server) map[string]any {
	if server.inventoryVarsResolved {
		return server.Vars
	}
	vars := make(map[string]any)
	maps.Copy(vars, server.AssetGroupVars["all"])
	maps.Copy(vars, c.groupVarsFiles["all"])
	groups := slices.Clone(server.Groups)
	slices.Sort(groups)
	for _, group := range groups {
		if group != "all" {
			maps.Copy(vars, server.AssetGroupVars[group])
			maps.Copy(vars, c.groupVarsFiles[group])
		}
	}
	maps.Copy(vars, c.hostVarsFiles[server.IP])
	maps.Copy(vars, c.hostVarsFiles[server.AssetName])
	maps.Copy(vars, server.Vars)
	return vars
}

// loadVarsFromFile loads variables from a YAML file into the provided map
func loadVarsFromFile(vars map[string]interface{}, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // File doesn't exist, skip
		}
		return err
	}

	var fileVars map[string]interface{}
	if err := yaml.Unmarshal(data, &fileVars); err != nil {
		return fmt.Errorf("failed to parse %s: %w", path, err)
	}

	if fileVars != nil {
		for k, v := range fileVars {
			vars[k] = v
		}
	}

	return nil
}

// ParseInventory parses inventory from raw interface{} (from YAML parsing)
// Only supports the new Ansible-style format with all/web/db groups
func ParseInventory(raw interface{}) (Inventory, error) {
	if raw == nil {
		return nil, nil
	}

	v, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unsupported inventory format: expected map, got %T", raw)
	}

	return parseNewInventoryFormat(v)
}

// parseNewInventoryFormat parses the new Ansible-style inventory format
func parseNewInventoryFormat(data map[string]interface{}) (Inventory, error) {
	inventory := make(Inventory)

	for groupName, groupData := range data {
		groupMap, ok := groupData.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("invalid group '%s': expected map, got %T", groupName, groupData)
		}

		ig := InventoryGroup{
			Vars:     make(map[string]interface{}),
			Hosts:    []string{},
			HostVars: make(map[string]map[string]interface{}),
		}

		// Parse vars if present
		if varsData, hasVars := groupMap["vars"]; hasVars {
			if vars, ok := varsData.(map[string]interface{}); ok {
				for k, v := range vars {
					ig.Vars[k] = v
				}
			}
		}

		// Parse hosts - can be []interface{} or []string
		if hostsData, hasHosts := groupMap["hosts"]; hasHosts {
			switch h := hostsData.(type) {
			case []interface{}:
				for _, host := range h {
					switch hostVal := host.(type) {
					case string:
						// Simple string: "192.168.1.10"
						ig.Hosts = append(ig.Hosts, hostVal)
					case map[string]interface{}:
						// Host with inline vars: {"192.168.1.10": {user: "admin"}}
						for ip, hostVars := range hostVal {
							ig.Hosts = append(ig.Hosts, ip)
							if vars, ok := hostVars.(map[string]interface{}); ok {
								ig.HostVars[ip] = vars
							}
						}
					}
				}
			case []string:
				ig.Hosts = append(ig.Hosts, h...)
			case []map[string]interface{}:
				// Host override format: [{ip: "x", vars: {password: "y"}}]
				for _, hostDef := range h {
					if ip, ok := hostDef["ip"].(string); ok {
						ig.Hosts = append(ig.Hosts, ip)
					}
				}
			}
		}

		inventory[groupName] = ig
	}

	return inventory, nil
}

const maxInventoryRangeHosts = 65536 // 单个 IPv4 区间最多展开的地址数（保留 /16）

var (
	shortIPRangeRe = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+-\d+$`)
	fullIPRangeRe  = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+-\d+\.\d+\.\d+\.\d+$`)
)

type ipRangeSpec struct {
	start uint32
	end   uint32
}

// ExpandInventoryHosts expands hosts in an inventory group, handling:
// - Single IPs
// - IP ranges with - separator (e.g., "192.168.1.10-255")
// - Group references (returns as-is for later resolution)
// 遇到非法区间时安全返回 nil，避免返回部分展开结果。
func ExpandInventoryHosts(hosts []string) []string {
	result, err := expandInventoryHosts(hosts)
	if err != nil {
		return nil
	}
	return result
}

func expandInventoryHosts(hosts []string) ([]string, error) {
	// 先校验所有区间项，再进行内存分配与展开。
	parsedRanges := make(map[int]ipRangeSpec)
	for i, h := range hosts {
		if isIPRange(h) {
			spec, err := parseIPRange(h)
			if err != nil {
				return nil, fmt.Errorf("hosts[%d]: %w", i, err)
			}
			parsedRanges[i] = spec
		}
	}

	var result []string
	seen := make(map[string]bool)

	for i, h := range hosts {
		if spec, ok := parsedRanges[i]; ok {
			for _, ip := range expandIPRangeSpec(spec) {
				if !seen[ip] {
					seen[ip] = true
					result = append(result, ip)
				}
			}
		} else {
			// Single IP, hostname, IPv6, or group reference
			if !seen[h] {
				seen[h] = true
				result = append(result, h)
			}
		}
	}

	return result, nil
}

// isIPRange checks if a string is an IP range (contains - but not in group context)
func isIPRange(s string) bool {
	return strings.Contains(s, "-") && (shortIPRangeRe.MatchString(s) || fullIPRangeRe.MatchString(s))
}

func parseIPv4Octet(oct string) (uint32, error) {
	if len(oct) == 0 || (len(oct) > 1 && oct[0] == '0') {
		return 0, fmt.Errorf("invalid IPv4 octet %q", oct)
	}
	o, err := strconv.Atoi(oct)
	if err != nil || o < 0 || o > 255 {
		return 0, fmt.Errorf("invalid IPv4 octet %q", oct)
	}
	return uint32(o), nil
}

func parseIPv4Uint32(addr string) (uint32, error) {
	octets := strings.Split(addr, ".")
	if len(octets) != 4 {
		return 0, fmt.Errorf("invalid IPv4 address %q", addr)
	}
	var val uint32
	for _, oct := range octets {
		o, err := parseIPv4Octet(oct)
		if err != nil {
			return 0, fmt.Errorf("invalid IPv4 address %q: %w", addr, err)
		}
		val = (val << 8) | o
	}
	return val, nil
}

func parseIPRange(ipRange string) (ipRangeSpec, error) {
	parts := strings.Split(ipRange, "-")
	if len(parts) != 2 {
		return ipRangeSpec{}, fmt.Errorf("invalid IPv4 range %q", ipRange)
	}

	startAddr, err := parseIPv4Uint32(parts[0])
	if err != nil {
		return ipRangeSpec{}, fmt.Errorf("invalid IPv4 range %q: %w", ipRange, err)
	}

	var endAddr uint32
	if strings.Contains(parts[1], ".") {
		endAddr, err = parseIPv4Uint32(parts[1])
		if err != nil {
			return ipRangeSpec{}, fmt.Errorf("invalid IPv4 range %q: %w", ipRange, err)
		}
	} else {
		endOctet, err := parseIPv4Octet(parts[1])
		if err != nil {
			return ipRangeSpec{}, fmt.Errorf("invalid IPv4 range %q: %w", ipRange, err)
		}
		endAddr = (startAddr & 0xffffff00) | endOctet
	}

	if startAddr > endAddr {
		return ipRangeSpec{}, fmt.Errorf("reversed IPv4 range %q", ipRange)
	}
	if uint64(endAddr)-uint64(startAddr) >= maxInventoryRangeHosts {
		return ipRangeSpec{}, fmt.Errorf("IPv4 range %q exceeds maximum of %d hosts", ipRange, maxInventoryRangeHosts)
	}
	return ipRangeSpec{start: startAddr, end: endAddr}, nil
}

func expandIPRangeSpec(spec ipRangeSpec) []string {
	diff := uint64(spec.end) - uint64(spec.start)
	results := make([]string, 0, int(diff)+1)
	for i := uint64(0); i <= diff; i++ {
		addr := uint32(uint64(spec.start) + i)
		results = append(results, fmt.Sprintf("%d.%d.%d.%d",
			addr>>24, (addr>>16)&0xff, (addr>>8)&0xff, addr&0xff))
	}
	return results
}

// expandPlainIPRange expands IP range like "192.168.1.10-15" to individual IPs
func expandPlainIPRange(ipRange string) ([]string, error) {
	spec, err := parseIPRange(ipRange)
	if err != nil {
		return nil, err
	}
	return expandIPRangeSpec(spec), nil
}

// ResolveServersFromInventory resolves group membership and inventory defaults.
func (c *Config) ResolveServersFromInventory() error {
	if len(c.Inventory) == 0 {
		return nil
	}
	c.InventoryWarnings = nil
	groupNames := slices.Sorted(maps.Keys(c.Inventory))
	memberships := make(map[string][]string)
	groupMembers := make(map[string][]string)
	visiting := make(map[string]bool)
	var members func(string) ([]string, error)
	members = func(group string) ([]string, error) {
		if visiting[group] {
			return nil, fmt.Errorf("cyclic inventory group reference involving %q", group)
		}
		if cached, ok := groupMembers[group]; ok {
			return cached, nil
		}
		visiting[group] = true
		hosts := make(map[string]bool)
		expandedHosts, err := expandInventoryHosts(c.Inventory[group].Hosts)
		if err != nil {
			return nil, fmt.Errorf("inventory.%s.%w", group, err)
		}
		for _, host := range expandedHosts {
			if _, nested := c.Inventory[host]; !nested {
				hosts[host] = true
				continue
			}
			nestedHosts, err := members(host)
			if err != nil {
				return nil, err
			}
			for _, nestedHost := range nestedHosts {
				hosts[nestedHost] = true
			}
		}
		delete(visiting, group)
		groupMembers[group] = slices.Sorted(maps.Keys(hosts))
		return groupMembers[group], nil
	}
	for _, group := range groupNames {
		hosts, err := members(group)
		if err != nil {
			return err
		}
		for _, host := range hosts {
			if group == "all" {
				if _, ok := memberships[host]; !ok {
					memberships[host] = nil
				}
				continue
			}
			memberships[host] = append(memberships[host], group)
		}
	}

	all := c.Inventory["all"]
	c.Servers = make([]Server, 0, len(memberships))
	for _, host := range slices.Sorted(maps.Keys(memberships)) {
		groups := memberships[host]
		server := Server{IP: host, Groups: groups, Vars: make(map[string]any), inventoryVarsResolved: true}
		apply := func(layer map[string]any) {
			maps.Copy(server.Vars, layer)
			applyInventoryAuth(&server, layer)
		}
		apply(all.Vars)
		apply(c.groupVarsFiles["all"])
		groupValues := make(map[string]any)
		groupSources := make(map[string]string)
		for _, group := range groups {
			layer := maps.Clone(c.Inventory[group].Vars)
			if layer == nil {
				layer = make(map[string]any)
			}
			maps.Copy(layer, c.groupVarsFiles[group])
			for _, key := range slices.Sorted(maps.Keys(layer)) {
				value := layer[key]
				if previous, ok := groupSources[key]; ok && !reflect.DeepEqual(groupValues[key], value) {
					c.InventoryWarnings = append(c.InventoryWarnings, fmt.Sprintf(
						"Inventory host %q has conflicting %q in groups %q and %q; %q takes precedence.",
						host, key, previous, group, group))
				}
				groupValues[key], groupSources[key] = value, group
			}
			apply(layer)
		}
		apply(c.hostVarsFiles[host])
		apply(all.HostVars[host])
		for _, group := range groups {
			apply(c.Inventory[group].HostVars[host])
		}
		if len(groups) == 0 {
			server.Groups = []string{"all"}
		}
		c.Servers = append(c.Servers, server)
	}
	return nil
}

func applyInventoryAuth(server *Server, layer map[string]any) {
	for _, field := range []struct {
		key   string
		value *string
	}{
		{"default_user", &server.User}, {"user", &server.User},
		{"connection", &server.Connection},
		{"default_password", &server.Password}, {"password", &server.Password},
		{"default_key_path", &server.KeyPath}, {"key_path", &server.KeyPath},
		{"default_key_passphrase", &server.KeyPassphrase}, {"key_passphrase", &server.KeyPassphrase},
		{"default_root_password", &server.RootPassword}, {"root_password", &server.RootPassword},
	} {
		if value, ok := layer[field.key].(string); ok && value != "" {
			*field.value = value
		}
	}
	if agent, ok := layer["use_ssh_agent"].(bool); ok {
		server.UseSSHAgent = &agent
	}
	for _, key := range []string{"default_port", "port"} {
		if value, ok := layer[key].(int); ok && value != 0 {
			server.Port = value
		}
	}
}

// GetGroupVars returns the merged variables for a given group name
// This includes all.vars as defaults
func (c *Config) GetGroupVars(groupName string) map[string]interface{} {
	vars := make(map[string]interface{})

	// Start with all vars
	if allGroup, ok := c.Inventory["all"]; ok {
		for k, v := range allGroup.Vars {
			vars[k] = v
		}
	}

	// Override with group vars
	if group, ok := c.Inventory[groupName]; ok {
		for k, v := range group.Vars {
			vars[k] = v
		}
	}

	return vars
}

// GetHostGroups returns the list of groups a host belongs to
func (c *Config) GetHostGroups(ip string) []string {
	var groups []string

	for groupName, group := range c.Inventory {
		if groupName == "all" {
			continue
		}
		expandedIPs := ExpandInventoryHosts(group.Hosts)
		for _, h := range expandedIPs {
			if h == ip {
				groups = append(groups, groupName)
				break
			}
		}
	}

	return groups
}
