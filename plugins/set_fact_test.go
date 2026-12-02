package plugins

import (
	"context"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestSetFactPlugin_Name(t *testing.T) {
	p := &SetFactPlugin{}
	if p.Name() != "set_fact" {
		t.Errorf("Expected name 'set_fact', got %s", p.Name())
	}
}

func TestSetFactPlugin_Validate(t *testing.T) {
	p := &SetFactPlugin{}

	// Valid: has arguments
	args := map[string]interface{}{
		"key1": "value1",
		"key2": "value2",
	}
	if err := p.Validate(args); err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Invalid: empty arguments
	args = map[string]interface{}{}
	if err := p.Validate(args); err == nil {
		t.Error("Expected error for empty args")
	}
}

func TestSetFactPlugin_Execute_Simple(t *testing.T) {
	p := &SetFactPlugin{}
	vs := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"app_name":    "MyApp",
		"app_version": "v1.0.0",
	}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusChanged {
		t.Errorf("Expected status 'changed', got %s", result.Status)
	}

	// Verify variables were set
	if vs.Get("app_name") != "MyApp" {
		t.Errorf("Expected app_name='MyApp', got %v", vs.Get("app_name"))
	}

	if vs.Get("app_version") != "v1.0.0" {
		t.Errorf("Expected app_version='v1.0.0', got %v", vs.Get("app_version"))
	}
}

func TestSetFactPlugin_Execute_WithTemplate(t *testing.T) {
	p := &SetFactPlugin{}
	vs := plugin.NewVariableStore()

	// Set some initial variables
	vs.Set("base_url", "http://example.com")
	vs.Set("port", 8080)

	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"full_url": "{{base_url}}:{{port}}/api",
		"greeting": "Hello {{app_name}}",
	}

	// First set app_name
	vs.Set("app_name", "World")

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusChanged {
		t.Errorf("Expected status 'changed', got %s", result.Status)
	}

	// Verify templated values
	if vs.Get("full_url") != "http://example.com:8080/api" {
		t.Errorf("Expected full_url='http://example.com:8080/api', got %v", vs.Get("full_url"))
	}

	if vs.Get("greeting") != "Hello World" {
		t.Errorf("Expected greeting='Hello World', got %v", vs.Get("greeting"))
	}
}

func TestSetFactPlugin_Execute_ComplexStructures(t *testing.T) {
	p := &SetFactPlugin{}
	vs := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"config": map[string]interface{}{
			"database": map[string]interface{}{
				"host": "localhost",
				"port": 5432,
			},
			"features": []interface{}{"logging", "monitoring"},
		},
	}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusChanged {
		t.Errorf("Expected status 'changed', got %s", result.Status)
	}

	// Verify complex structure was set
	configVal := vs.Get("config")
	configMap, ok := configVal.(map[string]interface{})
	if !ok {
		t.Fatalf("Expected config to be map, got %T", configVal)
	}

	db := configMap["database"].(map[string]interface{})
	if db["host"] != "localhost" {
		t.Errorf("Expected db host 'localhost', got %v", db["host"])
	}

	if db["port"] != 5432 {
		t.Errorf("Expected db port 5432, got %v", db["port"])
	}

	features := configMap["features"].([]interface{})
	if len(features) != 2 {
		t.Errorf("Expected 2 features, got %d", len(features))
	}
}

func TestSetFactPlugin_Execute_WithLoop(t *testing.T) {
	// This tests the integration with loop functionality
	// The loop is handled by the executor, not the plugin itself
	// But we can test that set_fact works correctly when called multiple times

	p := &SetFactPlugin{}
	vs := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// Simulate loop items
	items := []interface{}{
		map[string]interface{}{"key": "item1", "value": "value1"},
		map[string]interface{}{"key": "item2", "value": "value2"},
	}

	for _, item := range items {
		itemMap := item.(map[string]interface{})
		args := map[string]interface{}{
			itemMap["key"].(string): itemMap["value"],
		}

		_, err := p.Execute(ctx, nil, args)
		if err != nil {
			t.Fatalf("Execute failed in loop: %v", err)
		}
	}

	// Verify all items were set
	if vs.Get("item1") != "value1" {
		t.Errorf("Expected item1='value1', got %v", vs.Get("item1"))
	}

	if vs.Get("item2") != "value2" {
		t.Errorf("Expected item2='value2', got %v", vs.Get("item2"))
	}
}

func TestSetFactPlugin_Execute_Overwrite(t *testing.T) {
	p := &SetFactPlugin{}
	vs := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// Set initial value
	vs.Set("counter", 1)

	// Overwrite with set_fact
	args := map[string]interface{}{
		"counter": 10,
	}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusChanged {
		t.Errorf("Expected status 'changed', got %s", result.Status)
	}

	// Verify overwrite
	if vs.Get("counter") != 10 {
		t.Errorf("Expected counter=10, got %v", vs.Get("counter"))
	}
}
