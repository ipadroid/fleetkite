package plugins

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

var (
	_ plugin.WriteAwarePlugin = (*DockerPlugin)(nil)
	_ plugin.WriteAwarePlugin = (*PodmanPlugin)(nil)
)

type containerWriteReply struct {
	stdout      string
	stderr      string
	exitCode    int
	dropReceipt bool
}

// newMockSSHServerWithDrop 启动本地回环 SSH 服务，支持模拟丢回执（关闭通道但不发送 exit-status）。
func newMockSSHServerWithDrop(t *testing.T, cmdHandler func(cmd string) containerWriteReply) (plugin.ServerConnection, *[]string) {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("Failed to generate private key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("Failed to create signer: %v", err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}

	var recordedCmds []string
	var cmdsMu sync.Mutex

	go func() {
		for {
			tcpConn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sshConn, chans, reqs, err := ssh.NewServerConn(c, config)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() != "session" {
						_ = newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
						continue
					}
					channel, requests, err := newChannel.Accept()
					if err != nil {
						return
					}
					go func(ch ssh.Channel, in <-chan *ssh.Request) {
						defer ch.Close()
						for req := range in {
							if req.Type != "exec" {
								_ = req.Reply(false, nil)
								continue
							}
							var payload struct{ Command string }
							if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)

							cmdsMu.Lock()
							recordedCmds = append(recordedCmds, payload.Command)
							cmdsMu.Unlock()

							reply := cmdHandler(payload.Command)
							if reply.dropReceipt {
								// 模拟命令已发出但 SSH 通道在返回 exit-status 前中断
								return
							}
							if len(reply.stdout) > 0 {
								_, _ = ch.Write([]byte(reply.stdout))
							}
							if len(reply.stderr) > 0 {
								_, _ = ch.Stderr().Write([]byte(reply.stderr))
							}
							var exitStatus struct{ Status uint32 }
							exitStatus.Status = uint32(reply.exitCode)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(&exitStatus))
							return
						}
					}(channel, requests)
				}
			}(tcpConn)
		}
	}()

	clientConfig := &ssh.ClientConfig{
		User:            "test",
		Auth:            []ssh.AuthMethod{ssh.Password("test")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}
	client, err := ssh.Dial("tcp", listener.Addr().String(), clientConfig)
	if err != nil {
		_ = listener.Close()
		t.Fatalf("Failed to dial mock ssh server: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = listener.Close()
	})
	return &testServerConn{client: client}, &recordedCmds
}

type failNthSessionConn struct {
	plugin.ServerConnection
	failAt int32
	calls  atomic.Int32
}

func (c *failNthSessionConn) NewSession() (*ssh.Session, error) {
	if c.calls.Add(1) == c.failAt {
		return nil, errors.New("simulated session open failed")
	}
	return c.ServerConnection.NewSession()
}

func containerJournalPath(dataDir, address, user, binary, name string) string {
	key := sha256.Sum256([]byte(strings.Join([]string{address, user, binary, name}, "\x00")))
	return filepath.Join(dataDir, "container-recovery", fmt.Sprintf("%x.json", key))
}

func TestContainerWriteOutcomeBasics(t *testing.T) {
	for _, engine := range []struct {
		p       plugin.WriteAwarePlugin
		missing string
		code    int
	}{
		{&DockerPlugin{}, "Error: No such container: demo", 1},
		{&PodmanPlugin{}, "Error: no such container demo", 125},
	} {
		t.Run(engine.p.Name(), func(t *testing.T) {
			t.Run("check mode", func(t *testing.T) {
				t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
				conn, cmds := newMockSSHServerWithDrop(t, func(string) containerWriteReply {
					return containerWriteReply{}
				})
				ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
				res, writes, err := engine.p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{"name": "demo", "image": "alpine"})
				if err != nil || res.Status != plugin.StatusSkipped {
					t.Fatalf("got result=%+v err=%v; want skipped", res, err)
				}
				if writes != (plugin.WriteOutcome{}) {
					t.Fatalf("writes=%+v; want zero", writes)
				}
				if len(*cmds) != 0 {
					t.Fatalf("check mode ran commands: %v", *cmds)
				}
			})

			t.Run("invalid args", func(t *testing.T) {
				t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
				conn, cmds := newMockSSHServerWithDrop(t, func(string) containerWriteReply {
					return containerWriteReply{}
				})
				res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "demo"})
				if err == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("got result=%+v err=%v; want failed", res, err)
				}
				if writes != (plugin.WriteOutcome{}) {
					t.Fatalf("writes=%+v; want zero", writes)
				}
				if len(*cmds) != 0 {
					t.Fatalf("invalid args ran commands: %v", *cmds)
				}
			})

			t.Run("lock busy", func(t *testing.T) {
				dataDir := t.TempDir()
				t.Setenv("FLEETKITE_DATA_DIR", dataDir)
				conn, cmds := newMockSSHServerWithDrop(t, func(string) containerWriteReply {
					return containerWriteReply{}
				})
				journal := containerJournalPath(dataDir, conn.Address(), conn.GetClient().User(), engine.p.Name(), "demo")
				if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
					t.Fatal(err)
				}
				l := flock.New(journal+".lck", flock.SetPermissions(0o600))
				if err := l.Lock(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = l.Unlock() }()

				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				defer cancel()
				res, writes, err := engine.p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{"name": "demo", "image": "alpine"})
				if err == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("got result=%+v err=%v; want failed", res, err)
				}
				if writes != (plugin.WriteOutcome{}) {
					t.Fatalf("writes=%+v; want zero", writes)
				}
				if len(*cmds) != 0 {
					t.Fatalf("lock busy ran commands: %v", *cmds)
				}
			})

			t.Run("pure inspect error", func(t *testing.T) {
				t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
				conn, _ := newMockSSHServerWithDrop(t, func(string) containerWriteReply {
					return containerWriteReply{stderr: "permission denied", exitCode: 1}
				})
				res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "demo", "image": "alpine"})
				if err == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("got result=%+v err=%v; want failed", res, err)
				}
				if writes != (plugin.WriteOutcome{}) {
					t.Fatalf("writes=%+v; want zero", writes)
				}
			})

			for _, tc := range []struct {
				label, state, stdout, stderr string
				code                         int
			}{
				{"already absent", "absent", "", engine.missing, engine.code},
				{"already stopped", "stopped", "false:alpine:3\n", "", 0},
				{"already running", "started", "true:alpine:3\n", "", 0},
			} {
				t.Run(tc.label, func(t *testing.T) {
					t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
					conn, cmds := newMockSSHServerWithDrop(t, func(string) containerWriteReply {
						return containerWriteReply{stdout: tc.stdout, stderr: tc.stderr, exitCode: tc.code}
					})
					args := map[string]any{"name": "demo", "state": tc.state}
					if tc.state == "started" {
						args["image"] = "alpine:3"
					}
					res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, args)
					if err != nil || res.Status != plugin.StatusOk {
						t.Fatalf("got result=%+v err=%v; want ok", res, err)
					}
					if writes != (plugin.WriteOutcome{}) {
						t.Fatalf("writes=%+v; want zero", writes)
					}
					if len(*cmds) != 1 {
						t.Fatalf("expected only inspect, got %v", *cmds)
					}
				})
			}

			for _, tc := range []struct {
				label, state, inspectOut, inspectErr string
				inspectCode                          int
			}{
				{"run", "started", "", engine.missing, engine.code},
				{"start", "started", "false:alpine:3\n", "", 0},
				{"stop", "stopped", "true:alpine:3\n", "", 0},
				{"rm", "absent", "false:alpine:3\n", "", 0},
			} {
				t.Run("success_"+tc.label, func(t *testing.T) {
					t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
					conn, _ := newMockSSHServerWithDrop(t, func(cmd string) containerWriteReply {
						if strings.Contains(cmd, "container inspect") {
							return containerWriteReply{stdout: tc.inspectOut, stderr: tc.inspectErr, exitCode: tc.inspectCode}
						}
						return containerWriteReply{}
					})
					args := map[string]any{"name": "demo", "state": tc.state}
					if tc.state == "started" {
						args["image"] = "alpine:3"
					}
					res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, args)
					if err != nil || res.Status != plugin.StatusChanged {
						t.Fatalf("got result=%+v err=%v; want changed", res, err)
					}
					if writes != (plugin.WriteOutcome{Applied: true}) {
						t.Fatalf("writes=%+v; want {Applied:true}", writes)
					}
				})

				t.Run("session_fail_before_"+tc.label, func(t *testing.T) {
					t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
					base, _ := newMockSSHServerWithDrop(t, func(cmd string) containerWriteReply {
						if strings.Contains(cmd, "container inspect") {
							return containerWriteReply{stdout: tc.inspectOut, stderr: tc.inspectErr, exitCode: tc.inspectCode}
						}
						return containerWriteReply{}
					})
					conn := &failNthSessionConn{ServerConnection: base, failAt: 2}
					args := map[string]any{"name": "demo", "state": tc.state}
					if tc.state == "started" {
						args["image"] = "alpine:3"
					}
					res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, args)
					if err == nil || res.Status != plugin.StatusFailed {
						t.Fatalf("got result=%+v err=%v; want failed", res, err)
					}
					if writes != (plugin.WriteOutcome{}) {
						t.Fatalf("writes=%+v; want zero when session open fails before mutation", writes)
					}
				})

				t.Run("drop_receipt_"+tc.label, func(t *testing.T) {
					t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
					conn, _ := newMockSSHServerWithDrop(t, func(cmd string) containerWriteReply {
						if strings.Contains(cmd, "container inspect") {
							return containerWriteReply{stdout: tc.inspectOut, stderr: tc.inspectErr, exitCode: tc.inspectCode}
						}
						return containerWriteReply{dropReceipt: true}
					})
					args := map[string]any{"name": "demo", "state": tc.state}
					if tc.state == "started" {
						args["image"] = "alpine:3"
					}
					res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, args)
					if err == nil || res.Status != plugin.StatusFailed {
						t.Fatalf("got result=%+v err=%v; want failed", res, err)
					}
					if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
						t.Fatalf("writes=%+v; want {Unconfirmed:true}", writes)
					}
				})
			}
		})
	}
}

func TestContainerWriteOutcomeRecreateAndRecovery(t *testing.T) {
	oldID, nextID := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, engine := range []struct {
		p       plugin.WriteAwarePlugin
		missing string
		code    int
	}{
		{&DockerPlugin{}, "Error: No such container: ", 1},
		{&PodmanPlugin{}, "Error: no such container ", 125},
	} {
		t.Run(engine.p.Name(), func(t *testing.T) {
			for _, tc := range []struct {
				label      string
				state      string
				failStep   string
				dropStep   string
				sessionAt  int32
				wantStatus string
				wantErr    bool
				wantWrites plugin.WriteOutcome
			}{
				{
					label:      "commit success",
					state:      "running",
					wantStatus: plugin.StatusChanged,
					wantWrites: plugin.WriteOutcome{Applied: true},
				},
				{
					label:      "auto remove rejected before mutation",
					state:      "auto",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{},
				},
				{
					label:      "create session open failed",
					state:      "running",
					sessionAt:  3, // inspect(1), snapshot(2), create(3)
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{},
				},
				{
					label:      "create drop receipt",
					state:      "running",
					dropStep:   "create",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{Unconfirmed: true},
				},
				{
					label:      "backup fail then discard ok",
					state:      "running",
					failStep:   "backup",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{Applied: true, Unconfirmed: true},
				},
				{
					label:      "unhealthy then rollback ok preserves applied",
					state:      "running",
					failStep:   "unhealthy",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{Applied: true},
				},
				{
					label:      "start fail then rollback restart fail",
					state:      "running",
					failStep:   "start restart",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{Applied: true, Unconfirmed: true},
				},
				{
					label:      "commit cleanup drop receipt",
					state:      "running",
					dropStep:   "commit",
					wantStatus: plugin.StatusFailed,
					wantErr:    true,
					wantWrites: plugin.WriteOutcome{Applied: true, Unconfirmed: true},
				},
			} {
				t.Run("recreate_"+tc.label, func(t *testing.T) {
					t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
					exact := map[string]string{
						"stop -- '" + oldID + "'":           "stop",
						"rename -- '" + nextID + "' 'demo'": "promote",
						"start -- '" + nextID + "'":         "start",
						"rm -- '" + oldID + "'":             "commit",
						"rm -f -- '" + nextID + "'":         "discard",
						"rename -- '" + oldID + "' 'demo'":  "restore",
						"start -- '" + oldID + "'":          "restart",
					}
					var base plugin.ServerConnection
					base, _ = newMockSSHServerWithDrop(t, func(raw string) containerWriteReply {
						cmd := strings.TrimPrefix(raw, engine.p.Name()+" ")
						step, out := exact[cmd], ""
						switch {
						case strings.Contains(cmd, "{{.State.Running}}"):
							step, out = "inspect", "true:alpine:3"
						case strings.Contains(cmd, "AutoRemove"):
							step, out = "snapshot", oldID+":/demo:false:"+tc.state+":alpine:3"
							if tc.state == "auto" {
								out = oldID + ":/demo:true:running:alpine:3"
							}
						case strings.HasPrefix(cmd, "create --name 'fk-new-"):
							step, out = "create", nextID+"\n"
						case strings.HasPrefix(cmd, "rename -- '"+oldID+"' 'fk-old-"):
							step = "backup"
						case strings.HasPrefix(cmd, "container inspect ") && strings.HasSuffix(cmd, "'"+nextID+"'"):
							step, out = "verify", "\"demo\"\n"+`{"Status":"running","Health":{"Status":"healthy"}}`
							if strings.Contains(" "+tc.failStep+" ", " unhealthy ") {
								out = strings.Replace(out, "healthy", "unhealthy", 1)
							}
						case strings.HasPrefix(cmd, "container inspect ") && strings.HasSuffix(cmd, "'"+oldID+"'"):
							step, out = "check", "/demo:running"
						}
						if step == tc.dropStep && tc.dropStep != "" {
							return containerWriteReply{dropReceipt: true}
						}
						if step == "" || (tc.failStep != "" && strings.Contains(" "+tc.failStep+" ", " "+step+" ") && step != "unhealthy") {
							return containerWriteReply{stderr: step + " denied", exitCode: 1}
						}
						return containerWriteReply{stdout: out}
					})
					conn := base
					if tc.sessionAt > 0 {
						conn = &failNthSessionConn{ServerConnection: base, failAt: tc.sessionAt}
					}
					res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
						"name": "demo", "image": "alpine:4",
					})
					if (err != nil) != tc.wantErr {
						t.Fatalf("err=%v; wantErr=%v", err, tc.wantErr)
					}
					if res.Status != tc.wantStatus {
						t.Fatalf("status=%s; want %s", res.Status, tc.wantStatus)
					}
					if writes != tc.wantWrites {
						t.Fatalf("writes=%+v; want %+v", writes, tc.wantWrites)
					}
				})
			}

			t.Run("recovery_commit_rm_applied", func(t *testing.T) {
				dataDir := t.TempDir()
				t.Setenv("FLEETKITE_DATA_DIR", dataDir)
				token := strings.Repeat("A", 26)
				backup := "fk-old-" + token
				running := true
				conn, _ := newMockSSHServerWithDrop(t, func(raw string) containerWriteReply {
					cmd := strings.TrimPrefix(raw, engine.p.Name()+" ")
					switch {
					case strings.Contains(cmd, "AutoRemove") && strings.HasSuffix(cmd, "'"+oldID+"'"):
						return containerWriteReply{stdout: oldID + ":/" + backup + ":false:exited"}
					case strings.Contains(cmd, "AutoRemove") && (strings.HasSuffix(cmd, "'"+nextID+"'") || strings.HasSuffix(cmd, "'demo'")):
						return containerWriteReply{stdout: nextID + ":/demo:false:running"}
					case strings.HasPrefix(cmd, "container inspect ") && strings.HasSuffix(cmd, "'"+nextID+"'"):
						return containerWriteReply{stdout: "\"demo\"\n" + `{"Status":"running","Health":{"Status":"healthy"}}`}
					case cmd == "rm -- '"+oldID+"'":
						return containerWriteReply{}
					case strings.Contains(cmd, "{{.State.Running}}"):
						return containerWriteReply{stdout: "true:alpine:4\n"}
					default:
						return containerWriteReply{stderr: "unexpected cmd: " + cmd, exitCode: 1}
					}
				})
				journal := containerJournalPath(dataDir, conn.Address(), conn.GetClient().User(), engine.p.Name(), "demo")
				if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(struct {
					Original  string
					Candidate string
					Token     string
					Running   *bool
					Commit    bool
				}{oldID, nextID, token, &running, true})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(journal, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
					"name": "demo", "image": "alpine:4",
				})
				if err != nil || res.Status != plugin.StatusChanged {
					t.Fatalf("got result=%+v err=%v; want changed", res, err)
				}
				if writes != (plugin.WriteOutcome{Applied: true}) {
					t.Fatalf("writes=%+v; want {Applied:true}", writes)
				}
			})

			t.Run("recovery_partial_success_then_rename_fail", func(t *testing.T) {
				dataDir := t.TempDir()
				t.Setenv("FLEETKITE_DATA_DIR", dataDir)
				token := strings.Repeat("B", 26)
				temp := "fk-new-" + token
				backup := "fk-old-" + token
				running := true
				conn, _ := newMockSSHServerWithDrop(t, func(raw string) containerWriteReply {
					cmd := strings.TrimPrefix(raw, engine.p.Name()+" ")
					switch {
					case strings.Contains(cmd, "AutoRemove") && strings.HasSuffix(cmd, "'"+oldID+"'"):
						return containerWriteReply{stdout: oldID + ":/" + backup + ":false:exited"}
					case strings.Contains(cmd, "AutoRemove") && strings.HasSuffix(cmd, "'"+nextID+"'"):
						return containerWriteReply{stdout: nextID + ":/" + temp + ":false:created"}
					case strings.Contains(cmd, "AutoRemove") && strings.HasSuffix(cmd, "'demo'"):
						return containerWriteReply{stderr: engine.missing + "demo", exitCode: engine.code}
					case cmd == "rm -f -- '"+nextID+"'":
						return containerWriteReply{}
					case cmd == "rename -- '"+oldID+"' 'demo'":
						return containerWriteReply{stderr: "rename denied", exitCode: 1}
					default:
						return containerWriteReply{stderr: "unexpected cmd: " + cmd, exitCode: 1}
					}
				})
				journal := containerJournalPath(dataDir, conn.Address(), conn.GetClient().User(), engine.p.Name(), "demo")
				if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(struct {
					Original  string
					Candidate string
					Token     string
					Running   *bool
					Commit    bool
				}{oldID, nextID, token, &running, false})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(journal, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				res, writes, err := engine.p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
					"name": "demo", "image": "alpine:4",
				})
				if err == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("got result=%+v err=%v; want failed", res, err)
				}
				if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
					t.Fatalf("writes=%+v; want {Applied:true, Unconfirmed:true}", writes)
				}
			})
		})
	}
}
