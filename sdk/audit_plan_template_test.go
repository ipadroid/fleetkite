package sdk

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

const (
	auditPlanTemplateZhTitle = "系统健康体检"
	auditPlanTemplateZhTask  = "系统资源"
	auditPlanTemplateEnTitle = "System health audit"
	auditPlanTemplateEnTask  = "System resources"
)

type auditPlanTemplateHost struct {
	sample auditplan.HealthSample
}

func (h auditPlanTemplateHost) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, errors.New("unexpected facts read")
}

func (h auditPlanTemplateHost) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, errors.New("unexpected service read")
}

func (h auditPlanTemplateHost) SystemHealth(context.Context) (auditplan.HealthSample, error) {
	return h.sample, nil
}

func parsePreparedAuditPlanTemplate(t *testing.T, policy securityaudit.AuditPolicy, english bool) (string, auditplan.Plan, *auditruntime.Prepared) {
	t.Helper()
	source, err := auditPlanTemplate(policy, english)
	if err != nil {
		t.Fatalf("auditPlanTemplate(english=%v): %v", english, err)
	}
	plan, err := auditplan.Parse(source)
	if err != nil {
		t.Fatalf("auditplan.Parse rejected template (english=%v): %v\n%s", english, err, source)
	}
	prepared, err := auditruntime.Prepare(source, extension.Store(t.TempDir()), extension.ProjectLock{})
	if err != nil {
		t.Fatalf("auditruntime.Prepare rejected template (english=%v): %v\n%s", english, err, source)
	}
	return source, plan, prepared
}

func assertAuditPlanTemplateShape(t *testing.T, source string, plan auditplan.Plan, english bool, want auditplan.HealthOptions, enabled bool) {
	t.Helper()
	wantTitle, wantTask := auditPlanTemplateZhTitle, auditPlanTemplateZhTask
	if english {
		wantTitle, wantTask = auditPlanTemplateEnTitle, auditPlanTemplateEnTask
	}
	if plan.Name != wantTitle {
		t.Fatalf("unexpected plan title: got %q, want %q", plan.Name, wantTitle)
	}
	if len(plan.Tasks) != 1 {
		t.Fatalf("template must contain exactly one task, got %d", len(plan.Tasks))
	}
	task := plan.Tasks[0]
	if task.Name != wantTask || task.Type != "audit_check" || task.When != "" || task.RunIf != nil || task.PassIf != nil {
		t.Fatalf("unexpected task fields: %+v", task)
	}
	if task.Audit.ID != "host_health" || task.Audit.Enabled != enabled || task.Audit.PassWhen != "" || task.Audit.Severity != "" || task.Audit.Recommendation != "" {
		t.Fatalf("unexpected audit metadata: %+v", task.Audit)
	}
	wantArgs := map[string]any{
		"check":               "system_health",
		"disk_medium_percent": want.DiskMediumPercent,
		"disk_high_percent":   want.DiskHighPercent,
		"mem_medium_percent":  want.MemMediumPercent,
		"mem_high_percent":    want.MemHighPercent,
	}
	if !reflect.DeepEqual(task.Args, wantArgs) {
		t.Fatalf("unexpected task args: got %#v, want %#v", task.Args, wantArgs)
	}
	opts, err := auditplan.ParseHealthOptions(task.Args)
	if err != nil || opts != want {
		t.Fatalf("unexpected health options: got %+v, err %v, want %+v", opts, err, want)
	}

	wantEnabled := "enabled: false"
	if enabled {
		wantEnabled = "enabled: true"
	}
	for _, fragment := range []string{
		"plays:",
		"name: " + wantTitle,
		"hosts: all",
		"gather_facts: false",
		"type: audit_check",
		"check: system_health",
		"id: host_health",
		wantEnabled,
	} {
		if !strings.Contains(source, fragment) {
			t.Fatalf("template missing %q:\n%s", fragment, source)
		}
	}
	if strings.Count(source, "plays:") != 1 || strings.Count(source, "hosts:") != 1 || strings.Count(source, "type:") != 1 {
		t.Fatalf("template must stay a single play with one task:\n%s", source)
	}
	for _, forbidden := range []string{
		"fleetkite/", "shell", "command", "password", "secret", "token",
		"ssh_config", "ssh_bruteforce", "exposed_ports", "firewall_fail2ban",
		"privileged_accounts", "persistence_check", "pending_updates",
		"allowed_ports", "high_cpu", "exposed_ports_medium_count",
	} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("template must not contain %q:\n%s", forbidden, source)
		}
	}
}

func TestAuditPlanTemplateDefaultsBilingual(t *testing.T) {
	want := auditplan.HealthOptions{
		DiskMediumPercent: 80,
		DiskHighPercent:   90,
		MemMediumPercent:  85,
		MemHighPercent:    95,
	}
	cases := []struct {
		name    string
		policy  securityaudit.AuditPolicy
		english bool
	}{
		{"zh-default-policy", securityaudit.DefaultAuditPolicy(), false},
		{"en-default-policy", securityaudit.DefaultAuditPolicy(), true},
		{"zh-zero-policy", securityaudit.AuditPolicy{}, false},
		{"en-zero-policy", securityaudit.AuditPolicy{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, plan, _ := parsePreparedAuditPlanTemplate(t, tc.policy, tc.english)
			assertAuditPlanTemplateShape(t, source, plan, tc.english, want, true)
			if tc.english && strings.Contains(source, "系统") {
				t.Fatalf("english template contains Chinese text:\n%s", source)
			}
			if !tc.english && strings.Contains(source, auditPlanTemplateEnTitle) {
				t.Fatalf("chinese template contains English title:\n%s", source)
			}
		})
	}
}

func TestAuditPlanTemplateDisabled(t *testing.T) {
	policy := securityaudit.DefaultAuditPolicy()
	policy.DisabledChecks = []string{securityaudit.FindingSystemHealth}
	want := auditplan.HealthOptions{
		DiskMediumPercent: 80,
		DiskHighPercent:   90,
		MemMediumPercent:  85,
		MemHighPercent:    95,
	}
	target := auditruntime.Target{ID: 7, Name: "web-1", IP: "192.0.2.10", Port: 22, User: "ops"}
	for _, english := range []bool{false, true} {
		t.Run(fmt.Sprintf("english=%v", english), func(t *testing.T) {
			source, plan, prepared := parsePreparedAuditPlanTemplate(t, policy, english)
			assertAuditPlanTemplateShape(t, source, plan, english, want, false)
			results, err := prepared.Run(context.Background(), target, func(context.Context) (auditruntime.Host, error) {
				t.Fatal("disabled check must not open the host")
				return nil, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(results) != 1 || results[0].ID != "host_health" || results[0].Status != "disabled" {
				t.Fatalf("unexpected disabled result: %+v", results)
			}
		})
	}
}

func TestAuditPlanTemplateCustomPolicy(t *testing.T) {
	policy := securityaudit.AuditPolicy{
		DisabledChecks:          []string{"ssh_config"},
		AllowedPorts:            []int{22, 443},
		SSHBruteforceHigh:       500,
		SSHBruteforceMedium:     50,
		DiskHighPercent:         88,
		DiskMediumPercent:       72,
		MemHighPercent:          77,
		MemMediumPercent:        66,
		HighCPUPercent:          91,
		ExposedPortsMediumCount: 3,
	}
	want := auditplan.HealthOptions{
		DiskMediumPercent: 72,
		DiskHighPercent:   88,
		MemMediumPercent:  66,
		MemHighPercent:    77,
	}
	for _, english := range []bool{false, true} {
		t.Run(fmt.Sprintf("english=%v", english), func(t *testing.T) {
			source, plan, _ := parsePreparedAuditPlanTemplate(t, policy, english)
			assertAuditPlanTemplateShape(t, source, plan, english, want, true)
			for _, unwanted := range []string{"443", "500", "50", "91"} {
				if strings.Contains(source, unwanted) {
					t.Fatalf("template copied unrelated policy value %q:\n%s", unwanted, source)
				}
			}
		})
	}
}

func TestAuditPlanTemplateInvalidPolicy(t *testing.T) {
	cases := map[string]securityaudit.AuditPolicy{
		"disk-high-not-above-medium": {DiskMediumPercent: 80, DiskHighPercent: 70},
		"mem-high-not-above-medium":  {MemMediumPercent: 85, MemHighPercent: 85},
		"disk-threshold-too-high":    {DiskMediumPercent: 101},
		"unknown-disabled-check":     {DisabledChecks: []string{"not_a_check"}},
		"invalid-allowed-port":       {AllowedPorts: []int{70000}},
	}
	for name, policy := range cases {
		for _, english := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/english=%v", name, english), func(t *testing.T) {
				source, err := auditPlanTemplate(policy, english)
				if err == nil {
					t.Fatalf("invalid policy accepted:\n%s", source)
				}
				if source != "" {
					t.Fatalf("invalid policy returned partial template:\n%s", source)
				}
			})
		}
	}
}

func TestAuditPlanTemplateDisk84Percent(t *testing.T) {
	const raw = "---DF---\n/dev/vda ext4 100 84 16 84% /\n---MEM---\nMem: 1000 300 700\n---LOAD---\n0.15\n"
	sample := auditplan.MeasureHealth(raw, 4)
	if !sample.Complete() || sample.DiskPercent != 84 {
		t.Fatalf("unexpected sample: %+v", sample)
	}
	target := auditruntime.Target{ID: 11, Name: "web-1", IP: "192.0.2.11", Port: 22, User: "ops"}
	cases := []struct {
		name         string
		policy       securityaudit.AuditPolicy
		wantSeverity string
	}{
		{"default-medium", securityaudit.DefaultAuditPolicy(), "medium"},
		{"custom-high", securityaudit.AuditPolicy{DiskMediumPercent: 70, DiskHighPercent: 80}, "high"},
		{"custom-pass", securityaudit.AuditPolicy{DiskMediumPercent: 85, DiskHighPercent: 95}, "pass"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, english := range []bool{false, true} {
				_, _, prepared := parsePreparedAuditPlanTemplate(t, tc.policy, english)
				results, err := prepared.Run(context.Background(), target, func(context.Context) (auditruntime.Host, error) {
					return auditPlanTemplateHost{sample: sample}, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(results) != 1 {
					t.Fatalf("unexpected result count: %d", len(results))
				}
				result := results[0]
				if result.ID != "host_health" || result.Status != "checked" {
					t.Fatalf("unexpected result identity or status: %+v", result)
				}
				if result.Verdict.Severity != tc.wantSeverity {
					t.Fatalf("84%% disk severity: got %q, want %q (%+v)", result.Verdict.Severity, tc.wantSeverity, result.Verdict)
				}
				if !strings.Contains(result.Verdict.Evidence, "84%") {
					t.Fatalf("verdict evidence lost disk reading: %+v", result.Verdict)
				}
			}
		})
	}
}
