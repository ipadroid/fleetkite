package sdk

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var quickCommandParamPattern = regexp.MustCompile(`\{\{([^:{}\r\n]+)(?::([^{}\r\n]*))?\}\}`)

// ResolveQuickCommandText 将快捷指令中的光标占位符与参数默认值展开为可直接写入 PTY 的命令文本。
func ResolveQuickCommandText(command string) string {
	text := strings.ReplaceAll(command, "${cursor}", "")
	text = quickCommandParamPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := quickCommandParamPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return ""
		}
		def := parts[2]
		if pipe := strings.IndexByte(def, '|'); pipe >= 0 {
			return def[:pipe]
		}
		return def
	})
	text = strings.ReplaceAll(text, "\r\n", "\r")
	text = strings.ReplaceAll(text, "\n", "\r")
	return text
}

// TerminalQuickCommandText 按指令 ID 从指令库查找并展开可直接发送到终端的命令正文。
func (a *FleetKite) TerminalQuickCommandText(commandID string) (string, error) {
	if strings.TrimSpace(commandID) == "" {
		return "", fmt.Errorf("quick command reference is required")
	}
	items, err := a.GetQuickCommands()
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.ID == commandID {
			resolved := ResolveQuickCommandText(item.Command)
			if strings.TrimSpace(resolved) == "" {
				return "", fmt.Errorf("quick command %q resolved to empty text", item.Name)
			}
			return resolved, nil
		}
	}
	return "", fmt.Errorf("referenced quick command %q not found", commandID)
}

type TerminalScope struct {
	ScopeType string `json:"scope_type"`
	ScopeID   int64  `json:"scope_id,omitempty"`
}

func (s TerminalScope) valid() bool {
	return s.ScopeType == "global" && s.ScopeID == 0 ||
		(s.ScopeType == "host" || s.ScopeType == "group") && s.ScopeID > 0
}

type QuickCommand struct {
	TerminalScope
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Command   string    `json:"command"`
	Category  string    `json:"category"`
	Tags      []string  `json:"tags"`
	ExecMode  string    `json:"exec_mode"`
	RiskLevel string    `json:"risk_level"`
	Pinned    bool      `json:"pinned"`
	PinOrder  int64     `json:"pin_order"`
	UseCount  int64     `json:"use_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AutoRespondRule struct {
	TerminalScope
	ID           string `json:"id"`
	Name         string `json:"name"`
	Pattern      string `json:"pattern"`
	IsRegex      bool   `json:"is_regex"`
	ActionType   string `json:"action_type"`
	ResponseText string `json:"response_text,omitempty"`
	SecretRef    int64  `json:"secret_ref,omitempty"`
	CommandID    string `json:"command_id,omitempty"`
	AppendEnter  bool   `json:"append_enter"`
	OneShot      bool   `json:"one_shot"`
	CooldownMS   int64  `json:"cooldown_ms"`
	Enabled      bool   `json:"enabled"`
}

func terminalCollection[T any](payload string) ([]T, error) {
	items := []T{}
	if payload == "" {
		return items, nil
	}
	err := json.Unmarshal([]byte(payload), &items)
	if items == nil {
		items = []T{}
	}
	return items, err
}

func (a *FleetKite) GetQuickCommands() ([]QuickCommand, error) {
	payload, err := a.store.GetQuickCommands()
	if err != nil {
		return nil, err
	}
	if payload != "" {
		return terminalCollection[QuickCommand](payload)
	}
	defaults, err := json.Marshal(defaultQuickCommands())
	if err != nil {
		return nil, err
	}
	if err := a.store.InitializeQuickCommands(string(defaults)); err != nil {
		return nil, err
	}
	payload, err = a.store.GetQuickCommands()
	if err != nil {
		return nil, err
	}
	return terminalCollection[QuickCommand](payload)
}

func (a *FleetKite) SaveQuickCommands(items []QuickCommand) error {
	a.terminalLibraryMu.Lock()
	defer a.terminalLibraryMu.Unlock()
	return a.saveQuickCommands(items)
}

func (a *FleetKite) saveQuickCommands(items []QuickCommand) error {
	if len(items) > 500 {
		return fmt.Errorf("at most 500 quick commands are supported")
	}
	ids := make(map[string]bool, len(items))
	now := time.Now().UTC()
	for i := range items {
		item := &items[i]
		if ids[item.ID] || !validTerminalEntry(item.ID, item.Name, item.TerminalScope) ||
			strings.TrimSpace(item.Command) == "" || !terminalLine(strings.ReplaceAll(item.Command, "\n", ""), 8192) ||
			len(item.Command) > 8192 || !slices.Contains([]string{"system", "docker", "network", "custom"}, item.Category) ||
			!slices.Contains([]string{"execute", "insert"}, item.ExecMode) ||
			!slices.Contains([]string{"normal", "confirm", "danger"}, item.RiskLevel) ||
			item.UseCount < 0 || item.PinOrder < 0 || len(item.Tags) > 16 {
			return fmt.Errorf("invalid quick command %q", item.Name)
		}
		for _, tag := range item.Tags {
			if !terminalLine(tag, 80) {
				return fmt.Errorf("invalid quick command tag")
			}
		}
		if item.Tags == nil {
			item.Tags = []string{}
		}
		ids[item.ID] = true
		if item.CreatedAt.IsZero() {
			item.CreatedAt = now
		}
		if item.UpdatedAt.IsZero() {
			item.UpdatedAt = now
		}
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return a.store.SaveQuickCommands(string(payload))
}

func (a *FleetKite) ExportQuickCommandsJSON() (string, error) {
	items, err := a.GetQuickCommands()
	if err != nil {
		return "", err
	}
	// Only command records are exported. Auto-response bodies and credential references never enter this format.
	payload, err := json.MarshalIndent(items, "", "  ")
	return string(payload), err
}

func (a *FleetKite) ImportQuickCommandsJSON(payload string) ([]QuickCommand, error) {
	if len(payload) > 5*1024*1024 || !strings.HasPrefix(strings.TrimSpace(payload), "[") {
		return nil, fmt.Errorf("expected a quick command JSON array up to 5 MiB")
	}
	incoming, err := terminalCollection[QuickCommand](payload)
	if err != nil {
		return nil, err
	}
	a.terminalLibraryMu.Lock()
	defer a.terminalLibraryMu.Unlock()
	items, err := a.GetQuickCommands()
	if err != nil {
		return nil, err
	}
	type commandKey struct {
		scope         TerminalScope
		name, command string
	}
	key := func(item QuickCommand) commandKey {
		return commandKey{item.TerminalScope, strings.ToLower(strings.TrimSpace(item.Name)), strings.TrimSpace(item.Command)}
	}
	ids := map[string]bool{}
	keys := map[commandKey]bool{}
	for _, item := range items {
		ids[item.ID], keys[key(item)] = true, true
	}
	for _, item := range incoming {
		if ids[item.ID] || keys[key(item)] {
			continue
		}
		items = append(items, item)
		ids[item.ID], keys[key(item)] = true, true
	}
	return items, a.saveQuickCommands(items)
}

func (a *FleetKite) GetAutoRespondRules() ([]AutoRespondRule, error) {
	payload, err := a.store.GetAutoRespondRules()
	if err != nil {
		return nil, err
	}
	return terminalCollection[AutoRespondRule](payload)
}

func (a *FleetKite) SaveAutoRespondRules(items []AutoRespondRule) error {
	if len(items) > 100 {
		return fmt.Errorf("at most 100 automatic responses are supported")
	}
	ids := map[string]bool{}
	for i := range items {
		item := &items[i]
		if item.CooldownMS == 0 {
			item.CooldownMS = 3000
		}
		if ids[item.ID] || !validTerminalEntry(item.ID, item.Name, item.TerminalScope) ||
			item.CooldownMS < 1000 || item.CooldownMS > 3600000 ||
			strings.TrimSpace(item.Pattern) == "" || !terminalLine(item.Pattern, 512) {
			return fmt.Errorf("invalid automatic response %q", item.Name)
		}
		if item.IsRegex {
			if _, err := regexp.Compile(item.Pattern); err != nil {
				return err
			}
		}
		switch item.ActionType {
		case "send_text":
			if !terminalLine(item.ResponseText, 4096) || item.SecretRef != 0 || item.CommandID != "" {
				return fmt.Errorf("invalid text response")
			}
		case "send_secret":
			if item.ScopeType != "host" || !item.OneShot || item.IsRegex || item.ResponseText != "" || item.CommandID != "" {
				return fmt.Errorf("credential rules require an exact prompt, one-shot delivery and a specific host")
			}
			if _, err := a.TerminalResponseSecret(item.ScopeID, item.SecretRef); err != nil {
				return err
			}
		case "run_command":
			item.CommandID = strings.TrimSpace(item.CommandID)
			if item.ResponseText != "" || item.SecretRef != 0 || item.CommandID == "" || !terminalLine(item.CommandID, 80) {
				return fmt.Errorf("invalid command response")
			}
			if _, err := a.TerminalQuickCommandText(item.CommandID); err != nil {
				return err
			}
		case "notify":
			item.ResponseText, item.SecretRef, item.CommandID = "", 0, ""
		default:
			return fmt.Errorf("invalid automatic response action")
		}
		ids[item.ID] = true
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return a.store.SaveAutoRespondRules(string(payload))
}

func validTerminalEntry(id, name string, scope TerminalScope) bool {
	return strings.TrimSpace(id) != "" && terminalLine(id, 80) && strings.TrimSpace(name) != "" &&
		terminalLine(name, 240) && scope.valid()
}

func (a *FleetKite) ActiveTerminalResponses(hostID int64) ([]AutoRespondRule, error) {
	items, err := a.GetAutoRespondRules()
	if err != nil {
		return nil, err
	}
	groups, err := a.store.GetHostGroups(hostID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(item AutoRespondRule) bool {
		return !item.Enabled || item.ScopeType == "host" && item.ScopeID != hostID ||
			item.ScopeType == "group" && !slices.Contains(groups, item.ScopeID)
	}), nil
}

// TerminalResponseSecret resolves a password only for the asset to which the credential is linked.
func (a *FleetKite) TerminalResponseSecret(hostID, ref int64) (string, error) {
	host, err := a.store.GetHost(hostID)
	if err != nil {
		return "", err
	}
	if ref <= 0 || host.AuthMode != "credential" || host.CredentialID != ref {
		return "", fmt.Errorf("the password credential is not linked to this host")
	}
	credential, err := a.store.GetSSHCredential(ref)
	if err != nil {
		return "", err
	}
	if credential.Password == "" || !terminalLine(credential.Password, 4096) {
		return "", fmt.Errorf("the linked credential has no usable password")
	}
	return credential.Password, nil
}

func defaultQuickCommands() []QuickCommand {
	commands := []struct{ name, command, category string }{
		{"Disk usage", "df -h", "system"}, {"Memory usage", "free -h", "system"},
		{"Uptime", "uptime", "system"}, {"Kernel information", "uname -a", "system"},
		{"Running processes", "ps aux", "system"}, {"Block devices", "lsblk", "system"},
		{"Failed services", "systemctl --failed --no-pager", "system"},
		{"Service status", "systemctl status --no-pager {{service:ssh}}", "system"},
		{"Recent journal entries", "journalctl -n {{lines:20|50|100}} --no-pager", "system"},
		{"Docker containers", "docker ps", "docker"}, {"Docker images", "docker images", "docker"},
		{"Container logs", "docker logs --tail {{lines:20|50|100}} -- {{container}}", "docker"},
		{"Docker disk usage", "docker system df", "docker"},
		{"Network interfaces", "ip -brief address", "network"}, {"Routing table", "ip route", "network"},
		{"Listening ports", "ss -lntup", "network"}, {"DNS configuration", "cat /etc/resolv.conf", "network"},
	}
	items := make([]QuickCommand, 0, len(commands))
	now := time.Now().UTC()
	for i, command := range commands {
		items = append(items, QuickCommand{ID: fmt.Sprintf("builtin-%02d", i+1), Name: command.name, Command: command.command,
			Category: command.category, Tags: []string{}, TerminalScope: TerminalScope{ScopeType: "global"}, ExecMode: "execute",
			RiskLevel: "normal", Pinned: i < 3 || i == 9, PinOrder: int64(i), CreatedAt: now, UpdatedAt: now})
	}
	return items
}
