package sdk

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestDesktopExecutionUsesSavedDefaults(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	if err := client.UpdateGlobalConfig(&GlobalConfig{Concurrency: 7, TimeoutSeconds: 13, DefaultBecome: true, DefaultBecomeMethod: "su", DefaultBecomeUser: "deploy", LogLevel: "warn"}); err != nil {
		t.Fatal(err)
	}
	const playbook = "servers: [{ip: '192.0.2.10'}]\nplays: [{hosts: all, tasks: [{type: debug, args: {msg: test}}]}]\n"
	for _, tc := range []struct {
		name, yaml string
		override   int
		want       int
	}{
		{name: "desktop defaults", yaml: playbook, want: 7},
		{name: "project settings", yaml: playbook + "concurrency: 3\n", want: 3},
		{name: "run options", yaml: playbook + "concurrency: 3\n", override: 2, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := client.CreateProject(&Project{Name: tc.name, Config: tc.yaml})
			if err != nil {
				t.Fatal(err)
			}
			cfg, timeout, err := client.Runner().prepareExecution(id, ExecutionOptions{Concurrency: tc.override})
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Concurrency != tc.want || timeout != 13*time.Second || !cfg.Global.Become || cfg.Global.BecomeMethod != "su" || cfg.Global.BecomeUser != "deploy" || cfg.Global.LogLevel != "warn" {
				t.Fatalf("incorrect execution defaults: concurrency=%d, timeout=%v, become=%v/%s/%s, log level=%s", cfg.Concurrency, timeout, cfg.Global.Become, cfg.Global.BecomeMethod, cfg.Global.BecomeUser, cfg.Global.LogLevel)
			}
		})
	}
}

func TestReviewLimitZeroMatchesFailsClosed(t *testing.T) {
	cfg := &config.Config{Servers: []config.Server{{IP: "127.0.0.1", Groups: []string{"web"}}}}
	if err := applyOptionsToConfig(cfg, ExecutionOptions{Limit: "typo"}); err == nil || len(cfg.Servers) != 1 || len(executor.MatchExecutionTargets(cfg, "all")) != 0 {
		t.Fatalf("limit expanded to all: %+v", cfg)
	}
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := sdk.Store().CreateProject(&store.Project{Name: "limit", Config: "servers: [{ip: 127.0.0.1}]\nplays: [{hosts: all, tasks: []}]"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Runner().StartWithOptions(context.Background(), id, ExecutionOptions{Limit: "missing"}, nil); err == nil {
		t.Fatal("unsafe execution was started")
	}
}

func TestAuditLimitKeepsAnInventoryBoundary(t *testing.T) {
	cfg := &config.Config{Servers: []config.Server{
		{IP: "2001:db8::1"},
		{IP: "2001:db8::2"},
	}}
	if err := applyOptionsToConfig(cfg, ExecutionOptions{Limit: "2001:db8::1", restrictInventory: true}); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].IP != "2001:db8::1" {
		t.Fatalf("audit inventory contains an unselected target: %+v", cfg.Servers)
	}
}
func TestReviewInvalidYAMLDoesNotExecuteStaleTasks(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := sdk.Store().CreateProject(&store.Project{Name: "invalid", Config: "plays: ["})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sdk.Store().CreateTask(&store.Task{PlaybookID: id, Name: "stale", ActionType: "shell", ActionArgs: `{"command":"must not run"}`})
	if err != nil {
		t.Fatal(err)
	}
	project, _ := sdk.Store().GetProject(id)
	if _, err = buildTestConfig(t, sdk, project); err == nil {
		t.Fatal("parse failure fell back to stale tasks")
	}
}
func TestReviewStructuredConfigPreservesFields(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	if err := sdk.Store().UpdateGlobalConfig(&store.GlobalConfig{DefaultPort: 2222, DefaultUser: "admin", DefaultPassword: "default-secret", DefaultBecome: true, DefaultBecomeMethod: "sudo", DefaultBecomeUser: "root"}); err != nil {
		t.Fatal(err)
	}
	gid, _ := sdk.Store().CreateGroup(&store.Group{Name: "web", Vars: `{"group_value":"yes","override":"group"}`})
	sdk.Store().CreateHost(&store.Host{IP: "127.0.0.1", GroupIDs: []int64{gid}, Vars: `{"override":"host"}`})
	id, _ := sdk.Store().CreateProject(&store.Project{Name: "structured"})
	playID, _ := sdk.Store().CreatePlay(&store.Play{PlaybookID: id, Name: "play", Hosts: "web", Vars: `{"play_value":true}`})
	sdk.Store().CreateTask(&store.Task{PlaybookID: id, PlayID: &playID, Name: "task", ActionType: "debug", ActionArgs: `{"msg":"{{item}}"}`, Tags: "deploy, smoke", Loop: `["one","two"]`})
	project, _ := sdk.Store().GetProject(id)
	cfg, err := buildTestConfig(t, sdk, project)
	if err != nil {
		t.Fatal(err)
	}
	task := cfg.Plays[0].Tasks[0]
	if len(task.Tags) != 2 || len(task.Loop.([]interface{})) != 2 || cfg.Plays[0].Vars["play_value"] != true {
		t.Fatalf("task/play fields lost: %+v", cfg.Plays[0])
	}
	server := cfg.GetEffectiveServer(cfg.Servers[0])
	vars := cfg.TargetVars(server)
	if server.User != "admin" || server.Port != 2222 || server.Password != "default-secret" || !cfg.Global.Become || vars["override"] != "host" || vars["group_value"] != "yes" {
		t.Fatalf("global/inventory fields lost: %+v", server)
	}
}
func TestReviewArrayPlaybookAndMissingRole(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	cfg, err := buildTestConfig(t, sdk, &store.Project{Config: "- name: array\n  hosts: all\n  tasks: []"})
	if err != nil || len(cfg.Plays) != 1 {
		t.Fatalf("array rejected: %v", err)
	}
	_, err = buildTestConfig(t, sdk, &store.Project{Config: "plays: [{hosts: all, roles: [missing]}]"})
	if err == nil || !strings.Contains(err.Error(), "role") {
		t.Fatal("missing role silently succeeded", err)
	}
}

func sdkReviewSSH(t *testing.T) (string, int, ssh.PublicKey, *atomic.Int64) {
	t.Helper()
	return sdkReviewSSHWithOptions(t, nil, nil)
}

func sdkReviewSSHWithOptions(t *testing.T, accept func(string, string) bool, handleSession func(ssh.NewChannel)) (string, int, ssh.PublicKey, *atomic.Int64) {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	attempts := &atomic.Int64{}
	cfg := &ssh.ServerConfig{PasswordCallback: func(info ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		attempts.Add(1)
		if accept != nil && !accept(info.User(), string(password)) {
			return nil, errors.New("unexpected authentication")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					raw.Close()
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					if handleSession != nil && ch.ChannelType() == "session" {
						go handleSession(ch)
					} else {
						ch.Reject(ssh.Prohibited, "no sessions needed")
					}
				}
			}()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return host, n, signer.PublicKey(), attempts
}
func TestReviewSummaryWithoutCallbackAndWithoutDoubleCount(t *testing.T) {
	host, port, _, _ := sdkReviewSSH(t)
	for _, callback := range []bool{false, true} {
		t.Run(strconv.FormatBool(callback), func(t *testing.T) {
			sdk, cleanup := setupTestSDK(t)
			defer cleanup()
			text := fmt.Sprintf("global: {strict_host_key_check: false}\nservers: [{ip: %s, port: %d, user: test, password: test-secret}]\nplays: [{name: summary, hosts: all, gather_facts: false, tasks: [{name: debug, type: debug, args: {msg: hello}}]}]", host, port)
			id, err := sdk.Store().CreateProject(&store.Project{Name: "summary", Config: text})
			if err != nil {
				t.Fatal(err)
			}
			var progress func(Progress)
			if callback {
				progress = func(Progress) {}
			}
			if err = sdk.Runner().Execute(context.Background(), id, progress); err != nil {
				t.Fatal(err)
			}
			records, err := sdk.Store().ListExecutions(id, 1)
			if err != nil || len(records) != 1 {
				t.Fatal("missing execution", err)
			}
			var summary ExecutionSummary
			if err = json.Unmarshal([]byte(records[0].Summary), &summary); err != nil {
				t.Fatal(err)
			}
			if summary.OK != 1 || summary.Failed != 0 || summary.Changed != 0 {
				t.Fatalf("callback %v: incorrect summary %+v", callback, summary)
			}
		})
	}
}
func TestReviewConnectionTestNeverAuthenticatesUnknownHost(t *testing.T) {
	host, port, key, attempts := sdkReviewSSH(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := sdk.Store().CreateHost(&store.Host{IP: host, Port: port, User: "test", Password: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var unknown *util.UnknownHostKeyError
	if err = sdk.Inventory().TestConnection(context.Background(), id); !errors.As(err, &unknown) || unknown.Fingerprint != ssh.FingerprintSHA256(key) {
		t.Fatalf("unknown host did not return the observed fingerprint: %v", err)
	}
	if attempts.Load() != 0 {
		t.Fatal("password sent before host identity was verified")
	}
	if err = sdk.Inventory().TrustHostKey(context.Background(), id, "SHA256:wrong"); err == nil {
		t.Fatal("incorrect fingerprint was trusted")
	}
	if err = sdk.Inventory().TrustHostKey(context.Background(), id, unknown.Fingerprint); err != nil {
		t.Fatal("verified fingerprint was not accepted", err)
	}
	if attempts.Load() != 0 {
		t.Fatal("trust probe sent the saved credentials")
	}
	if err = sdk.Inventory().TestConnection(context.Background(), id); err != nil {
		t.Fatal("trusted host rejected", err)
	}
	if attempts.Load() != 1 {
		t.Fatal("trusted host not authenticated")
	}
	_, replacementPrivate, _ := ed25519.GenerateKey(rand.Reader)
	replacement, _ := ssh.NewSignerFromKey(replacementPrivate)
	known := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))}, replacement.PublicKey()) + "\n"
	path := filepath.Join(home, ".ssh", "known_hosts")
	if err := os.WriteFile(path, []byte(known), 0600); err != nil {
		t.Fatal(err)
	}
	if err := sdk.Inventory().TrustHostKey(context.Background(), id, unknown.Fingerprint); err == nil {
		t.Fatal("trust workflow replaced a changed key")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != known {
		t.Fatalf("known_hosts was changed: %v", err)
	}
}

func TestDesktopProbePinsFirstHostKeyAndRejectsChanges(t *testing.T) {
	host, port, key, attempts := sdkReviewSSH(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := client.CreateHost(&Host{IP: host, Port: port, User: "user", Password: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := client.Inventory().TestConnectionWithTrustOnFirstUse(ctx, id); err != nil {
		t.Fatal("first probe did not authenticate", err)
	}
	addr := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	path := filepath.Join(home, ".ssh", "known_hosts")
	if data, err := os.ReadFile(path); err != nil || string(data) != knownhosts.Line([]string{addr}, key)+"\n" {
		t.Fatalf("first probe did not save the expected key: %v", err)
	}
	if err := client.Inventory().TestConnectionWithTrustOnFirstUse(ctx, id); err != nil || attempts.Load() != 2 {
		t.Fatalf("remembered host did not authenticate: %v", err)
	}

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	known := knownhosts.Line([]string{addr}, otherKey.PublicKey()) + "\n"
	if err := os.WriteFile(path, []byte(known), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Inventory().TestConnectionWithTrustOnFirstUse(ctx, id); err == nil || !strings.Contains(err.Error(), "host key changed") || attempts.Load() != 2 {
		t.Fatalf("probe did not reject the mismatched key before authentication: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != known {
		t.Fatalf("probe overwrote the saved key: %v", err)
	}
}

func TestReviewRoleWorkspace(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "roles", "demo", "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, "roles", "demo", "tasks", "main.yml"), []byte("- name: role task\n  type: debug\n  args: {msg: hello}"), 0600)
	sdk.Store().UpdateGlobalConfig(&store.GlobalConfig{WorkspaceDir: base})
	cfg, err := buildTestConfig(t, sdk, &store.Project{Config: "plays: [{hosts: all, roles: [demo]}]"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Plays[0].Tasks) != 1 || !strings.Contains(cfg.Plays[0].Tasks[0].Name, "role task") {
		t.Fatal("workspace role not loaded")
	}
}

func TestDesktopExecutionRejectsInvalidPluginAndEmptySelectionBeforeCreatingHistory(t *testing.T) {
	client, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	cases := []struct {
		name, hosts, plugin, want string
	}{
		{"invalid plugin", "all", "missing_plugin", "missing_plugin"},
		{"all plays skipped", "nonexistent-group", "setup", "no play matches"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projectID, err := client.CreateProject(&Project{Name: tc.name, Config: "servers: [{ip: '192.0.2.10'}]\nplays: [{hosts: '" + tc.hosts + "', tasks: [{type: '" + tc.plugin + "'}]}]"})
			if err != nil {
				t.Fatal(err)
			}
			id, err := client.Runner().StartWithOptions(context.Background(), projectID, ExecutionOptions{}, nil)
			if id != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("execution unexpectedly started: %d, %v", id, err)
			}
			history, err := client.Store().ListExecutions(projectID, 5)
			if err != nil || len(history) != 0 {
				t.Fatalf("invalid execution produced a history record: %v, %v", history, err)
			}
		})
	}
}
