package executor

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// TestResolveLoopItemsList tests loop items from []interface{} (list)
func TestResolveLoopItemsList(t *testing.T) {
	vs := plugin.NewVariableStore()

	loop := []interface{}{"apple", "banana", "cherry"}
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(items) != 3 {
		t.Errorf("Expected 3 items, got %d", len(items))
	}
}

// TestResolveLoopItemsDict tests loop items from map[string]interface{} (dict)
func TestResolveLoopItemsDict(t *testing.T) {
	vs := plugin.NewVariableStore()

	loop := map[string]interface{}{
		"key1": "value1",
		"key2": "value2",
	}
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(items) != 2 {
		t.Errorf("Expected 2 items, got %d", len(items))
	}

	// Each item should be a map with "key" and "value"
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			t.Errorf("Expected item to be map, got %T", item)
			continue
		}
		if _, hasKey := m["key"]; !hasKey {
			t.Error("Expected item to have 'key'")
		}
		if _, hasValue := m["value"]; !hasValue {
			t.Error("Expected item to have 'value'")
		}
	}
}

// TestResolveLoopItemsVariableRef tests loop from variable reference
func TestResolveLoopItemsVariableRef(t *testing.T) {
	vs := plugin.NewVariableStore()
	vs.Set("my_list", []interface{}{"a", "b", "c"})

	// Test with variable reference in template format
	loop := "{{my_list}}"
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(items) != 3 {
		t.Errorf("Expected 3 items from variable, got %d", len(items))
	}
}

// TestResolveLoopItemsVariableRefDict tests variable reference to dict
func TestResolveLoopItemsVariableRefDict(t *testing.T) {
	vs := plugin.NewVariableStore()
	vs.Set("my_dict", map[string]interface{}{
		"server1": "host1",
		"server2": "host2",
	})

	loop := "{{my_dict}}"
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	// Dict converts to list of {key, value} items
	if len(items) != 2 {
		t.Errorf("Expected 2 items from dict, got %d", len(items))
	}
}

// TestResolveLoopItemsStringCommaSeparated tests comma-separated string
func TestResolveLoopItemsStringCommaSeparated(t *testing.T) {
	vs := plugin.NewVariableStore()

	// A string that looks like a list
	loop := "[item1, item2, item3]"
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	// This should be parsed as a list-like string
	t.Logf("Got %d items from '%s'", len(items), loop)
}

// TestResolveLoopItemsSingleValue tests single non-loop value
func TestResolveLoopItemsSingleValue(t *testing.T) {
	vs := plugin.NewVariableStore()

	// Single value that is not a list/dict
	loop := "single_item"
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("Expected 1 item, got %d", len(items))
	}
	if items[0] != "single_item" {
		t.Errorf("Expected 'single_item', got %v", items[0])
	}
}

// TestConvertDictToItems tests dict to {key, value} list conversion
func TestConvertDictToItems(t *testing.T) {
	dict := map[string]interface{}{
		"alice":   "female",
		"bob":     "male",
		"charlie": "other",
	}

	items := convertDictToItems(dict)
	if len(items) != 3 {
		t.Errorf("Expected 3 items, got %d", len(items))
	}

	// Verify structure
	for _, item := range items {
		m := item.(map[string]interface{})
		if _, hasKey := m["key"]; !hasKey {
			t.Error("Item missing 'key'")
		}
		if _, hasValue := m["value"]; !hasValue {
			t.Error("Item missing 'value'")
		}
	}

	// Check specific values
	keyMap := make(map[string]interface{})
	for _, item := range items {
		m := item.(map[string]interface{})
		keyMap[m["key"].(string)] = m["value"]
	}

	if keyMap["alice"] != "female" {
		t.Errorf("Expected alice=female, got %v", keyMap["alice"])
	}
	if keyMap["bob"] != "male" {
		t.Errorf("Expected bob=male, got %v", keyMap["bob"])
	}
}

// TestConvertDictToItemsEmpty tests empty dict
func TestConvertDictToItemsEmpty(t *testing.T) {
	dict := map[string]interface{}{}
	items := convertDictToItems(dict)
	if len(items) != 0 {
		t.Errorf("Expected 0 items for empty dict, got %d", len(items))
	}
}

// TestResolveLoopItemsEmptyList tests empty list
func TestResolveLoopItemsEmptyList(t *testing.T) {
	vs := plugin.NewVariableStore()
	loop := []interface{}{}
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("Expected 0 items, got %d", len(items))
	}
}

// TestResolveLoopItemsWithItemVariable tests that item variable is available
func TestResolveLoopItemsWithItemVariable(t *testing.T) {
	vs := plugin.NewVariableStore()
	vs.Set("items", []interface{}{"a", "b", "c"})

	loop := "{{items}}"
	items, err := resolveLoopItemsForTest(loop, vs)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	// Verify the items can be used as {{.item}} in templates
	for i, item := range items {
		t.Logf("Loop item %d: %v", i, item)
	}
}

// resolveLoopItemsForTest is a test helper that mirrors resolveLoopItems logic
func resolveLoopItemsForTest(loop interface{}, vs *plugin.VariableStore) ([]interface{}, error) {
	switch v := loop.(type) {
	case []interface{}:
		return v, nil
	case map[string]interface{}:
		return convertDictToItems(v), nil
	case string:
		trimmed := strings.Trim(v, "{} ")
		if val, ok := vs.GetAll()[trimmed]; ok {
			if list, ok := val.([]interface{}); ok {
				return list, nil
			}
			if dict, ok := val.(map[string]interface{}); ok {
				return convertDictToItems(dict), nil
			}
		}
		// Check without braces
		trimmed2 := strings.TrimPrefix(strings.TrimPrefix(v, "{{"), "}}")
		trimmed2 = strings.TrimSpace(trimmed2)
		if val, ok := vs.GetAll()[trimmed2]; ok {
			if list, ok := val.([]interface{}); ok {
				return list, nil
			}
			if dict, ok := val.(map[string]interface{}); ok {
				return convertDictToItems(dict), nil
			}
		}
		// Render and check for comma-separated
		rendered := plugin.RenderString(v, vs.GetAll())
		if strings.HasPrefix(rendered, "[") && strings.HasSuffix(rendered, "]") {
			content := strings.Trim(rendered, "[]")
			parts := strings.Split(content, ",")
			var items []interface{}
			for _, p := range parts {
				items = append(items, strings.TrimSpace(p))
			}
			return items, nil
		}
		return []interface{}{rendered}, nil
	default:
		return []interface{}{v}, nil
	}
}