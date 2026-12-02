package main

import (
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

func TestTerminalMacroRunner_MultiStepLoginFlow(t *testing.T) {
	runner := newTerminalMacroRunner()
	runner.settleDelay = 20 * time.Millisecond
	defer runner.close()

	macro := sdk.TerminalMacro{
		ID:            "m-login",
		Name:          "Bastion Login",
		TerminalScope: sdk.TerminalScope{ScopeType: "host", ScopeID: 1},
		Enabled:       true,
		Steps: []sdk.TerminalMacroStep{
			{ID: "s1", Expect: "login:|Username:", IsRegex: true, ActionType: "send_text", SendText: "ops", AppendEnter: true, TimeoutSec: 2},
			{ID: "s2", Expect: "Password:", IsRegex: false, ActionType: "send_secret", SecretRef: 42, AppendEnter: true, TimeoutSec: 2},
			{ID: "s3", Expect: "Select>", IsRegex: false, ActionType: "send_text", SendText: "1", AppendEnter: true, TimeoutSec: 2},
		},
	}

	if err := runner.start(macro); err != nil {
		t.Fatalf("start macro: %v", err)
	}

	// 历史滚屏包含 login: 但随后换行，不应误触发
	runner.receive([]byte("Last login: Thu Nov 26\r\n"))
	select {
	case a := <-runner.actions:
		t.Fatalf("scrolling banner should not trigger step 1, got %+v", a)
	case <-time.After(50 * time.Millisecond):
	}

	// 停在静默提示行 Username:
	runner.receive([]byte("\x1b[32mUsername:\x1b[0m "))
	select {
	case act := <-runner.actions:
		if act.stepIndex != 0 || act.sendText != "ops" || !act.appendEnter {
			t.Fatalf("unexpected step 1 action: %+v", act)
		}
		runner.advance(act)
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for step 1")
	}

	// 下一步等待 Password:
	runner.receive([]byte("Password: "))
	select {
	case act := <-runner.actions:
		if act.stepIndex != 1 || act.actionType != "send_secret" || act.secretRef != 42 {
			t.Fatalf("unexpected step 2 action: %+v", act)
		}
		runner.advance(act)
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for step 2")
	}

	// 最后一步 Select>
	runner.receive([]byte("Select> "))
	select {
	case act := <-runner.actions:
		if act.stepIndex != 2 || act.sendText != "1" {
			t.Fatalf("unexpected step 3 action: %+v", act)
		}
		runner.advance(act)
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for step 3")
	}

	if runner.isActive() {
		t.Fatal("expected runner inactive after final step")
	}
}

func TestTerminalMacroRunner_UserInputCancelsAndTimeoutStops(t *testing.T) {
	runner := newTerminalMacroRunner()
	runner.settleDelay = 20 * time.Millisecond
	defer runner.close()

	macro := sdk.TerminalMacro{
		ID:      "m-cancel",
		Name:    "Sudo",
		Enabled: true,
		Steps: []sdk.TerminalMacroStep{
			{ID: "s1", Expect: "[sudo] password", ActionType: "send_secret", SecretRef: 9, AppendEnter: true, TimeoutSec: 2},
		},
	}
	if err := runner.start(macro); err != nil {
		t.Fatalf("start: %v", err)
	}
	runner.noteUserInput([]byte("a"))
	if runner.isActive() {
		t.Fatal("expected user input to stop macro immediately")
	}

	// 验证 run_command 步骤透传 commandID 与 appendEnter
	cmdMacro := sdk.TerminalMacro{
		ID:      "m-cmd",
		Name:    "CmdMacro",
		Enabled: true,
		Steps: []sdk.TerminalMacroStep{
			{ID: "s1", Expect: "$", ActionType: "run_command", CommandID: "builtin-3", AppendEnter: true, TimeoutSec: 2},
		},
	}
	if err := runner.start(cmdMacro); err != nil {
		t.Fatalf("start run_command macro: %v", err)
	}
	runner.receive([]byte("ops@host:~$ "))
	select {
	case act := <-runner.actions:
		if act.actionType != "run_command" || act.commandID != "builtin-3" || !act.appendEnter {
			t.Fatalf("unexpected run_command action: %+v", act)
		}
		runner.advance(act)
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for run_command macro action")
	}

	// 测试超时中止
	shortMacro := sdk.TerminalMacro{
		ID:      "m-timeout",
		Name:    "TimeoutMacro",
		Enabled: true,
		Steps: []sdk.TerminalMacroStep{
			{ID: "s1", Expect: "NeverAppears:", ActionType: "send_text", SendText: "hi", TimeoutSec: 1},
		},
	}
	if err := runner.start(shortMacro); err != nil {
		t.Fatalf("start timeout macro: %v", err)
	}
	deadline := time.After(1800 * time.Millisecond)
	for {
		select {
		case ev := <-runner.states:
			if ev.Phase == "timeout" {
				return
			}
		case <-deadline:
			t.Fatal("expected macro timeout event")
		}
	}
}
