package executor

import (
	"maps"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// resolveLoopItems converts loop configuration into a slice of items
func (tr *TaskRunner) resolveLoopItems(loop interface{}, vs *plugin.VariableStore) ([]interface{}, bool) {
	switch v := loop.(type) {
	case []interface{}:
		return v, false
	case map[string]interface{}:
		// Handle with_dict: convert map to list of {key, value} maps
		return convertDictToItems(v), true
	case string:
		// Check if it's a variable reference like "{{my_list}}" or "{{my_dict}}"
		trimmed := strings.Trim(v, "{} ")
		variables := vs.VariablesFor(v)
		if val, ok := variables[trimmed]; ok {
			if list, ok := val.([]interface{}); ok {
				return list, false
			}
			if dict, ok := val.(map[string]interface{}); ok {
				return convertDictToItems(dict), true
			}
		}
		// If not a direct variable, render it. It might be a comma-separated string or a single item.
		rendered := plugin.RenderString(v, variables)
		if strings.HasPrefix(rendered, "[") && strings.HasSuffix(rendered, "]") {
			content := strings.Trim(rendered, "[]")
			parts := strings.Split(content, ",")
			var items []interface{}
			for _, p := range parts {
				items = append(items, strings.TrimSpace(p))
			}
			return items, false
		}
		return []interface{}{rendered}, false
	default:
		return []interface{}{v}, false
	}
}

// convertDictToItems converts a map to a slice of {key, value} maps for with_dict
func convertDictToItems(dict map[string]interface{}) []interface{} {
	items := make([]interface{}, 0, len(dict))
	for _, k := range slices.Sorted(maps.Keys(dict)) {
		items = append(items, map[string]interface{}{
			"key":   k,
			"value": dict[k],
		})
	}
	return items
}
