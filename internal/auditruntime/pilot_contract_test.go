package auditruntime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

// pilotContractHost is an in-process read-only host with per-asset responses.
// No real host, SSH connection, or network access is involved.
type pilotContractHost struct {
	mu          sync.Mutex
	units       []string
	healthReads int
	states      map[string]extension.ServiceStatus
	health      auditplan.HealthSample
}

func (h *pilotContractHost) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, errors.New("unexpected facts read")
}

func (h *pilotContractHost) ServiceStatus(_ context.Context, unit string) (extension.ServiceStatus, error) {
	h.mu.Lock()
	h.units = append(h.units, unit)
	h.mu.Unlock()
	status, ok := h.states[unit]
	if !ok {
		return extension.ServiceStatus{}, fmt.Errorf("unexpected service query %q", unit)
	}
	return status, nil
}

func (h *pilotContractHost) SystemHealth(context.Context) (auditplan.HealthSample, error) {
	h.mu.Lock()
	h.healthReads++
	h.mu.Unlock()
	return h.health, nil
}

func (h *pilotContractHost) snapshot() ([]string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.units...), h.healthReads
}

func TestPilotConcurrentPreparedSnapshotAfterRevocation(t *testing.T) {
	store, lock, bundle := testPlugin(t, "service-status", "")
	source := planHeader + `  - name: Disabled service
    type: fleetkite/service-status
    args: {unit: disabled.service}
    audit: {id: disabled_svc, enabled: false, severity: high, pass_when: "result.exists && result.activeState == 'active'"}
  - name: Nginx
    type: fleetkite/service-status
    args: {unit: nginx.service}
    audit: {id: web, severity: medium, pass_when: "result.exists && result.activeState == 'active'"}
  - name: Worker
    type: fleetkite/service-status
    args: {unit: worker.service}
    audit: {id: worker, severity: high, pass_when: "result.exists && result.activeState == 'active'"}
  - name: Edge
    when: "host.ip == '192.0.2.10' && host.id == 1"
    type: fleetkite/service-status
    args: {unit: edge.service}
    audit: {id: edge, severity: low, pass_when: "result.exists && result.activeState == 'active'"}
  - name: Health
    type: audit_check
    args: {check: system_health, disk_medium_percent: 80}
    audit: {id: health}
`
	prepared, err := Prepare(source, store, lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke(bundle); err != nil {
		t.Fatal(err)
	}
	if rejected, err := Prepare(source, store, lock); rejected != nil || err == nil {
		t.Fatalf("revoked approval accepted by new preflight: %v", err)
	}

	active := extension.ServiceStatus{Exists: true, LoadState: "loaded", ActiveState: "active"}
	inactive := extension.ServiceStatus{Exists: true, LoadState: "loaded", ActiveState: "inactive"}
	hosts := map[int64]*pilotContractHost{
		1: {
			states: map[string]extension.ServiceStatus{"nginx.service": active, "worker.service": inactive, "edge.service": active},
			health: auditplan.HealthSample{DiskOK: true, DiskPercent: 84, MemoryOK: true, MemoryPercent: 40, LoadOK: true, Load: 0.2, Processors: 2},
		},
		2: {
			states: map[string]extension.ServiceStatus{"nginx.service": inactive, "worker.service": active},
			health: auditplan.HealthSample{DiskOK: true, DiskPercent: 40, MemoryOK: true, MemoryPercent: 30, LoadOK: true, Load: 0.1, Processors: 2},
		},
	}
	targets := []Target{
		{ID: 1, Name: "alpha", IP: "192.0.2.10", Port: 22, User: "ops"},
		{ID: 2, Name: "beta", IP: "192.0.2.10", Port: 22, User: "ops"},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	opened := make(chan int64, len(targets))
	release := make(chan struct{})
	results := make([][]Result, len(targets))
	errs := make([]error, len(targets))
	opens := make([]int, len(targets))
	var wg sync.WaitGroup
	for i := range targets {
		i := i
		target := targets[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = prepared.Run(ctx, target, func(ctx context.Context) (Host, error) {
				opens[i]++
				select {
				case opened <- target.ID:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				select {
				case <-release:
					return hosts[target.ID], nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
		}()
	}
	for range targets {
		select {
		case <-opened:
		case <-ctx.Done():
			close(release)
			wg.Wait()
			t.Fatal("assets did not open their hosts concurrently")
		}
	}
	close(release)
	wg.Wait()

	type want struct{ id, title, status, severity, summary string }
	expected := [][]want{
		{
			{id: "disabled_svc", title: "Disabled service", status: "disabled", summary: "方案已停用此项"},
			{id: "web", title: "Nginx", status: "checked", severity: "pass"},
			{id: "worker", title: "Worker", status: "checked", severity: "high"},
			{id: "edge", title: "Edge", status: "checked", severity: "pass"},
			{id: "health", title: "Health", status: "checked", severity: "medium"},
		},
		{
			{id: "disabled_svc", title: "Disabled service", status: "disabled", summary: "方案已停用此项"},
			{id: "web", title: "Nginx", status: "checked", severity: "medium"},
			{id: "worker", title: "Worker", status: "checked", severity: "pass"},
			{id: "edge", title: "Edge", status: "disabled", summary: "执行条件不满足"},
			{id: "health", title: "Health", status: "checked", severity: "pass"},
		},
	}
	units := [][]string{
		{"nginx.service", "worker.service", "edge.service"},
		{"nginx.service", "worker.service"},
	}
	for i, target := range targets {
		if errs[i] != nil || opens[i] != 1 {
			t.Fatalf("target %d: run error %v, opened %d times", target.ID, errs[i], opens[i])
		}
		if len(results[i]) != len(expected[i]) {
			t.Fatalf("target %d: got %d results, want one per check: %+v", target.ID, len(results[i]), results[i])
		}
		seen := map[string]int{}
		for j, w := range expected[i] {
			got := results[i][j]
			seen[got.ID]++
			if got.ID != w.id || got.Title != w.title || got.Status != w.status {
				t.Fatalf("target %d result %d: got %+v, want %+v", target.ID, j, got, w)
			}
			if w.severity != "" && got.Verdict.Severity != w.severity {
				t.Fatalf("target %d check %s: severity %q, want %q", target.ID, w.id, got.Verdict.Severity, w.severity)
			}
			if w.summary != "" && got.Verdict.Summary != w.summary {
				t.Fatalf("target %d check %s: summary %q, want %q", target.ID, w.id, got.Verdict.Summary, w.summary)
			}
		}
		if len(seen) != len(expected[i]) {
			t.Fatalf("target %d: check IDs not counted exactly once: %v", target.ID, seen)
		}
		for id, count := range seen {
			if count != 1 {
				t.Fatalf("target %d check %s counted %d times", target.ID, id, count)
			}
		}
		gotUnits, healthReads := hosts[target.ID].snapshot()
		if !slices.Equal(gotUnits, units[i]) {
			t.Fatalf("target %d queried units %v, want %v", target.ID, gotUnits, units[i])
		}
		if healthReads != 1 {
			t.Fatalf("target %d health reads %d, want 1", target.ID, healthReads)
		}
	}
}
