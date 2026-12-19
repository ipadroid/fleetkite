package util

import (
	"strings"
	"sync"
	"testing"
)

// TestCELExpressionEngine tests the CEL-based expression engine
func TestCELExpressionEngine(t *testing.T) {
	tests := []struct {
		name      string
		condition string
		env       map[string]interface{}
		expected  bool
		expectErr bool
	}{
		// Basic comparisons
		{
			name:      "Simple equality - true",
			condition: `vars.x == 5`,
			env:       map[string]interface{}{"x": 5},
			expected:  true,
		},
		{
			name:      "Simple equality - false",
			condition: `vars.x == 5`,
			env:       map[string]interface{}{"x": 3},
			expected:  false,
		},
		// Greater than
		{
			name:      "Greater than - true",
			condition: `vars.x > 10`,
			env:       map[string]interface{}{"x": 15},
			expected:  true,
		},
		{
			name:      "Greater than - false",
			condition: `vars.x > 10`,
			env:       map[string]interface{}{"x": 5},
			expected:  false,
		},
		// Less than
		{
			name:      "Less than - true",
			condition: `vars.x < 10`,
			env:       map[string]interface{}{"x": 5},
			expected:  true,
		},
		// Greater than or equal
		{
			name:      "Greater than or equal - true",
			condition: `vars.x >= 10`,
			env:       map[string]interface{}{"x": 10},
			expected:  true,
		},
		// Less than or equal
		{
			name:      "Less than or equal - true",
			condition: `vars.x <= 10`,
			env:       map[string]interface{}{"x": 10},
			expected:  true,
		},
		// Modulo operator
		{
			name:      "Modulo - even number",
			condition: `vars.x % 2 == 0`,
			env:       map[string]interface{}{"x": 4},
			expected:  true,
		},
		{
			name:      "Modulo - odd number",
			condition: `vars.x % 2 == 0`,
			env:       map[string]interface{}{"x": 3},
			expected:  false,
		},
		// Logical AND (CEL uses &&)
		{
			name:      "Logical AND - both true",
			condition: `vars.x && vars.y`,
			env:       map[string]interface{}{"x": true, "y": true},
			expected:  true,
		},
		{
			name:      "Logical AND - one false",
			condition: `vars.x && vars.y`,
			env:       map[string]interface{}{"x": true, "y": false},
			expected:  false,
		},
		// Logical OR (CEL uses ||)
		{
			name:      "Logical OR - one true",
			condition: `vars.x || vars.y`,
			env:       map[string]interface{}{"x": false, "y": true},
			expected:  true,
		},
		{
			name:      "Logical OR - both false",
			condition: `vars.x || vars.y`,
			env:       map[string]interface{}{"x": false, "y": false},
			expected:  false,
		},
		// Logical NOT (CEL uses !)
		{
			name:      "Logical NOT",
			condition: `!vars.x`,
			env:       map[string]interface{}{"x": false},
			expected:  true,
		},
		// String comparisons
		{
			name:      "String equality",
			condition: `vars.name == "test"`,
			env:       map[string]interface{}{"name": "test"},
			expected:  true,
		},
		{
			name:      "String not equal",
			condition: `vars.name != "test"`,
			env:       map[string]interface{}{"name": "other"},
			expected:  true,
		},
		// Complex expressions
		{
			name:      "Complex: (x > 0) && (x < 100)",
			condition: `vars.x > 0 && vars.x < 100`,
			env:       map[string]interface{}{"x": 50},
			expected:  true,
		},
		{
			name:      "Complex: (x > 10) || (y > 10)",
			condition: `vars.x > 10 || vars.y > 10`,
			env:       map[string]interface{}{"x": 5, "y": 20},
			expected:  true,
		},
		// Arithmetic
		{
			name:      "Arithmetic addition",
			condition: `vars.x + vars.y == 10`,
			env:       map[string]interface{}{"x": 3, "y": 7},
			expected:  true,
		},
		{
			name:      "Arithmetic multiplication",
			condition: `vars.x * vars.y == 12`,
			env:       map[string]interface{}{"x": 3, "y": 4},
			expected:  true,
		},
		// Empty condition
		{
			name:      "Empty condition returns true",
			condition: ``,
			env:       map[string]interface{}{},
			expected:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Transform env keys to remove 'vars.' prefix from condition
			condition := tt.condition
			env := tt.env
			if len(env) > 0 {
				// Check if condition uses vars.xxx syntax and fix it
				envCopy := make(map[string]interface{})
				for k, v := range env {
					// Strip 'vars.' prefix from keys
					if len(k) > 5 && k[:5] == "vars." {
						envCopy[k[5:]] = v
					} else {
						envCopy[k] = v
					}
				}
				// Also strip 'vars.' from condition
				condition = strings.ReplaceAll(condition, "vars.", "")
				env = envCopy
			}
			result, err := EvaluateCondition(condition, env)
			if tt.expectErr {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
				return
			}
			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestCELProgramCache(t *testing.T) {
	ClearCELCache()
	if size := GetCELCacheSize(); size != 0 {
		t.Fatalf("expected initial cache size 0, got %d", size)
	}

	env := map[string]interface{}{
		"status": 200,
		"user": map[string]interface{}{
			"active": true,
		},
	}

	// First evaluation: cache miss -> compile & cache
	res, err := EvaluateCondition("status == 200 && user.active == true", env)
	if err != nil || !res {
		t.Fatalf("first evaluation failed: res=%v, err=%v", res, err)
	}

	if size := GetCELCacheSize(); size != 1 {
		t.Fatalf("expected cache size 1 after evaluation, got %d", size)
	}

	// Second evaluation with same signature: should hit cache
	res, err = EvaluateCondition("status == 200 && user.active == true", env)
	if err != nil || !res {
		t.Fatalf("second evaluation failed: res=%v, err=%v", res, err)
	}

	if size := GetCELCacheSize(); size != 1 {
		t.Fatalf("expected cache size to remain 1 after hit, got %d", size)
	}

	// Clear cache test
	ClearCELCache()
	if size := GetCELCacheSize(); size != 0 {
		t.Fatalf("expected cache size 0 after clear, got %d", size)
	}
}

func TestCELProgramCache_Concurrency(t *testing.T) {
	ClearCELCache()
	var wg sync.WaitGroup
	workers := 50
	iterations := 20

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				env := map[string]interface{}{
					"retries": j,
					"worker":  workerID,
					"active":  j%2 == 0,
				}
				// Test same expression concurrently
				res, err := EvaluateCondition("retries >= 0 && worker >= 0", env)
				if err != nil || !res {
					t.Errorf("concurrent eval error: res=%v, err=%v", res, err)
				}
				// Test conditional evaluation
				_, err = EvaluateCondition("active == true", env)
				if err != nil {
					t.Errorf("concurrent eval error on active: err=%v", err)
				}
			}
		}(i)
	}

	wg.Wait()
}

func BenchmarkEvaluateCondition_Cached(b *testing.B) {
	ClearCELCache()
	env := map[string]interface{}{
		"status":  200,
		"env":     "production",
		"retries": 3,
	}
	condition := "status == 200 && env == 'production' && retries < 5"

	// Warmup
	_, _ = EvaluateCondition(condition, env)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = EvaluateCondition(condition, env)
	}
}

func TestCELMembershipAndLiterals(t *testing.T) {
	env := map[string]any{
		"msg":    "error: 'worker' in group",
		"group":  []string{"worker", "db"},
		"labels": map[string]any{"worker": true},
		"result": map[string]any{"stdout": "it's ready"},
		"quoted": `msg contains "worker"`,
	}
	for _, expr := range []string{
		`msg == "error: 'worker' in group"`,
		`quoted == 'msg contains "worker"'`,
		`'worker' in group`,
		`'worker' in labels`,
		`'worker' in ['worker', 'db']`,
		`'it\'s' in result.stdout`,
		`result.stdout contains "ready" && "error" in msg`,
		`msg.contains("worker") && 'ready' in result.stdout`,
		`"worker" in group && !("other" in group)`,
		`'ready' in result.stdout // msg contains "irrelevant"`,
	} {
		if ok, err := EvaluateCondition(expr, env); err != nil || !ok {
			t.Errorf("%s: %v %v", expr, ok, err)
		}
	}
}

func TestCELNestedFieldPrecedence(t *testing.T) {
	env := map[string]any{
		"result":            map[string]any{"data": map[string]any{"ready": true}, "data.ready": false},
		"result.data":       map[string]any{"ready": false},
		"result.data.ready": false,
		"legacy.value":      true,
	}
	for range 128 {
		if ok, err := EvaluateCondition("result.data.ready && legacy.value", env); err != nil || !ok {
			t.Fatalf("ambiguous condition: %v %v", ok, err)
		}
	}
}
