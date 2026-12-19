package extension

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// workerAddressSpaceHeadroom 是在 Goja worker 进程启动基线虚拟地址空间（非 RSS）
// 之上额外预留的虚拟地址空间余量。
// 之所以采用「基线 + 512 MiB」而非固定值，是因为 Go 运行时（以及 -race 检测器）
// 在启动时已预留了大量虚拟地址空间；该限制与基于堆采样的 workerHeapBudget 相互独立。
const workerAddressSpaceHeadroom uint64 = 512 << 20

// parseProcStatmVirtualBytes 解析 /proc/self/statm 的第一字段（虚拟地址空间总页数，
// 即 VmSize，而非第二字段 RSS 常驻内存页数），并安全转换为字节数。
func parseProcStatmVirtualBytes(statm string, pageSize uint64) (uint64, error) {
	if pageSize == 0 {
		return 0, errors.New("invalid page size: 0")
	}
	fields := strings.Fields(statm)
	if len(fields) == 0 {
		return 0, errors.New("empty /proc/self/statm")
	}
	pages, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse /proc/self/statm virtual pages: %w", err)
	}
	if pages == 0 {
		return 0, errors.New("invalid virtual address space baseline: 0 pages")
	}
	if pages > math.MaxUint64/pageSize {
		return 0, errors.New("virtual address space baseline overflows uint64")
	}
	return pages * pageSize, nil
}

// Lower both RLIMIT_AS limits. Neither an inherited ceiling nor a stricter
// existing soft limit may be raised. Linux represents infinity as MaxUint64.
func computeAddressSpaceLimit(baseline, cur, hard uint64) (uint64, uint64, error) {
	if baseline == 0 || baseline >= math.MaxUint64-workerAddressSpaceHeadroom {
		return 0, 0, errors.New("invalid virtual address space baseline")
	}
	hard = min(hard, baseline+workerAddressSpaceHeadroom)
	return min(cur, hard), hard, nil
}
