package auditplan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func mustCompilePassWhen(t *testing.T, expression string) *Condition {
	t.Helper()
	condition, err := CompilePassWhen(expression)
	if err != nil {
		t.Fatalf("CompilePassWhen(%q) failed: %v", expression, err)
	}
	if condition == nil {
		t.Fatalf("CompilePassWhen(%q) returned nil condition", expression)
	}
	return condition
}

func assertSafeError(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	message := err.Error()
	for _, token := range forbidden {
		if token != "" && strings.Contains(message, token) {
			t.Errorf("error %q leaks forbidden text %q", message, token)
		}
	}
}

func TestPassWhenServiceStates(t *testing.T) {
	const expression = "result.exists && result.activeState == 'active'"
	condition := mustCompilePassWhen(t, expression)

	tests := []struct {
		name string
		data map[string]any
		want bool
	}{
		{
			name: "running",
			data: map[string]any{"exists": true, "activeState": "active"},
			want: true,
		},
		{
			name: "stopped",
			data: map[string]any{"exists": true, "activeState": "inactive"},
			want: false,
		},
		{
			name: "explicitly absent without activeState",
			data: map[string]any{"exists": false},
			want: false,
		},
		{
			name: "explicitly absent with activeState",
			data: map[string]any{"exists": false, "activeState": "active"},
			want: false,
		},
		{
			name: "short circuit skips malformed activeState",
			data: map[string]any{
				"exists":      false,
				"activeState": map[string]any{"secret": "TOP_SECRET_VALUE"},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := condition.Evaluate(context.Background(), tt.data)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("Evaluate() = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("present service with missing activeState fails", func(t *testing.T) {
		got, err := condition.Evaluate(context.Background(), map[string]any{"exists": true})
		if err == nil {
			t.Fatalf("Evaluate() = %v, want missing field error", got)
		}
		if got {
			t.Fatalf("Evaluate() = true with error %v, want false", err)
		}
		if !errors.Is(err, errConditionEvalFailed) {
			t.Fatalf("Evaluate() error = %v, want evaluation failure", err)
		}
		assertSafeError(t, err, "exists", "activeState", "result.exists")
	})
}

func TestPassWhenOrShortCircuit(t *testing.T) {
	condition := mustCompilePassWhen(t, "!result.exists || result.activeState == 'active'")
	tests := []struct {
		name string
		data map[string]any
		want bool
	}{
		{
			name: "absent service skips missing activeState",
			data: map[string]any{"exists": false},
			want: true,
		},
		{
			name: "absent service skips malformed activeState",
			data: map[string]any{"exists": false, "activeState": []any{"unexpected"}},
			want: true,
		},
		{
			name: "running",
			data: map[string]any{"exists": true, "activeState": "active"},
			want: true,
		},
		{
			name: "stopped",
			data: map[string]any{"exists": true, "activeState": "inactive"},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := condition.Evaluate(context.Background(), tt.data)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("Evaluate() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompilePassWhenStaticResultTypes(t *testing.T) {
	valid := []struct {
		expression string
		data       map[string]any
		want       bool
	}{
		{expression: "true", want: true},
		{expression: "false", want: false},
		{expression: "1 == 1", want: true},
		{expression: "result.exists", data: map[string]any{"exists": true}, want: true},
		{expression: "result.exists", data: map[string]any{"exists": false}, want: false},
	}
	for _, tt := range valid {
		condition := mustCompilePassWhen(t, tt.expression)
		got, err := condition.Evaluate(context.Background(), tt.data)
		if err != nil {
			t.Fatalf("Evaluate(%q) error = %v", tt.expression, err)
		}
		if got != tt.want {
			t.Fatalf("Evaluate(%q) = %v, want %v", tt.expression, got, tt.want)
		}
	}

	invalid := []string{
		"1 + 1",
		"'TOP_SECRET_VALUE'",
		"result",
		"[true]",
		"{\"secret_field\": true}",
		"string(1)",
		"b'true'",
	}
	for _, expression := range invalid {
		condition, err := CompilePassWhen(expression)
		if err == nil {
			t.Errorf("CompilePassWhen(%q) succeeded, want compile error", expression)
			continue
		}
		if condition != nil {
			t.Errorf("CompilePassWhen(%q) returned non-nil condition with error", expression)
		}
		if !errors.Is(err, errConditionResultType) {
			t.Errorf("CompilePassWhen(%q) error = %v, want result type error", expression, err)
		}
		assertSafeError(t, err, expression, "TOP_SECRET_VALUE", "secret_field")
	}
}

func TestPassWhenRuntimeRequiresRealBoolean(t *testing.T) {
	condition := mustCompilePassWhen(t, "result.flag")
	tests := []struct {
		name string
		data map[string]any
		want bool
	}{
		{name: "true", data: map[string]any{"flag": true}, want: true},
		{name: "false", data: map[string]any{"flag": false}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := condition.Evaluate(context.Background(), tt.data)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("Evaluate() = %v, want %v", got, tt.want)
			}
		})
	}

	nonBoolean := []struct {
		name string
		data map[string]any
	}{
		{name: "string true", data: map[string]any{"flag": "TOP_SECRET_VALUE"}},
		{name: "string false", data: map[string]any{"flag": "false"}},
		{name: "string number", data: map[string]any{"flag": "1"}},
		{name: "int one", data: map[string]any{"flag": int64(1)}},
		{name: "int zero", data: map[string]any{"flag": int64(0)}},
		{name: "float", data: map[string]any{"flag": float64(1)}},
		{name: "null", data: map[string]any{"flag": nil}},
		{name: "list", data: map[string]any{"flag": []any{true}}},
		{name: "map", data: map[string]any{"flag": map[string]any{"value": true}}},
		{name: "missing field", data: map[string]any{}},
		{name: "nil data", data: nil},
		{name: "unsupported struct", data: map[string]any{"flag": struct{ Secret string }{Secret: "TOP_SECRET_VALUE"}}},
		{name: "unsupported func", data: map[string]any{"flag": func() {}}},
	}
	for _, tt := range nonBoolean {
		t.Run(tt.name, func(t *testing.T) {
			got, err := condition.Evaluate(context.Background(), tt.data)
			if err == nil {
				t.Fatalf("Evaluate() = %v, want boolean type error", got)
			}
			if got {
				t.Fatalf("Evaluate() = true with error %v, want false", err)
			}
			assertSafeError(t, err, "flag", "TOP_SECRET_VALUE", "result.flag")
		})
	}
}

func TestPassWhenMissingFieldAndRuntimeErrorsAreSanitized(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		data       map[string]any
		forbidden  []string
	}{
		{
			name:       "missing field",
			expression: "result.exists && result.secret_field_name == 'TOP_SECRET_VALUE'",
			data:       map[string]any{"exists": true},
			forbidden:  []string{"secret_field_name", "TOP_SECRET_VALUE", "exists", "result.exists"},
		},
		{
			name:       "nested missing field",
			expression: "result.exists && result.nested.secret_key == 'TOP_SECRET_VALUE'",
			data:       map[string]any{"exists": true, "nested": map[string]any{}},
			forbidden:  []string{"nested", "secret_key", "TOP_SECRET_VALUE", "result.exists"},
		},
		{
			name:       "type mismatch",
			expression: "result.exists && result.secret_field_name + 1 > 0",
			data:       map[string]any{"exists": true, "secret_field_name": "TOP_SECRET_VALUE"},
			forbidden:  []string{"secret_field_name", "TOP_SECRET_VALUE", "result.exists"},
		},
		{
			name:       "missing index key",
			expression: "result.exists && result['bracket_secret'] == 'BRACKET_SECRET'",
			data:       map[string]any{"exists": true},
			forbidden:  []string{"bracket_secret", "BRACKET_SECRET", "exists", "result.exists"},
		},
		{
			name:       "index type mismatch",
			expression: "result.exists && result['bracket_secret'] + 1 > 0",
			data:       map[string]any{"exists": true, "bracket_secret": "BRACKET_SECRET"},
			forbidden:  []string{"bracket_secret", "BRACKET_SECRET", "result.exists"},
		},
		{
			name:       "unsupported data value",
			expression: "result.exists && result.secret_field_name == 'TOP_SECRET_VALUE'",
			data:       map[string]any{"exists": true, "secret_field_name": make(chan int)},
			forbidden:  []string{"secret_field_name", "TOP_SECRET_VALUE", "result.exists"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			condition := mustCompilePassWhen(t, tt.expression)
			got, err := condition.Evaluate(context.Background(), tt.data)
			if err == nil {
				t.Fatalf("Evaluate() = %v, want evaluation error", got)
			}
			if got {
				t.Fatalf("Evaluate() = true with error %v, want false", err)
			}
			if !errors.Is(err, errConditionEvalFailed) {
				t.Errorf("Evaluate() error = %v, want evaluation failure", err)
			}
			assertSafeError(t, err, tt.forbidden...)
		})
	}
}

func TestCompilePassWhenErrorsAreSanitized(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		forbidden  []string
	}{
		{
			name:       "unknown variable",
			expression: "secret_var == 'TOP_SECRET_VALUE'",
			forbidden:  []string{"secret_var", "TOP_SECRET_VALUE"},
		},
		{
			name:       "other variable after valid part",
			expression: "result.exists && secret_field == 1",
			forbidden:  []string{"secret_field", "result.exists"},
		},
		{
			name:       "template-like variable",
			expression: "template.secret_field == 'TOP_SECRET_VALUE'",
			forbidden:  []string{"template", "secret_field", "TOP_SECRET_VALUE"},
		},
		{
			name:       "syntax error",
			expression: "result.exists &&",
			forbidden:  []string{"result.exists"},
		},
		{
			name:       "multiline syntax error",
			expression: "result.exists &&\n secret_field == 'TOP_SECRET_VALUE'",
			forbidden:  []string{"result.exists", "secret_field", "TOP_SECRET_VALUE"},
		},
		{
			name:       "unknown function",
			expression: "unknown_func(result.secret_field)",
			forbidden:  []string{"unknown_func", "secret_field"},
		},
		{
			name:       "incomplete comparison",
			expression: "result.secret_field == ",
			forbidden:  []string{"result.secret_field"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			condition, err := CompilePassWhen(tt.expression)
			if err == nil {
				t.Fatal("CompilePassWhen() succeeded, want error")
			}
			if condition != nil {
				t.Fatal("CompilePassWhen() returned non-nil condition with error")
			}
			assertSafeError(t, err, append(tt.forbidden, tt.expression)...)
			if !strings.Contains(err.Error(), "line ") {
				t.Errorf("compiled error %q should include a safe line location", err)
			}
		})
	}
}

func TestCompilePassWhenRejectsBlankAndOversized(t *testing.T) {
	blank := []string{"", " ", "\t\n\r ", "\u00a0\u2003"}
	for _, expression := range blank {
		condition, err := CompilePassWhen(expression)
		if err == nil {
			t.Errorf("CompilePassWhen(%q) succeeded, want error", expression)
			continue
		}
		if condition != nil {
			t.Errorf("CompilePassWhen(%q) returned condition with error", expression)
		}
		if !errors.Is(err, errConditionEmpty) && !errors.Is(err, errConditionTooLong) {
			t.Errorf("CompilePassWhen(%q) error = %v, want blank rejection", expression, err)
		}
	}

	overlong := "true && " + strings.Repeat("true && ", maxConditionLength)
	condition, err := CompilePassWhen(overlong)
	if err == nil {
		t.Fatal("CompilePassWhen(overlong) succeeded, want error")
	}
	if condition != nil {
		t.Fatal("CompilePassWhen(overlong) returned non-nil condition with error")
	}
	if !errors.Is(err, errConditionTooLong) {
		t.Fatalf("CompilePassWhen(overlong) error = %v, want length error", err)
	}
	assertSafeError(t, err, "true &&")

	exact := "true" + strings.Repeat(" ", maxConditionLength-len("true"))
	boundary := mustCompilePassWhen(t, exact)
	got, err := boundary.Evaluate(context.Background(), nil)
	if err != nil || !got {
		t.Fatalf("boundary Evaluate() = %v, %v; want true, nil", got, err)
	}
	if _, err := CompilePassWhen(exact + " "); !errors.Is(err, errConditionTooLong) {
		t.Fatalf("one byte over boundary error = %v, want length error", err)
	}

	deep := strings.Repeat("(", 1000) + "true" + strings.Repeat(")", 1000)
	condition, err = CompilePassWhen(deep)
	if err == nil {
		t.Fatal("CompilePassWhen(deep) succeeded, want error")
	}
	if condition != nil {
		t.Fatal("CompilePassWhen(deep) returned non-nil condition with error")
	}
	assertSafeError(t, err, "((((")

	for _, expression := range []string{"true\x00", string([]byte{0xff, 0xfe, 't'})} {
		condition, err := CompilePassWhen(expression)
		if err == nil {
			t.Errorf("CompilePassWhen(%q) succeeded, want error", expression)
			continue
		}
		if condition != nil {
			t.Errorf("CompilePassWhen(%q) returned non-nil condition with error", expression)
		}
		assertSafeError(t, err, "true\x00")
	}
}

func TestPassWhenCostLimitAndShortCircuit(t *testing.T) {
	items := make([]any, 5000)
	for i := range items {
		items[i] = int64(i % 5)
	}

	condition := mustCompilePassWhen(t, "result.items.all(x, x >= 0)")
	got, err := condition.Evaluate(context.Background(), map[string]any{"items": items})
	if err == nil {
		t.Fatalf("Evaluate() = %v, want cost limit error", got)
	}
	if got {
		t.Fatalf("Evaluate() = true with error %v, want false", err)
	}
	if !errors.Is(err, errConditionCostExceeded) {
		t.Fatalf("Evaluate() error = %v, want cost limit error", err)
	}
	assertSafeError(t, err, "items", "result.items", "x >=")

	got, err = condition.Evaluate(context.Background(), map[string]any{"items": []any{int64(1), int64(2)}})
	if err != nil || !got {
		t.Fatalf("small Evaluate() = %v, %v; want true, nil", got, err)
	}

	shortCircuit := mustCompilePassWhen(t, "result.exists || result.items.all(x, x >= 0)")
	got, err = shortCircuit.Evaluate(context.Background(), map[string]any{"exists": true, "items": items})
	if err != nil || !got {
		t.Fatalf("short-circuit Evaluate() = %v, %v; want true, nil", got, err)
	}
	_, err = shortCircuit.Evaluate(context.Background(), map[string]any{"exists": false, "items": items})
	if !errors.Is(err, errConditionCostExceeded) {
		t.Fatalf("non-short-circuit Evaluate() error = %v, want cost limit error", err)
	}
}

type closedDoneContext struct {
	errCalls atomic.Int32
}

func (*closedDoneContext) Deadline() (time.Time, bool) {
	return time.Time{}, false
}

func (*closedDoneContext) Done() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

func (c *closedDoneContext) Err() error {
	if c.errCalls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func (*closedDoneContext) Value(any) any {
	return nil
}

func TestPassWhenContextCancellation(t *testing.T) {
	condition := mustCompilePassWhen(t, "result.exists && result.activeState == 'active'")
	data := map[string]any{"exists": true, "activeState": "active"}

	t.Run("pre-canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := condition.Evaluate(ctx, data)
		if got {
			t.Fatal("Evaluate() = true with canceled context")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Evaluate() error = %v, want context.Canceled", err)
		}
		assertSafeError(t, err, "result.exists", "activeState")
	})

	t.Run("deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		got, err := condition.Evaluate(ctx, data)
		if got {
			t.Fatal("Evaluate() = true with expired context")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Evaluate() error = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("nil context", func(t *testing.T) {
		got, err := condition.Evaluate(nil, data)
		if got || err == nil {
			t.Fatalf("Evaluate(nil) = %v, %v; want false and error", got, err)
		}
		if !errors.Is(err, errConditionContextNeeded) {
			t.Fatalf("Evaluate(nil) error = %v, want context requirement error", err)
		}
		assertSafeError(t, err, "result.exists", "activeState")
	})

	t.Run("interrupted during comprehension", func(t *testing.T) {
		loopCondition := mustCompilePassWhen(t, "result.items.exists(x, x > 0)")
		ctx := &closedDoneContext{}
		got, err := loopCondition.Evaluate(ctx, map[string]any{"items": []any{int64(1)}})
		if got {
			t.Fatal("Evaluate() = true with interrupted context")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Evaluate() error = %v, want context.Canceled", err)
		}
		if ctx.errCalls.Load() < 2 {
			t.Fatalf("context Err() called %d times, want interrupt observed during evaluation", ctx.errCalls.Load())
		}
		assertSafeError(t, err, "items", "result.items")
	})

	t.Run("zero condition", func(t *testing.T) {
		var zero *Condition
		got, err := zero.Evaluate(context.Background(), data)
		if got || !errors.Is(err, errConditionNotReady) {
			t.Fatalf("zero Evaluate() = %v, %v; want false and not-ready error", got, err)
		}
	})
}

func TestPassWhenConcurrentEvaluationAndCompilation(t *testing.T) {
	const (
		expression = "result.exists && result.activeState == 'active'"
		workers    = 16
		iterations = 30
	)
	condition := mustCompilePassWhen(t, expression)
	start := make(chan struct{})
	errCh := make(chan error, workers*2)
	var wg sync.WaitGroup

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			local := condition
			if worker%2 == 0 {
				var err error
				local, err = CompilePassWhen(expression)
				if err != nil {
					errCh <- fmt.Errorf("worker %d compile: %w", worker, err)
					return
				}
			}
			for i := 0; i < iterations; i++ {
				switch (worker + i) % 4 {
				case 0:
					got, err := local.Evaluate(context.Background(), map[string]any{"exists": true, "activeState": "active"})
					if err != nil || !got {
						errCh <- fmt.Errorf("worker %d running: got %v, %v", worker, got, err)
						return
					}
				case 1:
					got, err := local.Evaluate(context.Background(), map[string]any{"exists": true, "activeState": "inactive"})
					if err != nil || got {
						errCh <- fmt.Errorf("worker %d stopped: got %v, %v", worker, got, err)
						return
					}
				case 2:
					got, err := local.Evaluate(context.Background(), map[string]any{"exists": false})
					if err != nil || got {
						errCh <- fmt.Errorf("worker %d absent: got %v, %v", worker, got, err)
						return
					}
				case 3:
					got, err := local.Evaluate(context.Background(), map[string]any{"exists": true})
					if err == nil || got {
						errCh <- fmt.Errorf("worker %d missing activeState: got %v, %v", worker, got, err)
						return
					}
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestPassWhenRejectsTemplateInsideCELString(t *testing.T) {
	expr := "result.activeState == '{{ expected_state }}'"
	c, err := CompilePassWhen(expr)
	if c != nil || err == nil {
		t.Fatal("quoted template must not silently evaluate as a literal")
	}
	assertSafeError(t, err, "expected_state", "activeState")
}
