# FleetKite 文档索引

从[中文用户手册](../USER_GUIDE.md)或 [English User Guide](../USER_GUIDE.en.md)了解安装后的使用流程、剧本语法与 CLI。待办和暂缓事项登记在 [TODO](../TODO.md)。

## 产品需求

[产品总需求](requirements/REQUIREMENTS.md)汇总当前能力、已知限制与验收状态。专题文档记录各功能的范围和验收细节。

- [桌面连接与首次巡检](requirements/DESKTOP_CONNECTION_ONBOARDING_REQUIREMENTS.md)
- [终端增强](requirements/TERMINAL_ENHANCEMENTS_REQUIREMENTS.md)
- [剧本工作台编辑体验](requirements/PROJECT_EDITOR_REQUIREMENTS.md)
- [多文件任务、角色管理与执行语义](requirements/ROLE_TASKS_AND_EXECUTION_REQUIREMENTS.md)
- [执行引擎缺陷修复与代码整理](requirements/ENGINE_HARDENING_REQUIREMENTS.md)
- [插件系统](requirements/PLUGIN_REQUIREMENTS.md)
- [内置插件重试与写入回执](requirements/CORE_PLUGIN_AUDIT.md#builtin-retry-boundaries)
- [管理类插件写入与重试](requirements/CORE_PLUGIN_AUDIT.md#management-retry-boundaries)
- [文件和定时任务重试保护](requirements/CORE_PLUGIN_AUDIT.md#file-cron-retry-boundaries)
- [异步重试与插件参数校验](requirements/CORE_PLUGIN_AUDIT.md#async-argument-boundaries)
- [插件参数校验与重试终止](requirements/CORE_PLUGIN_AUDIT.md#plugin-argument-retries)
- [文件、等待、断言和交互插件的执行前校验](requirements/CORE_PLUGIN_AUDIT.md#plugin-preflight)
- [内置插件参数契约与后台任务预检](requirements/CORE_PLUGIN_AUDIT.md#builtin-contracts)
- [桌面编排、插件兼容性与项目体检](requirements/DESKTOP_PLUGIN_AUDIT.md)
- [写入结果、按需读取与插件运行指标](requirements/CORE_PLUGIN_AUDIT.md#write-outcomes-and-hostvars)
- [外置插件写入与重试、运行资源回收](requirements/CORE_PLUGIN_AUDIT.md#extension-write-retries)
- [执行器脱敏隔离、异常终态与运行指标](requirements/CORE_PLUGIN_AUDIT.md#runner-policy-metrics)
- [配置与插件仓库拆分、持续负载与故障注入](requirements/CORE_PLUGIN_AUDIT.md#p2-modules-soak)
- [核心执行与插件审计](requirements/CORE_PLUGIN_AUDIT.md)
- [一键安全体检与可控加固](requirements/SECURITY_AUDIT_REQUIREMENTS.md)
- [安全体检插件化与可编辑剧本设计（快速、标准和生产方案）](requirements/SECURITY_AUDIT_PLAYBOOK_DESIGN.md)
- [定时任务中心与结果通知](requirements/SCHEDULED_TASKS_REQUIREMENTS.md)
- [用户文档优化与同步](requirements/USER_DOCUMENTATION_REQUIREMENTS.md)
- [官网与发布流水线](requirements/WEBSITE_REQUIREMENTS.md)

## 使用与开发指南

- [桌面端说明](../wails-app/README.md)
- [外置插件开发与能力指南](guides/PLUGIN_AUTHORING_GUIDE.md)
- [Go / Wasm 插件 SDK](../plugin-sdk/README.md)
- [运维剧本示例](../examples/ops-playbooks/README.md)
- [外部插件示例](../examples/plugins/README.md)
- [官网开发与构建](../website/README.md)

## 历史设计

设计稿按时间排列。当前能力和状态见上方需求文档。

- 2026-09-07 · [桌面端浅色界面设计](design/2026-09-07-wails-modern-clean-ui-spec.md)
- 2026-11-22 · [核心能力改进设计](design/2026-11-22-fleetkite-core-improvements.md)
- 2026-11-22 · [插件 v1 规范草案](design/2026-11-22-plugin-ecosystem-v1.md)
- 2026-11-23 · [Host API v1.5 与文件传输设计](design/2026-11-23-fleetkite-host-api-and-file-transfer.md)
- 2026-11-24 · [插件 v2.0 Wasm 运行时设计](design/2026-11-24-plugin-runtime-v2.md)

## 开发复盘

- [官网开发复盘](retrospectives/WEBSITE_LESSONS.md)
