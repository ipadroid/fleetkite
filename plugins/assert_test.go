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

func TestAssertPlugin_StrictValidation(t *testing.T) {
	p := &AssertPlugin{}
	ctx := context.Background()

	var nilStr *string
	var nilAnySlice []any
	var nilStringSlice []string

	invalidCases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{name: "nil args", args: nil, wantField: "that"},
		{name: "missing that", args: map[string]any{}, wantField: "that"},
		{name: "untyped nil that", args: map[string]any{"that": nil}, wantField: "that"},
		{name: "typed nil string pointer", args: map[string]any{"that": nilStr}, wantField: "that"},
		{name: "typed nil []any", args: map[string]any{"that": nilAnySlice}, wantField: "that"},
		{name: "typed nil []string", args: map[string]any{"that": nilStringSlice}, wantField: "that"},
		{name: "whitespace string that", args: map[string]any{"that": "   \t\n  "}, wantField: "that"},
		{name: "empty []string that", args: map[string]any{"that": []string{}}, wantField: "that"},
		{name: "[]any with whitespace element", args: map[string]any{"that": []any{"1 == 1", "  \t "}}, wantField: "that"},
		{name: "[]any with nil element", args: map[string]any{"that": []any{"1 == 1", nil}}, wantField: "that"},
		{name: "[]any with non-string element", args: map[string]any{"that": []any{"secret-val-1", 123}}, wantField: "that", forbidden: "secret-val-1"},
		{name: "[]string with whitespace element", args: map[string]any{"that": []string{"1 == 1", " \n "}}, wantField: "that"},
		{name: "[]int that", args: map[string]any{"that": []int{1}}, wantField: "that"},
		{name: "map that", args: map[string]any{"that": map[string]any{"secret-key": "secret-map-val"}}, wantField: "that", forbidden: "secret-map-val"},
		{name: "non-string success_msg", args: map[string]any{"that": "1 == 1", "success_msg": 987654}, wantField: "success_msg", forbidden: "987654"},
		{name: "nil success_msg", args: map[string]any{"that": "1 == 1", "success_msg": nil}, wantField: "success_msg"},
		{name: "non-string fail_msg", args: map[string]any{"that": "1 == 1", "fail_msg": 123456}, wantField: "fail_msg", forbidden: "123456"},
		{name: "nil fail_msg", args: map[string]any{"that": "1 == 1", "fail_msg": nil}, wantField: "fail_msg"},
		{name: "invalid string quiet", args: map[string]any{"that": "1 == 1", "quiet": "secret-bool-val"}, wantField: "quiet", forbidden: "secret-bool-val"},
		{name: "non-bool quiet", args: map[string]any{"that": "1 == 1", "quiet": 424242}, wantField: "quiet", forbidden: "424242"},
		{name: "nil quiet", args: map[string]any{"that": "1 == 1", "quiet": nil}, wantField: "quiet"},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := func(stage string, err error) {
				t.Helper()
				if err == nil {
					t.Fatalf("%s expected error for %s, got nil", stage, tc.name)
				}
				if !strings.Contains(err.Error(), tc.wantField) {
					t.Fatalf("%s error %q should mention field %q", stage, err.Error(), tc.wantField)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("%s error %q leaked value %q", stage, err.Error(), tc.forbidden)
				}
			}

			checkErr("Validate", p.Validate(tc.args))
			checkErr("ValidateRendered", p.ValidateRendered(tc.args))

			res, execErr := p.Execute(ctx, nil, tc.args)
			if res.Status != plugin.StatusFailed {
				t.Fatalf("Execute status=%v, want %v", res.Status, plugin.StatusFailed)
			}
			checkErr("Execute", execErr)
		})
	}
}

func TestAssertPlugin_QuietTemplate(t *testing.T) {
	p := &AssertPlugin{}
	args := map[string]any{
		"that":  "1 == 1",
		"quiet": "{{.secret_quiet_flag}}",
	}

	if err := p.Validate(args); err != nil {
		t.Fatalf("Validate should allow templated quiet, got: %v", err)
	}

	if err := p.ValidateRendered(args); err == nil {
		t.Fatal("ValidateRendered should reject unresolved quiet template")
	} else if !strings.Contains(err.Error(), "quiet") || strings.Contains(err.Error(), "secret_quiet_flag") {
		t.Fatalf("ValidateRendered unexpected error: %v", err)
	}

	res, err := p.Execute(context.Background(), nil, args)
	if res.Status != plugin.StatusFailed {
		t.Fatalf("Execute status=%v, want %v", res.Status, plugin.StatusFailed)
	}
	if err == nil || !strings.Contains(err.Error(), "quiet") || strings.Contains(err.Error(), "secret_quiet_flag") {
		t.Fatalf("Execute unexpected error: %v", err)
	}
}

func TestAssertPlugin_Execute_StringSliceAndStringBool(t *testing.T) {
	p := &AssertPlugin{}
	vs := plugin.NewVariableStore()
	vs.Set("x", 10)
	vs.Set("y", 20)
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// 合法 []string 应真正求值所有条件。
	passArgs := map[string]any{
		"that": []string{
			"{{.x}} == 10",
			"{{.y}} > {{.x}}",
		},
		"quiet": "false",
	}
	if err := p.ValidateRendered(passArgs); err != nil {
		t.Fatalf("ValidateRendered unexpected error: %v", err)
	}
	res, err := p.Execute(ctx, nil, passArgs)
	if err != nil {
		t.Fatalf("Execute unexpected error: %v", err)
	}
	if res.Status != plugin.StatusOk {
		t.Fatalf("Execute status=%v, want %v", res.Status, plugin.StatusOk)
	}
	if res.Data["evaluated"] != 2 || res.Data["successful"] != 2 {
		t.Fatalf("unexpected result data: %#v", res.Data)
	}

	// []string 中包含假条件时必须失败并记录失败项。
	failArgs := map[string]any{
		"that": []string{
			"{{.x}} == 10",
			"{{.y}} < {{.x}}",
		},
	}
	res, err = p.Execute(ctx, nil, failArgs)
	if err == nil || res.Status != plugin.StatusFailed {
		t.Fatalf("Execute expected failure, got status=%v err=%v", res.Status, err)
	}
	if res.Data["evaluated"] != 2 || res.Data["successful"] != 1 {
		t.Fatalf("unexpected failure data: %#v", res.Data)
	}
	failed, _ := res.Data["failed"].([]string)
	if len(failed) != 1 || failed[0] != "{{.y}} < {{.x}}" {
		t.Fatalf("unexpected failed conditions: %#v", failed)
	}

	// 字符串布尔 quiet: "yes" 应隐藏详细 Data。
	quietArgs := map[string]any{
		"that":  []string{"1 == 1"},
		"quiet": "yes",
	}
	res, err = p.Execute(ctx, nil, quietArgs)
	if err != nil || res.Status != plugin.StatusOk || res.Data != nil {
		t.Fatalf("Execute with quiet='yes' got status=%v data=%#v err=%v", res.Status, res.Data, err)
	}
}

func TestAssertPlugin_Execute_CheckModeAndHostvars(t *testing.T) {
	p := &AssertPlugin{}
	if !p.SupportsCheckMode() {
		t.Fatal("SupportsCheckMode should be true")
	}

	vs := plugin.NewVariableStore()
	vs.SetHostVarsLoader(func() map[string]any {
		return map[string]any{
			"web1": map[string]any{"role": "frontend"},
		}
	})
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)
	ctx = context.WithValue(ctx, plugin.ContextKeyCheckMode, true)

	args := map[string]any{
		"that": `hostvars["web1"]["role"] == "frontend"`,
	}
	res, err := p.Execute(ctx, nil, args)
	if err != nil || res.Status != plugin.StatusOk {
		t.Fatalf("Execute with hostvars in check mode got status=%v err=%v", res.Status, err)
	}
}
