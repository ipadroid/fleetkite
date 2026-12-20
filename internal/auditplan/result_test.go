package auditplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func identityRedactor(s string) string { return s }

func validVerdictMap() map[string]any {
	return map[string]any{
		"version":        1,
		"severity":       "medium",
		"summary":        "磁盘使用率超过预警阈值",
		"evidence":       "使用率 84%，预警阈值 80%",
		"recommendation": "复核磁盘占用增长来源",
	}
}

func mutatedVerdict(mutate func(map[string]any)) map[string]any {
	m := validVerdictMap()
	mutate(m)
	return m
}

func TestParseVerdictPositiveVariants(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  Verdict
	}{
		{
			name:  "go int version",
			value: validVerdictMap(),
			want: Verdict{
				Version:        1,
				Severity:       "medium",
				Summary:        "磁盘使用率超过预警阈值",
				Evidence:       "使用率 84%，预警阈值 80%",
				Recommendation: "复核磁盘占用增长来源",
			},
		},
		{
			name: "float64 json version",
			value: mutatedVerdict(func(m map[string]any) {
				m["version"] = float64(1)
			}),
			want: Verdict{
				Version:        1,
				Severity:       "medium",
				Summary:        "磁盘使用率超过预警阈值",
				Evidence:       "使用率 84%，预警阈值 80%",
				Recommendation: "复核磁盘占用增长来源",
			},
		},
		{
			name: "json.Number version",
			value: mutatedVerdict(func(m map[string]any) {
				m["version"] = json.Number("1")
			}),
			want: Verdict{
				Version:        1,
				Severity:       "medium",
				Summary:        "磁盘使用率超过预警阈值",
				Evidence:       "使用率 84%，预警阈值 80%",
				Recommendation: "复核磁盘占用增长来源",
			},
		},
		{
			name: "optional fields omitted",
			value: map[string]any{
				"version":  1,
				"severity": "pass",
				"summary":  "all clear",
			},
			want: Verdict{
				Version:  1,
				Severity: "pass",
				Summary:  "all clear",
			},
		},
		{
			name: "optional fields empty",
			value: map[string]any{
				"version":        1,
				"severity":       "info",
				"summary":        "note",
				"evidence":       "",
				"recommendation": "",
			},
			want: Verdict{
				Version:  1,
				Severity: "info",
				Summary:  "note",
			},
		},
		{
			name: "surrounding whitespace preserved",
			value: map[string]any{
				"version":  1,
				"severity": "low",
				"summary":  "  keep spacing  ",
			},
			want: Verdict{
				Version:  1,
				Severity: "low",
				Summary:  "  keep spacing  ",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseVerdict(tt.value, identityRedactor)
			if err != nil {
				t.Fatalf("ParseVerdict() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("ParseVerdict() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseVerdictAcceptsAllSeverities(t *testing.T) {
	for _, severity := range []string{"high", "medium", "low", "info", "pass"} {
		t.Run(severity, func(t *testing.T) {
			value := mutatedVerdict(func(m map[string]any) {
				m["severity"] = severity
			})
			got, err := ParseVerdict(value, identityRedactor)
			if err != nil {
				t.Fatalf("ParseVerdict() error = %v", err)
			}
			if got.Severity != severity {
				t.Fatalf("Severity = %q, want %q", got.Severity, severity)
			}
		})
	}
}

func TestVerdictJSONTagsAreLowercase(t *testing.T) {
	got := Verdict{
		Version:        1,
		Severity:       "medium",
		Summary:        "summary",
		Evidence:       "evidence",
		Recommendation: "recommendation",
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	want := `{"version":1,"severity":"medium","summary":"summary","evidence":"evidence","recommendation":"recommendation"}`
	if string(encoded) != want {
		t.Fatalf("json.Marshal() = %s, want %s", encoded, want)
	}
}

func TestParseVerdictCharacterBoundaries(t *testing.T) {
	maxSummary := strings.Repeat("摘", maxSummaryRunes)
	maxEvidence := strings.Repeat("证", maxEvidenceRunes)
	maxRecommendation := strings.Repeat("建", maxRecommendationRunes)
	value := map[string]any{
		"version":        1,
		"severity":       "high",
		"summary":        maxSummary,
		"evidence":       maxEvidence,
		"recommendation": maxRecommendation,
	}
	got, err := ParseVerdict(value, identityRedactor)
	if err != nil {
		t.Fatalf("ParseVerdict() at boundaries error = %v", err)
	}
	if got.Summary != maxSummary || got.Evidence != maxEvidence || got.Recommendation != maxRecommendation {
		t.Fatalf("ParseVerdict() did not preserve boundary text")
	}

	overLimit := []struct {
		name  string
		value any
	}{
		{
			name: "summary 257 runes",
			value: mutatedVerdict(func(m map[string]any) {
				m["summary"] = strings.Repeat("a", maxSummaryRunes+1)
			}),
		},
		{
			name: "evidence 1025 runes",
			value: mutatedVerdict(func(m map[string]any) {
				m["evidence"] = strings.Repeat("a", maxEvidenceRunes+1)
			}),
		},
		{
			name: "recommendation 1025 runes",
			value: mutatedVerdict(func(m map[string]any) {
				m["recommendation"] = strings.Repeat("a", maxRecommendationRunes+1)
			}),
		},
	}
	for _, tt := range overLimit {
		t.Run(tt.name, func(t *testing.T) {
			assertRejected(t, tt.value, identityRedactor)
		})
	}
}

func TestParseVerdictAcceptsMaxEscapedOutput(t *testing.T) {
	value := map[string]any{
		"version":        1,
		"severity":       "high",
		"summary":        strings.Repeat("<", maxSummaryRunes),
		"evidence":       strings.Repeat("<", maxEvidenceRunes),
		"recommendation": strings.Repeat("<", maxRecommendationRunes),
	}
	got, err := ParseVerdict(value, identityRedactor)
	if err != nil {
		t.Fatalf("ParseVerdict() error = %v", err)
	}
	if len(got.Summary) != maxSummaryRunes {
		t.Fatalf("Summary length = %d, want %d", len(got.Summary), maxSummaryRunes)
	}
	if !verdictWithinEncodedLimit(got) {
		t.Fatalf("max escaped verdict unexpectedly exceeds encoded limit")
	}
}

func TestVerdictEncodedLimit(t *testing.T) {
	within := Verdict{
		Version:  1,
		Severity: "high",
		Summary:  strings.Repeat("<", maxSummaryRunes),
	}
	if !verdictWithinEncodedLimit(within) {
		t.Fatalf("small verdict rejected by encoded limit")
	}
	over := Verdict{
		Version:  1,
		Severity: "high",
		Summary:  strings.Repeat("<", maxVerdictEncodedBytes),
	}
	if verdictWithinEncodedLimit(over) {
		t.Fatalf("verdict over 16 KiB accepted by encoded limit")
	}
}

func TestParseVerdictRejectsInvalidInputs(t *testing.T) {
	cyclic := map[string]any{"version": 1, "severity": "high", "summary": "ok"}
	cyclic["self"] = cyclic

	cyclicSummary := validVerdictMap()
	cyclicSummary["summary"] = cyclicSummary

	type namedVerdictMap map[string]any
	type verdictStruct struct {
		Version  int    `json:"version"`
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
	}

	invalid := []struct {
		name  string
		value any
	}{
		{"nil", nil},
		{"string top level", "not a map"},
		{"list top level", []any{}},
		{"struct top level", verdictStruct{Version: 1, Severity: "high", Summary: "ok"}},
		{"map string string", map[string]string{"version": "1"}},
		{"named map type", namedVerdictMap(validVerdictMap())},
		{"pointer to map", &map[string]any{"version": 1}},
		{"json raw message", json.RawMessage(`{"version":1,"severity":"high","summary":"ok"}`)},

		{"missing version", mutatedVerdict(func(m map[string]any) { delete(m, "version") })},
		{"version int 2", mutatedVerdict(func(m map[string]any) { m["version"] = 2 })},
		{"version int 0", mutatedVerdict(func(m map[string]any) { m["version"] = 0 })},
		{"version float64 2", mutatedVerdict(func(m map[string]any) { m["version"] = float64(2) })},
		{"version float64 fractional", mutatedVerdict(func(m map[string]any) { m["version"] = 1.5 })},
		{"version float64 negative", mutatedVerdict(func(m map[string]any) { m["version"] = -1.0 })},
		{"version string", mutatedVerdict(func(m map[string]any) { m["version"] = "1" })},
		{"version bool", mutatedVerdict(func(m map[string]any) { m["version"] = true })},
		{"version nil", mutatedVerdict(func(m map[string]any) { m["version"] = nil })},
		{"version json.Number decimal", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("1.0") })},
		{"version json.Number exponent", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("1e0") })},
		{"version json.Number plus", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("+1") })},
		{"version json.Number leading zero", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("01") })},
		{"version json.Number two", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("2") })},
		{"version json.Number empty", mutatedVerdict(func(m map[string]any) { m["version"] = json.Number("") })},
		{"version int64", mutatedVerdict(func(m map[string]any) { m["version"] = int64(1) })},
		{"version float32", mutatedVerdict(func(m map[string]any) { m["version"] = float32(1) })},
		{"version json.Number pointer", mutatedVerdict(func(m map[string]any) { n := json.Number("1"); m["version"] = &n })},

		{"missing severity", mutatedVerdict(func(m map[string]any) { delete(m, "severity") })},
		{"severity empty", mutatedVerdict(func(m map[string]any) { m["severity"] = "" })},
		{"severity unknown", mutatedVerdict(func(m map[string]any) { m["severity"] = "critical" })},
		{"severity uppercase", mutatedVerdict(func(m map[string]any) { m["severity"] = "HIGH" })},
		{"severity padded", mutatedVerdict(func(m map[string]any) { m["severity"] = " high" })},
		{"severity nonstring", mutatedVerdict(func(m map[string]any) { m["severity"] = 1 })},

		{"missing summary", mutatedVerdict(func(m map[string]any) { delete(m, "summary") })},
		{"summary empty", mutatedVerdict(func(m map[string]any) { m["summary"] = "" })},
		{"summary spaces", mutatedVerdict(func(m map[string]any) { m["summary"] = "   " })},
		{"summary unicode spaces", mutatedVerdict(func(m map[string]any) { m["summary"] = " \u00a0\u3000 " })},
		{"summary nonstring", mutatedVerdict(func(m map[string]any) { m["summary"] = 42 })},
		{"summary nil", mutatedVerdict(func(m map[string]any) { m["summary"] = nil })},
		{"summary invalid utf8", mutatedVerdict(func(m map[string]any) { m["summary"] = string([]byte{0xff}) })},
		{"summary newline", mutatedVerdict(func(m map[string]any) { m["summary"] = "line1\nline2" })},
		{"summary carriage return", mutatedVerdict(func(m map[string]any) { m["summary"] = "line1\rline2" })},
		{"summary tab", mutatedVerdict(func(m map[string]any) { m["summary"] = "a\tb" })},
		{"summary nul", mutatedVerdict(func(m map[string]any) { m["summary"] = "a\x00b" })},
		{"summary escape", mutatedVerdict(func(m map[string]any) { m["summary"] = "a\x1bb" })},
		{"summary del", mutatedVerdict(func(m map[string]any) { m["summary"] = "a\x7fb" })},
		{"summary c1 control", mutatedVerdict(func(m map[string]any) { m["summary"] = "a\u0085b" })},
		{"summary too long", mutatedVerdict(func(m map[string]any) { m["summary"] = strings.Repeat("a", maxSummaryRunes+1) })},
		{"summary cyclic", cyclicSummary},
		{"summary list", mutatedVerdict(func(m map[string]any) { m["summary"] = []string{"x"} })},

		{"evidence nonstring", mutatedVerdict(func(m map[string]any) { m["evidence"] = true })},
		{"evidence nil", mutatedVerdict(func(m map[string]any) { m["evidence"] = nil })},
		{"evidence invalid utf8", mutatedVerdict(func(m map[string]any) { m["evidence"] = string([]byte{0xfe}) })},
		{"evidence control", mutatedVerdict(func(m map[string]any) { m["evidence"] = "ok\x00" })},
		{"evidence too long", mutatedVerdict(func(m map[string]any) { m["evidence"] = strings.Repeat("a", maxEvidenceRunes+1) })},

		{"recommendation nonstring", mutatedVerdict(func(m map[string]any) { m["recommendation"] = []string{} })},
		{"recommendation nil", mutatedVerdict(func(m map[string]any) { m["recommendation"] = nil })},
		{"recommendation invalid utf8", mutatedVerdict(func(m map[string]any) { m["recommendation"] = string([]byte{0xc0}) })},
		{"recommendation control", mutatedVerdict(func(m map[string]any) { m["recommendation"] = "ok\nnext" })},
		{"recommendation too long", mutatedVerdict(func(m map[string]any) { m["recommendation"] = strings.Repeat("a", maxRecommendationRunes+1) })},

		{"extra id", mutatedVerdict(func(m map[string]any) { m["id"] = "nginx_running" })},
		{"extra score", mutatedVerdict(func(m map[string]any) { m["score"] = 0 })},
		{"extra status", mutatedVerdict(func(m map[string]any) { m["status"] = "checked" })},
		{"extra host_id", mutatedVerdict(func(m map[string]any) { m["host_id"] = "host-1" })},
		{"extra remediation", mutatedVerdict(func(m map[string]any) { m["remediation"] = "template" })},
		{"extra template", mutatedVerdict(func(m map[string]any) { m["template"] = "hardening" })},
		{"extra nested map", mutatedVerdict(func(m map[string]any) { m["extra"] = map[string]any{"deep": []any{map[string]any{"x": 1}}} })},
		{"extra mixed case summary", mutatedVerdict(func(m map[string]any) { m["Summary"] = "dup" })},
		{"cyclic extra field", cyclic},
	}

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			assertRejected(t, tt.value, identityRedactor)
		})
	}
}

func TestParseVerdictRejectsNilRedactor(t *testing.T) {
	got, err := ParseVerdict(validVerdictMap(), nil)
	if err == nil {
		t.Fatalf("ParseVerdict() with nil redactor succeeded")
	}
	if got != (Verdict{}) {
		t.Fatalf("ParseVerdict() returned partial verdict: %#v", got)
	}
	if err != errRedactorRequired {
		t.Fatalf("ParseVerdict() error = %v, want redactor required", err)
	}

	got, err = ParseVerdict(nil, nil)
	if err == nil || got != (Verdict{}) {
		t.Fatalf("ParseVerdict(nil, nil) = %#v, %v, want zero verdict and error", got, err)
	}
}

func TestParseVerdictRedactsOnlyTextFields(t *testing.T) {
	value := map[string]any{
		"version":        1,
		"severity":       "high",
		"summary":        "secret summary",
		"evidence":       "secret evidence",
		"recommendation": "secret recommendation",
	}
	var seen []string
	redact := func(s string) string {
		seen = append(seen, s)
		return strings.ReplaceAll(s, "secret", "[masked]")
	}
	got, err := ParseVerdict(value, redact)
	if err != nil {
		t.Fatalf("ParseVerdict() error = %v", err)
	}
	want := Verdict{
		Version:        1,
		Severity:       "high",
		Summary:        "[masked] summary",
		Evidence:       "[masked] evidence",
		Recommendation: "[masked] recommendation",
	}
	if got != want {
		t.Fatalf("ParseVerdict() = %#v, want %#v", got, want)
	}
	wantSeen := []string{"secret summary", "secret evidence", "secret recommendation"}
	if !reflect.DeepEqual(seen, wantSeen) {
		t.Fatalf("redactor inputs = %#v, want %#v", seen, wantSeen)
	}

	got, err = ParseVerdict(mutatedVerdict(func(m map[string]any) {
		m["severity"] = "medium"
	}), strings.ToUpper)
	if err != nil {
		t.Fatalf("ParseVerdict() with uppercasing redactor error = %v", err)
	}
	if got.Severity != "medium" {
		t.Fatalf("Severity = %q, want unredacted medium", got.Severity)
	}
	if got.Version != 1 {
		t.Fatalf("Version = %d, want 1", got.Version)
	}
}

func TestParseVerdictSkipsAbsentOptionalFieldsInRedaction(t *testing.T) {
	var seen []string
	redact := func(s string) string {
		seen = append(seen, s)
		return "R(" + s + ")"
	}
	got, err := ParseVerdict(map[string]any{
		"version":  1,
		"severity": "pass",
		"summary":  "ok",
	}, redact)
	if err != nil {
		t.Fatalf("ParseVerdict() error = %v", err)
	}
	if got.Evidence != "" || got.Recommendation != "" {
		t.Fatalf("optional fields filled by redactor: %#v", got)
	}
	if !reflect.DeepEqual(seen, []string{"ok"}) {
		t.Fatalf("redactor inputs = %#v, want only summary", seen)
	}
}

func TestParseVerdictValidatesRedactedOutput(t *testing.T) {
	tests := []struct {
		name   string
		redact func(string) string
	}{
		{
			name: "invalid utf8",
			redact: func(string) string {
				return string([]byte{0xff})
			},
		},
		{
			name: "control character",
			redact: func(s string) string {
				return s + "\n"
			},
		},
		{
			name: "summary too long",
			redact: func(s string) string {
				if s == "s" {
					return strings.Repeat("x", maxSummaryRunes+1)
				}
				return s
			},
		},
		{
			name: "evidence too long",
			redact: func(s string) string {
				if s == "e" {
					return strings.Repeat("x", maxEvidenceRunes+1)
				}
				return s
			},
		},
		{
			name: "recommendation too long",
			redact: func(s string) string {
				if s == "r" {
					return strings.Repeat("x", maxRecommendationRunes+1)
				}
				return s
			},
		},
		{
			name: "summary blank",
			redact: func(s string) string {
				if s == "s" {
					return "   "
				}
				return s
			},
		},
		{
			name: "summary empty",
			redact: func(s string) string {
				if s == "s" {
					return ""
				}
				return s
			},
		},
		{
			name: "huge output",
			redact: func(string) string {
				return strings.Repeat("a", 1<<20)
			},
		},
	}

	value := map[string]any{
		"version":        1,
		"severity":       "low",
		"summary":        "s",
		"evidence":       "e",
		"recommendation": "r",
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRejected(t, value, tt.redact)
		})
	}
}

func TestParseVerdictRedactionBoundaryAccepted(t *testing.T) {
	exact := strings.Repeat("x", maxSummaryRunes)
	got, err := ParseVerdict(map[string]any{
		"version":  1,
		"severity": "info",
		"summary":  "s",
	}, func(string) string { return exact })
	if err != nil {
		t.Fatalf("ParseVerdict() error = %v", err)
	}
	if got.Summary != exact {
		t.Fatalf("Summary length = %d, want %d", len(got.Summary), maxSummaryRunes)
	}
}

func TestParseVerdictErrorsDoNotEchoValuesOrKeys(t *testing.T) {
	tests := []struct {
		name      string
		value     any
		redact    func(string) string
		sensitive []string
	}{
		{
			name: "custom key and value",
			value: map[string]any{
				"version":           1,
				"severity":          "high",
				"summary":           "ok",
				"SECRET_CUSTOM_KEY": "SECRET_CUSTOM_VALUE",
			},
			redact:    identityRedactor,
			sensitive: []string{"SECRET_CUSTOM_KEY", "SECRET_CUSTOM_VALUE"},
		},
		{
			name: "invalid severity value",
			value: mutatedVerdict(func(m map[string]any) {
				m["severity"] = "SECRET_SEVERITY_VALUE"
			}),
			redact:    identityRedactor,
			sensitive: []string{"SECRET_SEVERITY_VALUE"},
		},
		{
			name: "invalid version value",
			value: mutatedVerdict(func(m map[string]any) {
				m["version"] = "SECRET_VERSION_VALUE"
			}),
			redact:    identityRedactor,
			sensitive: []string{"SECRET_VERSION_VALUE"},
		},
		{
			name: "invalid summary value",
			value: mutatedVerdict(func(m map[string]any) {
				m["summary"] = "SECRET_SUMMARY_VALUE\x00"
			}),
			redact:    identityRedactor,
			sensitive: []string{"SECRET_SUMMARY_VALUE"},
		},
		{
			name:      "invalid top level value",
			value:     "SECRET_TOP_LEVEL_VALUE",
			redact:    identityRedactor,
			sensitive: []string{"SECRET_TOP_LEVEL_VALUE"},
		},
		{
			name: "invalid redactor output",
			value: map[string]any{
				"version":  1,
				"severity": "high",
				"summary":  "secret raw",
			},
			redact: func(string) string {
				return "SECRET_REDACTED_OUTPUT\x00"
			},
			sensitive: []string{"SECRET_REDACTED_OUTPUT", "secret raw"},
		},
		{
			name: "cyclic custom key",
			value: func() map[string]any {
				m := map[string]any{"version": 1, "severity": "high", "summary": "ok"}
				m["SECRET_CYCLIC_KEY"] = m
				return m
			}(),
			redact:    identityRedactor,
			sensitive: []string{"SECRET_CYCLIC_KEY"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseVerdict(tt.value, tt.redact)
			if err == nil {
				t.Fatalf("ParseVerdict() succeeded, want error")
			}
			if got != (Verdict{}) {
				t.Fatalf("ParseVerdict() returned partial verdict: %#v", got)
			}
			for _, sensitive := range tt.sensitive {
				if strings.Contains(err.Error(), sensitive) {
					t.Fatalf("error %q echoed sensitive input", err.Error())
				}
			}
		})
	}
}

func TestParseVerdictDoesNotRedactInvalidInput(t *testing.T) {
	called := false
	redact := func(s string) string {
		called = true
		return s
	}
	assertRejected(t, mutatedVerdict(func(m map[string]any) {
		m["host_id"] = "forged"
	}), redact)
	if called {
		t.Fatalf("redactor called for structurally invalid input")
	}
}

func assertRejected(t *testing.T, value any, redact func(string) string) {
	t.Helper()
	got, err := ParseVerdict(value, redact)
	if err == nil {
		t.Fatalf("ParseVerdict() succeeded, want error (got %#v)", got)
	}
	if got != (Verdict{}) {
		t.Fatalf("ParseVerdict() returned partial verdict: %#v", got)
	}
}
