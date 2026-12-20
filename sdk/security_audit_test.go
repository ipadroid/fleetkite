package sdk

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestRunSecurityAuditEndToEndWithMockSSHAndPartialFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	client, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	sampleOutput := `===FK_AUDIT:meta===
HOSTNAME=stub-node
PRETTY_NAME="Ubuntu 24.04 LTS"
NPROC=2
===FK_AUDIT:ssh_config===
PermitRootLogin yes
PasswordAuthentication yes
AUTHORIZED_KEYS_USER=1
AUTHORIZED_KEYS_ROOT=0
===FK_AUDIT:ssh_bruteforce===
SOURCE=journalctl
TOTAL_FAILED=25
Failed password for root from 203.0.113.9 port 2222 ssh2
===FK_AUDIT:exposed_ports===
tcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=1,fd=3))
===FK_AUDIT:firewall_fail2ban===
SVC_ufw=inactive
SVC_fail2ban=inactive
FAIL2BAN_PROC=stopped
===FK_AUDIT:privileged_accounts===
UID0=root,
===FK_AUDIT:persistence_check===
---TOP_PROCS---
  PID %CPU COMMAND
  1 1.0 systemd
===FK_AUDIT:system_health===
---DF---
Filesystem Type 1024-blocks Used Available Capacity Mounted on
/dev/sda1 ext4 1000 300 700 30% /
---MEM---
Mem:            2048        500        1000           0         548        1548
---LOAD---
0.10 0.10 0.10
===FK_AUDIT:pending_updates===
SOURCE=apt
TOTAL=2
SECURITY=1
===FK_AUDIT:end===
`

	srv := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		if !strings.Contains(cmd, "===FK_AUDIT:meta===") {
			return "", 1
		}
		if !strings.Contains(cmd, "===FK_AUDIT:pending_updates===") {
			return "===FK_AUDIT:meta===\nHOSTNAME=stub-node\n===FK_AUDIT:end===\n", 0
		}
		return sampleOutput, 0
	})

	// 写入 known_hosts，验证 strict_host_key_check: true 正常工作。
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	knownLine := knownhosts.Line([]string{net.JoinHostPort(srv.ip, strconv.Itoa(srv.port))}, srv.publicKey)
	if err := os.WriteFile(filepath.Join(sshDir, "known_hosts"), []byte(knownLine+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	okHostID, err := client.CreateHost(&Host{
		Name: "Mock Ubuntu", IP: srv.ip, Port: srv.port, User: "ops", Password: "inspect-secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}

	deadLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPortStr, _ := net.SplitHostPort(deadLn.Addr().String())
	deadPort, _ := strconv.Atoi(deadPortStr)
	_ = deadLn.Close()
	deadHostID, err := client.CreateHost(&Host{
		Name: "Dead Node", IP: "127.0.0.1", Port: deadPort, User: "ops", Password: "inspect-secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var progressEvents []securityaudit.Progress
	report, err := client.RunSecurityAudit(
		context.Background(),
		[]int64{okHostID, deadHostID},
		SecurityAuditOptions{TriggerSource: "manual", TargetSummary: "测试 2 台"},
		func(p securityaudit.Progress) {
			mu.Lock()
			progressEvents = append(progressEvents, p)
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("RunSecurityAudit failed: %v", err)
	}
	if report.ID <= 0 || report.Status != securityaudit.ReportStatusPartial {
		t.Fatalf("expected persisted partial report, got id=%d status=%s", report.ID, report.Status)
	}
	if report.ScannedHosts != 1 || report.UnreachableHosts != 1 || report.HighCount == 0 {
		t.Fatalf("unexpected report counts: %+v", report)
	}
	if len(progressEvents) != 2 {
		t.Fatalf("expected 2 progress callbacks, got %d", len(progressEvents))
	}

	// 验证落库查询与 HTML 渲染。
	stored, err := client.Store().GetSecurityAuditReport(report.ID)
	if err != nil || len(stored.Hosts) != 2 {
		t.Fatalf("GetSecurityAuditReport failed: %+v err=%v", stored, err)
	}
	htmlBytes, err := securityaudit.RenderHTMLReport(*stored)
	if err != nil || !strings.Contains(string(htmlBytes), "Mock Ubuntu") {
		t.Fatalf("RenderHTMLReport failed: err=%v", err)
	}

	policy := securityaudit.AuditPolicy{DisabledChecks: []string{securityaudit.FindingPendingUpdates}}
	empty, err := client.RunSecurityAudit(context.Background(), []int64{okHostID}, SecurityAuditOptions{Policy: &policy}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !empty.ScoreUnavailable || empty.ScoredHosts != 0 || empty.Status != securityaudit.ReportStatusFailed || empty.Hosts[0].ApplicableChecks != 7 || empty.Hosts[0].CompletedChecks != 0 {
		t.Fatalf("empty scan returned a conclusion: %+v", empty)
	}
	restored, err := client.Store().GetSecurityAuditReport(empty.ID)
	if err != nil || !restored.ScoreUnavailable || !restored.Hosts[0].ScoreUnavailable {
		t.Fatalf("missing score flags: %+v err=%v", restored, err)
	}
	history, err := client.Store().ListSecurityAuditReports(2, 0)
	if err != nil || len(history) != 2 || history[0].ID != empty.ID || !history[0].ScoreUnavailable || history[0].ScoredHosts != 0 {
		t.Fatalf("unexpected history %+v err=%v", history, err)
	}
	attempts := srv.authAttempts.Load()
	policy.DisabledChecks = securityaudit.BuiltinCheckIDs()
	if _, err := client.RunSecurityAudit(context.Background(), []int64{okHostID}, SecurityAuditOptions{Policy: &policy}, nil); err == nil || attempts != srv.authAttempts.Load() {
		t.Fatal("disabled plan should stop before connecting")
	}
}
