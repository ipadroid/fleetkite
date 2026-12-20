package securityaudit_test

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

type auditSectionFixture struct {
	id   string
	body string
}

func healthyAuditSections() []auditSectionFixture {
	return []auditSectionFixture{
		{id: "meta", body: "HOSTNAME=contract-node\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\nNPROC=4"},
		{id: "ssh_config", body: "PermitRootLogin prohibit-password\nPasswordAuthentication no\nPermitEmptyPasswords no\nPort 22\nAUTHORIZED_KEYS_USER=2\nAUTHORIZED_KEYS_ROOT=1"},
		{id: "ssh_bruteforce", body: "SOURCE=journalctl\nTOTAL_FAILED=0"},
		{id: "exposed_ports", body: "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\ntcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:((" + "\"sshd\"" + ",pid=900,fd=3))\ntcp LISTEN 0 511 127.0.0.1:6379 0.0.0.0:* users:((" + "\"redis-server\"" + ",pid=910,fd=6))"},
		{id: "firewall_fail2ban", body: "UFW_OUT=Status: active;\nFIREWALLD_OUT=NOT_INSTALLED\nSVC_ufw=active\nSVC_firewalld=inactive\nSVC_nftables=inactive\nSVC_fail2ban=active\nFAIL2BAN_PROC=running"},
		{id: "privileged_accounts", body: "UID0=root,\nSUDO_CHECK_BEGIN\nsudo: a password is required\nSUDO_CHECK_END"},
		{id: "persistence_check", body: "0 3 * * * root /usr/local/bin/rotate-logs.sh\n---TOP_PROCS---\n  PID %CPU COMMAND\n  100  3.2 sshd"},
		{id: "system_health", body: "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 ext4 40960000 12000000 28960000 30% /\ntmpfs tmpfs 1024000 950000 74000 93% /run\n---MEM---\n               total        used        free      shared  buff/cache   available\nMem:            4096        1200        1500          10        1396        2800\n---LOAD---\n0.25 0.20 0.18 1/200 1234"},
		{id: "pending_updates", body: "SOURCE=apt\nTOTAL=0\nSECURITY=0"},
	}
}

func buildAuditOutput(withEnd bool, overrides map[string]string) string {
	var b strings.Builder
	for _, section := range healthyAuditSections() {
		body := section.body
		if override, ok := overrides[section.id]; ok {
			body = override
		}
		b.WriteString("===FK_AUDIT:" + section.id + "===\n")
		if body != "" {
			b.WriteString(body)
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	if withEnd {
		b.WriteString("===FK_AUDIT:end===\n")
	}
	return b.String()
}

func contractFinding(t *testing.T, report securityaudit.HostReport, id string) securityaudit.Finding {
	t.Helper()
	for _, finding := range report.Findings {
		if finding.ID == id {
			return finding
		}
	}
	t.Fatalf("finding %q missing from report; findings=%+v", id, report.Findings)
	return securityaudit.Finding{}
}

func contractMeta() securityaudit.HostMeta {
	return securityaudit.HostMeta{HostID: 42, Name: "contract-host", IP: "192.0.2.42", Port: 22, User: "ops"}
}

func TestAuditEvidenceContract(t *testing.T) {
	t.Run("meta_and_end_only_has_zero_completed_checks_and_no_score", func(t *testing.T) {
		raw := "===FK_AUDIT:meta===\nHOSTNAME=meta-only\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\nNPROC=4\n===FK_AUDIT:end===\n"
		report := securityaudit.ParseHostOutput(contractMeta(), raw)

		if report.CompletedChecks != 0 {
			t.Errorf("CompletedChecks = %d, want 0", report.CompletedChecks)
		}
		if report.ApplicableChecks != 8 {
			t.Errorf("ApplicableChecks = %d, want 8", report.ApplicableChecks)
		}
		if !report.ScoreUnavailable {
			t.Error("ScoreUnavailable = false, want true")
		}
		if report.PassCount != 0 {
			t.Errorf("PassCount = %d, want 0", report.PassCount)
		}
		if len(report.Findings) != len(securityaudit.BuiltinCheckIDs()) {
			t.Errorf("len(Findings) = %d, want %d", len(report.Findings), len(securityaudit.BuiltinCheckIDs()))
		}
		for _, id := range securityaudit.BuiltinCheckIDs() {
			finding := contractFinding(t, report, id)
			if finding.Status != securityaudit.CheckIncomplete {
				t.Errorf("%s Status = %q, want %q", id, finding.Status, securityaudit.CheckIncomplete)
			}
			if finding.Severity == securityaudit.SeverityPass {
				t.Errorf("%s Severity = %q, want not %q", id, finding.Severity, securityaudit.SeverityPass)
			}
		}
	})

	t.Run("partial_builtin_ss_and_netstat_wildcard_tcp_3306_are_high", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{
				name: "ss",
				raw: "===FK_AUDIT:meta===\nHOSTNAME=partial-ss\nNPROC=2\n" +
					"===FK_AUDIT:exposed_ports===\n" +
					"Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\n" +
					"tcp LISTEN 0 128 0.0.0.0:3306 0.0.0.0:* users:((" + "\"mysqld\"" + ",pid=3306,fd=21))\n",
			},
			{
				name: "netstat",
				raw: "===FK_AUDIT:meta===\nHOSTNAME=partial-netstat\nNPROC=2\n" +
					"===FK_AUDIT:exposed_ports===\n" +
					"Active Internet connections (only servers)\n" +
					"Proto Recv-Q Send-Q Local Address           Foreign Address         State\n" +
					"tcp        0      0 0.0.0.0:3306            0.0.0.0:*               LISTEN\n",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				report := securityaudit.ParseHostOutput(contractMeta(), tc.raw)
				if len(report.Findings) != 1 {
					t.Fatalf("len(Findings) = %d, want 1 for partial built-in output; findings=%+v", len(report.Findings), report.Findings)
				}
				finding := contractFinding(t, report, securityaudit.FindingExposedPorts)
				if finding.Severity != securityaudit.SeverityHigh {
					t.Errorf("exposed_ports Severity = %q, want %q; finding=%+v", finding.Severity, securityaudit.SeverityHigh, finding)
				}
				if finding.Status != securityaudit.CheckChecked {
					t.Errorf("exposed_ports Status = %q, want %q", finding.Status, securityaudit.CheckChecked)
				}
			})
		}
	})

	t.Run("insufficient_or_unknown_evidence_is_incomplete_and_never_passes", func(t *testing.T) {
		cases := []struct {
			name     string
			section  string
			override string
		}{
			{
				name:    "system_health_headings_only",
				section: securityaudit.FindingSystemHealth,
				override: "---DF---\n" +
					"Filesystem Type 1024-blocks Used Available Capacity Mounted on\n" +
					"---MEM---\n" +
					"               total        used        free      shared  buff/cache   available\n" +
					"---LOAD---\n",
			},
			{
				name:     "pending_updates_unknown_update_notifier_payload",
				section:  securityaudit.FindingPendingUpdates,
				override: "SOURCE=update-notifier\nunrecognized updates cache payload\n",
			},
			{
				name:    "firewall_fail2ban_all_status_unknown",
				section: securityaudit.FindingFirewallFail2ban,
				override: "UFW_OUT=Status: unknown;\n" +
					"FIREWALLD_OUT=unknown\n" +
					"SVC_ufw=unknown\n" +
					"SVC_firewalld=unknown\n" +
					"SVC_nftables=unknown\n" +
					"SVC_fail2ban=unknown\n" +
					"FAIL2BAN_PROC=unknown\n",
			},
			{
				name:     "persistence_check_empty_section",
				section:  securityaudit.FindingPersistenceCheck,
				override: "",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				raw := buildAuditOutput(true, map[string]string{tc.section: tc.override})
				report := securityaudit.ParseHostOutput(contractMeta(), raw)
				finding := contractFinding(t, report, tc.section)

				if finding.Status != securityaudit.CheckIncomplete {
					t.Errorf("%s Status = %q, want %q; finding=%+v", tc.section, finding.Status, securityaudit.CheckIncomplete, finding)
				}
				if finding.Severity == securityaudit.SeverityPass {
					t.Errorf("%s Severity = %q, want not %q; finding=%+v", tc.section, finding.Severity, securityaudit.SeverityPass, finding)
				}
				if finding.Severity != securityaudit.SeverityInfo && finding.Severity != "" {
					t.Errorf("%s Severity = %q, want info/none for an incomplete check (no fabricated risk); finding=%+v", tc.section, finding.Severity, finding)
				}
				if report.CompletedChecks != 7 {
					t.Errorf("CompletedChecks = %d, want 7", report.CompletedChecks)
				}
				if report.ApplicableChecks != 8 {
					t.Errorf("ApplicableChecks = %d, want 8", report.ApplicableChecks)
				}
				if !report.ScoreUnavailable {
					t.Error("ScoreUnavailable = false, want true when an applicable check is incomplete")
				}
			})
		}
	})

	t.Run("disabled_checks_are_marked_and_excluded_from_applicable_checks", func(t *testing.T) {
		policy := securityaudit.DefaultAuditPolicy()
		policy.DisabledChecks = []string{securityaudit.FindingSSHBruteforce, securityaudit.FindingPendingUpdates}
		raw := buildAuditOutput(true, nil)
		report := securityaudit.ParseHostOutputWithPolicy(contractMeta(), raw, policy)

		for _, id := range policy.DisabledChecks {
			finding := contractFinding(t, report, id)
			if finding.Status != securityaudit.CheckDisabled {
				t.Errorf("%s Status = %q, want %q", id, finding.Status, securityaudit.CheckDisabled)
			}
		}
		if report.ApplicableChecks != 6 {
			t.Errorf("ApplicableChecks = %d, want 6 (8 built-ins minus 2 disabled)", report.ApplicableChecks)
		}
		if report.CompletedChecks != 6 {
			t.Errorf("CompletedChecks = %d, want 6", report.CompletedChecks)
		}
		if report.ScoreUnavailable {
			t.Error("ScoreUnavailable = true, want false when all applicable checks are completed")
		}
		if len(report.Findings) != 8 {
			t.Errorf("len(Findings) = %d, want 8 including disabled findings", len(report.Findings))
		}
	})

	t.Run("legacy_partial_custom_evidence_item_is_preserved", func(t *testing.T) {
		raw := "===FK_AUDIT:meta===\nHOSTNAME=legacy-custom\nNPROC=2\n" +
			"===FK_AUDIT:ssh_config===\n" +
			"PasswordAuthentication no\nAUTHORIZED_KEYS_USER=1\n" +
			"===FK_AUDIT_CUSTOM:tls_expiry|HIGH|SSL 证书临期检查===\n" +
			"SUMMARY: 证书将在 3 天内过期。\n" +
			"RECOMMENDATION: 立即执行 certbot renew 续期证书。\n" +
			"notAfter=2026-12-01\n"

		report := securityaudit.ParseHostOutput(contractMeta(), raw)
		if len(report.Findings) != 2 {
			t.Fatalf("len(Findings) = %d, want 2 for partial legacy playbook; findings=%+v", len(report.Findings), report.Findings)
		}
		custom := contractFinding(t, report, "tls_expiry")
		if custom.Category != securityaudit.CategoryCustom {
			t.Errorf("custom Category = %q, want %q", custom.Category, securityaudit.CategoryCustom)
		}
		if custom.Severity != securityaudit.SeverityHigh {
			t.Errorf("custom Severity = %q, want %q", custom.Severity, securityaudit.SeverityHigh)
		}
		if !strings.Contains(custom.Evidence, "notAfter=2026-12-01") {
			t.Errorf("custom Evidence = %q, want to retain notAfter=2026-12-01", custom.Evidence)
		}
		if !strings.Contains(custom.Recommendation, "certbot renew") {
			t.Errorf("custom Recommendation = %q, want to retain certbot renew guidance", custom.Recommendation)
		}
		if custom.Status == securityaudit.CheckIncomplete || custom.Status == securityaudit.CheckDisabled {
			t.Errorf("custom Status = %q, want preserved evidence item to remain checked/legacy", custom.Status)
		}
		sshConfig := contractFinding(t, report, securityaudit.FindingSSHConfig)
		if sshConfig.Status == securityaudit.CheckIncomplete || sshConfig.Status == securityaudit.CheckDisabled {
			t.Errorf("ssh_config Status = %q, want present built-in section to remain checked/legacy", sshConfig.Status)
		}
	})
}

func TestBaselineEvidenceParity(t *testing.T) {
	report := securityaudit.ParseBuiltinHostOutput(contractMeta(), buildAuditOutput(true, nil), securityaudit.DefaultAuditPolicy(), false)
	for _, s := range healthyAuditSections() {
		if s.id == "meta" {
			continue
		}
		expected := contractFinding(t, report, s.id)
		if s.id == "system_health" {
			opts, _ := auditplan.ParseHealthOptions(map[string]any{"check": s.id})
			v, err := auditplan.MeasureHealth(s.body, 4).Verdict(opts, func(s string) string { return s })
			if err != nil || v.Severity != expected.Severity {
				t.Errorf("health %v %v", v, err)
			}
			continue
		}
		body := s.body
		if s.id == "pending_updates" {
			body = "CACHE=recent\n" + body
		}
		got := securityaudit.PlanFinding(auditplan.BuiltinOptions{Check: s.id}, body)
		if got.Severity != expected.Severity || got.Status != expected.Status || got.RemediationTemplate != expected.RemediationTemplate {
			t.Errorf("baseline %s = %v; legacy %v", s.id, got, expected)
		}
	}
}
