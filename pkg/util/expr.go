package util

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/ext"
)

var (
	celCacheMu      sync.RWMutex
	celProgramCache       = make(map[string]cel.Program)
	maxCELCacheSize int64 = 5000
)

// ClearCELCache clears the compiled CEL program cache.
func ClearCELCache() {
	celCacheMu.Lock()
	celProgramCache = make(map[string]cel.Program)
	celCacheMu.Unlock()
}

// GetCELCacheSize returns current number of cached CEL programs.
func GetCELCacheSize() int64 {
	celCacheMu.RLock()
	size := int64(len(celProgramCache))
	celCacheMu.RUnlock()
	return size
}

// transformInOperator converts Ansible-style 'x in y' and 'y contains x' expressions to CEL-compatible form.
// Handles both string contains:
//   - "'substr' in var" -> "var.indexOf('substr') >= 0"
//   - 'var contains "substr"' -> "var.indexOf('substr') >= 0"
//   - "var contains 'substr'" -> "var.indexOf('substr') >= 0"
//
// and list membership: "x in [a, b, c]" -> handled separately
func transformInOperator(condition string) string {
	// First handle 'x' in var form (single quotes)
	re1 := regexp.MustCompile(`'([^']+)' in ([a-zA-Z_][a-zA-Z0-9_.]*)`)
	condition = re1.ReplaceAllStringFunc(condition, func(match string) string {
		parts := re1.FindStringSubmatch(match)
		if len(parts) == 3 {
			substr := parts[1]
			varName := parts[2]
			return fmt.Sprintf("%s.indexOf('%s') >= 0", varName, substr)
		}
		return match
	})

	// Handle "x" in var form (double quotes)
	re2 := regexp.MustCompile(`"([^"]+)" in ([a-zA-Z_][a-zA-Z0-9_.]*)`)
	condition = re2.ReplaceAllStringFunc(condition, func(match string) string {
		parts := re2.FindStringSubmatch(match)
		if len(parts) == 3 {
			substr := parts[1]
			varName := parts[2]
			return fmt.Sprintf("%s.indexOf(\"%s\") >= 0", varName, substr)
		}
		return match
	})

	// Handle var contains 'x' form (single quotes)
	re3 := regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_.]*)\s+contains\s+'([^']+)'`)
	condition = re3.ReplaceAllStringFunc(condition, func(match string) string {
		parts := re3.FindStringSubmatch(match)
		if len(parts) == 3 {
			varName := parts[1]
			substr := parts[2]
			return fmt.Sprintf("%s.indexOf('%s') >= 0", varName, substr)
		}
		return match
	})

	// Handle var contains "x" form (double quotes)
	re4 := regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_.]*)\s+contains\s+"([^"]+)"`)
	condition = re4.ReplaceAllStringFunc(condition, func(match string) string {
		parts := re4.FindStringSubmatch(match)
		if len(parts) == 3 {
			varName := parts[1]
			substr := parts[2]
			return fmt.Sprintf("%s.indexOf(\"%s\") >= 0", varName, substr)
		}
		return match
	})

	return condition
}

func writeLengthPrefixed(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
}

func buildCacheKey(transformedCondition string, flatEnv map[string]interface{}) string {
	var b strings.Builder
	writeLengthPrefixed(&b, transformedCondition)
	if len(flatEnv) == 0 {
		return b.String()
	}

	keys := make([]string, 0, len(flatEnv))
	for k := range flatEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// 使用长度前缀编码表达式、变量名和类型，避免分隔符碰撞
	b.WriteByte('#')
	b.WriteString(strconv.Itoa(len(keys)))
	b.WriteByte('#')
	for _, k := range keys {
		writeLengthPrefixed(&b, k)
		writeLengthPrefixed(&b, getCelType(flatEnv[k]).String())
	}
	return b.String()
}

func getOrCreateProgram(transformedCondition string, originalCondition string, flatEnv map[string]interface{}) (cel.Program, error) {
	cacheKey := buildCacheKey(transformedCondition, flatEnv)
	celCacheMu.RLock()
	if val, ok := celProgramCache[cacheKey]; ok {
		celCacheMu.RUnlock()
		return val, nil
	}
	celCacheMu.RUnlock()

	envOpts := make([]cel.EnvOption, 0, len(flatEnv)+1)
	envOpts = append(envOpts, ext.Strings())

	for k, v := range flatEnv {
		celType := getCelType(v)
		envOpts = append(envOpts, cel.Variable(k, celType))
	}

	celEnv, err := cel.NewEnv(envOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create CEL environment: %w", err)
	}

	ast, issues := celEnv.Compile(transformedCondition)
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("failed to compile expression '%s': %w", originalCondition, issues.Err())
	}

	program, err := celEnv.Program(ast)
	if err != nil {
		return nil, fmt.Errorf("failed to create program: %w", err)
	}

	celCacheMu.Lock()
	if existing, ok := celProgramCache[cacheKey]; ok {
		celCacheMu.Unlock()
		return existing, nil
	}
	if int64(len(celProgramCache)) < maxCELCacheSize {
		celProgramCache[cacheKey] = program
	}
	celCacheMu.Unlock()

	return program, nil
}

// EvaluateCondition evaluates a boolean expression string against a map of variables.
// It returns true if the expression evaluates to true, false otherwise.
// Uses Google CEL (Common Expression Language) for expression evaluation.
func EvaluateCondition(condition string, env map[string]interface{}) (bool, error) {
	if condition == "" {
		return true, nil
	}

	// Transform Ansible-style 'in' operator to CEL-compatible indexOf
	transformedCondition := transformInOperator(condition)

	// Flatten the environment first - this converts nested maps to dot-notation keys
	// e.g., {"deploy_verify": {"exists": true}} becomes {"deploy_verify.exists": true}
	flatEnv := flattenVars(env)

	program, err := getOrCreateProgram(transformedCondition, condition, flatEnv)
	if err != nil {
		return false, err
	}

	// Evaluate the expression using the flattened environment
	result, _, err := program.Eval(flatEnv)
	if err != nil {
		return false, fmt.Errorf("failed to evaluate expression '%s': %w", condition, err)
	}

	// Convert result to bool
	return toBool(result)
}

// getCelType determines the CEL type for a Go value
func getCelType(v interface{}) *cel.Type {
	if v == nil {
		return cel.StringType
	}
	switch v.(type) {
	case bool:
		return cel.BoolType
	case int, int64:
		return cel.IntType
	case float64:
		return cel.DoubleType
	case string:
		return cel.StringType
	case []interface{}, []string:
		return cel.ListType(cel.DynType)
	case map[string]interface{}:
		return cel.MapType(cel.StringType, cel.DynType)
	default:
		return cel.DynType
	}
}

// flattenVars converts a nested map to a flat map where nested values
// are accessible via dot notation (e.g., "result.stdout")
func flattenVars(env map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})

	var flattenMap func(prefix string, m map[string]interface{})
	flattenMap = func(prefix string, m map[string]interface{}) {
		for k, v := range m {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			if v == nil {
				continue
			}
			switch val := v.(type) {
			case bool, int, int64, float64, string:
				result[key] = val
			case []interface{}:
				result[key] = val
			case []string:
				result[key] = val
			case map[string]interface{}:
				result[key] = val
				flattenMap(key, val)
			default:
				result[key] = fmt.Sprintf("%v", val)
			}
		}
	}

	flattenMap("", env)
	return result
}

// toBool converts a CEL ref.Val to a Go bool
func toBool(result ref.Val) (bool, error) {
	if result == nil {
		return false, fmt.Errorf("nil result")
	}

	// Handle CEL types
	switch v := result.(type) {
	case types.Bool:
		return bool(v), nil
	case ref.Val:
		// Try to convert to bool
		if b, ok := v.Value().(bool); ok {
			return b, nil
		}
		// Try string representation
		if s, ok := v.Value().(string); ok {
			return s != "" && s != "false" && s != "0", nil
		}
		// Try numeric
		if n, ok := v.Value().(int64); ok {
			return n != 0, nil
		}
		if n, ok := v.Value().(float64); ok {
			return n != 0, nil
		}
	}
	return false, fmt.Errorf("cannot convert result to bool: %v", result)
}

// ShellEscape returns a shell-escaped version of the string.
// It wraps the string in single quotes and escapes existing single quotes.
func ShellEscape(s string) string {
	if s == "" {
		return "''"
	}
	// Replace ' with '\'' and wrap in single quotes
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
