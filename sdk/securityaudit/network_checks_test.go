package securityaudit

import (
	"strings"
	"testing"
)

func TestParseExposedPortsSSAndNetstatConsistent(t *testing.T) {
	policy := DefaultAuditPolicy()
	cases := []struct {
		name    string
		section string
		want    string
	}{
		{
			name: "ss ipv4 wildcard",
			section: "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\n" +
				"tcp LISTEN 0 128 0.0.0.0:3306 0.0.0.0:* users:((\"mysqld\",pid=101,fd=12))",
			want: "0.0.0.0:3306",
		},
		{
			name: "netstat ipv4 wildcard",
			section: "Proto Recv-Q Send-Q Local Address Foreign Address State\n" +
				"tcp 0 0 0.0.0.0:3306 0.0.0.0:* LISTEN 101/mysqld",
			want: "0.0.0.0:3306",
		},
		{
			name:    "ss ipv6 wildcard",
			section: "tcp LISTEN 0 128 [::]:3306 [::]:* users:((\"mysqld\",pid=102,fd=13))",
			want:    "[::]:3306",
		},
		{
			name:    "netstat ipv6 wildcard",
			section: "tcp6 0 0 :::3306 :::* LISTEN 102/mysqld",
			want:    ":::3306",
		},
	}
	var results []Finding
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseExposedPorts(tc.section, policy)
			if f.Severity != SeverityHigh {
				t.Fatalf("expected high risk for wildcard 3306, got %+v", f)
			}
			if f.Status != "" {
				t.Fatalf("checked finding should leave status for main flow, got %q", f.Status)
			}
			if f.RemediationTemplate != TemplateEnableFirewall {
				t.Fatalf("expected enable_firewall template, got %q", f.RemediationTemplate)
			}
			if !strings.Contains(f.Evidence, tc.want) {
				t.Fatalf("expected evidence to include %q, got %q", tc.want, f.Evidence)
			}
			if !strings.Contains(f.Summary, "全网卡监听") {
				t.Fatalf("summary should distinguish all-interface listening, got %q", f.Summary)
			}
			if !strings.Contains(f.Evidence, "公网可达性") {
				t.Fatalf("evidence should distinguish public reachability, got %q", f.Evidence)
			}
			results = append(results, f)
		})
	}
	if results[0].Severity != results[1].Severity || !strings.Contains(results[0].Summary, "mysql") && !strings.Contains(results[0].Summary, "MySQL") {
		t.Fatalf("ss and netstat samples should reach the same conclusion: ss=%+v netstat=%+v", results[0], results[1])
	}
	if results[0].Summary != results[1].Summary {
		t.Fatalf("ss and netstat sampling the same listener should produce the same summary: ss=%q netstat=%q", results[0].Summary, results[1].Summary)
	}
}

func TestParseExposedPortsWhitelistAndScope(t *testing.T) {
	policy := DefaultAuditPolicy()
	policy.AllowedPorts = []int{3306}

	for name, section := range map[string]string{
		"ss":      "tcp LISTEN 0 128 0.0.0.0:3306 0.0.0.0:* users:((\"mysqld\",pid=1,fd=2))",
		"netstat": "tcp 0 0 0.0.0.0:3306 0.0.0.0:* LISTEN 1/mysqld",
	} {
		t.Run("whitelist/"+name, func(t *testing.T) {
			f := parseExposedPorts(section, policy)
			if f.Severity != SeverityPass || f.Status != "" {
				t.Fatalf("whitelisted 3306 should pass as checked, got %+v", f)
			}
			if !strings.Contains(f.Evidence, "白名单放行") {
				t.Fatalf("expected whitelist marker in evidence, got %q", f.Evidence)
			}
			if f.RemediationTemplate != "" {
				t.Fatalf("passing finding should not carry remediation template, got %q", f.RemediationTemplate)
			}
		})
	}

	for name, section := range map[string]string{
		"ss loopback":      "tcp LISTEN 0 128 127.0.0.1:3306 0.0.0.0:*",
		"netstat loopback": "tcp 0 0 127.0.0.1:3306 0.0.0.0:* LISTEN",
		"ss header only":   "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port Process",
		"netstat header":   "Proto Recv-Q Send-Q Local Address Foreign Address State",
	} {
		t.Run(name, func(t *testing.T) {
			f := parseExposedPorts(section, DefaultAuditPolicy())
			if f.Severity != SeverityPass || f.Status != "" {
				t.Fatalf("valid output without all-interface listeners should pass as checked, got %+v", f)
			}
			if !strings.Contains(f.Evidence, "全网卡监听") {
				t.Fatalf("expected scope note in evidence, got %q", f.Evidence)
			}
		})
	}
}

func TestParseExposedPortsIncompleteAndInvalidOutput(t *testing.T) {
	for name, section := range map[string]string{
		"empty":                    "",
		"unavailable":              "UNAVAILABLE",
		"command failed":           "COMMAND_FAILED=ss",
		"source marker only":       "SOURCE=ss",
		"garbage":                  "unexpected output without socket columns",
		"unparseable local port":   "tcp LISTEN 0 128 0.0.0.0:notaport 0.0.0.0:* LISTEN",
		"netstat malformed fields": "tcp 0 0 bad-address 0.0.0.0:* LISTEN",
	} {
		t.Run(name, func(t *testing.T) {
			f := parseExposedPorts(section, DefaultAuditPolicy())
			if f.Status != CheckIncomplete {
				t.Fatalf("expected incomplete status, got %+v", f)
			}
			if f.Severity != SeverityInfo {
				t.Fatalf("expected info severity for missing/invalid output, got %+v", f)
			}
			if f.RemediationTemplate != "" {
				t.Fatalf("incomplete finding must not generate hardening, got %q", f.RemediationTemplate)
			}
		})
	}

	mixed := "tcp LISTEN 0 128 0.0.0.0:3306 0.0.0.0:* users:((\"mysqld\",pid=1,fd=2))\nbroken output line"
	f := parseExposedPorts(mixed, DefaultAuditPolicy())
	if f.Status != CheckIncomplete || f.Severity != SeverityHigh {
		t.Fatalf("confirmed independent risk should be preserved with incomplete status, got %+v", f)
	}
	if f.RemediationTemplate != "" {
		t.Fatalf("incomplete finding must not generate hardening, got %q", f.RemediationTemplate)
	}
}

func TestParseFirewallFail2banConfirmedStates(t *testing.T) {
	t.Run("both active pass", func(t *testing.T) {
		f := parseFirewallFail2ban("SVC_ufw=active\nSVC_fail2ban=active")
		if f.Severity != SeverityPass || f.Status != "" || f.RemediationTemplate != "" {
			t.Fatalf("expected checked pass, got %+v", f)
		}
	})

	t.Run("both confirmed disabled high", func(t *testing.T) {
		section := "UFW_OUT=NOT_INSTALLED\nFIREWALLD_OUT=not running;\nSVC_ufw=unknown\nSVC_firewalld=inactive\nSVC_nftables=inactive\nSVC_fail2ban=inactive\nFAIL2BAN_PROC=stopped"
		f := parseFirewallFail2ban(section)
		if f.Severity != SeverityHigh || f.Status != "" || f.RemediationTemplate != TemplateEnableFirewall {
			t.Fatalf("expected checked high with firewall template, got %+v", f)
		}
	})

	t.Run("firewall disabled fail2ban active medium", func(t *testing.T) {
		section := "UFW_OUT=Status: inactive;\nSVC_ufw=inactive\nSVC_firewalld=inactive\nSVC_nftables=inactive\nSVC_fail2ban=active\nFAIL2BAN_PROC=running"
		f := parseFirewallFail2ban(section)
		if f.Severity != SeverityMedium || f.Status != "" || f.RemediationTemplate != TemplateEnableFirewall {
			t.Fatalf("expected checked medium with firewall template, got %+v", f)
		}
	})

	t.Run("firewall active fail2ban disabled medium", func(t *testing.T) {
		f := parseFirewallFail2ban("SVC_ufw=active\nSVC_fail2ban=inactive\nFAIL2BAN_PROC=stopped")
		if f.Severity != SeverityMedium || f.Status != "" || f.RemediationTemplate != TemplateInstallFail2ban {
			t.Fatalf("expected checked medium with fail2ban template, got %+v", f)
		}
	})
}

func TestParseFirewallFail2banUnknownAndIncomplete(t *testing.T) {
	allUnknown := strings.Join([]string{
		"UFW_OUT=NOT_INSTALLED",
		"FIREWALLD_OUT=NOT_INSTALLED",
		"SVC_ufw=unknown",
		"SVC_firewalld=unknown",
		"SVC_nftables=unknown",
		"SVC_fail2ban=unknown",
		"FAIL2BAN_PROC=unknown",
	}, "\n")

	cases := []struct {
		name    string
		section string
		status  string
		sev     string
	}{
		{"all unknown", allUnknown, CheckIncomplete, SeverityInfo},
		{"empty", "", CheckIncomplete, SeverityInfo},
		{"unavailable", "UNAVAILABLE", CheckIncomplete, SeverityInfo},
		{"garbage", "not key value output", CheckIncomplete, SeverityInfo},
		{
			name:    "firewall active fail2ban unknown",
			section: "UFW_OUT=Status: active;\nSVC_ufw=active\nSVC_fail2ban=unknown\nFAIL2BAN_PROC=unknown",
			status:  CheckIncomplete, sev: SeverityInfo,
		},
		{
			name:    "firewall unknown fail2ban active",
			section: "SVC_fail2ban=active",
			status:  CheckIncomplete,
			sev:     SeverityInfo,
		},
		{
			name: "ufw permission error command failure",
			section: strings.Join([]string{
				"UFW_OUT=ERROR: You need to be root to run this script;",
				"UFW_RC=1",
				"SVC_ufw=unknown",
				"FIREWALLD_OUT=NOT_INSTALLED",
				"SVC_firewalld=unknown",
				"SVC_nftables=unknown",
				"SVC_fail2ban=unknown",
				"FAIL2BAN_PROC=unknown",
			}, "\n"),
			status: CheckIncomplete, sev: SeverityInfo,
		},
		{
			name:    "firewall confirmed disabled fail2ban unknown keeps independent risk",
			section: "UFW_OUT=NOT_INSTALLED\nFIREWALLD_OUT=not running;\nSVC_ufw=unknown\nSVC_firewalld=inactive\nSVC_nftables=inactive\nSVC_fail2ban=unknown\nFAIL2BAN_PROC=unknown",
			status:  CheckIncomplete,
			sev:     SeverityMedium,
		},
		{
			name:    "fail2ban confirmed stopped firewall unknown keeps independent risk",
			section: "SVC_ufw=unknown\nSVC_fail2ban=inactive\nFAIL2BAN_PROC=stopped",
			status:  CheckIncomplete,
			sev:     SeverityMedium,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseFirewallFail2ban(tc.section)
			if f.Status != tc.status {
				t.Fatalf("expected status %q, got %+v", tc.status, f)
			}
			if f.Severity != tc.sev {
				t.Fatalf("expected severity %q, got %+v", tc.sev, f)
			}
			if f.RemediationTemplate != "" {
				t.Fatalf("incomplete/unknown state must not generate hardening, got %q", f.RemediationTemplate)
			}
			if f.Status == CheckIncomplete && tc.sev == SeverityInfo && (f.Severity == SeverityHigh || f.Severity == SeverityPass) {
				t.Fatalf("unknown/invalid state must not be pass or high: %+v", f)
			}
		})
	}
}

func TestBuildCollectScriptNetworkChecksRemainReadOnlySh(t *testing.T) {
	script := BuildCollectScript()
	for _, marker := range []string{"SOURCE=ss", "SOURCE=netstat", "COMMAND_FAILED=", "UFW_RC=", "FIREWALLD_RC=", "FAIL2BAN_PROC=unknown"} {
		if !strings.Contains(script, marker) {
			t.Fatalf("collect script missing network marker %s", marker)
		}
	}
	for _, item := range builtinAuditSnippets {
		if item.id != FindingExposedPorts && item.id != FindingFirewallFail2ban {
			continue
		}
		if strings.Contains(item.script, "'") {
			t.Fatalf("network collection snippet %s must not contain single quotes for sh -c wrapping", item.id)
		}
		for _, forbidden := range []string{"nmap", "masscan", "socat", "/dev/tcp", "curl ", "wget ", "nc "} {
			if strings.Contains(item.script, forbidden) {
				t.Fatalf("network collection snippet %s must stay read-only without external probing: contains %q", item.id, forbidden)
			}
		}
	}
}
