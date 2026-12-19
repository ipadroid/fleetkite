package config

import (
	"context"
	"net"

	"github.com/ipadroid/fleetkite/pkg/extension"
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
	Connection      string `yaml:"connection,omitempty" json:"connection,omitempty"`
	Compensate      []Task `yaml:"compensate,omitempty" json:"compensate,omitempty"`
	ignoreErrorsSet bool
	invalidTimeout  bool
	invalidControl  string
	Timeout         string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	SourceDir       string `yaml:"-" json:"-"`
	RoleDir         string `yaml:"-" json:"-"`
	TaskFileDir     string `yaml:"-" json:"-"`
	ExecutionID     string `yaml:"-" json:"-"`
	NoLog           bool   `yaml:"no_log,omitempty" json:"no_log,omitempty"`
	Diff            *bool  `yaml:"diff,omitempty" json:"diff,omitempty"`
	Name            string `yaml:"name" json:"name"`
	Type            string `yaml:"type" json:"type"` // Plugin type (e.g., "shell", "file", "transfer_file", "set_fact")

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
