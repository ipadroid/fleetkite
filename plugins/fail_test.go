package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestFailPlugin_Name(t *testing.T) {
	p := &FailPlugin{}
	if p.Name() != "fail" {
		t.Errorf("Expected name 'fail', got '%s'", p.Name())
	}
}

func TestFailPlugin_Validate(t *testing.T) {
	p := &FailPlugin{}

	// Should always be valid
	err := p.Validate(map[string]interface{}{})
	if err != nil {
		t.Errorf("Empty args should be valid, got error: %v", err)
	}

	err = p.Validate(map[string]interface{}{"msg": "error message"})
	if err != nil {
		t.Errorf("With msg should be valid, got error: %v", err)
	}
}

func TestFailPlugin_Execute_Basic(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Mock server

	// Test basic fail
	args := map[string]interface{}{
		"msg": "Test failure",
	}

	result, err := p.Execute(ctx, nil, args)

	// Should return error
	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result.Status != plugin.StatusFailed {
		t.Errorf("Expected status failed, got %v", result.Status)
	}

	if result.Msg != "Test failure" {
		t.Errorf("Expected 'Test failure', got '%s'", result.Msg)
	}

	if !strings.Contains(err.Error(), "Test failure") {
		t.Errorf("Error should contain message, got: %v", err)
	}
}

func TestFailPlugin_Execute_WithVariables(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("error_msg", "Critical error occurred")
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with variable substitution
	args := map[string]interface{}{
		"msg": "Error: {{.error_msg}}",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result.Msg != "Error: Critical error occurred" {
		t.Errorf("Expected 'Error: Critical error occurred', got '%s'", result.Msg)
	}
}

func TestFailPlugin_Execute_WithWhen_ConditionTrue(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("should_fail", true)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with when condition that evaluates to true
	args := map[string]interface{}{
		"msg":  "Conditional failure",
		"when": "{{.should_fail}}",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Expected error when condition is true, got nil")
	}

	if result.Status != plugin.StatusFailed {
		t.Errorf("Expected status failed, got %v", result.Status)
	}
}

func TestFailPlugin_Execute_WithWhen_ConditionFalse(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("should_fail", false)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with when condition that evaluates to false
	args := map[string]interface{}{
		"msg":  "Should not fail",
		"when": "{{.should_fail}}",
	}

	result, err := p.Execute(ctx, nil, args)

	// Should NOT return error
	if err != nil {
		t.Errorf("Expected no error when condition is false, got: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}

	if result.Msg != "Condition not met, not failing" {
		t.Errorf("Expected 'Condition not met, not failing', got '%s'", result.Msg)
	}
}

func TestFailPlugin_Execute_WithWhen_ConditionStringFalse(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Create variable store
	vs := plugin.NewVariableStore()
	vs.Set("should_fail", "false")
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	// Mock server

	// Test with when condition that evaluates to string "false"
	args := map[string]interface{}{
		"msg":  "Should not fail",
		"when": "{{.should_fail}}",
	}

	result, err := p.Execute(ctx, nil, args)

	// Should NOT return error
	if err != nil {
		t.Errorf("Expected no error when condition is 'false', got: %v", err)
	}

	if result.Status != plugin.StatusOk {
		t.Errorf("Expected status ok, got %v", result.Status)
	}
}

func TestFailPlugin_Execute_NoMsg(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Mock server

	// Test without msg parameter
	args := map[string]interface{}{}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result.Msg != "Failed as requested" {
		t.Errorf("Expected default message 'Failed as requested', got '%s'", result.Msg)
	}
}

func TestFailPlugin_Execute_WithoutVariableStore(t *testing.T) {
	p := &FailPlugin{}
	ctx := context.Background()

	// Mock server

	// Test without variable store in context
	args := map[string]interface{}{
		"msg": "Simple failure",
	}

	result, err := p.Execute(ctx, nil, args)

	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result.Msg != "Simple failure" {
		t.Errorf("Expected 'Simple failure', got '%s'", result.Msg)
	}
}
