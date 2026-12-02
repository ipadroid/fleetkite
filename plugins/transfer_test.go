package plugins

import (
	"testing"
)

func TestTransferPlugin_Validate_Direction(t *testing.T) {
	plugin := &TransferPlugin{}

	tests := []struct {
		name        string
		args        map[string]interface{}
		expectError bool
		errorMsg    string
	}{
		{
			name: "Valid upload direction",
			args: map[string]interface{}{
				"local_path":  "/tmp/local.txt",
				"remote_path": "/tmp/remote.txt",
				"direction":   "upload",
			},
			expectError: false,
		},
		{
			name: "Valid download direction",
			args: map[string]interface{}{
				"local_path":  "/tmp/local.txt",
				"remote_path": "/tmp/remote.txt",
				"direction":   "download",
			},
			expectError: false,
		},
		{
			name: "No direction specified (default upload)",
			args: map[string]interface{}{
				"local_path":  "/tmp/local.txt",
				"remote_path": "/tmp/remote.txt",
			},
			expectError: false,
		},
		{
			name: "Invalid direction",
			args: map[string]interface{}{
				"local_path":  "/tmp/local.txt",
				"remote_path": "/tmp/remote.txt",
				"direction":   "invalid",
			},
			expectError: true,
			errorMsg:    "direction must be either",
		},
		{
			name: "Missing local_path",
			args: map[string]interface{}{
				"remote_path": "/tmp/remote.txt",
				"direction":   "upload",
			},
			expectError: true,
			errorMsg:    "local_path is required",
		},
		{
			name: "Missing remote_path",
			args: map[string]interface{}{
				"local_path": "/tmp/local.txt",
				"direction":  "upload",
			},
			expectError: true,
			errorMsg:    "remote_path is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := plugin.Validate(tt.args)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errorMsg != "" && !contains(err.Error(), tt.errorMsg) {
					t.Errorf("Expected error containing '%s', got: %v", tt.errorMsg, err)
				}
			} else {
				if err != nil {
					t.Errorf("Expected no error, got: %v", err)
				}
			}
		})
	}
}

func TestTransferPlugin_Name(t *testing.T) {
	plugin := &TransferPlugin{}
	if plugin.Name() != "transfer_file" {
		t.Errorf("Expected name 'transfer_file', got '%s'", plugin.Name())
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}