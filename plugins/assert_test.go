package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestAssertPlugin_Name(t *testing.T) {
	p := &AssertPlugin{}
	if p.Name() != "assert" {
		t.Errorf("Expected name 'assert', got '%s'", p.Name())
	}
}

func TestAssertPlugin_Validate(t *testing.T) {
	p := &AssertPlugin{}

	// Test without 'that' parameter
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require 'that' parameter")
	}

	// Test with empty string
	err = p.Validate(map[string]interface{}{"that": ""})
	if err == nil {
		t.Error("Should reject empty string")
	}

	// Test with valid string
	err = p.Validate(map[string]interface{}{"that": "1 == 1"})
	if err != nil {
		t.Errorf("Valid string should pass, got error: %v", err)
	}

	// Test with empty list
	err = p.Validate(map[string]interface{}{"that": []interface{}{}})
	if err == nil {
		t.Error("Should reject empty list")
	}

	// Test with valid list
	err = p.Validate(map[string]interface{}{"that": []interface{}{"1 == 1", "2 == 2"}})
	if err != nil {
		t.Errorf("Valid list should pass, got error: %v", err)
	}

	// Test with list containing non-string
	err = p.Validate(map[string]interface{}{"that": []interface{}{"1 == 1", 123}})
	if err == nil {
		t.Error("Should reject list with non-string items")
	}

	// Test with invalid type
	err = p.Validate(map[string]interface{}{"that": 123})
	if err == nil {
		t.Error("Should reject non-string/list types")
	}
}

func TestAssertPlugin_Execute_SingleConditionTrue(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("value", 10)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test single true condition
	args := map[string]interface{}{
		"that": "{{.value}} > 5",
	}

	result, err := p.Execute(ctx, nil, args)

	if err != nil {
		t.Errorf("Should succeed for true condition, got error: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}

	if result.Msg != "All assertions passed" {
		t.Errorf("Expected success message, got '%s'", result.Msg)
	}
}

func TestAssertPlugin_Execute_SingleConditionFalse(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("value", 3)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test single false condition
	args := map[string]interface{}{
		"that": "{{.value}} > 5",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Should fail for false condition")
	}

	if result.Status != plugin.StatusFailed {
		t.Errorf("Expected status failed, got %v", result.Status)
	}

	if !strings.Contains(result.Msg, "Assertion failed") {
		t.Errorf("Expected failure message, got '%s'", result.Msg)
	}
}

func TestAssertPlugin_Execute_MultipleConditionsAllTrue(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("a", 5)
	vs.Set("b", 10)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test multiple true conditions
	args := map[string]interface{}{
		"that": []interface{}{
			"{{.a}} > 0",
			"{{.b}} > 5",
			"{{.a}} < {{.b}}",
		},
	}

	result, err := p.Execute(ctx, nil, args)

	if err != nil {
		t.Errorf("Should succeed for all true conditions, got error: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}
}

func TestAssertPlugin_Execute_MultipleConditionsSomeFalse(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("a", 5)
	vs.Set("b", 10)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with one false condition
	args := map[string]interface{}{
		"that": []interface{}{
			"{{.a}} > 0",
			"{{.b}} < 5", // This is false
			"{{.a}} < {{.b}}",
		},
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Should fail when any condition is false")
	}

	if result.Status != plugin.StatusFailed {
		t.Errorf("Expected status failed, got %v", result.Status)
	}

	// Check that failed conditions are tracked
	if result.Data == nil {
		t.Error("Expected data to be set")
	} else {
		data := result.Data
		if failed, ok := data["failed"].([]string); ok {
			if len(failed) != 1 {
				t.Errorf("Expected 1 failed condition, got %d", len(failed))
			}
		}
	}
}

func TestAssertPlugin_Execute_WithCustomSuccessMsg(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	vs := plugin.NewVariableStore()
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"that":        "1 == 1",
		"success_msg": "Custom success message",
	}

	result, err := p.Execute(ctx, nil, args)

	if err != nil {
		t.Errorf("Should succeed, got error: %v", err)
	}

	if result.Msg != "Custom success message" {
		t.Errorf("Expected custom message, got '%s'", result.Msg)
	}
}

func TestAssertPlugin_Execute_WithCustomFailMsg(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	vs := plugin.NewVariableStore()
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"that":     "1 == 2",
		"fail_msg": "Custom failure message",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Should fail")
	}

	if result.Msg != "Custom failure message" {
		t.Errorf("Expected custom failure message, got '%s'", result.Msg)
	}
}

func TestAssertPlugin_Execute_WithQuiet(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	vs := plugin.NewVariableStore()
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"that":  "1 == 1",
		"quiet": true,
	}

	result, err := p.Execute(ctx, nil, args)

	if err != nil {
		t.Errorf("Should succeed, got error: %v", err)
	}

	// With quiet=true, data should be minimal
	if result.Data != nil {
		t.Errorf("Expected no data with quiet=true, got %v", result.Data)
	}
}

func TestAssertPlugin_Execute_WithInvalidExpression(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	vs := plugin.NewVariableStore()
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	args := map[string]interface{}{
		"that": "invalid expression {{",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Should fail for invalid expression")
	}

	if result.Status != plugin.StatusFailed {
		t.Errorf("Expected status failed, got %v", result.Status)
	}
}

func TestAssertPlugin_Execute_NoVariableStore(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	// No variable store in context

	args := map[string]interface{}{
		"that": "1 == 1",
	}

	result, err := p.Execute(ctx, nil, args)

	if err != nil {
		t.Errorf("Should work without variable store, got error: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}
}
