package extension

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestV15RuntimeSupport(t *testing.T) {
	selected := runtimeVersionFixture(t, APIVersion15, `module.exports = (host) => {
  const input = host.bundle.readAsset("assets/fixture.yml");
  const data = std.codec.yaml.parse(input);
  const toml = std.codec.toml.parse(std.codec.toml.stringify(data));
  const ini = std.codec.ini.parse(std.codec.ini.stringify({demo:{value:"ok"}}));
  host.log.info("runtime support");
  host.sleep(0);
  return {data:{
    template: std.template.render("{{range .ports}}{{.}} {{end}}", toml),
    customTemplate: std.template.render("[[.ports]]", toml, {engine:"gotmpl", delimiters:["[[","]]"]}),
    yaml: std.codec.yaml.stringify({ok:true}),
    base64: std.codec.base64.decode(std.codec.base64.encode("你好")),
    sha256: std.crypto.sha256("abc"),
    hmac: std.crypto.hmacSha256("k", "msg"),
    bcryptPrefix: std.crypto.bcrypt("pw").slice(0, 4),
    cidr: std.ops.net.contains("192.0.2.0/24", "192.0.2.9"),
    maskedCIDR: std.ops.net.parseCIDR("192.0.2.9/24"),
    range: std.ops.semver.satisfies("1.3.0", "^1.2.0"),
    cmp: std.ops.semver.compare("1.2.0", "1.3.0"),
    cleanPath: std.ops.path.clean("/a//b/../c"),
    joinedPath: std.ops.path.join("etc", "app", "conf"),
    ini: ini.demo.value,
    immutable: Object.isFrozen(std) && Object.isFrozen(std.codec.toml),
  }};
 }`)
	files := selected.Bundle.files
	files["assets/fixture.yml"] = []byte("ports: [80, 443]\n")
	bundle, err := verify(files)
	if err != nil {
		t.Fatal(err)
	}
	selected.Bundle = bundle
	result, err := (Goja{}).Execute(t.Context(), selected, Invocation{}, &testHost{})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"template":       "80 443 ",
		"customTemplate": "[80 443]",
		"yaml":           "ok: true\n",
		"base64":         "你好",
		"sha256":         "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		"hmac":           "bf1a0c1242929b6464a6c0a9ac6298a67e09bd1cd4ef1f182ce0141691fc17a0",
		"bcryptPrefix":   "$2a$",
		"cidr":           true,
		"maskedCIDR":     "192.0.2.0/24",
		"range":          true,
		"cmp":            float64(-1),
		"cleanPath":      "/a/c",
		"joinedPath":     "etc/app/conf",
		"ini":            "ok",
		"immutable":      true,
	} {
		if result.Data[key] != want {
			t.Fatalf("%s = %#v, want %#v", key, result.Data[key], want)
		}
	}
	// 验证 Goja bcrypt 每任务 4 次上限与跨任务隔离。
	bcryptLimit := runtimeVersionFixture(t, APIVersion15, `module.exports = () => {
		for (let i = 0; i < 5; i++) std.crypto.bcrypt("pw");
		return {};
	}`)
	if _, err := (Goja{}).Execute(t.Context(), bcryptLimit, Invocation{}, &testHost{}); err == nil || !strings.Contains(err.Error(), "4 calls") {
		t.Fatalf("expected Goja bcrypt limit error, got %v", err)
	}
	bcryptOK := runtimeVersionFixture(t, APIVersion15, `module.exports = () => ({ data: { h: std.crypto.bcrypt("pw").slice(0, 4) } })`)
	if out, err := (Goja{}).Execute(t.Context(), bcryptOK, Invocation{}, &testHost{}); err != nil || out.Data["h"] != "$2a$" {
		t.Fatalf("isolated Goja bcrypt task failed: %+v %v", out, err)
	}
	files["assets/fixture.yml"] = []byte("ports: [80]\n")
	updated, err := verify(files)
	if err != nil || bundle.Digest == updated.Digest {
		t.Fatalf("asset change must alter digest: %v", err)
	}
}

func TestV15RuntimeRejectsUnsafeTemplateAndCancelsSleep(t *testing.T) {
	for _, source := range []string{
		`std.template.render('{{printf "%999999999s" .value}}', { value: "x" })`,
		`std.template.render('{{range .}}{{range .}}{{end}}{{end}}', { value: [1] })`,
		`host.bundle.readAsset("assets/../manifest.yaml")`,
	} {
		selected := runtimeVersionFixture(t, APIVersion15, "module.exports = (host) => {"+source+"; return {}; }")
		if _, err := (Goja{}).Execute(t.Context(), selected, Invocation{}, &testHost{}); err == nil {
			t.Fatalf("accepted %s", source)
		}
	}
	selected := runtimeVersionFixture(t, APIVersion15, `module.exports = host => { host.sleep(30000); return {}; }`)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := (Goja{}).Execute(ctx, selected, Invocation{}, &testHost{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("sleep was not cancelled: %v", err)
	}
	for _, bad := range []string{`host.sleep({})`, `host.sleep(-1)`, `host.sleep(30001)`, `host.sleep(1.5)`} {
		invalid := runtimeVersionFixture(t, APIVersion15, `module.exports = host => { `+bad+`; return {}; }`)
		if _, err := (Goja{}).Execute(t.Context(), invalid, Invocation{}, &testHost{}); err == nil || !strings.Contains(err.Error(), "integer milliseconds") {
			t.Fatalf("invalid sleep %s: %v", bad, err)
		}
	}
}

func TestHostDispatcherSleepValidationAndCancellation(t *testing.T) {
	dispatch, err := newHostDispatcher(Selected{}, &testHost{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(dispatch.names(), "host.sleep") {
		t.Fatalf("host.sleep missing from built-in dispatcher: %v", dispatch.names())
	}
	if _, err := dispatch.call(t.Context(), "host.sleep", json.RawMessage(`{"ms":0}`)); err != nil {
		t.Fatalf("zero sleep failed: %v", err)
	}
	if _, err := dispatch.call(t.Context(), "host.sleep", json.RawMessage(`{"ms":5}`)); err != nil {
		t.Fatalf("short sleep failed: %v", err)
	}
	for _, raw := range []string{
		`{}`,
		`{"ms":null}`,
		`{"ms":1.5}`,
		`{"ms":1.0}`,
		`{"ms":1e2}`,
		`{"ms":-1}`,
		`{"ms":30001}`,
		`{"ms":10,"extra":1}`,
		`{"MS":10}`,
		`{"ms":"10"}`,
		`{"ms":true}`,
		`{"ms":10,"ms":20}`,
		`null`,
		`[]`,
		`10`,
		``,
		`{"ms":10}{}`,
	} {
		if _, err := dispatch.call(t.Context(), "host.sleep", json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted malformed host.sleep input %s", raw)
		}
	}

	canceledCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	if _, err := dispatch.call(canceledCtx, "host.sleep", json.RawMessage(`{"ms":0}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled for ms=0 with canceled context, got %v", err)
	}

	deadlineCtx, cancelDeadline := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancelDeadline()
	start := time.Now()
	if _, err := dispatch.call(deadlineCtx, "host.sleep", json.RawMessage(`{"ms":30000}`)); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("expected timely DeadlineExceeded, got %v in %v", err, time.Since(start))
	}

	cancelCtx, cancelLater := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancelLater()
	}()
	start = time.Now()
	if _, err := dispatch.call(cancelCtx, "host.sleep", json.RawMessage(`{"ms":30000}`)); !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Fatalf("expected timely Canceled, got %v in %v", err, time.Since(start))
	}
}

func TestSensitiveArgsNestedScopeAnnotations(t *testing.T) {
	bundle := VerifiedBundle{Manifest: Manifest{ArgsSchema: map[string]any{
		"properties": map[string]any{
			"headers": map[string]any{"patternProperties": map[string]any{
				"^X-Secret-": map[string]any{"x-sensitive": true},
			}},
			"pair": map[string]any{"items": []any{
				map[string]any{}, map[string]any{"x-ui": map[string]any{"widget": "password"}},
			}},
		},
	}}}
	results := bundle.SensitiveArgs(map[string]any{
		"headers": map[string]any{"X-Secret-Foo": "first", "Public": "shown"},
		"pair":    []any{"label", "second"},
	})
	if len(results) != 2 || !slices.Contains(results, "first") || !slices.Contains(results, "second") {
		t.Fatalf("collected %#v", results)
	}
}
