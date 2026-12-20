package securityaudit

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func standardSecurityTestIDs() []string {
	return []string{
		stdCheckFilePermissions,
		stdCheckAccountPolicy,
		stdCheckMandatoryAccess,
		stdCheckAuditLogging,
	}
}

func TestStandardSecurityScriptsFixedAndSafe(t *testing.T) {
	forbiddenCmd := regexp.MustCompile(`(?m)(^|[;&|]\s*|\b(?:then|do|else)\s+)(?:sudo|su|chmod|chown|chgrp|rm|mv|cp|mkdir|rmdir|touch|tee|truncate|dd|curl|wget|nc|ncat|socat|ssh|scp|sftp|ftp|apt|apt-get|yum|dnf|rpm|systemctl|service|passwd|chpasswd|useradd|usermod|userdel|visudo|crontab|install)\b`)
	forbiddenRead := regexp.MustCompile(`\b(cat|grep|awk|sed|tail|head|journalctl|less|strings|base64|openssl)\b`)
	seen := make(map[string]bool)
	for _, id := range standardSecurityTestIDs() {
		script := standardSecurityScript(id)
		if script == "" {
			t.Fatalf("standardSecurityScript(%q) returned empty", id)
		}
		if seen[script] {
			t.Fatalf("script for %q duplicates another check", id)
		}
		seen[script] = true
		if !strings.HasPrefix(script, "LC_ALL=C\nexport LC_ALL\n") {
			t.Fatalf("script for %q must set LC_ALL=C", id)
		}
		if strings.Contains(script, "===FK_AUDIT") || strings.Contains(script, "sh -c") {
			t.Fatalf("script for %q must not contain outer wrapper or audit markers", id)
		}
		if strings.Contains(script, "\x60") {
			t.Fatalf("script for %q must not use backtick command substitution", id)
		}
		if strings.Contains(script, "<<") {
			t.Fatalf("script for %q must not use heredocs", id)
		}
		if match := forbiddenCmd.FindString(script); match != "" {
			t.Fatalf("script for %q contains forbidden command %q", id, match)
		}
		if match := forbiddenRead.FindString(script); match != "" {
			t.Fatalf("script for %q contains forbidden read command %q", id, match)
		}
		noWrite := strings.ReplaceAll(script, ">/dev/null", "")
		noWrite = strings.ReplaceAll(noWrite, "2>&1", "")
		if strings.Contains(noWrite, ">") {
			t.Fatalf("script for %q contains file redirection or write operator", id)
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sh -n failed for %q: %v\n%s", id, err, string(out))
		}
	}
	if got := standardSecurityScript("not_a_real_check"); got != "" {
		t.Fatalf("unknown ID script = %q, want empty", got)
	}
	fp := standardSecurityScript(stdCheckFilePermissions)
	if !strings.Contains(fp, "command -v stat") {
		t.Fatal("file permissions script must guard stat command availability")
	}
	if strings.Contains(fp, "AP_") || strings.Contains(fp, "MA_") || strings.Contains(fp, "AL_") {
		t.Fatal("file permissions script must only collect its own check")
	}
	ap := standardSecurityScript(stdCheckAccountPolicy)
	if strings.Contains(ap, "/etc/shadow") || strings.Contains(ap, "FP_") || strings.Contains(ap, "MA_") || strings.Contains(ap, "AL_") {
		t.Fatal("account policy script must not read shadow or other checks")
	}
	ma := standardSecurityScript(stdCheckMandatoryAccess)
	if strings.Contains(ma, "FP_") || strings.Contains(ma, "AP_") || strings.Contains(ma, "AL_") {
		t.Fatal("mandatory access script must only collect its own check")
	}
	al := standardSecurityScript(stdCheckAuditLogging)
	if strings.Contains(al, "/var/log/syslog") || strings.Contains(al, "/var/log/messages") || strings.Contains(al, "/var/log/auth.log") {
		t.Fatal("audit logging script must not read log file contents")
	}
	if strings.Contains(al, "FP_") || strings.Contains(al, "AP_") || strings.Contains(al, "MA_") {
		t.Fatal("audit logging script must only collect its own check")
	}
}

func standardSecurityAssertFields(t *testing.T, f Finding, id string) {
	t.Helper()
	if f.ID != id {
		t.Fatalf("ID = %q, want %q", f.ID, id)
	}
	if f.Title == "" || !containsNonASCII(f.Title) {
		t.Fatalf("Title should be non-empty Chinese, got %q", f.Title)
	}
	if f.Category == "" {
		t.Fatal("Category is empty")
	}
	switch f.Severity {
	case SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo, SeverityPass:
	default:
		t.Fatalf("unexpected severity %q", f.Severity)
	}
	if f.Status != CheckChecked && f.Status != CheckIncomplete {
		t.Fatalf("Status = %q, want checked or incomplete", f.Status)
	}
	if f.Summary == "" || f.Evidence == "" || f.Recommendation == "" {
		t.Fatalf("missing required text fields: %+v", f)
	}
}

func containsNonASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

func standardSecurityAssertNoLeak(t *testing.T, f Finding, secrets ...string) {
	t.Helper()
	fields := []string{f.Title, f.Summary, f.Evidence, f.Recommendation}
	for _, secret := range secrets {
		for _, field := range fields {
			if strings.Contains(field, secret) {
				t.Fatalf("finding leaked %q in %q", secret, field)
			}
		}
	}
}

func standardFPFixture() string {
	return strings.Join([]string{
		"FP_ITEM=passwd", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=644",
		"FP_ITEM=group", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=644",
		"FP_ITEM=shadow", "FP_STATE=OK", "FP_UID=0", "FP_GID=42", "FP_MODE=640",
		"FP_ITEM=gshadow", "FP_STATE=OK", "FP_UID=0", "FP_GID=42", "FP_MODE=640",
		"FP_ITEM=sudoers", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=440",
		"FP_ITEM=sshd_config", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=644",
		"FP_ITEM=crontab", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=644",
		"FP_ITEM=sudoers_dir", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=750",
		"FP_ITEM=ssh_dir", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=755",
		"FP_ITEM=root_ssh_dir", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=700",
		"FP_ITEM=root_authorized_keys", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=600",
		"FP_ITEM=ssl_private", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=710",
		"FP_ITEM=cron_d", "FP_STATE=OK", "FP_UID=0", "FP_GID=0", "FP_MODE=755",
		"FP_SCAN_SUDOERS_DIR=OK",
		"FP_SCAN_ITEM=sudoers_file", "FP_SCAN_STATE=OK", "FP_SCAN_UID=0", "FP_SCAN_GID=0", "FP_SCAN_MODE=440",
		"FP_SCAN_CRON_DIR=OK",
		"FP_SCAN_ITEM=cron_file", "FP_SCAN_STATE=OK", "FP_SCAN_UID=0", "FP_SCAN_GID=0", "FP_SCAN_MODE=644",
		"FP_SCAN_SSH_KEYS_DIR=OK",
		"FP_SCAN_ITEM=ssh_host_key", "FP_SCAN_STATE=OK", "FP_SCAN_UID=0", "FP_SCAN_GID=0", "FP_SCAN_MODE=600",
		"FP_DONE=1",
	}, "\n")
}

func TestStandardFilePermissionsFinding(t *testing.T) {
	id := stdCheckFilePermissions
	pass := standardSecurityFinding(id, standardFPFixture())
	standardSecurityAssertFields(t, pass, id)
	if pass.Status != CheckChecked || pass.Severity != SeverityPass {
		t.Fatalf("normal fixture should pass, got %+v", pass)
	}

	risky := strings.Replace(standardFPFixture(), "FP_ITEM=shadow\nFP_STATE=OK\nFP_UID=0\nFP_GID=42\nFP_MODE=640", "FP_ITEM=shadow\nFP_STATE=OK\nFP_UID=0\nFP_GID=42\nFP_MODE=644", 1)
	risky = strings.Replace(risky, "FP_SCAN_ITEM=ssh_host_key\nFP_SCAN_STATE=OK\nFP_SCAN_UID=0\nFP_SCAN_GID=0\nFP_SCAN_MODE=600", "FP_SCAN_ITEM=ssh_host_key\nFP_SCAN_STATE=OK\nFP_SCAN_UID=0\nFP_SCAN_GID=0\nFP_SCAN_MODE=644", 1)
	risk := standardSecurityFinding(id, risky)
	standardSecurityAssertFields(t, risk, id)
	if risk.Status != CheckChecked || risk.Severity != SeverityHigh {
		t.Fatalf("abnormal fixture should be checked high, got %+v", risk)
	}

	partial := strings.Replace(risky, "FP_DONE=1", "", 1)
	partialFinding := standardSecurityFinding(id, partial)
	if partialFinding.Status != CheckIncomplete || partialFinding.Severity != SeverityHigh {
		t.Fatalf("partial risk must be retained with incomplete status, got %+v", partialFinding)
	}

	missing := strings.Replace(standardFPFixture(), "FP_ITEM=passwd\nFP_STATE=OK\nFP_UID=0\nFP_GID=0\nFP_MODE=644\n", "", 1)
	missingFinding := standardSecurityFinding(id, missing)
	if missingFinding.Status != CheckIncomplete || missingFinding.Severity != SeverityInfo {
		t.Fatalf("missing required item should be incomplete/info, got %+v", missingFinding)
	}

	unreadable := strings.Replace(standardFPFixture(), "FP_ITEM=root_ssh_dir\nFP_STATE=OK\nFP_UID=0\nFP_GID=0\nFP_MODE=700", "FP_ITEM=root_ssh_dir\nFP_STATE=UNREADABLE\nFP_UID=0\nFP_GID=0\nFP_MODE=700", 1)
	unreadableFinding := standardSecurityFinding(id, unreadable)
	if unreadableFinding.Status != CheckIncomplete || unreadableFinding.Severity != SeverityInfo {
		t.Fatalf("unreadable metadata should not pass, got %+v", unreadableFinding)
	}

	secretOutput := standardFPFixture() + "\n" +
		"cat /etc/shadow root:$6$SHADOW_HASH_SECRET:19000:0:99999:7:::\n" +
		"FP_EXTRA=user=alice password=PLAINTEXT_SECRET\n" +
		"FP_MODE=644SECRET\n"
	secretFinding := standardSecurityFinding(id, secretOutput)
	standardSecurityAssertFields(t, secretFinding, id)
	standardSecurityAssertNoLeak(t, secretFinding, "SHADOW_HASH_SECRET", "alice", "PLAINTEXT_SECRET", "644SECRET", "root:$6$")
	unknown := standardSecurityFinding("unknown_standard_id", "FP_DONE=1")
	standardSecurityAssertFields(t, unknown, "unknown_standard_id")
	if unknown.Status != CheckIncomplete || unknown.Severity != SeverityInfo || unknown.ID != "unknown_standard_id" {
		t.Fatalf("unknown ID finding malformed: %+v", unknown)
	}
}

func standardAccountFixture() string {
	return strings.Join([]string{
		"AP_LOGIN_DEFS_STATE=OK",
		"AP_PASS_MAX_DAYS=90",
		"AP_PASS_MIN_DAYS=1",
		"AP_PASS_WARN_AGE=7",
		"AP_USERADD_STATE=OK",
		"AP_USERADD_INACTIVE=30",
		"AP_PAM_STATE=OK",
		"AP_PAM_LOCK=yes",
		"AP_PAM_DENY=UNSET",
		"AP_PAM_UNLOCK_TIME=UNSET",
		"AP_FAILLOCK_CONF_STATE=OK",
		"AP_FAILLOCK_CONF_DENY=5",
		"AP_FAILLOCK_CONF_UNLOCK=900",
		"AP_TMOUT_STATE=OK",
		"AP_TMOUT=600",
		"AP_DONE=1",
	}, "\n")
}

func TestStandardAccountPolicyFinding(t *testing.T) {
	id := stdCheckAccountPolicy
	pass := standardSecurityFinding(id, standardAccountFixture())
	standardSecurityAssertFields(t, pass, id)
	if pass.Status != CheckChecked || pass.Severity != SeverityPass {
		t.Fatalf("normal fixture should pass, got %+v", pass)
	}

	abnormal := strings.NewReplacer(
		"AP_PASS_MAX_DAYS=90", "AP_PASS_MAX_DAYS=99999",
		"AP_USERADD_INACTIVE=30", "AP_USERADD_INACTIVE=-1",
		"AP_PAM_LOCK=yes", "AP_PAM_LOCK=no",
		"AP_TMOUT=600", "AP_TMOUT=UNSET",
	).Replace(standardAccountFixture())
	risk := standardSecurityFinding(id, abnormal)
	standardSecurityAssertFields(t, risk, id)
	if risk.Status != CheckChecked || risk.Severity != SeverityMedium {
		t.Fatalf("abnormal policy should be checked medium, got %+v", risk)
	}

	missingThreshold := strings.NewReplacer(
		"AP_FAILLOCK_CONF_DENY=5", "AP_FAILLOCK_CONF_DENY=UNSET",
	).Replace(standardAccountFixture())
	thresholdFinding := standardSecurityFinding(id, missingThreshold)
	if thresholdFinding.Status != CheckIncomplete || thresholdFinding.Severity != SeverityInfo {
		t.Fatalf("unknown lockout threshold should be incomplete/info, got %+v", thresholdFinding)
	}

	unreadable := strings.Replace(standardAccountFixture(), "AP_LOGIN_DEFS_STATE=OK", "AP_LOGIN_DEFS_STATE=UNREADABLE", 1)
	unreadableFinding := standardSecurityFinding(id, unreadable)
	if unreadableFinding.Status != CheckIncomplete || unreadableFinding.Severity != SeverityInfo {
		t.Fatalf("unreadable login.defs should be incomplete/info, got %+v", unreadableFinding)
	}

	truncated := strings.NewReplacer(
		"AP_PASS_MAX_DAYS=90", "AP_PASS_MAX_DAYS=99999",
		"AP_PAM_STATE=OK", "AP_PAM_STATE=UNREADABLE",
		"AP_DONE=1", "",
	).Replace(standardAccountFixture())
	partial := standardSecurityFinding(id, truncated)
	if partial.Status != CheckIncomplete || partial.Severity != SeverityMedium {
		t.Fatalf("partial risk should be retained as medium/incomplete, got %+v", partial)
	}

	secretOutput := standardAccountFixture() + "\n" +
		"AP_PASS_MAX_DAYS=alice:$6$ACCOUNT_HASH_SECRET\n" +
		"USER=alice PASSWORD=ACCOUNT_SECRET password hash $6$ACCOUNT_HASH_SECRET\n" +
		"AP_TMOUT=600;SECRET\n" +
		"AP_TMOUT_STATE=SECRET_STATE\n"
	secretFinding := standardSecurityFinding(id, secretOutput)
	standardSecurityAssertFields(t, secretFinding, id)
	if secretFinding.Status != CheckIncomplete {
		t.Fatalf("unrecognized state should be incomplete, got %+v", secretFinding)
	}
	standardSecurityAssertNoLeak(t, secretFinding, "alice", "ACCOUNT_HASH_SECRET", "ACCOUNT_SECRET", "$6$", "SECRET_STATE")
}

func TestStandardMandatoryAccessFinding(t *testing.T) {
	id := stdCheckMandatoryAccess
	cases := []struct {
		name         string
		output       string
		wantStatus   string
		wantSeverity string
	}{
		{
			name:         "rocky_selinux_enforcing",
			output:       "MA_SELINUX_STATE=ENFORCING\nMA_APPARMOR_STATE=NOT_INSTALLED\nMA_DONE=1\n",
			wantStatus:   CheckChecked,
			wantSeverity: SeverityPass,
		},
		{
			name:         "ubuntu_apparmor_enforcing",
			output:       "MA_SELINUX_STATE=NOT_INSTALLED\nMA_APPARMOR_STATE=ENFORCING\nMA_DONE=1\n",
			wantStatus:   CheckChecked,
			wantSeverity: SeverityPass,
		},
		{
			name:         "selinux_permissive",
			output:       "MA_SELINUX_STATE=PERMISSIVE\nMA_APPARMOR_STATE=NOT_INSTALLED\nMA_DONE=1\n",
			wantStatus:   CheckChecked,
			wantSeverity: SeverityMedium,
		},
		{
			name:         "both_disabled",
			output:       "MA_SELINUX_STATE=DISABLED\nMA_APPARMOR_STATE=COMPLAIN\nMA_DONE=1\n",
			wantStatus:   CheckChecked,
			wantSeverity: SeverityMedium,
		},
		{
			name:         "missing_done",
			output:       "MA_SELINUX_STATE=ENFORCING\nMA_APPARMOR_STATE=NOT_INSTALLED\n",
			wantStatus:   CheckIncomplete,
			wantSeverity: SeverityInfo,
		},
		{
			name:         "unknown_states",
			output:       "MA_SELINUX_STATE=UNKNOWN\nMA_APPARMOR_STATE=ENABLED_UNCONFIRMED\nMA_DONE=1\n",
			wantStatus:   CheckIncomplete,
			wantSeverity: SeverityInfo,
		},
		{
			name:         "partial_risk",
			output:       "MA_SELINUX_STATE=PERMISSIVE\nMA_APPARMOR_STATE=UNKNOWN\nMA_DONE=1\n",
			wantStatus:   CheckIncomplete,
			wantSeverity: SeverityMedium,
		},
		{
			name:         "no_profiles",
			output:       "MA_SELINUX_STATE=NOT_INSTALLED\nMA_APPARMOR_STATE=ENABLED_NO_PROFILES\nMA_DONE=1\n",
			wantStatus:   CheckIncomplete,
			wantSeverity: SeverityMedium,
		},
		{
			name:         "unknown_blocks_enforcing_pass",
			output:       "MA_SELINUX_STATE=ENFORCING\nMA_APPARMOR_STATE=UNKNOWN\nMA_DONE=1\n",
			wantStatus:   CheckIncomplete,
			wantSeverity: SeverityInfo,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := standardSecurityFinding(id, tc.output)
			standardSecurityAssertFields(t, f, id)
			if f.Status != tc.wantStatus || f.Severity != tc.wantSeverity {
				t.Fatalf("got status=%q severity=%q, want status=%q severity=%q (%+v)", f.Status, f.Severity, tc.wantStatus, tc.wantSeverity, f)
			}
		})
	}
	secretOutput := "MA_SELINUX_STATE=SECRET_ENFORCING\nMA_APPARMOR_STATE=alice SECRET_TOKEN\nMA_DONE=1\n"
	secretFinding := standardSecurityFinding(id, secretOutput)
	standardSecurityAssertFields(t, secretFinding, id)
	if secretFinding.Status != CheckIncomplete {
		t.Fatalf("unrecognized state should be incomplete, got %+v", secretFinding)
	}
	standardSecurityAssertNoLeak(t, secretFinding, "SECRET_ENFORCING", "alice", "SECRET_TOKEN")
}

func standardAuditFixture() string {
	return strings.Join([]string{
		"AL_AUDIT_CONF_STATE=OK",
		"AL_AUDIT_MAX_LOG_FILE_ACTION=ROTATE",
		"AL_AUDIT_SPACE_LEFT_ACTION=SYSLOG",
		"AL_AUDIT_RULES_STATE=NONEMPTY",
		"AL_JOURNAL_CONF_STATE=OK",
		"AL_JOURNAL_STORAGE=PERSISTENT",
		"AL_JOURNAL_DIR=PRESENT",
		"AL_LOGROTATE_CONF_STATE=OK",
		"AL_LOGROTATE_D_STATE=OK",
		"AL_LOGROTATE_D_FILES=3",
		"AL_DONE=1",
	}, "\n")
}

func TestStandardAuditLoggingFinding(t *testing.T) {
	id := stdCheckAuditLogging
	pass := standardSecurityFinding(id, standardAuditFixture())
	standardSecurityAssertFields(t, pass, id)
	if pass.Status != CheckChecked || pass.Severity != SeverityPass {
		t.Fatalf("normal fixture should pass, got %+v", pass)
	}

	abnormal := strings.NewReplacer(
		"AL_AUDIT_MAX_LOG_FILE_ACTION=ROTATE", "AL_AUDIT_MAX_LOG_FILE_ACTION=IGNORE",
		"AL_AUDIT_RULES_STATE=NONEMPTY", "AL_AUDIT_RULES_STATE=EMPTY",
		"AL_JOURNAL_STORAGE=PERSISTENT", "AL_JOURNAL_STORAGE=VOLATILE",
		"AL_LOGROTATE_CONF_STATE=OK", "AL_LOGROTATE_CONF_STATE=ABSENT",
		"AL_LOGROTATE_D_FILES=3", "AL_LOGROTATE_D_FILES=0",
	).Replace(standardAuditFixture())
	risk := standardSecurityFinding(id, abnormal)
	standardSecurityAssertFields(t, risk, id)
	if risk.Status != CheckChecked || risk.Severity != SeverityMedium {
		t.Fatalf("abnormal audit config should be checked medium, got %+v", risk)
	}

	autoAbsent := strings.NewReplacer(
		"AL_JOURNAL_STORAGE=PERSISTENT", "AL_JOURNAL_STORAGE=AUTO",
		"AL_JOURNAL_DIR=PRESENT", "AL_JOURNAL_DIR=ABSENT",
	).Replace(standardAuditFixture())
	autoFinding := standardSecurityFinding(id, autoAbsent)
	if autoFinding.Status != CheckChecked || autoFinding.Severity != SeverityMedium {
		t.Fatalf("auto storage without journal dir should be medium risk, got %+v", autoFinding)
	}

	unreadable := strings.Replace(standardAuditFixture(), "AL_AUDIT_CONF_STATE=OK", "AL_AUDIT_CONF_STATE=UNREADABLE", 1)
	unreadableFinding := standardSecurityFinding(id, unreadable)
	if unreadableFinding.Status != CheckIncomplete || unreadableFinding.Severity != SeverityInfo {
		t.Fatalf("unreadable audit config should be incomplete/info, got %+v", unreadableFinding)
	}

	truncated := strings.NewReplacer(
		"AL_AUDIT_MAX_LOG_FILE_ACTION=ROTATE", "AL_AUDIT_MAX_LOG_FILE_ACTION=IGNORE",
		"AL_LOGROTATE_D_STATE=OK", "AL_LOGROTATE_D_STATE=UNREADABLE",
		"AL_DONE=1", "",
	).Replace(standardAuditFixture())
	partial := standardSecurityFinding(id, truncated)
	if partial.Status != CheckIncomplete || partial.Severity != SeverityMedium {
		t.Fatalf("partial audit risk should remain medium/incomplete, got %+v", partial)
	}

	invalid := strings.Replace(standardAuditFixture(), "AL_JOURNAL_STORAGE=PERSISTENT", "AL_JOURNAL_STORAGE=INVALID", 1)
	invalidFinding := standardSecurityFinding(id, invalid)
	if invalidFinding.Status != CheckIncomplete || invalidFinding.Severity != SeverityInfo {
		t.Fatalf("invalid storage should be incomplete/info, got %+v", invalidFinding)
	}

	secretOutput := standardAuditFixture() + "\n" +
		"/var/log/syslog: alice LOG_SECRET password LOG_PASSWORD\n" +
		"AL_AUDIT_MAX_LOG_FILE_ACTION=ROTATE LOG_RAW_SECRET\n" +
		"AL_JOURNAL_STORAGE=SECRET_STORAGE\n"
	secretFinding := standardSecurityFinding(id, secretOutput)
	standardSecurityAssertFields(t, secretFinding, id)
	if secretFinding.Status != CheckIncomplete {
		t.Fatalf("unrecognized storage token should be incomplete, got %+v", secretFinding)
	}
	standardSecurityAssertNoLeak(t, secretFinding, "alice", "LOG_SECRET", "LOG_PASSWORD", "LOG_RAW_SECRET", "SECRET_STORAGE")
}

func TestStandardSecurityFindingTruncatesEvidence(t *testing.T) {
	output := standardFPFixture() + "\n" + strings.Repeat("FP_UNKNOWN=abcdefghij\n", 200)
	for _, id := range standardSecurityTestIDs() {
		f := standardSecurityFinding(id, output)
		standardSecurityAssertFields(t, f, id)
		if len([]rune(f.Evidence)) > maxEvidenceRunes {
			t.Fatalf("%s evidence length = %d, want <= %d", id, len([]rune(f.Evidence)), maxEvidenceRunes)
		}
	}
}

func TestStandardSecurityConflictingEvidence(t *testing.T) {
	for id, output := range map[string]string{
		stdCheckMandatoryAccess: "MA_SELINUX_STATE=DISABLED\nMA_SELINUX_STATE=ENFORCING\nMA_APPARMOR_STATE=NOT_INSTALLED\nMA_DONE=1\n",
		stdCheckFilePermissions: standardFPFixture() + "\nFP_DONE=1\n",
		stdCheckAuditLogging:    standardAuditFixture() + "\nAL_DONE=1\n",
	} {
		f := standardSecurityFinding(id, output)
		if f.Status != CheckIncomplete || f.Severity == SeverityPass {
			t.Errorf("%s: %+v", id, f)
		}
	}
}
