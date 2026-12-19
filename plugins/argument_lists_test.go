package plugins

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestPluginStringListsRejectCoercion(t *testing.T) {
	for _, tc := range []struct {
		p interface {
			plugin.Plugin
			plugin.RenderedValidator
			plugin.WriteAwarePlugin
		}
		key  string
		args map[string]any
	}{
		{&UserPlugin{}, "groups", map[string]any{"name": "alice"}},
		{&TransferPlugin{}, "exclude", map[string]any{"local_path": "input", "remote_path": "output", "recursive": true}},
		{&TemplatePlugin{}, "delimiters", map[string]any{"src": "input", "dest": "output", "engine": "gotmpl"}},
	} {
		t.Run(tc.p.Name(), func(t *testing.T) {
			tc.args[tc.key] = []any{"first", false}
			_, writes, execErr := tc.p.ExecuteWithWriteOutcome(t.Context(), nil, tc.args)
			if writes != (plugin.WriteOutcome{}) {
				t.Fatalf("unexpected writes: %+v", writes)
			}
			for _, err := range []error{tc.p.Validate(tc.args), tc.p.ValidateRendered(tc.args), execErr} {
				if err == nil || !strings.Contains(err.Error(), tc.key) || !strings.Contains(err.Error(), "index 1") {
					t.Fatalf("missing field/index: %v", err)
				}
			}
		})
	}
}
