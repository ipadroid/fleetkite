package firewalld_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type firewalldHostStub struct {
	check       bool
	stateOutput string
	changeCalls []extension.CommandOptions
	queryCalls  []string
}

func (*firewalldHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*firewalldHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*firewalldHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (*firewalldHostStub) RequestHTTP(context.Context, string, json.RawMessage) (extension.HTTPOutcome, error) {
	return extension.HTTPOutcome{}, fmt.Errorf("unexpected HTTP request")
}

func (h *firewalldHostStub) RunCommand(_ context.Context, permission, profile string) (extension.CommandOutcome, error) {
	h.queryCalls = append(h.queryCalls, profile)
	if profile == extension.FirewalldStateProfile {
		return extension.CommandOutcome{Stdout: h.stateOutput}, nil
	}
	return extension.CommandOutcome{}, fmt.Errorf("unexpected profile: %s", profile)
}

func (h *firewalldHostStub) RunTypedCommand(_ context.Context, permission, profile string, options extension.CommandOptions) (extension.CommandOutcome, error) {
	if profile == extension.FirewalldAddPortProfile {
		h.changeCalls = append(h.changeCalls, options)
		if h.check {
			return extension.CommandOutcome{Skipped: true}, nil
		}
		return extension.CommandOutcome{Stdout: "success"}, nil
	}
	return extension.CommandOutcome{}, fmt.Errorf("unexpected typed command profile: %s", profile)
}

func packageForTest(t *testing.T) extension.Selected {
	t.Helper()
	bundle, err := extension.Read(extension.Directory("."))
	if err != nil {
		t.Fatal(err)
	}
	return extension.Selected{
		Bundle: bundle,
		Approval: extension.Approval{
			Grants: []string{extension.CommandQuery, extension.CommandChange},
			CommandProfiles: []string{
				extension.FirewalldStateProfile,
				extension.FirewalldAddPortProfile,
			},
			ResourceScopes: extension.ResourceScopes{
				FirewallPorts: []extension.CommandOptions{
					{Port: 8443, Protocol: "tcp"},
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *firewalldHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestFirewalldRunningAddPort(t *testing.T) {
	bundle := packageForTest(t)
	host := &firewalldHostStub{
		check:       false,
		stateOutput: "running\n",
	}

	out, err := execute(t, bundle, host, map[string]any{
		"port":     8443,
		"protocol": "tcp",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["action"] != "applied" {
		t.Fatalf("expected applied action, got: %#v", out.Data)
	}
	if out.Data["idempotencyVerified"] != false {
		t.Fatalf("expected idempotencyVerified false, got: %#v", out.Data)
	}
	if len(host.changeCalls) != 1 {
		t.Fatalf("expected 1 change call, got %d", len(host.changeCalls))
	}
	call := host.changeCalls[0]
	if call.Port != 8443 || call.Protocol != "tcp" {
		t.Fatalf("unexpected change options: %#v", call)
	}
}

func TestFirewalldNotRunningError(t *testing.T) {
	bundle := packageForTest(t)
	host := &firewalldHostStub{
		check:       false,
		stateOutput: "not running\n",
	}

	_, err := execute(t, bundle, host, map[string]any{
		"port":     8443,
		"protocol": "tcp",
	})
	if err == nil || !strings.Contains(err.Error(), "firewalld is not running") {
		t.Fatalf("expected firewalld is not running error, got: %v", err)
	}
	if len(host.changeCalls) != 0 {
		t.Fatalf("should not attempt to add port when firewalld is not running")
	}
}

func TestFirewalldPreviewMode(t *testing.T) {
	bundle := packageForTest(t)
	host := &firewalldHostStub{
		check:       true,
		stateOutput: "running",
	}

	out, err := execute(t, bundle, host, map[string]any{
		"port":     8443,
		"protocol": "tcp",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["action"] != "would_change" {
		t.Fatalf("expected would_change in preview mode, got: %#v", out.Data)
	}
	if len(host.changeCalls) != 1 {
		t.Fatalf("expected 1 change call attempted, got %d", len(host.changeCalls))
	}
}
