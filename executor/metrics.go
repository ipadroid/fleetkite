package executor

import (
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// RunMetrics is a value snapshot of the current or most recent run. Attempts
// count action dispatches (including async and compensation), not control tasks
// or followers of run_once. AttemptDuration sums finished attempts, excluding
// retry delays. Concurrent attempts can therefore exceed Elapsed in total.
type RunMetrics struct {
	Running                bool
	Elapsed                time.Duration
	Tasks                  TaskCounts
	Attempts, Retries      uint64
	InFlight, PeakInFlight int
	AttemptDuration        time.Duration
	Pool                   PoolMetrics
}

// Shallow runner copies (including no_log) share this handle. Drop references
// to run-owned state at completion, retaining only label-free counters.
type runMonitor struct {
	mu      sync.Mutex
	started time.Time
	values  RunMetrics
	counts  *taskOutcomeAccumulator
	pool    *SSHConnectionPool
}

func (m *runMonitor) start(counts *taskOutcomeAccumulator, pool *SSHConnectionPool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values = RunMetrics{Running: true}
	m.started = time.Now()
	m.counts, m.pool = counts, pool
}

func (m *runMonitor) snapshotLocked() RunMetrics {
	v := m.values
	if v.Running {
		v.Elapsed = time.Since(m.started)
		v.Pool = m.pool.Metrics()
		m.counts.mu.Lock()
		v.Tasks = m.counts.counts
		m.counts.mu.Unlock()
	}
	return v
}

func (m *runMonitor) finish() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values = m.snapshotLocked()
	m.values.Running = false
	m.counts, m.pool = nil, nil
}

// Metrics is safe to call while RunWithContext is active, including from
// progress callbacks. The next accepted run resets all counters.
func (tr *TaskRunner) Metrics() RunMetrics {
	m := tr.monitor
	if m == nil {
		return RunMetrics{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *runMonitor) attempt(retry bool, run func() (*plugin.Result, error)) (*plugin.Result, error) {
	if m == nil {
		return run()
	}
	m.mu.Lock()
	if !m.values.Running {
		m.mu.Unlock()
		return run()
	}
	m.values.Attempts++
	if retry {
		m.values.Retries++
	}
	m.values.InFlight++
	m.values.PeakInFlight = max(m.values.PeakInFlight, m.values.InFlight)
	m.mu.Unlock()
	started := time.Now()
	defer func() {
		elapsed := time.Since(started)
		m.mu.Lock()
		m.values.AttemptDuration += elapsed
		m.values.InFlight--
		m.mu.Unlock()
	}()
	return run()
}

func (tr *TaskRunner) finishMetrics() {
	tr.monitor.finish()
	m := tr.Metrics()
	p := m.Pool
	tr.logger.Debugf("RUN_METRICS attempts=%d retries=%d peak_in_flight=%d attempt_time=%s elapsed=%s ssh_dials=%d ssh_failures=%d ssh_reuses=%d ssh_exhausted=%d ssh_peak=%d ssh_dial_time=%s",
		m.Attempts, m.Retries, m.PeakInFlight, m.AttemptDuration, m.Elapsed, p.Dials, p.DialFailures, p.Reuses, p.Exhausted, p.PeakInUse, p.DialDuration)
	cache := util.CELCacheStats()
	tr.logger.Debugf("CEL_CACHE scope=process entries=%d capacity=%d hits=%d misses=%d", cache.Entries, cache.Capacity, cache.Hits, cache.Misses)
	runtime := extension.RuntimeMetricsSnapshot()
	g, w := runtime.Goja, runtime.Wasm
	tr.logger.Debugf("PLUGIN_RUNTIME scope=process goja_active=%d goja_limit=%d goja_executions=%d goja_failures=%d goja_heap_exits=%d goja_as_policy=%t goja_as_setup_failures=%d wasm_active=%d wasm_limit=%d wasm_executions=%d wasm_failures=%d",
		g.Active, g.Limit, g.Executions, g.Failures, g.MemoryLimitExits, runtime.GojaAddressSpaceLimitEnabled, g.AddressSpaceExits, w.Active, w.Limit, w.Executions, w.Failures)
}
