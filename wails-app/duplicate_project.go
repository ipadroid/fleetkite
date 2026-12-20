package main

import "fmt"

// DuplicateProject 复制已保存的普通项目（含配置、私有角色/任务文件、插件锁与 bundle 资源），
// 返回新建项目的 ID。english 为 true 时使用英文 Copy 后缀递增命名，否则使用中文副本后缀。
func (a *App) DuplicateProject(projectID int64, english bool) (int64, error) {
	if a.sdk == nil {
		return 0, fmt.Errorf("SDK not initialized")
	}
	return a.sdk.DuplicateProject(projectID, english)
}
