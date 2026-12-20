# FleetKite 产品需求文档

> 状态：现行需求汇总（2026-11-24）。本文描述 FleetKite **当前有效**的产品需求、能力边界与特性状态。
>
> 配套文档：
> - [文档索引](../README.md)
> - [用户手册](../../USER_GUIDE.md)：CLI 参数、插件参数、模板语法与故障排查的逐条说明。
> - [外置插件从零开发与能力指南](../guides/PLUGIN_AUTHORING_GUIDE.md)：JS（Goja）与 Go/Wasm（WASI）从零上手教程与全部宿主能力参考。
> - [插件系统需求](PLUGIN_REQUIREMENTS.md)：插件包、权限、Host API 与 Wasm 运行时的完整规范（本文不重复）。
> - [Go 插件 SDK](../../plugin-sdk/README.md)：Wasm 插件的构建与试用步骤。
> - [社区插件样例](../../examples/plugins/README.md)：可运行的 v1/v1.5 插件与 Host API 实战。
> - [官网与发布流水线需求](WEBSITE_REQUIREMENTS.md)：`website/` 官网、双语文档站与 GitHub Actions 发布流水线。

---

## 1. 文档定位

### 1.1 目的

本文是 FleetKite 的**需求主文档**，回答三个问题：

1. FleetKite 是什么、面向谁、解决什么问题；
2. 需求如何按使用形态（CLI / 桌面端 / 团队 Web 控制台）划分，各自的能力与边界在哪里；
3. 截至当前，哪些特性**已经完成**、哪些**仍在开发**、哪些**未完成或已暂缓**。

### 1.2 与其它文档的分工

| 文档 | 职责 | 与本文的关系 |
| --- | --- | --- |
| `README.md` | 项目入口、构建与快速开始 | 摘要，细节指向本文与用户手册 |
| `USER_GUIDE.md` | CLI 与插件的逐条操作说明 | 本文定义"要什么"，手册定义"怎么用" |
| `docs/requirements/PLUGIN_REQUIREMENTS.md` | 插件系统专文（Manifest、权限、Host API、Wasm 运行时） | 本文只描述插件体系的产品定位，细则全部链接到专文 |
| `docs/design/` | 历轮设计草案与验收记录 | 历史依据，不是现行需求的唯一出处 |
| `examples/` | 剧本库、回归套件、插件样例 | 需求的可执行验证物 |

### 1.3 证据口径

本文的"已完成"结论以**仓库中的实现与已记录的验收结果**为准，包括：

- `cmd/`、`config/`、`executor/`、`pkg/`、`plugins/` 根模块实现；
- `sdk/`、`wails-app/`、`plugin-sdk/` 三个独立 Go 模块实现；
- `docs/design/` 中已完成的验收记录；
- `examples/cli-tests/`、`examples/ops-playbooks/`、`examples/plugins/`、`examples/desktop-plugin-tests/` 中的可执行套件。

未在代码或验收记录中找到证据的能力，一律不写成"已完成"。实现细节以代码为准；本文与代码冲突时，以代码为准并同步修订本文。

---

## 2. 产品定位

### 2.1 一句话定义

FleetKite 是一个用 Go 编写的 **SSH 自动化运维工具**：它读取 YAML 或 JSON 剧本，在远程 Linux 主机上执行任务，**不需要在被控端安装常驻 Agent**。

### 2.2 目标用户与核心场景

| 用户 | 典型场景 | 现有入口 |
| --- | --- | --- |
| 运维工程师 | 批量巡检、安全基线、应用发布、跨发行版装机、容灾回滚、滚动轮转维护 | CLI + 剧本库；桌面端 |
| 平台 / SRE 团队 | 资产管理、凭据治理、执行审计、可复用插件 | 桌面端 + 团队 Web 控制台 |
| 自动化集成方 | 把校验、诊断、模板生成接入既有流水线或 AI 工具 | CLI + MCP stdio 服务 |

### 2.3 设计原则

1. **无 Agent**：控制端通过 SSH 完成全部操作，减少被控端改造与版本维护成本。
2. **最小权限**：主机密钥严格校验、传输白名单、`no_log` 脱敏、插件能力需显式审批。
3. **可预演**：尽可能提供 `--check` 与 `--diff`，让变更在执行前可见。
4. **一致引擎**：CLI、桌面端、团队 Web 共用同一套执行器与插件实现，行为差异只来自编排层。
5. **可离线校验**：`validate` / `inspect` / `schema` / `diagnose` 全部离线完成，不连接主机即可发现配置问题。

### 2.4 与 Ansible 的关系

FleetKite **借鉴** Ansible 的部分概念（inventory、group_vars、host_vars、roles、handlers、become、tags、`serial`、check mode、diff），但**不是 Ansible Playbook 的完整兼容实现**：

- 条件表达式使用 **CEL**，不是 Jinja2 表达式；
- 模板只支持项目实现的变量访问与有限过滤器，不是完整 Jinja2；
- 任务写法固定为 `name` / `type` / `args`，不支持 `actions` 包装；
- `loop`、`until`、`async/poll` 等字段的语义按本项目实现定义。

语法和执行行为的详细对照见[用户手册 · 与 Ansible 的关键差异](../../USER_GUIDE.md#14-与-ansible-的关键差异)。

---

## 3. 范围与边界

### 3.1 范围内

- YAML / JSON 剧本的解析、校验、离线检视与执行；
- SSH 连接、并发调度、分批、标签、委托、提权；
- 变量、事实、注册结果、模板与表达式；
- 文件与配置行管理、模板渲染、归档解压、上传下载；
- 内置插件（命令、服务、包管理、用户、容器、Git 等）；
- 第三方插件体系（Goja v1/v1.5、Wasm v2.0）；
- 桌面端工作台、SSH 终端、SFTP 面板、执行审计；
- 团队 Web 控制台的只读审阅与受控执行；
- MCP stdio 服务、JSON 汇总、HTML 执行报告、执行历史。

### 3.2 范围外（当前不承诺）

| 项 | 说明 |
| --- | --- |
| 完整的 Ansible 兼容 | 不实现 Jinja2 全量语法、Ansible 模块市场、Collection 机制 |
| 常驻 Agent / Push 模式 | 仅 SSH 拉取式连接 |
| Windows / macOS 受控端 | 受控端以 Linux 为主；Windows/macOS 仅作为**控制端**构建目标 |
| 容器化部署 FleetKite 自身 | 发行形态为单个二进制 + 桌面应用 |
| 自动扩缩容与调度编排平台 | 定时、Webhook 触发与执行队列属于规划中的能力（见第 8 章） |
| 在线插件市场 | 插件分发当前以本地目录 / ZIP / 本机缓存为准（见第 8 章） |

### 3.3 环境前提

- 控制端构建：Go **1.25+**；可交叉编译到 macOS / Linux / Windows。
- 桌面端构建：Wails v2 工具链 + Node.js（前端测试需支持 `--experimental-strip-types` 的版本，例如 22.14）。
- 受控端：可 SSH 登录的 Linux 主机，按所用插件具备相应命令与权限；文件传输需 SSH 启用 SFTP；归档需 `tar`/`unzip`；异步需 `bash`、`nohup`、`setsid`、GNU `timeout`。
- 普通任务不依赖远端 Python；仅 HTTP/交互回归素材需要 Python 3。

---

## 4. 使用形态与需求分布

三种形态共用同一执行引擎，需求按形态分配如下。

### 4.1 CLI（主要使用入口）

面向脚本化、流水线与 CI 的命令行入口。

**需求：**

- 显式子命令：`run`、`validate`、`inspect`、`diagnose`、`convert`、`schema`、`templates list|show|render`、`vault encrypt|decrypt`、`plugins install|list|show|lock|trust|revoke`、`mcp`、`version`、`help`。
- 离线优先：`validate` 与 `inspect` 不连接 SSH；`--inline`（仅 `validate`/`inspect`）支持只解析给定文本；`--strict` 把可见的参数问题升级为错误。
- 结构化输出：`--format json`、`--json-summary`、`--report-html`、`--history`（JSONL，`schema_version: 2`）。
- 机器可读退出码：`0` 成功、`1` 执行失败、`2` 用法或输入不合法、`3` 无匹配主机、`4` 结果写出失败、`130` 取消。
- 变量覆盖：`--extra-vars`/`-e`/`--var-file` 可重复，按命令行顺序覆盖；支持 YAML 类型的 `key=value`、JSON 对象与 `@文件`。
- 选择器：`--tags` / `--skip-tags` / `--limit`（主机过滤）/ `--concurrency` / `--timeout` / `--task-timeout` / `--check` / `--diff`。
- 标准输入与管道：`--config -` 读取 YAML 或 JSON；`run --format json` 只向 stdout 写一个 JSON 结果，日志写 stderr。
- 本机 MCP：以 stdio 子进程方式提供 `fleetkite mcp`，暴露 `describe_cli`、`list_plugins`、`describe_plugin`、`validate_playbook`、`diagnose_execution`、`list_templates`、`prepare_template`。
- 插件目录命令：`plugins list|show` 展示已安装插件与预演能力（已签名包同时展示 `publisher` 公钥指纹）；`plugins install` 支持本地目录与 ZIP；`plugins keygen|sign|verify` 提供本地 Ed25519 签名与验签工作流；`plugins lock` 固定项目依赖；`plugins trust` 交互式审批摘要与作用域；`plugins revoke` 撤销审批。CLI **没有** `plugins unlock`，解除固定通过 `plugins lock` 覆盖或由 SDK 的项目插件切换完成。

**边界：** CLI 本身不提供图形资产库、项目角色与终端；这些能力在桌面端。

### 4.2 桌面端（Wails v2 + React + TypeScript）

面向需要可视化编排、资产管理与交互式排障的个人或小团队。

**需求：**

- **资产管理**：主机与分组（新建/编辑主机统一提供「基本信息 / SSH 代理」双标签与卡片化认证表单，新增主机时可直接配置跳板机或代理并支持按分组预选）、SSH 凭证库、按主机代理配置、档案采集（SSH 采集系统版本/主机名/内核/CPU/内存/块设备/挂载点/网卡与 MAC）、发现资产（授权网段 + 端口扫描，按 IP 与端口去重）、即席命令。
- **剧本工作台**：可视化任务编辑（表格 + 拖拽排序 + 任务抽屉）、YAML 实时语法校验与双向序列化、`block/rescue/always` 嵌套、`include_tasks`/`include_vars`、创建向导（提供「取消」按钮返回工作台且不创建/保存）、YAML/ZIP 导入、导出 CLI 配置包。左侧项目列表采用延伸至页面底部的整块圆角矩形卡片样式，与右侧详情顶部对齐且距顶部和左侧导航留一致间距；中栏标题栏将创建向导入口置于原刷新按钮位置（移除刷新按钮与搜索框右侧无用齿轮），搜索框输入时实时过滤匹配项目（忽略前后空白与大小写）并隐藏不匹配项、清空恢复当前筛选下的全部项目（默认全部），全部/已就绪筛选行右侧放置新建（`+`）与导入 YAML/ZIP 图标按钮（移除原三行大按钮并保留悬停提示、键盘操作与无障碍名称）；列表支持通过与终端主机侧栏同款的分栏图标收起与展开：展开时列表头部显示收起按钮、详情区不显示展开按钮；收起时列表连同占宽完全隐藏，有项目详情时在详情标题名称左侧同行显示展开按钮（移除上方「项目 / xxx」面包屑及占位与标题卷轴装饰图标），空或加载态在详情区左上方显示展开按钮，展开后恢复原选中项目与折叠偏好。
- **剧本详情**：详情右上角常显「立即执行」和「差异预检」，自动触发、编辑配置、导出 CLI 配置与删除收纳至带省略号和下箭头的「更多操作」菜单（保留原回调、禁用与删除确认；删除改用应用内确认弹窗替代 `window.confirm`，支持取消/关闭绝不删除、防重复提交、删除后更新列表与选中详情并展示错误提示）。主剧本与项目任务文件在任务编排工作区就地切换可视化与 YAML 模式，使用草稿和显式保存。任务及 Handler 统一调序与行操作，文件在工具栏内按路径搜索切换，变量按剧本与 Play 作用域编辑，项目角色与素材目录归入项目资料，目标详情归入概览执行配置。导入和手工创建项目统一显示项目角色，详见[剧本工作台编辑体验](PROJECT_EDITOR_REQUIREMENTS.md)。任务编排默认折叠执行目标、主机清单、角色和变量配置，折叠行显示当前 Play 的目标及命中主机数、角色和变量数。概览将执行配置摘要和当前剧本最近 50 次执行的统计并排，下面内嵌审计复盘；执行卡片将「尝试 X 台」与「OK/Changed」两行统计移至卡片头部项目名与右侧状态操作之间（兼顾实时与历史回看、窄宽平稳换行并保留原条件与数据）。确认执行或差异预检后直接在内嵌区域跟踪本次执行，完成后在原位查看结果。YAML 编辑区提供格式化草稿和手动语法及结构校验。
- **角色管理**：公共角色与项目角色、包内角色、复制到项目、随导出迁移。 Tasks、Vars、Handlers 和 Templates 共用剧本工作台的可搜索文件选择器，详见[角色多文件管理](ROLE_TASKS_AND_EXECUTION_REQUIREMENTS.md#24-角色管理页全-4-类目录多文件支持方案-a)。左侧角色列表以整块圆角卡片包住头部、搜索、公共角色与项目角色列表，底边对齐右侧详情区底边；中栏与右侧详情采用与剧本工作台一致的顶部留白；新建角色按钮仅显示 `+` 图标并保留可访问名称与提示；详情区顶部「保存」、任务列表说明、任务/处理器行「编辑」与各标签页「添加任务」「填入示例」全部接入中英文 i18n；支持通过与终端主机侧栏同款的分栏图标收起与展开：展开时列表头部显示收起按钮、详情区不显示展开按钮；收起时列表连同占宽完全隐藏，有角色详情时在详情标题名称左侧同行显示展开按钮（移除按钮独立行与标题面具装饰图标），空或加载态在详情区左上方显示展开按钮，展开后恢复原选中角色与折叠偏好。
- **插件管理**：目录/ZIP 安装、按摘要审批能力与作用域、版本升级与项目切换、Manifest 驱动的任务表单与示例填充；页面色彩、文字层级、状态徽章与选中/焦点样式复用全局浅色主题变量，与桌面端整体视觉一致（详见[插件系统需求](PLUGIN_REQUIREMENTS.md)）。
- **SSH 终端**：多标签会话、分组树搜索（搜索框右侧 `+` 复用新建分组弹窗、保留空分组展示、右键分组名称复用添加主机并默认勾选当前分组）、顶栏合并式连接/断开状态按钮、[标签内左右与上下嵌套分屏、活跃窗格高亮、最大化还原、独立关闭与顶部 `+` 默认页](TERMINAL_ENHANCEMENTS_REQUIREMENTS.md#7a-终端标签内嵌套分屏与默认页)、外观设置（4 套高区分度配色主题、字体选择、字号滑块与状态栏 `−/+` 双向联动、文字/背景原生取色器与十六进制输入、低对比度自定义配色原色渲染与实时刷新生效）、"在浏览器打开"、底栏命令输入与广播发送（回车/发送按钮复用广播目标逻辑、支持输入历史、[广播会话全选](TERMINAL_ENHANCEMENTS_REQUIREMENTS.md#7b-广播输入会话全选)）、快捷指令库（支持单条/多选一键生成剧本草稿）、自动应答（应用内弹窗确认开关、规则命中通知；发送文本/凭据规则仅在远端程序停在提示行静默等待输入时触发，屏蔽滚动输出与用户命令行回显防误触发）、关联剧本快捷执行面板（按当前终端主机/广播主机自动匹配已有剧本，支持差异预检、执行与内嵌迷你实时进度、旧交互剧本一键迁移到指令库）、SSH 跳板/代理、SFTP 非阻塞异步文件面板（文件与目录异步上传/下载、拖放、实时百分比/大小/速率进度条、随时取消、下载期间目录浏览不卡顿、失败后续传、新建目录、重命名和删除普通文件或空目录、工具栏活跃角标与 Toast 通知）、SSH 诊断（失败阶段与原始错误）；第 1–3 梯队增强需求（交互宏/登录脚本、选中即复制与右键菜单、KeepAlive 与自动重连（含首次 TCP 路由暂不可达的有限重试）、会话日志录制导出、关键词高亮、SFTP 跟随目录与在线编辑（Bash 会话完整路径上报、手动浏览后再次同步、串行请求与失败重试）、标签管理、统一快速启动器/临时快速连接、资源监控条、URL 点击与 ZMODEM `rz`/`sz`）详见[终端增强需求](TERMINAL_ENHANCEMENTS_REQUIREMENTS.md)。
- **执行审计**：按项目和状态查询完整执行历史，列表默认每页 50 条。项目下拉框列出实际项目，全部项目视图包含即席命令记录。切换项目或状态回到第一页，统计按项目汇总。列表项目名称和「审计」按钮使用纯文字。支持逐主机任务事件、差异、主机进展、失败主机直连终端、离线 HTML 执行记录和异常退出复盘。日志区分清单候选数与实际尝试数，实时控制台及复盘展示脱敏后的执行失败原因，包括连接前的插件审批错误。
- **全局配置**：SSH 凭据、全局提权、执行调度和工作空间在[同一卡片内通过四个标签页切换](#desktop-global-settings-tabs)，默认显示 SSH 凭据。全局保存按钮与卡片右侧对齐。FleetKite Vault 在下方提供独立操作。
- **数据与迁移**：加密工作区备份（`.fkbackup`）、独立目录恢复、`FLEETKITE_DATA_DIR` 切换、跨机器项目 ZIP 迁移。工作区备份包含 SQLite、受管素材、项目 YAML 副本、终端录制以及[插件安装包和审批](PLUGIN_REQUIREMENTS.md#33-本机信任文件-trustjson)。恢复须重建公共角色本地路径，避免读写原目录。

- **运行临时变量**：运行和预演可填写一个 YAML/JSON 对象，变量经同一执行器的 `ExtraVars` 覆盖同名剧本变量。上限 1 MiB。
- **一键安全体检与可控加固**：左侧独立菜单「安全体检」支持对最多 32 台 Linux 主机执行 8 项无 Agent 只读安全与健康基线扫描（SSH 配置、爆破态势、公网高危端口、防火墙/Fail2ban、高权限账号、计划任务与进程初筛、磁盘/内存/负载、待装安全更新），输出 0–100 评分与红/黄/蓝/绿风险报告、离线 HTML 导出、防锁死安全加固剧本一键生成（先预检再执行），支持工作区级基线规则配置（检查项开关、公网端口白名单、自定义阈值）、查看只读采集脚本、一键另存为标准巡检剧本并支持在安全体检与定时任务中直接运行自定义巡检剧本产出完整评分报告与 IM 告警；完整规范见 [一键安全体检与可控加固需求](SECURITY_AUDIT_REQUIREMENTS.md)。
- **可编辑只读体检方案**支持快速八项、标准十六项和生产二十四项。生产模板新增八项默认关闭，启用时限定采集目标，按适用范围评分。固定版本、用户自定义判定、权限和迁移流程见[插件化与可编辑剧本设计](SECURITY_AUDIT_PLAYBOOK_DESIGN.md)。
- **定时任务中心与结果通知**：左侧独立菜单「定时任务」支持多定时器、图形化标准 5 位 Cron 配置与未来 5 次预览、防重入与错过策略、加密保存的 IM Webhook（飞书/钉钉/企微/Telegram/Slack/Discord/自定义）与原生桌面通知、执行审计双向联动及 Linux `crontab` 导出参考，并预留多 `target_type` 扩展以对接后续一键安全体检；完整规范见 [定时任务中心与结果通知需求](SCHEDULED_TASKS_REQUIREMENTS.md)。
- **自动触发与队列**：桌面运行时，手动剧本、定时任务和本机 Webhook 共用串行队列，最多等待 32 个任务。本机 Webhook 仅监听 `127.0.0.1`，以单项目 Bearer 令牌接受无请求体的 POST。应用退出后待执行队列不自动重放。
- **连接与转发**：通过桌面资产运行的剧本和即席命令继承该资产的代理。端口转发规则随主机保存，新标签读取已保存定义，监听器和流量计数仍归会话管理。

**边界：** 桌面端复用同一执行器与插件实现；CLI 真机回归通过不等于桌面交互验收，桌面另有回归套件 `examples/desktop-plugin-tests/`。桌面端**没有**内嵌的团队 Web 控制台入口——团队控制台是独立服务（见 4.3），两端可指向同一工作区，桌面用 `FLEETKITE_DATA_DIR`，Web 服务用 `-data-dir`。

### 4.3 团队 Web 控制台（`sdk/cmd/fleetkite-web`）

面向需要在浏览器中审阅执行记录、并按角色授权运行项目的团队。

**需求：**

- 管理员为每位用户生成随机访问令牌，授权文件只保存令牌的 **SHA-256 十六进制摘要**；用户登录时输入原始令牌，服务端用常量时间比较比对摘要。
- 角色模型：`viewer` 可查看授权项目的历史、逐主机进展、失败事件与日志并下载 HTML 执行记录；`operator` 额外可预演与运行授权项目。
- 授权粒度：`projects` 列表控制可见项目；项目授权覆盖其执行范围（引用的角色、素材与资产）。
- 凭据归服务端：SSH 凭据由服务端 SDK 持有，浏览器不接触私钥或口令。
- 审计留痕：运行请求、开始、结束、拒绝与执行记录下载写入数据目录的 `web-audit.jsonl`（`run_requested`、`run_started`、`run_finished`、`run_rejected`、`download_report`）；审计写入失败时拒绝执行。
- 并发策略：全局只允许 **1 个团队运行**，冲突时返回 `409` 拒绝（**不是排队**）。
- 部署形态：默认监听 `127.0.0.1:8080`；对外监听必须同时提供 `-tls-cert` 与 `-tls-key`；数据与授权分离管理（`-data-dir`、`-grants`）；响应带 `no-store`、严格 CSP 等安全头。

**边界：** 当前只有 `viewer` / `operator` 两级角色，扩展点（更多角色、自助管理、在线插件分发）暂缓。

---

## 5. 功能需求（与形态无关的核心语义）

### 5.1 剧本与清单模型

- 顶层对象包含 `concurrency`、`global`（连接默认值）、`vars`、`servers`、`inventory`、`plays`。
- 主机来源两种：`servers`（逐台声明）与 `inventory`（分组声明）。连接字段回退顺序为：主机值 → 所属组 → `inventory.all.vars` → `global.default_*` → `root`/端口 `22`。
- `hosts` 支持 `all`/`*`、组名、具体 IP、`web,db` 并集、IP 范围 `192.0.2.10-12`；组可引用其它组，循环引用在校验期失败。
- 分组按名称字典序覆盖，同名冲突由 `validate --strict` 提示。
- `concurrency` 未设或非正时默认 5；`-concurrency` 的正整数覆盖它。任务顺序在单主机单 Play 内保持一致，不同主机并发。
- `serial` 支持整数、百分比字符串与列表，用于分批维护。

### 5.2 变量、事实与模板

- 变量层级：全局与角色变量 → `group_vars/all` → 所属组与组文件 → `host_vars/<主机>.yml` → 主机内联变量 → Play 变量 → CLI 覆盖项。
- 变量存储按主机、按 Play 建立；前一个 Play 的 `set_fact`/`register` 不自动传入下一个 Play。跨 Play 读取需显式 `set_fact` 且 `cacheable: true`，并通过 `hostvars[...]` 访问；缓存不跨运行，`no_log` 任务与已识别凭据不发布。
- 事实：`setup` 收集 OS、CPU、内存、挂载与网络事实，键使用 `fleetkite_` 前缀（如 `fleetkite_os_family`、`fleetkite_processor_vcpus`、`fleetkite_memtotal_mb`、`fleetkite_default_ipv4.address`）。
- 注册结果：统一含 `status`、`msg` 与插件数据字段；`shell` 提供 `rc`/`stdout`/`stdout_lines`，`expect` 使用 `output`。字段直接访问（`probe.rc`），不做 `data.` 包装。
- 模板：`{{variable}}`、`{{object.field}}`、`{{items[0]}}`；过滤器限于 `default`、`upper`、`lower`、`trim`、`int`、`string`、`bool`、`replace`、`dirname`、`basename`、`first`、`last` 及部分 `map`/`json_query`。
- 表达式：任务条件使用 CEL，通常无需 `{{ }}`。
- 模板引擎可选：`template` 默认使用既有插值；`engine: gotmpl` 启用 Go 模板（`{{ if .enabled }}`、`{{ range .items }}`、自定义 `delimiters`），缺键报错、敏感字段默认遮蔽。

### 5.3 任务执行控制

- 条件与循环：`when` 支持表达式、布尔值或条件列表（全部满足）；`loop` 支持列表、索引循环（`loop_control.indexed_items`）与字典循环。
- 结果判定：`changed_when`、`failed_when` 统一写为字符串表达式；`ignore_errors: true` 允许明确可容忍的失败继续。
- 重试：`until` + `retries`（总尝试次数，默认 3）+ `delay`（秒，默认 5）。
- 错误恢复：`block` / `rescue` / `always`；`always` 在断网或进程被强杀时不保证远端收尾完成，真实资源需提供可独立重跑的清理。
- 通知与补偿：`notify` 触发 handler，顺序按定义顺序；同步任务可声明 `compensate`，仅返回 `changed` 的任务登记补偿，同主机当前 Play 后续失败时按完成顺序逆序执行；预演与人工取消不触发补偿。
- 标签：`always` 默认执行、`never` 需显式选中、`untagged` 匹配无标签任务；任务块与动态包含的任务继承父标签；`--skip-tags` 优先。
- 提权：`become`、`become_method`（sudo/su）、`become_user`、`become_password`，可在 `global` 设默认并在任务级覆盖。
- `delegate_to` 从清单解析目标并建立 SSH 连接。普通项目的目标限制保留了可委托的清单。
- `run_once` 在每个 `serial` 批次的首台参与主机上执行一次，并共享注册值和事实。
- 异步：`async` 为远端执行时限（秒）、`poll` 为轮询间隔；`poll: 0` 立即返回并在结果中给出 `fleetkite_job_id`、`pid`、`output_file`。`async_status` 接收严格校验后的 `jid` 对同一目标主机 `/tmp/<jid>` 做只读查询（支持 check 模式，可重复查询），完成后返回 `fleetkite_job_id`、`finished=true`、整数 `rc` 与 `stdout`；非零 `rc` 作为数据返回而查询本身成功，且不清理结果目录或终止进程。
- 异步启动回复丢失时应能定位作业；交互式提权需验证目标身份、失败与取消行为。详见 [异步启动回复与交互式提权](ENGINE_HARDENING_REQUIREMENTS.md#67-异步启动回复与交互式提权)。
- 核对变量与结果的一致性、协调批次等待成本和 SSH 取消行为，验收标准见 [核心执行语义与调度回归](ENGINE_HARDENING_REQUIREMENTS.md#66-核心执行语义与调度回归)。
- 有轮询的异步任务在截止时复查完成标记。普通批次使用有界主机 worker，同一个 TaskRunner 支持串行复用。详见 [异步轮询、批次调度与运行资源](ENGINE_HARDENING_REQUIREMENTS.md#65-异步轮询批次调度与运行资源)。
- 本地控制端任务：主机、Play 或任务设置 `connection: local` 即在控制端当前账号下执行；Play 覆盖主机、任务覆盖 Play，块与包含文件继承。
- 执行引擎加固覆盖提权与模板顺序、循环与重试、委托、IPv6、跨 Play 熔断、任务超时和变量性能。桌面同步适配项目选项、任务表单、实时进度与历史回放。详见 [执行引擎缺陷修复与代码整理需求](ENGINE_HARDENING_REQUIREMENTS.md)。
- CLI、SDK 和桌面统一普通任务、补偿及中止事件的统计。已建立多主机调度和事实快照性能基线，并减少模板渲染和 `hostvars` 初始化的重复分配。桌面项目页已按运行表单、编辑状态和项目列表拆分。运行弹窗采用紧凑两列布局，并从剧本和静态依赖提取可互斥多选的执行标签。详见 [后续优化](ENGINE_HARDENING_REQUIREMENTS.md#6-后续优化) 和 [v1 架构评审对照](ENGINE_HARDENING_REQUIREMENTS.md#7-v1-架构评审对照)。

### 5.4 角色与文件包含

- 角色位于剧本目录的 `roles/<名称>/`，入口 `tasks/main.yml`（接受 `main.yaml`），角色任务先于 Play 自身任务加载。
- `include_tasks` 引入任务数组，`include_vars` 引入变量映射，`include_role` 动态按需引入角色（支持 `tasks_from`、`vars_from`、`handlers_from`、`when`、`loop`），三者是执行器处理的特殊任务类型。
- 相对路径基准：剧本中的角色与包含相对剧本文件目录（普通桌面项目优先查项目私有目录再回退全局工作区）；角色内 `include_tasks`/`include_vars` 优先相对 `tasks/`/`vars/` 或当前任务文件目录并回退兼容角色根目录；角色素材（`template.src`/`transfer_file.local_path`/本地 `unarchive.src`）仍相对角色根目录；`-json` 直接输入配置中的本地路径相对当前工作目录。
- Play 默认启用 `gather_facts: true`（在 `roles` 与 `tasks` 之前自动执行只读 `setup` 采集主机事实），可按 Play 设为 `gather_facts: false` 关闭。详细设计与桌面端多文件管理规范见 [多文件任务、角色管理与执行语义增强需求](ROLE_TASKS_AND_EXECUTION_REQUIREMENTS.md)。
- 变量文件支持 `.yml` 与 `.yaml`。

### 5.5 文件与传输

- `file`（directory/touch/file/absent）、`stat`（含 `get_checksum`/`get_md5`）、`lineinfile`（regexp 替换、`state: absent`、`backup`、`insertbefore/insertafter`）、`template`、`transfer_file`、`unarchive`（`creates` 作为跳过条件）、`get_url`（`checksum: sha256:...`，不匹配则不替换原文件）。
- 提权文件操作：`template`、`transfer_file`、`lineinfile`、`file` 支持 `sudo` 切换账户，以及系统允许的非交互 `su`；密码式 sudo 切换到非 root 需要系统允许复用认证时间戳；`su` 文件任务仅支持无需输入密码的策略。
- 传输边界：`global.transfer_security.max_file_size`（默认 100MB）与 `allowed_directories`；远端路径必须绝对且禁止 `..`；拒绝符号链接与目标硬链接；父目录由 root 或实际执行账户控制。该设置约束文件传输，**不是**对任意 `shell` 的沙箱。
- 递归上传：`transfer_file` 的 `recursive: true` 需源目录在工作区内；支持 `exclude`；`compression: gzip` 以单 SSH 会话发送 gzip 归档（需 `bash`、GNU `tar`、`gzip`），默认 `none`；逐文件原子替换，保留空目录与目的端其他文件。
- 差异展示：`-diff` 只对支持差异的文件操作生效，不代表所有插件都能提供差异。

### 5.6 内置插件能力

当前注册 **27 个内置插件**（`fleetkite plugins list` 可见），另有两个执行器特殊任务类型 `include_tasks`、`include_vars`：

| 类别 | 插件 |
| --- | --- |
| 命令与流程 | `shell`、`expect`、`assert`、`debug`、`fail`、`set_fact`、`async_status` |
| 系统 | `setup`、`service`、`systemd`、`user`、`cron`、`wait_for`、`http` |
| 软件包 | `apt`、`yum`、`dnf` |
| 文件 | `file`、`stat`、`lineinfile`、`transfer_file`、`template`、`unarchive`、`get_url` |
| 部署 | `git`、`docker`、`podman` |

预演（check mode）能力按插件声明：`file`、`template`、`transfer_file`、`lineinfile`、`unarchive`、`get_url`、`apt`、`yum`、`dnf`、`service`、`cron` 支持只读探测或变更预测；`setup`/`stat`/`wait_for`/`async_status`/`debug`/`assert`/`set_fact`/`fail` 保留读取或流程语义（断言与 fail 仍可能让预演失败）；`shell`、`expect`、`git`、`systemd`、`docker`、`podman`、`user` 在预演中跳过。

> 文档口径提示：`examples/*/README.md` 中的"24 个内置插件"是旧口径，现行实现为 27 个（新增 `dnf` 与 `async_status`）。以 `fleetkite plugins list` 为准。

### 5.7 连接与凭据安全

- 认证：SSH 私钥或密码；私钥路径支持 `~/` 与 `${VAR}`，相对路径从剧本目录解析，未知环境变量报错；私钥口令支持 Vault 密文；可显式启用本机 SSH Agent（macOS / Linux 读取 `SSH_AUTH_SOCK`）。
- 主机密钥：`strict_host_key_check` 默认开启，未知或变更的主机密钥拒绝连接；非默认端口使用 `[主机]:端口` 条目。
- 跳板：`global.proxy_jump` 按配置顺序建立隧道，每跳独立凭据并各自校验主机密钥；目标主机可用 `null` 关闭继承。
- Vault：CLI 从环境变量 `FLEETKITE_VAULT_PASS` 读取口令；桌面端支持[全局配置中的 Vault 口令与加密工具](#desktop-vault)。密文形如 `$FLEETKITEVAULT$...`，可放入 `global.default_password` 或普通变量；`vault encrypt|decrypt -` 按原始字节读写 stdin。
- 敏感信息：`no_log: true` 隐藏任务及嵌套任务的日志、错误与差异，`diff: false` 仅隐藏差异；已知敏感值自动脱敏，未知业务秘密必须显式 `no_log`。
- 桌面端凭据：口令与私钥路径存入数据库（加密），编辑时留空保留原值；代理密码加密保存；试连用本机 `known_hosts` 校验主机身份。

### 5.8 检查、输出与诊断

- `schema --format json`：命令、示例、执行选项、任务通用字段与退出码。
- `plugins list|show`：参数类型、必填项、默认值、可选值、预检能力与可校验示例。
- `inspect`：按 Play 显示匹配目标与可见任务，并提示预演会跳过的任务、缺失的注册变量与运行期才展开的包含文件。
- `diagnose --input summary.json`：对汇总或 JSONL 历史给出可核对的故障分类与检查建议。
- `templates list|show|render`：生成待审阅的固定模板草稿（内置 `facts`、`file-stat` 两个只读模板），仅供审阅，不直接执行；渲染要求显式的单播 IP 或回环地址，不接受主机名。
- 产物：逐主机结果、连接失败统计、任务状态与耗时；JSON 汇总与 HTML 报告共用同一数据；历史按 JSONL 追加。

### 5.9 插件系统（概述）

- [内置插件重试与写入回执](CORE_PLUGIN_AUDIT.md#builtin-retry-boundaries)规定同步命令、容器变更与文件提交后的停止条件和轮询兼容性。
- [管理类插件写入与重试](CORE_PLUGIN_AUDIT.md#management-retry-boundaries)规定写前查询、变更命令失败和多步骤部分完成时的行为。
- [文件和定时任务重试保护](CORE_PLUGIN_AUDIT.md#file-cron-retry-boundaries)说明行编辑、解压、定时任务及外置文件操作的重试边界。
- [异步重试与插件参数校验](CORE_PLUGIN_AUDIT.md#async-argument-boundaries)说明异步启动与只读重试的分工、失败注册和参数迁移。
- [插件参数校验与重试终止](CORE_PLUGIN_AUDIT.md#plugin-argument-retries)说明参数错误停止重试的条件、兼容性与离线校验。
- [文件、等待、断言和交互插件的执行前校验](CORE_PLUGIN_AUDIT.md#plugin-preflight)说明五个内置插件的输入约束与验收结果。
- [内置插件参数契约与后台任务预检](CORE_PLUGIN_AUDIT.md#builtin-contracts)说明交互参数、后台启动、HTTP 数值和事实变量校验的边界。
- [桌面图形化编排与插件契约审查](DESKTOP_PLUGIN_AUDIT.md)记录桌面编辑与实际执行的差异、版本锁、敏感参数摘要，以及[项目保存冲突保护、离线体检和升级检查](DESKTOP_PLUGIN_AUDIT.md#项目变更保护与离线预检)。
- [写入结果、按需读取与插件运行指标](CORE_PLUGIN_AUDIT.md#write-outcomes-and-hostvars)规定外置插件及内置 HTTP 写入结果不明时的停止条件、动作和 CEL 主机变量取值范围、进程级统计口径。
- [外置插件写入与重试、运行资源回收](CORE_PLUGIN_AUDIT.md#extension-write-retries)规定写入失败时的重试边界、注册变量终态、Linux 工作进程地址空间限制和共享日志作用域释放。
- [执行器脱敏隔离、异常终态与运行指标](CORE_PLUGIN_AUDIT.md#runner-policy-metrics)规定执行器私有规则、条件错误不重放、补偿变量快照和调试指标口径。
- [配置与插件仓库拆分、持续负载与故障注入](CORE_PLUGIN_AUDIT.md#p2-modules-soak)要求保持公开接口和授权快照语义，验证并发取消、写入回执丢失和 SSH 断流后的恢复。
- [运行时资源隔离、容器健康检查与中断恢复、主机变量快照](CORE_PLUGIN_AUDIT.md#runtime-recovery)已完成开发版验收。Goja 使用独立工作进程，Wasm 限制并发实例，容器重建按健康状态提交，跨 Play 变量按需读取副本。
- [插件参数快照与 Goja 编译复用](CORE_PLUGIN_AUDIT.md#plugin-invocation-snapshot)要求执行器与两个运行时使用同一份已校验的参数，每次调用独立检查权限和初始化运行状态。
- [主机选择、连接参数与区间展开](CORE_PLUGIN_AUDIT.md#target-input)规定目标配置的字段校验、SDK 预览与执行一致性和地址展开上限。
- [任务列表、条件求值与脚本异常](CORE_PLUGIN_AUDIT.md#task-expression-boundaries)覆盖动态包含的预检查、条件与缓存的一致性，以及 Goja 异常隔离。
- [主机调度与运行隔离](CORE_PLUGIN_AUDIT.md#run-isolation)覆盖主机变量按需复制、并发调度、运行状态、内置插件能力声明和控制任务计数。
- [执行边界复核](CORE_PLUGIN_AUDIT.md#execution-boundaries)覆盖任务控制字段、批次事实同步和 SSH 拨号容量。
- [内置插件公共逻辑收敛](CORE_PLUGIN_AUDIT.md#shared-plugin-operations)统一远端命令、软件包操作和服务状态判断。
- [Docker / Podman 重建失败恢复](CORE_PLUGIN_AUDIT.md#container-recovery)要求先保留原实例，新实例运行后再清理旧实例。
- [执行器职责与插件生命周期](CORE_PLUGIN_AUDIT.md#action-lifecycle)已完成。批次调度、单次执行、重试和最终状态提交分离，内置动作及外置插件共用限时调用和清理机制。
- [核心执行与插件审计](CORE_PLUGIN_AUDIT.md)记录任务校验、连接隔离、重试结果、插件状态探测、调用限额与取消回收的要求和验收依据。

- 正式执行和预演只校验任务引用的插件。桌面执行前检查显示具体的依赖或审批错误。校验时机见[插件系统需求](PLUGIN_REQUIREMENTS.md#33-本机信任文件-trustjson)。

需求细则见 [插件系统需求](PLUGIN_REQUIREMENTS.md)，本文只保留产品层面的要求：

- 三代包格式并存：**v1**（Goja）、**v1.5**（Goja + Host API 扩展）、**v2.0**（WASI Preview 1 / wazero）。
- 插件包以**内容摘要（SHA-256）**为身份：项目锁文件固定"插件 ID + 版本 + 摘要"，本机信任文件记录"插件 ID + 摘要 → 已批准能力与作用域"；内容变更或升级产生新摘要，必须重新审批。可选根文件 `signature.json`（Ed25519）用于校验发布者签名并公开公钥 SHA-256 指纹 `publisher`，不替代本机审批（详见[插件系统需求](PLUGIN_REQUIREMENTS.md#36-插件签名与发布者身份可选)）。
- 插件只能通过 Core 提供的受控能力访问外部资源：只读事实、固定端点的 HTTP、固定命令档案、按目录与执行身份授权的文件操作、按 unit 授权的服务控制、探针、制品与仓库包、防火墙端口等；插件不能自行访问控制端目录、环境变量、网络端点或任意 SSH 命令。
- v2.0 Wasm 与 v1.5 Goja 共用统一宿主能力调度：无需额外授权即可使用受限日志、包内资产读取、受取消/截止时间约束的宿主等待（`host.sleep`）以及 `host.std.*` 纯运算辅助能力（详见[插件系统需求](PLUGIN_REQUIREMENTS.md#53-wasm-v2fleetkiteiov2)）。
- CLI、SDK、桌面端与 MCP 复用同一份 Manifest 描述、同一套参数校验与同一份审批；`-check` 与 `-diff` 语义与内置插件一致。

### 5.10 非功能需求

| 维度 | 要求 |
| --- | --- |
| 可移植性 | 控制端可构建为 macOS / Linux / Windows 程序；受控端以 Linux 为主 |
| 并发 | 单 Play 内单主机任务串行、跨主机并发；并发数由 `-concurrency` > 剧本 `concurrency` > 桌面全局配置 依次决定 |
| 超时 | CLI `--timeout` 默认 `30s`，用作 SSH 连接时限和动作后备值。任务级 `timeout` 优先，其次是 CLI `--task-timeout` 或桌面启动选项。外置插件的动作仍有 60 秒上限 |
| 取消 | Ctrl+C / SIGTERM 取消调度并关闭活动 SSH 会话；Wasm 任务取消会中断 guest 与受控 Host 调用 |
| 资源上限 | 传输默认 100MB；Wasm 实例内存、载荷、输出与调用次数有硬上限（详见插件专文） |
| 留存 | 桌面执行明细最多 8,000 条事件、差异合计最多 4 MiB、文本日志回看最多 256 KiB，超限在界面提示截断；`no_log` 内容不写入明细 |
| 隔离 | 桌面执行按执行 ID 隔离日志；心跳中断 45 秒后执行审计显示"执行中断"并保留已保存明细 |
| 安全 | 主机密钥严格校验、传输白名单、插件能力显式审批、凭据加密存储、审计日志不写入已批准的 HTTP URL |
| 可测试性 | 三个 Go 模块各自 `go test -race ./...`；前端 `npm test && npm run build`；离线套件无需真实主机 |

### 5.11 验收与测试要求

| 层级 | 载体 | 说明 |
| --- | --- | --- |
| 单元 / 竞态 | 根模块、`sdk/`、`wails-app/` | `go test -race ./...`；根模块不遍历嵌套模块，必须分别验证 |
| 前端 | `wails-app/frontend` | 需要支持 `--experimental-strip-types` 的 Node.js；可用 `FLEETKITE_TEST_CLI` 指向本机 CLI 校验表单生成的任务 |
| 离线套件 | `examples/cli-tests/` | 分组开关、预期失败配置（负例退出码）、dry-run 与标签配置；`scripts/cli-example-runner` 合并私有连接配置 |
| 真机回归 | `scripts/live_cli_test.py` | 需**显式授权**的测试主机；覆盖退出码、信号、Vault、日志脱敏与运行产物 |
| 运维剧本 | `examples/ops-playbooks/` | 巡检、加固、发布、跨发行版装机、容灾回滚、滚动维护六类场景 + 清理剧本 + 一键驱动 |
| 插件真机 | `examples/plugins/verify.py` | 在授权的 Ubuntu 24.04 / Rocky Linux 10 上验证安装、锁定、审批、预演、写入与幂等 |
| 桌面插件回归 | `examples/desktop-plugin-tests/` | 导入测试包 ZIP 后按分组启用用例 |

**约束：** 真机测试不得由普通离线测试或文档校验触发；测试主机须为显式授权且资源隔离；可能损坏系统的用例先克隆虚拟机再执行（见 `AGENTS.md`）。

---

## 6. 已知限制与兼容边界

1. 任务必须写成 `name` / `type` / `args`；`actions` 包装与 `shell_command` 不受支持。
2. 模板不是完整 Jinja2；模板渲染结果通常是字符串，不能依赖 `{{value | int}}` 自动变成整数类型。
3. `validate` 不连接 SSH，也不递归验证运行期包含文件、命令依赖与权限。
4. `-check`、diff、提权与幂等性按插件实现提供；命令类任务可能每次都产生变更；取消不是事务回滚。
5. 跨 Play 变量不自动传递；旧项目若依赖该行为需改为显式 `set_fact` + `cacheable: true`。
6. 同一主机加入多个组时需用校验提示检查同名冲突；动态清单依赖本机脚本与执行权限。
7. `always` 在断网或进程被强杀时不保证远端收尾完成。
8. `poll: 0` 的异步作业可通过 `async_status` 重复查询状态、退出码与输出，但结果目录仍需人工或任务显式清理。
9. Windows 可作为控制端构建目标，但部分本地路径检查仍按 POSIX 规则，文件传输等能力需要单独的平台验证；Windows 受控端不在支持范围。
10. 团队 Web 控制台的授权文件更新后需要重启服务才会生效；团队运行全局并发为 1，冲突时直接拒绝而非排队。
11. 桌面端导出的 CLI 配置默认省略主机清单与全局配置中的连接与提权口令；显式勾选包含口令时以明文写入 YAML。
12. CLI 的 `--inline` 只对 `validate` / `inspect` 生效；`run` 不接受该参数。
13. CLI 没有 `plugins unlock` 子命令；解除项目固定需覆盖 `plugins lock` 或由 SDK 的项目插件切换完成。
14. 桌面端即席命令一次最多 32 台主机、命令长度不超过 8192 字节。

---

### 维护约定

1. 每项新增或变更的需求都在本文对应章节登记。插件需求详见 [插件系统需求](PLUGIN_REQUIREMENTS.md)，本文保留摘要和对应链接。
2. 其他规模较大的需求在 `docs/` 下另写专题需求文档，本文保留摘要和对应链接。
3. 计划中、开发中、未完成或暂缓的需求登记到 [TODO](../../TODO.md)，并链接到对应需求。完成并验证后，同步更新本文第 7 章和适用的专题文档状态，记录验收依据并移除对应待办。
4. 变更既有公开行为（CLI 参数、退出码、剧本语义、插件协议）时，需要同步更新 `README.md`、`USER_GUIDE.md` 与本文件。
5. 真实凭据、密钥、数据库与私有配置不得进入仓库；示例一律使用文档保留 IP（`192.0.2.x`）与合成凭据。
6. 三个 Go 模块分别验证，根模块测试不覆盖嵌套模块。

---

## 7. 特性状态清单

桌面端提供主机清单导入、首次 SSH 连接与只读巡检，以及本地终端。范围和验收条件见 [桌面连接与首次巡检](DESKTOP_CONNECTION_ONBOARDING_REQUIREMENTS.md)。主机清单的选择与拖放入口、资产工具栏的操作分布见 [主机清单导入弹框与资产工具栏](DESKTOP_CONNECTION_ONBOARDING_REQUIREMENTS.md#host-import-entry)。

状态口径：**已完成** = 实现存在且有实现或验收证据；**开发中** = 有部分实现或已排期、尚未完成闭环；**未完成 / 暂缓** = 当前无实现或明确决定暂缓。

<a id="website-and-release"></a>

### 官网与发布流水线

- 仓库根目录提供 `website/` 官网：Next.js 16 + Fumadocs 16 静态导出，中文为默认语言、英文为 `*.en.mdx`，路由带 `/zh` 与 `/en` 前缀，根路径 301 跳转到 `/zh`。站点含首页、下载页与 11 个文档页，内容全部来自本仓库的 README、用户手册与桌面端说明。
- 双语桌面工作台与快速开始使用隔离演示环境的实拍截图，两页开头共用一个 GIF，展示左侧菜单的全部 10 个功能页。见 [文档可读性与界面示例](WEBSITE_REQUIREMENTS.md#desktop-docs-media)。
- 内置插件的参数表由 `website/scripts/gen-plugin-docs.py` 从引擎自身导出，文档参数与实际注册参数不会不一致。
- 两套 GitHub Actions 工作流：桌面端四个构建目标和 CLI 五个目标统一使用发布标签解析出的提交，完成后汇总到 Release 草稿。官网从 `main` 部署至 Cloudflare Pages 项目 `fleetkite`。标签并发、发布权限和资产校验见 [发布流水线要求](WEBSITE_REQUIREMENTS.md#3-发布流水线需求)。
- 桌面端和 CLI 共用仓库根目录的 `VERSION`，本地显示开发版本，正式发布由工作流校验对应的 Git 标签。见 [版本管理](WEBSITE_REQUIREMENTS.md#release-version)。
- 状态：开发中。范围、验收条件与一次性配置步骤见 [官网与发布流水线需求](WEBSITE_REQUIREMENTS.md)。站点构建与浏览器验证通过（双语隔离、站内链接、搜索索引），两套工作流已写好，等待仓库推送后由 CI 实测。

<a id="desktop-vault"></a>

### 桌面全局配置 Vault 口令与加密

- Windows、macOS 和 Linux 桌面端在「全局配置 → FleetKite Vault」设置或清除口令。口令随当前工作区加密保存，立即生效，优先于启动环境中的 `FLEETKITE_VAULT_PASS`。清除后回退到启动环境。界面只回显口令来源。
- 使用当前口令加密输入的明文，生成可复制的 `$FLEETKITEVAULT$...` 密文。加密结果与 CLI 兼容，明文不持久化。
- 状态：已完成。macOS 和 Ubuntu 24.04 OrbStack 测试通过口令加密存储、重开工作区恢复、清除回退及密文往返验证。Windows amd64 桌面后端交叉编译通过，未在 Windows 桌面实机点验。前端测试、Node 22 与 Go 1.26.0 的 Wails 构建及 macOS 严格签名校验通过。

<a id="desktop-global-settings-tabs"></a>

### 桌面全局配置标签页

- 四组运行设置在同一卡片内显示。进入页面默认打开 SSH 凭据。切换标签保留未保存的更改，「保存全局配置」提交所有标签的参数，并定位到首个校验失败的输入。
- 保存按钮随卡片宽度调整并保持右侧对齐。中文界面的提权、并发、日志级别和目录文案使用中文标签。
- 提权方式以 `sudo` 和 `su` 两个单选项显示。日志级别下拉框与并发数、超时输入框等高。
- 状态：已完成。通过 1024×768 中文和 1680×913 英文视口的前端交互验证，覆盖单屏布局、按钮对齐、默认标签、键盘切换、跨标签保留输入与保存，以及无效字段定位。macOS WKWebView 验证提权方式的默认值、互斥选择、保存及回显，三项引擎控件实测等高（36 px）。前端测试、Wails 构建和 macOS 严格签名校验通过。

### 7.1 已完成

**CLI 与剧本内核**

- 显式子命令体系（`run`/`validate`/`inspect`/`diagnose`/`convert`/`schema`/`templates`/`vault`/`plugins`/`mcp`）。
- 离线 `validate` / `inspect` / `schema` / `plugins show` / `diagnose`；`--inline`、`--strict`。
- 结构化输出与产物：`--format json`、`--json-summary`、`--report-html`、`--history`（JSONL，`schema_version: 2`）。
- 变量体系：多层作用域、`group_vars`/`host_vars`、`-e`/`--var-file` 覆盖与 YAML 类型解析。
- 事实与跨 Play 缓存：`setup` 事实、`set_fact cacheable`、`hostvars` 同步快照。
- 模板与表达式：既有插值引擎、`engine: gotmpl`、CEL 条件、有限过滤器集。
- 执行控制：`when`、`loop`、`until/retries/delay`、`block/rescue/always`、`notify`/handlers、`compensate`、`tags`、`serial`、`become`、`delegate_to`、`run_once`、`async/poll`、`connection: local`。
- 27 个内置插件 + `include_tasks` / `include_vars` / `include_role`；按插件能力的 check mode 与 diff；Play 默认自动 `gather_facts`（支持 `gather_facts: false` 关闭）。
- 提权文件操作、递归上传与 `compression: gzip` 压缩传输（含实测耗时对比结论）。
- SSH：私钥/密码/Agent/Vault 口令、严格主机密钥校验、多跳跳板、取消与资源清理。
- MCP stdio 服务与 7 个工具；`templates list|render` 待审阅草稿。
- Vault `encrypt`/`decrypt`。

**插件系统**

插件能力的完成状态见 [插件系统需求](PLUGIN_REQUIREMENTS.md#11-特性状态清单)。用户已确认 Wasm 版完成构建。

**桌面端**

- 资产与分组管理、SSH 凭证库、档案 SSH 采集、发现资产、导入导出。
- 剧本工作台：可视化任务编辑、YAML 实时校验与双向序列化、创建向导、`block/rescue/always` 嵌套。
- 角色管理：公共角色、项目角色、包内角色、复制到项目。
- 插件管理：安装、按摘要审批能力与作用域、版本升级与项目切换、Manifest 驱动表单。
- SSH 终端：多标签会话、外观设置、浏览器会话、快捷指令与多步应答、SSH 代理与跳板、端口转发、Agent、SSH 诊断和 SFTP 面板。
- 执行审计：逐主机事件、差异、分页、主机进展、失败主机直连终端、HTML 执行记录、异常退出复盘。
- 加密工作区备份与恢复、`FLEETKITE_DATA_DIR`、导入项目自持素材。工作区备份覆盖补齐与公共角色路径修复已完成。SDK 回归通过旧版归档兼容、SQLite 与凭据往返、插件包及审批作用域、项目 YAML 与终端录制恢复。Wails 回归验证编辑恢复后的角色只写新目录。

**团队 Web**

- `fleetkite-web` 服务：令牌 + SHA-256 摘要授权、`viewer`/`operator` 角色、项目级授权、HTML 执行记录下载、`web-audit.jsonl` 审计。

**测试与文档**

- `examples/cli-tests/`（含 10 个负例）、`examples/ops-playbooks/`（6 类场景 + 清理 + 一键驱动）、`examples/plugins/verify.py`、`examples/desktop-plugin-tests/`。
- `scripts/live_cli_test.py` 真机驱动与 SSH 辅助程序。
- 三个 Go 模块 + 前端测试门禁。

**本轮交付与验收**

| 能力 | 结果 | 证据 |
| --- | --- | --- |
| 桌面运行临时变量 | 已完成 | SDK 本地剧本验证运行变量覆盖同名剧本变量，Wails 测试覆盖格式与大小限制 |
| 终端 SFTP 目录与续传 | 已完成 | Ubuntu 24.04、Rocky 10 验证真实 SFTP 中断续传和目录回读。续传会重新读取并比对已有前缀，目标路径在校验完毕后发布 |
| 资产代理贯通 | 已完成 | Ubuntu 24.04、Rocky 10 验证终端、即席命令、桌面资产剧本走同一个 HTTP CONNECT 代理。SOCKS5 与 HTTPS 使用同一资产拨号入口 |
| 按主机持久转发 | 已完成 | 存储测试覆盖关闭会话管理器、新会话加载、主机隔离与删除 |
| 定时、Webhook、执行队列 | 已完成 | 测试覆盖到期任务有限补跑、令牌拒绝与撤销、有效触发、队列取消及运行 |
| 剧本详情三 Tab 与内嵌复盘 | 已完成 | 1280×800 和 1440×900 浏览器回归覆盖配置默认折叠、切换 Play、按剧本统计及内嵌最新复盘、空历史、移除重复概览、格式化草稿和手动校验。桌面测试验证格式化保留注释和别名，并拒绝无效或多文档 YAML |
| 概览内嵌实时执行与双卡布局 | 已完成 | 两档桌面视口均验证统计卡与配置卡同排。确认执行后，历史列表更新前即可查看本次运行，排队、运行和完成使用同一控制台并保留当前标签。任务编排发起的差异预检也回到概览展示 |
| 执行审计项目筛选与分页 | 已完成 | SQLite 回归验证项目与状态组合查询、每页 50 条及超页回退、超时心跳计为中断。两档桌面视口验证下拉框仅列已有项目、全部视图保留即席命令、项目名称与审计按钮纯文字，以及组合筛选、分页和复盘 |
| 执行失败原因与候选主机日志 | 已完成 | 插件包回归验证未获审批时尝试主机数为 0，日志与审计记录保存失败原因。两档桌面视口验证实时执行和复盘均展示失败原因 |
| 插件引用校验与执行前提示 | 已完成 | SDK 回归覆盖闲置未授权或未安装的关联、已引用插件的预检拦截和动态任务的运行时审批。两档桌面视口验证确认框保留错误与插件管理入口，并支持原位重试 |
| Wasm 宿主 `host.sleep` | 已完成 | `go test ./pkg/extension` 与 `plugin-sdk` `go test ./...` 覆盖边界与畸形输入、取消/超时、SDK 兼容及真实编译 WASI guest 经 `host_call` 的成功与超时/取消路径 |
| Wasm 宿主 `host.std.*` | 已完成 | `go test -count=1 ./pkg/extension` 与 `plugin-sdk` `go test ./...` 覆盖全部 18 个方法与 Goja 回归、畸形/恶意输入边界、per-task bcrypt 与预算隔离及真实编译 WASI guest 经 `host_call` 调用路径 |
| `async_status` 内置插件 | 已完成 | `go test -count=1 ./plugins ./executor` 本地 SSH fixture 覆盖剧本入口与变量渲染、运行中到完成及可重复查询、非零 rc、未知/畸形 jid 拦截、读取错误不伪装、check 模式无写入与旧 `poll > 0` 轮询回归 |
| 插件管理页主题视觉一致性 | 已完成 | `PluginManager.css` 复用 `index.css` 全局浅色主题变量，对齐 `App.css`、资产管理与执行审计页层级，无签名说明改用正文样式；前端 `npm test`、`npm run build` 与 `git diff --check` 通过（实机视觉未在本轮运行验证） |
| 角色管理与剧本工作台中间菜单折叠 | 已完成 | `Roles.tsx`、`Projects.tsx`、`App.css` 与 `i18n/index.tsx` 复用 `IconButton` 的 `hosts` 分栏图标实现中栏收起与展开，并以整块圆角卡片统一两页中栏样式：剧本工作台中间项目栏延伸至页面下方、与右侧详情顶部对齐且距顶部与左侧导航保持一致留白；角色管理整块圆角卡片包裹头部/搜索/公共与项目角色列表且底边对齐右侧详情区，与剧本工作台保持一致顶部留白，新建角色按钮仅展示 `+` 图标并保留可访问名称与提示；收起时中栏及占宽隐藏，有详情时展开按钮位于名称左侧同行，空或加载态仍保留详情区左上方展开按钮，展开恢复原选中项与折叠偏好；Node v22.14.0 下前端 `npm test`、`npm run build` 与 `git diff --check` 通过（桌面端交互视觉未在本轮实机点击验证） |
| 剧本工作台工具栏、执行卡片头部与深色 YAML 编辑器 | 已完成 | `Projects.tsx`、`ExecutionConsoleModal.tsx`、`ActionIcon.tsx`、`ActionIcon.css`、`App.css` 与 `i18n/index.tsx` 完成中栏标题创建向导移位（移除刷新按钮与搜索齿轮）、筛选行右侧 `+` 新建与导入 YAML/ZIP 图标按钮（移除三行大按钮并保留提示/键盘/无障碍名称）、详情右上「立即执行」「差异预检」与「更多操作」下拉菜单、执行卡片头部中间双行主机/状态统计（兼顾实时与历史并支持窄宽换行）及 Playbook YAML 标签页恢复经典深色编辑器；Node v22.14.0 下前端 `npm test`、`npm run build` 与 `git diff --check` 通过（桌面端交互视觉未在本轮实机点击验证） |
| 剧本向导取消、项目删除确认与列表搜索修复 | 已完成 | `PlaybookWizard.tsx` 与 `App.tsx` 新增「取消」按钮直返工作台且不创建保存；`Projects.tsx` 用应用内确认弹窗替代打包 macOS WKWebView 中返回 `false` 的 `window.confirm`，防重复提交并更新列表/选中详情与错误反馈；`projectList.ts` 与 `Projects.tsx` 修复搜索空白裁剪、清空按钮与图标穿透点击；Node v22.14.0 下 `npm test`（含 `test-projects.mjs`）、`npm run build` 与 `wails-app` `go test -count=1 ./...`（含 `TestApp_DeleteProject`）通过（打包后的桌面端实机点击未在本轮运行） |
| 角色管理多语言与按钮文案统一 | 已完成 | `Roles.tsx` 与 `i18n/index.tsx` 将详情区按钮统一改为「保存」（复用 `common.save`）、「添加任务」（`roles.addTask`）、「填入示例」（`roles.fillExample`，英文 `Insert Example`）与行「编辑」（`common.edit`），并纳入任务列表说明（`roles.tasksVisualDesc` / `roles.tasksYamlDesc`）与保存中状态（`roles.saving`），补齐 `zh`/`en` 全量文案且未改动其他页共享键语义；Node v22.14.0 下 `npm test`（含 `test-roles-i18n.mjs` 全量语言键覆盖校验）、`npm run build` 与 `git diff --check` 通过（桌面端实机切换语言渲染未在本轮运行） |
| 终端底栏输入广播、关联剧本、自动应答修复与非阻塞 SFTP | 已完成 | `TerminalWorkspace.tsx`、`TerminalLibrary.tsx`、`TerminalPlaybooks.tsx`、`TerminalFiles.tsx`、`TerminalProxy.tsx`、`terminal_files.go`、`terminal_transfer.go`、`terminal_responses.go`、`terminal_session.go` 与 `terminal-playbooks.ts` 完成底栏命令输入框与广播发送、交互剧本升级为关联剧本快捷执行面板及指令库一键转剧本草稿、移除终端工作区全部 `window.confirm` 修复打包版自动应答无法开启问题并改为静默提示行触发（屏蔽滚动输出与用户命令行回显防误触发，保留 `notify` 滚动监控与命中 Toast 提示）、SFTP 浏览通道持久化复用且后台传输优先采用独立 SSH 连接与 16 并发窗口隔离终端 TCP 队头阻塞（含实时百分比/大小/速率进度条、随时取消与前端 `memo` 渲染隔离）；Node v22.14.0 下 `npm test`（含 1019 对 i18n 校验与新增终端测试）与 `npm run build` 通过；`wails-app` `go test -race -count=1 ./...` 通过（含独立传输连接与连续并发浏览测试）；OrbStack `fleetkite-test-noble` 真机实测 64 MiB SFTP 下载期间并发目录浏览零阻塞，且真实 bash PTY 自动应答触发并回写成功 |
| 终端连接合并按钮、上下分屏与主机/分组管理弹窗优化 | 已完成 | `ActionIcon.tsx`、`TerminalWorkspace.tsx`、`TerminalWorkspace.css`、`terminal-playbooks.ts`、`TerminalInventory.tsx`、`GroupEditor.tsx`、`HostEditor.tsx`、`HostEditor.css`、`SSHProxyForm.tsx`、`Inventory.tsx`、`App.tsx` 与 `i18n/index.tsx` 完成右上角重连/断开合并为连接状态按钮、左右/上下双分屏与可拖拽分隔条及活跃窗格替换状态机、终端左侧搜索栏 `+` 复用新建分组弹窗且展示空分组并右键分组添加主机默认勾选该分组、统一美化新增/编辑主机表单与下拉框样式并将 SSH 代理配置移植到新增主机流程；Node v22.14.0 下 `npm test`（含分屏状态机与 1023 对 i18n 校验）、`npm run build`、`wails build`、`codesign --verify --deep --strict` 与 `git diff --check` 通过 |
| 终端外观主题、字体字号与实时同步修复 | 已完成 | `terminal-appearance.ts`、`terminal-library.ts`、`terminal.ts`、`TerminalAppearanceDialog.tsx`、`TerminalWorkspace.tsx`、`TerminalWorkspace.css` 与 `i18n/index.tsx` 修复终端外观抽屉预览与终端窗口不同步问题：新增终端 `ready` 握手即时同步与 `terminal.refresh` / `requestAnimationFrame` 自适应重排，修复状态栏 `−/+` 与外观预览抽屉字号互相锁死/回弹问题，修复自定义低对比度文字颜色被 `minimumContrastRatio: 4.5` 静默覆盖问题，新增终端字体选择与原生取色器、拉开 4 套主题前景色区分度，并修复窄抽屉右侧裁切 `经典配色` 与 `应用` 按钮问题；Node v22.14.0 `npm test`、`npm run build`、WKWebView 实机界面/样式核验、`wails build`、`codesign --verify --deep --strict` 与 `git diff --check` 通过 |
| 终端 1–3 梯队全量运维增强 | 已完成 | 完成 10 项终端增强（交互宏/登录后脚本、选中即复制与右键菜单、SSH 心跳保活与指数退避自动重连、会话日志实时录制与缓冲导出、关键词实时高亮、SFTP 跟随目录与文本在线编辑、标签页拖拽重排/克隆/右键关闭/主机色标、统一快速启动器与临时快速连接、Linux 轻量资源监控条、终端 URL 点击打开与原生 Go ZMODEM `rz`/`sz` 收发），细则与逐项验收见 [终端增强需求](TERMINAL_ENHANCEMENTS_REQUIREMENTS.md)；`sdk/` 与 `wails-app/` 全量 `go test -race -count=1 ./...` 通过；Node v22.14.0 `npm test`（含 1142 对中英文 i18n 对等校验）与 `npm run build` 通过；OrbStack Ubuntu 24.04 (`fleetkite-test-noble`) 与 Rocky Linux 10 (`fleetkite-test-rocky`) 实机集成验证交互宏 PTY、SFTP 在线编辑与 Linux 资源监控通过；`wails build` 与 `codesign --verify --deep --strict` 通过 |
| 多文件任务、角色管理与执行语义增强 | 已完成 | 完成 Play 默认 `gather_facts`（自动只读 `setup`、支持 `gather_facts: false` 与 check mode）、角色内 `include_tasks`/`include_vars` 路径兼容 Ansible 与普通项目私有任务目录优先解析、`include_role` 动态角色任务（支持 `tasks_from`/`vars_from`/`handlers_from`/`when`/`loop`/动态 handlers/外置插件审批/CLI 导出）、角色管理全 4 目录多文件编辑（方案 A，公共与项目角色统一 `os.OpenRoot` 安全 CRUD）与剧本工作台项目级任务文件管理（`tasks/` 目录 + 静态 `include_tasks` 引用双范围扫描、缺失文件一键创建与任务行直达，消除全部 `window.confirm`/`prompt`），细则见 [多文件任务、角色管理与执行语义增强需求](ROLE_TASKS_AND_EXECUTION_REQUIREMENTS.md)；4 个 Go 模块全量 `go test -race -count=1 ./...`、前端 `npm test`（含 `FLEETKITE_TEST_CLI` 30 插件实时校验与 1221 对 i18n 校验）、`npm run build`、OrbStack Ubuntu 24.04 (`fleetkite-test-noble`) 与 Rocky Linux 10 (`fleetkite-test-rocky`) 真实 SSH（含 `--check`）端到端验证、`wails build` 与 `codesign --verify --deep --strict` 全部通过 |
| 执行引擎加固与桌面联动 | 已完成 | A/B 批缺陷、批次 `run_once`、任务超时、循环与跨 Play 行为及桌面回放均已验收。详见 [执行引擎加固验收](ENGINE_HARDENING_REQUIREMENTS.md#5-状态) |
| 用户文档重写与插件描述规范化 | 已完成 | 重写 `README.md` 与 `USER_GUIDE.md` 并同步 `plugin-sdk/README.md` 与 `examples/plugins/` 下 README（未改动源码），统一采用描述性双插件体系与真实协议字段用途说明、完整阐释剧本/角色/任务/handler 执行顺序、高级变量与 `hostvars`/`loop`/`register` 行为及全部 27 个内置插件 + 3 个包含指令，范围与核验依据见 [用户文档优化与同步需求](USER_DOCUMENTATION_REQUIREMENTS.md) |
| 双语 README、用户手册与桌面配图 | 已完成 | 中英文 README 与用户手册按章节配图，使用相对路径共用官网实拍素材。英文手册包含全部七章、27 个内置插件和三个包含指令，验收见 [用户文档优化与同步需求](USER_DOCUMENTATION_REQUIREMENTS.md#bilingual-user-documentation) |
| 仓库文档目录与索引 | 已完成 | `docs/` 下 18 份现有文档按需求、指南、历史设计和复盘归档，[文档索引](../README.md)逐篇可达。仓库 Markdown 内部链接、标题锚点和图片引用检查通过。 |
| 外置插件从零开发与能力指南 | 已完成 | 新增 [外置插件从零开发与能力指南](../guides/PLUGIN_AUTHORING_GUIDE.md) 并在 `README.md`、`USER_GUIDE.md` 与 `plugin-sdk/README.md` 增加入门链接（仅文档变更）；在本地安全临时目录完成 JS（Goja）与 Go/Wasm（WASI）两条最小教程的 CLI 全流程（`verify` 目录/ZIP 一致性、`install`、`list`、`show`、`lock`、`trust`、`validate --strict`、`inspect`）、Wasm 单元测试与 `wasip1` 编译以及 `extension.Goja` / `extension.Wasm` 沙箱执行验证（未在真实远端 SSH 主机运行 `fleetkite run`），详见 [插件系统需求](PLUGIN_REQUIREMENTS.md#111-已完成) |
| 定时任务中心与结果通知 | 已完成 | 新增左侧独立「定时任务」页面（任务列表 / 通知渠道双标签），实现零依赖标准 5 位 Linux Cron 解析引擎（`sdk/cron`）、多定时器可扩展模型（`target_type` + `target_ref`）、旧 `project_automation` 固定间隔平滑迁移、防重入跳过、错过策略（`skip`/`run_once`）、手动立即执行、加密保存的 7 种 IM Webhook（飞书/钉钉加签、企业微信、Telegram、Slack、Discord、自定义）与原生桌面通知、6 模式图形化 Cron 编辑器 + 后端未来 5 次时间预览、Linux `crontab` 命令复制以及与剧本工作台/执行审计的双向联动，细则见 [定时任务中心与结果通知需求](SCHEDULED_TASKS_REQUIREMENTS.md)；`sdk` 与 `wails-app` 全量 `go test -race -count=1 ./...`、Node v22.14.0 前端 `npm test`（含 `test-cron.mjs` 与 1466 对 i18n 校验）与 `npm run build`、`GOTOOLCHAIN=go1.26.0 wails build`、`codesign --verify --deep --strict` 与 `git diff --check` 全部通过（打包后桌面端实机点击视觉未在本轮运行） |
| 一键安全体检与可控加固 | 已完成 | 新增左侧独立「安全体检」工作台及资产批量快捷入口，实现 8 项无 Agent 只读 Linux 基线扫描（SSH 配置、近 24h 爆破、公网高危端口、防火墙/Fail2ban、UID 0 与无密码 sudo、计划任务/高 CPU 进程、磁盘/内存/负载、待装安全更新）、0–100 评分与红黄蓝绿风险报告、离线 HTML 导出、`security_audit_reports` 与 `security_audit_policy` 持久化及 `.fkbackup` 备份覆盖、3 套防锁死可控加固剧本一键生成（`harden_ssh`/`enable_firewall`/`install_fail2ban`，仅入库预检不自动执行）、基线规则配置（项开关、端口白名单、自定义阈值）、查看脚本与一键另存为标准巡检剧本（含 `===FK_AUDIT_CUSTOM:...===` 协议及普通剧本任务兜底评分），并接入定时任务中心 `target_type = "security_audit"`（支持内置基线与自定义巡检剧本）与高/中危桌面及 IM 告警推送，细则见 [一键安全体检与可控加固需求](SECURITY_AUDIT_REQUIREMENTS.md)；`sdk` 与 `wails-app` 全量 `go test -race -count=1 ./...`、OrbStack `fleetkite-test-noble`（Ubuntu 24.04.5 LTS）与 `fleetkite-test-rocky`（Rocky Linux 10.3）真机只读体检验证 `TestOrbStackSecurityAuditReadOnly`、Node v22.14.0 前端 `npm test`（11 套件含 `test-security-audit.mjs` 与 1591 对 i18n 校验）与 `npm run build`、`GOTOOLCHAIN=go1.26.0 wails build` 及 `codesign --verify --deep --strict` 全部通过 |

### 7.2 未完成 / 暂缓

待办及暂缓事项见 [TODO](../../TODO.md)。

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 在线插件分发 | 暂缓 | 详见 [插件系统需求](PLUGIN_REQUIREMENTS.md#112-未完成--暂缓) |
| 团队 Web 扩展 | 暂缓 | 当前保留已有项目运行与审计能力 |
| 完整 Ansible 兼容（Jinja2 全量、Collection、模块市场） | 不做 | 见 2.4 与第 6 章 |
| Windows / macOS 受控端 | 当前未覆盖 | 受控端以 Linux 为主 |
| 桌面端内嵌团队 Web 控制台入口 | 不做 | 团队控制台是独立服务，与桌面共享数据目录 |
