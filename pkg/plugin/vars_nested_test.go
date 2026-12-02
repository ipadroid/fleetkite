package plugin

import (
	"testing"
)

func TestVariableStore_NestedAccess(t *testing.T) {
	vs := NewVariableStore()

	// Test 1: Simple map access
	vs.Set("user", map[string]interface{}{
		"name": "Alice",
		"age":  30,
	})

	if vs.Get("user.name") != "Alice" {
		t.Errorf("Expected 'Alice', got %v", vs.Get("user.name"))
	}

	if vs.Get("user.age") != 30 {
		t.Errorf("Expected 30, got %v", vs.Get("user.age"))
	}

	// Test 2: Nested map access
	vs.Set("config", map[string]interface{}{
		"database": map[string]interface{}{
			"host": "localhost",
			"port": 5432,
		},
	})

	if vs.Get("config.database.host") != "localhost" {
		t.Errorf("Expected 'localhost', got %v", vs.Get("config.database.host"))
	}

	if vs.Get("config.database.port") != 5432 {
		t.Errorf("Expected 5432, got %v", vs.Get("config.database.port"))
	}

	// Test 3: Array access
	vs.Set("items", []interface{}{"apple", "banana", "cherry"})

	if vs.Get("items[0]") != "apple" {
		t.Errorf("Expected 'apple', got %v", vs.Get("items[0]"))
	}

	if vs.Get("items[1]") != "banana" {
		t.Errorf("Expected 'banana', got %v", vs.Get("items[1]"))
	}

	if vs.Get("items[2]") != "cherry" {
		t.Errorf("Expected 'cherry', got %v", vs.Get("items[2]"))
	}

	// Test 4: Array of maps
	vs.Set("servers", []interface{}{
		map[string]interface{}{"ip": "192.168.1.10", "role": "web"},
		map[string]interface{}{"ip": "192.168.1.11", "role": "db"},
	})

	if vs.Get("servers[0].ip") != "192.168.1.10" {
		t.Errorf("Expected '192.168.1.10', got %v", vs.Get("servers[0].ip"))
	}

	if vs.Get("servers[1].role") != "db" {
		t.Errorf("Expected 'db', got %v", vs.Get("servers[1].role"))
	}

	// Test 5: Non-existent paths
	if vs.Get("nonexistent.path") != "" {
		t.Errorf("Expected empty string for non-existent path, got %v", vs.Get("nonexistent.path"))
	}

	if vs.Get("items[99]") != "" {
		t.Errorf("Expected empty string for out-of-bounds index, got %v", vs.Get("items[99]"))
	}
}

func TestVariableStore_RegisterResult(t *testing.T) {
	vs := NewVariableStore()

	// Simulate a result from a plugin
	result := Result{
		Status: "changed",
		Msg:    "File created successfully",
		Data: map[string]interface{}{
			"file": "/tmp/test.txt",
			"size": 1024,
		},
	}

	// Register the result
	vs.Set("cmd_result", result)

	// Test accessing registered result
	retrieved := vs.Get("cmd_result")
	if retrieved == nil {
		t.Fatal("Expected to retrieve registered result")
	}

	// Test nested access to result fields
	if vs.Get("cmd_result.status") != "changed" {
		t.Errorf("Expected status 'changed', got %v", vs.Get("cmd_result.status"))
	}

	if vs.Get("cmd_result.msg") != "File created successfully" {
		t.Errorf("Expected msg 'File created successfully', got %v", vs.Get("cmd_result.msg"))
	}

	if vs.Get("cmd_result.data.file") != "/tmp/test.txt" {
		t.Errorf("Expected file '/tmp/test.txt', got %v", vs.Get("cmd_result.data.file"))
	}

	if vs.Get("cmd_result.data.size") != 1024 {
		t.Errorf("Expected size 1024, got %v", vs.Get("cmd_result.data.size"))
	}
}

func TestVariableStore_ParsePath(t *testing.T) {
	vs := NewVariableStore()

	tests := []struct {
		path     string
		expected []string
	}{
		{"simple", []string{"simple"}},
		{"user.name", []string{"user", "name"}},
		{"config.db.host", []string{"config", "db", "host"}},
		{"items[0]", []string{"items", "[0]"}},
		{"servers[1].ip", []string{"servers", "[1]", "ip"}},
		{"data.items[2].name", []string{"data", "items", "[2]", "name"}},
	}

	for _, tt := range tests {
		result := vs.parsePath(tt.path)
		if len(result) != len(tt.expected) {
			t.Errorf("parsePath(%s): length mismatch, got %d, expected %d", tt.path, len(result), len(tt.expected))
			continue
		}
		for i, part := range result {
			if part != tt.expected[i] {
				t.Errorf("parsePath(%s)[%d]: got %s, expected %s", tt.path, i, part, tt.expected[i])
			}
		}
	}
}
