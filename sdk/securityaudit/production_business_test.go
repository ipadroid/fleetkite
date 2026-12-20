package securityaudit

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func checkPOSIXSyntax(t *testing.T, name, script string) {
	t.Helper()
	if script == "" {
		t.Fatalf("%s: generated empty script", name)
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader("export LC_ALL=C\n" + script + "\nrc=$?\nprintf '\\n===FK_PLAN_END===\\n'\nexit \"$rc\"\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: sh -n failed: %v\nstderr: %s\nscript:\n%s", name, err, stderr.String(), script)
	}
	// 采集片段本身不得调用 exit 结束外层协议。
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "exit" || strings.HasPrefix(trimmed, "exit ") || strings.HasPrefix(trimmed, "exit\t") {
			t.Fatalf("%s: script contains forbidden exit statement: %q", name, line)
		}
	}
	// 采集脚本须只读无提权，且不得泄露容器环境变量或发起 TLS 外联。
	for _, forbidden := range []string{"sudo ", "Config.Env", "s_client", "docker pull", "podman pull"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("%s: script contains forbidden token %q", name, forbidden)
		}
	}
}

func assertNoBusinessLeak(t *testing.T, name string, f Finding, secrets ...string) {
	t.Helper()
	if f.RemediationTemplate != "" {
		t.Fatalf("%s: RemediationTemplate must be empty, got %q", name, f.RemediationTemplate)
	}
	combined := strings.Join([]string{f.Title, f.Summary, f.Evidence, f.Recommendation}, "\n")
	for _, secret := range secrets {
		if secret != "" && strings.Contains(combined, secret) {
			t.Fatalf("%s: finding leaked %q in %q", name, secret, combined)
		}
	}
}

func TestProductionBusinessUnknownID(t *testing.T) {
	if s := productionBusinessScript("unknown_check", "/etc/ssl/cert.pem", "active", 10); s != "" {
		t.Fatalf("expected empty script for unknown id, got %q", s)
	}
	if f := productionBusinessFinding("unknown_check", "STATUS=ok", "active", 10); f != (Finding{}) {
		t.Fatalf("expected empty finding for unknown id, got %+v", f)
	}
}

func TestProductionBusinessScriptsSyntaxAndEscaping(t *testing.T) {
	maliciousTargets := []string{
		"/etc/ssl/a'b;id",
		"/var/backups/$(touch /tmp/pwn)",
		"/etc/ssl/`whoami`.pem",
		"/etc/ssl/cert.pem\nrm -rf /",
		"docker:web;id",
		"podman:$(whoami)",
		"nginx.service;id",
		"app'name.service",
		"../secret.service",
		"*.service",
	}

	cases := []struct {
		name     string
		id       string
		target   string
		expected string
		limit    int
	}{
		{"cert_valid", "certificate_expiry", "/etc/ssl/certs/app.pem", "", 0},
		{"cert_custom_limit", "certificate_expiry", "/etc/ssl/certs/my'cert.pem", "", 45},
		{"cert_negative_limit", "certificate_expiry", "/etc/ssl/certs/app.pem", "", -5},
		{"backup_valid", "backup_freshness", "/var/backups/app", "", 0},
		{"backup_custom_limit", "backup_freshness", "/var/backups/app data", "", 12},
		{"container_docker", "container_policy", "docker:web_app-1.0", "", 0},
		{"container_podman", "container_policy", "podman:api.prod", "", 0},
		{"service_active", "critical_services", "nginx.service", "active", 0},
		{"service_inactive", "critical_services", "telnet@1.service", "inactive", 0},
		{"service_bad_expected", "critical_services", "nginx.service", "active;id", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := productionBusinessScript(tc.id, tc.target, tc.expected, tc.limit)
			checkPOSIXSyntax(t, tc.name, s)
			if tc.id == "certificate_expiry" && tc.limit <= 0 && !strings.Contains(s, "warn_days=30\n") {
				t.Fatalf("expected default warn_days=30, got:\n%s", s)
			}
			if tc.id == "backup_freshness" && tc.limit <= 0 && !strings.Contains(s, "max_hours=24\n") {
				t.Fatalf("expected default max_hours=24, got:\n%s", s)
			}
		})
	}

	for _, id := range []string{"certificate_expiry", "backup_freshness", "container_policy", "critical_services"} {
		for _, bad := range maliciousTargets {
			t.Run(id+"_malicious", func(t *testing.T) {
				s := productionBusinessScript(id, bad, "active", 10)
				checkPOSIXSyntax(t, id, s)
				// 对于带非法字符的容器和服务名，脚本应直接返回 invalid_target。
				if id == "container_policy" || id == "critical_services" {
					if !strings.Contains(s, "STATUS=invalid_target") {
						t.Fatalf("expected invalid_target for %s with %q, got:\n%s", id, bad, s)
					}
					if strings.Contains(s, bad) {
						t.Fatalf("malicious target %q appeared in %s script", bad, id)
					}
				}
				if (id == "certificate_expiry" || id == "backup_freshness") && strings.Contains(bad, "\n") {
					if !strings.Contains(s, "STATUS=invalid_target") {
						t.Fatalf("expected invalid_target for newline target in %s", id)
					}
				}
			})
		}
	}
}

func TestCertificateExpiryFinding(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		limit    int
		status   string
		severity string
	}{
		{"pass_default", "STATUS=ok\nREMAINING_SECONDS=3456000\nWARN_DAYS=30\n", 0, CheckChecked, SeverityPass},
		{"medium_within_default", "STATUS=ok\nREMAINING_SECONDS=864000\nWARN_DAYS=30\n", 0, CheckChecked, SeverityMedium},
		{"medium_custom_limit", "STATUS=ok\nREMAINING_SECONDS=3456000\nWARN_DAYS=60\n", 60, CheckChecked, SeverityMedium},
		{"high_expired", "STATUS=ok\nREMAINING_SECONDS=-3600\nWARN_DAYS=30\n", 30, CheckChecked, SeverityHigh},
		{"empty", "", 30, CheckIncomplete, SeverityInfo},
		{"not_found", "STATUS=not_found\n", 30, CheckIncomplete, SeverityInfo},
		{"unreadable", "STATUS=unreadable\n", 30, CheckIncomplete, SeverityInfo},
		{"not_regular_file", "STATUS=not_regular_file\n", 30, CheckIncomplete, SeverityInfo},
		{"missing_tool", "STATUS=missing_tool\n", 30, CheckIncomplete, SeverityInfo},
		{"parse_error", "STATUS=parse_error\n", 30, CheckIncomplete, SeverityInfo},
		{"time_parse_error", "STATUS=time_parse_error\n", 30, CheckIncomplete, SeverityInfo},
		{"invalid_target", "STATUS=invalid_target\n", 30, CheckIncomplete, SeverityInfo},
		{"missing_remaining", "STATUS=ok\nWARN_DAYS=30\n", 30, CheckIncomplete, SeverityInfo},
		{"bad_remaining", "STATUS=ok\nREMAINING_SECONDS=abc\n", 30, CheckIncomplete, SeverityInfo},
		{"bad_warn_days", "STATUS=ok\nREMAINING_SECONDS=9999999\nWARN_DAYS=0\n", 30, CheckIncomplete, SeverityInfo},
		{"duplicate_key", "STATUS=ok\nSTATUS=ok\nREMAINING_SECONDS=9999999\n", 30, CheckIncomplete, SeverityInfo},
		{"unknown_key", "STATUS=ok\nREMAINING_SECONDS=9999999\nSUBJECT=secret.example.com\n", 30, CheckIncomplete, SeverityInfo},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := productionBusinessFinding("certificate_expiry", tc.output, "", tc.limit)
			if f.ID != "certificate_expiry" || f.Dimension != "security" || f.Status != tc.status || f.Severity != tc.severity {
				t.Fatalf("got %+v, want status=%s severity=%s", f, tc.status, tc.severity)
			}
			assertNoBusinessLeak(t, tc.name, f, "secret.example.com", "/etc/ssl", "STATUS=ok")
		})
	}
}

func TestBackupFreshnessFinding(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		limit    int
		status   string
		severity string
	}{
		{"pass_recent", "STATUS=ok\nTOTAL_FILES=3\nNONEMPTY_FILES=2\nSTAT_ERRORS=0\nAGE_SECONDS=7200\nMAX_AGE_HOURS=24\n", 0, CheckChecked, SeverityPass},
		{"medium_stale", "STATUS=ok\nTOTAL_FILES=3\nNONEMPTY_FILES=2\nSTAT_ERRORS=0\nAGE_SECONDS=90000\nMAX_AGE_HOURS=24\n", 0, CheckChecked, SeverityMedium},
		{"medium_stale_custom", "STATUS=ok\nTOTAL_FILES=1\nNONEMPTY_FILES=1\nSTAT_ERRORS=0\nAGE_SECONDS=18000\nMAX_AGE_HOURS=4\n", 4, CheckChecked, SeverityMedium},
		{"medium_no_files", "STATUS=no_files\nTOTAL_FILES=0\nNONEMPTY_FILES=0\nSTAT_ERRORS=0\nMAX_AGE_HOURS=24\n", 24, CheckChecked, SeverityMedium},
		{"medium_all_empty", "STATUS=all_empty\nTOTAL_FILES=2\nNONEMPTY_FILES=0\nSTAT_ERRORS=0\nMAX_AGE_HOURS=24\n", 24, CheckChecked, SeverityMedium},
		{"incomplete_all_empty_with_err", "STATUS=all_empty\nTOTAL_FILES=2\nNONEMPTY_FILES=0\nSTAT_ERRORS=1\nMAX_AGE_HOURS=24\n", 24, CheckIncomplete, SeverityInfo},
		{"incomplete_recent_with_stat_err", "STATUS=ok\nTOTAL_FILES=2\nNONEMPTY_FILES=2\nSTAT_ERRORS=1\nAGE_SECONDS=3600\nMAX_AGE_HOURS=24\n", 24, CheckIncomplete, SeverityInfo},
		{"incomplete_future_mtime", "STATUS=ok\nTOTAL_FILES=1\nNONEMPTY_FILES=1\nSTAT_ERRORS=0\nAGE_SECONDS=-60\nMAX_AGE_HOURS=24\n", 24, CheckIncomplete, SeverityInfo},
		{"incomplete_stale_with_stat_err", "STATUS=ok\nTOTAL_FILES=2\nNONEMPTY_FILES=1\nSTAT_ERRORS=1\nAGE_SECONDS=100000\nMAX_AGE_HOURS=24\n", 24, CheckIncomplete, SeverityInfo},
		{"not_found", "STATUS=not_found\n", 24, CheckIncomplete, SeverityInfo},
		{"not_dir", "STATUS=not_dir\n", 24, CheckIncomplete, SeverityInfo},
		{"unreadable", "STATUS=unreadable\n", 24, CheckIncomplete, SeverityInfo},
		{"missing_tool", "STATUS=missing_tool\n", 24, CheckIncomplete, SeverityInfo},
		{"time_error", "STATUS=time_error\n", 24, CheckIncomplete, SeverityInfo},
		{"stat_error", "STATUS=stat_error\n", 24, CheckIncomplete, SeverityInfo},
		{"invalid_target", "STATUS=invalid_target\n", 24, CheckIncomplete, SeverityInfo},
		{"bad_counts", "STATUS=ok\nTOTAL_FILES=1\nNONEMPTY_FILES=2\nSTAT_ERRORS=0\nAGE_SECONDS=10\n", 24, CheckIncomplete, SeverityInfo},
		{"unknown_key_filename", "STATUS=ok\nTOTAL_FILES=1\nNONEMPTY_FILES=1\nSTAT_ERRORS=0\nAGE_SECONDS=10\nFILE=db.sql\n", 24, CheckIncomplete, SeverityInfo},
		{"duplicate_key", "STATUS=no_files\nSTATUS=no_files\n", 24, CheckIncomplete, SeverityInfo},
		{"empty", "", 24, CheckIncomplete, SeverityInfo},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := productionBusinessFinding("backup_freshness", tc.output, "", tc.limit)
			if f.ID != "backup_freshness" || f.Dimension != "health" || f.Status != tc.status || f.Severity != tc.severity {
				t.Fatalf("got %+v, want status=%s severity=%s", f, tc.status, tc.severity)
			}
			if f.Status == CheckChecked && !strings.Contains(f.Evidence, "不代表备份可恢复") {
				t.Fatalf("backup_freshness evidence must disclaim recoverability: %q", f.Evidence)
			}
			assertNoBusinessLeak(t, tc.name, f, "db.sql", "/var/backups", "STATUS=ok")
		})
	}
}

func TestContainerPolicyFinding(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		status   string
		severity string
	}{
		{"pass_healthy", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityPass},
		{"pass_no_health", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=none\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityPass},
		{"info_starting", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=starting\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityInfo},
		{"high_privileged", "STATUS=ok\nRUNNING=true\nPRIVILEGED=true\nHEALTH=healthy\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityHigh},
		{"medium_stopped", "STATUS=ok\nRUNNING=false\nPRIVILEGED=false\nHEALTH=none\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityMedium},
		{"medium_unhealthy", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=unhealthy\nHOST_NET=false\nHOST_PID=false\n", CheckChecked, SeverityMedium},
		{"medium_host_net", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=true\nHOST_PID=false\n", CheckChecked, SeverityMedium},
		{"medium_host_pid", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=false\nHOST_PID=true\n", CheckChecked, SeverityMedium},
		{"incomplete_invalid_target", "STATUS=invalid_target\n", CheckIncomplete, SeverityInfo},
		{"incomplete_missing_tool", "STATUS=missing_tool\n", CheckIncomplete, SeverityInfo},
		{"incomplete_inspect_error", "STATUS=inspect_error\n", CheckIncomplete, SeverityInfo},
		{"incomplete_parse_error", "STATUS=parse_error\n", CheckIncomplete, SeverityInfo},
		{"incomplete_missing_field", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=false\n", CheckIncomplete, SeverityInfo},
		{"incomplete_bad_bool", "STATUS=ok\nRUNNING=yes\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=false\nHOST_PID=false\n", CheckIncomplete, SeverityInfo},
		{"incomplete_bad_health", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=weird\nHOST_NET=false\nHOST_PID=false\n", CheckIncomplete, SeverityInfo},
		{"incomplete_env_leak_key", "STATUS=ok\nRUNNING=true\nPRIVILEGED=false\nHEALTH=healthy\nHOST_NET=false\nHOST_PID=false\nENV=PASSWORD=123\n", CheckIncomplete, SeverityInfo},
		{"incomplete_empty", "", CheckIncomplete, SeverityInfo},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := productionBusinessFinding("container_policy", tc.output, "", 0)
			if f.ID != "container_policy" || f.Dimension != "security" || f.Status != tc.status || f.Severity != tc.severity {
				t.Fatalf("got %+v, want status=%s severity=%s", f, tc.status, tc.severity)
			}
			assertNoBusinessLeak(t, tc.name, f, "PASSWORD", "123", "STATUS=ok")
		})
	}
}

func TestCriticalServicesFinding(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expected string
		status   string
		severity string
	}{
		{"pass_active", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=active\n", "active", CheckChecked, SeverityPass},
		{"pass_inactive", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=inactive\n", "inactive", CheckChecked, SeverityPass},
		{"pass_not_found_when_inactive", "STATUS=not_found\n", "inactive", CheckChecked, SeverityPass},
		{"medium_inactive_when_active", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=inactive\n", "active", CheckChecked, SeverityMedium},
		{"medium_failed_when_active", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=failed\n", "active", CheckChecked, SeverityMedium},
		{"medium_active_when_inactive", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=active\n", "inactive", CheckChecked, SeverityMedium},
		{"medium_not_found_when_active", "STATUS=not_found\n", "active", CheckChecked, SeverityMedium},
		{"incomplete_query_failed", "STATUS=query_failed\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_missing_tool", "STATUS=missing_tool\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_invalid_target", "STATUS=invalid_target\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_invalid_expected_arg", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=active\n", "reloading", CheckIncomplete, SeverityInfo},
		{"incomplete_missing_load", "STATUS=ok\nACTIVE_STATE=active\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_bad_load", "STATUS=ok\nLOAD_STATE=bogus\nACTIVE_STATE=active\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_bad_active", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=unknown\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_unknown_key", "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=active\nUNIT=nginx.service\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_duplicate_key", "STATUS=not_found\nSTATUS=query_failed\n", "active", CheckIncomplete, SeverityInfo},
		{"incomplete_empty", "", "active", CheckIncomplete, SeverityInfo},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := productionBusinessFinding("critical_services", tc.output, tc.expected, 0)
			if f.ID != "critical_services" || f.Dimension != "health" || f.Status != tc.status || f.Severity != tc.severity {
				t.Fatalf("got %+v, want status=%s severity=%s", f, tc.status, tc.severity)
			}
			assertNoBusinessLeak(t, tc.name, f, "nginx.service", "STATUS=ok")
		})
	}
}

func TestProductionBusinessScriptReceipts(t *testing.T) {
	bin := t.TempDir()
	dir := filepath.Join(t.TempDir(), "app's private data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(dir, "private.pem")
	if err := os.WriteFile(cert, []byte("not real"), 0600); err != nil {
		t.Fatal(err)
	}
	writeFakeBin(t, bin, "openssl", "echo notAfter=test")
	writeFakeBin(t, bin, "date", `case "$*" in *-d*) echo 8000000 ;; *) echo 10000 ;; esac`)
	writeFakeBin(t, bin, "stat", "echo 9000:8")
	writeFakeBin(t, bin, "docker", `[ "$1" = "--host=unix:///var/run/docker.sock" ] || exit 1
echo 'true|false|healthy|bridge|'`)
	writeFakeBin(t, bin, "podman", `[ "$1" = "--remote=false" ] || exit 1
echo 'true|true|healthy|bridge|'`)
	for _, tt := range []struct{ id, target, severity string }{
		{"certificate_expiry", cert, SeverityPass},
		{"backup_freshness", dir, SeverityPass},
		{"container_policy", "docker:private", SeverityPass},
		{"container_policy", "podman:private", SeverityHigh},
	} {
		raw := runScriptWithFakePath(t, productionBusinessScript(tt.id, tt.target, "", 0), bin)
		f := productionBusinessFinding(tt.id, raw, "", 0)
		if strings.Contains(raw, "private") || f.Status != CheckChecked || f.Severity != tt.severity {
			t.Error(tt.id, raw, f)
		}
	}
}
