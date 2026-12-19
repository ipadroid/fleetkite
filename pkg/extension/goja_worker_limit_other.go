//go:build !linux

package extension

// workerAddressSpaceLimitEnabled 表示当前平台未启用 Goja worker 虚拟地址空间上限策略。
const workerAddressSpaceLimitEnabled = false

// applyWorkerAddressSpaceLimit 在非 Linux 平台保持兼容，不修改地址空间限制。
func applyWorkerAddressSpaceLimit() error {
	return nil
}
