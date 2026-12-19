package plugin

import (
	"crypto/sha256"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ipadroid/fleetkite/pkg/util"
)

// defaultSensitiveKeys are the built-in sensitive key patterns
var defaultSensitiveKeys = map[string]bool{
	"password":      true,
	"root_password": true,
	"secret":        true,
	"api_key":       true,
	"token":         true,
	"private_key":   true,
	"auth":          true,
}

// defaultSensitivePatterns are built-in substring patterns
var defaultSensitivePatterns = []string{
	"password", "secret", "token", "key", "auth", "credential", "passphrase", "cookie",
}

// Mutable sensitive keys and patterns (can be extended via config)
var (
	sensitiveKeysMutex sync.RWMutex
	sensitiveKeysMap   = make(map[string]bool)
	sensitivePatterns  []string
)

func init() {
	// Initialize with defaults
	for k, v := range defaultSensitiveKeys {
		sensitiveKeysMap[k] = v
	}
	sensitivePatterns = make([]string, len(defaultSensitivePatterns))
	copy(sensitivePatterns, defaultSensitivePatterns)
}

// ConfigureSensitiveKeys sets additional sensitive keywords from config
// This extends the default sensitive keys and patterns, it does not replace them
func ConfigureSensitiveKeys(keywords, patterns []string) {
	sensitiveKeysMutex.Lock()
	defer sensitiveKeysMutex.Unlock()

	for _, k := range keywords {
		sensitiveKeysMap[strings.ToLower(k)] = true
	}
	sensitivePatterns = append(sensitivePatterns, patterns...)
}

// GetSensitiveKeys returns a copy of current sensitive keys (for testing)
func GetSensitiveKeys() map[string]bool {
	sensitiveKeysMutex.RLock()
	defer sensitiveKeysMutex.RUnlock()
	result := make(map[string]bool)
	for k, v := range sensitiveKeysMap {
		result[k] = v
	}
	return result
}

// GetSensitivePatterns returns a copy of current sensitive patterns (for testing)
func GetSensitivePatterns() []string {
	sensitiveKeysMutex.RLock()
	defer sensitiveKeysMutex.RUnlock()
	result := make([]string, len(sensitivePatterns))
	copy(result, sensitivePatterns)
	return result
}

// VariableStore holds the facts and custom variables for a server
type VariableStore struct {
	mu     sync.RWMutex
	vars   map[string]interface{}
	writes *variableWrites
	policy *SensitivePolicy

	vaultMu     sync.Mutex
	vaultKey    [sha256.Size]byte
	vaultValues map[string]string
}

type variableWrites struct {
	keys map[string]struct{}
}

// NewVariableStore creates a new empty variable store
func NewVariableStore() *VariableStore {
	return NewVariableStoreWithPolicy(nil)
}

// NewVariableStoreWithPolicy 创建绑定指定不可变敏感规则的 VariableStore。
// policy 为 nil 时回退到进程默认规则。
func NewVariableStoreWithPolicy(policy *SensitivePolicy) *VariableStore {
	return &VariableStore{
		vars:   make(map[string]interface{}),
		policy: policy,
	}
}

// SensitivePolicy 返回当前 VariableStore 绑定的敏感规则，未绑定时返回 nil。
func (vs *VariableStore) SensitivePolicy() *SensitivePolicy {
	if vs == nil {
		return nil
	}
	return vs.policy
}

// decryptVault retains a bounded set of successful decryptions for this store's
// lifetime. The plaintext never enters the raw variable map.
func (vs *VariableStore) decryptVault(value, password string) (string, error) {
	digest := sha256.Sum256([]byte(password))
	vs.vaultMu.Lock()
	defer vs.vaultMu.Unlock()
	if vs.vaultValues == nil || vs.vaultKey != digest {
		vs.vaultKey = digest
		vs.vaultValues = make(map[string]string)
	}
	if plaintext, ok := vs.vaultValues[value]; ok {
		return plaintext, nil
	}
	plaintext, err := util.Decrypt(value, password)
	if err == nil && len(vs.vaultValues) < 64 {
		vs.vaultValues[value] = plaintext
	}
	return plaintext, err
}

// HostVarsSnapshot 提供按主机 label/alias 索引的只读主机变量快照访问能力。
// All 和 Lookup 返回的值必须与内部快照隔离，避免调用方修改污染快照或其他读取。
type HostVarsSnapshot interface {
	All() map[string]any
	Lookup(path []string) (any, bool)
}

// Keep the binding in vars so overrides, deletion and Preserve work as usual.
// Legacy loaders participate in scans after first use. Immutable snapshots
// need eager scans only when flagged during construction.
type deferredHostVars struct {
	load     func() map[string]any
	snapshot HostVarsSnapshot
	loaded   atomic.Bool
}

func (b *deferredHostVars) resolvePath(path []string) (any, bool) {
	if len(path) == 0 {
		return resolveBinding(b), true
	}
	if b.snapshot != nil {
		return b.snapshot.Lookup(path)
	}
	value, ok := traversePath(b.load(), path)
	if !ok {
		return nil, false
	}
	return cloneValue(value), true
}

// SetHostVarsLoader installs a per-host inventory snapshot. The loader must
// not call back into this store, and runs at most once under a read lock.
func (vs *VariableStore) SetHostVarsLoader(load func() map[string]any) {
	binding := &deferredHostVars{}
	binding.load = sync.OnceValue(func() map[string]any {
		values := load()
		cloned, _ := cloneValue(values).(map[string]any)
		binding.loaded.Store(true)
		return cloned
	})
	vs.Set("hostvars", binding)
}

// SetHostVarsSnapshot 安装按主机索引的不可变主机变量快照。
// eager 为 true 时标记为已激活，使其始终参与动态脱敏与敏感值扫描，
// 但单主机与嵌套字段读取仍可避免实例化整个 inventory。
func (vs *VariableStore) SetHostVarsSnapshot(snapshot HostVarsSnapshot, eager bool) {
	if snapshot == nil {
		vs.Delete("hostvars")
		return
	}
	binding := &deferredHostVars{snapshot: snapshot}
	if eager {
		binding.loaded.Store(true)
	}
	vs.Set("hostvars", binding)
}

func resolveBinding(value any) any {
	if binding, ok := value.(*deferredHostVars); ok {
		if binding.snapshot != nil {
			return binding.snapshot.All()
		}
		values := binding.load()
		if values == nil {
			return nil
		}
		return cloneValue(values)
	}
	return value
}

// cloneValue 对常见的可变 map、slice 和 Result 执行深拷贝，切断调用方与快照间的共享引用。
func cloneValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if v == nil {
			return (map[string]any)(nil)
		}
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = cloneValue(item)
		}
		return out
	case map[string]string:
		return maps.Clone(v)
	case []any:
		if v == nil {
			return ([]any)(nil)
		}
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneValue(item)
		}
		return out
	case []string:
		return slices.Clone(v)
	case []byte:
		return slices.Clone(v)
	case []map[string]any:
		if v == nil {
			return ([]map[string]any)(nil)
		}
		out := make([]map[string]any, len(v))
		for i, item := range v {
			out[i], _ = cloneValue(item).(map[string]any)
		}
		return out
	case Result:
		v.Data, _ = cloneValue(v.Data).(map[string]any)
		return v
	default:
		return value
	}
}

// Set adds or updates a variable
func (vs *VariableStore) Set(name string, value interface{}) {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	vs.vars[name] = value
	if vs.writes != nil {
		vs.writes.keys[name] = struct{}{}
	}
}

// CaptureWrites returns the raw bindings written by one execution in this
// store. Captures on a host may nest and must be completed in stack order.
func (vs *VariableStore) CaptureWrites() func() map[string]any {
	vs.mu.Lock()
	parent := vs.writes
	current := &variableWrites{keys: make(map[string]struct{})}
	vs.writes = current
	vs.mu.Unlock()
	return func() map[string]any {
		vs.mu.Lock()
		defer vs.mu.Unlock()
		vs.writes = parent
		writes := make(map[string]any, len(current.keys))
		for key := range current.keys {
			if value, exists := vs.vars[key]; exists {
				writes[key] = resolveBinding(value)
				if parent != nil {
					parent.keys[key] = struct{}{}
				}
			}
		}
		return writes
	}
}

// Get retrieves a variable, returns empty string if not found or if it's a sensitive key.
// Automatically decrypts if it's a vault value.
// Supports nested access like "result.stdout_lines[0]" or "result.data.value"
func (vs *VariableStore) Get(name string) interface{} {
	vs.mu.RLock()
	defer vs.mu.RUnlock()

	// Handle nested access (e.g., "result.stdout_lines[0]" or "result.data.value")
	if strings.Contains(name, ".") || strings.Contains(name, "[") {
		return vs.getNested(name)
	}

	val := resolveBinding(vs.vars[name])

	// Return empty string for non-existent variables
	if val == nil {
		return ""
	}

	// Check if this is an exact match for a sensitive key (case-insensitive)
	if vs.policy.isExactSensitiveKey(name) {
		return ""
	}

	if str, ok := val.(string); ok && util.IsVaultValue(str) {
		pass := util.VaultPassword()
		if decrypted, err := vs.decryptVault(str, pass); err == nil {
			return decrypted
		}
	}
	return val
}

// getNested handles nested variable access like "result.stdout_lines[0]" or "result.data.value"
func (vs *VariableStore) getNested(path string) interface{} {
	parts := vs.parsePath(path)
	if len(parts) == 0 {
		return ""
	}

	root := vs.vars[parts[0]]
	var current any
	var found bool
	if binding, ok := root.(*deferredHostVars); ok {
		current, found = binding.resolvePath(parts[1:])
	} else {
		current, found = traversePath(root, parts[1:])
	}
	if !found || current == nil {
		return ""
	}

	// Check if final value is vault encrypted
	if str, ok := current.(string); ok && util.IsVaultValue(str) {
		pass := util.VaultPassword()
		if decrypted, err := vs.decryptVault(str, pass); err == nil {
			return decrypted
		}
	}

	return current
}

// traversePath 按解析后的路径段遍历 map、slice 和 Result 结构体。
func traversePath(val any, parts []string) (any, bool) {
	current := val
	for _, part := range parts {
		// Handle array index access (e.g., "[0]")
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			indexStr := strings.Trim(part, "[]")
			index, err := strconv.Atoi(indexStr)
			if err != nil {
				return nil, false
			}

			// Check if current is a slice
			if slice, ok := current.([]interface{}); ok {
				if index >= 0 && index < len(slice) {
					current = slice[index]
					continue
				}
			}
			return nil, false
		}

		// Handle map key access
		if m, ok := current.(map[string]interface{}); ok {
			next, exists := m[part]
			if !exists || next == nil {
				return nil, false
			}
			current = next
			continue
		}

		// Handle struct field access using reflection
		current = getStructField(current, part)
		if current == nil {
			return nil, false
		}
	}
	return current, true
}

// getStructField uses reflection to get a field from a struct
func getStructField(obj interface{}, fieldName string) interface{} {
	// Use reflection to get struct field
	// This is a simplified implementation that handles common Result struct
	// For more complex cases, we'd need full reflection support

	switch v := obj.(type) {
	case Result:
		switch fieldName {
		case "status":
			return v.Status
		case "msg":
			return v.Msg
		case "data":
			return v.Data
		default:
			// Check if it's a key in the Data map
			if v.Data != nil {
				if val, ok := v.Data[fieldName]; ok {
					return val
				}
			}
			// Check for array access like stdout_lines[0]
			if strings.Contains(fieldName, "[") {
				// Handle array access on Data
				parts := strings.SplitN(fieldName, "[", 2)
				if len(parts) == 2 {
					key := parts[0]
					indexStr := strings.TrimSuffix(parts[1], "]")
					if idx, err := strconv.Atoi(indexStr); err == nil {
						if arr, ok := v.Data[key].([]interface{}); ok {
							if idx >= 0 && idx < len(arr) {
								return arr[idx]
							}
						}
					}
				}
			}
		}
	}

	// Fallback: try to use reflection for generic structs
	// This handles the basic case where we need to access exported fields
	return nil
}

// parsePath parses a nested path like "result.stdout_lines[0]" into ["result", "stdout_lines", "[0]"]
func (vs *VariableStore) parsePath(path string) []string {
	var parts []string
	var current strings.Builder

	i := 0
	for i < len(path) {
		ch := path[i]

		if ch == '.' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		} else if ch == '[' {
			// Start of array index
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
			// Read until closing bracket
			for i < len(path) && path[i] != ']' {
				current.WriteByte(path[i])
				i++
			}
			if i < len(path) {
				current.WriteByte(path[i]) // Add closing bracket
				parts = append(parts, current.String())
				current.Reset()
			}
		} else {
			current.WriteByte(ch)
		}
		i++
	}

	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}

// GetAll returns a copy of all variables, automatically decrypting any vault values.
func (vs *VariableStore) GetAll() map[string]interface{} {
	values, _ := vs.ActionVariables(true, false)
	return values
}

// VariablesFor supplies a single template or CEL expression. Both syntaxes
// require a literal root identifier to address the hostvars binding.
func (vs *VariableStore) VariablesFor(expression string) map[string]any {
	host := ""
	if strings.Contains(expression, "hostvars") {
		host = singleTemplateHost(expression)
	}
	values, _ := vs.actionVariables(strings.Contains(expression, "hostvars"), false, host)
	return values
}

// Only restrict the inventory when every reference is a literal path to
// the same host. Dynamic keys, CEL expressions and mixed references need All.
var hostTemplate = regexp.MustCompile(`\{\{\s*hostvars\.([a-zA-Z0-9_-]+)(?:\.[a-zA-Z0-9_-]+(?:\[[0-9]+\])?)*\s*(?:\|[^{}]*)?\}\}`)

func singleTemplateHost(expr string) string {
	matches := hostTemplate.FindAllStringSubmatch(expr, -1)
	if len(matches) != strings.Count(expr, "hostvars") {
		return ""
	}
	host := ""
	for _, match := range matches {
		if host != "" && host != match[1] {
			return ""
		}
		host = match[1]
	}
	return host
}

// ActionVariables returns execution values and optionally a separately masked
// debug view. Literal arguments can omit an untouched, deferred inventory.
// Explicit hostvars overrides always remain visible, including to secret scans.
func (vs *VariableStore) ActionVariables(includeHostVars, debug bool) (map[string]any, LoggingVariables) {
	return vs.actionVariables(includeHostVars, debug, "")
}

func (vs *VariableStore) actionVariables(includeHostVars, debug bool, host string) (map[string]any, LoggingVariables) {
	vs.mu.RLock()
	defer vs.mu.RUnlock()
	values := make(map[string]any, len(vs.vars))
	var masked LoggingVariables
	if debug {
		masked = make(LoggingVariables, len(vs.vars))
	}
	pass := util.VaultPassword()
	for key, value := range vs.vars {
		if binding, ok := value.(*deferredHostVars); ok {
			if !includeHostVars && !binding.loaded.Load() {
				continue
			}
			if host != "" && binding.snapshot != nil {
				subset := make(map[string]any, 1)
				if item, ok := binding.snapshot.Lookup([]string{host}); ok {
					subset[host] = item
				}
				value = subset
			}
		}
		value = resolveBinding(value)
		if debug {
			masked[key] = maskTemplateBinding(key, value, vs.policy)
		}
		if str, ok := value.(string); ok && util.IsVaultValue(str) {
			if decrypted, err := vs.decryptVault(str, pass); err == nil {
				value = decrypted
			}
		}
		values[key] = value
	}
	return values, masked
}

// Delete removes a variable from the store
func (vs *VariableStore) Delete(name string) {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	delete(vs.vars, name)
}

// Preserve records the raw bindings for temporary overrides. Call the returned
// function when the scope exits to restore values and remove formerly absent keys.
func (vs *VariableStore) Preserve(names ...string) func() {
	vs.mu.RLock()
	saved := make(map[string]any, len(names))
	tracker := vs.writes
	var alreadyWritten map[string]bool
	if tracker != nil {
		alreadyWritten = make(map[string]bool, len(names))
	}
	for _, name := range names {
		if value, ok := vs.vars[name]; ok {
			saved[name] = value
		}
		if tracker != nil {
			_, alreadyWritten[name] = tracker.keys[name]
		}
	}
	vs.mu.RUnlock()
	return func() {
		vs.mu.Lock()
		defer vs.mu.Unlock()
		for _, name := range names {
			if value, ok := saved[name]; ok {
				vs.vars[name] = value
			} else {
				delete(vs.vars, name)
			}
			if tracker != nil && !alreadyWritten[name] {
				delete(tracker.keys, name)
			}
		}
	}
}

// GetAllForLogging returns a copy of all variables with sensitive data masked
func (vs *VariableStore) GetAllForLogging() map[string]interface{} {
	vs.mu.RLock()
	defer vs.mu.RUnlock()

	return maskTemplateMap(vs.vars, vs.policy)
}

// LoggingVariables is a detached, already masked snapshot for debug output.
type LoggingVariables map[string]any

func (values LoggingVariables) Lookup(name string) any {
	snapshot := VariableStore{vars: values}
	return snapshot.getNested(name)
}

// GetAllForTemplate returns variables for template rendering, with sensitive values masked
func (vs *VariableStore) GetAllForTemplate() map[string]interface{} {
	vs.mu.RLock()
	defer vs.mu.RUnlock()

	copy := make(map[string]interface{})
	pass := util.VaultPassword()

	for k, v := range vs.vars {
		// Check if it's a vault value
		if str, ok := v.(string); ok && util.IsVaultValue(str) {
			if decrypted, err := vs.decryptVault(str, pass); err == nil {
				// Even decrypted, mask it for template rendering
				if vs.policy.IsSensitiveKey(k) {
					copy[k] = "***MASKED***"
				} else {
					copy[k] = decrypted
				}
				continue
			}
		}

		// Mask sensitive keys even if not vaulted
		if vs.policy.IsSensitiveKey(k) {
			copy[k] = "***MASKED***"
		} else {
			copy[k] = resolveBinding(v)
		}
	}
	return copy
}

// GetAllForGoTemplate also masks nested variables because Go templates can
// serialize complete objects without going through the legacy resolver.
func (vs *VariableStore) GetAllForGoTemplate() map[string]any {
	values := vs.GetAllForTemplate()
	return maskTemplateMap(values, vs.policy)
}

func maskTemplateMap(values map[string]any, policy *SensitivePolicy) map[string]any {
	masked := make(map[string]any, len(values))
	for key, value := range values {
		masked[key] = maskTemplateBinding(key, value, policy)
	}
	return masked
}

func maskTemplateBinding(key string, value any, policy *SensitivePolicy) any {
	if policy.IsSensitiveKey(key) {
		return "***MASKED***"
	}
	return maskTemplateValue(resolveBinding(value), policy)
}

func maskTemplateValue(value any, policy *SensitivePolicy) any {
	switch v := value.(type) {
	case map[string]any:
		return maskTemplateMap(v, policy)
	case map[string]string:
		values := make(map[string]any, len(v))
		for k, item := range v {
			values[k] = item
		}
		return maskTemplateMap(values, policy)
	case []map[string]any:
		values := make([]any, len(v))
		for i, item := range v {
			values[i] = maskTemplateMap(item, policy)
		}
		return values
	case Result:
		v.Data = maskTemplateMap(v.Data, policy)
		return v
	case []any:
		values := make([]any, len(v))
		for i, item := range v {
			values[i] = maskTemplateValue(item, policy)
		}
		return values
	case string:
		if util.IsVaultValue(v) {
			return "***MASKED***"
		}
	}
	return value
}

// GetSensitive retrieves a sensitive variable's raw value
// Returns the value and true if found, empty string and false otherwise
func (vs *VariableStore) GetSensitive(name string) (string, bool) {
	vs.mu.RLock()
	defer vs.mu.RUnlock()

	val, ok := vs.vars[name]
	if !ok {
		return "", false
	}

	// Handle vault values
	if str, ok := val.(string); ok && util.IsVaultValue(str) {
		pass := util.VaultPassword()
		if decrypted, err := vs.decryptVault(str, pass); err == nil {
			return decrypted, true
		}
	}

	// Handle plain string values
	if str, ok := val.(string); ok {
		return str, true
	}

	return "", false
}

// SetSensitive adds a sensitive variable (automatically masks in logs)
func (vs *VariableStore) SetSensitive(name string, value interface{}) {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	vs.vars[name] = value
}

// MergeVars merges variables from a map into the store
func (vs *VariableStore) MergeVars(newVars map[string]interface{}) {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	for k, v := range newVars {
		vs.vars[k] = v
		if vs.writes != nil {
			vs.writes.keys[k] = struct{}{}
		}
	}
}

// IsSensitiveKey reports whether outputs named key require redaction.
func IsSensitiveKey(key string) bool { return isSensitiveKey(key) }

// isSensitiveKey checks if a variable name indicates sensitive data
// This is used for GetAllForTemplate, GetAllForLogging, and masking
func isSensitiveKey(name string) bool {
	name = strings.ToLower(name)

	sensitiveKeysMutex.RLock()
	defer sensitiveKeysMutex.RUnlock()

	// Check sensitive keys (exact match)
	if sensitiveKeysMap[name] {
		return true
	}

	// Check for sensitive patterns (substring match)
	for _, word := range sensitivePatterns {
		if strings.Contains(name, word) {
			return true
		}
	}

	return false
}

// isExactSensitiveKey checks if a variable name matches a sensitive key
// Uses case-insensitive matching for predefined sensitive keys
// This is used for Get() to block sensitive values
func isExactSensitiveKey(name string) bool {
	sensitiveKeysMutex.RLock()
	defer sensitiveKeysMutex.RUnlock()

	// Check exact match first (for performance)
	if sensitiveKeysMap[name] {
		return true
	}
	// Check lowercase match for predefined keys
	lowerName := strings.ToLower(name)
	if sensitiveKeysMap[lowerName] {
		return true
	}
	return false
}

// MaskSensitiveData masks sensitive data based on key name
// If the key indicates sensitive data, returns "***MASKED***"
// Otherwise returns the value unchanged
func MaskSensitiveData(key string, value string) string {
	if isSensitiveKey(key) {
		return "***MASKED***"
	}
	return value
}
