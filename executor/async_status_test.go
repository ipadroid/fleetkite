package executor_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/util"
	_ "github.com/ipadroid/fleetkite/plugins"
	"golang.org/x/crypto/ssh"
)

type mockAsyncJob struct {
	pollsRemaining   int
	rcRaw            string
	stdout           string
	failReadRC       bool
	failReadStdout   bool
	cleaned          bool
	cleanupRequested bool
}

type mockAsyncFixture struct {
	mu          sync.Mutex
	jobs        map[string]*mockAsyncJob
	commands    []string
	nextJob     mockAsyncJob
	block       bool
	launchReply string
	onProbe     func()
}

var fixtureAsyncOwnerRe = regexp.MustCompile(`([A-Z2-7]+) > owner.tmp`)

func fixtureAsyncIdentity(command string) string {
	return fixtureAsyncOwnerRe.FindStringSubmatch(command)[1] + " 42\n"
}

var fixtureProbeOwnerRe = regexp.MustCompile(`= ([A-Z2-7]+)`)

var fixtureJobIDRe = regexp.MustCompile(`/tmp/(fleetkite_async_[0-9]+)`)

func (f *mockAsyncFixture) handle(cmd string) (string, string, int) {
	f.mu.Lock()
	f.commands = append(f.commands, cmd)

	var jid string
	if m := fixtureJobIDRe.FindStringSubmatch(cmd); len(m) == 2 {
		jid = m[1]
	}

	switch {
	case strings.Contains(cmd, "nohup setsid"):
		if jid == "" {
			f.mu.Unlock()
			return "", "missing jid", 1
		}
		if f.launchReply == "absent" {
			f.mu.Unlock()
			return "", "", -1
		}
		job := f.nextJob
		f.jobs[jid] = &job
		f.mu.Unlock()
		switch f.launchReply {
		case "lost", "unreachable":
			return "", "", -1
		case "invalid":
			return "999\n", "", 0
		}
		return fixtureAsyncIdentity(cmd), "", 0

	case strings.HasPrefix(cmd, "# async launch probe"):
		if f.launchReply == "unreachable" {
			f.mu.Unlock()
			return "", "", -1
		}
		_, ok := f.jobs[jid]
		f.mu.Unlock()
		if !ok {
			return "directory absent\n", "", 0
		}
		if f.onProbe != nil {
			f.onProbe()
		}
		return fixtureProbeOwnerRe.FindStringSubmatch(cmd)[1] + " 42\n", "", 0

	case strings.HasPrefix(cmd, "# async cleanup"):
		if job, ok := f.jobs[jid]; ok {
			if job.pollsRemaining > 0 {
				job.cleanupRequested = true
			} else {
				job.cleaned = true
				delete(f.jobs, jid)
			}
		}
		f.mu.Unlock()
		return "", "", 0

	case strings.Contains(cmd, "if [ ! -d "):
		job, ok := f.jobs[jid]
		if !ok {
			f.mu.Unlock()
			return "missing\n", "", 0
		}
		if job.pollsRemaining > 0 {
			job.pollsRemaining--
			f.mu.Unlock()
			return "running\n", "", 0
		}
		f.mu.Unlock()
		return "done\n", "", 0

	case strings.HasPrefix(cmd, "test -f ") && strings.Contains(cmd, "&& echo done || echo running"):
		job, ok := f.jobs[jid]
		if !ok {
			f.mu.Unlock()
			return "running\n", "", 0
		}
		if job.pollsRemaining > 0 {
			job.pollsRemaining--
			f.mu.Unlock()
			return "running\n", "", 0
		}
		f.mu.Unlock()
		return "done\n", "", 0

	case strings.Contains(cmd, "cat ") && strings.HasSuffix(cmd, "/rc'"):
		job, ok := f.jobs[jid]
		if !ok || job.failReadRC {
			f.mu.Unlock()
			return "", "cat rc failed", 1
		}
		rc := job.rcRaw
		f.mu.Unlock()
		return rc, "", 0

	case strings.Contains(cmd, "cat ") && strings.HasSuffix(cmd, "/stdout'"):
		job, ok := f.jobs[jid]
		if !ok || job.failReadStdout {
			f.mu.Unlock()
			return "", "cat stdout failed", 1
		}
		out := job.stdout
		f.mu.Unlock()
		return out, "", 0

	default:
		f.mu.Unlock()
		return "", "unexpected command", 1
	}
}

func (f *mockAsyncFixture) recordedCommands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.commands))
	copy(out, f.commands)
	return out
}

func newAsyncFixtureSSH(t *testing.T, fixture *mockAsyncFixture) (config.Server, config.GlobalConfig) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var sockets []net.Conn
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, s := range sockets {
			s.Close()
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
			go func(c net.Conn) {
				sshConn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, reqs, err := incoming.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range reqs {
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							req.Reply(true, nil)
							var payload struct{ Command string }
							_ = ssh.Unmarshal(req.Payload, &payload)
							if fixture.block {
								time.Sleep(2 * time.Second)
								return
							}
							stdout, stderr, exitCode := fixture.handle(payload.Command)
							if exitCode == -1 {
								_ = c.Close()
								return
							}
							if len(stdout) > 0 {
								_, _ = ch.Write([]byte(stdout))
							}
							if len(stderr) > 0 {
								_, _ = ch.Stderr().Write([]byte(stderr))
							}
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(exitCode)}))
							return
						}
					}()
				}
			}(raw)
		}
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	knownHosts := filepath.Join(home, ".ssh", "known_hosts")
	if err := util.AddKnownHost("127.0.0.1", port, signer.PublicKey(), knownHosts); err != nil {
		t.Fatal(err)
	}
	strict := true
	return config.Server{
		IP:       "127.0.0.1",
		Port:     port,
		User:     "fixture",
		Password: "fixture-password",
	}, config.GlobalConfig{
		StrictHostKeyCheck: &strict,
		KnownHostsPath:     knownHosts,
	}
}

func runPlaybookYAML(t *testing.T, server config.Server, global config.GlobalConfig, playbookBody string, checkMode bool) (string, error) {
	t.Helper()
	return runPlaybookYAMLContext(t.Context(), t, server, global, playbookBody, checkMode)
}

func runPlaybookYAMLContext(ctx context.Context, t *testing.T, server config.Server, global config.GlobalConfig, playbookBody string, checkMode bool) (string, error) {
	t.Helper()
	summaryPath := filepath.Join(t.TempDir(), "summary.json")
	fullYAML := fmt.Sprintf(`global:
  strict_host_key_check: true
  known_hosts_path: %q
servers:
  - ip: %s
    port: %d
    user: %s
    password: %s
%s`, global.KnownHostsPath, server.IP, server.Port, server.User, server.Password, playbookBody)

	cfgPath := filepath.Join(t.TempDir(), "playbook.yml")
	if err := os.WriteFile(cfgPath, []byte(fullYAML), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	runner := executor.NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
	runner.SetCheckMode(checkMode)
	runner.SetJSONSummaryPath(summaryPath)
	runErr := runner.RunWithContext(ctx)
	summaryBytes, _ := os.ReadFile(summaryPath)
	return string(summaryBytes), runErr
}

func TestPlaybookAsyncPollZeroAndAsyncStatus(t *testing.T) {
	fixture := &mockAsyncFixture{
		jobs: make(map[string]*mockAsyncJob),
		nextJob: mockAsyncJob{
			pollsRemaining: 1,
			rcRaw:          "0\n",
			stdout:         "async fixture ok\n",
		},
	}
	server, global := newAsyncFixtureSSH(t, fixture)

	playbook := `plays:
  - name: detached async status flow
    hosts: all
    tasks:
      - name: launch detached job
        type: shell
        args:
          command: sleep 1; echo async fixture ok
        async: 10
        poll: 0
        register: job
      - name: poll async status until finished
        type: async_status
        args:
          jid: "{{ job.fleetkite_job_id }}"
        register: job_status
        until: job_status.finished == true
        retries: 4
        delay: 1
      - name: repeat query succeeds without cleanup
        type: async_status
        args:
          jid: "{{ job.fleetkite_job_id }}"
        register: repeat_status
      - name: verify async result fields
        type: assert
        args:
          that:
            - job_status.fleetkite_job_id == job.fleetkite_job_id
            - job_status.finished == true
            - job_status.rc == 0
            - job_status.stdout == "async fixture ok"
            - repeat_status.fleetkite_job_id == job.fleetkite_job_id
            - repeat_status.finished == true
            - repeat_status.rc == 0
            - repeat_status.stdout == "async fixture ok"
`
	summary, err := runPlaybookYAML(t, server, global, playbook, false)
	if err != nil {
		t.Fatalf("playbook failed: %v\nsummary: %s", err, summary)
	}

	fixture.mu.Lock()
	jobCount := len(fixture.jobs)
	fixture.mu.Unlock()
	if jobCount != 1 {
		t.Fatalf("expected detached job directory to remain after repeatable async_status queries, got %d jobs", jobCount)
	}

	for _, cmd := range fixture.recordedCommands() {
		if strings.HasPrefix(cmd, "# async cleanup") || strings.Contains(cmd, "pkill ") {
			t.Fatalf("poll: 0 + async_status should not remove or kill job: %s", cmd)
		}
	}
}

func TestPlaybookAsyncStatusNonZeroRC(t *testing.T) {
	fixture := &mockAsyncFixture{
		jobs: make(map[string]*mockAsyncJob),
		nextJob: mockAsyncJob{
			pollsRemaining: 0,
			rcRaw:          "7\n",
			stdout:         "remote failure detail\n",
		},
	}
	server, global := newAsyncFixtureSSH(t, fixture)

	playbook := `plays:
  - name: non-zero rc query succeeds
    hosts: all
    tasks:
      - name: launch failing detached job
        type: shell
        args:
          command: echo remote failure detail; exit 7
        async: 10
        poll: 0
        register: job
      - name: query finished failing job
        type: async_status
        args:
          jid: "{{ job.fleetkite_job_id }}"
        register: job_status
      - name: verify non-zero rc is reported cleanly
        type: assert
        args:
          that:
            - job_status.finished == true
            - job_status.rc == 7
            - job_status.stdout == "remote failure detail"
            - job_status.status == "ok"
`
	if summary, err := runPlaybookYAML(t, server, global, playbook, false); err != nil {
		t.Fatalf("non-zero job rc query should succeed: %v\nsummary: %s", err, summary)
	}
}

func TestPlaybookAsyncStatusUnknownAndMalformedJID(t *testing.T) {
	t.Run("unknown jid fails explicitly", func(t *testing.T) {
		fixture := &mockAsyncFixture{jobs: make(map[string]*mockAsyncJob)}
		server, global := newAsyncFixtureSSH(t, fixture)

		playbook := `plays:
  - name: unknown jid
    hosts: all
    tasks:
      - name: query missing jid
        type: async_status
        args:
          jid: fleetkite_async_9999999999999999999
`
		if _, err := runPlaybookYAML(t, server, global, playbook, false); err == nil {
			t.Fatal("expected failure for missing async job directory")
		}
	})

	t.Run("malformed jid from variable fails before SSH", func(t *testing.T) {
		fixture := &mockAsyncFixture{jobs: make(map[string]*mockAsyncJob)}
		server, global := newAsyncFixtureSSH(t, fixture)

		playbook := `vars:
  bad_jid: "../etc/passwd"
plays:
  - name: malformed jid
    hosts: all
    gather_facts: false
    tasks:
      - name: query malformed jid
        type: async_status
        args:
          jid: "{{ bad_jid }}"
`
		if _, err := runPlaybookYAML(t, server, global, playbook, false); err == nil {
			t.Fatal("expected failure for malformed jid")
		}
		if cmds := fixture.recordedCommands(); len(cmds) != 0 {
			t.Fatalf("expected zero SSH commands for malformed jid, got %v", cmds)
		}
	})
}

func TestPlaybookAsyncStatusReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		job  mockAsyncJob
	}{
		{
			name: "malformed rc",
			job:  mockAsyncJob{rcRaw: "corrupt\n", stdout: "ok\n"},
		},
		{
			name: "out of range",
			job:  mockAsyncJob{rcRaw: "256\n"},
		},
		{
			name: "rc read error",
			job:  mockAsyncJob{failReadRC: true, stdout: "ok\n"},
		},
		{
			name: "stdout read error",
			job:  mockAsyncJob{rcRaw: "0\n", failReadStdout: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const jid = "fleetkite_async_1700000000000000555"
			jobCopy := tc.job
			fixture := &mockAsyncFixture{
				jobs: map[string]*mockAsyncJob{jid: &jobCopy},
			}
			server, global := newAsyncFixtureSSH(t, fixture)

			playbook := fmt.Sprintf(`plays:
  - name: read error
    hosts: all
    tasks:
      - name: query job with broken output
        type: async_status
        args:
          jid: %s
`, jid)
			if _, err := runPlaybookYAML(t, server, global, playbook, false); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestPlaybookAsyncStatusCheckModeNoWrites(t *testing.T) {
	const jid = "fleetkite_async_1700000000000000777"
	fixture := &mockAsyncFixture{
		jobs: map[string]*mockAsyncJob{
			jid: {
				pollsRemaining: 0,
				rcRaw:          "0\n",
				stdout:         "check mode output\n",
			},
		},
	}
	server, global := newAsyncFixtureSSH(t, fixture)

	playbook := fmt.Sprintf(`vars:
  existing_jid: %s
plays:
  - name: check mode async_status
    hosts: all
    tasks:
      - name: check existing job status
        type: async_status
        args:
          jid: "{{ existing_jid }}"
        register: job_status
      - name: verify check mode read result
        type: assert
        args:
          that:
            - job_status.fleetkite_job_id == existing_jid
            - job_status.finished == true
            - job_status.rc == 0
            - job_status.stdout == "check mode output"
`, jid)
	if summary, err := runPlaybookYAML(t, server, global, playbook, true); err != nil {
		t.Fatalf("check mode playbook failed: %v\nsummary: %s", err, summary)
	}
	for _, cmd := range fixture.recordedCommands() {
		if strings.Contains(cmd, "rm ") || strings.Contains(cmd, "mkdir ") || strings.Contains(cmd, "mv ") || strings.Contains(cmd, "kill ") || strings.Contains(cmd, "nohup") {
			t.Fatalf("check mode executed write-like command: %s", cmd)
		}
	}
}

func TestAsyncPollFailureRegistration(t *testing.T) {
	for _, tc := range []struct {
		name      string
		job       mockAsyncJob
		condition string
	}{
		{"nonzero", mockAsyncJob{rcRaw: "4\n", stdout: "partial\n"}, `job.finished && job.rc == 4 && job.stdout == "partial"`},
		{"stdout read error", mockAsyncJob{rcRaw: "0\n", failReadStdout: true}, "job.finished && job.rc == 0 && !has(job.stdout)"},
		{"invalid rc", mockAsyncJob{rcRaw: "+0\n"}, "!has(job.rc) && !has(job.finished) && !has(job.stdout)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &mockAsyncFixture{jobs: make(map[string]*mockAsyncJob), nextJob: tc.job}
			server, global := newAsyncFixtureSSH(t, fixture)
			playbook := fmt.Sprintf(`plays:
  - hosts: all
    gather_facts: false
    tasks:
      - type: shell
        args: {command: echo once}
        async: 5
        poll: 1
        register: job
        ignore_errors: true
      - type: assert
        args:
          that:
            - job.status == "failed" && job.started && job.pid == "42" && job.msg != ""
            - '%s'
`, tc.condition)
			if summary, err := runPlaybookYAML(t, server, global, playbook, false); err != nil {
				t.Fatalf("failed registration: %v\n%s", err, summary)
			}
			assertAsyncCleanupWithoutKill(t, fixture)
		})
	}
}

func TestPlaybookLegacyAsyncPollRegression(t *testing.T) {
	t.Run("poll > 0 collects output and cleans up", func(t *testing.T) {
		fixture := &mockAsyncFixture{
			jobs: make(map[string]*mockAsyncJob),
			nextJob: mockAsyncJob{
				pollsRemaining: 1,
				rcRaw:          "0\n",
				stdout:         "legacy poll ok\n",
			},
		}
		server, global := newAsyncFixtureSSH(t, fixture)

		playbook := `plays:
  - name: legacy poll success
    hosts: all
    tasks:
      - name: run async with poll
        type: shell
        args:
          command: echo legacy poll ok
        async: 1
        poll: 10
        timeout: 5s
        register: job
      - name: assert legacy async result
        type: assert
        args:
          that:
            - job.finished == true
            - job.rc == 0
            - job.status == "changed"
            - job.stdout == "legacy poll ok"
`
		if summary, err := runPlaybookYAML(t, server, global, playbook, false); err != nil {
			t.Fatalf("legacy async poll failed: %v\nsummary: %s", err, summary)
		}
		fixture.mu.Lock()
		remaining := len(fixture.jobs)
		fixture.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("expected legacy poll > 0 to clean up job directory, %d remaining", remaining)
		}
		sawCleanup := false
		for _, cmd := range fixture.recordedCommands() {
			if strings.HasPrefix(cmd, "# async cleanup") {
				sawCleanup = true
			}
		}
		if !sawCleanup {
			t.Fatal("expected legacy poll > 0 to run rm -rf cleanup")
		}
	})

	t.Run("poll > 0 non-zero rc fails and cleans up", func(t *testing.T) {
		fixture := &mockAsyncFixture{
			jobs: make(map[string]*mockAsyncJob),
			nextJob: mockAsyncJob{
				pollsRemaining: 0,
				rcRaw:          strconv.Itoa(4) + "\n",
				stdout:         "legacy fail\n",
			},
		}
		server, global := newAsyncFixtureSSH(t, fixture)

		playbook := `plays:
  - name: legacy poll failure
    hosts: all
    tasks:
      - name: run failing async with poll
        type: shell
        args:
          command: exit 4
        async: 5
        poll: 1
`
		summary, err := runPlaybookYAML(t, server, global, playbook, false)
		if err == nil || !strings.Contains(summary, "exited with status 4") {
			t.Fatalf("expected legacy poll non-zero rc failure, got err=%v summary=%s", err, summary)
		}
		fixture.mu.Lock()
		remaining := len(fixture.jobs)
		fixture.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("expected legacy poll > 0 to clean up job directory on failure, %d remaining", remaining)
		}
		assertAsyncCleanupWithoutKill(t, fixture)
	})

	t.Run("completed job with unreadable output is cleaned without termination", func(t *testing.T) {
		fixture := &mockAsyncFixture{
			jobs:    make(map[string]*mockAsyncJob),
			nextJob: mockAsyncJob{rcRaw: "0\n", failReadStdout: true},
		}
		server, global := newAsyncFixtureSSH(t, fixture)
		summary, err := runPlaybookYAML(t, server, global, `plays:
  - name: unreadable async output
    hosts: all
    tasks:
      - type: shell
        args:
          command: echo hello
        async: 5
        poll: 1
`, false)
		if err == nil || !strings.Contains(summary, "status 1") {
			t.Fatalf("expected output read failure, got %v, summary %s", err, summary)
		}
		assertAsyncCleanupWithoutKill(t, fixture)
	})

	t.Run("poll > 0 timeout requests worker cleanup", func(t *testing.T) {
		fixture := &mockAsyncFixture{
			jobs: make(map[string]*mockAsyncJob),
			nextJob: mockAsyncJob{
				pollsRemaining: 100,
			},
		}
		server, global := newAsyncFixtureSSH(t, fixture)

		playbook := `plays:
  - name: legacy poll timeout
    hosts: all
    tasks:
      - name: run timed out async with poll
        type: shell
        args:
          command: sleep 10
        async: 1
        poll: 1
`
		summary, err := runPlaybookYAML(t, server, global, playbook, false)
		if err == nil || !strings.Contains(summary, "timed out") {
			t.Fatalf("expected legacy poll timeout error, got err=%v summary=%s", err, summary)
		}
		sawCleanup := false
		for _, cmd := range fixture.recordedCommands() {
			if strings.HasPrefix(cmd, "# async cleanup") && strings.Contains(cmd, "touch --") {
				sawCleanup = true
			}
		}
		if !sawCleanup {
			t.Fatalf("expected deferred timeout cleanup, got commands: %v", fixture.recordedCommands())
		}
	})
}

func assertAsyncCleanupWithoutKill(t *testing.T, fixture *mockAsyncFixture) {
	t.Helper()
	cleanups := 0
	for _, command := range fixture.recordedCommands() {
		if strings.Contains(command, "kill -TERM") {
			t.Fatalf("completed job must not be signaled: %s", command)
		}
		if strings.HasPrefix(command, "# async cleanup") {
			cleanups++
		}
	}
	if cleanups != 1 {
		t.Fatalf("got %d cleanup commands, want one", cleanups)
	}
}

func TestAsyncLaunchRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, reply, wantError      string
		poll, remaining             int
		wantDirectory, cancelLaunch bool
		rc                          string
	}{
		{name: "lost reply after completion", reply: "lost", poll: 1},
		{name: "invalid reply while running", reply: "invalid", poll: 1, remaining: 1},
		{name: "lost reply then command failure", reply: "lost", poll: 1, rc: "4", wantError: "exited with status 4"},
		{name: "canceled during recovery after lost reply", reply: "lost", remaining: 3, wantDirectory: true, cancelLaunch: true, wantError: "canceled"},
		{name: "lost reply detached", reply: "lost", remaining: 3, wantDirectory: true},
		{name: "remote state unavailable", reply: "unreachable", wantError: "remote state unavailable", wantDirectory: true},
		{name: "launch never created directory", reply: "absent", wantError: "directory absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &mockAsyncFixture{
				jobs:        make(map[string]*mockAsyncJob),
				nextJob:     mockAsyncJob{pollsRemaining: tc.remaining, rcRaw: "0\n"},
				launchReply: tc.reply,
			}
			if tc.rc != "" {
				fixture.nextJob.rcRaw = tc.rc + "\n"
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelLaunch {
				fixture.onProbe = cancel
			}
			server, global := newAsyncFixtureSSH(t, fixture)
			summary, err := runPlaybookYAMLContext(ctx, t, server, global, fmt.Sprintf(`plays:
  - hosts: all
    tasks:
      - type: shell
        args:
          command: echo once
        async: 5
        poll: %d
        register: job
      - type: assert
        args:
          that:
            - job.started == true
            - job.pid == "42"
`, tc.poll), false)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(summary, tc.wantError)) {
				t.Fatalf("unexpected result: %v\n%s", err, summary)
			}
			launches, probes := 0, 0
			for _, cmd := range fixture.recordedCommands() {
				switch {
				case strings.Contains(cmd, "nohup setsid"):
					launches++
				case strings.HasPrefix(cmd, "# async launch probe"):
					probes++
				}
				if tc.wantDirectory && !tc.cancelLaunch && strings.HasPrefix(cmd, "# async cleanup") {
					t.Fatal("detached job received cleanup")
				}
			}
			fixture.mu.Lock()
			hasDirectory := len(fixture.jobs) != 0
			for _, job := range fixture.jobs {
				if job.cleanupRequested != tc.cancelLaunch {
					t.Error("unexpected deferred cleanup marker")
				}
			}
			fixture.mu.Unlock()
			if launches != 1 || probes == 0 || hasDirectory != tc.wantDirectory {
				t.Fatalf("launches=%d probes=%d directory=%t", launches, probes, hasDirectory)
			}
		})
	}
}
