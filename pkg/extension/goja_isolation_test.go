package extension

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type isolationHost struct {
	osID     string
	subState string
	err      error
	facts    int
	services int
	lastUnit string
}

func (h *isolationHost) Facts(ctx context.Context) (HostFacts, error) {
	h.facts++
	if h.err != nil {
		return HostFacts{}, h.err
	}
	return HostFacts{OSID: h.osID}, ctx.Err()
}

func (h *isolationHost) ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error) {
	h.services++
	h.lastUnit = unit
	if h.err != nil {
		return ServiceStatus{}, h.err
	}
	return ServiceStatus{Unit: unit, Exists: true, LoadState: "loaded", SubState: h.subState}, ctx.Err()
}

func (*isolationHost) EnsureText(context.Context, TextRequest) (TextOutcome, error) {
	return TextOutcome{}, ErrUnsupported
}

func isolationFixture(tb testing.TB, script string, permissions ...string) Selected {
	tb.Helper()
	raw := "apiVersion: " + APIVersion +
		"\nkind: Plugin\nid: demo/isolation\nversion: 1.0.0\ntitle: Isolation\ndescription: Fixture\n" +
		"runtime: {type: goja, entry: index.js}\n" +
		"argsSchema: " + isolationArgsSchema + "\n" +
		"examples: [{name: Example, args: " + isolationExampleArgs + "}]\n" +
		"permissions: [" + strings.Join(permissions, ", ") + "]\n"
	bundle, err := verify(map[string][]byte{manifestName: []byte(raw), "index.js": []byte(script)})
	if err != nil {
		tb.Fatal(err)
	}
	return Selected{Bundle: bundle, Approval: Approval{Grants: append([]string(nil), permissions...)}}
}

const isolationExampleArgs = `{tag: demo, count: 1}`

const isolationArgsSchema = `{
  type: object,
  additionalProperties: false,
  required: [tag, count],
  properties: {
    tag: {type: string},
    count: {type: integer}
  }
}`

const isolationProbeScript = `
let closureCount = 0;
module.exports = (h, args) => {
  const clean = !("__fk_leak" in globalThis) &&
    !("__fk_obj_leak" in Object.prototype) &&
    !("__fk_arr_leak" in Array.prototype) && JSON.parse("true") === true;

  globalThis.__fk_leak = args.tag;
  Object.prototype.__fk_obj_leak = args.tag;
  Array.prototype.__fk_arr_leak = args.count;
  JSON.parse = () => ({poisoned: true});

  return {
    message: args.tag,
    data: {
      clean, closureCount: ++closureCount, count: args.count,
      modeCheck: h.mode.check, modeDiff: h.mode.diff,
      hostOS: h.facts ? h.facts.osId : "",
      hostSub: h.service ? h.service.status(args.tag + ".service").subState : ""
    }
  };
};`

func checkIsolatedInvocation(t *testing.T, selected Selected, i int, host *isolationHost) {
	t.Helper()
	tag := fmt.Sprintf("guest-%d", i)
	input := Invocation{Args: map[string]any{"tag": tag, "count": i}, Check: i%2 == 0, Diff: i%3 == 0}
	want := Output{Message: tag, Data: map[string]any{
		"clean": true, "closureCount": float64(1), "count": float64(i),
		"modeCheck": input.Check, "modeDiff": input.Diff,
		"hostOS": host.osID, "hostSub": host.subState,
	}}
	var out Output
	var err error
	if i%2 == 0 {
		out, err = selected.Execute(t.Context(), input, host)
	} else {
		out, err = (Goja{}).Execute(t.Context(), selected, input, host)
	}
	if err != nil || !reflect.DeepEqual(out, want) {
		t.Errorf("%s: got %+v, %v, want %+v", tag, out, err, want)
	}
	if host.facts != 1 || host.services != 1 || host.lastUnit != tag+".service" {
		t.Errorf("%s: unexpected host calls: %+v", tag, host)
	}
}

func TestGojaInvocationIsolationSequential(t *testing.T) {
	selected := isolationFixture(t, isolationProbeScript, FactsRead, ServiceStatusPermission)
	checkIsolatedInvocation(t, selected, 0, &isolationHost{osID: "rocky", subState: "running"})
	boom := errors.New("host failure")
	host := &isolationHost{err: boom}
	input := Invocation{Args: map[string]any{"tag": "failed", "count": 1}}
	if _, err := selected.Execute(t.Context(), input, host); !errors.Is(err, boom) || host.facts != 1 || host.services != 0 {
		t.Fatalf("host failure: %v, %+v", err, host)
	}
	checkIsolatedInvocation(t, selected, 1, &isolationHost{osID: "ubuntu", subState: "exited"})
}

func TestGojaInvocationIsolationConcurrent(t *testing.T) {
	selected := isolationFixture(t, isolationProbeScript, FactsRead, ServiceStatusPermission)
	var wg sync.WaitGroup
	for worker := range 12 {
		wg.Go(func() {
			for r := range 4 {
				i := worker*4 + r
				host := &isolationHost{osID: fmt.Sprintf("os-%d", i), subState: fmt.Sprintf("sub-%d", i)}
				checkIsolatedInvocation(t, selected, i, host)
			}
		})
	}
	wg.Wait()
}

func TestGojaInvocationIsolationAuthorization(t *testing.T) {
	full := isolationFixture(t, isolationProbeScript, FactsRead, ServiceStatusPermission)
	host := &isolationHost{osID: "rocky", subState: "active"}
	checkIsolatedInvocation(t, full, 0, host)
	input := Invocation{Args: map[string]any{"tag": "demo", "count": 1}}
	for _, grants := range [][]string{{FactsRead}, nil} {
		denied := full
		denied.Approval = Approval{Grants: grants}
		if _, err := denied.Execute(t.Context(), input, host); err == nil || host.facts != 1 || host.services != 1 {
			t.Fatalf("grants %v: err=%v host=%+v", grants, err, host)
		}
	}

	// Identical code and filename, but the new manifest only declares facts.
	factsOnly := isolationFixture(t, isolationProbeScript, FactsRead)
	out, err := factsOnly.Execute(t.Context(), input, host)
	if err != nil || out.Data["hostOS"] != "rocky" || out.Data["hostSub"] != "" || host.facts != 2 || host.services != 1 {
		t.Fatalf("facts only: %+v, %v host=%+v", out, err, host)
	}
}

const benchSmallScript = `
module.exports = function (h, args) {
  return {
    message: args.tag,
    data: {
      tag: args.tag,
      doubled: args.count * 2,
      check: h.mode.check
    }
  };
};
`

const benchMediumScript = `
function normalize(name) {
  return name.trim().toLowerCase().replace(/[^a-z0-9-]+/g, "-");
}

function classify(score) {
  if (score >= 90) return "critical";
  if (score >= 70) return "high";
  if (score >= 40) return "medium";
  return "low";
}

function summarize(prefix, count) {
  const items = [];
  for (let i = 0; i < count; i++) {
    const score = (i * 17 + 13) % 100;
    items.push({
      id: normalize(prefix + " Item " + i),
      score: score,
      level: classify(score)
    });
  }
  items.sort(function (a, b) { return b.score - a.score; });
  const totals = { critical: 0, high: 0, medium: 0, low: 0 };
  let sum = 0;
  for (let i = 0; i < items.length; i++) {
    totals[items[i].level] += 1;
    sum += items[i].score;
  }
  return {
    totalItems: items.length,
    sum: sum,
    topId: items.length > 0 ? items[0].id : "",
    totals: totals
  };
}

module.exports = function (h, args) {
  const report = summarize(args.tag, args.count);
  return {
    message: report.topId,
    data: {
      totalItems: report.totalItems,
      sum: report.sum,
      totals: report.totals,
      check: h.mode.check
    }
  };
};
`

func BenchmarkGojaInvocation(b *testing.B) {
	b.Run("Small", func(b *testing.B) {
		selected := isolationFixture(b, benchSmallScript)
		input := Invocation{Args: map[string]any{"tag": "small", "count": int64(21)}, Check: true}
		ctx := b.Context()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			out, err := selected.Execute(ctx, input, nil)
			if err != nil {
				b.Fatal(err)
			}
			if out.Message != "small" || out.Data["doubled"] != float64(42) || out.Data["check"] != true {
				b.Fatalf("unexpected small output: %#v", out)
			}
		}
	})

	b.Run("Medium", func(b *testing.B) {
		selected := isolationFixture(b, benchMediumScript)
		input := Invocation{Args: map[string]any{"tag": "Fleet Item", "count": int64(32)}, Diff: true}
		ctx := b.Context()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			out, err := selected.Execute(ctx, input, nil)
			if err != nil {
				b.Fatal(err)
			}
			if out.Data["totalItems"] != float64(32) || out.Data["check"] != false || out.Message == "" {
				b.Fatalf("unexpected medium output: %#v", out)
			}
		}
	})
}
