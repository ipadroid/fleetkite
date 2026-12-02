package config

import "fmt"

func ReadConnection(input map[string]any) string {
	value, exists := input["connection"]
	if !exists {
		return ""
	}
	if name, ok := value.(string); ok && name != "" {
		return name
	}
	return "invalid"
}

func ValidateConnection(value string) error {
	if value != "" && value != "local" && value != "ssh" {
		return fmt.Errorf("connection must be ssh or local")
	}
	return nil
}

func ConnectionMode(override, inherited string) string {
	if override != "" {
		return override
	}
	if inherited != "" {
		return inherited
	}
	return "ssh"
}
