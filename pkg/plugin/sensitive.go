package plugin

import "strings"

// SensitivePolicy 保存不可变的敏感键名与子串匹配规则快照。
type SensitivePolicy struct {
	keys     map[string]bool
	patterns []string
}

// NewSensitivePolicy 快照当前进程默认敏感规则，并合并传入的 keywords 和 patterns。
// 返回的策略不可变，且不会修改进程默认规则。
func NewSensitivePolicy(keywords, patterns []string) *SensitivePolicy {
	sensitiveKeysMutex.RLock()
	keys := make(map[string]bool, len(sensitiveKeysMap)+len(keywords))
	for k, v := range sensitiveKeysMap {
		keys[k] = v
	}
	copiedPatterns := make([]string, len(sensitivePatterns), len(sensitivePatterns)+len(patterns))
	copy(copiedPatterns, sensitivePatterns)
	sensitiveKeysMutex.RUnlock()

	for _, k := range keywords {
		keys[strings.ToLower(k)] = true
	}
	copiedPatterns = append(copiedPatterns, patterns...)

	return &SensitivePolicy{
		keys:     keys,
		patterns: copiedPatterns,
	}
}

// IsSensitiveKey 判断键名是否匹配当前策略（或 nil receiver 时的进程默认规则）。
func (p *SensitivePolicy) IsSensitiveKey(key string) bool {
	if p == nil || p.keys == nil {
		return isSensitiveKey(key)
	}
	lower := strings.ToLower(key)
	if p.keys[lower] {
		return true
	}
	for _, word := range p.patterns {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// isExactSensitiveKey 判断键名是否精确匹配当前策略的敏感键（不区分大小写）。
// receiver 为 nil 时回退到进程默认规则。
func (p *SensitivePolicy) isExactSensitiveKey(key string) bool {
	if p == nil || p.keys == nil {
		return isExactSensitiveKey(key)
	}
	if p.keys[key] {
		return true
	}
	return p.keys[strings.ToLower(key)]
}

// SensitiveValues 使用当前策略递归提取敏感值，不修改原值。
// receiver 为 nil 时回退到进程默认规则。
func (p *SensitivePolicy) SensitiveValues(value any) []string {
	return sensitiveValues(value, p)
}

// SensitiveValues extracts secrets recursively without changing execution values.
func SensitiveValues(value interface{}) []string {
	return sensitiveValues(value, nil)
}

func sensitiveValues(value any, policy *SensitivePolicy) []string {
	var values []string
	var visit func(any, bool)
	visit = func(v any, sensitive bool) {
		switch x := v.(type) {
		case map[string]any:
			for k, item := range x {
				visit(item, sensitive || policy.IsSensitiveKey(k) || k == "Authorization" || k == "answer")
			}
		case map[string]string:
			for k, item := range x {
				visit(item, sensitive || policy.IsSensitiveKey(k) || k == "Authorization" || k == "answer")
			}
		case []string:
			if sensitive {
				for _, item := range x {
					visit(item, true)
				}
			}
		case []map[string]any:
			for _, item := range x {
				visit(item, sensitive)
			}
		case []any:
			for _, item := range x {
				visit(item, sensitive)
			}
		case string:
			if sensitive && x != "" {
				values = append(values, x)
			}
		}
	}
	visit(value, false)
	return values
}
