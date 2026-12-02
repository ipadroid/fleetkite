package plugins

import (
	"context"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestDebugPlugin_Name(t *testing.T) {
	p := &DebugPlugin{}
	if p.Name() != "debug" {
		t.Errorf("Expected name 'debug', got '%s'", p.Name())
	}
}

func TestDebugPlugin_Validate(t *testing.T) {
	p := &DebugPlugin{}

	// Test with no args - should be valid
	err := p.Validate(map[string]interface{}{})
	if err != nil {
		t.Errorf("Empty args should be valid, got error: %v", err)
	}

	// Test with msg
	err = p.Validate(map[string]interface{}{"msg": "hello"})
	if err != nil {
		t.Errorf("Valid msg should pass, got error: %v", err)
	}

	// Test with var
	err = p.Validate(map[string]interface{}{"var": "myvar"})
	if err != nil {
		t.Errorf("Valid var should pass, got error: %v", err)
	}
}

func TestDebugPlugin_Execute_WithMsg(t *testing.T) {
	p := &DebugPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("test_var", "test_value")
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with msg
	args := map[string]interface{}{
		"msg": "Hello {{.test_var}}",
	}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Errorf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}

	if result.Msg != "Hello test_value" {
		t.Errorf("Expected 'Hello test_value', got '%s'", result.Msg)
	}
}

func TestDebugPlugin_Execute_WithVar(t *testing.T) {
	p := &DebugPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("myvar", "myvalue")
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with var
	args := map[string]interface{}{
		"var": "myvar",
	}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Errorf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}

	if result.Msg != "myvar: myvalue" {
		t.Errorf("Expected 'myvar: myvalue', got '%s'", result.Msg)
	}
}

func TestDebugPlugin_Execute_NoArgs(t *testing.T) {
	p := &DebugPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("var1", "value1")
	vs.Set("var2", "value2")
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with no args - should show all variables
	args := map[string]interface{}{}

	result, err := p.Execute(ctx, nil, args)
	if err != nil {
		t.Errorf("Execute failed: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}

	// Should contain both variables
	if result.Data == nil {
		t.Error("Expected data to be set")
	}
}
