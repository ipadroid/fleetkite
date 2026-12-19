package extension

import "sync/atomic"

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

type gojaPoolMetrics struct {
	active            atomic.Int64
	executions        atomic.Uint64
	failures          atomic.Uint64
	memoryLimitExits  atomic.Uint64
	addressSpaceExits atomic.Uint64
}

type wasmPoolMetrics struct {
	active     atomic.Int64
	executions atomic.Uint64
	failures   atomic.Uint64
}

var (
	globalGojaMetrics gojaPoolMetrics
	globalWasmMetrics wasmPoolMetrics
)

// RuntimeMetricsSnapshot 返回进程级隔离插件执行统计的值快照。
// 调用无锁且并发安全，返回副本可由调用方自由使用。
func RuntimeMetricsSnapshot() RuntimeMetrics {
	return RuntimeMetrics{
		GojaAddressSpaceLimitEnabled: workerAddressSpaceLimitEnabled,
		Goja: GojaRuntimeMetrics{
			Active:            int(globalGojaMetrics.active.Load()),
			Limit:             cap(workers.slots),
			Executions:        globalGojaMetrics.executions.Load(),
			Failures:          globalGojaMetrics.failures.Load(),
			MemoryLimitExits:  globalGojaMetrics.memoryLimitExits.Load(),
			AddressSpaceExits: globalGojaMetrics.addressSpaceExits.Load(),
		},
		Wasm: WasmRuntimeMetrics{
			Active:     int(globalWasmMetrics.active.Load()),
			Limit:      cap(wasmSlots),
			Executions: globalWasmMetrics.executions.Load(),
			Failures:   globalWasmMetrics.failures.Load(),
		},
	}
}
