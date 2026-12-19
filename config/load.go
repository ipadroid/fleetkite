package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"
)

// LoadConfig loads configuration from YAML file
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	// Get the directory of the config file for loading group_vars/host_vars
	configDir := filepath.Dir(path)

	return parseConfig(data, false, configDir)
}

// LoadConfigFromJSON loads configuration from a JSON string
func LoadConfigFromJSON(jsonStr string) (*Config, error) {
	return parseConfig([]byte(jsonStr), true, "")
}

// LoadConfigFromYAML loads configuration from a YAML string
func LoadConfigFromYAML(yamlStr string) (*Config, error) {
	return parseConfig([]byte(yamlStr), false, "")
}

// LoadConfigWithBase resolves roles and variable files relative to an explicit workspace.
func LoadConfigWithBase(text, baseDir string) (*Config, error) {
	return parseConfig([]byte(text), false, baseDir)
}

// LoadConfigWithRoleWorkspace checks a private role workspace first while using baseDir for playbook files.
func LoadConfigWithRoleWorkspace(text, baseDir, roleWorkspace string) (*Config, error) {
	return parseConfigWithRoleWorkspace([]byte(text), false, baseDir, roleWorkspace)
}

// LoadConfigFromMap processes a freshly decoded YAML document without a second
// serialization pass. The caller transfers ownership of the input maps.
func LoadConfigFromMap(root map[string]any, base, roleWorkspace string) (*Config, error) {
	cfg, err := parseConfigRoot(root)
	if err != nil {
		return nil, err
	}
	return processConfig(cfg, base, roleWorkspace)
}

func parseConfig(data []byte, isJSON bool, configDir string) (*Config, error) {
	return parseConfigWithRoleWorkspace(data, isJSON, configDir, "")
}

func parseConfigWithRoleWorkspace(data []byte, isJSON bool, configDir, roleWorkspace string) (*Config, error) {
	cfg, err := parseConfigDocument(data, isJSON)
	if err != nil {
		return nil, err
	}
	return processConfig(cfg, configDir, roleWorkspace)
}

// ParseInlineDocument parses the supplied text without loading roles, variable
// files, includes, or expanding inventory. Use this for untrusted drafts.
func ParseInlineDocument(text string) (*Config, error) {
	cfg, err := parseConfigDocument([]byte(text), false)
	if err != nil {
		return nil, err
	}
	if len(cfg.Plays) == 0 && len(cfg.Tasks) > 0 {
		cfg.Plays = []Play{{Name: "Default Play", Hosts: "all", GatherFacts: cfg.GatherFacts, Tasks: cfg.Tasks, Handlers: cfg.Handlers}}
	}
	return cfg, nil
}

// Keep integer precision and reject floating-point controls like 22.0 even
// when reformatting the value would remove its decimal point.
func normalizeJSONNumbers(raw any) (any, error) {
	var err error
	switch v := raw.(type) {
	case json.Number:
		if n, e := strconv.Atoi(v.String()); e == nil {
			return n, nil
		}
		n, e := v.Float64()
		if e != nil {
			return nil, fmt.Errorf("JSON number outside supported range")
		}
		return n, nil
	case []any:
		for i, item := range v {
			v[i], err = normalizeJSONNumbers(item)
			if err != nil {
				return nil, err
			}
		}
	case map[string]any:
		for key, item := range v {
			v[key], err = normalizeJSONNumbers(item)
			if err != nil {
				return nil, err
			}
		}
	}
	return raw, nil
}

func parseConfigDocument(data []byte, isJSON bool) (*Config, error) {
	// First unmarshal into a generic map to avoid type mismatch issues,
	// especially for inventory which has different formats
	var root interface{}
	if isJSON {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&root); err != nil {
			return nil, err
		}
		if decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("unexpected data after JSON document")
		}
		var err error
		root, err = normalizeJSONNumbers(root)
		if err != nil {
			return nil, err
		}
	} else if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if plays, ok := root.([]interface{}); ok {
		root = map[string]interface{}{"plays": plays}
	}
	rawData, ok := root.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("configuration must be an object or a play list")
	}

	return parseConfigRoot(rawData)
}

func parseConfigRoot(rawData map[string]any) (*Config, error) {
	f := inputFields{data: rawData}
	cfg := &Config{Concurrency: field[int](&f, "concurrency")}
	if f.err != nil {
		return nil, f.err
	}
	if raw, exists := rawData["gather_facts"]; exists && raw != nil {
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("gather_facts must be a boolean")
		}
		cfg.GatherFacts = &b
	}

	if err := parseExecutionLists(rawData, &cfg.Tasks, &cfg.Handlers, &cfg.Roles); err != nil {
		return nil, err
	}

	if rawData["vars"] != nil {
		cfg.GlobalVars = maps.Clone(field[map[string]any](&f, "vars"))
		if f.err != nil {
			return nil, f.err
		}
	}
	plays, err := parseObjects("plays", rawData["plays"], parsePlay)
	if err != nil {
		return nil, err
	}
	cfg.Plays = plays

	if err := parseTargetInventory(cfg, rawData); err != nil {
		return nil, err
	}

	return cfg, nil
}

// ResolveTargetInventory loads host and group membership without loading roles or configuring execution.
func ResolveTargetInventory(raw map[string]interface{}) (*Config, error) {
	cfg := &Config{}
	if err := parseTargetInventory(cfg, raw); err != nil {
		return nil, err
	}
	plays, err := parseObjects("plays", raw["plays"], parsePlayTarget)
	if err != nil {
		return nil, err
	}
	cfg.Plays = plays
	if err := cfg.resolveTargets(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func parsePlayTarget(data map[string]any) (Play, error) {
	f := inputFields{data: data}
	play := Play{Hosts: f.text("hosts"), Connection: ReadConnection(data)}
	return play, f.err
}

func parsePlay(data map[string]interface{}) (Play, error) {
	play, err := parsePlayTarget(data)
	if err != nil {
		return Play{}, err
	}
	play.Serial = data["serial"]

	if raw, exists := data["gather_facts"]; exists && raw != nil {
		b, ok := raw.(bool)
		if !ok {
			return Play{}, fmt.Errorf("gather_facts must be a boolean")
		}
		play.GatherFacts = &b
	}
	f := inputFields{data: data}
	play.Name = f.text("name")
	if data["vars"] != nil {
		play.Vars = field[map[string]any](&f, "vars")
	}
	if f.err != nil {
		return Play{}, f.err
	}
	if err := parseExecutionLists(data, &play.Tasks, &play.Handlers, &play.Roles); err != nil {
		return Play{}, err
	}
	return play, nil
}
