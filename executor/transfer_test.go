package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRemotePath(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "Valid absolute path",
			path:        "/etc/config/app.conf",
			expectError: false,
		},
		{
			name:        "Valid root path",
			path:        "/file.txt",
			expectError: false,
		},
		{
			name:        "Path traversal with ..",
			path:        "/etc/../etc/passwd",
			expectError: true,
			errorMsg:    "path traversal",
		},
		{
			name:        "Direct path traversal",
			path:        "../../etc/passwd",
			expectError: true,
			errorMsg:    "path traversal",
		},
		{
			name:        "Relative path",
			path:        "relative/file.txt",
			expectError: true,
			errorMsg:    "absolute",
		},
		{
			name:        "Hidden file in root",
			path:        "/.hidden",
			expectError: false,
		},
		{
			name:        "Hidden file in subdirectory",
			path:        "/etc/.hidden",
			expectError: true,
			errorMsg:    "hidden files",
		},
		{
			name:        "Complex path with multiple traversals",
			path:        "/var/../../../etc/shadow",
			expectError: true,
			errorMsg:    "path traversal",
		},
		{
			name:        "Empty path",
			path:        "",
			expectError: true,
			errorMsg:    "empty",
		},
		{
			name:        "Path with spaces",
			path:        "/tmp/my file.txt",
			expectError: false,
		},
		{
			name:        "Path with special chars",
			path:        "/tmp/file-name_123.txt",
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRemotePath(tt.path)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error for path %s, got nil", tt.path)
					return
				}
				if tt.errorMsg != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.errorMsg)) {
					t.Errorf("Expected error containing '%s', got: %v", tt.errorMsg, err)
				}
			} else {
				if err != nil {
					t.Errorf("Expected no error for path %s, got: %v", tt.path, err)
				}
			}
		})
	}
}

func TestValidateRemotePath_Security(t *testing.T) {
	// Test various encoding attempts
	encodingTests := []string{
		"/etc/%2e%2e/etc/passwd",      // URL encoding
		"/etc/..%2fetc/passwd",        // Partial encoding
		"/var/..%2F..%2Fetc%2Fshadow", // Full encoding
	}

	for _, path := range encodingTests {
		t.Run("Encoding: "+path, func(t *testing.T) {
			err := validateRemotePath(path)
			if err == nil {
				t.Errorf("Expected error for encoded path %s, got nil", path)
			}
		})
	}
}

func TestTransferFile_Validation(t *testing.T) {
	// Create a temporary local file
	tmpDir := t.TempDir()
	localFile := filepath.Join(tmpDir, "test.txt")
	if err := os.WriteFile(localFile, []byte("test content"), 0644); err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}

	// Test invalid remote paths
	invalidPaths := []string{
		"relative/path.txt",
		"../etc/passwd",
		"/etc/../../../tmp/exploit",
	}

	// We can't fully test TransferFile without a real SSH connection,
	// but we can test the path validation that happens first
	for _, remotePath := range invalidPaths {
		t.Run("Invalid path: "+remotePath, func(t *testing.T) {
			// The validation happens inside TransferFile, but we can test the helper directly
			err := validateRemotePath(remotePath)
			if err == nil {
				t.Errorf("Expected error for invalid remote path %s", remotePath)
			}
		})
	}
}

func TestTransferFile_LocalValidation(t *testing.T) {
	// We can't test the full function without SSH, but we can verify
	// the helper function works correctly
	err := validateRemotePath("/valid/absolute/path.txt")
	if err != nil {
		t.Errorf("Valid path should not error: %v", err)
	}

	// Verify the validation catches path traversal before any file operations
	traversalPaths := []string{
		"../escape",
		"/var/../../etc/passwd",
		"/etc/..",
	}

	for _, path := range traversalPaths {
		if validateRemotePath(path) == nil {
			t.Errorf("Path traversal should be blocked: %s", path)
		}
	}
}
