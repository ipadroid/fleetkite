package securityaudit

import (
	"strings"
	"testing"
)

func TestSSHConfigScopeAndPasswordClaim(t *testing.T) {
	f := parseSSHConfig("PermitRootLogin yes\nPasswordAuthentication no\nAUTHORIZED_KEYS_USER=1\nAUTHORIZED_KEYS_ROOT=0")
	if f.Status != CheckChecked {
		t.Fatalf("expected checked status, got %q", f.Status)
	}
	if f.Severity != SeverityHigh {
		t.Fatalf("expected root-login configuration to remain flagged, got %q", f.Severity)
	}
	if !strings.Contains(f.Evidence, "配置文本范围") || !strings.Contains(f.Evidence, "未验证") {
		t.Fatalf("expected SSH config evidence to state its text-only scope, got %q", f.Evidence)
	}
	if !strings.Contains(f.Evidence, "sshd -T") {
		t.Fatalf("expected SSH config evidence to mention effective-config limitation, got %q", f.Evidence)
	}
	if strings.Contains(f.Summary, "root 密码登录") || strings.Contains(f.Summary, "允许 root 密码") {
		t.Fatalf("PermitRootLogin yes alone must not assert password login, got %q", f.Summary)
	}
	if !strings.Contains(f.Summary, "PermitRootLogin yes") || !strings.Contains(f.Summary, "不等同于密码认证已启用") {
		t.Fatalf("expected scoped PermitRootLogin wording, got %q", f.Summary)
	}
	if strings.Contains(f.Evidence, "近24小时") {
		t.Fatalf("unexpected 24h claim in ssh_config evidence: %q", f.Evidence)
	}

	healthy := parseSSHConfig("PermitRootLogin prohibit-password\nPasswordAuthentication no\nPermitEmptyPasswords no\nPort 22\nAUTHORIZED_KEYS_USER=2")
	if healthy.Status != CheckChecked || healthy.Severity != SeverityPass {
		t.Fatalf("expected healthy config checked/pass, got %+v", healthy)
	}
	if !strings.Contains(healthy.Summary, "未验证实际生效配置") {
		t.Fatalf("expected pass summary to state scope, got %q", healthy.Summary)
	}
}

func TestSSHConfigIncompleteCases(t *testing.T) {
	cases := []struct {
		name    string
		section string
		minInfo bool
	}{
		{name: "empty section", section: ""},
		{name: "unreadable marker", section: "SSHD_UNREADABLE\nAUTHORIZED_KEYS_USER=1\nAUTHORIZED_KEYS_ROOT=UNREADABLE"},
		{name: "missing config", section: "SSHD_CONFIG_READABLE=false\nSSHD_MISSING\nAUTHORIZED_KEYS_USER=0"},
		{name: "unreadable dropin", section: "SSHD_CONFIG_READABLE=true\nSSHD_DROPIN_UNREADABLE\nPasswordAuthentication no"},
		{name: "unreadable dropin dir", section: "SSHD_CONFIG_READABLE=true\nSSHD_DROPIN_DIR_UNREADABLE"},
		{name: "only key metadata", section: "AUTHORIZED_KEYS_USER=1"},
		{name: "unknown value", section: "PasswordAuthentication maybe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseSSHConfig(tc.section)
			if f.Status != CheckIncomplete {
				t.Fatalf("expected incomplete status, got %q (%+v)", f.Status, f)
			}
			if f.Severity != SeverityInfo {
				t.Fatalf("expected info severity for unconfirmed config, got %q (%+v)", f.Severity, f)
			}
			if !strings.Contains(f.Summary, "不完整") && !strings.Contains(f.Summary, "无法确认") {
				t.Fatalf("expected incomplete summary, got %q", f.Summary)
			}
			if !strings.Contains(f.Evidence, "配置文本范围") && tc.section != "" {
				t.Fatalf("expected scope note in incomplete evidence, got %q", f.Evidence)
			}
		})
	}

	readableEmpty := parseSSHConfig("SSHD_CONFIG_READABLE=true\nAUTHORIZED_KEYS_USER=0")
	if readableEmpty.Status != CheckChecked || readableEmpty.Severity != SeverityLow {
		t.Fatalf("expected readable config without explicit PasswordAuthentication to be checked/low, got %+v", readableEmpty)
	}
}

func TestSSHConfigIncompletePreservesConfirmedRisk(t *testing.T) {
	high := parseSSHConfig("SSHD_UNREADABLE\nPermitEmptyPasswords yes")
	if high.Status != CheckIncomplete || high.Severity != SeverityHigh {
		t.Fatalf("expected incomplete + high for confirmed PermitEmptyPasswords yes, got %+v", high)
	}
	if !strings.Contains(high.Summary, "PermitEmptyPasswords yes") {
		t.Fatalf("expected confirmed risk in summary, got %q", high.Summary)
	}

	med := parseSSHConfig("SSHD_DROPIN_UNREADABLE\nPasswordAuthentication yes")
	if med.Status != CheckIncomplete || med.Severity != SeverityMedium {
		t.Fatalf("expected incomplete + medium for confirmed PasswordAuthentication yes, got %+v", med)
	}
	if med.RemediationTemplate != TemplateHardenSSH {
		t.Fatalf("expected harden template for confirmed risk, got %q", med.RemediationTemplate)
	}
}

func TestSSHBruteforceNormalAndSampledEvidence(t *testing.T) {
	journal := parseSSHBruteforce("JOURNALCTL_STATUS=ok\nJOURNALCTL_RC=0\nSOURCE=journalctl\nWINDOW=journalctl:24h\nTOTAL_FAILED=0\nDETAIL_SHOWN=0", DefaultAuditPolicy())
	if journal.Status != CheckChecked || journal.Severity != SeverityPass {
		t.Fatalf("expected journalctl zero failures checked/pass, got %+v", journal)
	}
	if !strings.Contains(journal.Evidence, "journalctl 最近 24 小时查询") {
		t.Fatalf("expected journalctl window in evidence, got %q", journal.Evidence)
	}

	sample := parseSSHBruteforce("JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nSOURCE=/var/log/auth.log\nSAMPLE=tail:5000-lines\nTOTAL_FAILED=0\nDETAIL_SHOWN=0", DefaultAuditPolicy())
	if sample.Status != CheckChecked || sample.Severity != SeverityPass {
		t.Fatalf("expected successful file-tail sample checked/pass, got %+v", sample)
	}
	if !strings.Contains(sample.Evidence, "最近最多 5000 行文件尾抽样") || !strings.Contains(sample.Evidence, "非完整 24 小时") {
		t.Fatalf("expected explicit tail sample scope, got %q", sample.Evidence)
	}
	if !strings.Contains(sample.Evidence, "journalctl 查询超时") {
		t.Fatalf("expected journalctl timeout fallback note, got %q", sample.Evidence)
	}
	if strings.Contains(sample.Summary, "24小时") || strings.Contains(sample.Summary, "24 小时") || strings.Contains(sample.Evidence, "近24小时") {
		t.Fatalf("file-tail sample must not claim complete 24h: summary=%q evidence=%q", sample.Summary, sample.Evidence)
	}
	if !strings.Contains(sample.Summary, "文件尾抽样范围内") {
		t.Fatalf("expected sampled summary scope, got %q", sample.Summary)
	}

	legacyHigh := parseSSHBruteforce("SOURCE=/var/log/secure\nTOTAL_FAILED=245\nFailed password for root from 203.0.113.50 port 51234 ssh2\nInvalid user test from 198.51.100.8 port 44112", DefaultAuditPolicy())
	if legacyHigh.Status != CheckChecked || legacyHigh.Severity != SeverityHigh {
		t.Fatalf("expected legacy file source high checked, got %+v", legacyHigh)
	}
	if !strings.Contains(legacyHigh.Evidence, "文件尾抽样") || !strings.Contains(legacyHigh.Evidence, "203.0.113.50") {
		t.Fatalf("expected sampled scope and top IP in evidence, got %q", legacyHigh.Evidence)
	}
	if strings.Contains(legacyHigh.Summary, "近24小时") || strings.Contains(legacyHigh.Evidence, "近24小时") {
		t.Fatalf("file source must not claim full 24h: %+v", legacyHigh)
	}

	truncated := parseSSHBruteforce("JOURNALCTL_STATUS=ok\nJOURNALCTL_RC=0\nSOURCE=journalctl\nWINDOW=journalctl:24h\nTOTAL_FAILED=600\nDETAIL_SHOWN=500\nFailed password for root from 203.0.113.50 port 1 ssh2", DefaultAuditPolicy())
	if truncated.Severity != SeverityHigh || !strings.Contains(truncated.Evidence, "明细截断") {
		t.Fatalf("expected high risk with truncation note, got %+v", truncated)
	}
}

func TestSSHBruteforceIncompleteCases(t *testing.T) {
	cases := []struct {
		name    string
		section string
	}{
		{name: "empty", section: ""},
		{name: "unreadable", section: "UNREADABLE"},
		{name: "journal timeout no fallback", section: "JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nCOLLECT_STATUS=unreadable\nUNREADABLE"},
		{name: "journal error zero", section: "JOURNALCTL_STATUS=error\nJOURNALCTL_RC=1\nSOURCE=journalctl\nTOTAL_FAILED=0"},
		{name: "journal timeout zero", section: "JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nSOURCE=journalctl\nTOTAL_FAILED=0"},
		{name: "missing total", section: "JOURNALCTL_STATUS=ok\nJOURNALCTL_RC=0\nSOURCE=journalctl\nWINDOW=journalctl:24h"},
		{name: "invalid total", section: "SOURCE=/var/log/auth.log\nSAMPLE=tail:5000-lines\nTOTAL_FAILED=abc"},
		{name: "negative total", section: "SOURCE=/var/log/auth.log\nSAMPLE=tail:5000-lines\nTOTAL_FAILED=-1"},
		{name: "missing source", section: "JOURNALCTL_STATUS=ok\nTOTAL_FAILED=0"},
		{name: "collect unreadable", section: "COLLECT_STATUS=unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseSSHBruteforce(tc.section, DefaultAuditPolicy())
			if f.Status != CheckIncomplete {
				t.Fatalf("expected incomplete status, got %q (%+v)", f.Status, f)
			}
			if f.Severity != SeverityInfo {
				t.Fatalf("expected info severity, got %q (%+v)", f.Severity, f)
			}
			if f.Severity == SeverityPass || strings.Contains(f.Summary, "未发现 SSH 暴力破解") {
				t.Fatalf("failed collection must not become pass: %+v", f)
			}
			if strings.Contains(f.Evidence, "失败/无效用户次数: 0") {
				t.Fatalf("failed collection must not fabricate zero count: %q", f.Evidence)
			}
		})
	}

	timeoutNoFallback := parseSSHBruteforce("JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nCOLLECT_STATUS=unreadable\nUNREADABLE", DefaultAuditPolicy())
	if !strings.Contains(timeoutNoFallback.Summary, "超时") || !strings.Contains(timeoutNoFallback.Evidence, "UNREADABLE") || !strings.Contains(timeoutNoFallback.Evidence, "JOURNALCTL_RC=124") {
		t.Fatalf("expected timeout details in incomplete evidence, got %+v", timeoutNoFallback)
	}
}

func TestSSHBruteforceIncompletePreservesConfirmedRisk(t *testing.T) {
	partial := parseSSHBruteforce("JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nSOURCE=journalctl\nTOTAL_FAILED=245", DefaultAuditPolicy())
	if partial.Status != CheckIncomplete || partial.Severity != SeverityHigh {
		t.Fatalf("expected incomplete + high for confirmed failures, got %+v", partial)
	}
	if !strings.Contains(partial.Summary, "不完整") || !strings.Contains(partial.Summary, "245") {
		t.Fatalf("expected incomplete summary retaining confirmed count, got %q", partial.Summary)
	}
	if partial.Evidence == "" || strings.Contains(partial.Evidence, "失败/无效用户次数: 0") {
		t.Fatalf("unexpected partial evidence: %q", partial.Evidence)
	}

	fallback := parseSSHBruteforce("JOURNALCTL_STATUS=timeout\nJOURNALCTL_RC=124\nSOURCE=/var/log/secure\nSAMPLE=tail:5000-lines\nTOTAL_FAILED=245\nFailed password for root from 203.0.113.50 port 1 ssh2", DefaultAuditPolicy())
	if fallback.Status != CheckChecked || fallback.Severity != SeverityHigh {
		t.Fatalf("expected fallback sample high checked, got %+v", fallback)
	}
	if !strings.Contains(fallback.Summary, "文件尾抽样范围内") || !strings.Contains(fallback.Evidence, "203.0.113.50") {
		t.Fatalf("expected sampled risk evidence, got %+v", fallback)
	}
}

func TestSSHCollectScriptEvidenceMarkers(t *testing.T) {
	script := BuildCollectScript()
	required := []string{
		"SSHD_CONFIG_SCOPE=config_text",
		"SSHD_CONFIG_READABLE=true",
		"SSHD_MISSING",
		"SSHD_DROPIN_UNREADABLE",
		"JOURNALCTL_STATUS=timeout",
		"JOURNALCTL_RC=$jrc",
		"jrc=$?",
		"SAMPLE=tail:5000-lines",
		"DETAIL_SHOWN=",
		"COLLECT_STATUS=unreadable",
		"trc=$?",
	}
	for _, marker := range required {
		if !strings.Contains(script, marker) {
			t.Fatalf("collect script missing marker %q", marker)
		}
	}
	if strings.Contains(script, "journalctl -u ssh -u sshd --since \"24 hours ago\" --no-pager 2>&1 || true") {
		t.Fatal("journalctl timeout/exit code must not be swallowed by || true")
	}
	if strings.Contains(script, "tail -n 5000 /var/log/auth.log 2>/dev/null | grep") {
		t.Fatal("tail read errors must not be masked by a pipeline")
	}
	if strings.Count(script, "'") != 2 {
		t.Fatalf("embedded snippet must not break outer sh -c quoting, found %d single quotes", strings.Count(script, "'"))
	}
}

func TestSSHIncompleteChecksKeepOtherConfirmedRisks(t *testing.T) {
	raw := `
===FK_AUDIT:meta===
HOSTNAME=partial-node
NPROC=2
===FK_AUDIT:ssh_config===
SSHD_UNREADABLE
AUTHORIZED_KEYS_USER=1
AUTHORIZED_KEYS_ROOT=UNREADABLE
===FK_AUDIT:ssh_bruteforce===
JOURNALCTL_STATUS=timeout
JOURNALCTL_RC=124
COLLECT_STATUS=unreadable
UNREADABLE
===FK_AUDIT:exposed_ports===
tcp LISTEN 0 128 0.0.0.0:6379 0.0.0.0:* users:(("redis-server",pid=80,fd=6))
===FK_AUDIT:end===
`
	rep := ParseHostOutput(HostMeta{HostID: 9, IP: "10.0.0.9", Port: 22, User: "ops"}, raw)
	byID := map[string]Finding{}
	for _, f := range rep.Findings {
		byID[f.ID] = f
	}
	if byID[FindingSSHConfig].Status != CheckIncomplete || byID[FindingSSHConfig].Severity != SeverityInfo {
		t.Fatalf("expected incomplete ssh_config, got %+v", byID[FindingSSHConfig])
	}
	if byID[FindingSSHBruteforce].Status != CheckIncomplete || byID[FindingSSHBruteforce].Severity != SeverityInfo {
		t.Fatalf("expected incomplete ssh_bruteforce, got %+v", byID[FindingSSHBruteforce])
	}
	if byID[FindingExposedPorts].Severity != SeverityHigh || byID[FindingExposedPorts].Status != CheckChecked {
		t.Fatalf("expected independent high port risk preserved, got %+v", byID[FindingExposedPorts])
	}
}
