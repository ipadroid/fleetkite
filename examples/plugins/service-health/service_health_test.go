package servicehealth_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type hostFixture struct {
	states map[string]extension.ServiceStatus
	calls  []string
	err    error
}

func (*hostFixture) Facts(context.Context) (extension.HostFacts, error) {
	panic("service health must not collect facts")
}

func (*hostFixture) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	panic("service health must not modify files")
}

func (h *hostFixture) ServiceStatus(_ context.Context, unit string) (extension.ServiceStatus, error) {
	h.calls = append(h.calls, unit)
	if h.err != nil {
		return extension.ServiceStatus{}, h.err
	}
	if state, ok := h.states[unit]; ok {
		return state, nil
	}
	return extension.ServiceStatus{Unit: unit, LoadState: "not-found"}, nil
}

func run(t *testing.T, host *hostFixture, checkMode bool, args map[string]any) (extension.Output, error) {
	t.Helper()
	bundle, err := extension.Read(extension.Directory("."))
	if err != nil {
		t.Fatal(err)
	}
	if err := bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	selected := extension.Selected{Bundle: bundle, Approval: extension.Approval{Grants: []string{extension.ServiceStatusPermission}}}
	return (extension.Goja{}).Execute(t.Context(), selected, extension.Invocation{Args: args, Check: checkMode}, host)
}

func check(unit string, options ...string) map[string]any {
	row := map[string]any{"unit": unit}
	for i := 0; i < len(options); i += 2 {
		row[options[i]] = options[i+1]
	}
	return row
}

func TestServiceHealthReportsDistinctStates(t *testing.T) {
	host := &hostFixture{states: map[string]extension.ServiceStatus{
		"web.service":    {Unit: "web-real.service", Exists: true, LoadState: "loaded", ActiveState: "active", SubState: "running", UnitFileState: "disabled"},
		"worker.service": {Unit: "worker.service", Exists: true, LoadState: "loaded", ActiveState: "inactive", UnitFileState: "enabled"},
		"queue.service":  {Unit: "queue.service", Exists: true, LoadState: "loaded", ActiveState: "failed", UnitFileState: "enabled"},
	}}
	args := map[string]any{"checks": []any{
		check("web.service", "unit_file_state", "enabled"),
		check("worker.service"),
		check("queue.service"),
		check("db.service"),
		check("optional.service", "presence", "optional"),
		check("legacy.service", "presence", "absent"),
	}}

	live, err := run(t, host, false, args)
	if err != nil {
		t.Fatal(err)
	}
	if live.Data["healthy"] != false {
		t.Fatalf("misconfigured services marked healthy: %#v", live)
	}
	wantCounts := map[string]any{"total": float64(6), "passed": float64(1), "mismatched": float64(4), "skipped": float64(1)}
	if !reflect.DeepEqual(live.Data["counts"], wantCounts) {
		t.Fatalf("wrong totals: %#v", live.Data["counts"])
	}
	items := live.Data["services"].([]any)
	for i, want := range []struct {
		outcome string
		actual  string
	}{{"mismatched", "disabled"}, {"mismatched", "inactive"}, {"mismatched", "failed"}, {"mismatched", "missing"}, {"skipped", ""}, {"passed", ""}} {
		item := items[i].(map[string]any)
		if item["outcome"] != want.outcome {
			t.Fatalf("check %d outcome = %v, want %v", i, item["outcome"], want.outcome)
		}
		if want.actual != "" {
			violations := item["violations"].([]any)
			if len(violations) != 1 || violations[0].(map[string]any)["actual"] != want.actual {
				t.Fatalf("check %d: wrong violations: %#v", i, violations)
			}
		}
	}
	if items[0].(map[string]any)["canonical_unit"] != "web-real.service" {
		t.Fatal("the canonical service name was lost")
	}
	preview, err := run(t, host, true, args)
	if err != nil || !reflect.DeepEqual(live, preview) {
		t.Fatalf("preview differs from apply: %#v, error %v", preview, err)
	}
	wantOrder := []string{"web.service", "worker.service", "queue.service", "db.service", "optional.service", "legacy.service"}
	if !reflect.DeepEqual(host.calls, append(append([]string{}, wantOrder...), wantOrder...)) {
		t.Fatalf("unexpected calls: %v", host.calls)
	}
}

func TestServiceHealthRejectsInvalidOrDuplicateConfiguration(t *testing.T) {
	cases := []struct {
		name   string
		checks []any
	}{
		{"empty", []any{}},
		{"unsafe or malformed unit name", []any{check("*.service")}},
		{"unknown state", []any{check("present.service", "active_state", "running")}},
		{"conflicting absent policy", []any{check("absent.service", "presence", "absent", "active_state", "inactive")}},
		{"duplicate unit", []any{check("app.service"), check("app.service", "presence", "optional")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &hostFixture{}
			_, err := run(t, host, false, map[string]any{"checks": tc.checks})
			if err == nil || len(host.calls) != 0 {
				t.Fatalf("invalid construction queried %+v, error %v", host.calls, err)
			}
		})
	}
}

func TestServiceHealthCanFailAndPropagatesBackendErrors(t *testing.T) {
	host := &hostFixture{states: map[string]extension.ServiceStatus{
		"legacy.service": {Unit: "legacy.service", Exists: true, LoadState: "loaded", ActiveState: "inactive"},
	}}
	args := map[string]any{
		"checks":      []any{check("legacy.service", "presence", "absent"), check("missing.service")},
		"on_mismatch": "fail",
	}
	_, err := run(t, host, true, args)
	var script *extension.ScriptError
	if !errors.As(err, &script) || !strings.Contains(err.Error(), "legacy.service") || !strings.Contains(err.Error(), "missing.service") {
		t.Fatalf("did not report detailed mismatch as a task failure: %v", err)
	}

	host.err = errors.New("SSH status query failed")
	_, err = run(t, host, false, map[string]any{"checks": []any{check("missing.service", "presence", "optional")}})
	if !errors.Is(err, host.err) {
		t.Fatalf("host API error was treated as optional missing service: %v", err)
	}
}
