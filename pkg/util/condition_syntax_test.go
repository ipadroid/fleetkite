package util

import (
	"strings"
	"sync"
	"testing"
)

func TestValidateConditionSyntaxValid(t *testing.T) {
	conditions := []string{
		"",
		"ansible_os_family == 'RedHat'",
		"ansible_os_family != 'ReadHat'",
		"ansible_distribution_major_version >= 8 && ansible_distribution_major_version <= 10",
		"cpu > 0 && (mem >= 1 || disk < 100)",
		"!failed && retries <= 3",
		"tags contains 'prod'",
		"ansible_os_family contains 'Hat'",
		"'prod' in tags",
		"'prod' in ['dev', 'prod']",
		"hostvars.worker.role in {'web': true, 'db': true}",
		"tags.contains('prod')",
		"[1, 2, 3].all(x, x > 0)",
		"items.exists(i, i == 'ready')",
		"has(hostvars.worker.role)",
		"items.exists_one(x, x == 'target')",
		"items.map(x, x + 1).size() > 0",
		"items.filter(x, x != '')",
		"ansible_os_family == 'RedHat' &&\nansible_distribution_major_version >= 8",
		"// comment with = and {{ template }}\nansible_os_family == 'RedHat'",
		"ansible_os_family == 'RedHat' // a = b {{ foo }}",
		"ansible_os_family == 'RedHat' // {{ foo }}\n&& ansible_distribution_major_version >= 8",
		"msg == 'a = b'",
		"msg == \"x == y != z >= 1 <= 2\"",
		"url == 'http://example.com/{{ path }}'",
		"msg == '/* not a block comment = {{ x }} */'",
		"msg == '''\nmulti = line\n{{ template }}\n'''",
		"msg == r'raw \\ = {{ x }}'",
		"msg == \"escaped \\\" = {{ x }}\"",
		"ansible_os_family == '{{ ansible_facts.os_family }}'",
		"undefined_variable == 'parse only does not resolve variables'",
		"has(undefined.deep.field) && other < 10",
		"ansible_os_family == '{{' // }}",
		"ansible_os_family == '''{{ foo }}'''",
	}
	for _, condition := range conditions {
		if err := ValidateConditionSyntax(condition); err != nil {
			t.Errorf("ValidateConditionSyntax(%q) returned unexpected error: %v", condition, err)
		}
	}
}

func TestValidateConditionSyntaxInvalid(t *testing.T) {
	tests := []struct {
		name      string
		condition string
		want      string
	}{
		{
			name:      "screenshot single equals",
			condition: "ansible_os_family='ReadHat'",
			want:      "invalid CEL syntax at line 1, column 18; use == for equality",
		},
		{
			name:      "spaced single equals",
			condition: "a = 1",
			want:      "invalid CEL syntax at line 1, column 3; use == for equality",
		},
		{
			name:      "multiline single equals",
			condition: "a == 1\n&& b = 2",
			want:      "invalid CEL syntax at line 2, column 6; use == for equality",
		},
		{
			name:      "single equals in condition with string template braces",
			condition: "a = '{{ foo }}'",
			want:      "invalid CEL syntax at line 1, column 3; use == for equality",
		},
		{
			name:      "single equals with comment template braces",
			condition: "a = 1 // {{ foo }}",
			want:      "invalid CEL syntax at line 1, column 3; use == for equality",
		},
		{
			name:      "single equals after comment template braces",
			condition: "a == 1 // {{ foo }}\n&& b = 2",
			want:      "invalid CEL syntax at line 2, column 6; use == for equality",
		},
		{
			name:      "single equals before template placeholder",
			condition: "a = {{ value }}",
			want:      "invalid CEL syntax at line 1, column 3; use == for equality",
		},
		{
			name:      "contains with newlines, variable spacing and unicode",
			condition: "tags   contains    '构建' &&\nname  contains '状态' && x = 1",
			want:      "invalid CEL syntax at line 2, column 26; use == for equality",
		},
		{
			name:      "contains before single equals reports original column",
			condition: "tags contains 'prod' && x = 1",
			want:      "invalid CEL syntax at line 1, column 27; use == for equality",
		},
		{
			name:      "missing rhs equality",
			condition: "a ==",
			want:      "invalid CEL syntax at line 1, column 5",
		},
		{
			name:      "missing rhs not equality",
			condition: "a !=",
			want:      "invalid CEL syntax at line 1, column 5",
		},
		{
			name:      "missing rhs greater equals",
			condition: "a >=",
			want:      "invalid CEL syntax at line 1, column 5",
		},
		{
			name:      "missing rhs less equals",
			condition: "a <=",
			want:      "invalid CEL syntax at line 1, column 5",
		},
		{
			name:      "invalid after string with equals",
			condition: "a == 'x = y' &&",
			want:      "invalid CEL syntax at line 1, column 16",
		},
		{
			name:      "invalid after comment with equals",
			condition: "a == 1\n// b = 2\n&&",
			want:      "invalid CEL syntax at line 3, column 3",
		},
		{
			name:      "unclosed parenthesis",
			condition: "a == 1 && (b == 2",
			want:      "invalid CEL syntax at line 1, column 18",
		},
		{
			name:      "unterminated string",
			condition: "a == 'unterminated",
			want:      "invalid CEL syntax at line 1, column 6",
		},
		{
			name:      "unclosed template placeholder",
			condition: "{{ value",
			want:      "invalid CEL syntax at line 1, column 9; use variable names directly in CEL",
		},
		{
			name:      "multiline missing operand",
			condition: "a == 1\n&&",
			want:      "invalid CEL syntax at line 2, column 3",
		},
		{
			name:      "secret redaction",
			condition: "api_key = 'super-secret-value-123'",
			want:      "invalid CEL syntax at line 1, column 9; use == for equality",
		},
		{
			name:      "template secret redaction",
			condition: "password == 'top-secret' &&",
			want:      "invalid CEL syntax at line 1, column 28",
		},
	}

	sensitive := []string{
		"ansible_os_family", "ReadHat", "api_key", "super-secret-value-123",
		"password", "top-secret", "'unterminated",
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConditionSyntax(tt.condition)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tt.want)
			}
			if got := err.Error(); got != tt.want {
				t.Fatalf("error = %q, want %q", got, tt.want)
			}
			for _, secret := range sensitive {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked input fragment %q: %q", secret, err.Error())
				}
			}
		})
	}
}

func TestValidateConditionSyntaxEqualityHintNotFalsePositive(t *testing.T) {
	conditions := []string{
		"a ==",
		"a !=",
		"a >=",
		"a <=",
		"a == 'x = y' &&",
		"a == \"x != y >= z <= w\" &&",
		"a == 1\n// b = 2\n&&",
		"a == '''x = y\n!= >= <=''' &&",
		"a == r'x = y' &&",
		"a == '{{ x = y }}' &&",
	}
	for _, condition := range conditions {
		err := ValidateConditionSyntax(condition)
		if err == nil {
			t.Fatalf("ValidateConditionSyntax(%q) expected syntax error, got nil", condition)
		}
		if !strings.HasPrefix(err.Error(), "invalid CEL syntax at line ") {
			t.Fatalf("ValidateConditionSyntax(%q) unexpected error format: %q", condition, err.Error())
		}
		if strings.Contains(err.Error(), "use == for equality") {
			t.Fatalf("ValidateConditionSyntax(%q) unexpectedly added equality hint: %q", condition, err.Error())
		}
	}
}

func TestValidateConditionSyntaxTemplateBracesInLiteralsDoNotMaskErrors(t *testing.T) {
	tests := []struct {
		condition string
		want      string
	}{
		{
			condition: "ansible_os_family = '{{ foo }}'",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = r'{{ foo }}'",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = 1 // {{ foo }}",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = '{{' // }}",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = '''{{ foo }}'''",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = \"a \\\" {{ foo }}\"",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
		{
			condition: "ansible_os_family = '{{ foo }}'\n&& b == 1",
			want:      "invalid CEL syntax at line 1, column 19; use == for equality",
		},
	}
	for _, tt := range tests {
		err := ValidateConditionSyntax(tt.condition)
		if err == nil {
			t.Fatalf("ValidateConditionSyntax(%q) expected error %q, got nil", tt.condition, tt.want)
		}
		if err.Error() != tt.want {
			t.Fatalf("ValidateConditionSyntax(%q) error = %q, want %q", tt.condition, err.Error(), tt.want)
		}
	}
}

func TestValidateConditionSyntaxMembershipOperators(t *testing.T) {
	valid := []string{
		"tags contains 'prod'",
		"'prod' in tags",
		"tags in ['dev', 'prod']",
		"'prod' in ['dev', 'prod']",
		"tags contains 'prod' && env in ['prod', 'stage']",
		"hostvars.worker.role contains 'web'",
	}
	for _, condition := range valid {
		if err := ValidateConditionSyntax(condition); err != nil {
			t.Fatalf("ValidateConditionSyntax(%q) returned error: %v", condition, err)
		}
	}
}

func TestValidateConditionSyntaxDoesNotTouchCELCache(t *testing.T) {
	before := CELCacheStats()
	for _, condition := range []string{
		"ansible_os_family == 'RedHat'",
		"ansible_os_family = 'ReadHat'",
		"tags contains 'prod'",
		"{{ template }}",
	} {
		_ = ValidateConditionSyntax(condition)
	}
	after := CELCacheStats()
	if before != after {
		t.Fatalf("CEL cache changed during syntax validation: before=%+v after=%+v", before, after)
	}
}

func TestValidateConditionSyntaxConcurrent(t *testing.T) {
	cases := []struct {
		condition string
		want      string
	}{
		{"", ""},
		{"ansible_os_family == 'RedHat'", ""},
		{"tags contains 'prod' && env in ['prod', 'stage']", ""},
		{"[1, 2, 3].all(x, x > 0)", ""},
		{"hostvars.worker.role == 'web'", ""},
		{"ansible_os_family = '{{ foo }}'", "invalid CEL syntax at line 1, column 19; use == for equality"},
		{"a == 1\n&& b = 2", "invalid CEL syntax at line 2, column 6; use == for equality"},
		{"a == 1\n&&", "invalid CEL syntax at line 2, column 3"},
	}
	const (
		workers    = 24
		iterations = 50
	)
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				tc := cases[(worker+i)%len(cases)]
				err := ValidateConditionSyntax(tc.condition)
				got := ""
				if err != nil {
					got = err.Error()
				}
				if got != tc.want {
					errs <- "condition " + tc.condition + ": got " + got + ", want " + tc.want
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// Task controls never pass through the plugin argument template renderer.
// Keep the syntax gate consistent with EvaluateCondition for bare braces.
func TestTaskConditionTemplateSyntax(t *testing.T) {
	for _, expr := range []string{"{{ enabled }}", "{{ hostvars.worker.role }} == 'web'", "true && {{ missing }}", "{{ ok }} &&"} {
		if _, err := EvaluateCondition(expr, map[string]any{"enabled": true}); err == nil {
			t.Errorf("expected unrendered CEL control to fail at runtime: %q", expr)
		}
		if err := ValidateConditionSyntax(expr); err == nil || strings.Contains(err.Error(), expr) {
			t.Errorf("expected sanitized syntax error: %v", err)
		}
	}
}
