package sdk

import (
	"testing"
)

func TestResolveQuickCommandTextAndAssociations(t *testing.T) {
	if got := ResolveQuickCommandText("journalctl -u {{service:nginx|caddy}} -n {{lines:50}} ${cursor}"); got != "journalctl -u nginx -n 50 " {
		t.Fatalf("unexpected resolved command text: %q", got)
	}
	if got := ResolveQuickCommandText("echo {{missing}}\nwhoami"); got != "echo \rwhoami" {
		t.Fatalf("unexpected multiline command normalization: %q", got)
	}

	kit, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer kit.Close()

	cmds, err := kit.GetQuickCommands()
	if err != nil || len(cmds) == 0 {
		t.Fatalf("expected default quick commands, err=%v len=%d", err, len(cmds))
	}
	targetCmd := cmds[0]

	resolved, err := kit.TerminalQuickCommandText(targetCmd.ID)
	if err != nil || resolved == "" {
		t.Fatalf("TerminalQuickCommandText failed: %q err=%v", resolved, err)
	}
	if _, err := kit.TerminalQuickCommandText("nonexistent-cmd"); err == nil {
		t.Fatal("expected missing command ID to fail")
	}

	// 验证自动应答规则关联指令库指令的校验逻辑
	if err := kit.SaveAutoRespondRules([]AutoRespondRule{{
		ID:            "resp-cmd",
		Name:          "Auto Run Uptime",
		TerminalScope: TerminalScope{ScopeType: "global"},
		Pattern:       "ready>",
		ActionType:    "run_command",
		CommandID:     targetCmd.ID,
		AppendEnter:   true,
		CooldownMS:    3000,
		Enabled:       true,
	}}); err != nil {
		t.Fatalf("SaveAutoRespondRules run_command failed: %v", err)
	}

	if err := kit.SaveAutoRespondRules([]AutoRespondRule{{
		ID:            "resp-bad",
		Name:          "Missing Command",
		TerminalScope: TerminalScope{ScopeType: "global"},
		Pattern:       "ready>",
		ActionType:    "run_command",
		CommandID:     "missing-cmd",
		CooldownMS:    3000,
		Enabled:       true,
	}}); err == nil {
		t.Fatal("expected SaveAutoRespondRules to reject nonexistent command_id")
	}

	// 验证交互宏步骤关联指令库指令的校验逻辑
	if err := kit.SaveTerminalMacros([]TerminalMacro{{
		ID:            "macro-cmd",
		Name:          "Macro Run Command",
		TerminalScope: TerminalScope{ScopeType: "global"},
		Enabled:       true,
		Steps: []TerminalMacroStep{{
			ID:          "s1",
			Expect:      "$",
			ActionType:  "run_command",
			CommandID:   targetCmd.ID,
			AppendEnter: true,
			TimeoutSec:  5,
		}},
	}}); err != nil {
		t.Fatalf("SaveTerminalMacros run_command failed: %v", err)
	}

	if err := kit.SaveTerminalMacros([]TerminalMacro{{
		ID:            "macro-bad",
		Name:          "Macro Missing Cmd",
		TerminalScope: TerminalScope{ScopeType: "global"},
		Enabled:       true,
		Steps: []TerminalMacroStep{{
			ID:         "s1",
			ActionType: "run_command",
			CommandID:  "missing-cmd",
			TimeoutSec: 5,
		}},
	}}); err == nil {
		t.Fatal("expected SaveTerminalMacros to reject nonexistent command_id")
	}
}
