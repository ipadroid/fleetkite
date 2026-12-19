package extension

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

func TestInvocationValidationAndCancellation(t *testing.T) {
	selected := runtimeFixture(t, "module.exports = h => ({message:h.facts.osId});", FactsRead)
	host := &testHost{}
	if _, err := selected.Execute(t.Context(), Invocation{}, nil); err == nil {
		t.Fatal("missing host for facts.read")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, runtime := range []PluginRuntime{Goja{}, Wasm{}} {
		if _, err := runtime.Execute(ctx, selected, Invocation{}, host); !errors.Is(err, context.Canceled) {
			t.Fatalf("%T: %v", runtime, err)
		}
	}
	bad := selected
	bad.Bundle.Manifest.Runtime.Type = "unknown"
	if _, err := bad.Execute(t.Context(), Invocation{}, host); err == nil || host.facts != 0 {
		t.Fatalf("unexpected execution: %v calls=%d", err, host.facts)
	}
	result, err := selected.Execute(t.Context(), Invocation{}, host)
	if err != nil || result.Message != "rocky" || host.facts != 1 {
		t.Fatalf("fresh invocation: %+v %v calls=%d", result, err, host.facts)
	}
}

func TestInvocationDeadlineAndCleanup(t *testing.T) {
	selected := runtimeFixture(t, "module.exports = () => ({});")
	prepared, err := selected.Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		cancel  bool
		failure error
	}{
		{"success", false, nil}, {"error", false, errors.New("guest failed")}, {"late success", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var inner context.Context
			output, err := prepared.invoke(ctx, &testHost{}, func(ctx context.Context, guest guestInvocation) (Output, error) {
				inner = ctx
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > MaxInvocationDuration || guest.dispatch == nil {
					t.Fatal("guest started without bounded invocation")
				}
				if tc.cancel {
					cancel()
				}
				return Output{Message: "done"}, tc.failure
			})
			if inner == nil || !errors.Is(inner.Err(), context.Canceled) {
				t.Fatal("invocation context leaked")
			}
			if tc.cancel {
				if !errors.Is(err, context.Canceled) || output.Message != "" {
					t.Fatalf("late output: %+v %v", output, err)
				}
			} else if !errors.Is(err, tc.failure) || ctx.Err() != nil {
				t.Fatalf("outer scope or guest failure lost: %v %v", ctx.Err(), err)
			}
		})
	}
}

func TestGojaExceptionIsolation(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"export getter", `Object.defineProperty(module, "exports", {get() {throw new Error("bad export")}})`, "Cannot redefine property"},
		{"custom exception", `module.exports = () => {throw {toString(){throw new Error("cannot format")}}}`, "JavaScript"},
		{"string failure", `module.exports = () => { throw "string failure" }`, "string failure"},
		{"throwing getter", `module.exports = () => {throw {get message() {throw "oops"}}}`, "JavaScript"},
		{"ordinary failure", `module.exports = () => {throw new Error("business failure")}`, "business failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selected := runtimeFixture(t, tc.script)
			_, err := selected.Execute(t.Context(), Invocation{}, nil)
			var scriptErr *ScriptError
			if !errors.As(err, &scriptErr) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected script failure containing %q, got %v", tc.want, err)
			}
			var exception *goja.Exception
			if errors.As(err, &exception) {
				t.Fatal("error retained guest runtime")
			}
			good := runtimeFixture(t, `module.exports = () => ({message:"ok"})`)
			if out, err := good.Execute(t.Context(), Invocation{}, nil); err != nil || out.Message != "ok" {
				t.Fatalf("next invocation: %+v, %v", out, err)
			}
		})
	}
}

func TestGojaExceptionInspectionHasNoHostAccess(t *testing.T) {
	host := &testHost{}
	selected := runtimeFixture(t, `module.exports = h => {
  throw new Proxy({}, {getOwnPropertyDescriptor() {h.service.status("unit.service"); return undefined}})
 }`, ServiceStatusPermission)
	_, err := selected.Execute(t.Context(), Invocation{}, host)
	var scriptErr *ScriptError
	if !errors.As(err, &scriptErr) || host.services != 0 {
		t.Fatalf("host calls=%d err=%v", host.services, err)
	}
}

func TestGojaExceptionSnapshotBoundsAndOutput(t *testing.T) {
	for _, script := range []string{
		`module.exports = () => {throw "x".repeat(100000)}`,
		`module.exports = () => ({get data(){throw {toString(){throw "bad"}}}})`,
		`module.exports = () => {throw new Proxy({}, {getOwnPropertyDescriptor(){throw "bad"}})}`,
	} {
		_, err := runtimeFixture(t, script).Execute(t.Context(), Invocation{}, nil)
		var ex *goja.Exception
		if err == nil || errors.As(err, &ex) || len(err.Error()) > 5000 {
			t.Fatal("expected a bounded error detached from the guest")
		}
	}
}

// A caller may supply a json.Marshaler that returns a different value each time.
type changingArgument struct{ calls int }

func (a *changingArgument) MarshalJSON() ([]byte, error) {
	a.calls++
	if a.calls == 1 {
		return []byte(`"host_sleep_ok"`), nil
	}
	return []byte(`false`), nil
}

func TestGojaUsesValidatedArguments(t *testing.T) {
	selected := runtimeFixture(t, `module.exports = (h, args) => ({data:{action:args.action}})`)
	schema, err := compileSchema(map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{"action": map[string]any{"type": "string"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	selected.Bundle.schema = schema
	arg := &changingArgument{}
	out, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"action": arg}}, nil)
	if err != nil || out.Data["action"] != "host_sleep_ok" || arg.calls != 1 {
		t.Fatalf("argument encoded %d times, got %+v, %v", arg.calls, out, err)
	}
}

func TestMissingPluginSchema(t *testing.T) {
	selected := runtimeFixture(t, "module.exports = () => ({})", FactsRead)
	selected.Bundle.schema = nil
	host := &testHost{}
	if _, err := selected.Execute(t.Context(), Invocation{}, host); err == nil || host.facts != 0 {
		t.Fatalf("missing schema: err=%v facts=%d", err, host.facts)
	}
	if err := selected.Bundle.ValidateDraft(map[string]any{"value": "{{ var }}"}); err == nil {
		t.Fatal("draft accepted without a schema")
	}
}

func TestPreparedInvocationChecksApprovalAndCancellation(t *testing.T) {
	selected := runtimeFixture(t, "module.exports = h => ({message:h.facts.osId})", FactsRead)
	host := &testHost{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	prepared, err := selected.Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepared.Execute(ctx, host); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prepared invocation: %v", err)
	}
	selected.Approval.Grants = nil
	denied, err := selected.Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := denied.Execute(t.Context(), host); err == nil || host.facts != 0 {
		t.Fatalf("unapproved prepared invocation: %v facts=%d", err, host.facts)
	}
	if out, err := prepared.Execute(t.Context(), host); err != nil || out.Message != "rocky" || host.facts != 1 {
		t.Fatalf("prepared invocation: %+v %v facts=%d", out, err, host.facts)
	}
}
