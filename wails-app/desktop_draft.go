package main

import (
	"slices"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// ValidateDesktopDraft 校验桌面端编辑器中的 playbook、tasks 或 task YAML 草稿。
// 该方法不执行命令、不读取角色或外部插件文件，也不会在错误中回显敏感值。
func (a *App) ValidateDesktopDraft(kind, source string) error {
	return config.ValidateDraftDocument(kind, source)
}

// DesktopLocalPlugins 返回当前注册表中所有支持 connection: local 的内置插件名称（按字典序排列）。
func (a *App) DesktopLocalPlugins() []string {
	snapshot := plugin.SnapshotRegistry()
	names := make([]string, 0, len(snapshot))
	for name, p := range snapshot {
		if plugin.SupportsLocalMode(p) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
