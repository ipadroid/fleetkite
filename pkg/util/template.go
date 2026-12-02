package util

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

var valueTemplate = regexp.MustCompile(`\{\{\s*([^}]+?)\s*\}\}`)

// RenderTemplate replaces template variables with actual values, supporting dot notation for nested maps.
func RenderTemplate(template string, data map[string]interface{}) string {
	return valueTemplate.ReplaceAllStringFunc(template, func(match string) string {
		// Extract content between {{ and }}
		content := strings.Trim(match, "{} ")
		content = strings.TrimSpace(content)

		// Handle filters: variable | filter('arg')
		parts := strings.Split(content, "|")
		variable := strings.TrimSpace(parts[0])

		// Get the base value
		val := resolveValue(variable, data)

		// Apply filters if any (even if val is nil, some filters like default can handle it)
		if len(parts) > 1 {
			for i := 1; i < len(parts); i++ {
				filter := strings.TrimSpace(parts[i])
				val = applyFilter(val, filter)
			}
		}

		// If no filters or still nil after filters, return original or nil
		if val == nil {
			return match // Keep original if not found and no filter handled it
		}

		return fmt.Sprintf("%v", val)
	})
}

// applyFilter applies a simple filter to a value
func applyFilter(value interface{}, filter string) interface{} {
	// Handle default('arg') filter
	if strings.HasPrefix(filter, "default(") {
		// Extract argument
		start := strings.Index(filter, "'")
		end := strings.LastIndex(filter, "'")
		if start != -1 && end != -1 && end > start {
			defaultVal := filter[start+1 : end]
			// If value is empty or nil, use default
			if value == nil || value == "" {
				return defaultVal
			}
			// Check if value is a string that's empty
			if str, ok := value.(string); ok && str == "" {
				return defaultVal
			}
		}
		return value
	}

	// Handle map(attribute='key') filter for arrays of maps
	if strings.HasPrefix(filter, "map(attribute=") {
		start := strings.Index(filter, "'")
		end := strings.LastIndex(filter, "'")
		if start != -1 && end != -1 && end > start {
			attr := filter[start+1 : end]
			// Apply to slice
			if slice, ok := value.([]interface{}); ok {
				result := make([]interface{}, len(slice))
				for i, item := range slice {
					if m, ok := item.(map[string]interface{}); ok {
						result[i] = m[attr]
					}
				}
				return result
			}
		}
		return value
	}

	// Handle string filters using prefix matching for filters with arguments
	str, isString := value.(string)

	switch {
	case filter == "upper" || filter == "Upper":
		if isString {
			return strings.ToUpper(str)
		}
	case filter == "lower" || filter == "Lower":
		if isString {
			return strings.ToLower(str)
		}
	case filter == "trim" || filter == "Trim":
		if isString {
			return strings.TrimSpace(str)
		}
	case filter == "int" || filter == "Int":
		if isString {
			if i, err := strconv.Atoi(str); err == nil {
				return i
			}
		}
		if i, ok := value.(int); ok {
			return i
		}
		if i, ok := value.(int64); ok {
			return int(i)
		}
		if i, ok := value.(float64); ok {
			return int(i)
		}
	case filter == "string" || filter == "String":
		return fmt.Sprintf("%v", value)
	case filter == "bool" || filter == "Bool":
		if isString {
			lower := strings.ToLower(str)
			if lower == "true" || lower == "yes" || lower == "1" {
				return true
			}
			if lower == "false" || lower == "no" || lower == "0" {
				return false
			}
		}
		if b, ok := value.(bool); ok {
			return b
		}
	case strings.HasPrefix(filter, "replace"):
		// Format: replace('old', 'new')
		start := strings.Index(filter, "'")
		end := strings.LastIndex(filter, "'")
		if start != -1 && end != -1 && end > start {
			parts := strings.Split(filter[start+1:end], "','")
			if len(parts) == 2 {
				return strings.ReplaceAll(str, parts[0], parts[1])
			}
		}
	case filter == "dirname" || filter == "basename":
		// For paths like /path/to/file.txt
		if isString {
			parts := strings.Split(str, "/")
			if filter == "basename" {
				return parts[len(parts)-1]
			}
			if len(parts) > 1 {
				return strings.Join(parts[:len(parts)-1], "/")
			}
		}
	case filter == "first" || filter == "last":
		// For arrays
		if slice, ok := value.([]interface{}); ok && len(slice) > 0 {
			if filter == "first" {
				return slice[0]
			}
			return slice[len(slice)-1]
		}
	case strings.HasPrefix(filter, "json_query"):
		// Format: value | json_query('path.to.value')
		// Extract the query path from the filter
		start := strings.Index(filter, "'")
		end := strings.LastIndex(filter, "'")
		if start != -1 && end != -1 && end > start {
			queryPath := filter[start+1 : end]
			return applyJSONQuery(value, queryPath)
		}
	}

	return value
}

// resolveValue resolves a dot-notated key in a nested map or struct, with array access support
func resolveValue(key string, data map[string]interface{}) interface{} {
	value, _ := lookupValue(key, data)
	return value
}

func lookupValue(key string, data map[string]interface{}) (any, bool) {
	var current any = data
	parts := parsePathWithArrays(key)
	if len(parts) == 0 {
		return nil, false
	}
	for _, part := range parts {
		base, index, indexed := strings.Cut(part, "[")
		if base != "" {
			var found bool
			current, found = getFromCurrent(current, base)
			if !found {
				return nil, false
			}
		}
		if indexed {
			idx, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
			if err != nil {
				return nil, false
			}
			var found bool
			current, found = getArrayIndex(current, idx)
			if !found {
				return nil, false
			}
		}
	}
	return current, true
}

// RenderTypedTemplate preserves a single expression's type. Text interpolation
// continues to use the same paths and filters as the ordinary renderer.
func RenderTypedTemplate(template string, data map[string]any) (any, error) {
	matches := valueTemplate.FindAllStringSubmatchIndex(template, -1)
	if len(matches) == 0 {
		return template, nil
	}
	var out strings.Builder
	offset := 0
	for _, match := range matches {
		parts := strings.Split(template[match[2]:match[3]], "|")
		name := strings.TrimSpace(parts[0])
		value, found := lookupValue(name, data)
		for _, filter := range parts[1:] {
			value = applyFilter(value, strings.TrimSpace(filter))
		}
		if !found && value == nil {
			return nil, fmt.Errorf("unresolved template reference %q", name)
		}
		if len(matches) == 1 && strings.TrimSpace(template) == template[match[0]:match[1]] {
			return value, nil
		}
		out.WriteString(template[offset:match[0]])
		if value == nil {
			out.WriteString(template[match[0]:match[1]])
		} else {
			fmt.Fprint(&out, value)
		}
		offset = match[1]
	}
	out.WriteString(template[offset:])
	return out.String(), nil
}

// parsePathWithArrays parses paths like "cmd_result.stdout_lines[0]" into ["cmd_result", "stdout_lines[0]"]
func parsePathWithArrays(path string) []string {
	var parts []string
	var current strings.Builder

	i := 0
	for i < len(path) {
		ch := path[i]

		if ch == '.' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		} else if ch == '[' {
			// Start of array - include everything from current part
			if current.Len() > 0 {
				current.WriteByte(ch)
			}
			// Read until closing bracket
			i++
			for i < len(path) && path[i] != ']' {
				current.WriteByte(path[i])
				i++
			}
			if i < len(path) {
				current.WriteByte(path[i]) // Add ]
			}
		} else {
			current.WriteByte(ch)
		}
		i++
	}

	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}

// getFromCurrent gets a field from current value (map, struct, or Result with Data)
func getFromCurrent(current interface{}, field string) (any, bool) {
	// Handle map access
	if m, ok := current.(map[string]interface{}); ok {
		if val, exists := m[field]; exists {
			return val, true
		}
		return nil, false
	}

	// Handle struct field access using reflection
	val := reflect.ValueOf(current)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() == reflect.Struct {
		// First try direct field access
		fieldVal := val.FieldByNameFunc(func(name string) bool {
			return strings.EqualFold(name, field)
		})
		if fieldVal.IsValid() && fieldVal.CanInterface() {
			return fieldVal.Interface(), true
		}

		// Then try Data map (for Result struct)
		dataField := val.FieldByName("Data")
		if dataField.IsValid() && dataField.CanInterface() {
			data, ok := dataField.Interface().(map[string]interface{})
			if ok {
				if val, exists := data[field]; exists {
					return val, true
				}
			}
		}
	}

	return nil, false
}

// getArrayIndex gets an element from an array/slice at the given index
func getArrayIndex(current interface{}, idx int) (any, bool) {
	// Handle slice
	if slice, ok := current.([]interface{}); ok {
		if idx >= 0 && idx < len(slice) {
			return slice[idx], true
		}
	}

	// Handle Result struct with Data containing arrays
	val := reflect.ValueOf(current)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() == reflect.Struct {
		// Check if it's a Result struct
		dataField := val.FieldByName("Data")
		if dataField.IsValid() && dataField.CanInterface() {
			data, ok := dataField.Interface().(map[string]interface{})
			if ok {
				// Try to find an array in the data
				for _, v := range data {
					if slice, ok := v.([]interface{}); ok {
						if idx >= 0 && idx < len(slice) {
							return slice[idx], true
						}
					}
				}
			}
		}
	}

	return nil, false
}

// RenderTemplateSecure renders a template with a custom value resolver for sensitive data
func RenderTemplateSecure(template string, data map[string]interface{}, secureResolver func(string) string) string {
	return valueTemplate.ReplaceAllStringFunc(template, func(match string) string {
		content := strings.Trim(match, "{} ")
		content = strings.TrimSpace(content)

		// Handle filters
		parts := strings.Split(content, "|")
		variable := strings.TrimSpace(parts[0])

		// For secure resolver, strip leading "." since it's template syntax, not part of the key name
		secureKey := strings.TrimPrefix(variable, ".")

		var val interface{}
		if secureResolver != nil {
			if secureValue := secureResolver(secureKey); secureValue != "" {
				val = secureValue
			}
		}
		if val == nil {
			val = resolveValue(variable, data)
		}
		if val == nil {
			return match
		}

		// Apply filters if any
		if len(parts) > 1 {
			for i := 1; i < len(parts); i++ {
				filter := strings.TrimSpace(parts[i])
				val = applyFilter(val, filter)
			}
		}

		// Escape template syntax
		strVal := fmt.Sprintf("%v", val)
		strVal = strings.ReplaceAll(strVal, "{{", "\\{\\{")
		strVal = strings.ReplaceAll(strVal, "}}", "\\}\\}")
		return strVal
	})
}

// applyJSONQuery applies a JSON query to a value using simplified JMESPath syntax
// Supports: dot notation (key.subkey), array indexing (items[0]), and wildcard (*)
func applyJSONQuery(value interface{}, query string) interface{} {
	// If value is a string, try to parse it as JSON first
	var data interface{}
	if str, ok := value.(string); ok {
		if err := json.Unmarshal([]byte(str), &data); err != nil {
			// Not valid JSON, return as is
			return value
		}
	} else {
		data = value
	}

	// Parse and execute the query
	return queryJSONPath(data, query)
}

// queryJSONPath evaluates a simplified JMESPath query
func queryJSONPath(data interface{}, query string) interface{} {
	parts := parseJSONPath(query)
	current := data

	for i, part := range parts {
		if current == nil {
			return nil
		}

		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			// Array index
			indexStr := strings.Trim(part, "[]")
			if indexStr == "*" {
				// Wildcard - apply remaining path to each array element
				if slice, ok := current.([]interface{}); ok {
					// Get remaining parts (parts after this one)
					remainingParts := parts[i+1:]
					if len(remainingParts) == 0 {
						// [*] with no further path - return the array
						return slice
					}
					// Apply remaining path to each element
					var results []interface{}
					for _, elem := range slice {
						// Recursively apply remaining path to each element
						result := applyPathToData(elem, remainingParts)
						results = append(results, result)
					}
					return results
				}
				return nil
			}
			idx, err := strconv.Atoi(indexStr)
			if err != nil {
				return nil
			}
			if slice, ok := current.([]interface{}); ok {
				if idx >= 0 && idx < len(slice) {
					current = slice[idx]
				} else {
					return nil
				}
			} else {
				return nil
			}
		} else if part == "*" {
			// Wildcard on map - collect all values
			if m, ok := current.(map[string]interface{}); ok {
				var results []interface{}
				for _, v := range m {
					results = append(results, v)
				}
				return results
			}
			return nil
		} else {
			// Map key access
			if m, ok := current.(map[string]interface{}); ok {
				current = m[part]
			} else {
				return nil
			}
		}
	}

	return current
}

// applyPathToData applies a path to data, returning the result
func applyPathToData(data interface{}, parts []string) interface{} {
	if len(parts) == 0 {
		return data
	}

	current := data
	for _, part := range parts {
		if current == nil {
			return nil
		}

		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			indexStr := strings.Trim(part, "[]")
			if indexStr == "*" {
				if slice, ok := current.([]interface{}); ok {
					var results []interface{}
					for _, elem := range slice {
						results = append(results, elem)
					}
					return results
				}
				return nil
			}
			idx, err := strconv.Atoi(indexStr)
			if err != nil {
				return nil
			}
			if slice, ok := current.([]interface{}); ok {
				if idx >= 0 && idx < len(slice) {
					current = slice[idx]
				} else {
					return nil
				}
			} else {
				return nil
			}
		} else if part == "*" {
			if m, ok := current.(map[string]interface{}); ok {
				var results []interface{}
				for _, v := range m {
					results = append(results, v)
				}
				return results
			}
			return nil
		} else {
			if m, ok := current.(map[string]interface{}); ok {
				current = m[part]
			} else {
				return nil
			}
		}
	}
	return current
}

// parseJSONPath parses a JSON path query into parts
func parseJSONPath(path string) []string {
	var parts []string
	var current strings.Builder

	i := 0
	for i < len(path) {
		ch := path[i]

		if ch == '.' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		} else if ch == '[' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
			// Read until closing bracket
			for i < len(path) && path[i] != ']' {
				current.WriteByte(path[i])
				i++
			}
			if i < len(path) {
				current.WriteByte(path[i]) // Add ]
			}
			parts = append(parts, current.String())
			current.Reset()
		} else {
			current.WriteByte(ch)
		}
		i++
	}

	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}
