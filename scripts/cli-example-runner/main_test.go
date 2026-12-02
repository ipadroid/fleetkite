package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	_ "github.com/ipadroid/fleetkite/plugins"
	"gopkg.in/yaml.v3"
)

func TestMergeProfilePreservesTasksAndTypedVariables(t *testing.T) {
	dst := map[string]interface{}{
		"global":  map[string]interface{}{"default_user": "old", "strict_host_key_check": true},
		"servers": []interface{}{"old"},
		"vars":    map[string]interface{}{"enable_core": true, "number": 2},
		"plays":   []interface{}{"suite"},
	}
	merge(dst, map[string]interface{}{
		"global":  map[string]interface{}{"default_user": "new"},
		"servers": []interface{}{"new"},
		"vars":    map[string]interface{}{"enable_core": false},
	})
	if global := dst["global"].(map[string]interface{}); global["default_user"] != "new" || global["strict_host_key_check"] != true {
		t.Fatal("global settings were not recursively merged")
	}
	if vars := dst["vars"].(map[string]interface{}); vars["enable_core"] != false || vars["number"] != 2 {
		t.Fatal("typed vars or suite defaults were lost")
	}
	if dst["servers"].([]interface{})[0] != "new" || len(dst["servers"].([]interface{})) != 1 || dst["plays"].([]interface{})[0] != "suite" {
		t.Fatal("sequence replacement or task preservation failed")
	}
}

func TestExecutePrivateConfigAndFailureCleanup(t *testing.T) {
	dir := t.TempDir()
	profile, suite := filepath.Join(dir, "connection.yml"), filepath.Join(dir, "suite.yml")
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(profile, "global:\n  default_user: example\n", 0600)
	write(suite, "plays: []\n", 0600)
	binary := filepath.Join(dir, "fake-cli")
	// Check permissions while the config exists, save its location, then fail.
	write(binary, "#!/bin/sh\n[ \"$1\" = validate ] && [ \"$2\" = --config ] || exit 90\n[ \"$(ls -l \"$3\" | cut -c1-10)\" = -rw------- ] || exit 91\nprintf '%s' \"$3\" > \"$4\"\nexit 7\n", 0700)
	capture := filepath.Join(dir, "captured-path")
	code, err := execute(profile, suite, binary, "validate", []string{capture}, strings.NewReader(""), io.Discard, io.Discard)
	if err != nil || code != 7 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	path, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(string(path)) != dir {
		t.Fatal("relative source directory changed")
	}
	if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
		t.Fatal("private merged config remained after CLI failure")
	}
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(profile, suite, binary, "validate", nil, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("missing binary accepted")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, ".cli-test-*.yml")); len(files) != 0 {
		t.Fatal("private config remained after launch failure")
	}
	write(profile, "plays: []\n", 0600)
	if _, err := execute(profile, suite, binary, "validate", nil, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("profile may override tasks")
	}
}

// The CLI's validate command validates the outer include_tasks instruction. Walk
// included files too, using the same JSON decoding path as the executor.
func validateIncludes(t *testing.T, tasks []config.Task, base string, stack map[string]bool) {
	t.Helper()
	for _, task := range tasks {
		taskBase := base
		if task.SourceDir != "" {
			taskBase = task.SourceDir
		}
		for _, nested := range [][]config.Task{task.Block, task.Rescue, task.Always} {
			validateIncludes(t, nested, taskBase, stack)
		}
		if task.Type == "include_tasks" || task.Type == "include_vars" {
			path := filepath.Join(taskBase, task.Args["file"].(string))
			if task.Type == "include_vars" {
				if _, err := readMapping(path); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if stack[path] {
				t.Fatalf("include cycle at %s", path)
			}
			stack[path] = true
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var raw []interface{}
			if err := yaml.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			data, err = json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			var included []config.Task
			if err := json.Unmarshal(data, &included); err != nil {
				t.Fatalf("executor cannot decode %s: %v", path, err)
			}
			cfg := config.Config{Servers: []config.Server{{IP: "192.0.2.10"}}, Plays: []config.Play{{Hosts: "all", Tasks: included}}}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			validateIncludes(t, included, filepath.Dir(path), stack)
			delete(stack, path)
		}
		key := ""
		switch task.Type {
		case "template", "unarchive":
			key = "src"
		case "transfer_file":
			if task.Args["direction"] != "download" {
				key = "local_path"
			}
		}
		if key != "" {
			path := filepath.Join(taskBase, task.Args[key].(string))
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("missing fixture for %s: %v", task.Name, err)
			}
		}
	}
}

func TestRepositorySuitesAndAllIncludedFixtures(t *testing.T) {
	base, err := filepath.Abs("../../examples/cli-tests")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := readMapping(filepath.Join(base, "connection.example.yml"))
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(base, "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	negative, err := filepath.Glob(filepath.Join(base, "negative", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, negative...)
	for _, path := range paths {
		if filepath.Base(path) == "connection.example.yml" || filepath.Base(path) == "connection.local.yml" {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			doc, err := readMapping(path)
			if err != nil {
				t.Fatal(err)
			}
			// Read a fresh profile since merge may modify nested suite mappings.
			merge(doc, profile)
			data, err := yaml.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadConfigWithBase(string(data), filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			err = cfg.Validate()
			if filepath.Base(path) == "unknown-plugin.yml" {
				if err == nil || !strings.Contains(err.Error(), "unknown-cli-test-plugin") {
					t.Fatalf("unknown plugin must be rejected: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, play := range cfg.Plays {
				validateIncludes(t, play.Tasks, filepath.Dir(path), map[string]bool{})
				validateIncludes(t, play.Handlers, filepath.Dir(path), map[string]bool{})
			}
		})
	}
}
