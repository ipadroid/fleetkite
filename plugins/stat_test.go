package plugins

import (
	"testing"
)

func TestStatPlugin_Name(t *testing.T) {
	p := &StatPlugin{}
	if p.Name() != "stat" {
		t.Errorf("Expected name 'stat', got '%s'", p.Name())
	}
}

func TestStatPlugin_Validate(t *testing.T) {
	p := &StatPlugin{}

	// Test without path
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require path parameter")
	}

	// Test with empty path
	err = p.Validate(map[string]interface{}{"path": ""})
	if err == nil {
		t.Error("Should reject empty path")
	}

	// Test with relative path
	err = p.Validate(map[string]interface{}{"path": "relative/path"})
	if err == nil {
		t.Error("Should reject relative path")
	}

	// Test with absolute path
	err = p.Validate(map[string]interface{}{"path": "/absolute/path"})
	if err != nil {
		t.Errorf("Absolute path should be valid, got error: %v", err)
	}

	// Test with home directory path
	err = p.Validate(map[string]interface{}{"path": "~/home/path"})
	if err != nil {
		t.Errorf("Home directory path should be valid, got error: %v", err)
	}

	// Test with variable in path
	err = p.Validate(map[string]interface{}{"path": "{{.log_path}}"})
	if err != nil {
		t.Errorf("Path with variable should be valid, got error: %v", err)
	}
}

func TestStatPlugin_Validate_WithOptionalParams(t *testing.T) {
	p := &StatPlugin{}

	// Test with all optional parameters
	err := p.Validate(map[string]interface{}{
		"path":         "/tmp/test",
		"get_checksum": true,
		"get_md5":      true,
		"follow":       true,
	})

	if err != nil {
		t.Errorf("Valid with all params should pass, got error: %v", err)
	}
}
