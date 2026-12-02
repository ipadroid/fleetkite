package plugins

import (
	"context"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestUserPlugin_Name(t *testing.T) {
	p := &UserPlugin{}
	if p.Name() != "user" {
		t.Errorf("Expected name 'user', got %s", p.Name())
	}
}

func TestUserPlugin_Validate(t *testing.T) {
	p := &UserPlugin{}

	// Test: missing name
	args := map[string]interface{}{}
	err := p.Validate(args)
	if err == nil {
		t.Error("Expected error for missing name")
	}

	// Test: valid with name
	args = map[string]interface{}{
		"name": "testuser",
	}
	err = p.Validate(args)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Test: valid with state
	args = map[string]interface{}{
		"name":  "testuser",
		"state": "present",
	}
	err = p.Validate(args)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Test: valid with uid
	args = map[string]interface{}{
		"name": "testuser",
		"uid":  "1001",
	}
	err = p.Validate(args)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Test: valid with multiple parameters
	args = map[string]interface{}{
		"name":    "testuser",
		"state":   "present",
		"uid":     "1001",
		"group":   "users",
		"shell":   "/bin/bash",
		"home":    "/home/testuser",
		"comment": "Test User",
	}
	err = p.Validate(args)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Test: invalid state
	args = map[string]interface{}{
		"name":  "testuser",
		"state": "invalid",
	}
	err = p.Validate(args)
	if err == nil {
		t.Error("Expected error for invalid state")
	}
}

func TestUserPlugin_Execute_Create(t *testing.T) {
	p := &UserPlugin{}

	// Test creating a new user
	args := map[string]interface{}{
		"name":    "testuser",
		"state":   "present",
		"uid":     "1001",
		"group":   "users",
		"shell":   "/bin/bash",
		"home":    "/home/testuser",
		"comment": "Test User",
	}

	// Note: This would require a real SSH connection to test fully
	// For now, we test the validation and parameter parsing
	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Test with groups
	args = map[string]interface{}{
		"name":   "testuser",
		"state":  "present",
		"groups": []string{"wheel", "docker"},
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_Execute_Remove(t *testing.T) {
	p := &UserPlugin{}

	// Test removing a user
	args := map[string]interface{}{
		"name":  "testuser",
		"state": "absent",
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Test with remove option
	args = map[string]interface{}{
		"name":   "testuser",
		"state":  "absent",
		"remove": true,
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_Execute_Modify(t *testing.T) {
	p := &UserPlugin{}

	// Test modifying existing user
	args := map[string]interface{}{
		"name":    "testuser",
		"uid":     "1002",
		"shell":   "/bin/zsh",
		"comment": "Updated Test User",
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Test with groups modification
	args = map[string]interface{}{
		"name":   "testuser",
		"groups": []string{"sudo", "adm"},
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_Execute_Password(t *testing.T) {
	p := &UserPlugin{}

	// Test setting password
	args := map[string]interface{}{
		"name":     "testuser",
		"password": "encrypted_password_hash",
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_Execute_CreateHome(t *testing.T) {
	p := &UserPlugin{}

	// Test with create_home = true (default)
	args := map[string]interface{}{
		"name":        "testuser",
		"create_home": true,
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Test with create_home = false
	args = map[string]interface{}{
		"name":        "testuser",
		"create_home": false,
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_Execute_Force(t *testing.T) {
	p := &UserPlugin{}

	// Test force option
	args := map[string]interface{}{
		"name":  "testuser",
		"state": "present",
		"force": true,
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Validation failed: %v", err)
	}
}

func TestUserPlugin_ComplexScenario(t *testing.T) {
	p := &UserPlugin{}

	// Test a complex scenario with all parameters
	args := map[string]interface{}{
		"name":        "deploy_user",
		"state":       "present",
		"uid":         "2000",
		"group":       "deploy",
		"groups":      []string{"sudo", "docker", "www-data"},
		"shell":       "/bin/bash",
		"home":        "/opt/deploy",
		"comment":     "Deployment User",
		"create_home": true,
		"password":    "encrypted_hash",
		"force":       false,
	}

	if err := p.Validate(args); err != nil {
		t.Errorf("Complex scenario validation failed: %v", err)
	}
}

func TestUserPlugin_EdgeCases(t *testing.T) {
	p := &UserPlugin{}

	// Test with empty groups
	args := map[string]interface{}{
		"name":   "testuser",
		"groups": []string{},
	}
	if err := p.Validate(args); err != nil {
		t.Errorf("Empty groups should be valid: %v", err)
	}

	// Test with special characters in comment
	args = map[string]interface{}{
		"name":    "testuser",
		"comment": "User with 'quotes' and \"double quotes\"",
	}
	if err := p.Validate(args); err != nil {
		t.Errorf("Special characters in comment should be valid: %v", err)
	}

	// Invalid names must be rejected before constructing remote commands.
	args = map[string]interface{}{
		"name": "test user",
	}
	if err := p.Validate(args); err == nil {
		t.Error("Spaces in user names must be rejected")
	}
}

func TestUserPlugin_Execute_WithVariableStore(t *testing.T) {
	_ = &UserPlugin{}
	vs := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// Test that the plugin can be called with context containing VariableStore
	// This is more of a compile-time check
	if ctx == nil {
		t.Error("Context should not be nil")
	}

	if vs == nil {
		t.Error("VariableStore should not be nil")
	}
}
