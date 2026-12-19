//go:build !linux

package extension

// applyWorkerAddressSpaceLimit 在非 Linux 平台保持兼容，不修改地址空间限制。
func applyWorkerAddressSpaceLimit() error {
	return nil
}
