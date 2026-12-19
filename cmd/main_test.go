package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/ssh"
)

func callCLI(ctx context.Context, input string, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	app := cli{strings.NewReader(input), &stdout, &stderr}
	code := app.run(ctx, args)
	return code, stdout.String(), stderr.String()
}

func TestCLIHelpAndCatalog(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	for _, args := range [][]string{{"-h"}, {"help", "plugins"}, {"run", "-h"}, {"vault", "-h"}, {"mcp", "-h"}} {
		code, out, errOut := callCLI(t.Context(), "", args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "Usage: fleetkite") {
			t.Fatalf("help %v: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	code, out, errOut := callCLI(t.Context(), "", "help", "--format", "json")
	if code != 0 || !json.Valid([]byte(out)) || errOut != "" || !strings.Contains(out, "exit_codes") {
		t.Fatalf("machine-readable help: %d %q", code, errOut)
	}
	code, out, errOut = callCLI(t.Context(), "", "plugins", "list", "--format", "json")
	var list []workflow.PluginListItem
	if err := json.Unmarshal([]byte(out), &list); code != 0 || errOut != "" || err != nil || len(list) != 30 {
		t.Fatalf("plugin catalogue: %d, %v, %q (%d entries)", code, err, errOut, len(list))
	}
	for _, entry := range list {
		code, out, errOut := callCLI(t.Context(), "", "plugins", "show", entry.Name, "--format", "json")
		var help workflow.PluginInfo
		if err := json.Unmarshal([]byte(out), &help); code != 0 || errOut != "" || err != nil || help.Name != entry.Name {
			t.Fatalf("plugin %s help: %d, %v, %q", entry.Name, code, err, errOut)
		}
		doc, err := json.Marshal(map[string]any{"tasks": []any{help.Example}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workflow.ValidateInline(string(doc)); err != nil {
			t.Fatalf("%s example does not validate: %v", entry.Name, err)
		}
	}
}

const selectedPlaybook = `servers:
  - ip: 192.0.2.10
    user: fixture
    password: example-secret
    groups: [frontend]
  - ip: 192.0.2.11
    groups: [backend]
plays:
  - name: offline fixture
    hosts: frontend
    tasks:
      - name: prepare runtime value
        type: shell
        register: hello
        args: {command: 'printf hello'}
      - name: confirm value
        type: assert
        args: {that: 'hello.stdout == "hello"'}
`

func TestCLIInspectionAndMachineExitCodes(t *testing.T) {
	ctx := t.Context()
	code, out, errOut := callCLI(ctx, selectedPlaybook, "inspect", "--config", "-", "--format", "json")
	if code != 0 || errOut != "" || strings.Contains(out, "example-secret") || !strings.Contains(out, "unavailable") {
		t.Fatalf("inspect failed: %d %q %q", code, out, errOut)
	}
	var inspect workflow.Inspection
	if err := json.Unmarshal([]byte(out), &inspect); err != nil || len(inspect.Plays) != 1 || len(inspect.Plays[0].Targets) != 1 ||
		inspect.Plays[0].Targets[0].IP != "192.0.2.10" {
		t.Fatalf("invalid inspection target: %+v %v", inspect, err)
	}
	code, out, errOut = callCLI(ctx, selectedPlaybook, "run", "--config", "-", "--limit", "backend", "--format", "json")
	var report executor.ExecutionSummaryJSON
	if err := json.Unmarshal([]byte(out), &report); code != exitNoTargets || err == nil && report.Status != "no_targets" || err != nil || !strings.Contains(errOut, "RECAP") {
		t.Fatalf("expected one stdout report and a stderr recap: %d %q %v", code, out, err)
	}
	code, out, _ = callCLI(ctx, "tasks: [{type: stat, args: {path: /etc/os-release, follow: sometimes}}]", "validate", "--inline", "--config", "-", "--format", "json")
	if code != exitUsage || !json.Valid([]byte(out)) || !strings.Contains(out, "follow") || !strings.Contains(out, "boolean") || strings.Contains(out, "sometimes") {
		t.Fatalf("expected invalid argument error: %d %s", code, out)
	}
	code, out, _ = callCLI(ctx, "tasks: [{type: debug, args: wrong}]", "validate", "--inline", "--config", "-", "--format", "json")
	if code != exitUsage || !strings.Contains(out, "args must be a mapping") {
		t.Fatalf("invalid shape accepted: %d %q", code, out)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	code, out, _ = callCLI(canceled, selectedPlaybook, "run", "--config", "-", "--format", "json")
	if code != exitStopped || !strings.Contains(out, `"status": "stopped"`) {
		t.Fatalf("wrong cancellation result: %d %q", code, out)
	}
	checkReport := `{"schema_version":2,"status":"failed","check_mode":true,"tasks":{"skipped":3},
		"servers":[{"ip":"192.0.2.10","errors":[{"play":"plugin regression","error":"Assertion failed: hello.stdout == 'private-fixture-value'"}]}]}`
	code, out, _ = callCLI(ctx, checkReport, "diagnose", "--format", "json")
	if code != 0 || !strings.Contains(out, "check_mode_dependency") || strings.Contains(out, "private-fixture-value") {
		t.Fatalf("check-mode diagnosis should classify the failure without copying raw errors: %d %q", code, out)
	}
}

func TestCLIStructuredRoundTripAgainstLocalSSH(t *testing.T) {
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
	cfg := &ssh.ServerConfig{PasswordCallback: func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if conn.User() == "fixture" && string(pass) == "fixture-password" {
			return nil, nil
		}
		return nil, fmt.Errorf("invalid fixture credentials")
	}}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
				server, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(ssh.Prohibited, "fixture does not execute commands")
				}
			}()
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	if err := util.AddKnownHost("127.0.0.1", port, signer.PublicKey(), filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"servers":[{"ip":"127.0.0.1","port":%d,"user":"fixture","password":"fixture-password"}],"tasks":[{"type":"debug","args":{"msg":"fixture succeeded"}}]}`, port)
	code, out, errOut := callCLI(t.Context(), input, "run", "--config", "-", "--json-summary", "-")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, `"success_servers": 1`) ||
		!strings.Contains(errOut, "fixture succeeded") || strings.Contains(out+errOut, "fixture-password") {
		t.Fatalf("bad stdout/stderr separation: %d %s", code, out)
	}
	code, out, errOut = callCLI(t.Context(), out, "diagnose", "--format", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"findings": []`) {
		t.Fatalf("run-to-diagnose failed: %d %q %q", code, out, errOut)
	}
	code, out, _ = callCLI(t.Context(), input, "run", "--config", "-", "--format", "json",
		"--report-html", filepath.Join(home, "missing-directory", "report.html"))
	if code != exitArtifact || !strings.Contains(out, `"status": "success"`) {
		t.Fatalf("artifact failure must preserve execution status: %d %q", code, out)
	}
	wrong := strings.Replace(input, "fixture-password", "wrong-password", 1)
	code, out, errOut = callCLI(t.Context(), wrong, "run", "--config", "-", "--format", "json")
	if code != exitFailed || !json.Valid([]byte(out)) || !strings.Contains(out, `"status": "failed"`) ||
		strings.Contains(out+errOut, "wrong-password") {
		t.Fatalf("wrong execution failure status: %d %q", code, out)
	}
}

func TestMCPCommandFixture(t *testing.T) {
	if os.Getenv("FLEETKITE_TEST_MCP_PROCESS") == "1" {
		os.Exit((cli{os.Stdin, os.Stdout, os.Stderr}).run(context.Background(), []string{"mcp"}))
	}
}

func TestCLIStdioMCPTools(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	store := extension.DefaultStore()
	bundle, err := store.Install(extension.Directory(filepath.Join("..", "examples", "plugins", "service-status")))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMCPCommandFixture$")
	command.Env = append(os.Environ(), "FLEETKITE_TEST_MCP_PROCESS=1")
	client := mcp.NewClient(&mcp.Implementation{Name: "FleetKite fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil || len(tools.Tools) != 7 {
		t.Fatalf("unexpected tools: %v %v", tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("tool %s should be read-only", tool.Name)
		}
	}
	cases := []struct {
		name   string
		input  map[string]any
		needle string
		fails  bool
	}{
		{"list_plugins", nil, "lineinfile", false},
		{"list_plugins", nil, "fleetkite/service-status", false},
		{"describe_plugin", map[string]any{"name": bundle.Manifest.ID, "sha256": bundle.Digest}, "argsSchema", false},
		{"describe_plugin", map[string]any{"name": "shell"}, "expect_pairs", false},
		{"describe_cli", nil, "exit_codes", false},
		{"validate_playbook", map[string]any{"document": selectedPlaybook}, "unavailable", false},
		{"validate_playbook", map[string]any{"document": "roles: [/nonexistent/role]\ntasks: [{type: debug}]"}, "does not load roles", false},
		{"diagnose_execution", map[string]any{"summary": map[string]any{"schema_version": 2, "status": "no_targets"}}, "no_targets", false},
		{"list_templates", nil, "file-stat", false},
		{"prepare_template", map[string]any{"name": "file-stat", "inputs": map[string]any{"host": "192.0.2.10", "user": "ops", "path": "/etc/os-release"}}, "/etc/os-release", false},
		{"prepare_template", map[string]any{"name": "arbitrary-command", "inputs": map[string]any{"host": "192.0.2.10", "user": "ops"}}, "", true},
	}
	for _, tc := range cases {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.input})
		if err != nil || result.IsError != tc.fails {
			t.Fatalf("tool %s: %+v %v", tc.name, result, err)
		}
		if !tc.fails {
			payload, _ := json.Marshal(result.StructuredContent)
			if !strings.Contains(string(payload), tc.needle) {
				t.Fatalf("tool %s did not return structured content: %s", tc.name, payload)
			}
		}
	}
}

func TestCLIPluginSigningWorkflowAndPublisherExposure(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	ctx := t.Context()

	// 1. 生成密钥对，私钥写入 0600 文件且绝不输出到 stdout/stderr
	keyDir := t.TempDir()
	keyPath := filepath.Join(keyDir, "publisher.key")
	pubPath := filepath.Join(keyDir, "publisher.pub")
	code, out, errOut := callCLI(ctx, "", "plugins", "keygen", "--out", keyPath, "--pub-out", pubPath, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("keygen failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, "PRIVATE KEY") {
		t.Fatalf("private key material leaked into CLI output: %q %q", out, errOut)
	}
	var keyInfo struct {
		Publisher string `json:"publisher"`
		PublicKey string `json:"publicKey"`
	}
	if err := json.Unmarshal([]byte(out), &keyInfo); err != nil || len(keyInfo.Publisher) != 64 || keyInfo.PublicKey == "" {
		t.Fatalf("unexpected keygen output: %q %v", out, err)
	}

	// 2. 复制样例插件到临时目录并签名为 ZIP；确认私钥在插件目录内时拒绝签名
	pluginDir := filepath.Join(t.TempDir(), "service-status")
	if err := copyDirForTest(filepath.Join("..", "examples", "plugins", "service-status"), pluginDir); err != nil {
		t.Fatal(err)
	}
	insideKey := filepath.Join(pluginDir, "assets", "leak.key")
	_ = os.MkdirAll(filepath.Dir(insideKey), 0755)
	_ = os.WriteFile(insideKey, []byte("dummy"), 0600)
	if code, _, _ := callCLI(ctx, "", "plugins", "sign", pluginDir, "--key", insideKey); code != exitUsage {
		t.Fatalf("expected exitUsage when key is inside plugin directory, got %d", code)
	}
	_ = os.RemoveAll(filepath.Join(pluginDir, "assets"))

	signedZip := filepath.Join(t.TempDir(), "service-status-signed.zip")
	code, out, errOut = callCLI(ctx, "", "plugins", "sign", pluginDir, "--key", keyPath, "--output", signedZip, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("sign failed: code=%d out=%q err=%q", code, out, errOut)
	}
	var signedInfo workflow.PluginInfo
	if err := json.Unmarshal([]byte(out), &signedInfo); err != nil || signedInfo.Publisher != keyInfo.Publisher {
		t.Fatalf("sign did not expose publisher fingerprint: %q %v", out, err)
	}

	// 3. 验证 plugins verify、install、list、show 及 text 输出均公开 publisher，且未授权不能执行
	code, out, errOut = callCLI(ctx, "", "plugins", "verify", signedZip, "--format", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, keyInfo.Publisher) {
		t.Fatalf("verify failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = callCLI(ctx, "", "plugins", "install", signedZip, "--format", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, keyInfo.Publisher) {
		t.Fatalf("install failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = callCLI(ctx, "", "plugins", "list", "--format", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, keyInfo.Publisher) {
		t.Fatalf("plugins list missing publisher: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = callCLI(ctx, "", "plugins", "show", signedInfo.Name, "--sha256", signedInfo.SHA256)
	if code != 0 || errOut != "" || !strings.Contains(out, "Publisher: "+keyInfo.Publisher) {
		t.Fatalf("plugins show text missing publisher: code=%d out=%q err=%q", code, out, errOut)
	}

	// 4. 私钥未进入签名 ZIP，且无本机授权时执行仍被拒绝
	projectDir := t.TempDir()
	code, _, errOut = callCLI(ctx, "", "plugins", "lock", signedInfo.Name, "--project", projectDir, "--sha256", signedInfo.SHA256)
	if code != 0 {
		t.Fatalf("lock failed: %d %q", code, errOut)
	}
	playbookPath := filepath.Join(projectDir, "playbook.yml")
	if err := os.WriteFile(playbookPath, []byte("servers: [{ip: 192.0.2.10, user: ops}]\ntasks: [{type: fleetkite/service-status, args: {unit: demo.service}}]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = callCLI(ctx, "", "run", "--config", playbookPath, "--format", "json")
	if code != exitFailed || !strings.Contains(out+errOut, "not approved") {
		t.Fatalf("signed plugin executed without local approval: code=%d out=%q err=%q", code, out, errOut)
	}
}

func copyDirForTest(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}

func TestValidatePluginArgumentTypes(t *testing.T) {
	for _, tc := range []struct {
		kind, args string
		want       int
	}{
		{"shell", `{command: echo, expect_pairs: [{prompt: "{{ prompt }}", answer: ""}]}`, 0},
		{"shell", `{command: echo, expect_pairs: [{prompt: "[bad-secret", answer: ok}]}`, exitUsage},
		{"shell", `{command: echo, expect_pairs: [{prompt: ready}]}`, exitUsage},
		{"shell", `{command: echo, end_prompt: "[bad-secret"}`, exitUsage},
		{"debug", `{msg: hello, verbosity: "{{ level }}"}`, 0},
		{"debug", `{msg: 5}`, exitUsage},
		{"debug", `{var: null}`, exitUsage},
		{"debug", `{verbosity: 1.5}`, exitUsage},
		{"debug", `{}`, 0},
		{"fail", `{msg: "bad", when: "false"}`, 0},
		{"fail", `{when: false}`, exitUsage},
		{"fail", `{msg: 8}`, exitUsage},
		{"http", `{url: "https://example.invalid", timeout: "{{ secs }}", status_code: [200, "204"]}`, 0},
		{"http", `{url: "https://example.invalid", timeout: 2.5}`, exitUsage},
		{"http", `{url: "https://example.invalid", status_code: [200, 204.5]}`, exitUsage},
		{"http", `{url: "https://example.invalid", timeout: "600", status_code: "200"}`, 0},
		{"http", `{url: "https://example.invalid", timeout: "601"}`, exitUsage},
		{"setup", `{}`, 0},
		{"setup", `{gather_subset: bad-secret}`, exitUsage},
		{"set_fact", `{foo: 1, cacheable: "{{ flag }}"}`, 0},
		{"set_fact", `{cacheable: true}`, exitUsage},
		{"set_fact", `{foo: 1, cacheable: bad-secret}`, exitUsage},
		{"async_status", `{jid: "{{ job.id }}"}`, 0},
		{"async_status", `{jid: bad-secret}`, exitUsage},
		{"git", `{repo: repo, dest: dest, force: "{{ clean }}"}`, 0},
		{"get_url", `{url: "https://example.invalid/a", dest: dest, timeout: "30"}`, 0},
		{"get_url", `{url: "https://example.invalid/a", dest: dest, timeout: "30s"}`, exitUsage},
		{"git", `{repo: repo, dest: dest, force: sometimes}`, exitUsage},
		{"git", `{repo: repo, dest: dest, force: "{{ clean }}", typo: true}`, exitUsage},
		{"stat", `{path: /tmp/a, follow: "{{ follow }}"}`, 0},
		{"stat", `{path: /tmp/a, get_md5: 1}`, exitUsage},
		{"file", `{path: /tmp/a, state: "{{ state }}", mode: "0644"}`, 0},
		{"file", `{path: /tmp/a, owner: 1001}`, exitUsage},
		{"wait_for", `{port: "{{ port }}", delay: "0", timeout: "30"}`, 0},
		{"wait_for", `{host: localhost, port: 0}`, exitUsage},
		{"wait_for", `{path: /tmp/a, search_regex: "["}`, exitUsage},
		{"expect", `{command: echo, responses: {}, timeout: "{{ seconds }}"}`, 0},
		{"expect", `{command: echo, responses: {ready: 123}}`, exitUsage},
		{"assert", `{that: ["1 == 1"], quiet: "{{ quiet }}"}`, 0},
		{"assert", `{that: ["true", " "]}`, exitUsage},
	} {
		input := "servers: [{ip: localhost, user: test}]\ntasks:\n  - type: " + tc.kind + "\n    args: " + tc.args + "\n"
		for _, mode := range []string{"--strict", "--inline"} {
			code, out, stderr := callCLI(t.Context(), input, "validate", mode, "--config", "-")
			if code != tc.want {
				t.Errorf("%s %s %s: got %d, want %d: %s %s", mode, tc.kind, tc.args, code, tc.want, out, stderr)
			}
		}
	}
}
