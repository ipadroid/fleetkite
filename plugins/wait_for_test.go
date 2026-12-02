package plugins

import (
	"testing"
)

func TestWaitForPlugin_Name(t *testing.T) {
	p := &WaitForPlugin{}
	if p.Name() != "wait_for" {
		t.Errorf("Expected name 'wait_for', got '%s'", p.Name())
	}
}

func TestWaitForPlugin_Validate(t *testing.T) {
	p := &WaitForPlugin{}

	// Test with no required parameters
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require at least one of port, path, or host")
	}

	// Test with port
	err = p.Validate(map[string]interface{}{"port": 8080})
	if err != nil {
		t.Errorf("Valid port should pass, got error: %v", err)
	}

	// Test with path
	err = p.Validate(map[string]interface{}{"path": "/tmp/test"})
	if err != nil {
		t.Errorf("Valid path should pass, got error: %v", err)
	}

	// Test with host
	err = p.Validate(map[string]interface{}{"host": "example.com"})
	if err != nil {
		t.Errorf("Valid host should pass, got error: %v", err)
	}

	// Test with negative timeout
	err = p.Validate(map[string]interface{}{"port": 8080, "timeout": -1})
	if err == nil {
		t.Error("Negative timeout should fail validation")
	}

	// Test with zero timeout (should be valid)
	err = p.Validate(map[string]interface{}{"port": 8080, "timeout": 0})
	if err != nil {
		t.Errorf("Zero timeout should be valid, got error: %v", err)
	}
}

func TestWaitForPlugin_Validate_WithVariables(t *testing.T) {
	p := &WaitForPlugin{}

	// Test with variable in path
	err := p.Validate(map[string]interface{}{
		"path":    "{{.log_path}}",
		"timeout": 60,
	})
	if err != nil {
		t.Errorf("Path with variable should be valid, got error: %v", err)
	}
}
