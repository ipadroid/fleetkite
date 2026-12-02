package tlscheck_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type tlsHostStub struct {
	check    bool
	outcomes map[string]extension.ProbeOutcome
	calls    []string
}

func (*tlsHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*tlsHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*tlsHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (h *tlsHostStub) ProbeNetwork(_ context.Context, alias string) (extension.ProbeOutcome, error) {
	h.calls = append(h.calls, alias)
	if outcome, ok := h.outcomes[alias]; ok {
		return outcome, nil
	}
	return extension.ProbeOutcome{}, fmt.Errorf("probe endpoint %q not approved", alias)
}

func (*tlsHostStub) ReadFile(context.Context, string, extension.FileRequest) (extension.FileStatus, error) {
	return extension.FileStatus{}, fmt.Errorf("unexpected file read")
}

func (*tlsHostStub) ManageFile(context.Context, string, extension.FileRequest) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected file manage")
}

func (*tlsHostStub) EnsureService(context.Context, extension.ServiceRequest) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected service ensure")
}

func (*tlsHostStub) QueryPackage(context.Context, string) (extension.PackageStatus, error) {
	return extension.PackageStatus{}, fmt.Errorf("unexpected pkg query")
}

func (*tlsHostStub) EnsurePackage(context.Context, string) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected pkg ensure")
}

func (*tlsHostStub) FetchArtifact(context.Context, string) (extension.ArtifactOutcome, error) {
	return extension.ArtifactOutcome{}, fmt.Errorf("unexpected artifact fetch")
}

func (*tlsHostStub) ExtractArtifact(context.Context, extension.ExtractRequest) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected archive extract")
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
			Grants: []string{extension.NetProbe},
			ResourceScopes: extension.ResourceScopes{
				ProbeEndpoints: map[string]extension.ProbeEndpoint{
					"cert": {Host: "api.example.test", Port: 443, Location: "target", TLS: true},
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *tlsHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestTLSCheckValidCertificate(t *testing.T) {
	bundle := packageForTest(t)
	future := time.Now().Add(45 * 24 * time.Hour).UTC().Format(time.RFC3339)
	host := &tlsHostStub{
		check: false,
		outcomes: map[string]extension.ProbeOutcome{
			"cert": {
				Reachable: true,
				Verified:  true,
				NotAfter:  future,
				Issuer:    "Let's Encrypt",
				SAN:       []string{"api.example.test"},
			},
		},
	}

	out, err := execute(t, bundle, host, map[string]any{"endpoint": "cert", "warnDays": 30})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out.Message, "Certificate expires in") {
		t.Fatalf("unexpected message: %s", out.Message)
	}
	days := out.Data["days"].(float64)
	if days < 44 || days > 46 {
		t.Fatalf("unexpected days: %v", days)
	}
	if out.Data["expired"] != false || out.Data["expiringSoon"] != false {
		t.Fatalf("expected healthy certificate, got: %#v", out.Data)
	}
}

func TestTLSCheckExpiringSoonFailOnExpiring(t *testing.T) {
	bundle := packageForTest(t)
	soon := time.Now().Add(10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	host := &tlsHostStub{
		check: true, // 预演模式也应正常执行只读探针
		outcomes: map[string]extension.ProbeOutcome{
			"cert": {
				Reachable: true,
				Verified:  true,
				NotAfter:  soon,
				Issuer:    "Internal CA",
				SAN:       []string{"api.example.test"},
			},
		},
	}

	// 当 failOnExpiring 为 false 时应通过并提示 expiring soon
	out, err := execute(t, bundle, host, map[string]any{"endpoint": "cert", "warnDays": 15, "failOnExpiring": false})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["expiringSoon"] != true {
		t.Fatalf("expected expiringSoon true, got: %#v", out.Data)
	}

	// 当 failOnExpiring 为 true 时应抛出错误
	_, err = execute(t, bundle, host, map[string]any{"endpoint": "cert", "warnDays": 15, "failOnExpiring": true})
	if err == nil || !strings.Contains(err.Error(), "below threshold of 15 days") {
		t.Fatalf("expected expiration failure, got: %v", err)
	}
}

func TestTLSCheckUnreachable(t *testing.T) {
	bundle := packageForTest(t)
	host := &tlsHostStub{
		outcomes: map[string]extension.ProbeOutcome{
			"cert": {Reachable: false},
		},
	}

	_, err := execute(t, bundle, host, map[string]any{"endpoint": "cert"})
	if err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("expected unreachable error, got: %v", err)
	}
}
