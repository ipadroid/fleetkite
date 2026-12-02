package main

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestFormatProjectYAMLPreservesSourceMetadata(t *testing.T) {
	source := "# Playbook note\nplays:\n    - name: 'Example' # inline note\n      vars: &defaults {port: 8080}\n      tasks:\n        - type: shell\n          args: *defaults\n"
	formatted, err := (&App{}).FormatProjectYAML(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"# Playbook note", "'Example' # inline note", "&defaults", "*defaults", "\n  - name:"} {
		if !strings.Contains(formatted, text) {
			t.Fatalf("formatted YAML missing %q:\n%s", text, formatted)
		}
	}
	var original, result any
	if err := yaml.Unmarshal([]byte(source), &original); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte(formatted), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, result) {
		t.Fatalf("formatter changed the decoded playbook: %v != %v", original, result)
	}
	repeated, err := (&App{}).FormatProjectYAML(formatted)
	if err != nil || repeated != formatted {
		t.Fatalf("formatting again changed the result: %v", err)
	}
}

func TestFormatProjectYAMLRejectsInvalidOrMultipleDocuments(t *testing.T) {
	for _, source := range []string{"plays: [", "plays: []\n---\nplays: []\n"} {
		if _, err := (&App{}).FormatProjectYAML(source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
