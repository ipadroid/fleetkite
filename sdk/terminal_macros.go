package sdk

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// TerminalMacroStep 描述交互宏中的单个 Send-Expect 步骤。
type TerminalMacroStep struct {
	ID          string `json:"id"`
	Expect      string `json:"expect,omitempty"`
	IsRegex     bool   `json:"is_regex"`
	ActionType  string `json:"action_type"` // "send_text" | "send_secret" | "run_command"
	SendText    string `json:"send_text,omitempty"`
	SecretRef   int64  `json:"secret_ref,omitempty"`
	CommandID   string `json:"command_id,omitempty"`
	AppendEnter bool   `json:"append_enter"`
	DelayMS     int    `json:"delay_ms,omitempty"`
	TimeoutSec  int    `json:"timeout_sec"`
}

// TerminalMacro 描述一条可绑定快捷键或连接后自动执行的多步交互宏。
type TerminalMacro struct {
	TerminalScope
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Shortcut     string              `json:"shortcut,omitempty"`
	RunOnConnect bool                `json:"run_on_connect"`
	Steps        []TerminalMacroStep `json:"steps"`
	Enabled      bool                `json:"enabled"`
}

func (a *FleetKite) GetTerminalMacros() ([]TerminalMacro, error) {
	payload, err := a.store.GetTerminalMacros()
	if err != nil {
		return nil, err
	}
	return terminalCollection[TerminalMacro](payload)
}

func (a *FleetKite) SaveTerminalMacros(items []TerminalMacro) error {
	if len(items) > 200 {
		return fmt.Errorf("at most 200 terminal macros are supported")
	}
	ids := map[string]bool{}
	for i := range items {
		item := &items[i]
		if ids[item.ID] || !validTerminalEntry(item.ID, item.Name, item.TerminalScope) ||
			len(item.Steps) == 0 || len(item.Steps) > 20 {
			return fmt.Errorf("invalid terminal macro %q", item.Name)
		}
		item.Shortcut = strings.TrimSpace(item.Shortcut)
		if len(item.Shortcut) > 40 || (item.Shortcut != "" && !terminalLine(item.Shortcut, 40)) {
			return fmt.Errorf("invalid macro shortcut %q", item.Shortcut)
		}
		stepIDs := map[string]bool{}
		for j := range item.Steps {
			step := &item.Steps[j]
			if strings.TrimSpace(step.ID) == "" {
				step.ID = fmt.Sprintf("step-%d", j+1)
			}
			if stepIDs[step.ID] || !terminalLine(step.ID, 64) {
				return fmt.Errorf("invalid macro step id")
			}
			if step.TimeoutSec == 0 {
				step.TimeoutSec = 10
			}
			if step.TimeoutSec < 1 || step.TimeoutSec > 60 {
				return fmt.Errorf("macro step timeout must be between 1 and 60 seconds")
			}
			if step.DelayMS < 0 || step.DelayMS > 10000 {
				return fmt.Errorf("macro step delay must be between 0 and 10000 ms")
			}
			if step.Expect != "" {
				if !terminalLine(step.Expect, 512) {
					return fmt.Errorf("invalid macro expect pattern")
				}
				if step.IsRegex {
					if _, err := regexp.Compile(step.Expect); err != nil {
						return fmt.Errorf("invalid macro expect regex: %w", err)
					}
				}
			}
			switch step.ActionType {
			case "send_text":
				if !terminalLine(step.SendText, 4096) || step.SecretRef != 0 || step.CommandID != "" {
					return fmt.Errorf("invalid macro text step")
				}
			case "send_secret":
				if step.SecretRef <= 0 || step.SendText != "" || step.CommandID != "" {
					return fmt.Errorf("invalid macro credential step")
				}
				if _, err := a.TerminalMacroSecret(step.SecretRef); err != nil {
					return err
				}
			case "run_command":
				step.CommandID = strings.TrimSpace(step.CommandID)
				if step.SecretRef != 0 || step.SendText != "" || step.CommandID == "" || !terminalLine(step.CommandID, 80) {
					return fmt.Errorf("invalid macro command step")
				}
				if _, err := a.TerminalQuickCommandText(step.CommandID); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unsupported macro action %q", step.ActionType)
			}
			stepIDs[step.ID] = true
		}
		ids[item.ID] = true
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return a.store.SaveTerminalMacros(string(payload))
}

// ActiveTerminalMacros 返回匹配指定主机（含其所属分组与全局）的已启用交互宏，按优先级主机 > 分组 > 全局排序。
func (a *FleetKite) ActiveTerminalMacros(hostID int64) ([]TerminalMacro, error) {
	items, err := a.GetTerminalMacros()
	if err != nil {
		return nil, err
	}
	var groups []int64
	if hostID > 0 {
		groups, err = a.store.GetHostGroups(hostID)
		if err != nil {
			return nil, err
		}
	}
	filtered := slices.DeleteFunc(items, func(item TerminalMacro) bool {
		return !item.Enabled ||
			(item.ScopeType == "host" && item.ScopeID != hostID) ||
			(item.ScopeType == "group" && !slices.Contains(groups, item.ScopeID))
	})
	scopeRank := func(t string) int {
		switch t {
		case "host":
			return 0
		case "group":
			return 1
		default:
			return 2
		}
	}
	slices.SortStableFunc(filtered, func(a, b TerminalMacro) int {
		return scopeRank(a.ScopeType) - scopeRank(b.ScopeType)
	})
	return filtered, nil
}

// TerminalMacroSecret 在后端安全解析交互宏引用的 SSH 凭据密码，不暴露给前端。
func (a *FleetKite) TerminalMacroSecret(ref int64) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("invalid credential reference")
	}
	credential, err := a.store.GetSSHCredential(ref)
	if err != nil {
		return "", err
	}
	if credential.Password == "" || !terminalLine(credential.Password, 4096) {
		return "", fmt.Errorf("credential %q has no usable password", credential.Name)
	}
	return credential.Password, nil
}
