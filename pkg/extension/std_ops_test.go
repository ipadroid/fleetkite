package extension

import (
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func callStdTest(t *testing.T, dispatch hostDispatcher, method, raw string) any {
	t.Helper()
	res, err := dispatch.call(t.Context(), "host.std."+method, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("host.std.%s(%s) failed: %v", method, raw, err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var wrapped struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal(encoded, &wrapped); err != nil {
		t.Fatal(err)
	}
	return wrapped.Value
}

func TestHostDispatcherStdAllMethodsAndBoundaries(t *testing.T) {
	dispatch, err := newHostDispatcher(Selected{}, &testHost{})
	if err != nil {
		t.Fatal(err)
	}

	// 确认 18 个 host.std.* 方法无需额外权限全部内建注册。
	expectedMethods := []string{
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
	names := dispatch.names()
	for _, m := range expectedMethods {
		found := false
		for _, n := range names {
			if n == m {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing built-in method %s", m)
		}
	}

	// 1. YAML
	yamlVal := callStdTest(t, dispatch, "codec.yaml.parse", `{"source":"ports:\n  - 80\n  - 443\n"}`)
	if m, ok := yamlVal.(map[string]any); !ok || len(m["ports"].([]any)) != 2 {
		t.Fatalf("yaml.parse = %#v", yamlVal)
	}
	if got := callStdTest(t, dispatch, "codec.yaml.parse", `{"source":"null"}`); got != nil {
		t.Fatalf("yaml.parse(null) = %#v", got)
	}
	if got := callStdTest(t, dispatch, "codec.yaml.stringify", `{"value":{"a":1}}`).(string); !strings.Contains(got, "a: 1") {
		t.Fatalf("yaml.stringify = %q", got)
	}
	if got := callStdTest(t, dispatch, "codec.yaml.stringify", `{"value":null}`).(string); strings.TrimSpace(got) != "null" {
		t.Fatalf("yaml.stringify(null) = %q", got)
	}

	// 2. TOML
	tomlStr := callStdTest(t, dispatch, "codec.toml.stringify", `{"data":{"ports":[80,443],"name":"web"}}`).(string)
	tomlParsed := callStdTest(t, dispatch, "codec.toml.parse", `{"source":`+mustJSON(t, tomlStr)+`}`).(map[string]any)
	if tomlParsed["name"] != "web" || len(tomlParsed["ports"].([]any)) != 2 {
		t.Fatalf("toml roundtrip = %#v", tomlParsed)
	}

	// 3. INI
	iniStr := callStdTest(t, dispatch, "codec.ini.stringify", `{"data":{"demo":{"key":"val"}}}`).(string)
	iniParsed := callStdTest(t, dispatch, "codec.ini.parse", `{"source":`+mustJSON(t, iniStr)+`}`).(map[string]any)
	if iniParsed["demo"].(map[string]any)["key"] != "val" {
		t.Fatalf("ini roundtrip = %#v", iniParsed)
	}

	// 4. Base64
	b64 := callStdTest(t, dispatch, "codec.base64.encode", `{"value":"你好"}`).(string)
	if got := callStdTest(t, dispatch, "codec.base64.decode", `{"value":`+mustJSON(t, b64)+`}`); got != "你好" {
		t.Fatalf("base64 roundtrip = %#v", got)
	}

	// 5. Crypto (SHA256, HMAC, Bcrypt)
	if got := callStdTest(t, dispatch, "crypto.sha256", `{"value":"abc"}`); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256 = %#v", got)
	}
	if got := callStdTest(t, dispatch, "crypto.hmacSha256", `{"key":"k","message":"msg"}`); got != "bf1a0c1242929b6464a6c0a9ac6298a67e09bd1cd4ef1f182ce0141691fc17a0" {
		t.Fatalf("hmacSha256 = %#v", got)
	}
	hash := callStdTest(t, dispatch, "crypto.bcrypt", `{"password":"s3cr3t"}`).(string)
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cr3t")); err != nil {
		t.Fatalf("bcrypt verify failed: %v", err)
	}

	// 6. SemVer
	if got := callStdTest(t, dispatch, "ops.semver.satisfies", `{"version":"1.3.0","constraint":"^1.2.0"}`); got != true {
		t.Fatalf("semver.satisfies = %#v", got)
	}
	if got := callStdTest(t, dispatch, "ops.semver.compare", `{"a":"1.2.0","b":"1.3.0"}`); got != float64(-1) {
		t.Fatalf("semver.compare = %#v", got)
	}

	// 7. Net
	if got := callStdTest(t, dispatch, "ops.net.parseCIDR", `{"cidr":"192.0.2.9/24"}`); got != "192.0.2.0/24" {
		t.Fatalf("net.parseCIDR = %#v", got)
	}
	if got := callStdTest(t, dispatch, "ops.net.contains", `{"cidr":"192.0.2.0/24","target":"192.0.2.0/25"}`); got != true {
		t.Fatalf("net.contains = %#v", got)
	}

	// 8. Path
	if got := callStdTest(t, dispatch, "ops.path.clean", `{"path":"/a//b/../c"}`); got != "/a/c" {
		t.Fatalf("path.clean = %#v", got)
	}
	if got := callStdTest(t, dispatch, "ops.path.join", `{"parts":["etc","nginx","nginx.conf"]}`); got != "etc/nginx/nginx.conf" {
		t.Fatalf("path.join = %#v", got)
	}
	if got := callStdTest(t, dispatch, "ops.path.join", `{"parts":[]}`); got != "" {
		t.Fatalf("path.join([]) = %#v", got)
	}

	// 9. Template
	if got := callStdTest(t, dispatch, "template.render", `{"source":"hello {{.name}}","data":{"name":"fleet"}}`); got != "hello fleet" {
		t.Fatalf("template.render = %#v", got)
	}
	if got := callStdTest(t, dispatch, "template.render", `{"source":"[[.name]]","data":{"name":"kite"},"options":{"engine":"gotmpl","delimiters":["[[","]]"]}}`); got != "kite" {
		t.Fatalf("template.render custom delim = %#v", got)
	}
	if got := callStdTest(t, dispatch, "template.render", `{"source":"{{.name}}","data":{"name":"ok"},"options":null}`); got != "ok" {
		t.Fatalf("template.render options=null = %#v", got)
	}

	// 畸形、越界与安全边界负例。
	oversized64K := mustJSON(t, strings.Repeat("a", stdLimit+1))
	oversized8K := mustJSON(t, strings.Repeat("a", templateLimit+1))
	deepYAML := strings.Repeat("a:\n  ", 34) + "x: 1\n"
	invalidCases := []struct {
		method string
		raw    string
	}{
		{"codec.yaml.parse", `{}`},
		{"codec.yaml.parse", `{"source":null}`},
		{"codec.yaml.parse", `{"Source":"a: 1"}`},
		{"codec.yaml.parse", `{"source":"a: 1","extra":1}`},
		{"codec.yaml.parse", `{"source":"a: 1","source":"b: 2"}`},
		{"codec.yaml.parse", `null`},
		{"codec.yaml.parse", `[]`},
		{"codec.yaml.parse", `{"source":` + oversized64K + `}`},
		{"codec.yaml.parse", `{"source":"a: &x\n  k: 1\nb: *x\n"}`},
		{"codec.yaml.parse", `{"source":"base: &x\n  k: 1\nsub:\n  <<: *x\n"}`},
		{"codec.yaml.parse", `{"source":"a: 1\n---\nb: 2\n"}`},
		{"codec.yaml.parse", `{"source":"1: one\n"}`},
		{"codec.yaml.parse", `{"source":` + mustJSON(t, deepYAML) + `}`},
		{"codec.yaml.parse", `{"source":"n: 9007199254740993\n"}`},
		{"codec.yaml.stringify", `{}`},
		{"codec.yaml.stringify", `{"value":9007199254740993}`},
		{"codec.yaml.stringify", `{"value":` + oversized64K + `}`},
		{"codec.toml.parse", `{"source":"[bad"}`},
		{"codec.toml.parse", `{"source":"n = 9007199254740993\n"}`},
		{"codec.toml.stringify", `{"data":null}`},
		{"codec.toml.stringify", `{"data":[]}`},
		{"codec.toml.stringify", `{"data":{"a":null}}`},
		{"codec.toml.stringify", `{"data":{"a":[1,null]}}`},
		{"codec.toml.stringify", `{"data":{"a":9007199254740993}}`},
		{"codec.ini.parse", `{"source":"[unterminated"}`},
		{"codec.ini.stringify", `{"data":null}`},
		{"codec.ini.stringify", `{"data":{"demo":null}}`},
		{"codec.ini.stringify", `{"data":{"demo":{"k":null}}}`},
		{"codec.ini.stringify", `{"data":{"demo":{"k":123}}}`},
		{"codec.ini.stringify", `{"data":{"demo":{"k":"line1\nline2"}}}`},
		{"codec.ini.stringify", `{"data":{" bad":{"k":"v"}}}`},
		{"codec.base64.encode", `{"value":` + oversized64K + `}`},
		{"codec.base64.decode", `{"value":"not-base64!"}`},
		{"codec.base64.decode", `{"value":"//8="}`}, // 非法 UTF-8 字节
		{"crypto.sha256", `{"value":` + oversized64K + `}`},
		{"crypto.hmacSha256", `{"key":` + mustJSON(t, strings.Repeat("k", 40000)) + `,"message":` + mustJSON(t, strings.Repeat("m", 30000)) + `}`},
		{"ops.semver.satisfies", `{"version":` + mustJSON(t, strings.Repeat("1", 257)) + `,"constraint":"^1.0.0"}`},
		{"ops.semver.satisfies", `{"version":"1.0.0","constraint":` + mustJSON(t, strings.Repeat("1", 1025)) + `}`},
		{"ops.semver.satisfies", `{"version":"bad","constraint":"^1.0.0"}`},
		{"ops.semver.compare", `{"a":"v1.0.0","b":"1.0.0"}`},
		{"ops.net.parseCIDR", `{"cidr":"bad"}`},
		{"ops.net.contains", `{"cidr":"192.0.2.0/24","target":"not-ip"}`},
		{"ops.path.clean", `{"path":null}`},
		{"ops.path.join", `{"parts":null}`},
		{"ops.path.join", `{"parts":["a",null]}`},
		{"ops.path.join", `{"parts":[` + strings.TrimSuffix(strings.Repeat(`"a",`, 33), ",") + `]}`},
		{"ops.path.join", `{"parts":[` + mustJSON(t, strings.Repeat("a", 40000)) + `,` + mustJSON(t, strings.Repeat("b", 30000)) + `]}`},
		{"template.render", `{"source":` + oversized8K + `,"data":{}}`},
		{"template.render", `{"source":"{{.x}}","data":null}`},
		{"template.render", `{"source":"{{.x}}","data":[]}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":9007199254740993}}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":` + oversized64K + `}}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":1},"options":{"engine":"jinja2"}}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":1},"options":{"engine":null}}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":1},"options":{"unknown":1}}`},
		{"template.render", `{"source":"{{.x}}","data":{"x":1},"options":{"delimiters":["[[",null]}}`},
		{"template.render", `{"source":"{{printf \"%999999999s\" .x}}","data":{"x":"a"}}`},
		{"template.render", `{"source":"{{range .a}}{{range .b}}{{end}}{{end}}","data":{"a":[1],"b":[1]}}`},
		{"template.render", `{"source":"{{define \"x\"}}hi{{end}}{{template \"x\"}}","data":{}}`},
		{"template.render", `{"source":"{{.missing}}","data":{}}`},
	}
	for _, tc := range invalidCases {
		if _, err := dispatch.call(t.Context(), "host.std."+tc.method, json.RawMessage(tc.raw)); err == nil {
			t.Fatalf("host.std.%s accepted invalid input: %s", tc.method, tc.raw)
		}
	}
}

func TestHostDispatcherBcryptPerTaskLimitAndIsolation(t *testing.T) {
	taskA, err := newHostDispatcher(Selected{}, &testHost{})
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := newHostDispatcher(Selected{}, &testHost{})
	if err != nil {
		t.Fatal(err)
	}

	// 空口令与超过 72 字节应拒绝（注意仍计入该任务的 bcrypt 计数，另行用独立任务测试）。
	for _, bad := range []string{`{"password":""}`, `{"password":` + mustJSON(t, strings.Repeat("x", 73)) + `}`} {
		isolated, err := newHostDispatcher(Selected{}, &testHost{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := isolated.call(t.Context(), "host.std.crypto.bcrypt", json.RawMessage(bad)); err == nil {
			t.Fatalf("bcrypt accepted %s", bad)
		}
	}

	maxPW := `{"password":` + mustJSON(t, strings.Repeat("p", 72)) + `}`
	for i := range 4 {
		if _, err := taskA.call(t.Context(), "host.std.crypto.bcrypt", json.RawMessage(maxPW)); err != nil {
			t.Fatalf("taskA bcrypt call %d failed: %v", i+1, err)
		}
	}
	if _, err := taskA.call(t.Context(), "host.std.crypto.bcrypt", json.RawMessage(`{"password":"pw"}`)); err == nil {
		t.Fatal("taskA exceeded 4 bcrypt calls")
	}
	// taskB 必须拥有独立的 4 次配额。
	for i := range 4 {
		if _, err := taskB.call(t.Context(), "host.std.crypto.bcrypt", json.RawMessage(`{"password":"pw"}`)); err != nil {
			t.Fatalf("taskB bcrypt call %d failed: %v", i+1, err)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
