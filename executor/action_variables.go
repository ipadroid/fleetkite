package executor

import (
	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// actionVariables 递归扫描任务参数以及全局/任务 become 字段中的 hostvars 引用，
// 尽量按字面量主机集合按需读取快照；动态、混合或不确定场景回退为完整 hostvars。
func (tr *TaskRunner) actionVariables(task config.Task, vs *plugin.VariableStore, debug bool) (map[string]any, plugin.LoggingVariables, bool) {
	global := tr.config.Global
	return vs.ActionVariablesForArgs(debug, task.Args,
		task.BecomeMethod, task.BecomeUser, task.BecomePassword,
		global.BecomeMethod, global.BecomeUser, global.BecomePassword)
}
