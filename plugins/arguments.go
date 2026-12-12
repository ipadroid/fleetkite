package plugins

import (
	"strings"

	"github.com/ipadroid/fleetkite/config"
)

// Defer templated booleans only during validation. Execution must resolve them.
func parseBoolOption(args map[string]interface{}, key string, allowTemplates bool) (bool, error) {
	if value, _ := args[key].(string); allowTemplates && strings.Contains(value, "{{") {
		return false, nil
	}
	return config.GetBoolArg(args, key, false)
}
