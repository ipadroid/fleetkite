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

// computeAddressSpaceLimit 根据虚拟地址空间基线、余量与当前继承的 RLIMIT_AS
// 软/硬限制计算新的限制值。
//   - 若基线为 0 或基线 + 余量发生 uint64 溢出，或结果等于 unlimited，则返回错误。
//   - 绝不提高已有的软限制（currentCur）或硬限制（currentMax）。
//   - 若计算后的软硬限制与当前完全一致，则 shouldSet 返回 false。
func computeAddressSpaceLimit(baselineBytes, headroomBytes, currentCur, currentMax, unlimited uint64) (newCur, newMax uint64, shouldSet bool, err error) {
	if baselineBytes == 0 {
		return 0, 0, false, errors.New("invalid virtual address space baseline: 0")
	}
	if headroomBytes > math.MaxUint64-baselineBytes {
		return 0, 0, false, errors.New("virtual address space limit overflows uint64")
	}
	target := baselineBytes + headroomBytes
	if target == unlimited {
		return 0, 0, false, errors.New("virtual address space limit equals unlimited")
	}

	minLimit := func(a, b uint64) uint64 {
		if a == unlimited {
			return b
		}
		if b == unlimited {
			return a
		}
		if a < b {
			return a
		}
		return b
	}

	newMax = currentMax
	newCur = minLimit(currentCur, target)
	newCur = minLimit(newCur, newMax)
	if newCur == currentCur && newMax == currentMax {
		return newCur, newMax, false, nil
	}
	return newCur, newMax, true, nil
}
