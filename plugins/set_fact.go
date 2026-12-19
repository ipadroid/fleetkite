package plugins

import (
	"context"
	"fmt"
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

// parseSetFactArgs 统一校验 set_fact 的 cacheable 布尔参数与可写键列表；
// 仅在静态 Validate 阶段允许未渲染的 cacheable 模板，并排除 cacheable 与 _become_ 内部字段。
func parseSetFactArgs(args map[string]any, allowTemplates bool) (bool, []string, error) {
	cacheable, err := parseBoolOption(args, "cacheable", allowTemplates)
	if err != nil {
		return false, nil, err
	}
	var keys []string
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if key == "cacheable" || strings.HasPrefix(key, "_become_") {
			continue
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return false, nil, fmt.Errorf("set_fact requires at least one key-value pair")
	}
	return cacheable, keys, nil
}

func (p *SetFactPlugin) Validate(args map[string]interface{}) error {
	_, _, err := parseSetFactArgs(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 set_fact 参数，拒绝未渲染的 cacheable 模板和空可写键集合。
func (p *SetFactPlugin) ValidateRendered(args map[string]any) error {
	_, _, err := parseSetFactArgs(args, false)
	return err
}

func (p *SetFactPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	cacheable, keys, err := parseSetFactArgs(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}

	// Get VariableStore from context
	vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
	if !ok || vs == nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    "VariableStore not found in context",
		}, fmt.Errorf("variable store not available")
	}

	changes := make([]string, 0, len(keys))
	for _, key := range keys {
		// Render the value using existing variables
		renderedValue := p.renderValue(args[key], vs)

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
