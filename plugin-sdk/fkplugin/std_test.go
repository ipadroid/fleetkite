package fkplugin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHostStdMethodsPayloadsAndValidation(t *testing.T) {
	type callRecord struct {
		method string
		params string
	}
	var calls []callRecord

	allStdMethods := []string{
		"host.std.codec.yaml.parse",
		"host.std.codec.yaml.stringify",
		"host.std.codec.toml.parse",
		"host.std.codec.toml.stringify",
		"host.std.codec.ini.parse",
		"host.std.codec.ini.stringify",
		"host.std.codec.base64.encode",
		"host.std.codec.base64.decode",
		"host.std.crypto.bcrypt",
		"host.std.crypto.sha256",
		"host.std.crypto.hmacSha256",
		"host.std.ops.semver.satisfies",
		"host.std.ops.semver.compare",
		"host.std.ops.net.parseCIDR",
		"host.std.ops.net.contains",
		"host.std.ops.path.clean",
		"host.std.ops.path.join",
		"host.std.template.render",
	}

	transport := testTransport(func(_ context.Context, method string, params, out any) error {
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		calls = append(calls, callRecord{method: method, params: string(raw)})
		switch method {
		case "host.std.codec.yaml.parse":
			return json.Unmarshal([]byte(`{"value":{"k":"v"}}`), out)
		case "host.std.codec.yaml.stringify":
			return json.Unmarshal([]byte(`{"value":"k: v\n"}`), out)
		case "host.std.codec.toml.parse":
			return json.Unmarshal([]byte(`{"value":{"n":1}}`), out)
		case "host.std.codec.toml.stringify":
			return json.Unmarshal([]byte(`{"value":"n = 1\n"}`), out)
		case "host.std.codec.ini.parse":
			return json.Unmarshal([]byte(`{"value":{"s":{"a":"b"}}}`), out)
		case "host.std.codec.ini.stringify":
			return json.Unmarshal([]byte(`{"value":"[s]\na = b\n"}`), out)
		case "host.std.codec.base64.encode":
			return json.Unmarshal([]byte(`{"value":"b2s="}`), out)
		case "host.std.codec.base64.decode":
			return json.Unmarshal([]byte(`{"value":"ok"}`), out)
		case "host.std.crypto.bcrypt":
			return json.Unmarshal([]byte(`{"value":"$2a$10$hash"}`), out)
		case "host.std.crypto.sha256":
			return json.Unmarshal([]byte(`{"value":"deadbeef"}`), out)
		case "host.std.crypto.hmacSha256":
			return json.Unmarshal([]byte(`{"value":"cafebabe"}`), out)
		case "host.std.ops.semver.satisfies", "host.std.ops.net.contains":
			return json.Unmarshal([]byte(`{"value":true}`), out)
		case "host.std.ops.semver.compare":
			return json.Unmarshal([]byte(`{"value":-1}`), out)
		case "host.std.ops.net.parseCIDR":
			return json.Unmarshal([]byte(`{"value":"192.0.2.0/24"}`), out)
		case "host.std.ops.path.clean":
			return json.Unmarshal([]byte(`{"value":"/a/c"}`), out)
		case "host.std.ops.path.join":
			return json.Unmarshal([]byte(`{"value":"a/b"}`), out)
		case "host.std.template.render":
			return json.Unmarshal([]byte(`{"value":"rendered"}`), out)
		default:
			t.Fatalf("unexpected method %s", method)
			return nil
		}
	})

	host := NewHost(RunMode{Check: true}, allStdMethods, transport)
	ctx := t.Context()

	if v, err := host.Std().Codec().YAML().Parse(ctx, "k: v"); err != nil || v.(map[string]any)["k"] != "v" {
		t.Fatalf("YAML.Parse: %#v %v", v, err)
	}
	if s, err := host.Std().Codec().YAML().Stringify(ctx, map[string]any{"k": "v"}); err != nil || s != "k: v\n" {
		t.Fatalf("YAML.Stringify: %q %v", s, err)
	}
	if m, err := host.Std().Codec().TOML().Parse(ctx, "n = 1"); err != nil || m["n"] != float64(1) {
		t.Fatalf("TOML.Parse: %#v %v", m, err)
	}
	if s, err := host.Std().Codec().TOML().Stringify(ctx, map[string]any{"n": 1}); err != nil || s != "n = 1\n" {
		t.Fatalf("TOML.Stringify: %q %v", s, err)
	}
	if m, err := host.Std().Codec().INI().Parse(ctx, "[s]\na=b"); err != nil || m["s"]["a"] != "b" {
		t.Fatalf("INI.Parse: %#v %v", m, err)
	}
	if s, err := host.Std().Codec().INI().Stringify(ctx, map[string]map[string]string{"s": {"a": "b"}}); err != nil || !strings.Contains(s, "[s]") {
		t.Fatalf("INI.Stringify: %q %v", s, err)
	}
	if s, err := host.Std().Codec().Base64().Encode(ctx, "ok"); err != nil || s != "b2s=" {
		t.Fatalf("Base64.Encode: %q %v", s, err)
	}
	if s, err := host.Std().Codec().Base64().Decode(ctx, "b2s="); err != nil || s != "ok" {
		t.Fatalf("Base64.Decode: %q %v", s, err)
	}
	if s, err := host.Std().Crypto().Bcrypt(ctx, "pw"); err != nil || s != "$2a$10$hash" {
		t.Fatalf("Crypto.Bcrypt: %q %v", s, err)
	}
	if s, err := host.Std().Crypto().SHA256(ctx, "abc"); err != nil || s != "deadbeef" {
		t.Fatalf("Crypto.SHA256: %q %v", s, err)
	}
	if s, err := host.Std().Crypto().HMACSHA256(ctx, "k", "msg"); err != nil || s != "cafebabe" {
		t.Fatalf("Crypto.HMACSHA256: %q %v", s, err)
	}
	if b, err := host.Std().Ops().SemVer().Satisfies(ctx, "1.3.0", "^1.2.0"); err != nil || !b {
		t.Fatalf("SemVer.Satisfies: %v %v", b, err)
	}
	if n, err := host.Std().Ops().SemVer().Compare(ctx, "1.2.0", "1.3.0"); err != nil || n != -1 {
		t.Fatalf("SemVer.Compare: %d %v", n, err)
	}
	if s, err := host.Std().Ops().Net().ParseCIDR(ctx, "192.0.2.9/24"); err != nil || s != "192.0.2.0/24" {
		t.Fatalf("Net.ParseCIDR: %q %v", s, err)
	}
	if b, err := host.Std().Ops().Net().Contains(ctx, "192.0.2.0/24", "192.0.2.9"); err != nil || !b {
		t.Fatalf("Net.Contains: %v %v", b, err)
	}
	if s, err := host.Std().Ops().Path().Clean(ctx, "/a//b/../c"); err != nil || s != "/a/c" {
		t.Fatalf("Path.Clean: %q %v", s, err)
	}
	if s, err := host.Std().Ops().Path().Join(ctx, "a", "b"); err != nil || s != "a/b" {
		t.Fatalf("Path.Join: %q %v", s, err)
	}
	if s, err := host.Std().Ops().Path().Join(ctx); err != nil || s != "a/b" {
		t.Fatalf("Path.Join(): %q %v", s, err)
	}
	if calls[len(calls)-1].params != `{"parts":[]}` {
		t.Fatalf("Path.Join() encoded %s, want {\"parts\":[]}", calls[len(calls)-1].params)
	}
	if s, err := host.Std().Template().Render(ctx, "[[.x]]", map[string]any{"x": 1}, &TemplateOptions{Engine: "gotmpl", Delimiters: []string{"[[", "]]"}}); err != nil || s != "rendered" {
		t.Fatalf("Template.Render: %q %v", s, err)
	}

	beforeErrs := len(calls)
	oversized := strings.Repeat("a", maxStdInputBytes+1)
	if _, err := host.Std().Codec().YAML().Parse(ctx, oversized); err == nil {
		t.Fatal("accepted oversized YAML input")
	}
	if _, err := host.Std().Codec().TOML().Stringify(ctx, nil); err == nil {
		t.Fatal("accepted nil TOML object")
	}
	if _, err := host.Std().Codec().INI().Stringify(ctx, nil); err == nil {
		t.Fatal("accepted nil INI object")
	}
	if _, err := host.Std().Crypto().Bcrypt(ctx, ""); err == nil {
		t.Fatal("accepted empty bcrypt password")
	}
	if _, err := host.Std().Crypto().Bcrypt(ctx, strings.Repeat("x", 73)); err == nil {
		t.Fatal("accepted >72 byte bcrypt password")
	}
	if _, err := host.Std().Crypto().HMACSHA256(ctx, strings.Repeat("k", 40000), strings.Repeat("m", 30000)); err == nil {
		t.Fatal("accepted oversized hmac input")
	}
	if _, err := host.Std().Ops().SemVer().Satisfies(ctx, strings.Repeat("1", 257), "^1.0.0"); err == nil {
		t.Fatal("accepted oversized semver version")
	}
	if _, err := host.Std().Ops().SemVer().Satisfies(ctx, "1.0.0", strings.Repeat("1", 1025)); err == nil {
		t.Fatal("accepted oversized semver constraint")
	}
	manyParts := make([]string, maxPathJoinParts+1)
	if _, err := host.Std().Ops().Path().Join(ctx, manyParts...); err == nil {
		t.Fatal("accepted >32 path parts")
	}
	if _, err := host.Std().Template().Render(ctx, strings.Repeat("x", maxTemplateInputBytes+1), map[string]any{}, nil); err == nil {
		t.Fatal("accepted >8 KiB template")
	}
	if _, err := host.Std().Template().Render(ctx, "{{.x}}", nil, nil); err == nil {
		t.Fatal("accepted nil template data")
	}
	if _, err := host.Std().Template().Render(ctx, "{{.x}}", map[string]any{"x": 1}, &TemplateOptions{Engine: "jinja2"}); err == nil {
		t.Fatal("accepted unsupported template engine")
	}
	if len(calls) != beforeErrs {
		t.Fatalf("client-side invalid inputs reached transport: %d != %d", len(calls), beforeErrs)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := host.Std().Crypto().SHA256(canceledCtx, "abc"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled, got %v", err)
	}

	unapproved := NewHost(RunMode{}, nil, transport)
	_, err := unapproved.Std().Crypto().SHA256(ctx, "abc")
	var hostErr *HostRPCError
	if !errors.As(err, &hostErr) || hostErr.Code != ErrCodeMethodNotFound {
		t.Fatalf("expected MethodNotFound, got %v", err)
	}
}
