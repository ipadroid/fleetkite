package feishuwebhook_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type httpHostStub struct {
	check     bool
	calls     []recordedRequest
	responder func(alias string, body json.RawMessage) (extension.HTTPOutcome, error)
}

type recordedRequest struct {
	alias string
	body  map[string]any
}

func (*httpHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*httpHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*httpHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (h *httpHostStub) RunCommand(context.Context, string, string) (extension.CommandOutcome, error) {
	return extension.CommandOutcome{}, fmt.Errorf("unexpected command call")
}

func (h *httpHostStub) RequestHTTP(_ context.Context, alias string, body json.RawMessage) (extension.HTTPOutcome, error) {
	var parsed map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &parsed)
	}
	h.calls = append(h.calls, recordedRequest{alias: alias, body: parsed})

	if h.check {
		return extension.HTTPOutcome{Skipped: true}, nil
	}
	if h.responder != nil {
		return h.responder(alias, body)
	}
	return extension.HTTPOutcome{StatusCode: 200, Content: `{"code":0,"msg":"success"}`}, nil
}

func (h *httpHostStub) RequestScopedHTTP(_ context.Context, alias string, body json.RawMessage, _ extension.HTTPRequestOptions) (extension.HTTPOutcome, error) {
	return h.RequestHTTP(context.Background(), alias, body)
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
				"feishu": {
					Method: "POST",
					URL:    "https://open.feishu.cn/open-apis/bot/v2/hook/example",
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *httpHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestFeishuWebhookPlainNotification(t *testing.T) {
	bundle := packageForTest(t)
	host := &httpHostStub{check: false}

	out, err := execute(t, bundle, host, map[string]any{
		"endpoint": "feishu",
		"text":     "Hello FleetKite",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["delivery"] != "sent" || out.Data["signed"] != false {
		t.Fatalf("unexpected data: %#v", out.Data)
	}
	if len(host.calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(host.calls))
	}
	call := host.calls[0]
	if call.body["msg_type"] != "text" {
		t.Fatalf("expected msg_type text, got: %v", call.body["msg_type"])
	}
	content := call.body["content"].(map[string]any)
	if content["text"] != "Hello FleetKite" {
		t.Fatalf("expected content.text 'Hello FleetKite', got: %v", content["text"])
	}
	if call.body["sign"] != nil || call.body["timestamp"] != nil {
		t.Fatalf("expected no signature for plain notification, got: %#v", call.body)
	}
}

func TestFeishuWebhookSignedNotification(t *testing.T) {
	bundle := packageForTest(t)
	host := &httpHostStub{check: false}

	out, err := execute(t, bundle, host, map[string]any{
		"endpoint": "feishu",
		"text":     "Signed alert",
		"secret":   "my_secret_key",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["signed"] != true {
		t.Fatalf("expected signed true, got: %#v", out.Data)
	}
	if len(host.calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(host.calls))
	}
	call := host.calls[0]
	sign, ok := call.body["sign"].(string)
	if !ok || len(sign) == 0 {
		t.Fatalf("missing or invalid sign: %v", call.body["sign"])
	}
	// 验证 sign 是合法的 base64
	decoded, err := base64.StdEncoding.DecodeString(sign)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("sign must be 32-byte sha256 base64: len=%d, err=%v", len(decoded), err)
	}
	ts, ok := call.body["timestamp"].(string)
	if !ok || len(ts) == 0 {
		t.Fatalf("missing timestamp: %v", call.body["timestamp"])
	}
}

func TestFeishuWebhookPreviewSkipped(t *testing.T) {
	bundle := packageForTest(t)
	host := &httpHostStub{check: true} // --check 模式

	out, err := execute(t, bundle, host, map[string]any{
		"endpoint": "feishu",
		"text":     "Preview test",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["delivery"] != "skipped" {
		t.Fatalf("expected skipped delivery, got: %#v", out.Data)
	}
	if !strings.Contains(out.Message, "skipped during preview") {
		t.Fatalf("unexpected message: %s", out.Message)
	}
}

func TestFeishuWebhookErrorResponse(t *testing.T) {
	bundle := packageForTest(t)
	host := &httpHostStub{
		responder: func(alias string, body json.RawMessage) (extension.HTTPOutcome, error) {
			return extension.HTTPOutcome{StatusCode: 200, Content: `{"code":19001,"msg":"sign match fail"}`}, nil
		},
	}

	_, err := execute(t, bundle, host, map[string]any{
		"endpoint": "feishu",
		"text":     "Error test",
		"secret":   "wrong_key",
	})
	if err == nil || !strings.Contains(err.Error(), "19001") {
		t.Fatalf("expected Feishu result code 19001, got: %v", err)
	}
}

func TestFeishuWebhookRequiresResultCode(t *testing.T) {
	bundle := packageForTest(t)
	args := map[string]any{"text": "Delivery test"}
	for _, body := range []string{`{}`, `{"StatusCode":0}`} {
		host := &httpHostStub{responder: func(string, json.RawMessage) (extension.HTTPOutcome, error) {
			return extension.HTTPOutcome{StatusCode: 200, Content: body}, nil
		}}
		_, err := execute(t, bundle, host, args)
		if (body == `{}`) != (err != nil) {
			t.Errorf("unexpected result for response %s: %v", body, err)
		}
	}
}
