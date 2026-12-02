package cloudflaredns_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type cfHostStub struct {
	check       bool
	calls       []cfRequest
	currentAddr string
	currentType string
	queryStatus int
	patchStatus int
	patchFailed bool
	apiSuccess  bool
}

type cfRequest struct {
	alias   string
	body    map[string]any
	options extension.HTTPRequestOptions
}

func (*cfHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*cfHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*cfHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (*cfHostStub) RunCommand(context.Context, string, string) (extension.CommandOutcome, error) {
	return extension.CommandOutcome{}, fmt.Errorf("unexpected command call")
}

func (h *cfHostStub) RequestHTTP(_ context.Context, _ string, _ json.RawMessage) (extension.HTTPOutcome, error) {
	return extension.HTTPOutcome{}, fmt.Errorf("unexpected unscoped HTTP call")
}

func (h *cfHostStub) RequestScopedHTTP(_ context.Context, alias string, body json.RawMessage, options extension.HTTPRequestOptions) (extension.HTTPOutcome, error) {
	var parsed map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &parsed)
	}
	h.calls = append(h.calls, cfRequest{alias: alias, body: parsed, options: options})

	if alias == "lookup" {
		status := h.queryStatus
		if status == 0 {
			status = 200
		}
		if status != 200 {
			return extension.HTTPOutcome{StatusCode: status, Content: `{"success":false,"errors":[{"message":"bad request"}]}`}, nil
		}
		success := h.apiSuccess
		t := h.currentType
		if t == "" {
			t = "A"
		}
		resp := map[string]any{
			"success": success,
			"result": map[string]any{
				"id":      options.PathSegment,
				"name":    "test.example.com",
				"type":    t,
				"content": h.currentAddr,
				"proxied": false,
			},
		}
		raw, _ := json.Marshal(resp)
		return extension.HTTPOutcome{StatusCode: 200, Content: string(raw)}, nil
	}

	if alias == "update" {
		if h.check {
			return extension.HTTPOutcome{Skipped: true}, nil
		}
		status := h.patchStatus
		if status == 0 {
			status = 200
		}
		if h.patchFailed {
			return extension.HTTPOutcome{StatusCode: status, Content: `{"success":false}`}, nil
		}
		return extension.HTTPOutcome{StatusCode: status, Content: `{"success":true,"result":{}}`}, nil
	}

	return extension.HTTPOutcome{}, fmt.Errorf("unknown endpoint %q", alias)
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
			Grants: []string{extension.HTTPRequest},
			HTTPEndpoints: map[string]extension.HTTPEndpoint{
				"lookup": {
					Method:             "GET",
					URL:                "https://api.cloudflare.com/client/v4/zones/EXAMPLE/dns_records",
					AllowAuthorization: true,
					AppendPathSegment:  true,
				},
				"update": {
					Method:             "PATCH",
					URL:                "https://api.cloudflare.com/client/v4/zones/EXAMPLE/dns_records",
					AllowAuthorization: true,
					AppendPathSegment:  true,
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *cfHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestCloudflareDNSIdempotentUnchanged(t *testing.T) {
	bundle := packageForTest(t)
	host := &cfHostStub{
		check:       false,
		currentAddr: "192.0.2.1",
		currentType: "A",
		apiSuccess:  true,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"token":    "test-secret-token",
		"recordID": "023e105f4ecef8ad9ca31a8372d0c353",
		"address":  "192.0.2.1",
		"type":     "A",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["action"] != "unchanged" {
		t.Fatalf("expected unchanged action, got: %#v", out.Data)
	}
	if len(host.calls) != 1 {
		t.Fatalf("idempotent check should only issue 1 GET query, got %d calls", len(host.calls))
	}
	if host.calls[0].alias != "lookup" {
		t.Fatalf("expected call to lookup, got: %s", host.calls[0].alias)
	}
	if host.calls[0].options.Authorization != "Bearer test-secret-token" {
		t.Fatalf("wrong authorization header: %s", host.calls[0].options.Authorization)
	}
}

func TestCloudflareDNSUpdateAndCheckMode(t *testing.T) {
	bundle := packageForTest(t)

	// 1. 测试 --check 预演模式
	hostCheck := &cfHostStub{
		check:       true,
		currentAddr: "192.0.2.1",
		currentType: "A",
		apiSuccess:  true,
	}
	outCheck, err := execute(t, bundle, hostCheck, map[string]any{
		"token":    "test-secret-token",
		"recordID": "023e105f4ecef8ad9ca31a8372d0c353",
		"address":  "192.0.2.200",
		"type":     "A",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outCheck.Data["action"] != "would_change" {
		t.Fatalf("expected would_change in check mode, got: %#v", outCheck.Data)
	}
	if len(hostCheck.calls) != 2 {
		t.Fatalf("expected 2 calls (GET + skipped PATCH), got %d", len(hostCheck.calls))
	}

	// 2. 测试真实执行更新
	hostLive := &cfHostStub{
		check:       false,
		currentAddr: "192.0.2.1",
		currentType: "A",
		apiSuccess:  true,
	}
	outLive, err := execute(t, bundle, hostLive, map[string]any{
		"token":    "test-secret-token",
		"recordID": "023e105f4ecef8ad9ca31a8372d0c353",
		"address":  "192.0.2.200",
		"type":     "A",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outLive.Data["action"] != "updated" {
		t.Fatalf("expected updated in live mode, got: %#v", outLive.Data)
	}
	if hostLive.calls[1].alias != "update" {
		t.Fatalf("expected second call to update, got: %s", hostLive.calls[1].alias)
	}
	if hostLive.calls[1].body["content"] != "192.0.2.200" {
		t.Fatalf("expected PATCH content 192.0.2.200, got: %v", hostLive.calls[1].body["content"])
	}
}

func TestCloudflareDNSQueryFailure(t *testing.T) {
	bundle := packageForTest(t)
	host := &cfHostStub{
		queryStatus: 403,
	}

	_, err := execute(t, bundle, host, map[string]any{
		"token":    "test-secret-token",
		"recordID": "023e105f4ecef8ad9ca31a8372d0c353",
		"address":  "192.0.2.200",
	})
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("expected HTTP 403 failure error, got: %v", err)
	}
}

func TestCloudflareDNSUpdateRequiresAPISuccess(t *testing.T) {
	bundle := packageForTest(t)
	host := &cfHostStub{currentAddr: "192.0.2.1", apiSuccess: true, patchFailed: true}
	_, err := execute(t, bundle, host, map[string]any{
		"token": "test-secret-token", "recordID": "023e105f4ecef8ad9ca31a8372d0c353", "address": "192.0.2.200",
	})
	if err == nil || !strings.Contains(err.Error(), "update did not return a successful record") {
		t.Fatalf("expected Cloudflare API error, got %v", err)
	}
}
