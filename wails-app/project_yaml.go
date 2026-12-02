package main

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// FormatProjectYAML formats the source tree, retaining comments, scalar styles and aliases.
func (a *App) FormatProjectYAML(source string) (string, error) {
	decoder := yaml.NewDecoder(strings.NewReader(source))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return "", err
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return "", err
		}
		return "", errors.New("Playbook YAML must contain a single document")
	}

	var formatted bytes.Buffer
	encoder := yaml.NewEncoder(&formatted)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return "", err
	}
	return formatted.String(), encoder.Close()
}
