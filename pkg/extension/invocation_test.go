package extension

import (
	"context"
	"errors"
	"testing"
	"time"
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
			output, err := runInvocation(ctx, "goja", selected, Invocation{}, &testHost{}, func(ctx context.Context, guest guestInvocation) (Output, error) {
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
