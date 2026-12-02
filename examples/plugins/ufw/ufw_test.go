package ufw_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type ufwHostStub struct {
	check       bool
	statusOut   string
	changeCalls []extension.CommandOptions
	queryCalls  []string
}

func (*ufwHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*ufwHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*ufwHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (*ufwHostStub) RequestHTTP(context.Context, string, json.RawMessage) (extension.HTTPOutcome, error) {
	return extension.HTTPOutcome{}, fmt.Errorf("unexpected HTTP request")
}

func (h *ufwHostStub) RunCommand(_ context.Context, permission, profile string) (extension.CommandOutcome, error) {
	h.queryCalls = append(h.queryCalls, profile)
	if profile == extension.UFWStatusProfile {
		return extension.CommandOutcome{Stdout: h.statusOut}, nil
	}
	return extension.CommandOutcome{}, fmt.Errorf("unexpected profile: %s", profile)
}

func (h *ufwHostStub) RunTypedCommand(_ context.Context, permission, profile string, options extension.CommandOptions) (extension.CommandOutcome, error) {
	if profile == extension.UFWAllowPortProfile {
		h.changeCalls = append(h.changeCalls, options)
		if h.check {
			return extension.CommandOutcome{Skipped: true}, nil
		}
		return extension.CommandOutcome{Stdout: "Rule added"}, nil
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
				extension.UFWStatusProfile,
				extension.UFWAllowPortProfile,
			},
			ResourceScopes: extension.ResourceScopes{
				FirewallPorts: []extension.CommandOptions{
					{Port: 8443, Protocol: "tcp"},
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *ufwHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestUFWRuleAlreadyPresentUnchanged(t *testing.T) {
	bundle := packageForTest(t)
	host := &ufwHostStub{
		check: false,
		statusOut: `Status: active

To                         Action      From
--                         ------      ----
8443/tcp                   ALLOW       Anywhere
22/tcp                     ALLOW       Anywhere`,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"port":     8443,
		"protocol": "tcp",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["action"] != "unchanged" {
		t.Fatalf("expected unchanged action, got: %#v", out.Data)
	}
	if len(host.changeCalls) != 0 {
		t.Fatalf("expected no change command call when rule already exists, got %d", len(host.changeCalls))
	}
}

func TestUFWRuleMissingApplied(t *testing.T) {
	bundle := packageForTest(t)
	host := &ufwHostStub{
		check: false,
		statusOut: `Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       Anywhere
8443/tcp                   ALLOW OUT   Anywhere
8443/tcp                   ALLOW       192.0.2.1
8443/tcp (v6)              ALLOW       Anywhere (v6)`,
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
	if len(host.changeCalls) != 1 {
		t.Fatalf("expected 1 change call, got %d", len(host.changeCalls))
	}
	call := host.changeCalls[0]
	if call.Port != 8443 || call.Protocol != "tcp" {
		t.Fatalf("unexpected change call options: %#v", call)
	}
}

func TestUFWRulePreviewMode(t *testing.T) {
	bundle := packageForTest(t)
	host := &ufwHostStub{
		check: true,
		statusOut: `Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       Anywhere`,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"port":     8443,
		"protocol": "tcp",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["action"] != "would_change" {
		t.Fatalf("expected would_change action, got: %#v", out.Data)
	}
	if len(host.changeCalls) != 1 {
		t.Fatalf("expected 1 change call attempted, got %d", len(host.changeCalls))
	}
}
