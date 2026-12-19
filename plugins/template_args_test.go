package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestTemplateArgumentValidation(t *testing.T) {
	p := &TemplatePlugin{}

	// 合法用例：默认 engine、gotmpl、以及含 '{{' 的自定义字面量分隔符
	validCases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "default engine omitted",
			args: map[string]any{"src": "a.tpl", "dest": "/tmp/a"},
		},
		{
			name: "explicit default engine with optional string attrs",
			args: map[string]any{
				"src":    "a.tpl",
				"dest":   "/tmp/a",
				"mode":   "0644",
				"owner":  "root",
				"group":  "wheel",
				"engine": "default",
			},
		},
		{
			name: "gotmpl with custom delimiters",
			args: map[string]any{
				"src":        "a.tpl",
				"dest":       "/tmp/a",
				"engine":     "gotmpl",
				"delimiters": []string{"[[", "]]"},
			},
		},
		{
			name: "gotmpl with literal brace delimiters",
			args: map[string]any{
				"src":        "a.tpl",
				"dest":       "/tmp/a",
				"engine":     "gotmpl",
				"delimiters": []string{"{{", "}}"},
			},
		},
		{
			name: "gotmpl with any slice string delimiters",
			args: map[string]any{
				"src":        "a.tpl",
				"dest":       "/tmp/a",
				"engine":     "gotmpl",
				"delimiters": []any{"<<", ">>"},
			},
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if err := p.ValidateRendered(tc.args); err != nil {
				t.Fatalf("ValidateRendered() unexpected error: %v", err)
			}
		})
	}

	// 静态校验允许 engine 模板，渲染后/执行期必须拒绝未解析枚举
	templatedEngineCases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "templated engine only",
			args: map[string]any{
				"src":    "a.tpl",
				"dest":   "/tmp/a",
				"engine": "{{ tpl_engine }}",
			},
		},
		{
			name: "templated engine with valid delimiters",
			args: map[string]any{
				"src":        "a.tpl",
				"dest":       "/tmp/a",
				"engine":     "{{ tpl_engine }}",
				"delimiters": []string{"{{", "}}"},
			},
		},
	}

	for _, tc := range templatedEngineCases {
		t.Run("template_engine/"+tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate() should allow templated engine, got: %v", err)
			}
			err := p.ValidateRendered(tc.args)
			if err == nil {
				t.Fatal("ValidateRendered() expected error for unresolved engine template")
			}
			if !strings.Contains(err.Error(), "engine") {
				t.Fatalf("ValidateRendered() error should mention engine, got: %v", err)
			}
			if strings.Contains(err.Error(), "tpl_engine") {
				t.Fatalf("ValidateRendered() error should not echo value, got: %v", err)
			}
		})
	}

	t.Run("template_engine/invalid_delimiters", func(t *testing.T) {
		args := map[string]any{
			"src":        "a.tpl",
			"dest":       "/tmp/a",
			"engine":     "{{ tpl_engine }}",
			"delimiters": []string{"only_one"},
		}
		if err := p.Validate(args); err == nil || !strings.Contains(err.Error(), "delimiters") || strings.Contains(err.Error(), "only_one") {
			t.Fatalf("Validate() expected delimiters error without value echo, got: %v", err)
		}
		if err := p.ValidateRendered(args); err == nil || !strings.Contains(err.Error(), "engine") || strings.Contains(err.Error(), "tpl_engine") {
			t.Fatalf("ValidateRendered() expected engine error without value echo, got: %v", err)
		}
	})

	// 非法用例：字段缺失、类型错误、枚举非法、delimiters 非法；错误包含字段名且不回显值
	invalidCases := []struct {
		name      string
		args      map[string]any
		wantField string
		secretVal string
	}{
		{
			name:      "missing src",
			args:      map[string]any{"dest": "/tmp/a"},
			wantField: "src",
		},
		{
			name:      "empty src",
			args:      map[string]any{"src": "", "dest": "/tmp/a"},
			wantField: "src",
		},
		{
			name:      "non-string src",
			args:      map[string]any{"src": 98765, "dest": "/tmp/a"},
			wantField: "src",
			secretVal: "98765",
		},
		{
			name:      "missing dest",
			args:      map[string]any{"src": "a.tpl"},
			wantField: "dest",
		},
		{
			name:      "empty dest",
			args:      map[string]any{"src": "a.tpl", "dest": ""},
			wantField: "dest",
		},
		{
			name:      "non-string dest",
			args:      map[string]any{"src": "a.tpl", "dest": true},
			wantField: "dest",
			secretVal: "true",
		},
		{
			name:      "non-string mode",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "mode": 420},
			wantField: "mode",
			secretVal: "420",
		},
		{
			name:      "non-string owner",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "owner": 1001},
			wantField: "owner",
			secretVal: "1001",
		},
		{
			name:      "non-string group",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "group": 1002},
			wantField: "group",
			secretVal: "1002",
		},
		{
			name:      "non-string engine",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": 777},
			wantField: "engine",
			secretVal: "777",
		},
		{
			name:      "invalid engine enum",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "secret_jinja"},
			wantField: "engine",
			secretVal: "secret_jinja",
		},
		{
			name:      "delimiters with default engine omitted",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "delimiters": []string{"[[", "]]"}},
			wantField: "delimiters",
			secretVal: "[[",
		},
		{
			name:      "delimiters with explicit default engine",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "default", "delimiters": []string{"[[", "]]"}},
			wantField: "delimiters",
			secretVal: "[[",
		},
		{
			name:      "delimiters nil",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": nil},
			wantField: "delimiters",
		},
		{
			name:      "delimiters non-slice string",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": "secret_delim"},
			wantField: "delimiters",
			secretVal: "secret_delim",
		},
		{
			name:      "delimiters empty slice",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{}},
			wantField: "delimiters",
		},
		{
			name:      "delimiters length one",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{"secret_one"}},
			wantField: "delimiters",
			secretVal: "secret_one",
		},
		{
			name:      "delimiters length three",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{"a", "b", "secret_three"}},
			wantField: "delimiters",
			secretVal: "secret_three",
		},
		{
			name:      "delimiters empty start",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{"", "secret_end"}},
			wantField: "delimiters",
			secretVal: "secret_end",
		},
		{
			name:      "delimiters empty end",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{"secret_start", ""}},
			wantField: "delimiters",
			secretVal: "secret_start",
		},
		{
			name:      "delimiters identical",
			args:      map[string]any{"src": "a.tpl", "dest": "/tmp/a", "engine": "gotmpl", "delimiters": []string{"same_tok", "same_tok"}},
			wantField: "delimiters",
			secretVal: "same_tok",
		},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			for _, check := range []struct {
				label string
				fn    func(map[string]any) error
			}{
				{"Validate", p.Validate},
				{"ValidateRendered", p.ValidateRendered},
			} {
				err := check.fn(tc.args)
				if err == nil {
					t.Fatalf("%s() expected error for %s", check.label, tc.name)
				}
				if !strings.Contains(err.Error(), tc.wantField) {
					t.Fatalf("%s() error %q should mention field %q", check.label, err.Error(), tc.wantField)
				}
				if tc.secretVal != "" && strings.Contains(err.Error(), tc.secretVal) {
					t.Fatalf("%s() error %q must not echo value %q", check.label, err.Error(), tc.secretVal)
				}
			}
		})
	}
}

func TestTemplateExecuteRejectsInvalidArgsBeforeIO(t *testing.T) {
	p := &TemplatePlugin{}
	dir := t.TempDir()
	missingSrc := filepath.Join(dir, "does-not-exist.tpl")
	dest := filepath.Join(dir, "out.txt")

	ctx := plugin.WithLocalConnection(context.Background(), dir)

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		secretVal string
	}{
		{
			name:      "unresolved engine template",
			args:      map[string]any{"src": missingSrc, "dest": dest, "engine": "{{ secret_engine }}"},
			wantField: "engine",
			secretVal: "secret_engine",
		},
		{
			name:      "invalid engine enum",
			args:      map[string]any{"src": missingSrc, "dest": dest, "engine": "bad_engine"},
			wantField: "engine",
			secretVal: "bad_engine",
		},
		{
			name:      "invalid delimiters combination",
			args:      map[string]any{"src": missingSrc, "dest": dest, "engine": "default", "delimiters": []string{"[[", "]]"}},
			wantField: "delimiters",
			secretVal: "[[",
		},
		{
			name:      "non-string mode",
			args:      map[string]any{"src": missingSrc, "dest": dest, "mode": 420},
			wantField: "mode",
			secretVal: "420",
		},
		{
			name:      "non-string owner",
			args:      map[string]any{"src": missingSrc, "dest": dest, "owner": 1001},
			wantField: "owner",
			secretVal: "1001",
		},
		{
			name:      "non-string group",
			args:      map[string]any{"src": missingSrc, "dest": dest, "group": 1002},
			wantField: "group",
			secretVal: "1002",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, tc.args)
			if err == nil {
				t.Fatalf("ExecuteWithWriteOutcome() expected error for %s", tc.name)
			}
			if res.Status != plugin.StatusFailed {
				t.Fatalf("expected StatusFailed, got %s", res.Status)
			}
			if writes.Applied || writes.Unconfirmed {
				t.Fatalf("expected zero write outcome, got %+v", writes)
			}
			if strings.Contains(err.Error(), "failed to read source template") {
				t.Fatalf("must validate before reading source template, got: %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantField) {
				t.Fatalf("error %q should mention field %q", err.Error(), tc.wantField)
			}
			if tc.secretVal != "" && strings.Contains(err.Error(), tc.secretVal) {
				t.Fatalf("error %q must not echo value %q", err.Error(), tc.secretVal)
			}
			if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("expected no destination file created, stat err: %v", statErr)
			}
		})
	}
}

func TestTemplateExecutePreservesLiteralBraceDelimiters(t *testing.T) {
	p := &TemplatePlugin{}
	dir := t.TempDir()
	src := filepath.Join(dir, "config.tpl")
	dest := filepath.Join(dir, "config.out")
	if err := os.WriteFile(src, []byte("addr={{ .ip }}"), 0600); err != nil {
		t.Fatalf("write source template: %v", err)
	}

	ctx := plugin.WithLocalConnection(context.Background(), dir)
	conn := plugin.LocalConnection{Directory: dir}

	res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{
		"src":        src,
		"dest":       dest,
		"engine":     "gotmpl",
		"delimiters": []string{"{{", "}}"},
		"mode":       "0600",
	})
	if err != nil {
		t.Fatalf("ExecuteWithWriteOutcome() unexpected error: %v", err)
	}
	if res.Status != plugin.StatusChanged || !writes.Applied {
		t.Fatalf("expected changed+applied, got status=%s writes=%+v", res.Status, writes)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if string(got) != "addr=localhost" {
		t.Fatalf("unexpected rendered output: %q", string(got))
	}
}
