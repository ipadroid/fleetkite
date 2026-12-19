package executor

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Local protocol fixture: records or blocks SSH exec requests without running a shell.
func reviewSSH(t *testing.T, block bool, serveSFTP ...bool) (config.Server, config.GlobalConfig, <-chan struct{}) {
	return reviewSSHWithReply(t, block, func(string) string { return "done" }, serveSFTP...)
}

func reviewSSHWithReply(t *testing.T, block bool, reply func(string) string, serveSFTP ...bool) (config.Server, config.GlobalConfig, <-chan struct{}) {
	return reviewSSHWithExit(t, block, func(cmd string) (string, int) { return reply(cmd), 0 }, serveSFTP...)
}

// A negative exit code closes the channel without sending a command receipt.
func reviewSSHWithExit(t *testing.T, block bool, reply func(string) (string, int), serveSFTP ...bool) (config.Server, config.GlobalConfig, <-chan struct{}) {
	var subsystem func(ssh.Channel) io.ReadWriteCloser
	if len(serveSFTP) > 0 && serveSFTP[0] {
		subsystem = func(ch ssh.Channel) io.ReadWriteCloser { return ch }
	}
	return reviewSSHFixture(t, block, reply, subsystem)
}

func reviewSSHFixture(t *testing.T, block bool, reply func(string) (string, int), subsystem func(ssh.Channel) io.ReadWriteCloser) (config.Server, config.GlobalConfig, <-chan struct{}) {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var startOnce sync.Once
	var mu sync.Mutex
	var sockets []net.Conn
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range sockets {
			c.Close()
		}
	})
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			sockets = append(sockets, raw)
			mu.Unlock()
			go func() {
				c, chans, requests, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer c.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range chans {
					ch, reqs, err := incoming.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range reqs {
							if req.Type == "subsystem" && subsystem != nil {
								req.Reply(true, nil)
								server, err := sftp.NewServer(subsystem(ch))
								if err == nil {
									server.Serve()
									server.Close()
								}
								return
							}
							if req.Type == "pty-req" {
								req.Reply(true, nil)
								continue
							}
							if req.Type == "shell" {
								// Record the first command, then drop the interactive
								// channel before any prompt or exit status arrives.
								req.Reply(true, nil)
								if line, err := bufio.NewReader(ch).ReadString('\n'); err == nil {
									reply(strings.TrimSuffix(line, "\n"))
								}
								return
							}
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							req.Reply(true, nil)
							startOnce.Do(func() { close(started) })
							if block {
								// Simulate OpenSSH holding the exec channel until a child exits.
								time.Sleep(3 * time.Second)
							} else {
								var payload struct{ Command string }
								_ = ssh.Unmarshal(req.Payload, &payload)
								// A file or crontab command consumes its input before
								// sending an exit status. Closing early races the writer.
								_, _ = io.Copy(io.Discard, ch)
								out, status := reply(payload.Command)
								ch.Write([]byte(out))
								if status < 0 {
									return
								}
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
							}
							return
						}
					}()
				}
			}()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	n, _ := strconv.Atoi(port)
	no := false
	return config.Server{IP: host, Port: n, User: "test", Password: "test-secret"}, config.GlobalConfig{StrictHostKeyCheck: &no}, started
}

func TestAsyncFleetKiteJobID(t *testing.T) {
	server, global, _ := reviewSSHWithReply(t, false, func(command string) string {
		switch {
		case strings.Contains(command, "nohup"):
			return reviewAsyncIdentity(command)
		case strings.HasPrefix(command, "cat ") && strings.Contains(command, "/rc"):
			return "0\n"
		case strings.HasPrefix(command, "cat ") && strings.Contains(command, "/stdout"):
			return "fixture output\n"
		default:
			return ""
		}
	})
	runner := NewTaskRunner(&config.Config{Global: global}, time.Second, logger.NewDiscardLogger(), 1, nil)
	ctx := context.Background()
	client, err := util.NewSSHClientWithContext(ctx, util.SSHConfig{Host: server.IP, Port: server.Port, User: server.User, Password: server.Password, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	vars := plugin.NewVariableStore()
	task := config.Task{Name: "Async fixture", Args: map[string]interface{}{"command": "printf fixture"}, Async: 3, Register: "job"}
	result, err := runner.executeAsyncAction(ctx, client, server, task, vars)
	if err != nil {
		t.Fatal(err)
	}
	started := vars.Get("job").(map[string]interface{})
	id, _ := started["fleetkite_job_id"].(string)
	if !strings.HasPrefix(id, "fleetkite_async_") {
		t.Fatal("async launch did not register both job ID keys")
	}
	if err := runner.collectAsyncOutputContext(ctx, client, server, id, result.Data); err != nil {
		t.Fatal(err)
	}
	finished := result.Data
	if _, mutated := started["finished"]; mutated {
		t.Fatal("async completion modified the previously published result")
	}
	if finished["fleetkite_job_id"] != id || finished["finished"] != true || finished["stdout"] != "fixture output" {
		t.Fatal("async completion did not preserve both job ID keys and output")
	}
}

type reviewCommandPlugin struct{ calls atomic.Int64 }

func (p *reviewCommandPlugin) Name() string                          { return "review-command" }
func (p *reviewCommandPlugin) Validate(map[string]interface{}) error { return nil }
func (p *reviewCommandPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	p.calls.Add(1)
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{}, err
	}
	defer session.Close()
	out, err := session.CombinedOutput("blocked command")
	return plugin.Result{Status: plugin.StatusChanged, Msg: string(out)}, err
}

func TestReviewRunningTaskCancellationAndTimeout(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(strconv.FormatBool(deadline), func(t *testing.T) {
			server, global, started := reviewSSH(t, true)
			p := &reviewCommandPlugin{}
			plugin.Register(p)
			cfg := &config.Config{Concurrency: 1, Global: global, Servers: []config.Server{server}, Plays: []config.Play{{Name: "cancel", Hosts: "all", Tasks: []config.Task{{Name: "block", Type: p.Name()}}}}}
			timeout := 3 * time.Second
			if deadline {
				timeout = 100 * time.Millisecond
			}
			runner := NewTaskRunner(cfg, timeout, logger.NewDiscardLogger(), 1, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- runner.RunWithContext(ctx) }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("command did not start")
			}
			if !deadline {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected cancellation failure")
				}
			case <-time.After(time.Second):
				t.Fatal("running command did not stop")
			}
		})
	}
}
func TestReviewPoolCapacityAndActiveLease(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	other := server
	other.User = "other"
	pc := DefaultPoolConfig
	pc.MaxPoolSize = 1
	pc.MaxIdleTime = time.Nanosecond
	pool := NewSSHConnectionPool(pc)
	defer pool.CloseAll()
	client, err := pool.Acquire(context.Background(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	pool.cleanupIdleConnections()
	if len(pool.connections) != 1 {
		t.Fatal("active connection was reaped")
	}
	_, err = pool.Acquire(context.Background(), other, global)
	if err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("expected bounded pool error, got %v", err)
	}
	pool.Release(client)
	done := make(chan error, 1)
	go func() {
		c, err := pool.Acquire(context.Background(), other, global)
		if err == nil {
			pool.Release(c)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("pool deadlocked at capacity")
	}
	pool.CloseAll() // repeated close is safe
}
func TestReviewNoLogAndRedaction(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "output.log")
	log := logger.NewLogger(&logger.LogConfig{OutputPath: logPath, Level: "debug"})
	cfg := &config.Config{Global: config.GlobalConfig{DefaultPassword: "known-secret"}}
	runner := NewTaskRunner(cfg, time.Second, log, 1, nil)
	p := &reviewOutputPlugin{}
	plugin.Register(p)
	task := config.Task{Name: "private", Type: p.Name(), NoLog: true}
	res, err := runner.executeTaskContext(t.Context(), nil, config.Server{}, task, plugin.NewVariableStore(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Data != nil || strings.Contains(res.Msg, "unknown-secret") {
		t.Fatal("no_log exposed output")
	}
	log.Info("known-secret")
	data, _ := os.ReadFile(logPath)
	if strings.Contains(string(data), "known-secret") || strings.Contains(string(data), "unknown-secret") {
		t.Fatal("secret in log")
	}
}

type reviewOutputPlugin struct{}

func (*reviewOutputPlugin) Name() string                          { return "review-output" }
func (*reviewOutputPlugin) Validate(map[string]interface{}) error { return nil }
func (*reviewOutputPlugin) Execute(context.Context, plugin.ServerConnection, map[string]interface{}) (plugin.Result, error) {
	return plugin.Result{Status: plugin.StatusChanged, Msg: "unknown-secret", Data: map[string]interface{}{"diff": "unknown-secret"}}, nil
}

func TestReviewCheckSkipsUnknownPlugin(t *testing.T) {
	runner := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	runner.SetCheckMode(true)
	p := &reviewCommandPlugin{}
	plugin.Register(p)
	res, err := runner.executeTaskContext(t.Context(), nil, config.Server{}, config.Task{Type: p.Name()}, plugin.NewVariableStore(), nil)
	if err != nil || res.Status != plugin.StatusSkipped || p.calls.Load() != 0 {
		t.Fatalf("unsafe check execution: %+v %v", res, err)
	}
}

func TestReviewSFTPAllowlistSymlinkAndSize(t *testing.T) {
	server, global, _ := reviewSSH(t, false, true)
	client, err := util.NewSSHClientWithConfig(util.SSHConfig{Host: server.IP, Port: server.Port, User: server.User, Password: server.Password, Timeout: time.Second, StrictHostKeyCheck: *global.StrictHostKeyCheck})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	root := t.TempDir()
	allowed := filepath.Join(root, "allowed")
	outside := filepath.Join(root, "outside")
	os.MkdirAll(allowed, 0700)
	os.MkdirAll(outside, 0700)
	// macOS /var is itself a symlink; use the real absolute path as an SFTP client would.
	allowed, _ = filepath.EvalSymlinks(allowed)
	outside, _ = filepath.EvalSymlinks(outside)
	source := filepath.Join(root, "source")
	os.WriteFile(source, []byte("safe content"), 0600)
	security := &config.TransferSecurityConfig{MaxFileSize: 100, AllowedDirectories: []string{allowed}}
	target := filepath.Join(allowed, "target")
	if err := TransferFileWithContext(context.Background(), client.GetClient(), source, target, security); err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile(target)
	if err != nil || string(result) != "safe content" {
		t.Fatalf("upload failed: %s %v", result, err)
	}
	local := filepath.Join(root, "download")
	if err := DownloadFileWithContext(context.Background(), client.GetClient(), target, local, security); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(local); string(data) != "safe content" {
		t.Fatal("download mismatch")
	}
	link := filepath.Join(allowed, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := TransferFileWithContext(context.Background(), client.GetClient(), source, filepath.Join(link, "secret"), security); err == nil {
		t.Fatal("remote symlink escaped allowlist")
	}
	if _, err := os.Stat(filepath.Join(outside, "secret")); !os.IsNotExist(err) {
		t.Fatal("outside file was written")
	}
	security.MaxFileSize = 2
	if err := TransferFileWithContext(context.Background(), client.GetClient(), source, target, security); err == nil {
		t.Fatal("oversize upload accepted")
	}
	if err := DownloadFileWithContext(context.Background(), client.GetClient(), target, local, security); err == nil {
		t.Fatal("oversize download accepted")
	}
	if data, _ := os.ReadFile(target); string(data) != "safe content" {
		t.Fatal("failed transfer modified old destination")
	}
}

func TestAsyncPollingCancellationCleansUp(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var guardedCleanup atomic.Bool
	server, global, _ := reviewSSHWithReply(t, false, func(command string) string {
		switch {
		case strings.Contains(command, "nohup"):
			return reviewAsyncIdentity(command)
		case strings.HasPrefix(command, "test -f "):
			cancel()
			return "running\n"
		case strings.HasPrefix(command, "# async cleanup"):
			guardedCleanup.Store(strings.Contains(command, "touch --") &&
				!strings.Contains(command, "pkill") && strings.Contains(command, "rm -rf --"))
		}
		return ""
	})
	runner := NewTaskRunner(&config.Config{Global: global}, time.Second, logger.NewDiscardLogger(), 1, nil)
	runner.connPool = runner.newConnectionPool()
	defer runner.connPool.CloseAll()
	client, err := runner.connPool.Acquire(ctx, server, global)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.connPool.Release(client)
	task := config.Task{Async: 30, Poll: 30, Args: map[string]any{"command": "sleep 30"}}
	vars := plugin.NewVariableStore()
	vars.Set("async_result", "before")
	finish := vars.CaptureWrites()
	_, err = runner.executeAsyncAction(ctx, client, server, task, vars)
	if writes := finish(); len(writes) != 0 || vars.Get("async_result") != "before" {
		t.Fatalf("canceled async poll committed a result: %v", writes)
	}
	if !errors.Is(err, context.Canceled) || !guardedCleanup.Load() {
		t.Fatalf("expected cancellation and guarded cleanup, got %v, cleanup=%t", err, guardedCleanup.Load())
	}
}

func TestRunnerSequentialRunsUseFreshResources(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	task := config.Task{Type: "shell", Args: map[string]any{"command": "echo done"}}
	cfg := &config.Config{
		Servers: []config.Server{server},
		Global:  global,
		Plays:   []config.Play{{Name: "repeat", Hosts: "all", Tasks: []config.Task{task, task}}},
	}
	runner := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if runner.connPool != nil {
		t.Fatal("pool was created before Run")
	}
	if err := runner.Run(); err != nil {
		t.Fatal(err)
	}
	first := runner.Summary()
	cfg.Plays[0].Tasks = []config.Task{task}
	if err := runner.RunWithContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	second := runner.Summary()
	if first.Tasks.Changed != 2 || second.Tasks.Changed != 1 ||
		first.SuccessServers != 1 || second.SuccessServers != 1 {
		t.Fatalf("unexpected summaries: first=%+v second=%+v", first, second)
	}
	if runner.connPool != nil || runner.extensions != nil || runner.counts != nil ||
		runner.facts != nil || runner.semaphore != nil {
		t.Fatal("execution resources retained after Run")
	}
}

func TestRetainedSSHLeaseReconnectsOnActionRetry(t *testing.T) {
	var attempts atomic.Int64
	server, global, _ := reviewSSHWithReply(t, false, func(string) string {
		if attempts.Add(1) == 1 {
			time.Sleep(500 * time.Millisecond)
		}
		return "done"
	})
	p := &reviewCommandPlugin{}
	plugin.Register(p)
	task := config.Task{Type: p.Name(), Timeout: "200ms", Until: "true", Retries: 2, Delay: 1}
	no := false
	play := config.Play{Name: "retry", Hosts: "all", GatherFacts: &no, Tasks: []config.Task{task, {Type: p.Name()}}}
	runner := NewTaskRunner(&config.Config{Global: global}, time.Second, logger.NewDiscardLogger(), 1, nil)
	runner.connPool = runner.newConnectionPool()
	defer runner.connPool.CloseAll()

	outcome := runner.runPlayOnServerWithContext(t.Context(), 0, server, play)
	if outcome.err != nil {
		t.Fatal(outcome.err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected timed-out attempt, successful retry and next task, got %d", attempts.Load())
	}
	if uses := runner.connPool.GetStats()["total_uses"]; uses != int64(2) {
		t.Fatalf("expected retry connection to be reused by next task, got %v uses", uses)
	}
}

func TestRunnerSSHHandshakeUsesConnectionTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	addr := listener.Addr().(*net.TCPAddr)
	no := false
	cfg := &config.Config{
		Servers: []config.Server{{IP: addr.IP.String(), Port: addr.Port, User: "test", Password: "secret"}},
		Global:  config.GlobalConfig{StrictHostKeyCheck: &no},
		Plays: []config.Play{{Name: "handshake", Hosts: "all", GatherFacts: &no,
			Tasks: []config.Task{{Type: "shell", Timeout: "10s", Args: map[string]any{"command": "true"}}}}},
	}
	runner := NewTaskRunner(cfg, 100*time.Millisecond, logger.NewDiscardLogger(), 1, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := runner.RunWithContext(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("expected connection timeout before outer deadline, got run=%v context=%v", err, ctx.Err())
	}
}

func reviewAsyncIdentity(command string) string {
	ownerLine := strings.Split(strings.Split(command, " > owner.tmp")[0], "\n")
	return strings.Fields(ownerLine[len(ownerLine)-1])[2] + " 42\n"
}

func TestUnarchiveSourceRejectsInvalidRemoteFlag(t *testing.T) {
	args := map[string]any{"src": "relative.tar", "remote_src": "invalid-secret"}
	err := resolveBuiltinSource("unarchive", args, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "remote_src") || strings.Contains(err.Error(), "invalid-secret") || args["src"] != "relative.tar" {
		t.Fatalf("unexpected source resolution: src=%v err=%v", args["src"], err)
	}
}
