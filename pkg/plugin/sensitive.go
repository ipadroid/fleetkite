package plugin

// SensitiveValues extracts secrets recursively without changing execution values.
func SensitiveValues(value interface{}) []string {
	var values []string
	var visit func(interface{}, bool)
	visit = func(v interface{}, sensitive bool) {
		switch x := v.(type) {
		case map[string]interface{}:
			for k, item := range x {
				visit(item, sensitive || isSensitiveKey(k) || k == "Authorization" || k == "answer")
			}
		case []interface{}:
			for _, item := range x {
				visit(item, sensitive)
			}
		case string:
			if sensitive && x != "" {
				values = append(values, x)
			}
		}
	}
	visit(value, false)
	return values
}
