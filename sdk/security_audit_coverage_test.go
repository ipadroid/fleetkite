package sdk

import (
	"strings"
	"testing"

	sa "github.com/ipadroid/fleetkite/sdk/securityaudit"
)

func TestSummarizeAuditCoverage(t *testing.T) {
	host := func(findings ...sa.Finding) sa.HostReport {
		h := sa.HostReport{Status: sa.HostStatusScanned}
		sa.FinalizeHostFindings(&h, findings)
		return h
	}
	pass := sa.Finding{Severity: sa.SeverityPass}
	risk := sa.Finding{Severity: sa.SeverityHigh}
	missing := sa.Finding{Status: sa.CheckIncomplete, Severity: sa.SeverityInfo}
	for _, tc := range []struct {
		name              string
		hosts             []sa.HostReport
		status            string
		scored, avg, high int
	}{
		{"no evidence", []sa.HostReport{host(missing)}, sa.ReportStatusFailed, 0, 0, 0},
		{"partial only", []sa.HostReport{host(missing, risk)}, sa.ReportStatusPartial, 0, 0, 1},
		{"mixed", []sa.HostReport{host(pass), host(missing, risk), {Status: sa.HostStatusUnreachable}}, sa.ReportStatusPartial, 1, 100, 1},
		{"zero counts", []sa.HostReport{host(risk, risk, risk, risk, risk), host(pass)}, sa.ReportStatusCompleted, 2, 50, 5},
		{"no applicable", []sa.HostReport{host(sa.Finding{Status: sa.CheckDisabled, Severity: sa.SeverityInfo})}, sa.ReportStatusCompleted, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sa.Report{TotalHosts: len(tc.hosts), Hosts: tc.hosts}
			summarizeAudit(&r)
			if r.Status != tc.status || r.ScoredHosts != tc.scored || r.ScoreUnavailable != (tc.scored == 0) || r.AverageScore != tc.avg || r.HighCount != tc.high {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestAuditBufferTracksTruncation(t *testing.T) {
	var b auditLimitedBuffer
	chunk := []byte(strings.Repeat("x", maxSecurityAuditOutputBytes))
	if n, err := b.Write(chunk); n != len(chunk) || err != nil || b.truncated {
		t.Fatalf("%d %v %v", n, err, b.truncated)
	}
	if n, err := b.Write([]byte("trailer")); n != 7 || err != nil || !b.truncated || len(b.String()) != len(chunk) {
		t.Fatalf("%d %v %v", n, err, b.truncated)
	}
}
