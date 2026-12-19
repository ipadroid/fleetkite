package plugins

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type httpNoIOConn struct {
	plugin.ServerConnection
	t *testing.T
}

func (c *httpNoIOConn) GetClient() *ssh.Client {
	c.t.Fatalf("unexpected SSH GetClient call during HTTP argument validation failure")
	return nil
}

func TestHTTPTimeoutValidation(t *testing.T) {
	p := &HTTPPlugin{}

	// 缺省值为 10 秒。
	opts, err := parseHTTPOptions(map[string]any{"url": "https://example.invalid"}, false)
	if err != nil {
		t.Fatalf("default timeout unexpected error: %v", err)
	}
	if opts.timeout != 10*time.Second {
		t.Fatalf("default timeout=%v, want 10s", opts.timeout)
	}

	// 合法纯十进制及精确整数类型。
	validCases := []struct {
		name string
		val  any
		want time.Duration
	}{
		{"int min", 1, 1 * time.Second},
		{"int max", 600, 600 * time.Second},
		{"int64", int64(30), 30 * time.Second},
		{"uint", uint(45), 45 * time.Second},
		{"float64 min exact", float64(1.0), 1 * time.Second},
		{"float64 max exact", float64(600.0), 600 * time.Second},
		{"json number", json.Number("120"), 120 * time.Second},
		{"decimal string min", "1", 1 * time.Second},
		{"decimal string max", "600", 600 * time.Second},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			args := map[string]any{"url": "https://example.invalid", "timeout": tc.val}
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%#v) unexpected error: %v", tc.val, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered(%#v) unexpected error: %v", tc.val, err)
			}
			got, err := parseHTTPOptions(args, false)
			if err != nil {
				t.Fatalf("parseHTTPOptions(%#v) unexpected error: %v", tc.val, err)
			}
			if got.timeout != tc.want {
				t.Fatalf("timeout=%v, want %v", got.timeout, tc.want)
			}
		})
	}

	// 静态模板仅在 Validate 阶段允许；渲染后校验与执行阶段必须拒绝且不回显。
	const secretTpl = "{{ .secret_http_timeout }}"
	tplArgs := map[string]any{"url": "https://example.invalid", "timeout": secretTpl}
	if err := p.Validate(tplArgs); err != nil {
		t.Fatalf("Validate should allow templated timeout, got: %v", err)
	}
	if err := p.ValidateRendered(tplArgs); err == nil {
		t.Fatal("ValidateRendered should reject unresolved timeout template")
	} else {
		assertHTTPArgErrSafe(t, err, "http.timeout", secretTpl)
	}

	// 非法 timeout 必须在 Validate、ValidateRendered 与执行前均被拒绝且不回显。
	invalidCases := []struct {
		name      string
		val       any
		forbidden string
	}{
		{"zero int", 0, ""},
		{"negative int", -1, ""},
		{"over max int", 601, "601"},
		{"int64 max", int64(math.MaxInt64), "9223372036854775807"},
		{"uint64 max", uint64(math.MaxUint64), "18446744073709551615"},
		{"float fraction low", float64(1.5), "1.5"},
		{"float fraction trunc", float64(1.9), "1.9"},
		{"float fraction over max", float64(600.1), "600.1"},
		{"float negative fraction", float64(-0.5), "-0.5"},
		{"float NaN", math.NaN(), "NaN"},
		{"float +Inf", math.Inf(1), "Inf"},
		{"float -Inf", math.Inf(-1), "Inf"},
		{"float huge", float64(1e20), ""},
		{"json number fraction", json.Number("1.5"), "1.5"},
		{"json number negative", json.Number("-7"), "-7"},
		{"json number over max", json.Number("601"), "601"},
		{"json number overflow", json.Number("99999999999999999999999999"), "9999999999"},
		{"string zero", "0", ""},
		{"string over max", "601", "601"},
		{"string fraction", "1.5", "1.5"},
		{"string negative", "-5", "-5"},
		{"string plus sign", "+5", "+5"},
		{"string whitespace", " 5 ", " 5 "},
		{"string exponent", "1e2", "1e2"},
		{"string non-numeric", "secret-timeout-token", "secret-timeout-token"},
		{"string empty", "", ""},
		{"string overflow", "99999999999999999999999999", "9999999999"},
		{"bool true", true, "true"},
		{"bool false", false, "false"},
		{"nil", nil, "nil"},
		{"slice", []int{10}, "[10]"},
		{"map", map[string]any{"s": 10}, "10"},
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			args := map[string]any{
				"url":     srv.URL,
				"method":  "POST",
				"timeout": tc.val,
			}
			err := p.Validate(args)
			assertHTTPArgErrSafe(t, err, "http.timeout", tc.forbidden)

			err = p.ValidateRendered(args)
			assertHTTPArgErrSafe(t, err, "http.timeout", tc.forbidden)

			assertHTTPExecBlocked(t, p, srv.URL, "control", "timeout", tc.val, tc.forbidden, &hits)
			assertHTTPExecBlocked(t, p, srv.URL, "target", "timeout", tc.val, tc.forbidden, &hits)
		})
	}

	// 模板在执行阶段同样必须在 control/target 发起请求前被阻止且零写。
	assertHTTPExecBlocked(t, p, srv.URL, "control", "timeout", secretTpl, secretTpl, &hits)
	assertHTTPExecBlocked(t, p, srv.URL, "target", "timeout", secretTpl, secretTpl, &hits)

	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for invalid timeout inputs, got %d", hits.Load())
	}
}

func TestHTTPStatusCodeValidation(t *testing.T) {
	p := &HTTPPlugin{}

	// 缺省值为 [200]。
	opts, err := parseHTTPOptions(map[string]any{"url": "https://example.invalid"}, false)
	if err != nil {
		t.Fatalf("default status_code unexpected error: %v", err)
	}
	if !reflect.DeepEqual(opts.statuses, []int{200}) {
		t.Fatalf("default statuses=%v, want [200]", opts.statuses)
	}

	hundredValid := make([]int, 100)
	hundredValidAny := make([]any, 100)
	for i := range hundredValid {
		code := 200 + (i % 100)
		hundredValid[i] = code
		hundredValidAny[i] = code
	}

	validCases := []struct {
		name string
		val  any
		want []int
	}{
		{"single int", 200, []int{200}},
		{"single min", 100, []int{100}},
		{"single max", 599, []int{599}},
		{"single int64", int64(201), []int{201}},
		{"single uint64", uint64(204), []int{204}},
		{"single float64 exact", float64(200.0), []int{200}},
		{"single json number", json.Number("202"), []int{202}},
		{"single decimal string", "201", []int{201}},
		{"int slice", []int{200, 201, 204}, []int{200, 201, 204}},
		{"any slice mixed", []any{200, float64(201.0), json.Number("204"), "202", uint64(301)}, []int{200, 201, 204, 202, 301}},
		{"100 int slice", hundredValid, hundredValid},
		{"100 any slice", hundredValidAny, hundredValid},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			args := map[string]any{"url": "https://example.invalid", "status_code": tc.val}
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%#v) unexpected error: %v", tc.val, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered(%#v) unexpected error: %v", tc.val, err)
			}
			got, err := parseHTTPOptions(args, false)
			if err != nil {
				t.Fatalf("parseHTTPOptions(%#v) unexpected error: %v", tc.val, err)
			}
			if !reflect.DeepEqual(got.statuses, tc.want) {
				t.Fatalf("statuses=%v, want %v", got.statuses, tc.want)
			}
		})
	}

	tooManyInts := make([]int, 101)
	tooManyAny := make([]any, 101)
	for i := range tooManyInts {
		tooManyInts[i] = 200
		tooManyAny[i] = 200
	}

	invalidCases := []struct {
		name      string
		val       any
		forbidden string
	}{
		{"single below min", 99, ""},
		{"single above max", 600, "600"},
		{"single negative", -200, "-200"},
		{"single float fraction", float64(200.9), "200.9"},
		{"single float NaN", math.NaN(), "NaN"},
		{"single float +Inf", math.Inf(1), "Inf"},
		{"single float -Inf", math.Inf(-1), "Inf"},
		{"single json fraction", json.Number("200.5"), "200.5"},
		{"single string fraction", "200.5", "200.5"},
		{"single string plus", "+200", "+200"},
		{"single string negative", "-200", "-200"},
		{"single string spaces", " 200 ", " 200 "},
		{"single string non-numeric", "secret-status-value", "secret-status-value"},
		{"single string template", "{{ .status_secret }}", "status_secret"},
		{"single string empty", "", ""},
		{"single string overflow", "99999999999999999999999999", "9999999999"},
		{"single int64 max", int64(math.MaxInt64), "9223372036854775807"},
		{"single uint64 max", uint64(math.MaxUint64), "18446744073709551615"},
		{"single bool", true, "true"},
		{"single nil", nil, "nil"},
		{"single map", map[string]any{"secret_key": 200}, "secret_key"},
		{"single string slice", []string{"200"}, "200"},
		{"empty int slice", []int{}, ""},
		{"nil int slice", []int(nil), ""},
		{"empty any slice", []any{}, ""},
		{"too many ints", tooManyInts, "101"},
		{"too many any", tooManyAny, "101"},
		{"int slice below min", []int{200, 99}, ""},
		{"int slice above max", []int{200, 600}, "600"},
		{"int slice negative", []int{200, -1}, ""},
		{"any slice float fraction", []any{200, 200.5}, "200.5"},
		{"any slice float NaN", []any{200, math.NaN()}, "NaN"},
		{"any slice float +Inf", []any{200, math.Inf(1)}, "Inf"},
		{"any slice uint64 overflow", []any{200, uint64(math.MaxUint64)}, "18446744073709551615"},
		{"any slice string overflow", []any{200, "99999999999999999999999999"}, "9999999999"},
		{"any slice string fraction", []any{200, "201.9"}, "201.9"},
		{"any slice string template", []any{200, "{{ .bad_code }}"}, "bad_code"},
		{"any slice bool", []any{200, true}, "true"},
		{"any slice nil", []any{200, nil}, "nil"},
		{"any slice below min", []any{200, 99}, ""},
		{"any slice above max", []any{200, 600}, "600"},
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			args := map[string]any{
				"url":         srv.URL,
				"method":      "POST",
				"status_code": tc.val,
			}
			assertHTTPArgErrSafe(t, p.Validate(args), "http.status_code", tc.forbidden)
			assertHTTPArgErrSafe(t, p.ValidateRendered(args), "http.status_code", tc.forbidden)
			assertHTTPExecBlocked(t, p, srv.URL, "control", "status_code", tc.val, tc.forbidden, &hits)
			assertHTTPExecBlocked(t, p, srv.URL, "target", "status_code", tc.val, tc.forbidden, &hits)
		})
	}

	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for invalid status_code inputs, got %d", hits.Load())
	}
}

func TestHTTPValidParsedArgsExecute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	p := &HTTPPlugin{}
	result, writes, err := p.ExecuteWithWriteOutcome(context.Background(), &httpNoIOConn{t: t}, map[string]any{
		"url":         srv.URL,
		"method":      "GET",
		"timeout":     "5",
		"status_code": []any{200, float64(201.0), json.Number("204")},
	})
	if err != nil {
		t.Fatalf("ExecuteWithWriteOutcome unexpected error: %v", err)
	}
	if result.Status != plugin.StatusOk {
		t.Fatalf("status=%v, want %v", result.Status, plugin.StatusOk)
	}
	if writes.Applied || writes.Unconfirmed {
		t.Fatalf("unexpected write outcome for GET: %+v", writes)
	}
}

func assertHTTPArgErrSafe(t *testing.T, err error, wantField, forbidden string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error mentioning %q, got nil", wantField)
	}
	msg := err.Error()
	if !strings.Contains(msg, wantField) {
		t.Fatalf("error %q should mention %q", msg, wantField)
	}
	if forbidden != "" && strings.Contains(msg, forbidden) {
		t.Fatalf("error %q leaked forbidden value %q", msg, forbidden)
	}
}

func assertHTTPExecBlocked(t *testing.T, p *HTTPPlugin, url, location, key string, val any, forbidden string, hits *atomic.Int32) {
	t.Helper()
	before := hits.Load()
	args := map[string]any{
		"url":      url,
		"method":   "POST",
		"location": location,
		key:        val,
	}
	res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), &httpNoIOConn{t: t}, args)
	assertHTTPArgErrSafe(t, err, "http."+key, forbidden)
	if res.Status != plugin.StatusFailed {
		t.Fatalf("%s/%s status=%v, want failed", location, key, res.Status)
	}
	if writes.Applied || writes.Unconfirmed {
		t.Fatalf("%s/%s expected zero write outcome, got %+v", location, key, writes)
	}
	if hits.Load() != before {
		t.Fatalf("%s/%s unexpectedly sent HTTP request", location, key)
	}
}
