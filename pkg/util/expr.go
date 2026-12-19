package util

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/ext"
)

const maxCELCacheSize = 5000

var (
	celCacheMu         sync.RWMutex
	celHits, celMisses atomic.Uint64
	celProgramCache    = make(map[string]cel.Program)
)

// CELCacheMetrics describes the process-wide cache. Misses include failed
// compilations and concurrent lookups before the first program is published.
type CELCacheMetrics struct {
	Entries, Capacity int
	Hits, Misses      uint64
}

// CELCacheStats returns counters since the last ClearCELCache.
func CELCacheStats() CELCacheMetrics {
	celCacheMu.RLock()
	defer celCacheMu.RUnlock()
	return CELCacheMetrics{Entries: len(celProgramCache), Capacity: maxCELCacheSize, Hits: celHits.Load(), Misses: celMisses.Load()}
}

// ClearCELCache clears the compiled CEL program cache.
func ClearCELCache() {
	celCacheMu.Lock()
	celProgramCache = make(map[string]cel.Program)
	celHits.Store(0)
	celMisses.Store(0)
	celCacheMu.Unlock()
}

// GetCELCacheSize returns current number of cached CEL programs.
func GetCELCacheSize() int64 {
	celCacheMu.RLock()
	size := int64(len(celProgramCache))
	celCacheMu.RUnlock()
	return size
}

// Match whole literals and line comments, even when they contain text that
// looks like an operator. Dotted paths are the only supported shorthand RHS.
const (
	celPath   = `[a-zA-Z_]\w*(?:\.[a-zA-Z_]\w*)*`
	celQuoted = `(?:'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")`
)

var celMembership = regexp.MustCompile(
	`//[^\n]*|(?s:""".*?"""|'''.*?''')|[bBrR]+` + celQuoted +
		`|(` + celQuoted + `)\s+in\s+(` + celPath + `)` +
		`|(` + celPath + `)\s+contains\s+(` + celQuoted + `)` +
		`|` + celQuoted)

func transformInOperator(condition string, env map[string]any) string {
	if !strings.Contains(condition, "in") || !strings.ContainsAny(condition, "'\"") {
		return condition
	}
	var b strings.Builder
	last := 0
	for _, m := range celMembership.FindAllStringSubmatchIndex(condition, -1) {
		var receiver, literal string
		switch {
		case m[2] >= 0:
			literal, receiver = condition[m[2]:m[3]], condition[m[4]:m[5]]
			// Preserve native CEL membership in maps and lists.
			if _, ok := env[receiver].(string); !ok {
				continue
			}
		case m[6] >= 0:
			receiver, literal = condition[m[6]:m[7]], condition[m[8]:m[9]]
		default:
			continue
		}
		b.WriteString(condition[last:m[0]])
		b.WriteString(receiver)
		b.WriteString(".contains(")
		b.WriteString(literal)
		b.WriteByte(')')
		last = m[1]
	}
	if last == 0 {
		return condition
	}
	b.WriteString(condition[last:])
	return b.String()
}

func writeLengthPrefixed(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
}

func buildCacheKey(transformedCondition string, flatEnv map[string]interface{}) string {
	var b strings.Builder
	b.Grow(len(transformedCondition) + 16*len(flatEnv) + 8)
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
	cached, ok := celProgramCache[cacheKey]
	if ok {
		celHits.Add(1)
	} else {
		celMisses.Add(1)
	}
	celCacheMu.RUnlock()
	if ok {
		return cached, nil
	}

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
	defer celCacheMu.Unlock()
	if existing, ok := celProgramCache[cacheKey]; ok {
		return existing, nil
	}
	if len(celProgramCache) < maxCELCacheSize {
		celProgramCache[cacheKey] = program
	}
	return program, nil
}

// EvaluateCondition evaluates a boolean expression string against a map of variables.
// It returns true if the expression evaluates to true, false otherwise.
// Uses Google CEL (Common Expression Language) for expression evaluation.
func EvaluateCondition(condition string, env map[string]interface{}) (bool, error) {
	if condition == "" {
		return true, nil
	}

	// Flatten the environment first - this converts nested maps to dot-notation keys
	// e.g., {"deploy_verify": {"exists": true}} becomes {"deploy_verify.exists": true}
	flatEnv := flattenVars(env)
	transformedCondition := transformInOperator(condition, flatEnv)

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
	result := make(map[string]interface{}, len(env))

	var flattenMap func(prefix string, m map[string]interface{})
	flattenMap = func(prefix string, m map[string]interface{}) {
		put := func(k string, v any) {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			if _, exists := result[key]; exists || v == nil {
				return
			}
			switch val := v.(type) {
			case bool, int, int64, float64, string, []interface{}, []string:
				result[key] = val
			case map[string]interface{}:
				result[key] = val
				flattenMap(key, val)
			default:
				result[key] = fmt.Sprintf("%v", val)
			}
		}
		// Resolve nested fields ahead of literal dotted aliases. For example
		// result.data.ready must agree with the structured register even when
		// a variable named "result.data.ready" also exists.
		var dotted []string
		for k, v := range m {
			if strings.Contains(k, ".") {
				dotted = append(dotted, k)
				continue
			}
			put(k, v)
		}
		sort.Strings(dotted)
		for _, k := range dotted {
			put(k, m[k])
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
