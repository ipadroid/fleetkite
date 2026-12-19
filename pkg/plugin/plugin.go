package plugin

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

// Result status constants
const (
	StatusSkipped = "skipped"
	StatusOk      = "ok"      // No changes made, state already matches target
	StatusChanged = "changed" // Changes were made to reach the target state
	StatusFailed  = "failed"  // Operation failed
)

// Result represents the outcome of a plugin execution
type Result struct {
	Status string                 `json:"status"`
	Msg    string                 `json:"msg"`
	Data   map[string]interface{} `json:"data"`
}

// WriteOutcome records host-side evidence for a single invocation. Both
// flags can be set when separate writes had different outcomes. The zero
// value preserves legacy retry behavior for plugins without this capability.
type WriteOutcome struct {
	Applied     bool
	Unconfirmed bool
}

// Merge retains evidence from earlier operations even when a later one fails.
func (w *WriteOutcome) Merge(next WriteOutcome) {
	w.Applied = w.Applied || next.Applied
	w.Unconfirmed = w.Unconfirmed || next.Unconfirmed
}

// WriteAwarePlugin optionally supplies retry evidence separately from
// user-visible Result.Data. The executor calls only one execution method.
type WriteAwarePlugin interface {
	Plugin
	ExecuteWithWriteOutcome(context.Context, ServerConnection, map[string]any) (Result, WriteOutcome, error)
}

// ContextKey is a custom type for context keys to avoid collisions
type ContextKey string

const (
	ContextKeyTransferSecurity ContextKey = "transfer_security"
	ContextKeyTimeout          ContextKey = "timeout"
	ContextKeyVars             ContextKey = "vars"
	ContextKeyLoggingVars      ContextKey = "logging_vars"
	ContextKeySSHUser          ContextKey = "ssh_user"
	ContextKeyWorkspace        ContextKey = "workspace"
	ContextKeyCheckMode        ContextKey = "check_mode"
	ContextKeyDiffMode         ContextKey = "diff_mode"
)

// IsCheckMode returns true if the context specifies dry-run check mode
func IsCheckMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, ok := ctx.Value(ContextKeyCheckMode).(bool)
	return ok && v
}

// IsDiffMode returns true if the context specifies diff output mode
func IsDiffMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, ok := ctx.Value(ContextKeyDiffMode).(bool)
	return ok && v
}

// ServerConnection abstracts SSH operations for plugin testing
type ServerConnection interface {
	// NewSession creates a new SSH session
	NewSession() (*ssh.Session, error)
	// IsAlive checks if the connection is still active
	IsAlive() bool
	// Address returns the connection address (e.g., "192.168.1.1:22")
	Address() string
	// GetClient returns the underlying SSH client for SFTP operations
	GetClient() *ssh.Client
}

// sshAdapter wraps *util.SSHClient to implement ServerConnection
type sshAdapter struct {
	client *util.SSHClient
}

// NewSSHAdapter creates a new SSH adapter from an SSHClient
func NewSSHAdapter(client *util.SSHClient) ServerConnection {
	return &sshAdapter{client: client}
}

func (a *sshAdapter) NewSession() (*ssh.Session, error) {
	if a.client == nil {
		return nil, fmt.Errorf("SSH client not initialized")
	}
	return a.client.NewSession()
}

func (a *sshAdapter) IsAlive() bool {
	return a.client != nil && a.client.IsAlive()
}

func (a *sshAdapter) Address() string {
	if a.client == nil || a.client.GetClient() == nil {
		return ""
	}
	return a.client.GetClient().RemoteAddr().String()
}

func (a *sshAdapter) GetClient() *ssh.Client {
	if a.client == nil {
		return nil
	}
	return a.client.GetClient()
}

// Plugin defines the interface for all fleetkite tasks
type Plugin interface {
	// Execute performs the task on the remote server
	// conn is the ServerConnection (can be real SSHClient or mock for testing)
	// args contains the plugin-specific configuration
	Execute(ctx context.Context, conn ServerConnection, args map[string]interface{}) (Result, error)
	// Validate verifies that the required arguments are present and valid
	Validate(args map[string]interface{}) error
	// Name returns the unique identifier for the plugin
	Name() string
}

// ArgumentPreparer handles plugin-specific template positions such as map keys
// after normal value interpolation and before validation or connection acquisition.
// Implementations must be side-effect free and leave the input and store intact.
type ArgumentPreparer interface {
	PrepareArguments(args map[string]any, vars *VariableStore) (map[string]any, error)
}

// RenderedValidator is optional. Validate may defer checks on templates,
// whereas ValidateRendered must check the arguments as they will be used.
// Both checks must be free of I/O and side effects.
type RenderedValidator interface {
	ValidateRendered(args map[string]any) error
}

var (
	registry = make(map[string]Plugin)
	mu       sync.RWMutex
)

// Register adds a plugin to the global registry
func Register(plugin Plugin) {
	name := plugin.Name()
	mu.Lock()
	defer mu.Unlock()
	registry[name] = plugin
}

// SnapshotRegistry fixes name-to-implementation bindings for one run.
// Registered implementations remain shared and must be concurrency safe.
func SnapshotRegistry() map[string]Plugin {
	mu.RLock()
	defer mu.RUnlock()
	return maps.Clone(registry)
}

// GetPlugin retrieves a plugin by its name
func GetPlugin(name string) (Plugin, bool) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := registry[name]
	return p, ok
}

// Names returns the registered plugin identifiers in display order.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// ValidateTask checks if a task type is supported and its arguments are valid
func ValidateTask(taskType string, args map[string]interface{}) error {
	plugin, ok := GetPlugin(taskType)
	if !ok {
		return fmt.Errorf("plugin '%s' not found", taskType)
	}
	return plugin.Validate(args)
}

// RenderString renders a template string with the given variables
func RenderString(tpl string, vars map[string]interface{}) string {
	// Simple implementation using our utility
	// In a real scenario, we might want to use a more powerful engine
	// But since util already exists, let's use it.
	// We need to import util or just move the logic here.
	// Since util is already there, let's just use it.
	return util.RenderTemplate(tpl, vars)
}

// RenderArgs recursively renders string values in a map
func RenderArgs(args map[string]interface{}, vars map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})
	for k, v := range args {
		switch val := v.(type) {
		case string:
			result[k] = RenderString(val, vars)
		case map[string]interface{}:
			result[k] = RenderArgs(val, vars)
		case []map[string]any:
			if val == nil {
				result[k] = val
				continue
			}
			// Direct callers can supply a typed prompt list instead of YAML's []any.
			rendered := make([]map[string]any, len(val))
			for i, item := range val {
				rendered[i] = RenderArgs(item, vars)
			}
			result[k] = rendered
		case []interface{}:
			if val == nil {
				result[k] = val
				continue
			}
			newSlice := make([]interface{}, len(val))
			for i, item := range val {
				if s, ok := item.(string); ok {
					newSlice[i] = RenderString(s, vars)
				} else if m, ok := item.(map[string]interface{}); ok {
					newSlice[i] = RenderArgs(m, vars)
				} else {
					newSlice[i] = item
				}
			}
			result[k] = newSlice
		default:
			result[k] = v
		}
	}
	return result
}

// BecomeConfig defines parameters for privilege escalation
type BecomeConfig struct {
	Enabled  bool
	Method   string
	User     string
	Password string
}

// WrapWithBecome wraps a command string based on BecomeConfig using safe shell escaping.
func WrapWithBecome(cmd string, cfg BecomeConfig) string {
	if !cfg.Enabled || cmd == "" {
		return cmd
	}
	user := cfg.User
	if user == "" {
		user = "root"
	}
	method := cfg.Method
	if method == "" {
		method = "sudo"
	}
	escapedCmd := util.ShellEscape(cmd)
	if method == "su" {
		return fmt.Sprintf("su - %s -c %s", util.ShellEscape(user), escapedCmd)
	}
	return fmt.Sprintf("sudo -u %s sh -c %s", util.ShellEscape(user), escapedCmd)
}

// GetBecomeConfigFromArgs extracts BecomeConfig from plugin args map
func GetBecomeConfigFromArgs(args map[string]interface{}) BecomeConfig {
	if args == nil {
		return BecomeConfig{}
	}
	enabled, _ := args["_become_enabled"].(bool)
	method, _ := args["_become_method"].(string)
	user, _ := args["_become_user"].(string)
	password, _ := args["_become_password"].(string)
	return BecomeConfig{
		Enabled:  enabled,
		Method:   method,
		User:     user,
		Password: password,
	}
}
