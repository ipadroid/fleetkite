package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

// TestOrbStackSecurityAuditReadOnly 在本机 OrbStack Linux 虚拟机（Ubuntu 24.04 与 Rocky Linux 10）上
// 端到端验证 快速与标准方案、8 项固定只读安全体检、首次指纹核验、不可达主机容错与零远端写入。
// 仅在显式设置 FLEETKITE_ORBSTACK_TEST=1 时执行。
func TestOrbStackSecurityAuditReadOnly(t *testing.T) {
	if os.Getenv("FLEETKITE_ORBSTACK_TEST") != "1" {
		t.Skip("set FLEETKITE_ORBSTACK_TEST=1 to run OrbStack VM security audit integration checks")
	}
	user := os.Getenv("USER")
	if user == "" {
		user = "ipadroid"
	}
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := ""
	for _, candidate := range []string{"id_ed25519", "id_rsa", "id_ecdsa"} {
		p := filepath.Join(realHome, ".ssh", candidate)
		if _, statErr := os.Stat(p); statErr == nil {
			keyPath = p
			break
		}
	}
	if keyPath == "" {
		t.Skip("no local SSH private key found for OrbStack test")
	}

	isolatedHome := t.TempDir()
	t.Setenv("HOME", isolatedHome)
	t.Setenv("USERPROFILE", isolatedHome)

	app, cleanup := setupTestApp(t)
	defer cleanup()

	nobleID, err := app.CreateHost(&sdk.Host{
		Name: "fleetkite-test-noble", IP: "fleetkite-test-noble.orb.local", Port: 22,
		AuthMode: "host", User: user, KeyPath: keyPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	rockyID, err := app.CreateHost(&sdk.Host{
		Name: "fleetkite-test-rocky", IP: "fleetkite-test-rocky.orb.local", Port: 22,
		AuthMode: "host", User: user, KeyPath: keyPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	checks, err := app.CheckReadOnlyInspectionHostKeys([]int64{nobleID, rockyID})
	if err != nil {
		t.Fatalf("CheckReadOnlyInspectionHostKeys failed: %v", err)
	}
	if len(checks) != 2 || checks[0].Status != "unknown" || checks[1].Status != "unknown" {
		t.Fatalf("expected unknown host keys on clean known_hosts, got %+v", checks)
	}
	if err := app.TrustReadOnlyInspectionHostKeys([]sdk.AssetHostKeyTrustInput{
		{HostID: checks[0].HostID, Fingerprint: checks[0].Fingerprint},
		{HostID: checks[1].HostID, Fingerprint: checks[1].Fingerprint},
	}); err != nil {
		t.Fatalf("TrustReadOnlyInspectionHostKeys failed: %v", err)
	}

	for _, kind := range []string{"quick", "standard"} {
		source, err := app.NewAuditBaseline(false, kind)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := app.SaveAuditPlan(sdk.AuditPlanDocument{}, source, nil)
		if err != nil {
			t.Fatal(err)
		}
		count := 8
		if kind == "standard" {
			count = 16
		}
		for _, host := range []int64{nobleID, rockyID} {
			start := time.Now()
			result, err := app.RunAuditPlanTrial(*plan, host)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Hosts) != 1 {
				t.Fatalf("%s returned %d hosts", kind, len(result.Hosts))
			}
			hr := result.Hosts[0]
			if hr.ScoreVersion != "baseline-v1" || hr.ScoreUnavailable != (hr.CompletedChecks < count) {
				t.Fatalf("%s incorrect score availability or version", kind)
			}
			seen := map[string]bool{}
			if hr.Status != securityaudit.HostStatusScanned || len(hr.Findings) != count || hr.ApplicableChecks != count || hr.CompletedChecks == 0 {
				t.Fatalf("%s %s status=%s completed=%d", kind, hr.Name, hr.Status, hr.CompletedChecks)
			}
			t.Logf("%s %s %d/%d in %v", kind, hr.Name, hr.CompletedChecks, count, time.Since(start))
			for _, f := range hr.Findings {
				if f.CheckID == "" || seen[f.CheckID] || f.Dimension == "" || (f.Status != securityaudit.CheckChecked && f.Status != securityaudit.CheckIncomplete) {
					t.Fatalf("invalid %s finding %q with status %s", kind, f.CheckID, f.Status)
				}
				seen[f.CheckID] = true
				t.Logf("%s %s %s", f.CheckID, f.Status, f.Severity)
			}
		}
		if kind == "quick" {
			release, err := app.PublishAuditPlan(*plan)
			if err != nil {
				t.Fatal(err)
			}
			if err = app.DeleteAuditPlan(*plan); err != nil {
				t.Fatal(err)
			}
			report, err := app.RunSecurityAuditRelease("hosts", nil, []int64{nobleID, rockyID}, release.ID)
			if err != nil || report.ReleaseDigest != release.Digest || report.ScannedHosts != 2 || report.TotalHosts != 2 || report.Comparison != nil {
				t.Fatal("multi-host release run", err)
			}
			for _, h := range report.Hosts {
				if h.ApplicableChecks != 8 || len(h.Findings) != 8 {
					t.Fatal("wrong snapshot", h.HostID)
				}
			}
		}
	}
	// Select only fixed system metadata on the two test VMs. No user key
	// file, container engine, application data or backup directory is read.
	production, err := app.SaveAuditPlan(sdk.AuditPlanDocument{}, `plays:
- name: Production scope integration
  hosts: all
  gather_facts: false
  tasks:
  - name: Journal service
    type: audit_check
    args: {check: critical_services, target: systemd-journald.service, expected: active}
    audit: {id: service, enabled: true}
  - name: Kernel
    type: audit_check
    args: {check: kernel_policy, target: kernel.randomize_va_space, expected: "2"}
    audit: {id: kernel, enabled: true}
  - name: Startup reference
    type: audit_check
    args: {check: startup_drift}
    audit: {id: startup, enabled: true}
  - name: Journal errors
    type: audit_check
    args: {check: log_anomalies, target: systemd-journald.service, limit: 15}
    audit: {id: errors, enabled: true}
  - name: Disabled
    type: audit_check
    args: {check: backup_freshness}
    audit: {id: disabled, enabled: false}
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []int64{nobleID, rockyID} {
		report, err := app.RunAuditPlanTrial(*production, host)
		if err != nil {
			t.Fatal(err)
		}
		h := report.Hosts[0]
		if len(h.Findings) != 5 || h.ApplicableChecks != 4 || !h.ScoreUnavailable {
			t.Fatal("unexpected production coverage", h.ApplicableChecks)
		}
		for _, f := range h.Findings {
			t.Log("production", h.Name, f.CheckID, f.Status, f.Severity)
			switch f.ID {
			case "service", "kernel":
				if f.Status != securityaudit.CheckChecked {
					t.Error(f.ID, f.Summary)
				}
			case "startup":
				if f.Status != securityaudit.CheckIncomplete || !strings.Contains(f.Evidence, "SHA256") {
					t.Error("missing baseline", f.Summary)
				}
			case "disabled":
				if f.Status != securityaudit.CheckDisabled {
					t.Error("unexpected backup read")
				}
			case "errors":
				if f.Status != securityaudit.CheckIncomplete && f.Status != securityaudit.CheckChecked {
					t.Error("unexpected log result")
				}
			default:
				t.Fatal("unknown production finding")
			}
		}
	}

	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPortStr, _ := net.SplitHostPort(closedLn.Addr().String())
	deadPort, _ := strconv.Atoi(deadPortStr)
	_ = closedLn.Close()
	deadID, err := app.CreateHost(&sdk.Host{
		Name: "unreachable-node", IP: "127.0.0.1", Port: deadPort,
		AuthMode: "host", User: user, KeyPath: keyPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	report, err := app.RunSecurityAudit([]int64{nobleID, rockyID, deadID})
	if err != nil {
		t.Fatalf("RunSecurityAudit failed: %v", err)
	}
	if report.TotalHosts != 3 || report.ScannedHosts != 2 || report.UnreachableHosts != 1 || report.Status != securityaudit.ReportStatusPartial {
		t.Fatalf("unexpected OrbStack security audit summary: %+v", report)
	}
	for _, hr := range report.Hosts {
		if hr.HostID == deadID {
			if hr.Status != securityaudit.HostStatusUnreachable {
				t.Fatalf("expected dead host unreachable, got %+v", hr)
			}
			continue
		}
		if hr.Status != securityaudit.HostStatusScanned || len(hr.Findings) != 8 {
			t.Fatalf("expected 8 findings on scanned VM %s, got status=%s findings=%d err=%q", hr.Name, hr.Status, len(hr.Findings), hr.Error)
		}
		t.Logf("OrbStack VM %s (%s): score=%d grade=%s high=%d med=%d low=%d info=%d pass=%d",
			hr.Name, hr.OS, hr.Score, hr.Grade, hr.HighCount, hr.MediumCount, hr.LowCount, hr.InfoCount, hr.PassCount)
	}
}
