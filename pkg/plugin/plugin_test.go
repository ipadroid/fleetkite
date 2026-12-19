package plugin

import (
	"context"
	"testing"
)

// mockPlugin is a test plugin for registry testing
type mockPlugin struct {
	name string
}

func (p *mockPlugin) Name() string {
	return p.name
}

func (p *mockPlugin) Validate(args map[string]interface{}) error {
	if p.name == "fail_validation" {
		return &ValidationError{Message: "validation failed"}
	}
	return nil
}

func (p *mockPlugin) Execute(ctx context.Context, conn ServerConnection, args map[string]interface{}) (Result, error) {
	return Result{Status: StatusOk, Msg: "executed"}, nil
}

// ValidationError for testing
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// TestPluginRegistryRegister tests plugin registration
func TestPluginRegistryRegister(t *testing.T) {
	// Create and register a mock plugin
	plugin := &mockPlugin{name: "test_plugin_register"}
	Register(plugin)

	// Verify it's in the registry
	retrieved, ok := GetPlugin("test_plugin_register")
	if !ok {
		t.Error("Expected plugin to be registered")
	}
	if retrieved.Name() != "test_plugin_register" {
		t.Errorf("Expected name 'test_plugin_register', got '%s'", retrieved.Name())
	}
}

// TestPluginRegistryGetPlugin tests plugin retrieval
func TestPluginRegistryGetPlugin(t *testing.T) {
	// Register a plugin
	plugin := &mockPlugin{name: "test_get_plugin"}
	Register(plugin)

	// Get existing plugin
	retrieved, ok := GetPlugin("test_get_plugin")
	if !ok {
		t.Fatal("Expected to get plugin")
	}
	if retrieved.Name() != "test_get_plugin" {
		t.Errorf("Expected name 'test_get_plugin', got '%s'", retrieved.Name())
	}

	// Get non-existent plugin
	_, ok = GetPlugin("nonexistent")
	if ok {
		t.Error("Expected not to find nonexistent plugin")
	}
}

// TestPluginRegistryMultiplePlugins tests registering multiple plugins
func TestPluginRegistryMultiplePlugins(t *testing.T) {
	// Register multiple plugins
	Register(&mockPlugin{name: "plugin1"})
	Register(&mockPlugin{name: "plugin2"})
	Register(&mockPlugin{name: "plugin3"})

	// Verify all are retrievable
	for _, name := range []string{"plugin1", "plugin2", "plugin3"} {
		p, ok := GetPlugin(name)
		if !ok {
			t.Errorf("Expected to find plugin '%s'", name)
		}
		if p.Name() != name {
			t.Errorf("Expected name '%s', got '%s'", name, p.Name())
		}
	}
}

// TestValidateTask tests task validation
func TestValidateTask(t *testing.T) {
	// Register a plugin
	Register(&mockPlugin{name: "valid_plugin"})
	Register(&mockPlugin{name: "fail_validation"})

	// Test valid plugin with args
	err := ValidateTask("valid_plugin", map[string]interface{}{"key": "value"})
	if err != nil {
		t.Errorf("Expected no error for valid_plugin, got %v", err)
	}

	// Test nonexistent plugin
	err = ValidateTask("nonexistent_plugin", map[string]interface{}{})
	if err == nil {
		t.Error("Expected error for nonexistent plugin")
	}

	// Test fail validation plugin
	err = ValidateTask("fail_validation", map[string]interface{}{})
	if err == nil {
		t.Error("Expected error for fail_validation plugin")
	}
}

// TestRenderString tests string rendering
func TestRenderString(t *testing.T) {
	vars := map[string]interface{}{"name": "world"}
	result := RenderString("hello {{.name}}", vars)
	t.Logf("Rendered: %s", result)
}

// TestRenderArgs tests argument rendering
func TestRenderArgs(t *testing.T) {
	args := map[string]interface{}{
		"command": "{{.cmd}}",
		"number":  42,
		"bool":    true,
	}
	vars := map[string]interface{}{"cmd": "ls"}
	result := RenderArgs(args, vars)

	if result["number"].(int) != 42 {
		t.Errorf("Expected number 42, got %v", result["number"])
	}
	if result["bool"].(bool) != true {
		t.Errorf("Expected bool true, got %v", result["bool"])
	}
	t.Logf("RenderArgs result: %v", result)
}

// TestRenderArgsPreservesNonString tests that non-string values are preserved
func TestRenderArgsPreservesNonString(t *testing.T) {
	args := map[string]interface{}{
		"number": 42,
		"bool":   true,
		"list":   []interface{}{"a", "b", "c"},
	}

	result := RenderArgs(args, map[string]interface{}{})

	if n, ok := result["number"].(int); !ok || n != 42 {
		t.Errorf("Expected number 42, got %v", result["number"])
	}

	if b, ok := result["bool"].(bool); !ok || !b {
		t.Errorf("Expected bool true, got %v", result["bool"])
	}

	if lst, ok := result["list"].([]interface{}); !ok || len(lst) != 3 {
		t.Errorf("Expected list with 3 items, got %v", result["list"])
	}
}

func TestSSHAdapterWithoutClient(t *testing.T) {
	conn, release := ContextConnection(t.Context(), NewSSHAdapter(nil))
	defer release()
	if conn.IsAlive() || conn.GetClient() != nil || conn.Address() != "" {
		t.Fatal("missing client reported a live transport")
	}
	if session, err := conn.NewSession(); err == nil || session != nil {
		t.Fatalf("opening a session without a client returned %v, %v", session, err)
	}
}

// TestResultStatusConstants tests result status values
func TestResultStatusConstants(t *testing.T) {
	if StatusOk != "ok" {
		t.Errorf("Expected StatusOk 'ok', got '%s'", StatusOk)
	}
	if StatusChanged != "changed" {
		t.Errorf("Expected StatusChanged 'changed', got '%s'", StatusChanged)
	}
	if StatusFailed != "failed" {
		t.Errorf("Expected StatusFailed 'failed', got '%s'", StatusFailed)
	}
}

// TestResultStructure tests Result struct
func TestResultStructure(t *testing.T) {
	result := Result{
		Status: StatusOk,
		Msg:    "success",
		Data:   map[string]interface{}{"key": "value"},
	}

	if result.Status != StatusOk {
		t.Errorf("Expected status 'ok', got '%s'", result.Status)
	}
	if result.Msg != "success" {
		t.Errorf("Expected msg 'success', got '%s'", result.Msg)
	}
	if result.Data["key"] != "value" {
		t.Errorf("Expected data key 'value', got '%v'", result.Data["key"])
	}
}

// TestContextKeyConstants tests context key constants
func TestContextKeyConstants(t *testing.T) {
	if ContextKeyTimeout != "timeout" {
		t.Errorf("Expected ContextKeyTimeout 'timeout', got '%s'", ContextKeyTimeout)
	}
	if ContextKeyVars != "vars" {
		t.Errorf("Expected ContextKeyVars 'vars', got '%s'", ContextKeyVars)
	}
}

func TestRenderArgsTypedPrompts(t *testing.T) {
	pairs := []map[string]any{{"prompt": "{{ pattern }}", "answer": "{{ reply }}"}}
	args := map[string]any{"expect_pairs": pairs, "nilAny": []any(nil), "nilTyped": []map[string]any(nil)}
	got := RenderArgs(args, map[string]any{"pattern": "ready", "reply": "ok"})
	item := got["expect_pairs"].([]map[string]any)[0]
	if item["prompt"] != "ready" || item["answer"] != "ok" || pairs[0]["prompt"] != "{{ pattern }}" || got["nilAny"].([]any) != nil || got["nilTyped"].([]map[string]any) != nil {
		t.Fatalf("rendered=%v, input=%v", got, args)
	}
}
