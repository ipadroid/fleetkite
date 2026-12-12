package extension

import (
	"context"
	"fmt"
	"time"
)

// MaxInvocationDuration bounds both the guest and the host-side SSH scope.
const MaxInvocationDuration = 60 * time.Second

// Execute dispatches a verified selection without defaulting unknown types to Goja.
func (s Selected) Execute(ctx context.Context, input Invocation, host HostAPI) (Output, error) {
	var runtime PluginRuntime
	switch s.Bundle.Manifest.Runtime.Type {
	case "goja":
		runtime = Goja{}
	case WasmRuntimeType:
		runtime = Wasm{}
	default:
		return Output{}, fmt.Errorf("unsupported plugin runtime %q", s.Bundle.Manifest.Runtime.Type)
	}
	return runtime.Execute(ctx, s, input, host)
}

// A guest can only start after all checks pass. The dispatcher and deadline
// belong to one invocation, even when the guest uses a shared compilation cache.
type guestInvocation struct {
	bundle   VerifiedBundle
	input    Invocation
	dispatch hostDispatcher
	host     HostAPI
}

func runInvocation(ctx context.Context, runtime string, selected Selected, input Invocation, host HostAPI, run func(context.Context, guestInvocation) (Output, error)) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	bundle := selected.Bundle
	if bundle.Manifest.Runtime.Type != runtime {
		return Output{}, fmt.Errorf("expected a %s plugin", runtime)
	}
	if err := validateApproval(bundle, selected.Approval); err != nil {
		return Output{}, err
	}
	if err := bundle.Validate(input.Args); err != nil {
		return Output{}, err
	}
	if host == nil && len(selected.Approval.Grants) > 0 {
		return Output{}, fmt.Errorf("plugin requires a host for approved capabilities")
	}
	dispatch, err := newHostDispatcher(selected, host)
	if err != nil {
		return Output{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, MaxInvocationDuration)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	output, err := run(ctx, guestInvocation{bundle: bundle, input: input, dispatch: dispatch, host: host})
	if ctx.Err() != nil {
		return Output{}, ctx.Err()
	}
	return output, err
}
