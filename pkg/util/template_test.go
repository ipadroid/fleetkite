package util

import (
	"strings"
	"testing"
)

func TestRenderTemplateSecure(t *testing.T) {
	tests := []struct {
		name           string
		template       string
		data           map[string]interface{}
		secureResolver func(string) string
		expected       string
	}{
		{
			name:     "Normal template rendering",
			template: "Hello {{.name}}",
			data:     map[string]interface{}{"name": "World"},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "Hello World",
		},
		{
			name:     "Multiple variables",
			template: "{{.user}}@{{.ip}}",
			data:     map[string]interface{}{"user": "admin", "ip": "192.168.1.1"},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "admin@192.168.1.1",
		},
		{
			name:     "Secure resolver for sensitive data",
			template: "Password: {{.password}}",
			data:     map[string]interface{}{"password": "secret123"},
			secureResolver: func(key string) string {
				if key == "password" {
					return "actual_secret"
				}
				return ""
			},
			expected: "Password: actual_secret",
		},
		{
			name:     "Missing variable",
			template: "Value: {{.missing}}",
			data:     map[string]interface{}{"other": "value"},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "Value: {{.missing}}",
		},
		{
			name:     "Empty template",
			template: "",
			data:     map[string]interface{}{},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "",
		},
		{
			name:     "Template with no variables",
			template: "Plain text without variables",
			data:     map[string]interface{}{},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "Plain text without variables",
		},
		{
			name:     "Nested data access",
			template: "{{.server.ip}}:{{.server.port}}",
			data:     map[string]interface{}{"server": map[string]interface{}{"ip": "10.0.0.1", "port": 22}},
			secureResolver: func(key string) string {
				return ""
			},
			expected: "10.0.0.1:22",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderTemplateSecure(tt.template, tt.data, tt.secureResolver)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestRenderTemplateSecure_InjectionPrevention(t *testing.T) {
	tests := []struct {
		name     string
		template string
		data     map[string]interface{}
		resolver func(string) string
		expected string
	}{
		{
			name:     "Prevent template injection via data - data value contains template syntax",
			template: "{{.malicious}}",
			data:     map[string]interface{}{"malicious": "{{.secret}}"},
			resolver: func(key string) string {
				if key == "secret" {
					return "HACKED"
				}
				return ""
			},
			// The value {{.secret}} is escaped to \{\{.secret\}\} to prevent injection
			expected: "\\{\\{.secret\\}\\}",
		},
		{
			name:     "Complex injection attempt - data contains template syntax",
			template: "{{.user}}",
			data:     map[string]interface{}{"user": "{{range .items}}{{.}}{{end}}"},
			resolver: func(key string) string {
				return ""
			},
			// The value is escaped
			expected: "\\{\\{range .items\\}\\}\\{\\{.\\}\\}\\{\\{end\\}\\}",
		},
		{
			name:     "Secure resolver returns value with template syntax",
			template: "Value: {{.test}}",
			data:     map[string]interface{}{"test": "data"},
			resolver: func(key string) string {
				if key == "test" {
					return "{{.injected}}"
				}
				return ""
			},
			// Resolver value is escaped
			expected: "Value: \\{\\{.injected\\}\\}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderTemplateSecure(tt.template, tt.data, tt.resolver)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestRenderTemplateSecure_SensitiveData(t *testing.T) {
	// Test that sensitive data is properly handled through the resolver
	template := "User: {{.username}}, Pass: {{.password}}, Token: {{.api_key}}"
	data := map[string]interface{}{
		"username": "admin",
		"password": "secret123",
		"api_key":  "key456",
	}

	resolver := func(key string) string {
		switch key {
		case "password":
			return "MASKED_PASSWORD"
		case "api_key":
			return "MASKED_KEY"
		default:
			return ""
		}
	}

	result := RenderTemplateSecure(template, data, resolver)

	// Should contain normal data
	if !strings.Contains(result, "User: admin") {
		t.Errorf("Expected normal data to be rendered")
	}

	// Should contain masked sensitive data (note: result has escaped braces)
	expected := "User: admin, Pass: MASKED_PASSWORD, Token: MASKED_KEY"
	if result != expected {
		t.Errorf("Expected '%s', got '%s'", expected, result)
	}

	// Should NOT contain actual sensitive data
	if strings.Contains(result, "secret123") {
		t.Errorf("Actual password should not appear in output")
	}
	if strings.Contains(result, "key456") {
		t.Errorf("Actual API key should not appear in output")
	}
}

func TestRenderTemplateSecure_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		template string
		data     map[string]interface{}
		resolver func(string) string
		expected string
	}{
		{
			name:     "Nil data",
			template: "test",
			data:     nil,
			resolver: func(key string) string { return "" },
			expected: "test",
		},
		{
			name:     "Empty resolver",
			template: "{{.value}}",
			data:     map[string]interface{}{"value": "test"},
			resolver: nil,
			expected: "test",
		},
		{
			name:     "Special characters in values",
			template: "{{.value}}",
			data:     map[string]interface{}{"value": "test@#$%^&*()"},
			resolver: func(key string) string { return "" },
			expected: "test@#$%^&*()",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderTemplateSecure(tt.template, tt.data, tt.resolver)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestLiveSecureResolverPreservesFilters(t *testing.T) {
	result := RenderTemplateSecure("{{app_name | upper}}", map[string]interface{}{"app_name": "masked"}, func(key string) string {
		if key == "app_name" {
			return "demo"
		}
		return ""
	})
	if result != "DEMO" {
		t.Fatalf("secure resolver skipped filter: %q", result)
	}
}
