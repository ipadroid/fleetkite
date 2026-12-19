package plugins

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
)

// Defer templated booleans only during validation. Execution must resolve them.
func parseBoolOption(args map[string]interface{}, key string, allowTemplates bool) (bool, error) {
	return parseBoolDefault(args, key, false, allowTemplates)
}

func parseBoolDefault(args map[string]any, key string, fallback, allowTemplates bool) (bool, error) {
	if value, _ := args[key].(string); allowTemplates && strings.Contains(value, "{{") {
		return fallback, nil
	}
	return config.GetBoolArg(args, key, fallback)
}

// unsignedDecimal accepts integer scalars and decimal text without truncating
// fractional JSON numbers or interpreting booleans as numbers.
func unsignedDecimal(raw any) (uint64, bool) {
	var text string
	switch v := raw.(type) {
	case string:
		text = v
	case json.Number:
		text = v.String()
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		text = fmt.Sprint(v)
	case float64:
		if v < 0 || v >= 1<<64 || math.Trunc(v) != v {
			return 0, false
		}
		return uint64(v), true
	default:
		return 0, false
	}
	value, err := strconv.ParseUint(text, 10, 64)
	return value, err == nil
}

const maxArgumentSeconds = min(int64(math.MaxInt), int64(math.MaxInt64/time.Second))

// parseSecondsOption checks both the integer conversion and the later
// multiplication by time.Second. A zero timeout is meaningful for wait_for.
func parseSecondsOption(args map[string]any, key string, fallback, minimum int, allowTemplates bool) (int, error) {
	raw, exists := args[key]
	if text, _ := raw.(string); !exists || (allowTemplates && strings.Contains(text, "{{")) {
		return fallback, nil
	}
	seconds, ok := unsignedDecimal(raw)
	if !ok || seconds < uint64(minimum) || seconds > uint64(maxArgumentSeconds) {
		return 0, fmt.Errorf("argument '%s' must be an integer between %d and %d seconds", key, minimum, maxArgumentSeconds)
	}
	return int(seconds), nil
}
