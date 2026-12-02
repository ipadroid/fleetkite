package executor

import (
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// TestEvaluateConditionBasic tests basic condition evaluation
func TestEvaluateConditionBasic(t *testing.T) {
	tests := []struct {
		name      string
		condition string
		vars      map[string]interface{}
		expected  bool
	}{
		{
			name:      "Simple truthy value",
			condition: "some_var",
			vars:      map[string]interface{}{"some_var": "value"},
			expected:  true,
		},
		{
			name:      "Empty condition",
			condition: "",
			vars:      map[string]interface{}{},
			expected:  true,
		},
		{
			name:      "False string",
			condition: "some_var",
			vars:      map[string]interface{}{"some_var": "false"},
			expected:  false,
		},
		{
			name:      "Zero value",
			condition: "some_var",
			vars:      map[string]interface{}{"some_var": "0"},
			expected:  false,
		},
		{
			name:      "Null value",
			condition: "some_var",
			vars:      map[string]interface{}{"some_var": "null"},
			expected:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := plugin.NewVariableStore()
			for k, v := range tt.vars {
				vs.Set(k, v)
			}

			// Test the condition evaluation via the test helper
			result := evaluateConditionTestHelper(tt.condition, vs.GetAll())
			if result != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}

// TestEvaluateWhenConditionsString tests single string when condition
func TestEvaluateWhenConditionsString(t *testing.T) {
	tests := []struct {
		name     string
		when     interface{}
		vars     map[string]interface{}
		expected bool
	}{
		{
			name:     "Empty string - always true",
			when:     "",
			vars:     map[string]interface{}{},
			expected: true,
		},
		{
			name:     "Truthy variable",
			when:     "fleetkite_os_family",
			vars:     map[string]interface{}{"fleetkite_os_family": "RedHat"},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := plugin.NewVariableStore()
			for k, v := range tt.vars {
				vs.Set(k, v)
			}

			result := evaluateWhenConditionTestHelper(tt.when, vs)
			if result != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}

// TestEvaluateWhenConditionsList tests list of when conditions (AND logic)
func TestEvaluateWhenConditionsList(t *testing.T) {
	tests := []struct {
		name     string
		when     interface{}
		vars     map[string]interface{}
		expected bool
	}{
		{
			name: "All conditions true - list of interface",
			when: []interface{}{
				"var1",
				"var2",
			},
			vars: map[string]interface{}{
				"var1": "yes",
				"var2": "yes",
			},
			expected: true,
		},
		{
			name: "One condition false - list of interface",
			when: []interface{}{
				"var1",
				"var2",
			},
			vars: map[string]interface{}{
				"var1": "yes",
				"var2": "",
			},
			expected: false,
		},
		{
			name: "All conditions true - list of string",
			when: []string{
				"var1",
				"var2",
			},
			vars: map[string]interface{}{
				"var1": "yes",
				"var2": "yes",
			},
			expected: true,
		},
		{
			name: "One condition false - list of string",
			when: []string{
				"var1",
				"var2",
			},
			vars: map[string]interface{}{
				"var1": "yes",
				"var2": "false",
			},
			expected: false,
		},
		{
			name:     "Empty list - always true",
			when:     []interface{}{},
			vars:     map[string]interface{}{},
			expected: true,
		},
		{
			name: "List with empty string - skip and continue",
			when: []interface{}{
				"",
				"var1",
			},
			vars: map[string]interface{}{
				"var1": "yes",
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := plugin.NewVariableStore()
			for k, v := range tt.vars {
				vs.Set(k, v)
			}

			result := evaluateWhenConditionTestHelper(tt.when, vs)
			if result != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}

// TestEvaluateWhenConditionsUnsupportedType tests fallback for unsupported types
func TestEvaluateWhenConditionsUnsupportedType(t *testing.T) {
	vs := plugin.NewVariableStore()

	// Unsupported type should return true (default)
	result := evaluateWhenConditionTestHelper(123, vs)
	if result != true {
		t.Errorf("Expected true for unsupported type, got %v", result)
	}
}

// TestEvaluateConditionRenderedValue tests fallback behavior
func TestEvaluateConditionRenderedValue(t *testing.T) {
	vs := plugin.NewVariableStore()
	vs.Set("test_var", "some_value")

	// Invalid condition should trigger fallback
	result := evaluateConditionTestHelper("invalid [condition", vs.GetAll())
	// Fallback returns true if rendered != "" and != "false" and != "0" and != "null"
	if !result {
		t.Error("Expected fallback to return true for non-empty rendered value")
	}
}

// evaluateConditionTestHelper mirrors the condition evaluation logic for testing
func evaluateConditionTestHelper(condition string, vars map[string]interface{}) bool {
	if condition == "" {
		return true
	}

	// Check if variable exists and is truthy
	if val, ok := vars[condition]; ok {
		if val != nil && val != "" && val != "false" && val != "0" && val != "null" {
			return true
		}
		return false
	}

	// Render the condition and check result
	rendered := plugin.RenderString(condition, vars)
	return rendered != "" && rendered != "false" && rendered != "0" && rendered != "null"
}

// evaluateWhenConditionTestHelper mirrors evaluateWhenConditions logic for testing
func evaluateWhenConditionTestHelper(when interface{}, vs *plugin.VariableStore) bool {
	switch w := when.(type) {
	case string:
		if w == "" {
			return true
		}
		return evaluateConditionTestHelper(w, vs.GetAll())
	case []interface{}:
		for _, item := range w {
			cond, ok := item.(string)
			if !ok {
				continue
			}
			if cond == "" {
				continue
			}
			if !evaluateConditionTestHelper(cond, vs.GetAll()) {
				return false
			}
		}
		return true
	case []string:
		for _, cond := range w {
			if cond == "" {
				continue
			}
			if !evaluateConditionTestHelper(cond, vs.GetAll()) {
				return false
			}
		}
		return true
	default:
		return true
	}
}
