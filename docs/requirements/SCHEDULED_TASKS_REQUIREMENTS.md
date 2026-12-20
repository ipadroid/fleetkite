# FleetKite 定时任务中心与结果通知需求

> 入口文档：[产品总需求](REQUIREMENTS.md) · 任务跟踪：[TODO](../../TODO.md)
> 状态：已完成（2026-11-28）

## 1. 背景与目标

当前桌面端的定时执行能力收纳在每个剧本详情的「更多操作 → 自动触发」内，仅支持单项目 1 条固定间隔定时器（1 分钟～7 天），存在以下痛点：

1. 无法配置标准日历周期（例如“每天 02:00”“每周一至周五 09:00”“每月 1 号 03:00”）；
2. 缺乏全局总览视图，无法一眼查看全部已启用的定时任务、下次执行时间与最近执行状态；
3. 同一剧本无法按不同参数（如临时变量 `ExtraVars`、正常执行 vs 预检）创建多条定时任务；
4. 执行完成或出现异常时缺乏主动触达手段（原生系统桌面通知与 IM Webhook 推送）；
5. 后续引入「一键安全体检」等周期性运维能力时，需要统一的定时调度与告警通知底座。

本需求旨在左侧主菜单新增独立的 **「定时任务」** 入口，提供**多定时器管理、图形化标准 5 位 Cron 配置器、可复用加密通知渠道（桌面弹窗 + 常见 IM Webhook）、执行审计双向联动及 Linux `crontab` 导出参考**，并从数据模型上预留多任务类型扩展能力。

---

## 2. 范围与边界

### 2.1 范围内

1. **标准 5 位 Cron 引擎（`sdk/cron`）**：
   - 支持标准 5 位 Linux Cron（`分 时 日 月 周`，按控制端本机时区计算），支持 `*`、`*/n`、`a-b`、`a-b/n`、`a,b,c` 及周日 `0`/`7` 同义。
   - 提供表达式校验、下次触发时间计算（`Next(after)`）、未来 N 次触发预览（默认 5 次）及基础结构化摘要。
   - 不支持秒级 6 位表达式与 `@reboot`；确保与 Linux `crontab` 100% 一致。
2. **多定时任务数据模型与旧定时平滑迁移（`sdk/store`）**：
   - 新增 `scheduled_tasks`、`notification_channels`、`scheduled_task_channels` 三张 SQLite 表，随现有 `.fkbackup` 工作区加密备份自动覆盖。
   - `scheduled_tasks` 采用可扩展的 `target_type` + `target_ref` 设计：
     - 本期支持 `target_type = "playbook"`（关联剧本项目 ID，支持 `check_mode` 与可选 `extra_vars` JSON/YAML 上限 1 MiB）；
     - 预留 `target_type = "security_audit"` 等后续类型，调度框架、列表、通知渠道与执行审计联动无需重构即可接入。
   - 启动迁移：将既有 `project_automation` 表中已开启固定间隔定时（`interval_seconds > 0`）的记录平滑迁移到 `scheduled_tasks`（近似换算为等价 Cron 表达式并保留 `check_mode`），并清零旧字段以避免双调度重复执行；保留 `project_automation.hook_hash` 以继续支持既有本机 Webhook 触发。
   - 删除关联剧本项目时，级联禁用或清理对应 `target_type = "playbook"` 的定时任务，避免悬挂调度。
3. **调度器与防重入/错过策略（`wails-app`）**：
   - 复用现有 32 槽位串行执行队列（`sdk.ExecutionRunner`），每秒检查到期任务。
   - **防重入**：同一 `scheduled_task` 上一次触发的执行若仍在 `queued` 或 `running` 状态，本次到期自动跳过并在 `last_error` / 状态提示中记录原因，避免慢任务占满队列。
   - **错过窗口策略（`misfire_policy`）**：
     - `skip`（默认）：电脑休眠或软件关闭期间错过的触发点不积压重放，自动推进到下一个未来触发点；
     - `run_once`（可选）：软件启动时若检测到已错过触发点，仅补跑一次，随后推进到下一个未来触发点。
   - **手动立即执行**：支持在列表点击「立即执行」独立触发一次，走同一执行与通知链路，但不扰乱原有 Cron 计划节拍。
   - **审计来源可追溯**：`executions` 表新增 `trigger_source`（`manual` / `schedule` / `webhook` / `adhoc`）、`scheduled_task_id`、`scheduled_task_name` 列，历史列表与审计详情显示触发来源，定时任务列表点击上次执行状态可直接跳转到对应审计复盘。
4. **独立通知渠道与结果推送（`sdk/store` + `wails-app`）**：
   - 通知触发条件（每条定时任务独立配置 `notify_policy`）：`none`（不通知）、`on_failure`（仅失败/中断时，默认推荐）、`on_change_or_failure`（存在变更或失败/中断时）、`always`（每次完成时）。
   - 通知方式：
     - **桌面通知**（每条任务独立开关 `notify_desktop`）：发送操作系统原生桌面通知（macOS `osascript` / Linux `notify-send` / Windows PowerShell Toast，静默容错）并同步发出前端事件提示（Toast），后台最小化时亦可感知。
     - **命名 IM Webhook 渠道（可多选复用）**：支持 `feishu`（飞书，可选加签 Secret）、`dingtalk`（钉钉，可选加签 Secret）、`wecom`（企业微信）、`telegram`（Bot Token + Chat ID）、`slack`、`discord`、`custom`（通用 JSON POST + 可选自定义 Header）。
   - **凭据安全与脱敏**：
     - Webhook URL、加签 Secret、Bot Token、自定义 Header 均使用现有 `Store.seal` / `Store.open` AEAD 加密存入 SQLite；
     - 编辑渠道时敏感字段留空保留原值，接口回传脱敏展示（不回传明文 Secret/Token）；
     - 仅允许 `https://`（及本机 `http://127.0.0.1` / `http://localhost` 用于本地测试），拒绝非 HTTP(S) 协议，单次发送超时 10 秒，禁止重定向泄露凭据；
     - 推送摘要仅包含任务名、关联剧本名、执行状态、触发/耗时、成功/变更/失败主机统计与脱敏后的简要失败原因，绝不推送原始任务 stdout/敏感变量。
   - 提供「发送测试通知」能力，配置渠道后可立即验证连通性。
5. **桌面端 UI 交互（`wails-app/frontend`）**：
   - 左侧主导航新增 **「定时任务」**（位于「插件管理」下方、「执行审计」上方），全量接入 `zh` / `en` i18n，视觉风格复用现有全局浅色主题变量。
   - 页面顶部双标签：**「任务列表」** 与 **「通知渠道」**，页顶给出温和说明提示（“定时任务在 FleetKite 运行期间按本机时区触发”）。
   - **图形化 Cron 配置器**：
     - 默认提供直观模式切换：「每小时」「每天」「每周（多选星期）」「每月（选日期）」「每隔 N 分钟/小时」「自定义 Cron（5 位）」；
     - 任何改动均调用后端接口实时校验并展示**人话中文/英文摘要 + 未来 5 次触发时间预览**（确保前后端计算 100% 一致）。
   - **任务列表**：展示任务名、关联剧本、人话周期与小字 Cron、启停开关、下次执行时间、上次执行状态/耗时（可点击直达执行审计）、操作（立即执行 / 复制 Linux `crontab` / 编辑 / 删除，删除使用应用内确认弹窗替代 `window.confirm`）。
   - **剧本详情联动**：剧本「更多操作 → 自动触发」在原页打开定时弹框，锁定当前项目。「管理定时任务与 Webhook」支持原页编辑关联任务和管理本机 Webhook。卡片时钟在已配置任务时定位并高亮该项目的所有任务，否则原页新建。
   - **Linux `crontab` 参考弹窗**：针对剧本类定时任务生成对应的单文件 `fleetkite` CLI `crontab` 命令模板，便于需要 7×24 无人值守的用户结合「导出 CLI 配置」迁移到服务器执行。

### 2.2 范围外（本期不做）

- 不实现 7×24 实时探针（如连续 N 次 Ping 不通、秒级 CPU/内存时序监控、多级告警静默升级）。
- 不新增独立后台守护进程（Daemon）；桌面端退出或系统休眠时不运行，需要 7×24 运行请通过 `crontab` 导出配合单文件 CLI。
- 「一键安全体检」业务本身安排在下一阶段独立实现，本期仅预留 `target_type` 扩展结构。

---

## 3. 验收标准

1. **后端单元与竞态测试**：
   - `sdk/` `go test -race -count=1 ./...` 通过，覆盖：5 位 Cron 解析/边界/闰年/跨年/周日 0&7/非法表达式拒绝、`Next` 与未来 5 次计算、SQLite 新表 CRUD、旧 `project_automation` 固定间隔自动迁移、Webhook 凭据加密存储与编辑留空保留、删除项目级联处理、执行记录来源字段查询、工作区 `.fkbackup` 备份与恢复往返。
   - `wails-app/` `go test -race -count=1 ./...` 通过，覆盖：调度器按 Cron 触发、防重入跳过、错过策略（`skip` 与 `run_once`）、手动立即执行不扰乱下次计划时间、各通知触发条件（`none`/`on_failure`/`on_change_or_failure`/`always`）、各类 IM Webhook（飞书/钉钉加签、企微、Telegram、Slack、Discord、自定义）基于本地 `httptest.Server` 的载荷/签名/超时/脱敏测试及测试通知发送。
2. **前端测试与构建**：
   - Node 22 下 `wails-app/frontend` `npm test`（含 Cron UI 状态转换逻辑测试与全量 `zh`/`en` i18n 键对等校验）与 `npm run build` 全部通过。
   - 无 `window.confirm` / `window.prompt` / `window.alert` 使用。
3. **打包与签名验收**：
   - 合入主工作分支后，使用 Node 22 与 `GOTOOLCHAIN=go1.26.0 wails build` 构建桌面应用，并通过 `codesign --verify --deep --strict wails-app/build/bin/FleetKite.app`。

---

## 4. 状态与验收依据

| 模块 | 状态 | 验收依据 |
| --- | --- | --- |
| 标准 5 位 Cron 引擎与存储/迁移层（`sdk`） | 已完成 | `sdk/cron`、`sdk/store/scheduled_tasks.go`、`sdk/runner.go`、`sdk/store/store.go` 实现零依赖标准 5 位 Cron 解析（含 Vixie OR 语义、周日 `0`/`7`、防夏令时回拨与 5 年上限）、`scheduled_tasks`（预留 `target_type`）/ 加密 `notification_channels`（AEAD `seal`/`open`、编辑留空保值、URL 校验与脱敏）/ `scheduled_task_channels`、`executions` 来源字段、旧 `project_automation` 固定间隔幂等迁移与 `.fkbackup` 备份往返；`cd sdk && GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./...` 全量通过 |
| 桌面调度器、原生通知与 IM Webhook 分发（`wails-app`） | 已完成 | `wails-app/scheduled_tasks.go`、`wails-app/project_automation.go`、`wails-app/notifications.go`、`wails-app/desktop_notify.go` 实现 13 个 Wails 导出方法、防重入跳过、错过策略（`skip`/`run_once`）、手动立即执行不扰动 `next_run`、入队与终态落库同步保护（防极快完成被 `queued` 覆盖）、4 种通知策略、7 种 IM Webhook（飞书/钉钉加签、企微、Telegram、Slack、Discord、Custom，10s 超时、禁重定向、响应与错误脱敏截断）与桌面通知；`cd wails-app && GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./...` 全量通过 |
| 前端定时任务中心、图形化 Cron、通知渠道与联动 UI | 已完成 | `Sidebar.tsx`、`App.tsx`、`ScheduledTasks.tsx`、`CronBuilder.tsx`、`cron-utils.ts`、`ScheduledTaskModal.tsx`、`NotificationChannelModal.tsx`、`CrontabExportModal.tsx`、`ProjectAutomationDialog.tsx`、`History.tsx` 与 `i18n/index.tsx` 实现独立导航、双标签页、6 模式图形化 Cron + 后端未来 5 次预览、应用内确认弹窗（零 `window.confirm`）、Linux `crontab` 复制与剧本/审计双向联动；Node v22.14.0 下 `npm test`（10 套件含 `test-cron.mjs` 与 1466 对 `zh`/`en` 校验）、`npm run build`、`GOTOOLCHAIN=go1.26.0 wails build` 与 `codesign --verify --deep --strict wails-app/build/bin/FleetKite.app` 全部通过（打包桌面端实机点击视觉未在本轮运行） |
