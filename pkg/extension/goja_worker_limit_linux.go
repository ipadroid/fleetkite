//go:build linux

package extension

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// workerAddressSpaceLimitEnabled 表示当前平台已启用 Goja worker 虚拟地址空间上限策略。
const workerAddressSpaceLimitEnabled = true

// applyWorkerAddressSpaceLimit 仅在已确认是 Goja worker 子进程后、读取任何插件前调用。
// 使用 /proc/self/statm 的第一字段（虚拟地址空间基线，而非第二字段 RSS）加上 512 MiB 余量，
// 通过 RLIMIT_AS 施加额外虚拟地址空间上限，绝不提高继承的软/硬限制。
func applyWorkerAddressSpaceLimit() error {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return fmt.Errorf("read /proc/self/statm: %w", err)
	}
	pageSize := os.Getpagesize()
	if pageSize <= 0 {
		return fmt.Errorf("invalid OS page size: %d", pageSize)
	}
	baseline, err := parseProcStatmVirtualBytes(string(raw), uint64(pageSize))
	if err != nil {
		return fmt.Errorf("parse virtual address space baseline: %w", err)
	}
	var current unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &current); err != nil {
		return fmt.Errorf("get RLIMIT_AS: %w", err)
	}
	newCur, newMax, err := computeAddressSpaceLimit(baseline, current.Cur, current.Max)
	if err != nil {
		return err
	}
	next := unix.Rlimit{Cur: newCur, Max: newMax}
	if next == current {
		return nil
	}
	if err := unix.Setrlimit(unix.RLIMIT_AS, &next); err != nil {
		return fmt.Errorf("set RLIMIT_AS (%d, %d): %w", next.Cur, next.Max, err)
	}
	return nil
}
