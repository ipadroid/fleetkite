package securityaudit

import (
	"os/exec"
	"strings"
	"testing"
)

func standardHealthIDs() []string {
	return []string{"time_sync", "filesystem_health", "reboot_required"}
}

func hasChineseRune(s string) bool {
	for _, r := range s {
		if r >= '\u4e00' && r <= '\u9fff' {
			return true
		}
	}
	return false
}

func assertStandardHealthFindingContract(t *testing.T, f Finding, id string) {
	t.Helper()
	if f.ID != id {
		t.Fatalf("ID = %q, want %q", f.ID, id)
	}
	if !hasChineseRune(f.Title) {
		t.Fatalf("Title should contain Chinese text, got %q", f.Title)
	}
	if f.Category != CategorySystem {
		t.Fatalf("Category = %q, want %q", f.Category, CategorySystem)
	}
	switch f.Severity {
	case SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo, SeverityPass:
	default:
		t.Fatalf("unexpected Severity %q", f.Severity)
	}
	if f.Status != CheckChecked && f.Status != CheckIncomplete {
		t.Fatalf("Status = %q, want checked or incomplete", f.Status)
	}
	if strings.TrimSpace(f.Summary) == "" || strings.TrimSpace(f.Evidence) == "" || strings.TrimSpace(f.Recommendation) == "" {
		t.Fatalf("finding fields should be populated: %+v", f)
	}
	if len([]rune(f.Evidence)) > maxEvidenceRunes {
		t.Fatalf("evidence exceeds %d runes: %d", maxEvidenceRunes, len([]rune(f.Evidence)))
	}
}

func assertStandardHealthNoLeak(t *testing.T, f Finding, forbidden ...string) {
	t.Helper()
	text := strings.Join([]string{f.ID, f.TitleKey, f.Title, f.Category, f.Severity, f.Summary, f.Evidence, f.Recommendation}, "\n")
	for _, value := range forbidden {
		if strings.Contains(text, value) {
			t.Fatalf("finding leaked %q: %+v", value, f)
		}
	}
}

func TestStandardHealthScriptContract(t *testing.T) {
	if got := standardHealthScript("unknown_check"); got != "" {
		t.Fatalf("unknown ID should return empty script, got %q", got)
	}
	ownKeys := map[string][]string{
		"time_sync":         {"SERVICE_PRESENT=", "CHRONY_SYNC=", "TIMEDATECTL_SYNC=", "NTPQ_SYNC="},
		"filesystem_health": {"INODE_STATUS=", "INODE_ROW ", "MOUNTS_STATUS=", "MOUNT_${key}="},
		"reboot_required":   {"REBOOT_REQUIRED=", "REBOOT_SOURCE="},
	}
	otherKeys := map[string][]string{
		"time_sync":         {"INODE_", "MOUNT_", "REBOOT_"},
		"filesystem_health": {"SERVICE_", "CHRONY_SYNC", "TIMEDATECTL_SYNC", "NTPQ_SYNC", "REBOOT_"},
		"reboot_required":   {"SERVICE_", "INODE_", "MOUNT_", "CHRONY_SYNC", "TIMEDATECTL_SYNC", "NTPQ_SYNC"},
	}
	forbidden := []string{
		"sh -c", "===FK_AUDIT:", "===FK_AUDIT_CUSTOM:",
		"sudo", "doas", "su -",
		"apt-get", "apt ", "dnf ", "yum ",
		"curl", "wget", "nc ", "ncat", "socat", "ssh ", "scp ",
		"systemctl start", "systemctl stop", "systemctl restart", "systemctl enable", "systemctl disable", "systemctl mask", "systemctl unmask", "systemctl daemon-reload",
		"timedatectl set-", "chronyc makestep", "chronyc -a", "ntpdate",
		"chmod", "chown", "rm -", "tee ", "sed -i", "touch ", "mkdir ", "cp ", "mv ", "ln -",
		"mount -o", "umount", "shutdown", "poweroff", "init 6", "kill ",
		"hostname", "/etc/shadow", ">>",
	}
	for _, id := range standardHealthIDs() {
		script := standardHealthScript(id)
		if strings.TrimSpace(script) == "" {
			t.Fatalf("script for %s is empty", id)
		}
		if standardHealthScript(id) != script {
			t.Fatalf("script for %s is not deterministic", id)
		}
		if !strings.Contains(script, "LC_ALL=C") {
			t.Fatalf("script for %s must use LC_ALL=C", id)
		}
		for _, key := range ownKeys[id] {
			if !strings.Contains(script, key) {
				t.Fatalf("script for %s missing normalized field %q", id, key)
			}
		}
		for _, key := range otherKeys[id] {
			if strings.Contains(script, key) {
				t.Fatalf("script for %s unexpectedly contains other-check field %q", id, key)
			}
		}
		for _, token := range forbidden {
			if strings.Contains(script, token) {
				t.Fatalf("script for %s contains forbidden token %q", id, token)
			}
		}
		sanitized := strings.ReplaceAll(script, "2>/dev/null", "")
		sanitized = strings.ReplaceAll(sanitized, ">/dev/null", "")
		if strings.Contains(sanitized, ">/") {
			t.Fatalf("script for %s has a file redirection", id)
		}
	}
}

func TestStandardHealthScriptsShellSyntax(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available for offline syntax check")
	}
	for _, id := range standardHealthIDs() {
		script := standardHealthScript(id)
		cmd := exec.Command(sh, "-n", "-c", script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sh -n failed for %s: %v\n%s\nscript:\n%s", id, err, string(out), script)
		}
	}
}

func TestStandardHealthTimeSyncFinding(t *testing.T) {
	t.Run("normal_chrony", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=chronyd",
			"SERVICE_STATE=active",
			"CHRONY_SYNC=in_sync",
			"TIMEDATECTL_SYNC=in_sync",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckChecked || f.Severity != SeverityPass {
			t.Fatalf("expected checked pass, got %+v", f)
		}
		if !strings.Contains(f.Summary, "运行中") || !strings.Contains(f.Summary, "已同步") {
			t.Fatalf("summary should show service and sync state separately: %q", f.Summary)
		}
		if !strings.Contains(f.Evidence, "chrony") {
			t.Fatalf("evidence should carry sanitized sync source: %q", f.Evidence)
		}
	})

	t.Run("normal_timesyncd", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=systemd-timesyncd",
			"SERVICE_STATE=active",
			"CHRONY_SYNC=not_installed",
			"TIMEDATECTL_SYNC=in_sync",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckChecked || f.Severity != SeverityPass {
			t.Fatalf("expected checked pass, got %+v", f)
		}
	})

	t.Run("normal_ntpd", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=ntpd",
			"SERVICE_STATE=active",
			"CHRONY_SYNC=not_installed",
			"TIMEDATECTL_SYNC=unknown",
			"NTPQ_SYNC=in_sync",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckChecked || f.Severity != SeverityPass {
			t.Fatalf("expected checked pass, got %+v", f)
		}
	})

	t.Run("abnormal_service_and_sync", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=chronyd",
			"SERVICE_STATE=inactive",
			"CHRONY_SYNC=out_of_sync",
			"TIMEDATECTL_SYNC=out_of_sync",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckChecked || f.Severity != SeverityHigh {
			t.Fatalf("expected checked high, got %+v", f)
		}
		if !strings.Contains(f.Summary, "未运行") || !strings.Contains(f.Summary, "未同步") {
			t.Fatalf("summary should keep both service and sync risks: %q", f.Summary)
		}
	})

	t.Run("abnormal_sync_only_medium", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=chronyd",
			"SERVICE_STATE=active",
			"CHRONY_SYNC=out_of_sync",
			"TIMEDATECTL_SYNC=unknown",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckChecked || f.Severity != SeverityMedium {
			t.Fatalf("expected checked medium, got %+v", f)
		}
	})

	t.Run("partial_risk_keeps_risk_and_is_incomplete", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=no",
			"SERVICE_NAME=none",
			"SERVICE_STATE=inactive",
			"CHRONY_SYNC=not_installed",
			"TIMEDATECTL_SYNC=unknown",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckIncomplete || f.Severity != SeverityMedium {
			t.Fatalf("expected incomplete medium retaining confirmed service risk, got %+v", f)
		}
		if !strings.Contains(f.Summary, "不评分") && !strings.Contains(f.Summary, "缺测") {
			t.Fatalf("summary should note missing sync scoring is withheld: %q", f.Summary)
		}
	})

	t.Run("missing_empty_and_garbage", func(t *testing.T) {
		for _, output := range []string{"", "   \n\t", "UNAVAILABLE", "unrecognized raw output", "HOSTNAME=secret-host"} {
			f := standardHealthFinding("time_sync", output)
			assertStandardHealthFindingContract(t, f, "time_sync")
			if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
				t.Fatalf("input %q should be incomplete info, got %+v", output, f)
			}
		}
	})

	t.Run("missing_systemd_is_incomplete_not_pass", func(t *testing.T) {
		output := strings.Join([]string{
			"SERVICE_PRESENT=unknown",
			"SERVICE_NAME=none",
			"SERVICE_STATE=unknown",
			"CHRONY_SYNC=in_sync",
			"TIMEDATECTL_SYNC=unknown",
			"NTPQ_SYNC=not_installed",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
			t.Fatalf("unknown service availability must not pass, got %+v", f)
		}
	})

	t.Run("invalid_or_transitional_values_are_incomplete", func(t *testing.T) {
		outputs := []string{
			"SERVICE_PRESENT=yes\nSERVICE_NAME=chronyd\nSERVICE_STATE=activating\nCHRONY_SYNC=in_sync",
			"SERVICE_PRESENT=yes\nSERVICE_NAME=chronyd\nSERVICE_STATE=active\nCHRONY_SYNC=maybe",
			"SERVICE_PRESENT=yes\nSERVICE_NAME=evil-unit\nSERVICE_STATE=active\nCHRONY_SYNC=in_sync",
			"SERVICE_PRESENT=no\nSERVICE_NAME=chronyd\nSERVICE_STATE=active\nCHRONY_SYNC=in_sync",
		}
		for _, output := range outputs {
			f := standardHealthFinding("time_sync", output)
			assertStandardHealthFindingContract(t, f, "time_sync")
			if f.Status != CheckIncomplete {
				t.Fatalf("invalid/transitional output should be incomplete: %q => %+v", output, f)
			}
		}
	})

	t.Run("redaction", func(t *testing.T) {
		output := strings.Join([]string{
			"HOSTNAME=secret-host-123",
			"CHRONY_SECRET=topsecret-token",
			"SERVICE_PRESENT=yes",
			"SERVICE_NAME=chronyd",
			"SERVICE_STATE=active",
			"CHRONY_SYNC=in_sync",
			"RAW_CHRONYC_LINE=leak-me-please",
			"SERVICE_NAME_INJECTED=chronyd secret-host-123",
		}, "\n")
		f := standardHealthFinding("time_sync", output)
		assertStandardHealthFindingContract(t, f, "time_sync")
		assertStandardHealthNoLeak(t, f, "secret-host-123", "topsecret-token", "leak-me-please")
	})
}

func standardFilesystemHealthyOutput() string {
	return strings.Join([]string{
		"INODE_STATUS=ok",
		"INODE_ROW 42 /",
		"INODE_ROW 15 /boot",
		"INODE_ROWS 2",
		"MOUNTS_STATUS=ok",
		"MOUNT_ROOT=rw",
		"MOUNT_BOOT=rw",
		"MOUNT_BOOT_EFI=absent",
		"MOUNT_VAR=absent",
		"MOUNT_USR=absent",
		"MOUNT_TMP=rw",
		"MOUNT_HOME=absent",
	}, "\n")
}

func standardFilesystemOutputWithInode(pct string) string {
	return strings.Join([]string{
		"INODE_STATUS=ok",
		"INODE_ROW " + pct + " /",
		"INODE_ROWS 1",
		"MOUNTS_STATUS=ok",
		"MOUNT_ROOT=rw",
		"MOUNT_BOOT=absent",
		"MOUNT_BOOT_EFI=absent",
		"MOUNT_VAR=absent",
		"MOUNT_USR=absent",
		"MOUNT_TMP=rw",
		"MOUNT_HOME=absent",
	}, "\n")
}

func TestStandardHealthFilesystemFinding(t *testing.T) {
	t.Run("normal", func(t *testing.T) {
		f := standardHealthFinding("filesystem_health", standardFilesystemHealthyOutput())
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckChecked || f.Severity != SeverityPass {
			t.Fatalf("expected checked pass, got %+v", f)
		}
		if !strings.Contains(f.Summary, "inode") || !strings.Contains(f.Summary, "不重复评估磁盘容量") {
			t.Fatalf("summary should state inode scope and avoid duplicate capacity scoring: %q", f.Summary)
		}
		if strings.Contains(f.Evidence, "容量") || strings.Contains(f.Evidence, "使用率 99") {
			t.Fatalf("evidence should not report block capacity: %q", f.Evidence)
		}
	})

	t.Run("normal_ignores_capacity_like_unknown_fields", func(t *testing.T) {
		output := standardFilesystemHealthyOutput() + "\nDISK_USED_PERCENT=99\nDF_CAPACITY=99%\nBLOCK_USE=99%"
		f := standardHealthFinding("filesystem_health", output)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckChecked || f.Severity != SeverityPass {
			t.Fatalf("unknown capacity fields must not trigger extra deduction, got %+v", f)
		}
		if strings.Contains(f.Evidence, "99") {
			t.Fatalf("unrecognized capacity values must not be echoed: %q", f.Evidence)
		}
	})

	t.Run("abnormal_inode_thresholds", func(t *testing.T) {
		cases := []struct {
			pct      string
			severity string
		}{
			{pct: "89", severity: SeverityPass},
			{pct: "90", severity: SeverityMedium},
			{pct: "94", severity: SeverityMedium},
			{pct: "95", severity: SeverityHigh},
			{pct: "100", severity: SeverityHigh},
		}
		for _, tc := range cases {
			f := standardHealthFinding("filesystem_health", standardFilesystemOutputWithInode(tc.pct))
			assertStandardHealthFindingContract(t, f, "filesystem_health")
			if f.Status != CheckChecked || f.Severity != tc.severity {
				t.Fatalf("inode %s%%: got status=%q severity=%q, want checked %q", tc.pct, f.Status, f.Severity, tc.severity)
			}
			if tc.severity != SeverityPass && (!strings.Contains(f.Summary, "inode") || !strings.Contains(f.Evidence, tc.pct+"%")) {
				t.Fatalf("inode %s%% risk should be reported: %+v", tc.pct, f)
			}
		}
	})

	t.Run("abnormal_readonly_mounts", func(t *testing.T) {
		rootRO := strings.Replace(standardFilesystemHealthyOutput(), "MOUNT_ROOT=rw", "MOUNT_ROOT=ro", 1)
		f := standardHealthFinding("filesystem_health", rootRO)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckChecked || f.Severity != SeverityHigh {
			t.Fatalf("read-only root should be checked high, got %+v", f)
		}
		if !strings.Contains(f.Summary, "根挂载点") {
			t.Fatalf("summary should mention read-only root: %q", f.Summary)
		}

		tmpRO := strings.Replace(standardFilesystemHealthyOutput(), "MOUNT_TMP=rw", "MOUNT_TMP=ro", 1)
		f = standardHealthFinding("filesystem_health", tmpRO)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckChecked || f.Severity != SeverityMedium {
			t.Fatalf("read-only non-root critical mount should be checked medium, got %+v", f)
		}
		if !strings.Contains(f.Summary, "/tmp") {
			t.Fatalf("summary should mention read-only mount: %q", f.Summary)
		}
	})

	t.Run("partial_risk_is_retained_and_incomplete", func(t *testing.T) {
		output := strings.Replace(standardFilesystemOutputWithInode("97"), "MOUNTS_STATUS=ok", "MOUNTS_STATUS=ok", 1)
		output = strings.Replace(output, "MOUNT_ROOT=rw", "MOUNT_ROOT=ro", 1)
		output += "\nINODE_STATUS=unavailable"
		f := standardHealthFinding("filesystem_health", output)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckIncomplete || f.Severity != SeverityHigh {
			t.Fatalf("confirmed risk with missing data should stay incomplete high, got %+v", f)
		}

		partial := strings.Join([]string{
			"INODE_STATUS=unavailable",
			"MOUNTS_STATUS=ok",
			"MOUNT_ROOT=ro",
			"MOUNT_BOOT=rw",
			"MOUNT_BOOT_EFI=absent",
			"MOUNT_VAR=absent",
			"MOUNT_USR=absent",
			"MOUNT_TMP=rw",
			"MOUNT_HOME=absent",
		}, "\n")
		f = standardHealthFinding("filesystem_health", partial)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		if f.Status != CheckIncomplete || f.Severity != SeverityHigh || !strings.Contains(f.Summary, "不评分") {
			t.Fatalf("expected incomplete high with scoring withheld, got %+v", f)
		}
	})

	t.Run("missing_and_incomplete_cases", func(t *testing.T) {
		healthy := standardFilesystemHealthyOutput()
		missingMount := strings.Replace(healthy, "MOUNT_HOME=absent", "", 1)
		rootAbsent := strings.Replace(healthy, "MOUNT_ROOT=rw", "MOUNT_ROOT=absent", 1)
		rootUnknown := strings.Replace(healthy, "MOUNT_ROOT=rw", "MOUNT_ROOT=weird", 1)
		mountsUnavailable := strings.Join([]string{
			"INODE_STATUS=ok",
			"INODE_ROW 20 /",
			"INODE_ROWS 1",
			"MOUNTS_STATUS=unavailable",
		}, "\n")
		mismatch := strings.Replace(healthy, "INODE_ROWS 2", "INODE_ROWS 5", 1)
		noRows := strings.Join([]string{
			"INODE_STATUS=ok",
			"INODE_ROWS 0",
			"MOUNTS_STATUS=ok",
			"MOUNT_ROOT=rw",
			"MOUNT_BOOT=absent",
			"MOUNT_BOOT_EFI=absent",
			"MOUNT_VAR=absent",
			"MOUNT_USR=absent",
			"MOUNT_TMP=rw",
			"MOUNT_HOME=absent",
		}, "\n")
		malformedRow := strings.Replace(healthy, "INODE_ROW 42 /", "INODE_ROW bad /", 1)
		unavailable := strings.Replace(healthy, "INODE_STATUS=ok", "INODE_STATUS=unavailable", 1)
		cases := map[string]string{
			"empty":             "",
			"garbage":           "unrecognized output",
			"missing mount key": missingMount,
			"root absent":       rootAbsent,
			"root invalid":      rootUnknown,
			"mounts missing":    mountsUnavailable,
			"row mismatch":      mismatch,
			"no rows":           noRows,
			"malformed row":     malformedRow,
			"inode unavailable": unavailable,
		}
		for name, output := range cases {
			t.Run(name, func(t *testing.T) {
				f := standardHealthFinding("filesystem_health", output)
				assertStandardHealthFindingContract(t, f, "filesystem_health")
				if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
					t.Fatalf("expected incomplete info for %s, got %+v", name, f)
				}
			})
		}
	})

	t.Run("redaction", func(t *testing.T) {
		output := strings.Join([]string{
			"HOSTNAME=secret-host-123",
			"BACKGROUND_SECRET=topsecret-token",
			"INODE_STATUS=ok",
			"INODE_ROW 20 /",
			"INODE_ROW 30 /mnt/secret?token",
			"INODE_ROWS 2",
			"MOUNTS_STATUS=ok",
			"MOUNT_ROOT=rw secret-host-123",
			"MOUNT_BOOT=absent",
			"MOUNT_BOOT_EFI=absent",
			"MOUNT_VAR=absent",
			"MOUNT_USR=absent",
			"MOUNT_TMP=rw",
			"MOUNT_HOME=absent",
		}, "\n")
		f := standardHealthFinding("filesystem_health", output)
		assertStandardHealthFindingContract(t, f, "filesystem_health")
		assertStandardHealthNoLeak(t, f, "secret-host-123", "topsecret-token", "secret?token")
		if f.Status != CheckIncomplete {
			t.Fatalf("malformed or injected rows must not pass, got %+v", f)
		}
	})
}

func TestStandardHealthRebootFinding(t *testing.T) {
	t.Run("normal_no_reboot", func(t *testing.T) {
		for _, output := range []string{
			"REBOOT_REQUIRED=no\nREBOOT_SOURCE=needs-restarting",
			"REBOOT_REQUIRED=no\nREBOOT_SOURCE=debian-flag",
		} {
			f := standardHealthFinding("reboot_required", output)
			assertStandardHealthFindingContract(t, f, "reboot_required")
			if f.Status != CheckChecked || f.Severity != SeverityPass {
				t.Fatalf("expected checked pass, got %+v", f)
			}
		}
	})

	t.Run("abnormal_reboot_required", func(t *testing.T) {
		for _, output := range []string{
			"REBOOT_REQUIRED=yes\nREBOOT_SOURCE=debian-flag",
			"REBOOT_REQUIRED=yes\nREBOOT_SOURCE=needs-restarting",
		} {
			f := standardHealthFinding("reboot_required", output)
			assertStandardHealthFindingContract(t, f, "reboot_required")
			if f.Status != CheckChecked || f.Severity != SeverityLow {
				t.Fatalf("expected checked low, got %+v", f)
			}
			if !strings.Contains(f.Summary, "需要重启") {
				t.Fatalf("summary should mention reboot requirement: %q", f.Summary)
			}
		}
	})

	t.Run("unknown_or_untrusted_is_incomplete_not_pass", func(t *testing.T) {
		outputs := []string{
			"",
			"unrecognized output",
			"REBOOT_REQUIRED=unknown\nREBOOT_SOURCE=none",
			"REBOOT_REQUIRED=unknown\nREBOOT_SOURCE=debian-flag-unreadable",
			"REBOOT_REQUIRED=unknown\nREBOOT_SOURCE=needs-restarting",
			"REBOOT_REQUIRED=yes\nREBOOT_SOURCE=none",
			"REBOOT_REQUIRED=no\nREBOOT_SOURCE=none",
			"REBOOT_REQUIRED=yes\nREBOOT_SOURCE=kernel-package",
			"REBOOT_REQUIRED=yes",
			"REBOOT_SOURCE=debian-flag",
			"REBOOT_REQUIRED=maybe\nREBOOT_SOURCE=debian-flag",
		}
		for _, output := range outputs {
			f := standardHealthFinding("reboot_required", output)
			assertStandardHealthFindingContract(t, f, "reboot_required")
			if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
				t.Fatalf("input %q should be incomplete info, got %+v", output, f)
			}
			if strings.Contains(f.Summary, "需要重启以完成") {
				t.Fatalf("untrusted input must not assert reboot required: %+v", f)
			}
		}
	})

	t.Run("does_not_guess_from_kernel_packages", func(t *testing.T) {
		output := strings.Join([]string{
			"KERNEL_PACKAGES=kernel-core-6.8.0-1.el10 kernel-6.8.0-1.el10",
			"KERNEL_RUNNING=6.8.0-1.el10",
			"KERNEL_NEWER_PACKAGE=yes",
			"REBOOT_HINT_RAW=please reboot",
		}, "\n")
		f := standardHealthFinding("reboot_required", output)
		assertStandardHealthFindingContract(t, f, "reboot_required")
		if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
			t.Fatalf("kernel packages alone must not infer reboot, got %+v", f)
		}
		assertStandardHealthNoLeak(t, f, "kernel-core-6.8.0-1.el10", "please reboot")
	})

	t.Run("redaction", func(t *testing.T) {
		output := strings.Join([]string{
			"HOSTNAME=secret-host-123",
			"REBOOT_SECRET=topsecret-token",
			"REBOOT_REQUIRED=yes",
			"REBOOT_SOURCE=debian-flag",
		}, "\n")
		f := standardHealthFinding("reboot_required", output)
		assertStandardHealthFindingContract(t, f, "reboot_required")
		assertStandardHealthNoLeak(t, f, "secret-host-123", "topsecret-token")
	})
}

func TestStandardHealthUnknownID(t *testing.T) {
	if got := standardHealthScript("not_supported"); got != "" {
		t.Fatalf("unknown script = %q, want empty", got)
	}
	f := standardHealthFinding("not_supported", "HOSTNAME=secret-host-123\nREBOOT_REQUIRED=no")
	assertStandardHealthFindingContract(t, f, "not_supported")
	if f.Status != CheckIncomplete || f.Severity != SeverityInfo {
		t.Fatalf("unknown ID should be incomplete info, got %+v", f)
	}
	assertStandardHealthNoLeak(t, f, "secret-host-123")
}
