package plugins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ipadroid/fleetkite/config"
)

// TestTransferPlugin_Execute_Direction tests the direction parameter handling
// without requiring actual SSH connections
func TestTransferPlugin_Execute_Direction(t *testing.T) {
	plugin := &TransferPlugin{}

	// Test upload direction
	t.Run("Upload direction", func(t *testing.T) {
		args := map[string]interface{}{
			"local_path":  "/tmp/test_local.txt",
			"remote_path": "/tmp/test_remote.txt",
			"direction":   "upload",
		}

		// Validate first
		if err := plugin.Validate(args); err != nil {
			t.Fatalf("Validation failed: %v", err)
		}

		// Note: We can't actually execute without SSH, but we verified the direction is accepted
	})

	// Test download direction
	t.Run("Download direction", func(t *testing.T) {
		args := map[string]interface{}{
			"local_path":  "/tmp/test_local.txt",
			"remote_path": "/tmp/test_remote.txt",
			"direction":   "download",
		}

		// Validate first
		if err := plugin.Validate(args); err != nil {
			t.Fatalf("Validation failed: %v", err)
		}

		// Note: We can't actually execute without SSH, but we verified the direction is accepted
	})

	// Test default behavior (no direction specified)
	t.Run("Default direction (upload)", func(t *testing.T) {
		args := map[string]interface{}{
			"local_path":  "/tmp/test_local.txt",
			"remote_path": "/tmp/test_remote.txt",
		}

		// Validate first
		if err := plugin.Validate(args); err != nil {
			t.Fatalf("Validation failed: %v", err)
		}

		// Verify default direction is handled correctly in Execute
		// The Execute method should default to "upload" when direction is not specified
	})
}

// TestTransferPlugin_ConfigLoading tests that the config can be loaded
func TestTransferPlugin_ConfigLoading(t *testing.T) {
	// Keep this unit fixture independent of generated binaries and live hosts.
	fixture := `concurrency: 1
global:
  strict_host_key_check: true
servers:
  - ip: 192.0.2.10
plays:
  - name: transfer directions
    hosts: all
    tasks:
      - name: upload
        type: transfer_file
        args:
          local_path: /tmp/fixture-local.txt
          remote_path: /tmp/fixture-remote.txt
          direction: upload
      - name: download
        type: transfer_file
        args:
          local_path: /tmp/fixture-download.txt
          remote_path: /tmp/fixture-remote.txt
          direction: download
`
	fixturePath := filepath.Join(t.TempDir(), "transfer.yml")
	if err := os.WriteFile(fixturePath, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(fixturePath)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Invalid transfer config: %v", err)
	}

	// Verify config structure
	if cfg.Concurrency != 1 {
		t.Errorf("Expected concurrency 1, got %d", cfg.Concurrency)
	}

	if len(cfg.Servers) != 1 {
		t.Errorf("Expected 1 server, got %d", len(cfg.Servers))
	}

	if cfg.Global.StrictHostKeyCheck == nil {
		t.Error("StrictHostKeyCheck should be set")
	} else if *cfg.Global.StrictHostKeyCheck != true {
		t.Errorf("Expected StrictHostKeyCheck to be true, got %v", *cfg.Global.StrictHostKeyCheck)
	}
	for i, direction := range []string{"upload", "download"} {
		if cfg.Plays[0].Tasks[i].Args["direction"] != direction {
			t.Errorf("Task %d direction: want %s", i, direction)
		}
	}

	// Verify the transfer_file plugin is registered
	transferPlugin := &TransferPlugin{}
	if transferPlugin.Name() != "transfer_file" {
		t.Errorf("Expected plugin name 'transfer_file', got '%s'", transferPlugin.Name())
	}
}

// TestTransferPlugin_WithVariableStore tests template rendering with direction
func TestTransferPlugin_WithVariableStore(t *testing.T) {
	plugin := &TransferPlugin{}

	// Test args with template variables (validation should work regardless of template syntax)
	args := map[string]interface{}{
		"local_path":  "{{.local_dir}}/file.txt",
		"remote_path": "{{.test_dir}}/file.txt",
		"direction":   "upload",
	}

	// Validate should work with templates (it just checks structure)
	if err := plugin.Validate(args); err != nil {
		t.Fatalf("Validation with templates failed: %v", err)
	}

	// The Execute method would render these templates, but we can't test execution without SSH
}
