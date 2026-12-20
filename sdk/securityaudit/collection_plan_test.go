package securityaudit

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCollectPlanOnlyEnabledSnippets(t *testing.T) {
	for _, disabled := range builtinAuditSnippets {
		policy := AuditPolicy{DisabledChecks: []string{disabled.id}}
		script := BuildCollectScriptWithPolicy(policy)
		if strings.Contains(script, disabled.script) || strings.Contains(script, "===FK_AUDIT:"+disabled.id+"===") {
			t.Fatalf("disabled check %s is still collected", disabled.id)
		}
		if strings.Count(script, "===FK_AUDIT:") != len(builtinAuditSnippets)+1 {
			t.Fatalf("unexpected number of sections when disabling %s", disabled.id)
		}
	}
	// Parse both shell layers without executing the collection script.
	if shell, err := exec.LookPath("sh"); err == nil {
		script := BuildCollectScript()
		for _, src := range []string{script, strings.TrimSuffix(strings.TrimPrefix(script, "sh -c '"), "'")} {
			cmd := exec.Command(shell, "-n")
			cmd.Stdin = strings.NewReader(src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("shell syntax: %s: %v", out, err)
			}
		}
	}
}

func TestBuiltinCoverageRequiresCompletion(t *testing.T) {
	const sample = "===FK_AUDIT:meta===\nHOSTNAME=node\n===FK_AUDIT:exposed_ports===\ntcp LISTEN 0 128 0.0.0.0:3306 0.0.0.0:*\n"
	const end = "===FK_AUDIT:end===\n"
	policy := DefaultAuditPolicy()
	for _, id := range BuiltinCheckIDs() {
		if id != FindingExposedPorts {
			policy.DisabledChecks = append(policy.DisabledChecks, id)
		}
	}
	for _, tt := range []struct {
		name, raw        string
		failed, unscored bool
	}{
		{"complete", sample + end, false, false},
		{"missing trailer", sample, false, true},
		{"transport error", sample + end, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := ParseBuiltinHostOutput(HostMeta{}, tt.raw, policy, tt.failed)
			wantCompleted := 1
			if tt.unscored {
				wantCompleted = 0
			}
			if h.HighCount != 1 || h.ApplicableChecks != 1 || h.ScoreUnavailable != tt.unscored || h.CompletedChecks != wantCompleted {
				t.Fatalf("%+v", h)
			}
		})
	}
	full := ParseBuiltinHostOutput(HostMeta{}, sample, DefaultAuditPolicy(), false)
	partial := ParseHostOutput(HostMeta{}, sample)
	if !full.ScoreUnavailable || full.ApplicableChecks != 8 || partial.ScoreUnavailable || partial.ApplicableChecks != 1 || partial.Score != 80 {
		t.Fatalf("builtin %+v, playbook %+v", full, partial)
	}
	none := ParseBuiltinHostOutput(HostMeta{}, sample+end, AuditPolicy{DisabledChecks: BuiltinCheckIDs()}, false)
	if !none.ScoreUnavailable || none.ApplicableChecks != 0 || none.HighCount != 0 {
		t.Fatalf("%+v", none)
	}
}
