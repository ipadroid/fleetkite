package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/config"
	"maps"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// SetFactPlugin implements the set_fact functionality
// This plugin sets variables/facts directly in the VariableStore
// It does NOT require SSH connection (runs locally)
type SetFactPlugin struct{}

func init() {
	plugin.Register(&SetFactPlugin{})
}

func (p *SetFactPlugin) Name() string {
	return "set_fact"
}

func (p *SetFactPlugin) Validate(args map[string]interface{}) error {
	// set_fact requires at least one key-value pair
	if len(args) == 0 || (len(args) == 1 && args["cacheable"] != nil) {
		return fmt.Errorf("set_fact requires at least one key-value pair")
	}
	value, _ := args["cacheable"].(string)
	if strings.Contains(value, "{{") {
		return nil
	}
	_, err := config.GetBoolArg(args, "cacheable", false)
	return err
}

func (p *SetFactPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	// Get VariableStore from context
	vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
	if !ok {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    "VariableStore not found in context",
		}, fmt.Errorf("variable store not available")
	}

	// Process each key-value pair
	cacheable, err := config.GetBoolArg(args, "cacheable", false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	changes := []string{}
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if key == "cacheable" || strings.HasPrefix(key, "_become_") {
			continue
		}
		value := args[key]
		// Render the value using existing variables
		renderedValue := p.renderValue(value, vs)

		// Set the fact
		vs.Set(key, renderedValue)
		changes = append(changes, key)
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Set facts: %v", changes),
		Data: map[string]interface{}{
			"set_facts": changes,
			"cacheable": cacheable,
		},
	}, nil
}

// renderValue recursively renders template variables in the value
func (p *SetFactPlugin) renderValue(value interface{}, vs *plugin.VariableStore) interface{} {
	switch v := value.(type) {
	case string:
		// Render template strings
		return plugin.RenderString(v, vs.VariablesFor(v))
	case map[string]interface{}:
		// Recursively render maps
		result := make(map[string]interface{})
		for k, val := range v {
			result[k] = p.renderValue(val, vs)
		}
		return result
	case []interface{}:
		// Recursively render slices
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = p.renderValue(item, vs)
		}
		return result
	default:
		return v
	}
}

func (p *SetFactPlugin) SupportsCheckMode() bool { return true }
func (p *SetFactPlugin) SupportsLocalMode() bool { return true }
