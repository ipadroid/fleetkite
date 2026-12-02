package jsonconfig_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type memoryHost struct {
	check bool
	calls []extension.TextRequest
	files map[string]string
}

func (*memoryHost) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts query")
}

func (*memoryHost) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (h *memoryHost) EnsureText(_ context.Context, request extension.TextRequest) (extension.TextOutcome, error) {
	if request.Root != "test" {
		return extension.TextOutcome{}, fmt.Errorf("unexpected root %q", request.Root)
	}
	h.calls = append(h.calls, request)
	old, exists := h.files[request.Path]
	if exists && old == request.Content {
		return extension.TextOutcome{Action: "unchanged"}, nil
	}
	action := "create"
	if exists {
		action = "update"
	}
	if !h.check {
		h.files[request.Path] = request.Content
	}
	return extension.TextOutcome{Action: action, Applied: !h.check}, nil
}

func packageForTest(t *testing.T) extension.Selected {
	t.Helper()
	bundle, err := extension.Read(extension.Directory("."))
	if err != nil {
		t.Fatal(err)
	}
	return extension.Selected{Bundle: bundle, Approval: extension.Approval{
		Grants: []string{extension.TextEnsure},
		TextRoots: []extension.TextRoots{
			{
				Target: extension.Target{Address: "example.test", Port: 22, User: "ops"},
				Roots:  map[string]string{"test": "/home/ops/config"},
			},
		},
	}}
}

func execute(t *testing.T, bundle extension.Selected, host *memoryHost, args map[string]any) extension.Output {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		t.Fatal(err)
	}
	out, err := (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func configDocument(path string, document map[string]any) map[string]any {
	if document == nil {
		document = map[string]any{}
	}
	return map[string]any{"path": path, "document": document}
}

func assertCount(t *testing.T, out extension.Output, action string, expected int) {
	t.Helper()
	counts := out.Data["counts"].(map[string]any)
	if counts[action] != float64(expected) {
		t.Fatalf("%s count = %v, want %d", action, counts[action], expected)
	}
}

func TestPreviewApplyAndIdempotence(t *testing.T) {
	bundle := packageForTest(t)
	host := &memoryHost{check: true, files: map[string]string{"worker.json": "{}\n"}}
	args := map[string]any{
		"root": "test",
		"defaults": map[string]any{
			"levels": []any{1, 2, 3},
			"logging": map[string]any{
				"enabled": true, "level": "info",
			},
			"server": "default",
		},
		"files": []any{
			configDocument("api.json", map[string]any{"10": 10, "2": 2, "server": "样例😀"}),
			configDocument("worker.json", map[string]any{
				"logging": map[string]any{"enabled": false},
				"levels":  []any{}, "server": nil,
			}),
		},
	}

	preview := execute(t, bundle, host, args)
	assertCount(t, preview, "create", 1)
	assertCount(t, preview, "update", 1)
	if got := host.files["worker.json"]; len(host.files) != 1 || got != "{}\n" {
		t.Fatalf("preview wrote files: %v", host.files)
	}
	for i, item := range preview.Data["files"].([]any) {
		file := item.(map[string]any)
		if file["applied"] != false || file["bytes"] != float64(len(host.calls[i].Content)) {
			t.Fatalf("incorrect preview metadata: %v", file)
		}
	}
	output, err := json.Marshal(preview)
	if err != nil || strings.Contains(string(output), "样例") {
		t.Fatalf("config value leaked in metadata: %s, %v", output, err)
	}

	host.check = false
	applied := execute(t, bundle, host, args)
	assertCount(t, applied, "create", 1)
	assertCount(t, applied, "update", 1)
	for _, item := range applied.Data["files"].([]any) {
		if file := item.(map[string]any); file["applied"] != true {
			t.Fatalf("expected applied file, got %v", file)
		}
	}
	wantWorker := "{\n  \"levels\": [],\n  \"logging\": {\n    \"enabled\": false,\n    \"level\": \"info\"\n  },\n  \"server\": null\n}\n"
	if got := host.files["worker.json"]; got != wantWorker {
		t.Fatalf("worker output = %q, want %q", got, wantWorker)
	}
	if got := host.files["api.json"]; !strings.HasPrefix(got, "{\n  \"10\": 10,\n  \"2\": 2,\n") {
		t.Fatalf("keys not sorted: %q", got)
	}

	repeated := execute(t, bundle, host, args)
	assertCount(t, repeated, "unchanged", 2)
	for _, item := range repeated.Data["files"].([]any) {
		if file := item.(map[string]any); file["applied"] != false {
			t.Fatalf("unchanged file applied: %v", file)
		}
	}
}

func TestCompactFormatPreservesJSONKeys(t *testing.T) {
	bundle := packageForTest(t)
	host := &memoryHost{files: make(map[string]string)}
	execute(t, bundle, host, map[string]any{
		"root": "test", "indent": 0,
		"defaults": map[string]any{"__proto__": map[string]any{"fromDefault": true}},
		"files": []any{configDocument("config.json", map[string]any{
			"__proto__": map[string]any{"z": true},
			"array":     []any{1, "value"},
		})},
	})
	if got, want := host.files["config.json"], "{\"__proto__\":{\"fromDefault\":true,\"z\":true},\"array\":[1,\"value\"]}\n"; got != want {
		t.Fatalf("compact output = %q, want %q", got, want)
	}
}

func TestPreflightErrorsDoNotStartWrites(t *testing.T) {
	bundle := packageForTest(t)
	for _, tc := range []struct {
		name string
		next map[string]any
		want string
	}{
		{"duplicate", configDocument("first.json", nil), "repeats a destination"},
		{"traversal", configDocument("sub/../escape.json", nil), "must be relative"},
		{"absolute", configDocument("/absolute.json", nil), "must be relative"},
		{"backslash", configDocument("sub\\file.json", nil), "must be relative"},
		{"parent", configDocument("first.json/child.json", nil), "uses another destination as a parent"},
		{"UTF-8 byte limit", configDocument("oversize.json", map[string]any{"content": strings.Repeat("大", 90_000)}), "256 KiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &memoryHost{files: make(map[string]string)}
			args := map[string]any{"root": "test", "files": []any{
				configDocument("first.json", map[string]any{"enabled": true}), tc.next,
			}}
			if err := bundle.Bundle.Validate(args); err != nil {
				t.Fatal(err)
			}
			_, err := (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args}, host)
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(host.calls) != 0 {
				t.Fatalf("preflight error = %v, host requests = %d", err, len(host.calls))
			}
		})
	}
}

func TestAggregateLimitAccountsForSharedDefaults(t *testing.T) {
	bundle := packageForTest(t)
	host := &memoryHost{files: make(map[string]string)}
	files := make([]any, 6)
	for i := range files {
		files[i] = configDocument(fmt.Sprintf("%d.json", i), map[string]any{})
	}
	args := map[string]any{
		"root": "test", "files": files,
		"defaults": map[string]any{"text": strings.Repeat("x", 210_000)},
	}
	if err := bundle.Bundle.Validate(args); err != nil {
		t.Fatal(err)
	}
	_, err := (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args}, host)
	if err == nil || !strings.Contains(err.Error(), "1 MiB") || len(host.calls) != 0 {
		t.Fatalf("preflight error = %v, host requests = %d", err, len(host.calls))
	}
}
