package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
)

const testContainerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

var (
	testSignerOnce sync.Once
	testSigner     ssh.Signer
	testSignerErr  error
)

func getTestSigner(t *testing.T) ssh.Signer {
	t.Helper()
	testSignerOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			testSignerErr = err
			return
		}
		testSigner, testSignerErr = ssh.NewSignerFromKey(key)
	})
	if testSignerErr != nil {
		t.Fatalf("create test signer: %v", testSignerErr)
	}
	return testSigner
}

type bufPipe struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newBufPipe() *bufPipe {
	p := &bufPipe{}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *bufPipe) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.buf.Len() == 0 && !p.closed {
		p.cond.Wait()
	}
	if p.buf.Len() == 0 {
		return 0, io.EOF
	}
	return p.buf.Read(b)
}

func (p *bufPipe) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := p.buf.Write(b)
	p.cond.Broadcast()
	return n, err
}

func (p *bufPipe) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.cond.Broadcast()
	return nil
}

type memConn struct {
	r *bufPipe
	w *bufPipe
}

func newMemConnPair() (net.Conn, net.Conn) {
	a2b := newBufPipe()
	b2a := newBufPipe()
	return &memConn{r: b2a, w: a2b}, &memConn{r: a2b, w: b2a}
}

func (c *memConn) Read(b []byte) (int, error)        { return c.r.Read(b) }
func (c *memConn) Write(b []byte) (int, error)       { return c.w.Write(b) }
func (c *memConn) Close() error                      { _ = c.r.Close(); return c.w.Close() }
func (c *memConn) LocalAddr() net.Addr               { return mockAddr("local") }
func (c *memConn) RemoteAddr() net.Addr              { return mockAddr("remote") }
func (c *memConn) SetDeadline(time.Time) error       { return nil }
func (c *memConn) SetReadDeadline(time.Time) error   { return nil }
func (c *memConn) SetWriteDeadline(time.Time) error  { return nil }

type mockAddr string

func (a mockAddr) Network() string { return "mem" }
func (a mockAddr) String() string  { return string(a) }

type mockContainerConn struct {
	client *ssh.Client
}

func (c *mockContainerConn) NewSession() (*ssh.Session, error) {
	return c.client.NewSession()
}

func (c *mockContainerConn) IsAlive() bool {
	return c.client != nil
}

func (c *mockContainerConn) Address() string {
	return "mock-ssh"
}

func (c *mockContainerConn) GetClient() *ssh.Client {
	return c.client
}

type mockExecResult struct {
	stdout   string
	stderr   string
	exitCode int
}

// newPipeSSHConn 使用内存缓冲连接建立 SSH 会话，便于在 synctest 中无死锁稳定运行。
func newPipeSSHConn(t *testing.T, handler func(cmd string, ch ssh.Channel) (mockExecResult, bool)) (ServerConnection, *[]string, func()) {
	t.Helper()

	serverCfg := &ssh.ServerConfig{NoClientAuth: true}
	serverCfg.AddHostKey(getTestSigner(t))

	clientRaw, serverRaw := newMemConnPair()

	var (
		mu   sync.Mutex
		cmds []string
		wg   sync.WaitGroup
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		serverConn, chans, reqs, err := ssh.NewServerConn(serverRaw, serverCfg)
		if err != nil {
			_ = serverRaw.Close()
			return
		}
		defer serverConn.Close()
		go ssh.DiscardRequests(reqs)

		for newChannel := range chans {
			if newChannel.ChannelType() != "session" {
				_ = newChannel.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			ch, requests, err := newChannel.Accept()
			if err != nil {
				continue
			}
			wg.Add(1)
			go func(ch ssh.Channel, in <-chan *ssh.Request) {
				defer wg.Done()
				defer ch.Close()
				for req := range in {
					if req.Type != "exec" {
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
						continue
					}
					var payload struct{ Command string }
					if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
						continue
					}
					if req.WantReply {
						_ = req.Reply(true, nil)
					}

					mu.Lock()
					cmds = append(cmds, payload.Command)
					mu.Unlock()

					res, handled := handler(payload.Command, ch)
					if handled {
						return
					}
					if res.stdout != "" {
						_, _ = ch.Write([]byte(res.stdout))
					}
					if res.stderr != "" {
						_, _ = ch.Stderr().Write([]byte(res.stderr))
					}
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(res.exitCode)}))
					return
				}
			}(ch, requests)
		}
	}()

	clientCfg := &ssh.ClientConfig{
		User:            "tester",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(clientRaw, "mock-ssh", clientCfg)
	if err != nil {
		_ = clientRaw.Close()
		_ = serverRaw.Close()
		t.Fatalf("client handshake: %v", err)
	}
	client := ssh.NewClient(clientConn, chans, reqs)

	cleanup := func() {
		_ = client.Close()
		_ = serverRaw.Close()
		wg.Wait()
	}
	return &mockContainerConn{client: client}, &cmds, cleanup
}

func TestRunContainerCommandSuccessAndStderr(t *testing.T) {
	conn, _, cleanup := newPipeSSHConn(t, func(cmd string, _ ssh.Channel) (mockExecResult, bool) {
		switch cmd {
		case "ok-cmd":
			return mockExecResult{stdout: "hello\n", stderr: "warn\n", exitCode: 0}, false
		case "fail-cmd":
			return mockExecResult{stdout: "partial", stderr: "boom detail", exitCode: 125}, false
		default:
			return mockExecResult{exitCode: 1}, false
		}
	})
	defer cleanup()

	out, stderr, err := runContainerCommand(t.Context(), conn, "ok-cmd")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if out != "hello\n" || stderr != "warn\n" {
		t.Fatalf("unexpected outputs: out=%q stderr=%q", out, stderr)
	}

	out, stderr, err = runContainerCommand(t.Context(), conn, "fail-cmd")
	if err == nil {
		t.Fatal("expected error for non-zero exit")
	}
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected *ssh.ExitError, got %T: %v", err, err)
	}
	if exitErr.ExitStatus() != 125 {
		t.Fatalf("expected exit status 125, got %d", exitErr.ExitStatus())
	}
	if out != "partial" || stderr != "boom detail" {
		t.Fatalf("unexpected failure outputs: out=%q stderr=%q", out, stderr)
	}
	if !strings.Contains(err.Error(), "boom detail") {
		t.Fatalf("expected stderr in error message, got %q", err.Error())
	}
}

func TestRunContainerCommandCancelClosesSessionAndKeepsConnection(t *testing.T) {
	started := make(chan struct{})
	conn, _, cleanup := newPipeSSHConn(t, func(cmd string, ch ssh.Channel) (mockExecResult, bool) {
		if cmd == "block-cmd" {
			close(started)
			// 阻塞直到客户端关闭 session channel，随后返回。
			buf := make([]byte, 1)
			_, _ = ch.Read(buf)
			return mockExecResult{}, true
		}
		return mockExecResult{stdout: "still-alive\n", exitCode: 0}, false
	})
	defer cleanup()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, _, err := runContainerCommand(ctx, conn, "block-cmd")
		done <- err
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runContainerCommand did not return after context cancel")
	}

	// 取消单次命令不应破坏底层 SSH 连接，后续回滚命令仍可执行。
	out, _, err := runContainerCommand(t.Context(), conn, "ping")
	if err != nil {
		t.Fatalf("subsequent command failed after cancel: %v", err)
	}
	if out != "still-alive\n" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestWaitHealthyDualEngineClassification(t *testing.T) {
	const secret = "TOP_SECRET_TOKEN_XYZ"
	tests := []struct {
		name    string
		binary  string
		output  string
		wantErr bool
	}{
		{
			name:   "docker running without health",
			binary: "docker",
			output: "\"/web\"\n{\"Status\":\"running\",\"Running\":true}\n",
		},
		{
			name:   "docker running with null health",
			binary: "docker",
			output: "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":null}\n",
		},
		{
			name:   "docker running with health none",
			binary: "docker",
			output: "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"none\"}}\n",
		},
		{
			name:   "docker running healthy ignores log",
			binary: "docker",
			output: "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"healthy\",\"Log\":[{\"Output\":\"" + secret + "\"}]}}\n",
		},
		{
			name:    "docker unhealthy fails without leaking log",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"unhealthy\",\"Log\":[{\"Output\":\"" + secret + "\"}]}}\n",
			wantErr: true,
		},
		{
			name:    "docker unknown health status fails without leaking",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"" + secret + "\"}}\n",
			wantErr: true,
		},
		{
			name:   "podman name without slash and empty health status",
			binary: "podman",
			output: "\"web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"\",\"FailingStreak\":0,\"Log\":null}}\n",
		},
		{
			name:   "podman healthcheck healthy",
			binary: "podman",
			output: "\"web\"\n{\"Status\":\"running\",\"Running\":true,\"Healthcheck\":{\"Status\":\"healthy\"}}\n",
		},
		{
			name:    "podman healthcheck unhealthy",
			binary:  "podman",
			output:  "\"web\"\n{\"Status\":\"running\",\"Running\":true,\"Healthcheck\":{\"Status\":\"unhealthy\"}}\n",
			wantErr: true,
		},
		{
			name:   "podman matching health and healthcheck healthy",
			binary: "podman",
			output: "\"web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"healthy\"},\"Healthcheck\":{\"Status\":\"healthy\"}}\n",
		},
		{
			name:    "podman conflicting health and healthcheck rejected",
			binary:  "podman",
			output:  "\"web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"healthy\"},\"Healthcheck\":{\"Status\":\"unhealthy\"}}\n",
			wantErr: true,
		},
		{
			name:    "name mismatch rejected",
			binary:  "docker",
			output:  "\"/other\"\n{\"Status\":\"running\",\"Running\":true}\n",
			wantErr: true,
		},
		{
			name:    "exited status rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"exited\",\"Running\":false}\n",
			wantErr: true,
		},
		{
			name:    "running false rejected even if status running",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":false}\n",
			wantErr: true,
		},
		{
			name:    "paused state rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Paused\":true}\n",
			wantErr: true,
		},
		{
			name:    "restarting state rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Restarting\":true}\n",
			wantErr: true,
		},
		{
			name:    "dead state rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Dead\":true}\n",
			wantErr: true,
		},
		{
			name:    "single line output rejected",
			binary:  "docker",
			output:  "{\"Status\":\"running\"}\n",
			wantErr: true,
		},
		{
			name:    "extra line output rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\"}\n{\"extra\":\"" + secret + "\"}\n",
			wantErr: true,
		},
		{
			name:    "health string instead of object rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Health\":\"healthy\"}\n",
			wantErr: true,
		},
		{
			name:    "health object missing status rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Health\":{\"Extra\":\"" + secret + "\"}}\n",
			wantErr: true,
		},
		{
			name:    "health status null rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Health\":{\"Status\":null}}\n",
			wantErr: true,
		},
		{
			name:    "health status non-string rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\",\"Health\":{\"Status\":123}}\n",
			wantErr: true,
		},
		{
			name:    "missing state status rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Running\":true,\"Secret\":\"" + secret + "\"}\n",
			wantErr: true,
		},
		{
			name:    "trailing json rejected",
			binary:  "docker",
			output:  "\"/web\"\n{\"Status\":\"running\"}{\"Secret\":\"" + secret + "\"}\n",
			wantErr: true,
		},
		{
			name:    "invalid state json rejected",
			binary:  "docker",
			output:  "\"/web\"\nnot-json-" + secret + "\n",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			conn, cmds, cleanup := newPipeSSHConn(t, func(_ string, _ ssh.Channel) (mockExecResult, bool) {
				return mockExecResult{stdout: tc.output, exitCode: 0}, false
			})
			defer cleanup()

			r := &containerReplacement{conn: conn, binary: tc.binary, name: "web"}
			err := r.waitHealthy(t.Context(), testContainerID)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked sensitive content: %v", err)
			}
			if len(*cmds) != 1 {
				t.Fatalf("expected 1 inspect command, got %d", len(*cmds))
			}
			cmd := (*cmds)[0]
			if !strings.HasPrefix(cmd, tc.binary+" container inspect --format ") || !strings.Contains(cmd, "json .State") || !strings.Contains(cmd, testContainerID) {
				t.Fatalf("unexpected inspect command: %q", cmd)
			}
			if strings.Contains(cmd, "Healthcheck") || strings.Contains(cmd, ".Config") || strings.Contains(cmd, ".Env") {
				t.Fatalf("inspect command should avoid incompatible or sensitive fields: %q", cmd)
			}
		})
	}
}

func TestWaitHealthyStartingTransitionsToHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		conn, _, cleanup := newPipeSSHConn(t, func(_ string, _ ssh.Channel) (mockExecResult, bool) {
			n := calls.Add(1)
			status := "starting"
			if n >= 3 {
				status = "healthy"
			}
			return mockExecResult{
				stdout:   "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"" + status + "\"}}\n",
				exitCode: 0,
			}, false
		})
		defer cleanup()

		start := time.Now()
		r := &containerReplacement{conn: conn, binary: "docker", name: "web"}
		if err := r.waitHealthy(t.Context(), testContainerID); err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("expected 3 inspect calls, got %d", got)
		}
		if elapsed := time.Since(start); elapsed != 2*time.Second {
			t.Fatalf("expected 2s elapsed, got %v", elapsed)
		}
	})
}

func TestWaitHealthyTimeoutAfterStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		conn, _, cleanup := newPipeSSHConn(t, func(_ string, _ ssh.Channel) (mockExecResult, bool) {
			calls.Add(1)
			return mockExecResult{
				stdout:   "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"starting\"}}\n",
				exitCode: 0,
			}, false
		})
		defer cleanup()

		start := time.Now()
		r := &containerReplacement{conn: conn, binary: "docker", name: "web"}
		err := r.waitHealthy(t.Context(), testContainerID)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if elapsed := time.Since(start); elapsed != containerHealthTimeout {
			t.Fatalf("expected %v elapsed, got %v", containerHealthTimeout, elapsed)
		}
		if got := calls.Load(); got < 60 {
			t.Fatalf("expected at least 60 inspect calls during 60s wait, got %d", got)
		}
	})
}

func TestWaitHealthyCancelDuringStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, _, cleanup := newPipeSSHConn(t, func(_ string, _ ssh.Channel) (mockExecResult, bool) {
			return mockExecResult{
				stdout:   "\"/web\"\n{\"Status\":\"running\",\"Running\":true,\"Health\":{\"Status\":\"starting\"}}\n",
				exitCode: 0,
			}, false
		})
		defer cleanup()

		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error, 1)
		go func() {
			r := &containerReplacement{conn: conn, binary: "podman", name: "web"}
			errCh <- r.waitHealthy(ctx, testContainerID)
		}()

		synctest.Wait()
		cancel()
		err := <-errCh
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestWaitHealthyInputValidation(t *testing.T) {
	conn, _, cleanup := newPipeSSHConn(t, func(_ string, _ ssh.Channel) (mockExecResult, bool) {
		t.Fatal("inspect should not be called on invalid input")
		return mockExecResult{}, false
	})
	defer cleanup()

	cases := []struct {
		name string
		r    *containerReplacement
		id   string
	}{
		{"nil receiver", nil, testContainerID},
		{"nil conn", &containerReplacement{binary: "docker", name: "web"}, testContainerID},
		{"unsupported binary", &containerReplacement{conn: conn, binary: "nerdctl", name: "web"}, testContainerID},
		{"short id", &containerReplacement{conn: conn, binary: "docker", name: "web"}, "abc123"},
		{"empty name", &containerReplacement{conn: conn, binary: "docker", name: ""}, testContainerID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.r.waitHealthy(t.Context(), tc.id); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
