package executor

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestLoopAndUntilKeepOuterBindings(t *testing.T) {
	tr := &TaskRunner{config: &config.Config{BaseDir: t.TempDir()}, logger: logger.NewDiscardLogger(), timeout: time.Second}
	vs := plugin.NewVariableStore()
	vs.Set("item", nil)
	vs.Set("index", 42)
	vs.Set("value", "outer")
	vs.Set("result", map[string]any{"stdout": "stale"})
	task := config.Task{
		Name: "retry loop", Type: "shell", Connection: "local",
		Loop: []any{"current"}, LoopControl: &config.LoopControl{IndexedItems: true},
		Args:  map[string]any{"command": "printf %s {{ value }}"},
		Until: "result.stdout == 'current' && stdout == 'current'", Retries: 1,
	}
	if _, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil); err != nil {
		t.Fatal(err)
	}
	task.Until = "false"
	if _, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil); err == nil || !strings.Contains(err.Error(), "until condition not met") {
		t.Fatalf("expected retry exhaustion, got %v", err)
	}
	variables := vs.GetAll()
	if item, present := variables["item"]; !present || item != nil || variables["index"] != 42 || variables["value"] != "outer" || vs.Get("result.stdout") != "stale" {
		t.Fatalf("loop or retry changed the original bindings: %v", variables)
	}
}

func TestDelegatedResultReportsAgainstOrigin(t *testing.T) {
	delegate, global, _ := reviewSSH(t, false)
	enabled := false
	origin := config.Server{IP: "localhost", Connection: "local"}
	task := config.Task{Name: "delegated write", Type: "shell", DelegateTo: delegate.IP, Register: "result", Args: map[string]any{"command": "printf delegated"}}
	cfg := &config.Config{Global: global, Servers: []config.Server{origin, delegate}, Plays: []config.Play{
		{Name: "delegated", Hosts: origin.IP, GatherFacts: &enabled, Tasks: []config.Task{task}},
	}}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	var result ProgressEvent
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == "task_end" {
			result = event
		}
	})
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if result.Host != origin.IP || result.Status != plugin.StatusChanged || tr.Summary().Tasks.Changed != 1 {
		t.Fatalf("expected a changed result for the origin, got %+v", result)
	}
}

func TestIPv6AndLegacyHostSelectors(t *testing.T) {
	cfg := &config.Config{Servers: []config.Server{
		{IP: "2001:db8::1", Groups: []string{"v6"}},
		{IP: "192.0.2.1", Groups: []string{"legacy"}},
		{IP: "192.0.2.2", Groups: []string{"other"}},
	}}
	if matched := MatchTargets(cfg, "2001:db8::1,legacy:other"); len(matched) != 3 || matched[0].IP != "2001:db8::1" {
		t.Fatalf("unexpected hosts: %v", matched)
	}
	if missing := UnmatchedTargets(cfg, "2001:db8::1,2001:db8::2"); len(missing) != 1 || missing[0] != "2001:db8::2" {
		t.Fatalf("unexpected missing hosts: %v", missing)
	}
	if delegate := (&TaskRunner{config: cfg}).findServerByHost("2001:db8::1"); delegate == nil {
		t.Fatal("IPv6 delegate did not resolve")
	}
}

func TestRunOncePerSerialBatchWithOneConcurrencySlot(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: h1, connection: local, groups: [leader]}
  - {ip: h2, connection: local}
  - {ip: h3, connection: local, groups: [leader]}
  - {ip: h4, connection: local}
plays:
  - name: ordered batches
    hosts: all
    serial: 2
    gather_facts: false
    tasks:
      - {type: set_fact, args: {item: '{{ inventory_hostname }}'}}
      - {name: run once, type: shell, run_once: true, loop: [temporary], register: selected, args: {command: 'printf %s {{ inventory_hostname }}'}}
      - {name: once with false leader condition, type: fail, run_once: true, when: 'inventory_hostname in ["h2", "h4"]', register: avoided}
      - {name: run once, type: set_fact, run_once: true, args: {batch_fact: '{{ inventory_hostname }}'}}
      - name: verify shared outcome
        type: assert
        args:
          that:
            - 'selected.stdout == (inventory_hostname in ["h1", "h2"] ? "h1" : "h3")'
            - 'batch_fact == selected.stdout && item == inventory_hostname'
            - 'avoided.skipped'
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(ctx); err != nil {
		t.Fatalf("run_once batch failed: %+v, %v", tr.Summary(), err)
	}
	if counts := tr.Summary().Tasks; counts.Changed != 8 || counts.OK != 4 || counts.Skipped != 8 {
		t.Fatalf("unexpected execution counts: %+v", counts)
	}
}

func TestRunOnceFailureStopsFollowersAndLaterBatches(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: h1, connection: local, groups: [rollout]}
  - {ip: h2, connection: local, groups: [rollout]}
  - {ip: h3, connection: local, groups: [rollout]}
  - {ip: separate, connection: local}
plays:
  - name: failing batch
    hosts: rollout
    serial: 2
    gather_facts: false
    tasks:
      - {name: deliberate failure, type: fail, run_once: true}
  - name: next play
    hosts: all
    gather_facts: false
    tasks:
      - {type: assert, args: {that: ['inventory_hostname == "separate"']}}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("expected a task failure without deadlock, got %v", err)
	}
	summary := tr.Summary()
	if summary.FailedServers != 2 || summary.StoppedServers != 1 || summary.SuccessServers != 1 {
		t.Fatalf("unexpected host results: %+v", summary.Servers)
	}
	for _, server := range summary.Servers {
		if len(server.Plays) != 1 {
			t.Fatalf("inactive host continued after the rollout failed: %+v", server)
		}
	}
}

func TestBlockControlInheritanceAndExplicitFalse(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: localhost, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - name: inherited ignore_errors
        ignore_errors: true
        block:
          - {type: fail}
          - {type: set_fact, args: {after_ignored: true}}
        rescue:
          - {type: fail, ignore_errors: false}
      - name: inherited become still rejects local
        become: true
        block:
          - {type: debug, args: {msg: never}}
        rescue:
          - {type: set_fact, become: false, args: {rescued_become: true}}
      - name: override inherited ignore_errors
        ignore_errors: true
        block:
          - {type: fail, ignore_errors: false}
          - {type: fail, ignore_errors: false}
        rescue:
          - {type: set_fact, args: {rescued_failure: true}}
      - {type: assert, args: {that: ['after_ignored && rescued_become && rescued_failure']}}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatalf("block controls did not propagate: %+v, %v", tr.Summary(), err)
	}
}

func TestDelegatedAsyncLoopRegistersAllJobsWithLimit(t *testing.T) {
	delegate, global, _ := reviewSSHWithReply(t, false, func(command string) string {
		if strings.Contains(command, "nohup") {
			return reviewAsyncIdentity(command)
		}
		return ""
	})
	disabled := false
	origin := config.Server{IP: "localhost", Connection: "local", Groups: []string{"origin"}}
	task := config.Task{
		Name: "delegated async loop", Type: "shell", DelegateTo: "{{ target_ip }}", Register: "jobs", Async: 2,
		Loop: []any{"one", "skip", "two"}, When: "item != 'skip'",
		Args: map[string]any{"command": "printf %s {{ item }}"},
	}
	cfg := &config.Config{Global: global, Servers: []config.Server{origin, delegate}, ExecutionLimit: "origin", Plays: []config.Play{
		{Name: "jobs", Hosts: "all", GatherFacts: &disabled, Vars: map[string]any{"target_ip": delegate.IP}, Tasks: []config.Task{
			task,
			{Type: "assert", Args: map[string]any{"that": []any{
				"size(jobs.results) == 3 && jobs.results[1].skipped",
				"jobs.results[0].fleetkite_job_id != jobs.results[2].fleetkite_job_id",
				"jobs.fleetkite_job_id == jobs.results[2].fleetkite_job_id",
				"jobs.changed && !jobs.failed && ip == 'localhost'",
			}}},
		}},
	}}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatalf("delegated async loop failed: %+v, %v", tr.Summary(), err)
	}
}

func TestRunOnceInConditionalIncludeWithOneSlot(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "steps.yml"), `
- name: expanded once
  type: shell
  run_once: true
  register: included
  args: {command: 'printf %s "{{ preceding }}"'}
`)
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: h1, connection: local}
  - {ip: h2, connection: local}
  - {ip: h3, connection: local}
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {type: set_fact, args: {preceding: '{{ inventory_hostname }}'}}
      - {type: include_tasks, when: 'inventory_hostname != "h1"', args: {file: steps.yml}}
      - {type: assert, when: 'inventory_hostname != "h1"', args: {that: ['included.stdout == "h2"']}}
`, dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(ctx); err != nil || tr.Summary().Tasks.Changed != 4 {
		t.Fatalf("dynamic run_once did not complete on first participant: %+v, %v", tr.Summary(), err)
	}
}

func TestCancelWhileRunOnceBatchWaits(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: first, connection: local}
  - {ip: second, connection: local}
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {name: wait, type: shell, run_once: true, args: {command: 'sleep 10'}}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr := NewTaskRunner(cfg, time.Minute, logger.NewDiscardLogger(), 2, nil)
	starts := make(chan string, 2)
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == "task_start" {
			starts <- event.Host
		}
	})
	done := make(chan error, 1)
	go func() { done <- tr.RunWithContext(ctx) }()
	deadline := time.After(5 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case <-starts:
		case <-deadline:
			t.Fatal("batch participants did not reach run_once")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || tr.Summary().StoppedServers != 2 {
			t.Fatalf("expected both participants to stop: %+v, %v", tr.Summary(), err)
		}
	case <-deadline:
		t.Fatal("canceled participants retained execution slots")
	}
}

func TestLateCancellationKeepsCompletedHostFailure(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: localhost, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {name: fail before cancellation, type: fail}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	var hostStatus string
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == eventHostEnd {
			hostStatus = event.Status
			cancel()
		}
	})
	if err := tr.RunWithContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after the host finished: %v", err)
	}
	report := tr.Summary()
	if hostStatus != plugin.StatusFailed || report.FailedServers != 1 || report.StoppedServers != 0 {
		t.Fatalf("recorded host outcome differs from completed host event %q: %+v", hostStatus, report)
	}
}

func TestPlainBatchStopsQueuedHostsOnCancellation(t *testing.T) {
	noFacts := false
	cfg := &config.Config{
		Servers: schedulingInventory(8),
		Plays: []config.Play{{
			Hosts: "all", GatherFacts: &noFacts,
			Tasks: []config.Task{{Name: "work", Type: "debug", Args: map[string]any{"msg": "fixture"}}},
		}},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	var starts []int64
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == eventHostStart {
			starts = append(starts, event.AssetID)
			cancel()
		}
	})
	if err := tr.RunWithContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	summary := tr.Summary()
	if len(starts) != 1 || starts[0] != cfg.Servers[0].AssetID || summary.StoppedServers != len(cfg.Servers) {
		t.Fatalf("unexpected host starts %v or stopped host count %d", starts, summary.StoppedServers)
	}
}

func TestNestedIncludeLoopRegisterScope(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "outer.yml"), `
- type: include_tasks
  loop: [inner]
  args: {file: inner.yml}
- type: assert
  args: {that: ['item == "outer" && index == 17 && value == "original"']}
`)
	writeTestFile(t, filepath.Join(dir, "inner.yml"), `
- type: assert
  args: {that: ['item == "inner"']}
- type: shell
  loop: [yes, no]
  when: 'item == "yes"'
  register: item
  args: {command: 'printf %s {{ item }}'}
- type: assert
  args: {that: ['item.stdout == "yes" && item.status == "changed" && item.results[1].skipped']}
`)
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: local, connection: local}
plays:
  - hosts: all
    gather_facts: false
    vars: {item: original, index: 17, value: original, stale: old}
    tasks:
      - {type: include_tasks, loop: [outer], args: {file: outer.yml}}
      - {type: fail, when: 'false', register: stale}
      - {type: assert, args: {that: ['item == "original" && index == 17 && value == "original" && stale.skipped']}}
      - name: mixed outcome
        type: debug
        args: {msg: '{{ item }}'}
        loop: [failure, success]
        failed_when: 'item == "failure"'
        ignore_errors: true
        register: mixed
      - {type: assert, args: {that: ['mixed.status == "failed" && mixed.failed && mixed.results[0].status == "failed" && mixed.results[1].status == "ok"']}}
`, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatalf("nested scope failed: %+v, %v", tr.Summary(), err)
	}
}

func TestDelegatedRetryExhaustionKeepsFailedOutcome(t *testing.T) {
	delegate, global, _ := reviewSSH(t, false)
	disabled := false
	origin := config.Server{IP: "localhost", Connection: "local"}
	task := config.Task{
		Name: "delegated retry", Type: "shell", DelegateTo: delegate.IP, Register: "ip",
		Until: "false", Retries: 2, Delay: 1, IgnoreErrors: true, Args: map[string]any{"command": "printf delegated"},
	}
	cfg := &config.Config{Global: global, Servers: []config.Server{origin, delegate}, Plays: []config.Play{
		{Hosts: origin.IP, GatherFacts: &disabled, Tasks: []config.Task{
			task,
			{Type: "assert", Args: map[string]any{"that": []any{"ip.status == 'failed' && inventory_hostname == 'localhost'"}}},
		}},
	}}
	tr := NewTaskRunner(cfg, 3*time.Second, logger.NewDiscardLogger(), 1, nil)
	var result ProgressEvent
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == eventTaskEnd && event.Task == task.Name {
			result = event
		}
	})
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatalf("ignored delegated retry prevented host continuation: %+v, %v", tr.Summary(), err)
	}
	summary := tr.Summary()
	if result.Host != origin.IP || result.Status != plugin.StatusFailed || !strings.Contains(result.Line, "after 2 attempts") ||
		summary.Tasks.Failed != 1 || summary.Tasks.OK != 1 || summary.SuccessServers != 1 {
		t.Fatalf("inconsistent delegated retry outcome: event %+v, summary %+v", result, summary)
	}
}
