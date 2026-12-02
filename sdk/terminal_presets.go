package sdk

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

type TerminalPreset struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Command string         `json:"command"`
	Steps   []TerminalStep `json:"steps"`
}

type TerminalStep struct {
	Prompt  string `json:"prompt"`
	Reply   string `json:"reply"`
	Secret  bool   `json:"secret"`
	Timeout int    `json:"timeout"`
}

func (a *FleetKite) GetTerminalPresets() ([]TerminalPreset, error) {
	payload, err := a.store.GetTerminalPresets()
	if err != nil {
		return nil, err
	}
	var presets []TerminalPreset
	err = json.Unmarshal([]byte(payload), &presets)
	return presets, err
}

func (a *FleetKite) SaveTerminalPresets(presets []TerminalPreset) error {
	if len(presets) > 100 {
		return fmt.Errorf("at most 100 terminal presets are supported")
	}
	ids := make(map[string]bool, len(presets))
	for _, preset := range presets {
		if preset.ID == "" || ids[preset.ID] || !terminalLine(preset.ID, 80) ||
			strings.TrimSpace(preset.Name) == "" || !terminalLine(preset.Name, 240) ||
			strings.TrimSpace(preset.Command) == "" || !terminalLine(preset.Command, 4096) || len(preset.Steps) > 20 {
			return fmt.Errorf("invalid terminal preset")
		}
		ids[preset.ID] = true
		for _, step := range preset.Steps {
			if strings.TrimSpace(step.Prompt) == "" || !terminalLine(step.Prompt, 512) || !terminalLine(step.Reply, 4096) ||
				(step.Secret && step.Reply != "") || step.Timeout < 1 || step.Timeout > 120 {
				return fmt.Errorf("invalid response step")
			}
		}
	}
	payload, err := json.Marshal(presets)
	if err != nil {
		return err
	}
	return a.store.SaveTerminalPresets(string(payload))
}

func terminalLine(text string, limit int) bool {
	return len(text) <= limit && strings.IndexFunc(text, unicode.IsControl) < 0
}
