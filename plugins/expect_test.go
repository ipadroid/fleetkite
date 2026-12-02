package plugins

import (
	"testing"
)

func TestExpectPlugin_Name(t *testing.T) {
	p := &ExpectPlugin{}
	if p.Name() != "expect" {
		t.Errorf("Expected name 'expect', got '%s'", p.Name())
	}
}

func TestExpectPlugin_Validate(t *testing.T) {
	p := &ExpectPlugin{}

	// Test without command
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require command parameter")
	}

	// Test without responses
	err = p.Validate(map[string]interface{}{"command": "sudo whoami"})
	if err == nil {
		t.Error("Should require responses parameter")
	}

	// Test with invalid responses type
	err = p.Validate(map[string]interface{}{
		"command":   "sudo whoami",
		"responses": "not a map",
	})
	if err == nil {
		t.Error("Should reject non-map responses")
	}

	// Test with valid parameters
	err = p.Validate(map[string]interface{}{
		"command": "sudo whoami",
		"responses": map[string]interface{}{
			"\\[Pp\\]assword:": "mypassword",
		},
	})
	if err != nil {
		t.Errorf("Valid parameters should pass, got error: %v", err)
	}
}

func TestExpectPlugin_Validate_WithOptionalParams(t *testing.T) {
	p := &ExpectPlugin{}

	err := p.Validate(map[string]interface{}{
		"command":     "sudo whoami",
		"responses":   map[string]interface{}{"password:": "pass"},
		"timeout":     30,
		"end_prompt":  "#\\s*$",
		"chdir":       "/tmp",
		"output_var":  "output",
	})

	if err != nil {
		t.Errorf("All valid params should pass, got error: %v", err)
	}
}
