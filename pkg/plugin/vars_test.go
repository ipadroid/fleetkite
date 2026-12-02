package plugin

import (
	"testing"
)

func TestVariableStore_SetAndGet(t *testing.T) {
	vs := NewVariableStore()

	// Test setting and getting normal variables
	vs.Set("username", "admin")
	vs.Set("server_ip", "192.168.1.1")

	if vs.Get("username") != "admin" {
		t.Errorf("Expected username to be 'admin', got '%s'", vs.Get("username"))
	}

	if vs.Get("server_ip") != "192.168.1.1" {
		t.Errorf("Expected server_ip to be '192.168.1.1', got '%s'", vs.Get("server_ip"))
	}

	// Test getting non-existent variable
	if vs.Get("nonexistent") != "" {
		t.Errorf("Expected empty string for non-existent variable")
	}
}

func TestVariableStore_SensitiveData(t *testing.T) {
	vs := NewVariableStore()

	// Set sensitive data
	vs.SetSensitive("password", "secret123")
	vs.SetSensitive("api_key", "key456")
	vs.Set("username", "admin")

	// Test GetSensitive
	if val, exists := vs.GetSensitive("password"); !exists || val != "secret123" {
		t.Errorf("Expected to retrieve sensitive password")
	}

	if val, exists := vs.GetSensitive("api_key"); !exists || val != "key456" {
		t.Errorf("Expected to retrieve sensitive api_key")
	}

	// Test that regular Get doesn't return sensitive data
	if vs.Get("password") != "" {
		t.Errorf("Regular Get should not return sensitive data")
	}

	// Test non-existent sensitive key
	if _, exists := vs.GetSensitive("nonexistent"); exists {
		t.Errorf("Non-existent sensitive key should not exist")
	}
}

func TestVariableStore_GetAllForTemplate(t *testing.T) {
	vs := NewVariableStore()

	// Set normal and sensitive data
	vs.Set("username", "admin")
	vs.Set("ip", "192.168.1.1")
	vs.SetSensitive("password", "secret123")
	vs.SetSensitive("api_key", "key456")

	result := vs.GetAllForTemplate()

	// Normal data should be present
	if result["username"] != "admin" {
		t.Errorf("Expected username in template data")
	}
	if result["ip"] != "192.168.1.1" {
		t.Errorf("Expected ip in template data")
	}

	// Sensitive data should be masked
	if result["password"] != "***MASKED***" {
		t.Errorf("Expected password to be masked in template data, got: %v", result["password"])
	}
	if result["api_key"] != "***MASKED***" {
		t.Errorf("Expected api_key to be masked in template data, got: %v", result["api_key"])
	}
}

func TestVariableStore_GetAllForLogging(t *testing.T) {
	vs := NewVariableStore()

	vs.Set("username", "admin")
	vs.SetSensitive("password", "secret123")
	vs.SetSensitive("root_password", "root_secret")

	result := vs.GetAllForLogging()

	// All keys should be present
	if result["username"] != "admin" {
		t.Errorf("Expected username in logging data")
	}

	// Sensitive values should be masked
	if result["password"] != "***MASKED***" {
		t.Errorf("Expected password to be masked in logging")
	}
	if result["root_password"] != "***MASKED***" {
		t.Errorf("Expected root_password to be masked in logging")
	}
}

func TestMaskSensitiveData(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		value    string
		expected string
	}{
		{
			name:     "Password key",
			key:      "password",
			value:    "secret123",
			expected: "***MASKED***",
		},
		{
			name:     "Root password key",
			key:      "root_password",
			value:    "root_secret",
			expected: "***MASKED***",
		},
		{
			name:     "API key",
			key:      "api_key",
			value:    "key456",
			expected: "***MASKED***",
		},
		{
			name:     "Token",
			key:      "token",
			value:    "token123",
			expected: "***MASKED***",
		},
		{
			name:     "Secret",
			key:      "secret",
			value:    "my_secret",
			expected: "***MASKED***",
		},
		{
			name:     "Private key",
			key:      "private_key",
			value:    "-----BEGIN PRIVATE KEY-----",
			expected: "***MASKED***",
		},
		{
			name:     "Auth",
			key:      "auth",
			value:    "Bearer token",
			expected: "***MASKED***",
		},
		{
			name:     "Normal variable",
			key:      "username",
			value:    "admin",
			expected: "admin",
		},
		{
			name:     "IP address",
			key:      "ip",
			value:    "192.168.1.1",
			expected: "192.168.1.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := MaskSensitiveData(tt.key, tt.value)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestSensitiveKeys_Detection(t *testing.T) {
	// Verify all sensitive keys are properly detected
	sensitiveKeys := []string{
		"password",
		"root_password",
		"secret",
		"api_key",
		"token",
		"private_key",
		"auth",
	}

	for _, key := range sensitiveKeys {
		t.Run("Sensitive: "+key, func(t *testing.T) {
			result := MaskSensitiveData(key, "test_value")
			if result != "***MASKED***" {
				t.Errorf("Key '%s' should be masked, got: %s", key, result)
			}
		})
	}

	// Verify non-sensitive keys are not masked
	normalKeys := []string{
		"username",
		"ip",
		"port",
		"hostname",
		"directory",
		"file",
	}

	for _, key := range normalKeys {
		t.Run("Normal: "+key, func(t *testing.T) {
			result := MaskSensitiveData(key, "test_value")
			if result != "test_value" {
				t.Errorf("Key '%s' should not be masked, got: %s", key, result)
			}
		})
	}
}

func TestVariableStore_ConcurrentAccess(t *testing.T) {
	vs := NewVariableStore()

	// Test concurrent writes
	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(id int) {
			vs.Set("var", "value")
			vs.SetSensitive("pass", "secret")
			vs.Get("var")
			vs.GetSensitive("pass")
			done <- true
		}(i)
	}

	// Wait for all goroutines
	for i := 0; i < 10; i++ {
		<-done
	}

	// Verify data integrity
	if vs.Get("var") != "value" {
		t.Errorf("Concurrent access corrupted data")
	}
	if val, exists := vs.GetSensitive("pass"); !exists || val != "secret" {
		t.Errorf("Concurrent access corrupted sensitive data")
	}
}

func TestVariableStore_EmptyStore(t *testing.T) {
	vs := NewVariableStore()

	// Test empty store operations
	if vs.Get("nonexistent") != "" {
		t.Errorf("Empty store should return empty string")
	}

	if _, exists := vs.GetSensitive("nonexistent"); exists {
		t.Errorf("Empty store should not find sensitive data")
	}

	templateData := vs.GetAllForTemplate()
	if len(templateData) != 0 {
		t.Errorf("Empty store should return empty template data")
	}

	loggingData := vs.GetAllForLogging()
	if len(loggingData) != 0 {
		t.Errorf("Empty store should return empty logging data")
	}
}

func TestVariableStore_CaseSensitivity(t *testing.T) {
	vs := NewVariableStore()

	// Test that key storage is case-sensitive
	vs.Set("Password", "upper_case")
	vs.Set("password", "lower_case")
	vs.SetSensitive("API_KEY", "upper_sensitive")
	vs.SetSensitive("api_key", "lower_sensitive")

	// Get() masks sensitive key names using case-insensitive matching
	// Both "password" and "Password" are masked because "password" is in SensitiveKeys
	if vs.Get("password") != "" {
		t.Errorf("Expected 'password' to be masked, got: %v", vs.Get("password"))
	}
	if vs.Get("Password") != "" {
		t.Errorf("Expected 'Password' to be masked, got: %v", vs.Get("Password"))
	}

	// GetSensitive() should return raw values regardless of masking
	if val, _ := vs.GetSensitive("password"); val != "lower_case" {
		t.Errorf("GetSensitive should return raw value for 'password', got: %v", val)
	}
	if val, _ := vs.GetSensitive("Password"); val != "upper_case" {
		t.Errorf("GetSensitive should return raw value for 'Password', got: %v", val)
	}

	// API_KEY and api_key are both sensitive
	if vs.Get("API_KEY") != "" {
		t.Errorf("Expected 'API_KEY' to be masked")
	}
	if vs.Get("api_key") != "" {
		t.Errorf("Expected 'api_key' to be masked")
	}

	// Non-sensitive keys should work normally
	vs.Set("username", "admin")
	if vs.Get("username") != "admin" {
		t.Errorf("Expected 'username' to be visible")
	}
}
