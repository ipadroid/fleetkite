package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestDebugArgsValidationRejectsInvalidInputs(t *testing.T) {
	p := &DebugPlugin{}
	vs := plugin.NewVariableStore()
	vs.Set("visible_var", "visible_value")
	vs.Set("password", "super-secret-sentinel")
	ctxWithVars := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)
	emptyCtx := context.Background()

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{name: "msg explicit nil", args: map[string]any{"msg": nil}, wantField: "msg"},
		{name: "msg bool", args: map[string]any{"msg": true}, wantField: "msg", forbidden: "true"},
		{name: "msg int", args: map[string]any{"msg": 12345}, wantField: "msg", forbidden: "12345"},
		{name: "msg slice", args: map[string]any{"msg": []string{"secret-msg"}}, wantField: "msg", forbidden: "secret-msg"},
		{name: "msg map", args: map[string]any{"msg": map[string]any{"k": "secret-map"}}, wantField: "msg", forbidden: "secret-map"},
		{name: "var explicit nil", args: map[string]any{"var": nil}, wantField: "var"},
		{name: "var bool", args: map[string]any{"var": false}, wantField: "var", forbidden: "false"},
		{name: "var int", args: map[string]any{"var": 67890}, wantField: "var", forbidden: "67890"},
		{name: "var slice", args: map[string]any{"var": []any{"secret-var"}}, wantField: "var", forbidden: "secret-var"},
		{name: "var map", args: map[string]any{"var": map[string]any{"k": "secret-vmap"}}, wantField: "var", forbidden: "secret-vmap"},
		{name: "verbosity explicit nil", args: map[string]any{"verbosity": nil}, wantField: "verbosity"},
		{name: "verbosity bool", args: map[string]any{"verbosity": true}, wantField: "verbosity", forbidden: "true"},
		{name: "verbosity negative int", args: map[string]any{"verbosity": -1}, wantField: "verbosity", forbidden: "-1"},
		{name: "verbosity negative string", args: map[string]any{"verbosity": "-2"}, wantField: "verbosity", forbidden: "-2"},
		{name: "verbosity float fraction", args: map[string]any{"verbosity": 1.5}, wantField: "verbosity", forbidden: "1.5"},
		{name: "verbosity positive inf", args: map[string]any{"verbosity": math.Inf(1)}, wantField: "verbosity", forbidden: "Inf"},
		{name: "verbosity nan", args: map[string]any{"verbosity": math.NaN()}, wantField: "verbosity", forbidden: "NaN"},
		{name: "verbosity text", args: map[string]any{"verbosity": "secret-verb"}, wantField: "verbosity", forbidden: "secret-verb"},
		{name: "verbosity empty string", args: map[string]any{"verbosity": ""}, wantField: "verbosity"},
		{name: "verbosity whitespace", args: map[string]any{"verbosity": " 1 "}, wantField: "verbosity", forbidden: " 1 "},
		{name: "verbosity plus sign", args: map[string]any{"verbosity": "+1"}, wantField: "verbosity", forbidden: "+1"},
		{name: "verbosity uint64 overflow string", args: map[string]any{"verbosity": "18446744073709551616"}, wantField: "verbosity", forbidden: "18446744073709551616"},
		{name: "verbosity slice", args: map[string]any{"verbosity": []any{"secret-vs"}}, wantField: "verbosity", forbidden: "secret-vs"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertDebugArgError(t, "Validate", p.Validate(tc.args), tc.wantField, tc.forbidden)
			assertDebugArgError(t, "ValidateRendered", p.ValidateRendered(tc.args), tc.wantField, tc.forbidden)

			// 无 VariableStore 时也必须先于上下文读取报错。
			emptyRes, emptyErr := p.Execute(emptyCtx, nil, tc.args)
			assertDebugArgError(t, "Execute(no vars)", emptyErr, tc.wantField, tc.forbidden)
			if emptyRes.Status != plugin.StatusFailed || emptyRes.Data != nil {
				t.Fatalf("Execute(no vars) unexpected result: %#v", emptyRes)
			}

			// 有变量时绝不能退回全量输出。
			res, err := p.Execute(ctxWithVars, nil, tc.args)
			assertDebugArgError(t, "Execute(with vars)", err, tc.wantField, tc.forbidden)
			if res.Status != plugin.StatusFailed || res.Data != nil {
				t.Fatalf("Execute(with vars) should fail without data, got: %#v", res)
			}
			rendered := fmt.Sprint(res)
			if strings.Contains(rendered, "visible_var") || strings.Contains(rendered, "visible_value") || strings.Contains(rendered, "super-secret-sentinel") {
				t.Fatalf("Execute(with vars) leaked variables on invalid args: %s", rendered)
			}
		})
	}
}

func TestDebugVerbosityTemplateLifecycle(t *testing.T) {
	p := &DebugPlugin{}
	tpl := "{{.secret_level}}"
	args := map[string]any{"verbosity": tpl}

	if err := p.Validate(args); err != nil {
		t.Fatalf("Validate should allow templated verbosity, got: %v", err)
	}
	assertDebugArgError(t, "ValidateRendered", p.ValidateRendered(args), "verbosity", tpl)

	vs := plugin.NewVariableStore()
	vs.Set("visible_var", "visible_value")
	ctx := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)
	res, err := p.Execute(ctx, nil, args)
	assertDebugArgError(t, "Execute", err, "verbosity", tpl)
	if res.Status != plugin.StatusFailed || res.Data != nil || strings.Contains(res.Msg, "visible_var") {
		t.Fatalf("Execute should reject unresolved template without dumping vars, got: %#v", res)
	}
}

func TestDebugArgsValidSemanticsAndMasking(t *testing.T) {
	p := &DebugPlugin{}
	vs := plugin.NewVariableStore()
	vs.Set("target", "web-01")
	vs.Set("api_token", "top-secret-token")
	ctx := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)

	// 合法空参数全量输出必须保持脱敏。
	for _, args := range []map[string]any{{}, {"msg": "", "var": "", "verbosity": "0"}} {
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(%v) unexpected error: %v", args, err)
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Fatalf("ValidateRendered(%v) unexpected error: %v", args, err)
		}
		res, err := p.Execute(ctx, nil, args)
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("Execute(%v) failed: res=%#v err=%v", args, res, err)
		}
		if !strings.Contains(res.Msg, "web-01") {
			t.Fatalf("Execute(%v) lost non-sensitive var: %q", args, res.Msg)
		}
		if strings.Contains(fmt.Sprint(res), "top-secret-token") {
			t.Fatalf("Execute(%v) leaked secret token: %v", args, res)
		}
	}

	// 保留 var 优先于 msg 的现有行为。
	both := map[string]any{"var": "target", "msg": "fallback {{.target}}"}
	res, err := p.Execute(ctx, nil, both)
	if err != nil || res.Status != plugin.StatusOk || res.Msg != "target: web-01" {
		t.Fatalf("expected var precedence, got res=%#v err=%v", res, err)
	}

	// verbosity 合法标量与边界值。
	for _, v := range []any{1, "2", json.Number("3"), float64(4), uint64(math.MaxUint64)} {
		args := map[string]any{"msg": "hidden", "verbosity": v}
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(verbosity=%#v) unexpected error: %v", v, err)
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Fatalf("ValidateRendered(verbosity=%#v) unexpected error: %v", v, err)
		}
		res, err := p.Execute(ctx, nil, args)
		if err != nil || res.Status != plugin.StatusOk || res.Msg != "Skipped due to verbosity" {
			t.Fatalf("Execute(verbosity=%#v) unexpected result: res=%#v err=%v", v, res, err)
		}
	}
}

func TestFailArgsValidationRejectsInvalidInputs(t *testing.T) {
	p := &FailPlugin{}
	vs := plugin.NewVariableStore()
	vs.Set("flag", "false")
	ctxWithVars := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)
	emptyCtx := context.Background()

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{name: "msg explicit nil", args: map[string]any{"msg": nil}, wantField: "msg"},
		{name: "msg bool", args: map[string]any{"msg": true}, wantField: "msg", forbidden: "true"},
		{name: "msg int", args: map[string]any{"msg": 54321}, wantField: "msg", forbidden: "54321"},
		{name: "msg slice", args: map[string]any{"msg": []string{"secret-fail-msg"}}, wantField: "msg", forbidden: "secret-fail-msg"},
		{name: "msg map", args: map[string]any{"msg": map[string]any{"k": "secret-fail-map"}}, wantField: "msg", forbidden: "secret-fail-map"},
		{name: "when explicit nil", args: map[string]any{"when": nil}, wantField: "when"},
		{name: "when bool false", args: map[string]any{"when": false}, wantField: "when", forbidden: "false"},
		{name: "when bool true", args: map[string]any{"when": true}, wantField: "when", forbidden: "true"},
		{name: "when int", args: map[string]any{"when": 98765}, wantField: "when", forbidden: "98765"},
		{name: "when slice", args: map[string]any{"when": []any{"secret-when"}}, wantField: "when", forbidden: "secret-when"},
		{name: "when map", args: map[string]any{"when": map[string]any{"k": "secret-when-map"}}, wantField: "when", forbidden: "secret-when-map"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertDebugArgError(t, "Validate", p.Validate(tc.args), tc.wantField, tc.forbidden)
			assertDebugArgError(t, "ValidateRendered", p.ValidateRendered(tc.args), tc.wantField, tc.forbidden)

			for label, ctx := range map[string]context.Context{"no vars": emptyCtx, "with vars": ctxWithVars} {
				res, err := p.Execute(ctx, nil, tc.args)
				assertDebugArgError(t, "Execute("+label+")", err, tc.wantField, tc.forbidden)
				if res.Status != plugin.StatusFailed || res.Data != nil {
					t.Fatalf("Execute(%s) unexpected result: %#v", label, res)
				}
				if res.Msg != err.Error() {
					t.Fatalf("Execute(%s) msg=%q want %q", label, res.Msg, err.Error())
				}
			}
		})
	}
}

func TestFailArgsValidStringWhenSemantics(t *testing.T) {
	p := &FailPlugin{}
	vs := plugin.NewVariableStore()
	vs.Set("cond_false", "false")
	vs.Set("cond_true", "true")
	ctx := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)

	// 字符串 "false" 及渲染后为 "false" 的模板均不触发失败。
	for _, when := range []string{"false", "{{.cond_false}}"} {
		args := map[string]any{"msg": "should skip", "when": when}
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(%v) unexpected error: %v", args, err)
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Fatalf("ValidateRendered(%v) unexpected error: %v", args, err)
		}
		res, err := p.Execute(ctx, nil, args)
		if err != nil || res.Status != plugin.StatusOk || res.Msg != "Condition not met, not failing" {
			t.Fatalf("Execute(%v) expected ok skip, got res=%#v err=%v", args, res, err)
		}
	}

	// 非 "false" 字符串继续触发失败。
	for _, when := range []string{"", "true", "{{.cond_true}}", "nonempty"} {
		args := map[string]any{"when": when}
		res, err := p.Execute(ctx, nil, args)
		if err == nil || res.Status != plugin.StatusFailed || res.Msg != "Failed as requested" {
			t.Fatalf("Execute(%v) expected default failure, got res=%#v err=%v", args, res, err)
		}
	}
}

func assertDebugArgError(t *testing.T, phase string, err error, wantField, forbidden string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s expected error mentioning %q, got nil", phase, wantField)
	}
	if !strings.Contains(err.Error(), wantField) {
		t.Fatalf("%s error=%q should mention field %q", phase, err.Error(), wantField)
	}
	if forbidden != "" && strings.Contains(err.Error(), forbidden) {
		t.Fatalf("%s error=%q leaked forbidden value %q", phase, err.Error(), forbidden)
	}
}
