package config

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"gopkg.in/yaml.v3"
)

// Config represents the main configuration structure
type Config struct {
	ExtraVars         map[string]any `yaml:"-" json:"-"`
	ExecutionLimit    string         `yaml:"-" json:"-"`
	groupVarsFiles    map[string]map[string]any
	hostVarsFiles     map[string]map[string]any
	InventoryWarnings []string `yaml:"-" json:"-"`

	PluginLockDir string                 `yaml:"-" json:"-"`
	PluginStore   extension.Store        `yaml:"-" json:"-"`
	BaseDir       string                 `yaml:"-" json:"-"`
	RoleWorkspace string                 `yaml:"-" json:"-"`
	GatherFacts   *bool                  `yaml:"gather_facts,omitempty" json:"gather_facts,omitempty"`
	Concurrency   int                    `yaml:"concurrency" json:"concurrency"`
	Global        GlobalConfig           `yaml:"global,omitempty" json:"global,omitempty"`
	Servers       []Server               `yaml:"servers" json:"servers"`
	Tasks         []Task                 `yaml:"tasks" json:"tasks"`
	Handlers      []Task                 `yaml:"handlers,omitempty" json:"handlers,omitempty"`
	Roles         []string               `yaml:"roles,omitempty" json:"roles,omitempty"`         // Global roles
	GlobalVars    map[string]interface{} `yaml:"vars,omitempty" json:"vars,omitempty"`           // Global variables
	Plays         []Play                 `yaml:"plays,omitempty" json:"plays,omitempty"`         // List of plays
	Inventory     Inventory              `yaml:"inventory,omitempty" json:"inventory,omitempty"` // Group to IP mapping (new format)
}

// InventoryGroup represents a group in the inventory (Ansible-style)
type InventoryGroup struct {
	Vars     map[string]interface{}            `yaml:"vars,omitempty" json:"vars,omitempty"` // Group-level variables
	Hosts    []string                          `yaml:"hosts" json:"hosts"`                   // List of IPs, ranges, or group names
	HostVars map[string]map[string]interface{} `yaml:"-" json:"-"`                           // Per-host variables (keyed by IP)
}

// Inventory is map of group name to group definition
type Inventory map[string]InventoryGroup

// GlobalConfig represents global default settings
type GlobalConfig struct {
	DefaultKeyPassphrase string    `yaml:"default_key_passphrase,omitempty" json:"default_key_passphrase,omitempty"`
	UseSSHAgent          bool      `yaml:"use_ssh_agent,omitempty" json:"use_ssh_agent,omitempty"`
	ProxyJump            []SSHJump `yaml:"proxy_jump,omitempty" json:"proxy_jump,omitempty"`
	DefaultPort          int       `yaml:"default_port,omitempty" json:"default_port,omitempty"`
	DefaultUser          string    `yaml:"default_user,omitempty" json:"default_user,omitempty"`
	DefaultPassword      string    `yaml:"default_password,omitempty" json:"default_password,omitempty"`
	DefaultKeyPath       string    `yaml:"default_key_path,omitempty" json:"default_key_path,omitempty"`
	DefaultRootPassword  string    `yaml:"default_root_password,omitempty" json:"default_root_password,omitempty"`
	LogFile              string    `yaml:"log_file,omitempty" json:"log_file,omitempty"`
	LogLevel             string    `yaml:"log_level,omitempty" json:"log_level,omitempty"`
	MaxLogSize           int64     `yaml:"max_log_size,omitempty" json:"max_log_size,omitempty"` // MB
	MaxLogFiles          int       `yaml:"max_log_files,omitempty" json:"max_log_files,omitempty"`

	// Become settings (全局提权配置)
	Become         bool   `yaml:"become,omitempty" json:"become,omitempty"`                   // 是否启用提权
	BecomeMethod   string `yaml:"become_method,omitempty" json:"become_method,omitempty"`     // sudo 或 su (默认 sudo)
	BecomeUser     string `yaml:"become_user,omitempty" json:"become_user,omitempty"`         // 提权到哪个用户 (默认 root)
	BecomePassword string `yaml:"become_password,omitempty" json:"become_password,omitempty"` // 提权密码 (敏感数据)

	// Security settings
	StrictHostKeyCheck *bool                   `yaml:"strict_host_key_check,omitempty" json:"strict_host_key_check,omitempty"`
	KnownHostsPath     string                  `yaml:"known_hosts_path,omitempty" json:"known_hosts_path,omitempty"`
	TransferSecurity   *TransferSecurityConfig `yaml:"transfer_security,omitempty" json:"transfer_security,omitempty"`
	InventoryScript    *InventoryScriptConfig  `yaml:"inventory_script,omitempty" json:"inventory_script,omitempty"`
	ConnectionPool     *ConnectionPoolConfig   `yaml:"connection_pool,omitempty" json:"connection_pool,omitempty"`

	// Sensitive keys configuration
	Sensitive *SensitiveConfig `yaml:"sensitive,omitempty" json:"sensitive,omitempty"`
}

// TransferSecurityConfig 文件传输安全配置
type TransferSecurityConfig struct {
	AllowPathTraversal bool     `yaml:"allow_path_traversal,omitempty" json:"allow_path_traversal,omitempty"`
	RequireAbsolute    bool     `yaml:"require_absolute,omitempty" json:"require_absolute,omitempty"`
	MaxFileSize        int64    `yaml:"max_file_size,omitempty" json:"max_file_size,omitempty"` // 字节
	AllowedDirectories []string `yaml:"allowed_directories,omitempty" json:"allowed_directories,omitempty"`
}

// InventoryScriptConfig 库存脚本安全配置
type InventoryScriptConfig struct {
	Timeout           int64    `yaml:"timeout,omitempty" json:"timeout,omitempty"`                 // 秒
	MaxOutputSize     int64    `yaml:"max_output_size,omitempty" json:"max_output_size,omitempty"` // 字节
	AllowSubdirs      bool     `yaml:"allow_subdirs,omitempty" json:"allow_subdirs,omitempty"`
	AllowedDirs       []string `yaml:"allowed_dirs,omitempty" json:"allowed_dirs,omitempty"`
	RequireExecutable bool     `yaml:"require_executable,omitempty" json:"require_executable,omitempty"`
}

// ConnectionPoolConfig 连接池配置
type ConnectionPoolConfig struct {
	MaxIdleTime     string `yaml:"max_idle_time,omitempty" json:"max_idle_time,omitempty"` // 如 "5m"
	MaxPoolSize     int    `yaml:"max_pool_size,omitempty" json:"max_pool_size,omitempty"`
	CleanupInterval string `yaml:"cleanup_interval,omitempty" json:"cleanup_interval,omitempty"` // 如 "1m"
}

// SensitiveConfig 敏感关键词配置
type SensitiveConfig struct {
	// Keywords 精确匹配的敏感关键词（扩展默认的 SensitiveKeys）
	Keywords []string `yaml:"keywords,omitempty" json:"keywords,omitempty"`
	// Patterns 模糊匹配的敏感模式（扩展默认的 sensitiveWords）
	Patterns []string `yaml:"patterns,omitempty" json:"patterns,omitempty"`
}

// Server represents a target server configuration
type Server struct {
	SSHDialContext        func(context.Context, string, string) (net.Conn, error) `yaml:"-" json:"-"`
	Connection            string                                                  `yaml:"connection,omitempty" json:"connection,omitempty"`
	KeyPassphrase         string                                                  `yaml:"key_passphrase,omitempty" json:"key_passphrase,omitempty"`
	UseSSHAgent           *bool                                                   `yaml:"use_ssh_agent,omitempty" json:"use_ssh_agent,omitempty"`
	ProxyJump             *[]SSHJump                                              `yaml:"proxy_jump,omitempty" json:"proxy_jump,omitempty"`
	inventoryVarsResolved bool
	AssetGroupVars        map[string]map[string]any `yaml:"-" json:"-"`
	AssetID               int64                     `yaml:"-" json:"-"` // Local inventory identity, supplied by the SDK.
	AssetName             string                    `yaml:"-" json:"-"`
	Vars                  map[string]interface{}    `yaml:"vars,omitempty" json:"vars,omitempty"`
	IP                    string                    `yaml:"ip" json:"ip"`
	Port                  int                       `yaml:"port,omitempty" json:"port,omitempty"`
	User                  string                    `yaml:"user,omitempty" json:"user,omitempty"`
	Password              string                    `yaml:"password,omitempty" json:"password,omitempty"`
	KeyPath               string                    `yaml:"key_path,omitempty" json:"key_path,omitempty"`
	RootPassword          string                    `yaml:"root_password,omitempty" json:"root_password,omitempty"`
	ExplicitSSHAuth       bool                      `yaml:"explicit_ssh_auth,omitempty" json:"explicit_ssh_auth,omitempty"`
	Groups                []string                  `yaml:"groups,omitempty" json:"groups,omitempty"` // Groups this server belongs to (set from inventory)
}

// LoopControl controls loop behavior
type LoopControl struct {
	IndexedItems bool   `yaml:"indexed_items,omitempty" json:"indexed_items,omitempty"` // Enable with_indexed_items behavior
	Label        string `yaml:"label,omitempty" json:"label,omitempty"`                 // Custom label for loop items
}

// Task represents a task to be executed
type Task struct {
	Connection        string `yaml:"connection,omitempty" json:"connection,omitempty"`
	Compensate        []Task `yaml:"compensate,omitempty" json:"compensate,omitempty"`
	invalidCompensate bool
	ignoreErrorsSet   bool
	invalidTimeout    bool
	Timeout           string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	SourceDir         string `yaml:"-" json:"-"`
	RoleDir           string `yaml:"-" json:"-"`
	TaskFileDir       string `yaml:"-" json:"-"`
	ExecutionID       string `yaml:"-" json:"-"`
	NoLog             bool   `yaml:"no_log,omitempty" json:"no_log,omitempty"`
	Diff              *bool  `yaml:"diff,omitempty" json:"diff,omitempty"`
	Name              string `yaml:"name" json:"name"`
	Type              string `yaml:"type" json:"type"` // Plugin type (e.g., "shell", "file", "transfer_file", "set_fact")

	// 高级特性（可选）
	When         interface{}  `yaml:"when,omitempty" json:"when,omitempty"`                   // Condition to execute (string or []string for multiple conditions)
	Tags         []string     `yaml:"tags,omitempty" json:"tags,omitempty"`                   // Task tags
	Notify       []string     `yaml:"notify,omitempty" json:"notify,omitempty"`               // Handlers to notify
	Loop         interface{}  `yaml:"loop,omitempty" json:"loop,omitempty"`                   // Loop items (supports: list, "with_items" syntax, or map with items/with_indexed_items)
	LoopControl  *LoopControl `yaml:"loop_control,omitempty" json:"loop_control,omitempty"`   // Loop control options
	IgnoreErrors bool         `yaml:"ignore_errors,omitempty" json:"ignore_errors,omitempty"` // Continue on error

	// Register: 将任务结果保存到变量
	Register string `yaml:"register,omitempty" json:"register,omitempty"` // Variable name to register result

	// Failed when: 自定义失败条件
	FailedWhen string `yaml:"failed_when,omitempty" json:"failed_when,omitempty"`

	// Changed when: 自定义变更条件
	ChangedWhen string `yaml:"changed_when,omitempty" json:"changed_when,omitempty"`

	// Until/Retries/Delay: 轮询直到成功模式
	Until   string `yaml:"until,omitempty" json:"until,omitempty"`     // Condition to meet (retry until this is true)
	Retries int    `yaml:"retries,omitempty" json:"retries,omitempty"` // Max retry attempts (default 3)
	Delay   int    `yaml:"delay,omitempty" json:"delay,omitempty"`     // Delay between retries in seconds (default 5)

	// Delegate to: 委托任务到其他主机
	DelegateTo string `yaml:"delegate_to,omitempty" json:"delegate_to,omitempty"` // Execute on this host instead

	// Run once: 强制任务仅执行一次
	RunOnce bool `yaml:"run_once,omitempty" json:"run_once,omitempty"` // Execute only once across all hosts

	// Become: 提权配置 (任务级别覆盖全局)
	Become         *bool  `yaml:"become,omitempty" json:"become,omitempty"`                   // 是否启用提权 (nil = 继承全局)
	BecomeMethod   string `yaml:"become_method,omitempty" json:"become_method,omitempty"`     // sudo 或 su (默认 sudo)
	BecomeUser     string `yaml:"become_user,omitempty" json:"become_user,omitempty"`         // 提权到哪个用户 (默认 root)
	BecomePassword string `yaml:"become_password,omitempty" json:"become_password,omitempty"` // 提权密码 (敏感数据)

	// Block/Rescue/Always: 结构化错误处理
	Block  []Task `yaml:"block,omitempty" json:"block,omitempty"`   // 任务块 (与 block 类型任务同名，需通过是否存在 Block 判断)
	Rescue []Task `yaml:"rescue,omitempty" json:"rescue,omitempty"` // 错误时执行的任务
	Always []Task `yaml:"always,omitempty" json:"always,omitempty"` // 无论成功失败都执行的任务

	// Async: 异步任务执行
	Async int `yaml:"async,omitempty" json:"async,omitempty"` // 异步执行时长(秒)，0=同步执行
	Poll  int `yaml:"poll,omitempty" json:"poll,omitempty"`   // 轮询间隔秒数，0=fire-and-forget

	// 插件参数
	Args map[string]interface{} `yaml:"args" json:"args"`
}

// Play represents a collection of roles and tasks for a set of hosts
type Play struct {
	Connection  string                 `yaml:"connection,omitempty" json:"connection,omitempty"`
	GatherFacts *bool                  `yaml:"gather_facts,omitempty" json:"gather_facts,omitempty"`
	Name        string                 `yaml:"name" json:"name"`
	Hosts       string                 `yaml:"hosts" json:"hosts"`                           // Host matching pattern (e.g. "all", "webservers")
	Vars        map[string]interface{} `yaml:"vars,omitempty" json:"vars,omitempty"`         // Play-level variables
	Roles       []string               `yaml:"roles,omitempty" json:"roles,omitempty"`       // Roles to run in this play
	Tasks       []Task                 `yaml:"tasks,omitempty" json:"tasks,omitempty"`       // Tasks to run in this play
	Handlers    []Task                 `yaml:"handlers,omitempty" json:"handlers,omitempty"` // Handlers for this play
	Serial      interface{}            `yaml:"serial,omitempty" json:"serial,omitempty"`     // Batch size for rolling updates: int, string ("20%"), or list ([1, "20%"])
}

// ShouldGatherFacts 返回 Play 是否应在执行任务前自动采集目标主机事实（未显式关闭时默认开启）
func (p Play) ShouldGatherFacts() bool {
	return p.GatherFacts == nil || *p.GatherFacts
}

// LoadConfig loads configuration from YAML file
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	// Get the directory of the config file for loading group_vars/host_vars
	configDir := filepath.Dir(path)

	return parseConfig(data, false, configDir)
}

// LoadConfigFromJSON loads configuration from a JSON string
func LoadConfigFromJSON(jsonStr string) (*Config, error) {
	return parseConfig([]byte(jsonStr), true, "")
}

// LoadConfigFromYAML loads configuration from a YAML string
func LoadConfigFromYAML(yamlStr string) (*Config, error) {
	return parseConfig([]byte(yamlStr), false, "")
}

func parseConfig(data []byte, isJSON bool, configDir string) (*Config, error) {
	return parseConfigWithRoleWorkspace(data, isJSON, configDir, "")
}

func parseConfigWithRoleWorkspace(data []byte, isJSON bool, configDir, roleWorkspace string) (*Config, error) {
	cfg, err := parseConfigDocument(data, isJSON)
	if err != nil {
		return nil, err
	}
	return processConfig(cfg, configDir, roleWorkspace)
}

// ParseInlineDocument parses the supplied text without loading roles, variable
// files, includes, or expanding inventory. Use this for untrusted drafts.
func ParseInlineDocument(text string) (*Config, error) {
	cfg, err := parseConfigDocument([]byte(text), false)
	if err != nil {
		return nil, err
	}
	if len(cfg.Plays) == 0 && len(cfg.Tasks) > 0 {
		cfg.Plays = []Play{{Name: "Default Play", Hosts: "all", GatherFacts: cfg.GatherFacts, Tasks: cfg.Tasks, Handlers: cfg.Handlers}}
	}
	return cfg, nil
}

func parseConfigDocument(data []byte, isJSON bool) (*Config, error) {
	// First unmarshal into a generic map to avoid type mismatch issues,
	// especially for inventory which has different formats
	var root interface{}
	if isJSON {
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, err
		}
	} else {
		if err := yaml.Unmarshal(data, &root); err != nil {
			return nil, err
		}
	}
	normalized, err := yaml.Marshal(root)
	if err != nil {
		return nil, err
	}
	if err = yaml.Unmarshal(normalized, &root); err != nil {
		return nil, err
	}
	if plays, ok := root.([]interface{}); ok {
		root = map[string]interface{}{"plays": plays}
	}
	rawData, ok := root.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("configuration must be an object or a play list")
	}

	// Now manually extract and convert fields to avoid type issues
	cfg := &Config{}

	// Extract simple fields
	if v, ok := rawData["concurrency"].(int); ok {
		cfg.Concurrency = v
	}
	if raw, exists := rawData["gather_facts"]; exists && raw != nil {
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("gather_facts must be a boolean")
		}
		cfg.GatherFacts = &b
	}

	// Handle Global config
	if globalData, ok := rawData["global"].(map[string]interface{}); ok {
		cfg.Global = parseGlobalConfig(globalData)
		if raw, ok := globalData["proxy_jump"]; ok {
			jumps, err := parseSSHJumps(raw)
			if err != nil {
				return nil, fmt.Errorf("global.%w", err)
			}
			cfg.Global.ProxyJump = jumps
		}
	}

	// Handle Tasks
	if tasksData, ok := rawData["tasks"].([]interface{}); ok {
		cfg.Tasks = parseTasks(tasksData)
	}

	// Handle Handlers
	if handlersData, ok := rawData["handlers"].([]interface{}); ok {
		cfg.Handlers = parseTasks(handlersData)
	}

	// Handle Roles
	if rolesData, ok := rawData["roles"].([]interface{}); ok {
		for _, r := range rolesData {
			if role, ok := r.(string); ok {
				cfg.Roles = append(cfg.Roles, role)
			}
		}
	}

	// Handle GlobalVars
	if varsData, ok := rawData["vars"].(map[string]interface{}); ok {
		cfg.GlobalVars = varsData
	}

	// Handle Plays
	if playsData, ok := rawData["plays"].([]interface{}); ok {
		plays, err := parsePlays(playsData)
		if err != nil {
			return nil, err
		}
		cfg.Plays = plays
	}

	if err := parseTargetInventory(cfg, rawData); err != nil {
		return nil, err
	}

	return cfg, nil
}

// ResolveTargetInventory loads host and group membership without loading roles or configuring execution.
func ResolveTargetInventory(raw map[string]interface{}) (*Config, error) {
	cfg := &Config{}
	if err := parseTargetInventory(cfg, raw); err != nil {
		return nil, err
	}
	if err := cfg.resolveTargets(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func parseTargetInventory(cfg *Config, rawData map[string]interface{}) error {
	// Handle Servers
	if serversData, ok := rawData["servers"].([]interface{}); ok {
		for _, s := range serversData {
			if serverMap, ok := s.(map[string]interface{}); ok {
				server := parseServer(serverMap)
				if raw, ok := serverMap["proxy_jump"]; ok {
					jumps, err := parseSSHJumps(raw)
					if err != nil {
						return fmt.Errorf("servers[%d].%w", len(cfg.Servers), err)
					}
					server.ProxyJump = &jumps
				}
				cfg.Servers = append(cfg.Servers, server)
			}
		}
	}

	// Handle Inventory
	if invData, ok := rawData["inventory"]; ok {
		parsedInv, err := ParseInventory(invData)
		if err != nil {
			return fmt.Errorf("failed to parse inventory: %w", err)
		}
		cfg.Inventory = parsedInv
	}

	return nil
}

func parseGlobalConfig(data map[string]interface{}) GlobalConfig {
	global := GlobalConfig{}
	raw, _ := json.Marshal(data)
	_ = json.Unmarshal(raw, &global)

	if v, ok := data["default_port"].(int); ok {
		global.DefaultPort = v
	}
	if v, ok := data["default_user"].(string); ok {
		global.DefaultUser = v
	}
	if v, ok := data["default_password"].(string); ok {
		global.DefaultPassword = v
	}
	if v, ok := data["default_key_path"].(string); ok {
		global.DefaultKeyPath = v
	}
	if v, ok := data["default_root_password"].(string); ok {
		global.DefaultRootPassword = v
	}
	if v, ok := data["log_file"].(string); ok {
		global.LogFile = v
	}
	if v, ok := data["log_level"].(string); ok {
		global.LogLevel = v
	}
	if v, ok := data["max_log_size"].(int64); ok {
		global.MaxLogSize = v
	}
	if v, ok := data["max_log_files"].(int); ok {
		global.MaxLogFiles = v
	}
	if v, ok := data["become"].(bool); ok {
		global.Become = v
	}
	if v, ok := data["become_method"].(string); ok {
		global.BecomeMethod = v
	}
	if v, ok := data["become_user"].(string); ok {
		global.BecomeUser = v
	}
	if v, ok := data["become_password"].(string); ok {
		global.BecomePassword = v
	}
	if v, ok := data["strict_host_key_check"].(bool); ok {
		global.StrictHostKeyCheck = &v
	}
	if v, ok := data["known_hosts_path"].(string); ok {
		global.KnownHostsPath = v
	}

	return global
}

func parseServer(data map[string]interface{}) Server {
	server := Server{Connection: ReadConnection(data)}
	if v, ok := data["vars"].(map[string]interface{}); ok {
		server.Vars = v
	}
	if v, ok := data["groups"].([]interface{}); ok {
		for _, g := range v {
			if name, ok := g.(string); ok {
				server.Groups = append(server.Groups, name)
			}
		}
	}

	if v, ok := data["ip"].(string); ok {
		server.IP = v
	}
	if v, ok := data["port"].(int); ok {
		server.Port = v
	}
	if v, ok := data["user"].(string); ok {
		server.User = v
	}
	if v, ok := data["password"].(string); ok {
		server.Password = v
	}
	if v, ok := data["key_path"].(string); ok {
		server.KeyPath = v
	}
	if v, ok := data["root_password"].(string); ok {
		server.RootPassword = v
	}
	server.ExplicitSSHAuth, _ = data["explicit_ssh_auth"].(bool)
	server.KeyPassphrase, _ = data["key_passphrase"].(string)
	if agent, ok := data["use_ssh_agent"].(bool); ok {
		server.UseSSHAgent = &agent
	}

	return server
}

func parseTask(data map[string]interface{}) Task {
	task := Task{Connection: ReadConnection(data)}
	if v, ok := data["no_log"].(bool); ok {
		task.NoLog = v
	}
	if v, ok := data["diff"].(bool); ok {
		task.Diff = &v
	}

	if v, ok := data["name"].(string); ok {
		task.Name = v
	}
	if v, ok := data["type"].(string); ok {
		task.Type = v
	}
	if v, ok := data["when"]; ok {
		task.When = v
	}
	if v, ok := data["tags"].([]interface{}); ok {
		for _, t := range v {
			if ts, ok := t.(string); ok {
				task.Tags = append(task.Tags, ts)
			}
		}
	}
	if v, ok := data["notify"].([]interface{}); ok {
		for _, n := range v {
			if ns, ok := n.(string); ok {
				task.Notify = append(task.Notify, ns)
			}
		}
	}
	if v, ok := data["loop"]; ok {
		task.Loop = v
	}
	if v, ok := data["ignore_errors"].(bool); ok {
		task.IgnoreErrors = v
		task.ignoreErrorsSet = true
	}
	if raw, ok := data["timeout"]; ok {
		task.Timeout, task.invalidTimeout = parseTaskTimeout(raw)
	}
	if v, ok := data["register"].(string); ok {
		task.Register = v
	}
	if v, ok := data["failed_when"].(string); ok {
		task.FailedWhen = v
	}
	if v, ok := data["failed_when"].(bool); ok {
		task.FailedWhen = strconv.FormatBool(v)
	}
	if v, ok := data["changed_when"].(string); ok {
		task.ChangedWhen = v
	}
	if v, ok := data["changed_when"].(bool); ok {
		task.ChangedWhen = strconv.FormatBool(v)
	}
	if v, ok := data["until"].(string); ok {
		task.Until = v
	}
	if v, ok := data["retries"].(int); ok {
		task.Retries = v
	}
	if v, ok := data["delay"].(int); ok {
		task.Delay = v
	}
	if v, ok := data["delegate_to"].(string); ok {
		task.DelegateTo = v
	}
	if v, ok := data["run_once"].(bool); ok {
		task.RunOnce = v
	}
	if v, ok := data["async"].(int); ok {
		task.Async = v
	}
	if v, ok := data["poll"].(int); ok {
		task.Poll = v
	}
	if v, ok := data["args"].(map[string]interface{}); ok {
		task.Args = v
	}

	// Handle become
	if v, ok := data["become"].(bool); ok {
		task.Become = &v
	}
	if v, ok := data["become_method"].(string); ok {
		task.BecomeMethod = v
	}
	if v, ok := data["become_user"].(string); ok {
		task.BecomeUser = v
	}
	if v, ok := data["become_password"].(string); ok {
		task.BecomePassword = v
	}

	// Handle loop_control
	if lcData, ok := data["loop_control"].(map[string]interface{}); ok {
		task.LoopControl = &LoopControl{}
		if v, ok := lcData["indexed_items"].(bool); ok {
			task.LoopControl.IndexedItems = v
		}
		if v, ok := lcData["label"].(string); ok {
			task.LoopControl.Label = v
		}
	}

	// Handle Block/Rescue/Always
	if blockData, ok := data["block"].([]interface{}); ok {
		for _, b := range blockData {
			if bm, ok := b.(map[string]interface{}); ok {
				task.Block = append(task.Block, parseTask(bm))
			}
		}
	}
	if rescueData, ok := data["rescue"].([]interface{}); ok {
		for _, r := range rescueData {
			if rm, ok := r.(map[string]interface{}); ok {
				task.Rescue = append(task.Rescue, parseTask(rm))
			}
		}
	}
	if alwaysData, ok := data["always"].([]interface{}); ok {
		for _, a := range alwaysData {
			if am, ok := a.(map[string]interface{}); ok {
				task.Always = append(task.Always, parseTask(am))
			}
		}
	}

	if raw, exists := data["compensate"]; exists {
		items, ok := raw.([]interface{})
		task.invalidCompensate = !ok
		for _, entry := range items {
			if value, ok := entry.(map[string]interface{}); ok {
				task.Compensate = append(task.Compensate, parseTask(value))
			} else {
				task.invalidCompensate = true
			}
		}
	}

	return task
}

func parseTasks(data []interface{}) []Task {
	var tasks []Task
	for _, t := range data {
		if tm, ok := t.(map[string]interface{}); ok {
			tasks = append(tasks, parseTask(tm))
		}
	}
	return tasks
}

// ParseTaskList loads an included task list with the same types as inline tasks.
func ParseTaskList(data []byte) ([]Task, error) {
	var tasks []interface{}
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		return nil, err
	}
	return parseTasks(tasks), nil
}

func parsePlay(data map[string]interface{}) (Play, error) {
	play := Play{Connection: ReadConnection(data)}
	play.Serial = data["serial"]

	if raw, exists := data["gather_facts"]; exists && raw != nil {
		b, ok := raw.(bool)
		if !ok {
			return Play{}, fmt.Errorf("gather_facts must be a boolean")
		}
		play.GatherFacts = &b
	}
	if v, ok := data["name"].(string); ok {
		play.Name = v
	}
	if v, ok := data["hosts"].(string); ok {
		play.Hosts = v
	}
	if v, ok := data["vars"].(map[string]interface{}); ok {
		play.Vars = v
	}
	if v, ok := data["roles"].([]interface{}); ok {
		for _, r := range v {
			if rs, ok := r.(string); ok {
				play.Roles = append(play.Roles, rs)
			}
		}
	}
	if v, ok := data["tasks"].([]interface{}); ok {
		play.Tasks = parseTasks(v)
	}
	if v, ok := data["handlers"].([]interface{}); ok {
		play.Handlers = parseTasks(v)
	}

	return play, nil
}

func parsePlays(data []interface{}) ([]Play, error) {
	var plays []Play
	for i, p := range data {
		if pm, ok := p.(map[string]interface{}); ok {
			play, err := parsePlay(pm)
			if err != nil {
				return nil, fmt.Errorf("plays[%d]: %w", i, err)
			}
			plays = append(plays, play)
		}
	}
	return plays, nil
}

func processConfig(cfg *Config, configDir, roleWorkspace string) (*Config, error) {
	cfg.RoleWorkspace = roleWorkspace
	if configDir != "" {
		cfg.BaseDir, _ = filepath.Abs(configDir)
	} else {
		cfg.BaseDir, _ = os.Getwd()
	}
	// Set default concurrency if not specified
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 5
	}

	// Load group_vars and host_vars if config directory is provided
	if err := loadGroupAndHostVars(cfg, cfg.BaseDir); err != nil {
		return nil, fmt.Errorf("failed to load group_vars/host_vars: %w", err)
	}

	// Step 1: Set default security configurations
	if cfg.Global.StrictHostKeyCheck == nil {
		defaultStrict := true
		cfg.Global.StrictHostKeyCheck = &defaultStrict
	}

	// Set default transfer security
	if cfg.Global.TransferSecurity == nil {
		cfg.Global.TransferSecurity = &TransferSecurityConfig{
			AllowPathTraversal: false,
			RequireAbsolute:    true,
			MaxFileSize:        100 * 1024 * 1024, // 100MB
			AllowedDirectories: nil,               // An explicit allowlist can restrict destinations.
		}
	}

	// Set default inventory script config
	if cfg.Global.InventoryScript == nil {
		cfg.Global.InventoryScript = &InventoryScriptConfig{
			Timeout:           30,
			MaxOutputSize:     1024 * 1024, // 1MB
			AllowSubdirs:      false,
			AllowedDirs:       []string{"./", "/opt/scripts", "/usr/local/bin"},
			RequireExecutable: true,
		}
	}

	// Set default connection pool config
	if cfg.Global.ConnectionPool == nil {
		cfg.Global.ConnectionPool = &ConnectionPoolConfig{
			MaxIdleTime:     "5m",
			MaxPoolSize:     100,
			CleanupInterval: "1m",
		}
	}

	// Configure sensitive keys from config (extends defaults)
	if cfg.Global.Sensitive != nil {
		plugin.ConfigureSensitiveKeys(cfg.Global.Sensitive.Keywords, cfg.Global.Sensitive.Patterns)
	}

	if err := cfg.resolveTargets(); err != nil {
		return nil, err
	}

	if err := cfg.resolveSSHPaths(); err != nil {
		return nil, err
	}

	// Step 4: Load roles if specified (Legacy support for top-level roles)
	var allRoleTasks []Task
	var allRoleHandlers []Task
	for _, roleName := range cfg.Roles {
		roleTasks, roleHandlers, err := cfg.loadRole(roleName, configDir, roleWorkspace)
		if err != nil {
			return nil, fmt.Errorf("failed to load role '%s': %w", roleName, err)
		}
		allRoleTasks = append(allRoleTasks, roleTasks...)
		allRoleHandlers = append(allRoleHandlers, roleHandlers...)
	}
	cfg.Tasks = append(allRoleTasks, cfg.Tasks...)
	cfg.Handlers = append(allRoleHandlers, cfg.Handlers...)

	// Default play handling...
	if len(cfg.Plays) == 0 && len(cfg.Tasks) > 0 {
		cfg.Plays = []Play{
			{
				Name:        "Default Play",
				Hosts:       "all",
				GatherFacts: cfg.GatherFacts,
				Tasks:       cfg.Tasks,
			},
		}
	}

	for i := range cfg.Plays {
		var playRoleTasks []Task
		var playRoleHandlers []Task
		for _, roleName := range cfg.Plays[i].Roles {
			rt, rh, err := cfg.loadRole(roleName, configDir, roleWorkspace)
			if err != nil {
				return nil, fmt.Errorf("failed to load role '%s' for play '%s': %w", roleName, cfg.Plays[i].Name, err)
			}
			playRoleTasks = append(playRoleTasks, rt...)
			playRoleHandlers = append(playRoleHandlers, rh...)
		}
		cfg.Plays[i].Tasks = append(playRoleTasks, cfg.Plays[i].Tasks...)
		cfg.Plays[i].Handlers = append(append(playRoleHandlers, cfg.Handlers...), cfg.Plays[i].Handlers...)
	}

	return cfg, nil
}

func (cfg *Config) resolveTargets() error {
	// Expand IP ranges in the Servers list.
	var expandedServers []Server
	for _, s := range cfg.Servers {
		expandedIPs := expandIPRange(s.IP)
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

// Validate performs basic validation of the configuration
func (c *Config) Validate() error {
	if len(c.Servers) == 0 {
		return fmt.Errorf("no servers defined")
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for i, server := range c.Servers {
		if err := ValidateConnection(server.Connection); err != nil {
			return fmt.Errorf("server %d: %w", i, err)
		}
		if server.IP == "" {
			return fmt.Errorf("server %d: IP is required", i)
		}
	}

	return c.ValidatePlayTasks()
}

// PluginDirectory contains the lock for the current main playbook.
func (c *Config) PluginDirectory() string {
	if c.PluginLockDir != "" {
		return c.PluginLockDir
	}
	return c.BaseDir
}

func (c *Config) NewPluginResolver(execution bool) (*extension.PluginResolver, error) {
	var lock extension.ProjectLock
	if dir := c.PluginDirectory(); dir != "" {
		var err error
		lock, err = extension.ReadLock(dir)
		if err != nil {
			return nil, err
		}
	}
	store := c.PluginStore
	if store == "" {
		store = extension.DefaultStore()
	}
	return store.NewResolver(lock, execution), nil
}

func (c *Config) ResolvePlugins(execution bool) (map[string]extension.Selected, error) {
	resolver, err := c.NewPluginResolver(execution)
	if err != nil {
		return nil, err
	}
	return c.ResolveReferencedPlugins(resolver)
}

// ResolveReferencedPlugins checks task declarations and expanded roles. The
// contents of include_tasks are resolved separately when execution reaches them.
func (c *Config) ResolveReferencedPlugins(resolver *extension.PluginResolver) (map[string]extension.Selected, error) {
	names := make(map[string]struct{})
	var collect func(tasks []Task)
	collect = func(tasks []Task) {
		for _, task := range tasks {
			if extension.ValidID(task.Type) {
				names[task.Type] = struct{}{}
			}
			collect(task.Block)
			collect(task.Rescue)
			collect(task.Always)
			collect(task.Compensate)
		}
	}
	for _, play := range c.Plays {
		collect(play.Tasks)
		collect(play.Handlers)
	}
	ids := make([]string, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	plugins := make(map[string]extension.Selected, len(ids))
	for _, id := range ids {
		selected, err := resolver.Resolve(id)
		if err != nil {
			return nil, err
		}
		plugins[id] = selected
	}
	return plugins, nil
}

// ValidatePlayTasks validates the visible play and task structure without checking
// for resolved hosts. This is also used for inline drafts.
func (c *Config) ValidatePlayTasks() error {
	plugins, err := c.ResolvePlugins(false)
	if err != nil {
		return err
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for pIdx := range c.Plays {
		if err := ValidateConnection(c.Plays[pIdx].Connection); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if c.Plays[pIdx].Hosts == "" {
			return fmt.Errorf("play %d (%s): hosts pattern is required", pIdx, c.Plays[pIdx].Name)
		}

		if err := validateTasks(c.Plays[pIdx].Tasks, plugins); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if err := validateTasks(c.Plays[pIdx].Handlers, plugins); err != nil {
			return fmt.Errorf("play %d handlers: %w", pIdx, err)
		}
	}

	return nil
}

// GetEffectiveServer returns a server with global defaults applied
func (c *Config) GetEffectiveServer(server Server) Server {
	return c.Global.EffectiveServer(server)
}

func (g GlobalConfig) EffectiveServer(server Server) Server {
	result := server

	if result.Port == 0 {
		result.Port = g.DefaultPort
		if result.Port == 0 {
			result.Port = 22 // Final fallback
		}
	}

	if !result.ExplicitSSHAuth {
		if result.User == "" {
			result.User = g.DefaultUser
			if result.User == "" {
				result.User = "root"
			}
		}
		if result.Password == "" {
			result.Password = g.DefaultPassword
		}
		if result.KeyPath == "" {
			result.KeyPath = g.DefaultKeyPath
			if result.KeyPassphrase == "" {
				result.KeyPassphrase = g.DefaultKeyPassphrase
			}
		}
	}

	if result.UseSSHAgent == nil {
		agent := g.UseSSHAgent && !result.ExplicitSSHAuth
		result.UseSSHAgent = &agent
	}
	if result.ProxyJump == nil && len(g.ProxyJump) != 0 {
		result.ProxyJump = &g.ProxyJump
	}
	if result.RootPassword == "" {
		result.RootPassword = g.DefaultRootPassword
	}

	return result
}

// CalculateBatches partitions a slice of servers into batches according to serial configuration.
// serial can be an int, string (e.g. "30%"), or slice of items.
// If serial is nil or not specified, all servers are placed in a single batch.
func CalculateBatches(servers []Server, serial interface{}) [][]Server {
	if len(servers) == 0 {
		return [][]Server{}
	}
	if serial == nil {
		return [][]Server{servers}
	}

	total := len(servers)
	var batchSizes []int

	switch v := serial.(type) {
	case []interface{}:
		for _, item := range v {
			size := parseSingleBatchSize(item, total)
			if size > 0 {
				batchSizes = append(batchSizes, size)
			}
		}
	case []int:
		for _, item := range v {
			if item > 0 {
				batchSizes = append(batchSizes, item)
			}
		}
	default:
		size := parseSingleBatchSize(v, total)
		if size > 0 {
			batchSizes = append(batchSizes, size)
		}
	}

	if len(batchSizes) == 0 {
		return [][]Server{servers}
	}

	var batches [][]Server
	idx := 0
	patternIdx := 0

	for idx < total {
		size := batchSizes[patternIdx]
		if patternIdx < len(batchSizes)-1 {
			patternIdx++
		}
		if size <= 0 {
			size = 1
		}
		end := idx + size
		if end > total {
			end = total
		}
		batches = append(batches, servers[idx:end])
		idx = end
	}

	return batches
}

func parseSingleBatchSize(item interface{}, total int) int {
	if item == nil {
		return 0
	}
	switch v := item.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case int32:
		return int(v)
	case float64:
		return int(v)
	case string:
		str := strings.TrimSpace(v)
		if strings.HasSuffix(str, "%") {
			pctStr := strings.TrimSpace(strings.TrimSuffix(str, "%"))
			pct, err := strconv.ParseFloat(pctStr, 64)
			if err != nil || pct <= 0 {
				return 0
			}
			calculated := int(float64(total) * pct / 100.0)
			if calculated < 1 && total > 0 {
				calculated = 1
			}
			return calculated
		}
		num, err := strconv.Atoi(str)
		if err == nil {
			return num
		}
	}
	return 0
}

// LoadConfigWithBase resolves roles and variable files relative to an explicit workspace.
func LoadConfigWithBase(text, baseDir string) (*Config, error) {
	return parseConfig([]byte(text), false, baseDir)
}

// LoadConfigWithRoleWorkspace checks a private role workspace first while using baseDir for playbook files.
func LoadConfigWithRoleWorkspace(text, baseDir, roleWorkspace string) (*Config, error) {
	return parseConfigWithRoleWorkspace([]byte(text), false, baseDir, roleWorkspace)
}

func validateTasks(tasks []Task, plugins map[string]extension.Selected) error {
	for i := range tasks {
		task := &tasks[i]
		if err := task.ValidateExecutionControls(); err != nil {
			return err
		}
		if err := ValidateConnection(task.Connection); err != nil {
			return fmt.Errorf("task %q: %w", task.Name, err)
		}
		if task.Name == "" {
			task.Name = fmt.Sprintf("Task %d", i)
		}
		if task.invalidCompensate {
			return fmt.Errorf("task %q: compensate must be a list of tasks", task.Name)
		}
		if len(task.Compensate) > 0 {
			if task.Loop != nil || task.Async > 0 || task.DelegateTo != "" || len(task.Block) > 0 ||
				task.Type == "include_tasks" || task.Type == "include_vars" || task.Type == "include_role" {
				return fmt.Errorf("task %q: compensate requires a synchronous task on the current host", task.Name)
			}
			for _, action := range task.Compensate {
				if len(action.Compensate) > 0 || action.Loop != nil || action.Async > 0 || action.DelegateTo != "" ||
					action.RunOnce || action.IgnoreErrors || len(action.Block) > 0 || action.Type == "include_tasks" || action.Type == "include_vars" || action.Type == "include_role" {
					return fmt.Errorf("task %q: compensation steps must be synchronous tasks on the current host", task.Name)
				}
			}
			if err := validateTasks(task.Compensate, plugins); err != nil {
				return fmt.Errorf("task %q compensation: %w", task.Name, err)
			}
		}

		if len(task.Block) > 0 {
			if err := validateTasks(task.Block, plugins); err != nil {
				return err
			}
			if err := validateTasks(task.Rescue, plugins); err != nil {
				return err
			}
			if err := validateTasks(task.Always, plugins); err != nil {
				return err
			}
			continue
		}
		if task.Type == "include_tasks" || task.Type == "include_vars" {
			if _, ok := task.Args["file"]; !ok {
				return fmt.Errorf("%s requires file", task.Type)
			}
			continue
		}
		if task.Type == "include_role" {
			rawName, ok := task.Args["name"]
			if !ok {
				return fmt.Errorf("task %q: include_role requires name", task.Name)
			}
			roleName, ok := rawName.(string)
			if !ok || strings.TrimSpace(roleName) == "" {
				return fmt.Errorf("task %q: include_role name must be a non-empty string", task.Name)
			}
			if !strings.Contains(roleName, "{{") && !ValidRoleName(roleName) {
				return fmt.Errorf("task %q: invalid role name %q", task.Name, roleName)
			}
			continue
		}
		if task.Type == "" {
			return fmt.Errorf("task %q: type is required", task.Name)
		}
		if extension.ValidID(task.Type) {
			selected, ok := plugins[task.Type]
			if !ok {
				return fmt.Errorf("task %q: plugin %s has no pin in %s", task.Name, task.Type, extension.LockName)
			}
			if task.Async > 0 {
				return fmt.Errorf("task %q: external plugins do not support async", task.Name)
			}
			if err := selected.Bundle.ValidateDraft(task.Args); err != nil {
				return fmt.Errorf("task %q (%s): %w", task.Name, task.Type, err)
			}
			continue
		}
		if err := plugin.ValidateTask(task.Type, task.Args); err != nil {
			return fmt.Errorf("task %q: %w", task.Name, err)
		}
	}
	return nil
}
