package auditruntime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

const planHeader = `plays:
- hosts: all
  gather_facts: false
  tasks:
`
const resourceTask = `  - name: Health
    type: audit_check
    args: {check: system_health, disk_medium_percent: 80}
    audit: {id: resources}
`
const serviceTask = `  - name: Service
    type: fleetkite/service-status
    args: {unit: nginx.service}
    audit: {id: nginx, severity: medium, pass_when: "result.exists && result.activeState == 'active'"}
`

type planHost struct {
	statusHost
	sample    auditplan.HealthSample
	healthErr error
	reads     int
}

func (h *planHost) SystemHealth(ctx context.Context) (auditplan.HealthSample, error) {
	h.reads++
	return h.sample, h.healthErr
}

func TestPrepareWholePlanBeforeDial(t *testing.T) {
	store, lock, _ := testPlugin(t, "service-status", "")
	for name, source := range map[string]string{
		"unknown builtin option":  strings.Replace(resourceTask, "disk_medium_percent", "secret", 1),
		"bad bounds":              strings.Replace(resourceTask, "80", "99", 1),
		"bad guest args":          resourceTask + strings.Replace(serviceTask, "nginx.service", "[]", 1),
		"wrong binding":           resourceTask + strings.Replace(serviceTask, "result.exists", "host.secret", 1),
		"bad predicate":           resourceTask + strings.Replace(serviceTask, "==", "=", 1),
		"duplicate id":            resourceTask + strings.Replace(serviceTask, "id: nginx", "id: resources", 1),
		"template":                strings.Replace(resourceTask, "type: audit_check", "type: audit_check\n    when: \"{{ secret }}\"", 1),
		"unknown variable":        strings.Replace(resourceTask, "type: audit_check", "type: audit_check\n    when: \"result.secret\"", 1),
		"oversize recommendation": strings.Replace(serviceTask, "severity:", "recommendation: "+strings.Repeat("x", 1025)+", severity:", 1),
		"control":                 strings.Replace(serviceTask, "severity:", "recommendation: \"secret\\nline\", severity:", 1),
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Prepare(planHeader+source, store, lock)
			if p != nil || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("invalid plan accepted or secret exposed: %v", err)
			}
		})
	}
}

func TestPreparedSnapshotWithExampleAndScopedTargets(t *testing.T) {
	store, lock, bundle := testPlugin(t, "service-status", "")
	source := planHeader + strings.Replace(serviceTask, "type: fleetkite", "when: \"host.id == 1 && host.user == 'ops'\"\n    type: fleetkite", 1) + resourceTask
	p, err := Prepare(source, store, lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke(bundle); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(source, store, lock); err == nil {
		t.Fatal("new run retained revoked approval")
	}
	for _, id := range []int64{1, 2} {
		target := Target{ID: id, User: "ops", IP: "192.0.2.1"}
		h := &planHost{sample: auditplan.HealthSample{DiskOK: true, DiskPercent: 84, MemoryOK: true, LoadOK: true, Processors: 2}}
		h.err = errors.New("secret")
		opened := 0
		r, err := p.Run(t.Context(), target, func(context.Context) (Host, error) { opened++; return h, nil })
		if err != nil || len(r) != 2 || opened != 1 || h.reads != 1 || r[1].ID != "resources" || r[1].Status != "checked" || r[1].Verdict.Severity != "medium" {
			t.Fatalf("results %+v, err %v", r, err)
		}
		if id == 1 && (r[0].Status != "incomplete" || len(h.units) != 1) {
			t.Fatalf("query error lost: %+v", r)
		}
		if id == 2 && (r[0].Status != "disabled" || len(h.units) != 0) {
			t.Fatalf("cross-host results: %+v", r)
		}
	}
}

func TestSkippedAndInterruptedPlans(t *testing.T) {
	for _, tc := range []struct{ extra, status string }{
		{"when: \"host.port == 2222\"", "disabled"},
		{"when: \"host.missing\"", "incomplete"},
		{"when: \"host.name\"", "incomplete"},
		{"", "disabled"},
	} {
		task := strings.Replace(resourceTask, "    type:", "    "+tc.extra+"\n    type:", 1)
		if tc.extra == "" {
			task = strings.Replace(task, "id: resources", "id: resources, enabled: false", 1)
		}
		p, err := Prepare(planHeader+task, "", extension.ProjectLock{})
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Run(t.Context(), Target{Port: 22}, func(context.Context) (Host, error) { t.Fatal("inapplicable check opened host"); return nil, nil })
		if err != nil || len(r) != 1 || r[0].Status != tc.status {
			t.Fatalf("%+v, %v", r, err)
		}
	}
	p, err := Prepare(planHeader+resourceTask+strings.Replace(resourceTask, "id: resources", "id: next", 1), "", extension.ProjectLock{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err := p.Run(ctx, Target{}, func(context.Context) (Host, error) { t.Fatal("canceled run dialed host"); return nil, nil })
	if err != nil || len(r) != 2 || r[0].Status != "incomplete" || r[1].Status != "incomplete" {
		t.Fatalf("%+v %v", r, err)
	}
	h := &planHost{sample: auditplan.HealthSample{DiskOK: true, DiskPercent: 97}, healthErr: errors.New("secret")}
	r, err = p.Run(t.Context(), Target{}, func(context.Context) (Host, error) { return h, nil })
	if err != nil || len(r) != 2 || r[0].Status != "incomplete" || r[0].Verdict.Severity != "high" || strings.Contains(r[0].Verdict.Summary, "secret") {
		t.Fatalf("confirmed risk lost: %+v %v", r, err)
	}
}
