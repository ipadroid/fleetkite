package plugins

import (
	"context"
	"slices"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type stubPlugin struct{ name string }

func (s stubPlugin) Execute(context.Context, plugin.ServerConnection, map[string]interface{}) (plugin.Result, error) {
	return plugin.Result{}, nil
}
func (s stubPlugin) Validate(map[string]interface{}) error { return nil }
func (s stubPlugin) Name() string                          { return s.name }

type localModeDisabledPlugin struct{ stubPlugin }

func (localModeDisabledPlugin) SupportsLocalMode() bool { return false }

func TestSupportsLocalModeDefaults(t *testing.T) {
	t.Run("nil plugin defaults to false", func(t *testing.T) {
		if plugin.SupportsLocalMode(nil) {
			t.Fatal("expected nil plugin to reject local mode")
		}
	})

	t.Run("undeclared plugin defaults to false", func(t *testing.T) {
		if plugin.SupportsLocalMode(stubPlugin{name: "undeclared"}) {
			t.Fatal("expected undeclared plugin to reject local mode")
		}
	})

	t.Run("explicitly false plugin is rejected", func(t *testing.T) {
		if plugin.SupportsLocalMode(localModeDisabledPlugin{stubPlugin{name: "disabled"}}) {
			t.Fatal("expected plugin returning false to reject local mode")
		}
	})
}

func TestRegisteredPluginsLocalModeSet(t *testing.T) {
	expected := []string{
		"assert",
		"debug",
		"fail",
		"file",
		"get_url",
		"http",
		"lineinfile",
		"set_fact",
		"setup",
		"shell",
		"stat",
		"template",
		"unarchive",
		"wait_for",
	}

	var got []string
	for _, name := range plugin.Names() {
		p, ok := plugin.GetPlugin(name)
		if !ok {
			t.Fatalf("registered plugin %q missing from registry", name)
		}
		if plugin.SupportsLocalMode(p) {
			got = append(got, name)
		}
	}

	if !slices.Equal(got, expected) {
		t.Fatalf("local mode plugin set mismatch:\n got: %v\nwant: %v", got, expected)
	}
}
