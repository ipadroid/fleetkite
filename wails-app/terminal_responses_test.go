package main

import (
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

func TestTerminalResponsesScopePauseAndCooldown(t *testing.T) {
	matcher := newTerminalResponses()
	matcher.settleDelay = 20 * time.Millisecond
	defer matcher.close()

	rule := sdk.AutoRespondRule{ID: "prompt", Name: "Prompt", Pattern: "^fixture:$", IsRegex: true,
		ActionType: "send_text", ResponseText: "reply", AppendEnter: true, CooldownMS: 3000}
	matcher.configure([]sdk.AutoRespondRule{rule})
	matcher.receive([]byte("\x1b[33mfix"))
	matcher.receive([]byte("ture:\x1b[0m"))
	var previous terminalResponseMatch
	select {
	case previous = <-matcher.pending:
		if previous.reply != "reply" || !previous.enter || !matcher.current(previous) {
			t.Fatalf("unexpected response: %+v", previous)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("chunked, colored prompt did not match")
	}
	matcher.receive([]byte("\r\nfixture:"))
	select {
	case <-matcher.pending:
		t.Fatal("response repeated in cooldown")
	case <-time.After(60 * time.Millisecond):
	}
	matcher.configure(nil)
	if matcher.current(previous) {
		t.Fatal("queued response remained valid after pause")
	}
	matcher.receive([]byte("fixture:"))
	matcher.configure([]sdk.AutoRespondRule{rule})
	matcher.receive([]byte("fixture:"))
	select {
	case <-matcher.pending:
		t.Fatal("pause reset the cooldown")
	case <-time.After(60 * time.Millisecond):
	}
	matcher.mu.Lock()
	matcher.hits[rule.ID] = time.Now().Add(-4 * time.Second)
	matcher.mu.Unlock()
	matcher.receive([]byte("\r\nfixture:"))
	select {
	case <-matcher.pending:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("response did not resume after cooldown")
	}
}

func TestTerminalSecretRequiresCurrentApproval(t *testing.T) {
	matcher := newTerminalResponses()
	matcher.settleDelay = 20 * time.Millisecond
	defer matcher.close()

	rule := sdk.AutoRespondRule{ID: "secret", Name: "Password", Pattern: "Password:", ActionType: "send_secret",
		SecretRef: 1, OneShot: true, CooldownMS: 3000}
	matcher.configure([]sdk.AutoRespondRule{rule})
	matcher.receive([]byte("prefix Password:\r\n"))
	time.Sleep(50 * time.Millisecond)
	if matcher.approve(rule.ID) {
		t.Fatal("credential prompt allowed a partial match")
	}
	matcher.receive([]byte("Password: "))
	select {
	case <-matcher.pending:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("credential prompt did not trigger")
	}
	if !matcher.approve(rule.ID) || matcher.approve(rule.ID) {
		t.Fatal("credential release was unavailable or replayable")
	}
	matcher.configure([]sdk.AutoRespondRule{rule})
	matcher.receive([]byte("Password: "))
	time.Sleep(50 * time.Millisecond)
	if matcher.approve(rule.ID) {
		t.Fatal("reconfiguration reset one-shot behavior")
	}
}

func TestTerminalResponsesIgnoreScrollOutputAndUserEcho(t *testing.T) {
	matcher := newTerminalResponses()
	matcher.settleDelay = 30 * time.Millisecond
	defer matcher.close()

	sendRule := sdk.AutoRespondRule{
		ID: "auto-test", Name: "Test", Pattern: "test",
		ActionType: "send_text", ResponseText: "test1a", AppendEnter: true, CooldownMS: 1000,
	}
	notifyRule := sdk.AutoRespondRule{
		ID: "notify-err", Name: "ErrNotify", Pattern: "FATAL_ERR",
		ActionType: "notify", CooldownMS: 1000,
	}
	matcher.configure([]sdk.AutoRespondRule{sendRule, notifyRule})

	// 场景 1：执行 ll，中间滚动行包含 {{.test_dir}}，最后回到 shell 提示符，不得触发 send_text。
	matcher.noteUserInput([]byte("ll\r"))
	matcher.receive([]byte("ll\r\n"))
	matcher.receive([]byte("dr-xr-x 2 root root 4096 Dec 24 2025 {{.test_dir}}\r\n"))
	matcher.receive([]byte("vmutls-linux-amd64.tar.gz\r\n"))
	matcher.receive([]byte("[root@host ~]# "))
	select {
	case m := <-matcher.pending:
		t.Fatalf("scrolling ll output unexpectedly triggered auto-respond: %+v", m)
	case <-time.After(80 * time.Millisecond):
	}

	// 场景 2：用户在命令行或底部输入框直接输入含 test 的命令，回显行不得触发 send_text。
	matcher.noteUserInput([]byte("echo test\r"))
	matcher.receive([]byte("echo test\r\n"))
	matcher.receive([]byte("test\r\n[root@host ~]# "))
	select {
	case m := <-matcher.pending:
		t.Fatalf("user command echo unexpectedly triggered auto-respond: %+v", m)
	case <-time.After(80 * time.Millisecond):
	}

	// 场景 3：滚动输出中的 FATAL_ERR 仍可触发仅通知规则 notify。
	matcher.receive([]byte("2026 FATAL_ERR disk full\r\n[root@host ~]# "))
	select {
	case m := <-matcher.pending:
		if m.id != "notify-err" || m.action != "notify" {
			t.Fatalf("expected notify match, got %+v", m)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("notify rule did not trigger on scrolled log line")
	}

	// 场景 4：真正停在交互提示行等待输入时，静默后精准触发 send_text。
	matcher.receive([]byte("\r\nConfirm test action? [y/n]: "))
	select {
	case m := <-matcher.pending:
		if m.id != "auto-test" || m.reply != "test1a" {
			t.Fatalf("unexpected prompt match: %+v", m)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("settled interactive prompt did not trigger send_text")
	}

	// 场景 5：run_command 仅在静默提示行触发，并携带关联指令 ID。
	cmdRule := sdk.AutoRespondRule{
		ID: "auto-cmd", Name: "InspectDisk", Pattern: "ops@box:~$",
		ActionType: "run_command", CommandID: "builtin-1", AppendEnter: true, CooldownMS: 1000,
	}
	matcher.configure([]sdk.AutoRespondRule{cmdRule})
	matcher.receive([]byte("ops@box:~$ "))
	select {
	case m := <-matcher.pending:
		if m.id != "auto-cmd" || m.action != "run_command" || m.commandID != "builtin-1" || !m.enter {
			t.Fatalf("unexpected run_command match: %+v", m)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("settled prompt did not trigger run_command")
	}
}
