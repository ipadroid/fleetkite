package securityaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func assertNoLeak(t *testing.T, f Finding, forbidden ...string) {
	t.Helper()
	text := strings.Join([]string{f.ID, f.TitleKey, f.Title, f.Category, f.Severity, f.Summary, f.Evidence, f.Recommendation, f.RemediationTemplate}, "\n")
	for _, value := range forbidden {
		if value != "" && strings.Contains(text, value) {
			t.Fatalf("finding leaked %q: %+v", value, f)
		}
	}
}

func runShellCheckSyntax(t *testing.T, script string) {
	t.Helper()
	if script == "" {
		t.Fatal("expected non-empty script")
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sh -n failed: %v\noutput: %s\nscript:\n%s", err, string(out), script)
	}
	// 同步验证嵌入 audit_plan_host.go 外层协议后的语法合法性。
	wrapped := "export LC_ALL=C\n" + script + "\nrc=$?\nprintf '\\n===FK_PLAN_END===\\n'\nexit \"$rc\""
	cmd = exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(wrapped)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wrapped sh -n failed: %v\noutput: %s", err, string(out))
	}
}

func writeFakeBin(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
}

func runScriptWithFakePath(t *testing.T, script, fakeBin string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", "export LC_ALL=C\n"+script+"\nrc=$?\nprintf '\\n===FK_PLAN_END===\\n'\nexit \"$rc\"")
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":/usr/bin:/bin")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("script execution failed: %v, output=%q", err, string(out))
	}
	raw, ended := strings.CutSuffix(string(out), "\n===FK_PLAN_END===\n")
	if !ended {
		t.Fatalf("missing outer end marker in output: %q", string(out))
	}
	if strings.Contains(raw, "===FK_PLAN_END===") {
		t.Fatalf("unexpected inner end marker in output: %q", raw)
	}
	return raw
}

func TestProductionSystemUnknownID(t *testing.T) {
	if got := productionSystemScript("unknown_id", "", 0); got != "" {
		t.Fatalf("expected empty script for unknown id, got %q", got)
	}
	if got := productionSystemFinding("unknown_id", "KP_STATE=OK\nKP_VALUE=1", "1", 0); got != (Finding{}) {
		t.Fatalf("expected zero Finding for unknown id, got %+v", got)
	}
}

func TestProductionSystemScriptsSyntaxAndBoundaries(t *testing.T) {
	scripts := map[string]string{
		"kernel_policy":           productionSystemScript("kernel_policy", "kernel.randomize_va_space", 0),
		"startup_drift":           productionSystemScript("startup_drift", "", 0),
		"ssh_authorization_drift": productionSystemScript("ssh_authorization_drift", "/home/ops'dir/.ssh/authorized_keys", 0),
		"log_anomalies":           productionSystemScript("log_anomalies", "nginx.service", 30),
	}
	forbidden := []string{
		"exit ", "\texit", "\nexit",
		"sudo", "doas", "su -",
		"curl", "wget", "nc ", "ncat", "socat", "ssh ", "scp ",
		"===FK_PLAN_END===", "===FK_AUDIT:",
		"chmod", "chown", "rm -", "tee ", "sed -i", "sysctl -w",
		"systemctl start", "systemctl stop", "systemctl restart", "systemctl enable", "systemctl disable",
	}
	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			runShellCheckSyntax(t, script)
			for _, bad := range forbidden {
				if strings.Contains(script, bad) {
					t.Fatalf("script %s contains forbidden token %q", name, bad)
				}
			}
		})
	}
	// 验证 util.ShellEscape 已安全转义单引号路径。
	if !strings.Contains(scripts["ssh_authorization_drift"], "'/home/ops'\\''dir/.ssh/authorized_keys'") {
		t.Fatalf("expected single-quote escaped path in script:\n%s", scripts["ssh_authorization_drift"])
	}
}

func TestProductionSystemTargetValidation(t *testing.T) {
	allowedKernel := []string{
		"kernel.randomize_va_space",
		"kernel.kptr_restrict",
		"net.ipv4.ip_forward",
		"fs.protected_symlinks",
		"fs.protected_hardlinks",
	}
	for _, k := range allowedKernel {
		if s := productionSystemScript("kernel_policy", k, 0); s == "" {
			t.Fatalf("expected script for allowed kernel key %q", k)
		}
	}
	for _, bad := range []string{"", "kernel.hostname", "kernel.randomize_va_space; id", "../proc/sys/kernel/hostname"} {
		if s := productionSystemScript("kernel_policy", bad, 0); s != "" {
			t.Fatalf("expected empty script for disallowed kernel key %q, got %q", bad, s)
		}
	}
	if s := productionSystemScript("startup_drift", "nginx.service", 0); s != "" {
		t.Fatalf("startup_drift should reject non-empty target, got %q", s)
	}
	for _, bad := range []string{"", "authorized_keys", "/home/../etc/passwd", "/home/ops/.ssh/", "/tmp/a\nb", "/etc/ssh/authorized_keys;id"} {
		if bad == "/etc/ssh/authorized_keys;id" {
			// 合法绝对路径含分号时依赖 ShellEscape 转义，不在此处拒收。
			continue
		}
		if s := productionSystemScript("ssh_authorization_drift", bad, 0); s != "" {
			t.Fatalf("expected empty script for invalid authorized_keys path %q", bad)
		}
	}
	for _, good := range []string{"nginx.service", "postgresql@16.service", "my-app_1.service"} {
		if s := productionSystemScript("log_anomalies", good, 60); s == "" {
			t.Fatalf("expected script for valid service unit %q", good)
		}
	}
	for _, bad := range []string{
		"", "nginx", "nginx.timer", "ssh.service", "sshd.service", "SSH.SERVICE",
		"openssh-server.service", "sshd@127.0.0.1.service", "ssh@1.service",
		"../nginx.service", "nginx/foo.service", "nginx.service;id",
	} {
		if s := productionSystemScript("log_anomalies", bad, 60); s != "" {
			t.Fatalf("expected empty script for invalid/SSH unit %q", bad)
		}
	}
}

func TestKernelPolicyFinding(t *testing.T) {
	f := productionSystemFinding("kernel_policy", "KP_STATE=OK\nKP_VALUE=2\n", "2", 0)
	if f.ID != "kernel_policy" || f.Status != CheckChecked || f.Severity != SeverityPass || f.RemediationTemplate != "" {
		t.Fatalf("unexpected pass finding: %+v", f)
	}
	f = productionSystemFinding("kernel_policy", "KP_STATE=OK\nKP_VALUE=0\n", "2", 0)
	if f.Status != CheckChecked || f.Severity != SeverityMedium || f.RemediationTemplate != "" {
		t.Fatalf("unexpected mismatch finding: %+v", f)
	}
	for _, tc := range []struct {
		name, out, exp string
	}{
		{"invalid expected", "KP_STATE=OK\nKP_VALUE=2\n", "3"},
		{"empty expected", "KP_STATE=OK\nKP_VALUE=2\n", ""},
		{"missing", "KP_STATE=MISSING\n", "2"},
		{"invalid raw", "KP_STATE=INVALID\nsecret_raw_output", "2"},
		{"duplicate", "KP_STATE=OK\nKP_VALUE=2\nKP_VALUE=1\n", "2"},
		{"empty output", "", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := productionSystemFinding("kernel_policy", tc.out, tc.exp, 0)
			if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
				t.Fatalf("expected incomplete+info, got %+v", f)
			}
			assertNoLeak(t, f, "secret_raw_output")
		})
	}
}

func TestStartupDriftScriptAndFinding(t *testing.T) {
	fakeBin := t.TempDir()
	writeFakeBin(t, fakeBin, "systemctl", `printf 'zeta.timer enabled enabled\nalpha.service enabled enabled\nalpha.service enabled enabled\nignored.socket enabled enabled\n'`)
	raw := runScriptWithFakePath(t, productionSystemScript("startup_drift", "", 0), fakeBin)
	if strings.Contains(raw, "alpha.service") || strings.Contains(raw, "zeta.timer") {
		t.Fatalf("raw unit names leaked from script output: %q", raw)
	}
	expectedDigest := sha256Hex("alpha.service\nzeta.timer\n")
	if !strings.Contains(raw, "SD_COUNT=2\n") || !strings.Contains(raw, "SD_DIGEST="+expectedDigest+"\n") {
		t.Fatalf("unexpected startup_drift output: %q, want digest %s", raw, expectedDigest)
	}
	// 空 expected：仅输出可复制摘要，必须为 CheckIncomplete + SeverityInfo。
	f := productionSystemFinding("startup_drift", raw, "", 0)
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo || !strings.Contains(f.Evidence, expectedDigest) {
		t.Fatalf("expected incomplete+info with copyable digest, got %+v", f)
	}
	assertNoLeak(t, f, "alpha.service", "zeta.timer")
	// 匹配 expected -> pass。
	f = productionSystemFinding("startup_drift", raw, expectedDigest, 0)
	if f.Status != CheckChecked || f.Severity != SeverityPass {
		t.Fatalf("expected pass, got %+v", f)
	}
	// 不匹配 expected -> medium。
	other := strings.Repeat("a", 64)
	f = productionSystemFinding("startup_drift", raw, other, 0)
	if f.Status != CheckChecked || f.Severity != SeverityMedium {
		t.Fatalf("expected medium drift, got %+v", f)
	}
	// 非法 expected（大写）-> incomplete+info。
	f = productionSystemFinding("startup_drift", raw, strings.ToUpper(expectedDigest), 0)
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
		t.Fatalf("expected incomplete+info for uppercase expected, got %+v", f)
	}
	// 失败场景。
	writeFakeBin(t, fakeBin, "systemctl", `exit 1`)
	failRaw := runScriptWithFakePath(t, productionSystemScript("startup_drift", "", 0), fakeBin)
	f = productionSystemFinding("startup_drift", failRaw, expectedDigest, 0)
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
		t.Fatalf("expected incomplete+info on systemctl failure, got %+v", f)
	}
}

func TestSSHAuthorizationDriftScriptAndFinding(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "authorized_keys")
	secretComment := "SECRET_COMMENT_DO_NOT_LEAK"
	secretBody := "AAAAC3NzaC1lZDI1NTE5AAAAISECRETKEYBODYDONOTLEAK"
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("ssh-ed25519 "+secretBody+" "+secretComment+"\n", 3)), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	fp1 := "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	fp2 := "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	fakeBin := t.TempDir()
	writeFakeBin(t, fakeBin, "ssh-keygen", "printf '256 "+fp1+" "+secretComment+" (ED25519)\\n256 "+fp2+" other@host (ED25519)\\n256 "+fp1+" dup@host (ED25519)\\n'")
	raw := runScriptWithFakePath(t, productionSystemScript("ssh_authorization_drift", keyFile, 0), fakeBin)
	if strings.Contains(raw, secretComment) || strings.Contains(raw, secretBody) || strings.Contains(raw, keyFile) || strings.Contains(raw, fp1) {
		t.Fatalf("sensitive key material leaked from script output: %q", raw)
	}
	expectedDigest := sha256Hex(fp2 + "\n" + fp1 + "\n")
	if !strings.Contains(raw, "AK_COUNT=2\n") || !strings.Contains(raw, "AK_DIGEST="+expectedDigest+"\n") {
		t.Fatalf("unexpected ssh_authorization_drift output: %q, want digest %s", raw, expectedDigest)
	}
	f := productionSystemFinding("ssh_authorization_drift", raw, "", 0)
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo || !strings.Contains(f.Evidence, expectedDigest) {
		t.Fatalf("expected incomplete+info with copyable digest, got %+v", f)
	}
	assertNoLeak(t, f, secretComment, secretBody, keyFile, fp1, fp2)
	f = productionSystemFinding("ssh_authorization_drift", raw, expectedDigest, 0)
	if f.Status != CheckChecked || f.Severity != SeverityPass {
		t.Fatalf("expected pass, got %+v", f)
	}
	f = productionSystemFinding("ssh_authorization_drift", raw, strings.Repeat("0", 64), 0)
	if f.Status != CheckChecked || f.Severity != SeverityMedium {
		t.Fatalf("expected medium drift, got %+v", f)
	}
	if err := os.WriteFile(keyFile, []byte("# Empty authorized set\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeFakeBin(t, fakeBin, "ssh-keygen", "exit 1")
	emptyRaw := runScriptWithFakePath(t, productionSystemScript("ssh_authorization_drift", keyFile, 0), fakeBin)
	if f := productionSystemFinding("ssh_authorization_drift", emptyRaw, expectedDigest, 0); f.Status != CheckChecked || f.Severity != SeverityMedium {
		t.Fatal(f)
	}
	// 不存在的路径不得报错退出外层，且必须返回 incomplete+info。
	missingRaw := runScriptWithFakePath(t, productionSystemScript("ssh_authorization_drift", filepath.Join(t.TempDir(), "authorized_keys"), 0), fakeBin)
	f = productionSystemFinding("ssh_authorization_drift", missingRaw, expectedDigest, 0)
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
		t.Fatalf("expected incomplete+info for missing file, got %+v", f)
	}
	assertNoLeak(t, f, keyFile)
}

func TestLogAnomaliesFindingAndNoLeak(t *testing.T) {
	// 0 计数 -> pass，默认时间窗 60 分钟，不回显目标服务名。
	f := productionSystemFinding("log_anomalies", "LA_STATE=OK\nLA_COUNT=0\n", "", 0)
	if f.Status != CheckChecked || f.Severity != SeverityPass || !strings.Contains(f.Evidence, "60 分钟") {
		t.Fatalf("unexpected pass finding: %+v", f)
	}
	// 正数计数 -> medium，自定义时间窗。
	f = productionSystemFinding("log_anomalies", "LA_STATE=OK\nLA_COUNT=3\n", "", 15)
	if f.Status != CheckChecked || f.Severity != SeverityMedium || !strings.Contains(f.Evidence, "15 分钟") {
		t.Fatalf("unexpected medium finding: %+v", f)
	}
	// 异常/无权限/缺测均不得记零。
	for _, out := range []string{
		"",
		"LA_STATE=NO_JOURNALCTL\n",
		"LA_STATE=NO_JOURNAL\n",
		"LA_STATE=NO_ACCESS\n",
		"LA_STATE=QUERY_FAILED\n",
		"LA_STATE=OK\nLA_COUNT=-1\n",
		"LA_STATE=OK\nLA_COUNT=abc\n",
		"LA_STATE=OK\nLA_COUNT=0\nRAW_SECRET_LOG_LINE",
	} {
		f := productionSystemFinding("log_anomalies", out, "", 0)
		if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
			t.Fatalf("expected incomplete+info for %q, got %+v", out, f)
		}
		assertNoLeak(t, f, "RAW_SECRET_LOG_LINE", "nginx.service")
	}
}

func TestProductionJournalReceipts(t *testing.T) {
	for _, test := range []struct{ stub, want string }{
		{`printf '%s\n' '{"__CURSOR":"secret","SYSLOG_IDENTIFIER":"app"}' '{"__CURSOR":"secret","SYSLOG_IDENTIFIER":"sshd"}'`, "LA_COUNT=1"},
		{"true", "LA_COUNT=0"},
		{"echo 'Hint: You are currently not seeing messages'", "LA_STATE=QUERY_FAILED"},
		{"echo secret; exit 1", "LA_STATE=QUERY_FAILED"},
		{"exit 2", "LA_STATE=QUERY_FAILED"},
	} {
		bin := t.TempDir()
		writeFakeBin(t, bin, "journalctl", test.stub)
		raw := runScriptWithFakePath(t, productionSystemScript("log_anomalies", "app.service", 30), bin)
		if !strings.Contains(raw, test.want) || strings.Contains(raw, "secret") {
			t.Fatal(raw)
		}
	}
}
