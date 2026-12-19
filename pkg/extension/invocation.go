package extension

import (
	"context"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

// MaxInvocationDuration bounds both the guest and the host-side SSH scope.
const MaxInvocationDuration = 60 * time.Second

type guestRunner func(context.Context, guestInvocation) (Output, error)

// PreparedInvocation binds a validated argument snapshot to its plugin.
// The runtime checks approval and creates fresh guest state on each Execute.
type PreparedInvocation struct {
	selected Selected
	input    protocol.RunParams
}

// Prepare validates the input before the executor borrows a connection.
func (s Selected) Prepare(input Invocation) (PreparedInvocation, error) {
	args, err := s.Bundle.validatedArgs(input.Args)
	if err != nil {
		return PreparedInvocation{}, err
	}
	return PreparedInvocation{
		selected: s,
		input:    protocol.RunParams{Args: args, Mode: protocol.Mode{Check: input.Check, Diff: input.Diff}},
	}, nil
}

func (s Selected) authorizedGuest(ctx context.Context) (guestRunner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var run guestRunner
	switch s.Bundle.Manifest.Runtime.Type {
	case "goja":
		run = isolatedGoja
	case WasmRuntimeType:
		run = runWasm
	default:
		return nil, fmt.Errorf("unsupported plugin runtime %q", s.Bundle.Manifest.Runtime.Type)
	}
	if err := validateApproval(s.Bundle, s.Approval); err != nil {
		return nil, err
	}
	return run, nil
}

// Execute checks approval before calling any argument marshalers.
func (s Selected) Execute(ctx context.Context, input Invocation, host HostAPI) (Output, error) {
	run, err := s.authorizedGuest(ctx)
	if err != nil {
		return Output{}, err
	}
	prepared, err := s.Prepare(input)
	if err != nil {
		return Output{}, err
	}
	return prepared.invoke(ctx, host, run)
}

// Execute uses the validated arguments without consulting the caller's map.
func (p PreparedInvocation) Execute(ctx context.Context, host HostAPI) (Output, error) {
	run, err := p.selected.authorizedGuest(ctx)
	if err != nil {
		return Output{}, err
	}
	return p.invoke(ctx, host, run)
}

func executeRuntime(ctx context.Context, runtime string, selected Selected, input Invocation, host HostAPI) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if selected.Bundle.Manifest.Runtime.Type != runtime {
		return Output{}, fmt.Errorf("expected a %s plugin", runtime)
	}
	return selected.Execute(ctx, input, host)
}

// A guest can only start after all checks pass. The dispatcher and deadline
// belong to one invocation, even when the guest uses a shared compilation cache.
type guestInvocation struct {
	bundle   VerifiedBundle
	input    protocol.RunParams
	dispatch hostDispatcher
	host     HostAPI
}

func (p PreparedInvocation) invoke(ctx context.Context, host HostAPI, run guestRunner) (Output, error) {
	selected := p.selected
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
	output, err := run(ctx, guestInvocation{bundle: selected.Bundle, input: p.input, dispatch: dispatch, host: host})
	if ctx.Err() != nil {
		return Output{}, ctx.Err()
	}
	return output, err
}
