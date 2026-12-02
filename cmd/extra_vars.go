package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"

	"gopkg.in/yaml.v3"
)

type variableInput struct {
	value  string
	isFile bool
}

func (f *executionFlags) addVariableInput(value string, file bool) {
	if !file && strings.HasPrefix(value, "@") {
		value, file = strings.TrimPrefix(value, "@"), true
	}
	f.variables = append(f.variables, variableInput{value, file})
}

func (c cli) readExtraVars(inputs []variableInput) (map[string]any, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	result := make(map[string]any)
	for i, input := range inputs {
		layer, err := c.readVariableInput(input)
		if err != nil {
			return nil, fmt.Errorf("variable input %d: %w", i+1, err)
		}
		maps.Copy(result, layer)
	}
	return result, nil
}

func (c cli) readVariableInput(input variableInput) (map[string]any, error) {
	const maxSize = 1 << 20
	var variables map[string]any
	value := strings.TrimSpace(input.value)
	switch {
	case input.isFile:
		if value == "" || value == "-" {
			return nil, fmt.Errorf("variable input requires a file path")
		}
		body, err := c.readInput(input.value, maxSize)
		if err != nil {
			return nil, fmt.Errorf("cannot read variable file: %w", err)
		}
		if err := decodeVariableYAML(string(body), &variables); err != nil || variables == nil {
			return nil, fmt.Errorf("variable file must contain a single YAML mapping")
		}
	case len(input.value) > maxSize:
		return nil, fmt.Errorf("inline variables exceed 1 MiB")
	case strings.HasPrefix(value, "{"):
		if !json.Valid([]byte(value)) || decodeVariableYAML(value, &variables) != nil || variables == nil {
			return nil, fmt.Errorf("inline variables must be a JSON object")
		}
	default:
		key, raw, found := strings.Cut(input.value, "=")
		if !found || strings.TrimSpace(key) == "" || strings.ContainsAny(key, " \r\n\t") {
			return nil, fmt.Errorf("expected key=value, a JSON object or @file")
		}
		var parsed any
		if strings.TrimSpace(raw) == "" {
			parsed = ""
		} else if err := decodeVariableYAML(raw, &parsed); err != nil {
			return nil, fmt.Errorf("key=value must contain one YAML value")
		}
		variables = map[string]any{key: parsed}
	}
	return variables, nil
}

func decodeVariableYAML(document string, value any) error {
	decoder := yaml.NewDecoder(strings.NewReader(document))
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected a single YAML document")
	}
	return nil
}
