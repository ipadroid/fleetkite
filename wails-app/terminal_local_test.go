package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
)

func dialTerminalSocket(t *testing.T, rawURL string, cols, rows int) (*websocket.Conn, string, string) {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse terminal url %q: %v", rawURL, err)
	}
	origin := parsed.Scheme + "://" + parsed.Host
	wsURL := "ws://" + parsed.Host + "/terminal/socket"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {origin}})
	if err != nil {
		t.Fatalf("dial terminal websocket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	if err := conn.WriteJSON(terminalControl{Type: "open", Token: parsed.Fragment, Cols: cols, Rows: rows}); err != nil {
		t.Fatalf("send open frame: %v", err)
	}
	return conn, parsed.Fragment, wsURL
}

func waitForTerminalReady(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("wait for ready: %v", err)
		}
		if kind == websocket.BinaryMessage {
			continue
		}
		var ctrl terminalControl
		if err := json.Unmarshal(data, &ctrl); err != nil {
			continue
		}
		if ctrl.Type == "error" || ctrl.Type == "expired" {
			t.Fatalf("unexpected terminal error control: %+v", ctrl)
		}
		if ctrl.Type == "ready" {
			return ctrl.Text
		}
	}
}

func readTerminalUntilOutput(t *testing.T, conn *websocket.Conn, substr string) string {
	t.Helper()
	var buf strings.Builder
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("reading output for %q (got %q): %v", substr, buf.String(), err)
		}
		if kind == websocket.BinaryMessage {
			buf.Write(data)
			if strings.Contains(buf.String(), substr) {
				return buf.String()
			}
		} else {
			var ctrl terminalControl
			if json.Unmarshal(data, &ctrl) == nil && (ctrl.Type == "response" || ctrl.Type == "macro-state" || ctrl.Type == "rtt") {
				t.Fatalf("unexpected SSH-exclusive control message in local session: %+v", ctrl)
			}
		}
	}
}

func TestLocalTerminalCapability(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	capInfo := app.GetLocalTerminalCapability()
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if !capInfo.Supported || capInfo.Backend != "pty" || capInfo.Shell == "" {
			t.Fatalf("expected supported Unix PTY capability, got %+v", capInfo)
		}
	}
	if capInfo.Platform != runtime.GOOS {
		t.Fatalf("expected platform %q, got %q", runtime.GOOS, capInfo.Platform)
	}
}

func TestLocalTerminalRealPTYSessionLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY real shell test runs on Unix platforms")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")

	app, cleanup := setupTestApp(t)
	defer cleanup()
	t.Cleanup(func() { app.shutdownTerminal(nil) })

	// 配置全局自动应答规则，验证本机会话严格隔离不会误触发 SSH 自动应答。
	if err := app.SaveAutoRespondRules([]sdk.AutoRespondRule{{
		TerminalScope: sdk.TerminalScope{ScopeType: "global"},
		ID:            "local-should-not-fire",
		Name:          "NoLocalAuto",
		Pattern:       "LOCAL_PROMPT_TOKEN",
		ActionType:    "send_text",
		ResponseText:  "SHOULD_NOT_SEND",
		AppendEnter:   true,
		CooldownMS:    1000,
		Enabled:       true,
	}}); err != nil {
		t.Fatal(err)
	}

	rawURL, err := app.StartLocalTerminalTab("zh")
	if err != nil {
		t.Fatalf("StartLocalTerminalTab: %v", err)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("mode") != "local" || parsed.Query().Get("lang") != "zh" || parsed.Fragment == "" {
		t.Fatalf("unexpected local terminal URL: %q", rawURL)
	}

	conn, token, wsURL := dialTerminalSocket(t, rawURL, 95, 28)
	readyLabel := waitForTerminalReady(t, conn)
	if readyLabel == "" {
		t.Fatal("expected non-empty local shell ready label")
	}

	// 验证 SSH 专属能力对本机票据均不可用。
	if _, err := app.ReconnectTerminalTab(token, ""); err == nil {
		t.Fatal("ReconnectTerminalTab must reject local sessions")
	}
	if _, err := app.ListTerminalFiles(token, ""); err == nil {
		t.Fatal("ListTerminalFiles must reject local sessions")
	}
	if _, err := app.GetTerminalProxyState(token); err == nil {
		t.Fatal("GetTerminalProxyState must reject local sessions")
	}
	if _, err := app.SampleTerminalHostMetrics(token); err == nil {
		t.Fatal("SampleTerminalHostMetrics must reject local sessions")
	}

	// 即使前端恶意或误发送 SSH 控制帧，服务端也必须忽略而不触发。
	_ = conn.WriteJSON(terminalControl{Type: "responses", Enabled: true})
	_ = conn.WriteJSON(terminalControl{Type: "macro-run", Text: "missing"})
	_ = conn.WriteJSON(terminalControl{Type: "keepalive"})

	// 1. 验证真实 PTY 输入/输出与不会触发自动应答。
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("printf 'LOCAL_PTY_OK\\nLOCAL_PROMPT_TOKEN\\n'\r")); err != nil {
		t.Fatal(err)
	}
	out := readTerminalUntilOutput(t, conn, "LOCAL_PROMPT_TOKEN")
	if strings.Contains(out, "SHOULD_NOT_SEND") {
		t.Fatalf("auto-respond leaked into local session: %q", out)
	}

	// 2. 验证窗口 resize 真实生效（通过 stty size 读取内核 PTY 窗口尺寸）。
	if err := conn.WriteJSON(terminalControl{Type: "resize", Cols: 121, Rows: 41}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("stty size\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntilOutput(t, conn, "41 121")

	// 3. 验证正常退出：输入 exit 后收到 exit 控制消息，且票据自动失效不可复用。
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("exit 0\r")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	gotExit := false
	for !gotExit {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for exit control message: %v", err)
		}
		if kind == websocket.TextMessage {
			var ctrl terminalControl
			if json.Unmarshal(data, &ctrl) == nil && ctrl.Type == "exit" {
				if ctrl.Text != "" {
					t.Fatalf("expected clean exit status, got %q", ctrl.Text)
				}
				gotExit = true
			}
		}
	}

	// 复用已退出票据必须返回 expired。
	origin := "http://" + parsed.Host
	reuseConn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {origin}})
	if err != nil {
		t.Fatalf("dial reuse socket: %v", err)
	}
	defer reuseConn.Close()
	_ = reuseConn.SetReadDeadline(time.Now().Add(4 * time.Second))
	if err := reuseConn.WriteJSON(terminalControl{Type: "open", Token: token, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	var ctrl terminalControl
	if err := reuseConn.ReadJSON(&ctrl); err != nil || ctrl.Type != "expired" {
		t.Fatalf("expected expired control after local exit, got %+v (%v)", ctrl, err)
	}
}

func TestLocalTerminalCloseAndDisconnectCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY cleanup test runs on Unix platforms")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")

	app, cleanup := setupTestApp(t)
	defer cleanup()
	t.Cleanup(func() { app.shutdownTerminal(nil) })

	// 场景 A：通过 CloseHostTerminal 主动关闭标签，触发后台 PTY 与进程清理。
	rawURL, err := app.StartLocalTerminalTab("en")
	if err != nil {
		t.Fatal(err)
	}
	conn, token, _ := dialTerminalSocket(t, rawURL, 80, 24)
	waitForTerminalReady(t, conn)

	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("printf 'ALIVE_BEFORE_CLOSE\\n'\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntilOutput(t, conn, "ALIVE_BEFORE_CLOSE")

	app.CloseHostTerminal(token)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, readErr := conn.ReadMessage(); readErr == nil {
		t.Fatal("expected WebSocket to close after CloseHostTerminal")
	}
	if app.terminal != nil {
		app.terminal.mu.Lock()
		_, exists := app.terminal.tickets[token]
		app.terminal.mu.Unlock()
		if exists {
			t.Fatal("expected local ticket to be deleted after CloseHostTerminal")
		}
	}

	// 场景 B：WebSocket 客户端直接断开，后端应清理本机会话并删除票据。
	rawURL2, err := app.StartLocalTerminalTab("en")
	if err != nil {
		t.Fatal(err)
	}
	conn2, token2, _ := dialTerminalSocket(t, rawURL2, 80, 24)
	waitForTerminalReady(t, conn2)
	_ = conn2.Close()

	deadline := time.Now().Add(5 * time.Second)
	for {
		app.terminal.mu.Lock()
		_, stillExists := app.terminal.tickets[token2]
		app.terminal.mu.Unlock()
		if !stillExists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected local ticket to be cleaned up after WebSocket disconnect")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestLocalAndSSHTabsIndependent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY independence test runs on Unix platforms")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/bin/sh")

	app, cleanup := setupTestApp(t)
	defer cleanup()
	t.Cleanup(func() { app.shutdownTerminal(nil) })

	port, hostKey, _, _, _, _ := startTestTerminalSSH(t)
	const ip = "127.0.0.1"
	if err := util.AddKnownHost(ip, port, hostKey, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	hostID, err := app.CreateHost(&sdk.Host{
		Name: "SSHNode", IP: ip, Port: port, User: "terminal-user", Password: "test-ssh-password",
	})
	if err != nil {
		t.Fatal(err)
	}

	sshURL, err := app.StartTerminalTab(hostID, "zh")
	if err != nil {
		t.Fatal(err)
	}
	localURL1, err := app.StartLocalTerminalTab("zh")
	if err != nil {
		t.Fatal(err)
	}
	localURL2, err := app.StartLocalTerminalTab("zh")
	if err != nil {
		t.Fatal(err)
	}

	sshConn, sshToken, _ := dialTerminalSocket(t, sshURL, 80, 24)
	waitForTerminalReady(t, sshConn)

	localConn1, localToken1, _ := dialTerminalSocket(t, localURL1, 80, 24)
	waitForTerminalReady(t, localConn1)

	localConn2, localToken2, _ := dialTerminalSocket(t, localURL2, 80, 24)
	waitForTerminalReady(t, localConn2)

	// 向三个会话分别写入唯一标记，验证输入输出完全隔离。
	if err := localConn1.WriteMessage(websocket.BinaryMessage, []byte("printf 'TAG_LOCAL_1\\n'\r")); err != nil {
		t.Fatal(err)
	}
	if err := localConn2.WriteMessage(websocket.BinaryMessage, []byte("printf 'TAG_LOCAL_2\\n'\r")); err != nil {
		t.Fatal(err)
	}
	if err := sshConn.WriteMessage(websocket.BinaryMessage, []byte("TAG_SSH_1\r")); err != nil {
		t.Fatal(err)
	}

	out1 := readTerminalUntilOutput(t, localConn1, "TAG_LOCAL_1")
	out2 := readTerminalUntilOutput(t, localConn2, "TAG_LOCAL_2")
	outSSH := readTerminalUntilOutput(t, sshConn, "TAG_SSH_1")
	if strings.Contains(out1, "TAG_LOCAL_2") || strings.Contains(out1, "TAG_SSH_1") {
		t.Fatalf("local tab 1 leaked output from other tabs: %q", out1)
	}
	if strings.Contains(out2, "TAG_LOCAL_1") || strings.Contains(out2, "TAG_SSH_1") {
		t.Fatalf("local tab 2 leaked output from other tabs: %q", out2)
	}
	if strings.Contains(outSSH, "TAG_LOCAL_1") || strings.Contains(outSSH, "TAG_LOCAL_2") {
		t.Fatalf("SSH tab leaked output from local tabs: %q", outSSH)
	}

	// 关闭本地标签 1 不影响本地标签 2 与 SSH 会话。
	app.CloseHostTerminal(localToken1)
	if err := localConn2.WriteMessage(websocket.BinaryMessage, []byte("printf 'LOCAL_2_STILL_ALIVE\\n'\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntilOutput(t, localConn2, "LOCAL_2_STILL_ALIVE")

	if err := sshConn.WriteMessage(websocket.BinaryMessage, []byte("SSH_STILL_ALIVE\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntilOutput(t, sshConn, "SSH_STILL_ALIVE")

	// 关闭 SSH 会话也不影响本地标签 2。
	app.CloseHostTerminal(sshToken)
	if err := localConn2.WriteMessage(websocket.BinaryMessage, []byte("printf 'LOCAL_2_AFTER_SSH_CLOSE\\n'\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntilOutput(t, localConn2, "LOCAL_2_AFTER_SSH_CLOSE")

	app.CloseHostTerminal(localToken2)
	_ = os.RemoveAll(home)
}
