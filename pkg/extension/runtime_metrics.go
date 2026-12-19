package extension

import "sync"

// RuntimeMetrics 是进程级隔离插件执行统计的无标签值快照。
// 统计不包含插件标识、路径、参数或用户数据，仅反映当前进程内的隔离执行状态。
type RuntimeMetrics struct {
	// GojaAddressSpaceLimitEnabled 表示当前构建平台是否对 Goja worker 子进程
	// 启用虚拟地址空间限制（RLIMIT_AS，仅 Linux 启用）。
	GojaAddressSpaceLimitEnabled bool
	// Goja 是隔离 Goja 子进程执行池的进程级统计。
	Goja GojaRuntimeMetrics
	// Wasm 是 Wasm 解释执行器的进程级统计。
	Wasm WasmRuntimeMetrics
}

// GojaRuntimeMetrics 是隔离 Goja 子进程执行的进程级无标签统计。
type GojaRuntimeMetrics struct {
	Active            int    // 当前已获取槽位并正在执行的调用数（不含排队等待或空闲进程）
	Limit             int    // 并发执行槽位上限
	Executions        uint64 // 已获取槽位并开始执行的累计调用数
	Failures          uint64 // 执行失败的累计调用数（含脚本错误、宿主错误、超时、取消与异常退出）
	MemoryLimitExits  uint64 // 因超出堆预算（workerMemoryExit）退出的 worker 累计次数（Failures 子集）
	AddressSpaceExits uint64 // 因应用虚拟地址空间上限失败（workerAddressSpaceExit）退出的 worker 累计次数（Failures 子集）
}

// WasmRuntimeMetrics 是 Wasm 隔离执行的进程级无标签统计。
type WasmRuntimeMetrics struct {
	Active     int    // 当前已获取槽位并正在执行的调用数（不含排队等待）
	Limit      int    // 并发执行槽位上限
	Executions uint64 // 已获取槽位并开始执行的累计调用数
	Failures   uint64 // 执行失败的累计调用数（含编译/运行错误、超时与取消）
}

// Commit related counters together. A snapshot must never report more
// failures than completed calls, or more limit exits than failures.
type runtimeCounters struct {
	mu     sync.Mutex
	values RuntimeMetrics
}

var processCounters runtimeCounters

func (c *runtimeCounters) startGoja() {
	c.mu.Lock()
	c.values.Goja.Executions++
	c.values.Goja.Active++
	c.mu.Unlock()
}

func (c *runtimeCounters) finishGoja(failure error, exitCode int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	g := &c.values.Goja
	g.Active--
	if failure != nil {
		g.Failures++
		switch exitCode {
		case workerMemoryExit:
			g.MemoryLimitExits++
		case workerAddressSpaceExit:
			g.AddressSpaceExits++
		}
	}
}

func (c *runtimeCounters) startWasm() {
	c.mu.Lock()
	c.values.Wasm.Executions++
	c.values.Wasm.Active++
	c.mu.Unlock()
}

func (c *runtimeCounters) finishWasm(failure error) {
	c.mu.Lock()
	c.values.Wasm.Active--
	if failure != nil {
		c.values.Wasm.Failures++
	}
	c.mu.Unlock()
}

// RuntimeMetricsSnapshot 返回进程级隔离执行统计，排队取消不计入执行数。
func RuntimeMetricsSnapshot() RuntimeMetrics {
	processCounters.mu.Lock()
	v := processCounters.values
	processCounters.mu.Unlock()
	v.GojaAddressSpaceLimitEnabled = workerAddressSpaceLimitEnabled
	v.Goja.Limit = cap(workers.slots)
	v.Wasm.Limit = cap(wasmSlots)
	return v
}
