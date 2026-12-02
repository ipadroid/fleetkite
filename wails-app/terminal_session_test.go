package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type testTerminalSize struct {
	Cols, Rows, Width, Height uint32
}

func startTestTerminalSSH(t *testing.T, fileRoot ...string) (int, ssh.PublicKey, *atomic.Int32, <-chan testTerminalSize, <-chan testTerminalSize, <-chan struct{}) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	auth := &atomic.Int32{}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			auth.Add(1)
			if conn.User() != "terminal-user" || string(password) != "test-ssh-password" {
				return nil, ssh.ErrNoAuth
			}
			return nil, nil
		},
	}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	pty := make(chan testTerminalSize, 2)
	resize := make(chan testTerminalSize, 2)
	disconnected := make(chan struct{}, 2)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				server, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer server.Close()
				defer func() { disconnected <- struct{}{} }()
				go ssh.DiscardRequests(requests)
				for request := range channels {
					if request.ChannelType() != "session" {
						_ = request.Reject(ssh.UnknownChannelType, "expected session")
						continue
					}
					ch, requests, err := request.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							switch req.Type {
							case "subsystem":
								var subsystem struct{ Name string }
								if len(fileRoot) == 0 || ssh.Unmarshal(req.Payload, &subsystem) != nil || subsystem.Name != "sftp" {
									_ = req.Reply(false, nil)
									continue
								}
								_ = req.Reply(true, nil)
								server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(fileRoot[0]))
								if err == nil {
									_ = server.Serve()
									_ = server.Close()
								}
								return
							case "pty-req":
								var parsed struct {
									Term                      string
									Cols, Rows, Width, Height uint32
									Modes                     string
								}
								accept := ssh.Unmarshal(req.Payload, &parsed) == nil && parsed.Term == "xterm-256color"
								_ = req.Reply(accept, nil)
								if accept {
									pty <- testTerminalSize{Cols: parsed.Cols, Rows: parsed.Rows}
								}
							case "shell":
								_ = req.Reply(true, nil)
								go func() {
									_, _ = io.WriteString(ch, "test shell ready\r\n")
									buf := make([]byte, 4096)
									for {
										n, err := ch.Read(buf)
										if n > 0 {
											chunk := buf[:n]
											_, _ = ch.Write(chunk)
											if strings.Contains(string(chunk), "trigger-prompt") {
												_, _ = io.WriteString(ch, "\r\nProceed? [y/n]: ")
											}
										}
										if err != nil {
											return
										}
									}
								}()
							case "exec":
								var command struct{ Command string }
								if ssh.Unmarshal(req.Payload, &command) != nil || command.Command != "printf fleetkite-fixture" {
									_ = req.Reply(false, nil)
									continue
								}
								_ = req.Reply(true, nil)
								_, _ = io.WriteString(ch, "fleetkite-fixture")
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{}))
								_ = ch.Close()
							case "window-change":
								var size testTerminalSize
								if ssh.Unmarshal(req.Payload, &size) == nil {
									resize <- size
								}
							default:
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port, signer.PublicKey(), auth, pty, resize, disconnected
}

func TestHostTerminalWebSocket(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	app, cleanup := setupTestApp(t)
	defer cleanup()
	t.Cleanup(func() { app.shutdownTerminal(nil) })
	remote := t.TempDir()
	if err := os.Mkdir(filepath.Join(remote, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	port, hostKey, auth, pty, sizes, disconnected := startTestTerminalSSH(t, remote)
	const hostIP = "127.0.0.1"
	_, err := app.CreateHost(&sdk.Host{Name: "Other site", IP: hostIP, Port: 1, User: "other-user"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := app.CreateHost(&sdk.Host{
		Name: "Terminal site", IP: hostIP, Port: port, User: "terminal-user", Password: "test-ssh-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartHostTerminal(id+1, "en"); err == nil {
		t.Fatal("an unknown asset ID was accepted")
	}

	rawURL, err := app.StartHostTerminal(id, "en")
	if err != nil {
		t.Fatal(err)
	}
	pageURL, err := url.Parse(rawURL)
	if err != nil || pageURL.Scheme != "http" || pageURL.Hostname() != hostIP || pageURL.Fragment == "" ||
		strings.Contains(rawURL, "test-ssh-password") {
		t.Fatalf("invalid terminal URL: %v", err)
	}
	origin := pageURL.Scheme + "://" + pageURL.Host
	socketURL := "ws://" + pageURL.Host + "/terminal/socket"
	for _, testOrigin := range []string{"", "https://example.invalid"} {
		conn, response, err := websocket.DefaultDialer.Dial(socketURL, http.Header{"Origin": {testOrigin}})
		if conn != nil {
			_ = conn.Close()
		}
		if response != nil {
			defer response.Body.Close()
		}
		if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("unexpected origin check result for %q: %v", testOrigin, err)
		}
	}
	client := &http.Client{Timeout: 3 * time.Second}
	request, _ := http.NewRequest(http.MethodGet, rawURL, nil)
	request.Host = "example.invalid"
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected HTTP host check result: %d", response.StatusCode)
	}
	response, err = client.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("terminal page unavailable or cacheable: %d", response.StatusCode)
	}

	open := func(token string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(socketURL, http.Header{"Origin": {origin}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteJSON(terminalControl{Type: "open", Token: token, Cols: 103, Rows: 31}); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	assertControl := func(conn *websocket.Conn, kind, contains, stage string) {
		t.Helper()
		var control terminalControl
		if err := conn.ReadJSON(&control); err != nil || control.Type != kind || !strings.Contains(control.Text, contains) || control.Stage != stage {
			t.Fatalf("unexpected control message: %+v (%v)", control, err)
		}
	}
	assertSize := func(sizes <-chan testTerminalSize, cols, rows uint32) {
		t.Helper()
		select {
		case size := <-sizes:
			if size.Cols != cols || size.Rows != rows {
				t.Fatalf("unexpected PTY size: %+v", size)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("did not receive PTY dimensions")
		}
	}

	assertControl(open("invalid-ticket"), "expired", "", "")
	assertControl(open(pageURL.Fragment), "error", ssh.FingerprintSHA256(hostKey), "host_key")
	if auth.Load() != 0 {
		t.Fatal("untrusted SSH host received credentials")
	}
	if err := util.AddKnownHost(hostIP, port, hostKey, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	// A new page can be issued independently of a prior in-flight connection.
	trustedURL, err := app.StartHostTerminal(id, "en")
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := url.Parse(trustedURL)
	if err != nil {
		t.Fatal(err)
	}
	conn := open(trusted.Fragment)
	var banner strings.Builder
	var ready bool
	for !ready || !strings.Contains(banner.String(), "test shell ready") {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.BinaryMessage {
			banner.Write(data)
			continue
		}
		var control terminalControl
		if err := json.Unmarshal(data, &control); err != nil || control.Type != "ready" ||
			!strings.HasPrefix(control.Text, "Terminal site · terminal-user@127.0.0.1:") {
			t.Fatalf("unexpected terminal connection: %+v (%v)", control, err)
		}
		ready = true
	}
	if auth.Load() != 1 {
		t.Fatalf("unexpected SSH authentication count: %d", auth.Load())
	}
	assertSize(pty, 103, 31)
	assertControl(open(trusted.Fragment), "expired", "", "")
	if _, err := app.ListTerminalFiles("invalid-ticket", ""); err == nil {
		t.Fatal("SFTP accepted invalid ticket")
	}
	listing, err := app.ListTerminalFiles(trusted.Fragment, "")
	if err != nil || len(listing.Entries) != 1 || listing.Entries[0].Kind != "directory" || listing.Entries[0].Name != "folder" {
		t.Fatalf("unexpected SFTP listing: %+v, %v", listing, err)
	}
	transport, err := app.terminalFiles(trusted.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "fixture.txt")
	const content = "example file contents"
	if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := transport.withClient(func(client *sftp.Client) error {
		return uploadTerminalFile(transport.ctx, client, filename, listing.Path)
	}); err != nil {
		t.Fatal(err)
	}
	if err := transport.withClient(func(client *sftp.Client) error {
		return uploadTerminalFile(transport.ctx, client, filename, listing.Path)
	}); err == nil {
		t.Fatal("SFTP replaced an existing remote file")
	}
	download := filepath.Join(t.TempDir(), "download.txt")
	if err := transport.withClient(func(client *sftp.Client) error {
		return downloadTerminalFile(transport.ctx, client, listing.Path+"/fixture.txt", download)
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(download); err != nil || string(data) != content {
		t.Fatalf("download did not match: %v", err)
	}
	for _, mutation := range []struct{ name, newName, operation string }{
		{"new-dir", "", "mkdir"}, {"fixture.txt", "renamed.txt", "rename"}, {"renamed.txt", "", "delete"}, {"new-dir", "", "delete"},
	} {
		if err := app.ChangeTerminalFile(trusted.Fragment, listing.Path, mutation.name, mutation.newName, mutation.operation); err != nil {
			t.Fatalf("SFTP %s failed: %v", mutation.operation, err)
		}
	}
	if err := app.UploadDroppedTerminalFiles(trusted.Fragment, listing.Path, []string{filename}); err != nil {
		t.Fatalf("dropped file upload failed: %v", err)
	}

	if auth.Load() != 1 {
		t.Fatal("SFTP opened a new SSH connection")
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("terminal input\r")); err != nil {
		t.Fatal(err)
	}
	const expectedEcho = "terminal input\r"
	var echo strings.Builder
	for echo.Len() < len(expectedEcho) {
		kind, data, err := conn.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			t.Fatalf("unexpected PTY echo %q: %v", data, err)
		}
		echo.Write(data)
	}
	if echo.String() != expectedEcho {
		t.Fatalf("unexpected PTY echo %q", echo.String())
	}
	if err := conn.WriteJSON(terminalControl{Type: "resize", Cols: 120, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	assertSize(sizes, 120, 40)
	app.CloseHostTerminal(trusted.Fragment)
	_, _, err = conn.ReadMessage()
	if networkError, ok := err.(net.Error); err == nil || (ok && networkError.Timeout()) {
		t.Fatalf("revoking link did not close its WebSocket: %v", err)
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("revoking link did not close its SSH connection")
	}
	assertControl(open(trusted.Fragment), "expired", "", "")
	if _, err := app.ListTerminalFiles(trusted.Fragment, ""); err == nil {
		t.Fatal("SFTP ticket survived session close")
	}
}

func TestAssetExecutionKeepsSameEndpointHostsSeparate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	app, cleanup := setupTestApp(t)
	defer cleanup()

	port, key, attempts, _, _, _ := startTestTerminalSSH(t)
	const ip = "127.0.0.1"
	if err := util.AddKnownHost(ip, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	createAsset := func(name, password string) int64 {
		t.Helper()
		id, err := app.CreateHost(&sdk.Host{Name: name, IP: ip, Port: port, User: "terminal-user", Password: password})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := createAsset("Shanghai", "test-ssh-password")
	second := createAsset("Shenzhen", "invalid-password")
	project, err := app.CreateProject(&sdk.Project{Name: "Same endpoint assets", Config: `
plays:
  - name: Verify asset identity
    hosts: "127.0.0.1,127.0.0.1"
    serial: 1
    tasks:
      - name: Identify host
        type: debug
        args: {msg: connected}
`})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.sdk.Runner().Execute(context.Background(), project, nil); err == nil {
		t.Fatal("the asset with invalid credentials should fail even after the first asset connects")
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected both assets to authenticate independently, got %d attempts", attempts.Load())
	}
	if result, err := app.PingHost(second); err != nil || result.Success || result.SSHStage != "authentication" ||
		!strings.Contains(result.Error, "unable to authenticate") {
		t.Fatalf("unexpected SSH authentication diagnostic: %+v (%v)", result, err)
	}
	executions, err := app.ListExecutions(project, 1)
	if err != nil || len(executions) != 1 {
		t.Fatalf("expected one persisted execution, got %d: %v", len(executions), err)
	}
	details, err := app.GetExecutionDetails(executions[0].ID)
	if err != nil || details == nil {
		t.Fatalf("execution details missing: %v", err)
	}
	ended := map[int64]sdk.Progress{}
	for _, event := range details.Events {
		if event.Type == "host_end" {
			ended[event.AssetID] = event
		}
	}
	if len(ended) != 2 || ended[first].Status != "ok" || ended[second].Status != "failed" {
		t.Fatalf("expected distinct successful and failed host results, got %+v", ended)
	}
	if ended[first].HostName != "Shanghai" || ended[second].HostName != "Shenzhen" ||
		ended[second].Host != ip || ended[second].HostPort != port || ended[second].HostUser != "terminal-user" {
		t.Fatalf("incorrect saved host identity: %+v", ended)
	}
}

func TestAdHocSelectedHostOutputAndReport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	app, cleanup := setupTestApp(t)
	defer cleanup()
	port, key, attempts, _, _, _ := startTestTerminalSSH(t)
	const ip = "127.0.0.1"
	if err := util.AddKnownHost(ip, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	selected, err := app.CreateHost(&sdk.Host{Name: "Selected", IP: ip, Port: port, User: "terminal-user", Password: "test-ssh-password"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.CreateHost(&sdk.Host{Name: "Other", IP: ip, Port: port, User: "terminal-user", Password: "bad-password"})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan sdk.Progress, 1)
	id, err := app.sdk.Runner().StartAdHoc(context.Background(), []int64{selected, selected}, "printf fleetkite-fixture", func(progress sdk.Progress) {
		if progress.Type == "execution_"+progress.Status {
			done <- progress
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result.Status != "success" {
			t.Fatalf("unexpected task failure: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the command")
	}
	if attempts.Load() != 1 {
		t.Fatal("command ran on a duplicate or unselected target")
	}
	details, err := app.GetExecutionDetails(id)
	if err != nil || details == nil {
		t.Fatalf("missing ad hoc details: %v", err)
	}
	var found bool
	for _, event := range details.Events {
		if event.AssetID != selected {
			t.Fatalf("unexpected selected host: %+v", event)
		}
		if event.Type == "task_end" && strings.Contains(event.Line, "fleetkite-fixture") {
			found = true
		}
	}
	if !found {
		t.Fatal("stdout was not retained for execution audit")
	}
	report, err := app.sdk.Executions().Report(context.Background(), id)
	if err != nil || report.SuccessServers != 1 || report.Servers[0].AssetID != selected {
		t.Fatalf("incorrect saved command report: %+v, %v", report, err)
	}
}

func TestTerminalConcurrentDownloadAndBrowse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	remoteRoot := t.TempDir()
	payload := make([]byte, 8<<20) // 8 MiB
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	remoteFile := filepath.Join(remoteRoot, "large.bin")
	if err := os.WriteFile(remoteFile, payload, 0600); err != nil {
		t.Fatal(err)
	}

	app, cleanup := setupTestApp(t)
	defer cleanup()
	port, key, attempts, _, _, _ := startTestTerminalSSH(t, remoteRoot)
	const ip = "127.0.0.1"
	if err := util.AddKnownHost(ip, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	hostID, err := app.CreateHost(&sdk.Host{Name: "SFTPNode", IP: ip, Port: port, User: "terminal-user", Password: "test-ssh-password"})
	if err != nil {
		t.Fatal(err)
	}

	rawURL, err := app.StartTerminalTab(hostID, "zh")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Fragment
	defer app.CloseHostTerminal(token)

	wsURL := "ws://" + parsed.Host + "/terminal/socket"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://" + parsed.Host}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(terminalControl{Type: "open", Token: token, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.TextMessage {
			var ctrl terminalControl
			if json.Unmarshal(data, &ctrl) == nil && ctrl.Type == "ready" {
				break
			}
		}
	}

	transport, err := app.terminalFiles(token)
	if err != nil {
		t.Fatal(err)
	}

	destPath := filepath.Join(t.TempDir(), "downloaded.bin")
	started := make(chan struct{})
	downloadDone := make(chan error, 1)
	var progressCount atomic.Int32
	var lastBytes atomic.Int64

	go func() {
		downloadDone <- transport.withTransferClient(transport.ctx, true, func(client *sftp.Client) error {
			return transferTerminalPathWithProgress(
				transport.ctx,
				remoteTerminalFS(client),
				localTerminalFS,
				filepath.ToSlash(remoteFile),
				filepath.ToSlash(destPath),
				"concurrent-test",
				true,
				func(p terminalTransferProgress) {
					if p.Phase == "transferring" && p.TransferredBytes > 0 {
						if progressCount.Add(1) == 1 {
							close(started)
						}
						lastBytes.Store(p.TransferredBytes)
					}
				},
			)
		})
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for transfer progress")
	}

	// 下载进行期间连续并发调用目录浏览，必须正常返回、复用持久浏览通道且不被下载阻塞。
	for i := 0; i < 2; i++ {
		dir, err := app.ListTerminalFiles(token, filepath.ToSlash(remoteRoot))
		if err != nil {
			t.Fatalf("concurrent ListTerminalFiles #%d failed during download: %v", i+1, err)
		}
		if len(dir.Entries) != 1 || dir.Entries[0].Name != "large.bin" {
			t.Fatalf("unexpected directory listing: %+v", dir.Entries)
		}
	}

	if err := <-downloadDone; err != nil {
		t.Fatalf("download failed: %v", err)
	}
	if attempts.Load() < 2 {
		t.Fatalf("expected dedicated SSH connection for background transfer, got %d SSH auth attempts", attempts.Load())
	}
	if lastBytes.Load() != int64(len(payload)) {
		t.Fatalf("expected final progress %d, got %d", len(payload), lastBytes.Load())
	}
	got, err := os.ReadFile(destPath)
	if err != nil || len(got) != len(payload) || got[0] != payload[0] || got[len(got)-1] != payload[len(payload)-1] {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(got))
	}
}

func TestTerminalAutoRespondEndToEnd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	app, cleanup := setupTestApp(t)
	defer cleanup()
	port, key, _, _, _, _ := startTestTerminalSSH(t)
	const ip = "127.0.0.1"
	if err := util.AddKnownHost(ip, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	hostID, err := app.CreateHost(&sdk.Host{Name: "AutoNode", IP: ip, Port: port, User: "terminal-user", Password: "test-ssh-password"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SaveAutoRespondRules([]sdk.AutoRespondRule{{
		TerminalScope: sdk.TerminalScope{ScopeType: "global"},
		ID:            "auto-confirm",
		Name:          "Auto Confirm",
		Pattern:       "Proceed? [y/n]:",
		ActionType:    "send_text",
		ResponseText:  "yes-auto",
		AppendEnter:   true,
		CooldownMS:    3000,
		Enabled:       true,
	}}); err != nil {
		t.Fatal(err)
	}

	rawURL, err := app.StartTerminalTab(hostID, "zh")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Fragment
	defer app.CloseHostTerminal(token)

	wsURL := "ws://" + parsed.Host + "/terminal/socket"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://" + parsed.Host}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(terminalControl{Type: "open", Token: token, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.TextMessage {
			var ctrl terminalControl
			if json.Unmarshal(data, &ctrl) == nil && ctrl.Type == "ready" {
				break
			}
		}
	}

	// 开启自动应答
	if err := conn.WriteJSON(terminalControl{Type: "responses", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// 稍候确保服务端处理完配置帧，再模拟用户运行命令触发远端输出真实交互提示（无换行停留）
	time.Sleep(80 * time.Millisecond)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("trigger-prompt\r")); err != nil {
		t.Fatal(err)
	}

	var (
		gotNotice bool
		gotReply  bool
		output    strings.Builder
	)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for !gotNotice || !gotReply {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for auto-response failed (gotNotice=%v gotReply=%v output=%q): %v", gotNotice, gotReply, output.String(), err)
		}
		if kind == websocket.TextMessage {
			var ctrl terminalControl
			if json.Unmarshal(data, &ctrl) == nil && ctrl.Type == "response" && ctrl.Text == "Auto Confirm" {
				gotNotice = true
			}
		} else if kind == websocket.BinaryMessage {
			output.Write(data)
			if strings.Contains(output.String(), "yes-auto\r") {
				gotReply = true
			}
		}
	}
}
