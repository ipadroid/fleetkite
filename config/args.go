package config

import (
	"fmt"
	"math"
	"strings"
)

// GetIntArg safely extracts an integer argument from action args
func GetIntArg(args map[string]interface{}, key string, defaultValue int) (int, error) {
	if val, ok := args[key]; ok {
		switch v := val.(type) {
		case int:
			return v, nil
		case float64:
			// The upper bound is exclusive because float64(MaxInt64) rounds up.
			if v >= float64(math.MinInt) && v < -float64(math.MinInt) && math.Trunc(v) == v {
				return int(v), nil
			}
		}
		return 0, fmt.Errorf("argument '%s' must be an integer", key)
	}
	return defaultValue, nil
}

// GetStringArg safely extracts a string argument from action args
func GetStringArg(args map[string]interface{}, key string, defaultValue string) (string, error) {
	if val, ok := args[key]; ok {
		if str, ok := val.(string); ok {
			return str, nil
		}
		return "", fmt.Errorf("argument '%s' must be a string", key)
	}
	return defaultValue, nil
}

// GetMapSliceArg accepts YAML lists and typed lists supplied by Go callers.
// Missing or nil lists and nil entries are not valid argument lists.
func GetMapSliceArg(args map[string]any, key string) ([]map[string]any, error) {
	raw, present := args[key]
	if !present {
		return nil, fmt.Errorf("argument '%s' not found", key)
	}
	var result []map[string]any
	switch items := raw.(type) {
	case []any:
		if items != nil {
			result = make([]map[string]any, len(items))
			for i, item := range items {
				result[i], _ = item.(map[string]any)
			}
		}
	case []map[string]any:
		result = items
	}
	if result == nil {
		return nil, fmt.Errorf("argument '%s' must be a slice of maps", key)
	}
	for i, item := range result {
		if item == nil {
			return nil, fmt.Errorf("argument '%s' contains non-map element at index %d", key, i)
		}
	}
	return result, nil
}

// ParseDuration 解析时间字符串 (如 "5m", "1h") 为秒
func ParseDuration(durationStr string) (int64, error) {
	if durationStr == "" {
		return 0, fmt.Errorf("empty duration string")
	}

	// 移除空格
	durationStr = strings.TrimSpace(durationStr)

	// 提取数字和单位
	var value int64
	var unit string

	// 简单解析: 数字 + 单位
	for i, ch := range durationStr {
		if ch >= '0' && ch <= '9' {
			value = value*10 + int64(ch-'0')
		} else {
			unit = durationStr[i:]
			break
		}
	}

	if unit == "" {
		return 0, fmt.Errorf("invalid duration format: %s", durationStr)
	}

	switch unit {
	case "s", "sec", "second", "seconds":
		return value, nil
	case "m", "min", "minute", "minutes":
		return value * 60, nil
	case "h", "hour", "hours":
		return value * 3600, nil
	case "d", "day", "days":
		return value * 86400, nil
	default:
		return 0, fmt.Errorf("unknown time unit: %s in %s", unit, durationStr)
	}
}

// GetBoolArg safely extracts a boolean argument from action args
func GetBoolArg(args map[string]interface{}, key string, defaultValue bool) (bool, error) {
	if val, ok := args[key]; ok {
		if b, ok := val.(bool); ok {
			return b, nil
		}
		if value, ok := val.(string); ok {
			switch strings.ToLower(value) {
			case "true", "yes", "1":
				return true, nil
			case "false", "no", "0":
				return false, nil
			}
		}
		return false, fmt.Errorf("argument '%s' must be a boolean", key)
	}
	return defaultValue, nil
}

// GetStringSliceArg safely extracts a string slice argument from action args
func GetStringSliceArg(args map[string]interface{}, key string) ([]string, error) {
	if val, ok := args[key]; ok {
		if values, ok := val.([]string); ok {
			return append([]string(nil), values...), nil
		}
		if slice, ok := val.([]interface{}); ok {
			result := make([]string, len(slice))
			for i, item := range slice {
				value, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("argument '%s' must contain a string at index %d", key, i)
				}
				result[i] = value
			}
			return result, nil
		}
		return nil, fmt.Errorf("argument '%s' must be a slice", key)
	}
	return nil, nil
}

// GetMapArg safely extracts a map argument from action args
func GetMapArg(args map[string]interface{}, key string) (map[string]interface{}, error) {
	if val, ok := args[key]; ok {
		if m, ok := val.(map[string]interface{}); ok {
			return m, nil
		}
		return nil, fmt.Errorf("argument '%s' must be a map", key)
	}
	return nil, nil
}
