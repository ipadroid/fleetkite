package extension

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRuntimeMetricsSnapshotPlatformAndLimits(t *testing.T) {
	snap := RuntimeMetricsSnapshot()
	if snap.GojaAddressSpaceLimitEnabled != (runtime.GOOS == "linux") {
		t.Fatalf("GojaAddressSpaceLimitEnabled=%v, GOOS=%s", snap.GojaAddressSpaceLimitEnabled, runtime.GOOS)
	}
	if snap.Goja.Limit != maxGojaWorkers || snap.Goja.Limit != cap(workers.slots) {
		t.Fatalf("Goja.Limit=%d, want %d (cap=%d)", snap.Goja.Limit, maxGojaWorkers, cap(workers.slots))
	}
	if snap.Wasm.Limit != maxWasmExecutions || snap.Wasm.Limit != cap(wasmSlots) {
		t.Fatalf("Wasm.Limit=%d, want %d (cap=%d)", snap.Wasm.Limit, maxWasmExecutions, cap(wasmSlots))
	}
	// 验证返回的是值快照，修改副本不影响后续读取。
	before := RuntimeMetricsSnapshot()
	snap.Goja.Executions += 99
	snap.Goja.Failures += 99
	snap.Wasm.Executions += 99
	after := RuntimeMetricsSnapshot()
	if after.Goja.Executions != before.Goja.Executions || after.Goja.Failures != before.Goja.Failures || after.Wasm.Executions != before.Wasm.Executions {
		t.Fatalf("mutating snapshot affected internal metrics: before=%+v after=%+v", before, after)
	}
}

func TestRuntimeMetricsGojaExecutionFailureCancelAndMemoryLimit(t *testing.T) {
	base := RuntimeMetricsSnapshot()

	// 1. 成功执行
	okPlugin := runtimeFixture(t, `module.exports = () => ({message:"ok"})`)
	if out, err := okPlugin.Execute(t.Context(), Invocation{}, nil); err != nil || out.Message != "ok" {
		t.Fatalf("ok execution: out=%+v err=%v", out, err)
	}
	afterOK := RuntimeMetricsSnapshot()
	if afterOK.Goja.Active != 0 || afterOK.Goja.Executions != base.Goja.Executions+1 || afterOK.Goja.Failures != base.Goja.Failures {
		t.Fatalf("after ok: base=%+v got=%+v", base.Goja, afterOK.Goja)
	}

	// 2. 脚本错误失败
	failPlugin := runtimeFixture(t, `module.exports = () => { throw new Error("boom") }`)
	if _, err := failPlugin.Execute(t.Context(), Invocation{}, nil); err == nil {
		t.Fatal("expected script error")
	}
	afterFail := RuntimeMetricsSnapshot()
	if afterFail.Goja.Active != 0 || afterFail.Goja.Executions != base.Goja.Executions+2 || afterFail.Goja.Failures != base.Goja.Failures+1 {
		t.Fatalf("after fail: base=%+v got=%+v", base.Goja, afterFail.Goja)
	}

	// 3. 已取消的 ctx 不进入执行，不虚增 Executions / Failures
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := workers.run(canceledCtx, guestInvocation{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled run: %v", err)
	}
	afterCanceledQueue := RuntimeMetricsSnapshot()
	if afterCanceledQueue.Goja != afterFail.Goja {
		t.Fatalf("canceled before start changed metrics: before=%+v after=%+v", afterFail.Goja, afterCanceledQueue.Goja)
	}

	// 4. 排队满时超时取消，不计入 Active / Executions / Failures
	for i := 0; i < cap(workers.slots); i++ {
		workers.slots <- struct{}{}
	}
	queueCtx, queueCancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	_, err := workers.run(queueCtx, guestInvocation{})
	queueCancel()
	for i := 0; i < cap(workers.slots); i++ {
		<-workers.slots
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queue timeout: %v", err)
	}
	afterQueueTimeout := RuntimeMetricsSnapshot()
	if afterQueueTimeout.Goja != afterFail.Goja {
		t.Fatalf("queue timeout changed metrics: before=%+v after=%+v", afterFail.Goja, afterQueueTimeout.Goja)
	}

	// 5. 执行过程中取消，计入一次 Executions 与一次 Failures
	spinPlugin := runtimeFixture(t, `module.exports = () => { for (;;) {} }`)
	runCtx, runCancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	_, err = spinPlugin.Execute(runCtx, Invocation{}, nil)
	runCancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("execution timeout: %v", err)
	}
	afterRunTimeout := RuntimeMetricsSnapshot()
	if afterRunTimeout.Goja.Active != 0 ||
		afterRunTimeout.Goja.Executions != afterFail.Goja.Executions+1 ||
		afterRunTimeout.Goja.Failures != afterFail.Goja.Failures+1 {
		t.Fatalf("after run timeout: before=%+v got=%+v", afterFail.Goja, afterRunTimeout.Goja)
	}

	// 6. 堆预算超限退出，同时计入 MemoryLimitExits 与 Failures（各 +1，不重复计数）
	memPlugin := runtimeFixture(t, `module.exports = () => { const buf = new Uint8Array(130 * 1024 * 1024); for (;;) { buf[0]++ } }`)
	memCtx, memCancel := context.WithTimeout(t.Context(), 8*time.Second)
	_, err = memPlugin.Execute(memCtx, Invocation{}, nil)
	memCancel()
	if err == nil || !strings.Contains(err.Error(), "heap budget") {
		t.Fatalf("heap budget failure: %v", err)
	}
	afterMem := RuntimeMetricsSnapshot()
	if afterMem.Goja.Active != 0 ||
		afterMem.Goja.Executions != afterRunTimeout.Goja.Executions+1 ||
		afterMem.Goja.Failures != afterRunTimeout.Goja.Failures+1 ||
		afterMem.Goja.MemoryLimitExits != afterRunTimeout.Goja.MemoryLimitExits+1 {
		t.Fatalf("after memory exit: before=%+v got=%+v", afterRunTimeout.Goja, afterMem.Goja)
	}
}

func TestRuntimeMetricsGojaConcurrencyAndLocalPoolIsolation(t *testing.T) {
	base := RuntimeMetricsSnapshot().Goja

	// 使用宿主调用同步阻塞两个并发 Goja 调用，确保精确观察到 Active == 2 且结束后归零。
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	host := &blockingTextHost{entered: entered, release: release}
	plugin := runtimeFixture(t, `module.exports = h => { h.text.ensure({root:"data", path:"file", content:"ok"}); return {message:"done"}; }`, TextEnsure)
	plugin.Approval.TextRoots = []TextRoots{{
		Target: Target{Address: "example.invalid", User: "test", Port: 22},
		Roots:  map[string]string{"data": "/data"},
	}}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = plugin.Execute(t.Context(), Invocation{}, host)
		}(i)
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("timed out waiting for concurrent Goja workers")
		}
	}
	mid := RuntimeMetricsSnapshot().Goja
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent run %d failed: %v", i, err)
		}
	}
	if mid.Active != 2 || mid.Active > mid.Limit {
		t.Fatalf("mid snapshot active=%d limit=%d, want 2", mid.Active, mid.Limit)
	}
	if mid.Executions != base.Executions+2 {
		t.Fatalf("mid executions=%d, want %d", mid.Executions, base.Executions+2)
	}
	end := RuntimeMetricsSnapshot().Goja
	if end.Active != 0 || end.Executions != base.Executions+2 || end.Failures != base.Failures {
		t.Fatalf("end snapshot: base=%+v end=%+v", base, end)
	}

	// 验证未绑定 metrics 的局部 gojaPool 不会污染全局进程级统计。
	localPool := gojaPool{slots: make(chan struct{}, 1)}
	t.Cleanup(func() {
		localPool.mu.Lock()
		defer localPool.mu.Unlock()
		for _, idle := range localPool.idle {
			idle.idle.Stop()
			idle.idle = nil
			idle.stop()
		}
		localPool.idle = nil
	})
	prepared, err := runtimeFixture(t, `module.exports = () => ({message:"local"})`).Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := prepared.invoke(t.Context(), nil, localPool.run); err != nil || out.Message != "local" {
		t.Fatalf("local pool invoke: out=%+v err=%v", out, err)
	}
	afterLocal := RuntimeMetricsSnapshot().Goja
	if afterLocal != end {
		t.Fatalf("local pool mutated global metrics: before=%+v after=%+v", end, afterLocal)
	}
}

type blockingTextHost struct {
	testHost
	entered chan struct{}
	release chan struct{}
}

func (h *blockingTextHost) EnsureText(ctx context.Context, _ TextRequest) (TextOutcome, error) {
	h.entered <- struct{}{}
	select {
	case <-h.release:
		return TextOutcome{Action: "noop", Applied: false}, nil
	case <-ctx.Done():
		return TextOutcome{}, ctx.Err()
	}
}

type blockingMetricsHost struct {
	testHost
	entered chan struct{}
}

func (h *blockingMetricsHost) Facts(ctx context.Context) (HostFacts, error) {
	h.entered <- struct{}{}
	<-ctx.Done()
	return HostFacts{}, ctx.Err()
}

func TestRuntimeMetricsWasmExecutionFailureAndCancel(t *testing.T) {
	base := RuntimeMetricsSnapshot().Wasm

	// 1. 排队满时超时取消，不计入 Active / Executions / Failures
	for i := 0; i < cap(wasmSlots); i++ {
		wasmSlots <- struct{}{}
	}
	queueCtx, queueCancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	_, err := runWasm(queueCtx, guestInvocation{})
	queueCancel()
	for i := 0; i < cap(wasmSlots); i++ {
		<-wasmSlots
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wasm queue timeout: %v", err)
	}
	afterQueue := RuntimeMetricsSnapshot().Wasm
	if afterQueue != base {
		t.Fatalf("wasm queue timeout changed metrics: base=%+v got=%+v", base, afterQueue)
	}

	// 2. 构建轻量 Wasm fixture 覆盖成功、失败与并发取消
	bundle := buildWasmFixture(t, `package main
import ("context";"fmt";"os";"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin")
type args struct { Action string }
func run(ctx context.Context, h *fkplugin.Host, a args) (fkplugin.Output, error) {
	switch a.Action {
	case "ok":
		return fkplugin.OK("wasm ok"), nil
	case "fail":
		return fkplugin.Output{}, fkplugin.Fail("wasm fail")
	case "block":
		if _, err := h.Facts(ctx); err != nil {
			return fkplugin.Output{}, err
		}
		return fkplugin.OK("unexpected"), nil
	default:
		return fkplugin.OK("default"), nil
	}
}
func main() {
	if err := fkplugin.ServeTyped(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}`)
	selected := Selected{
		Bundle:   bundle,
		Approval: Approval{Grants: []string{FactsRead}},
	}

	// 成功
	if out, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"action": "ok"}}, &testHost{}); err != nil || out.Message != "wasm ok" {
		t.Fatalf("wasm ok: out=%+v err=%v", out, err)
	}
	afterOK := RuntimeMetricsSnapshot().Wasm
	if afterOK.Active != 0 || afterOK.Executions != base.Executions+1 || afterOK.Failures != base.Failures {
		t.Fatalf("wasm after ok: base=%+v got=%+v", base, afterOK)
	}

	// 失败
	if _, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"action": "fail"}}, &testHost{}); err == nil {
		t.Fatal("expected wasm failure")
	}
	afterFail := RuntimeMetricsSnapshot().Wasm
	if afterFail.Active != 0 || afterFail.Executions != base.Executions+2 || afterFail.Failures != base.Failures+1 {
		t.Fatalf("wasm after fail: base=%+v got=%+v", base, afterFail)
	}

	// 并发取消（两个同时进入执行后被取消）
	var wg sync.WaitGroup
	errs := make([]error, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	host := &blockingMetricsHost{entered: make(chan struct{}, 2)}
	for i := range 2 {
		wg.Go(func() {
			_, errs[i] = selected.Execute(ctx, Invocation{Args: map[string]any{"action": "block"}}, host)
		})
	}
	for range 2 {
		select {
		case <-host.entered:
		case <-ctx.Done():
			wg.Wait()
			t.Fatalf("workers did not reach facts call: %v", errs)
		}
	}
	mid := RuntimeMetricsSnapshot().Wasm
	cancel()
	wg.Wait()
	if mid.Active != 2 || mid.Active > mid.Limit {
		t.Fatalf("wasm mid active=%d limit=%d, want 2", mid.Active, mid.Limit)
	}
	for i, err := range errs {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wasm concurrent cancel %d: %v", i, err)
		}
	}
	end := RuntimeMetricsSnapshot().Wasm
	if end.Active != 0 || end.Executions != afterFail.Executions+2 || end.Failures != afterFail.Failures+2 {
		t.Fatalf("wasm after concurrent cancel: before=%+v end=%+v", afterFail, end)
	}
}
