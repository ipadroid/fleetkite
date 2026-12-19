package extension

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

type isolationHost struct {
	mu       sync.Mutex
	osID     string
	subState string
	err      error
	facts    int
	services int
	lastUnit string
}

func (h *isolationHost) Facts(ctx context.Context) (HostFacts, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.facts++
	if h.err != nil {
		return HostFacts{}, h.err
	}
	return HostFacts{OSID: h.osID}, ctx.Err()
}

func (h *isolationHost) ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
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

func (h *isolationHost) counts() (facts, services int, lastUnit string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.facts, h.services, h.lastUnit
}

func isolationFixture(tb testing.TB, script, argsSchema, exampleArgs string, permissions ...string) Selected {
	tb.Helper()
	if argsSchema == "" {
		argsSchema = "{type: object, additionalProperties: false}"
	}
	if exampleArgs == "" {
		exampleArgs = "{}"
	}
	raw := "apiVersion: " + APIVersion +
		"\nkind: Plugin\nid: demo/isolation\nversion: 1.0.0\ntitle: Isolation\ndescription: Fixture\n" +
		"runtime: {type: goja, entry: index.js}\n" +
		"argsSchema: " + argsSchema + "\n" +
		"examples: [{name: Example, args: " + exampleArgs + "}]\n" +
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
var closureCount = 0;
const origParse = JSON.parse;

module.exports = function (h, args) {
  closureCount += 1;
  const hadGlobal = Object.prototype.hasOwnProperty.call(globalThis, "__fk_leak");
  const hadObjProto = Object.prototype.hasOwnProperty.call(Object.prototype, "__fk_obj_leak");
  const hadArrProto = Object.prototype.hasOwnProperty.call(Array.prototype, "__fk_arr_leak");
  const parseIntact = JSON.parse === origParse;

  // 故意污染全局、闭包、内建对象与原型，验证下次调用不会继承。
  globalThis.__fk_leak = args.tag;
  Object.prototype.__fk_obj_leak = args.tag;
  Array.prototype.__fk_arr_leak = args.count;
  JSON.parse = function () { return { poisoned: true }; };

  let hostOS = "";
  let hostSub = "";
  if (h.facts) {
    hostOS = h.facts.osId;
  }
  if (h.service) {
    hostSub = h.service.status(args.tag + ".service").subState;
  }

  return {
    message: args.tag,
    data: {
      hadGlobal: hadGlobal,
      hadObjProto: hadObjProto,
      hadArrProto: hadArrProto,
      parseIntact: parseIntact,
      closureCount: closureCount,
      tag: args.tag,
      count: args.count,
      modeCheck: h.mode.check,
      modeDiff: h.mode.diff,
      hostOS: hostOS,
      hostSub: hostSub
    }
  };
};
`

func assertCleanIsolationOutput(t *testing.T, out Output, tag string, count int64, check, diff bool, wantOS, wantSub string) {
	t.Helper()
	if out.Message != tag {
		t.Fatalf("message=%q want=%q", out.Message, tag)
	}
	d := out.Data
	if d["hadGlobal"] != false || d["hadObjProto"] != false || d["hadArrProto"] != false || d["parseIntact"] != true {
		t.Fatalf("state leaked into %s: %#v", tag, d)
	}
	if got := d["closureCount"]; got != float64(1) {
		t.Fatalf("closureCount=%v want=1 (tag=%s)", got, tag)
	}
	if d["tag"] != tag || d["count"] != float64(count) {
		t.Fatalf("args mismatch: got tag=%v count=%v want tag=%s count=%d", d["tag"], d["count"], tag, count)
	}
	if d["modeCheck"] != check || d["modeDiff"] != diff {
		t.Fatalf("mode mismatch: got modeCheck=%v modeDiff=%v want check=%v diff=%v", d["modeCheck"], d["modeDiff"], check, diff)
	}
	if d["hostOS"] != wantOS || d["hostSub"] != wantSub {
		t.Fatalf("host mismatch: got os=%v sub=%v want os=%s sub=%s", d["hostOS"], d["hostSub"], wantOS, wantSub)
	}
}

func TestGojaInvocationIsolationSequential(t *testing.T) {
	selected := isolationFixture(t, isolationProbeScript, isolationArgsSchema, isolationExampleArgs)
	for i := 0; i < 6; i++ {
		tag := fmt.Sprintf("seq-%d", i)
		count := int64(100 + i)
		check := i%2 == 0
		diff := i%3 == 0
		var (
			out Output
			err error
		)
		if i%2 == 0 {
			out, err = selected.Execute(t.Context(), Invocation{
				Args:  map[string]any{"tag": tag, "count": count},
				Check: check,
				Diff:  diff,
			}, nil)
		} else {
			out, err = (Goja{}).Execute(t.Context(), selected, Invocation{
				Args:  map[string]any{"tag": tag, "count": count},
				Check: check,
				Diff:  diff,
			}, nil)
		}
		if err != nil {
			t.Fatalf("iteration %d failed: %v", i, err)
		}
		assertCleanIsolationOutput(t, out, tag, count, check, diff, "", "")
	}
}

func TestGojaInvocationIsolationConcurrent(t *testing.T) {
	selected := isolationFixture(t, isolationProbeScript, isolationArgsSchema, isolationExampleArgs, FactsRead, ServiceStatusPermission)
	const workers = 12
	const rounds = 4

	var wg sync.WaitGroup
	errCh := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				tag := fmt.Sprintf("w%d-r%d", worker, r)
				count := int64(worker*100 + r)
				check := (worker+r)%2 == 0
				diff := (worker+r)%3 == 0
				host := &isolationHost{
					osID:     "os-" + tag,
					subState: "sub-" + tag,
				}
				out, err := selected.Execute(t.Context(), Invocation{
					Args:  map[string]any{"tag": tag, "count": count},
					Check: check,
					Diff:  diff,
				}, host)
				if err != nil {
					errCh <- fmt.Errorf("%s: execute error: %w", tag, err)
					return
				}
				if out.Message != tag ||
					out.Data["hadGlobal"] != false ||
					out.Data["hadObjProto"] != false ||
					out.Data["hadArrProto"] != false ||
					out.Data["parseIntact"] != true ||
					out.Data["closureCount"] != float64(1) ||
					out.Data["tag"] != tag ||
					out.Data["count"] != float64(count) ||
					out.Data["modeCheck"] != check ||
					out.Data["modeDiff"] != diff ||
					out.Data["hostOS"] != "os-"+tag ||
					out.Data["hostSub"] != "sub-"+tag {
					errCh <- fmt.Errorf("%s: unexpected output %#v", tag, out)
					return
				}
				facts, services, lastUnit := host.counts()
				if facts != 1 || services != 1 || lastUnit != tag+".service" {
					errCh <- fmt.Errorf("%s: host counts=(%d,%d,%q)", tag, facts, services, lastUnit)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestGojaInvocationIsolationHostState(t *testing.T) {
	selected := isolationFixture(t, isolationProbeScript, isolationArgsSchema, isolationExampleArgs, FactsRead, ServiceStatusPermission)

	hostA := &isolationHost{osID: "rocky-a", subState: "running-a"}
	outA, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"tag": "a", "count": int64(1)}}, hostA)
	if err != nil {
		t.Fatalf("hostA failed: %v", err)
	}
	assertCleanIsolationOutput(t, outA, "a", 1, false, false, "rocky-a", "running-a")

	boom := errors.New("host-b boom")
	hostB := &isolationHost{err: boom}
	if _, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"tag": "b", "count": int64(2)}}, hostB); !errors.Is(err, boom) {
		t.Fatalf("hostB expected %v, got %v", boom, err)
	}

	hostC := &isolationHost{osID: "ubuntu-c", subState: "exited-c"}
	outC, err := (Goja{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"tag": "c", "count": int64(3)}, Check: true}, hostC)
	if err != nil {
		t.Fatalf("hostC failed: %v", err)
	}
	assertCleanIsolationOutput(t, outC, "c", 3, true, false, "ubuntu-c", "exited-c")

	if facts, services, _ := hostA.counts(); facts != 1 || services != 1 {
		t.Fatalf("hostA reused: facts=%d services=%d", facts, services)
	}
	if facts, services, _ := hostB.counts(); facts != 1 || services != 0 {
		t.Fatalf("hostB unexpected calls: facts=%d services=%d", facts, services)
	}
	if facts, services, _ := hostC.counts(); facts != 1 || services != 1 {
		t.Fatalf("hostC unexpected calls: facts=%d services=%d", facts, services)
	}
}

func TestGojaInvocationIsolationAuthorization(t *testing.T) {
	script := `module.exports = function (h) {
  return {
    message: "ok",
    data: {
      hasFacts: Boolean(h.facts),
      osId: h.facts ? h.facts.osId : "",
      hasService: Boolean(h.service),
      subState: h.service ? h.service.status("demo.service").subState : ""
    }
  };
};`
	full := isolationFixture(t, script, "", "", FactsRead, ServiceStatusPermission)
	host := &isolationHost{osID: "rocky", subState: "active"}

	// 1. 完整授权执行成功。
	out, err := full.Execute(t.Context(), Invocation{}, host)
	if err != nil {
		t.Fatalf("full grant failed: %v", err)
	}
	if out.Data["osId"] != "rocky" || out.Data["subState"] != "active" {
		t.Fatalf("unexpected authorized output: %#v", out)
	}
	if facts, services, _ := host.counts(); facts != 1 || services != 1 {
		t.Fatalf("unexpected host counts after full grant: %d %d", facts, services)
	}

	// 2. 同一入口与源码，仅授予部分权限，不得复用前一次授权。
	partial := full
	partial.Approval = Approval{Grants: []string{FactsRead}}
	if _, err := partial.Execute(t.Context(), Invocation{}, host); err == nil {
		t.Fatal("partial approval unexpectedly succeeded")
	}
	if facts, services, _ := host.counts(); facts != 1 || services != 1 {
		t.Fatalf("partial approval invoked host: %d %d", facts, services)
	}

	// 3. 同一入口与源码，未通过审批（空授权），不得复用前一次授权。
	denied := full
	denied.Approval = Approval{}
	if _, err := (Goja{}).Execute(t.Context(), denied, Invocation{}, host); err == nil {
		t.Fatal("empty approval unexpectedly succeeded")
	}
	if facts, services, _ := host.counts(); facts != 1 || services != 1 {
		t.Fatalf("denied approval invoked host: %d %d", facts, services)
	}

	// 4. 相同源码但只声明 facts.read 的包，不会从前面的 full 包继承 service.status。
	factsOnly := isolationFixture(t, script, "", "", FactsRead)
	outFacts, err := factsOnly.Execute(t.Context(), Invocation{}, host)
	if err != nil {
		t.Fatalf("facts-only bundle failed: %v", err)
	}
	if outFacts.Data["hasFacts"] != true || outFacts.Data["hasService"] != false || outFacts.Data["subState"] != "" {
		t.Fatalf("facts-only bundle saw unexpected capability: %#v", outFacts)
	}
	if facts, services, _ := host.counts(); facts != 2 || services != 1 {
		t.Fatalf("facts-only bundle invoked unexpected host methods: %d %d", facts, services)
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
		selected := isolationFixture(b, benchSmallScript, isolationArgsSchema, isolationExampleArgs)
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
		selected := isolationFixture(b, benchMediumScript, isolationArgsSchema, isolationExampleArgs)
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
