# FleetKite 用户手册

**简体中文** · [English](USER_GUIDE.en.md)

本文档是 **FleetKite** 的完整使用与开发参考。如果你是第一次使用，建议直接从 **[第 0 章：桌面工作台快速上手](#第-0-章桌面工作台快速上手)** 开始，通过导入已有主机与日常 SSH 终端自然过渡到批量编排；如果你要深入编写剧本、查阅全部 27 个内置插件与 3 个包含指令的参数、接入 AI（MCP）或开发外部插件，可直接跳至第 1–6 章。所有语法与行为均以仓库当前实现为准。

> - **桌面端详细操作说明**：终端快捷键、代理转发、SFTP/ZMODEM、定时与 Webhook 队列等细则见 [FleetKite 桌面端说明（wails-app/README.md）](wails-app/README.md)。
> - **外置插件开发专题**：如需从零编写 JavaScript（Goja）或 Go / Wasm（WASI）外部插件、查阅全部 `host.*` / `std.*` / `plugin-sdk` API 签名与权限边界，请直接阅读 [外置插件从零开发与能力指南（PLUGIN_AUTHORING_GUIDE.md）](docs/guides/PLUGIN_AUTHORING_GUIDE.md)。

---

## 目录

- [第 0 章：桌面工作台快速上手](#第-0-章桌面工作台快速上手)
  - [0.1 首次启动：导入主机与安全验证](#01-首次启动导入主机与安全验证)
  - [0.2 日常 SSH 终端与 SFTP 工作流](#02-日常-ssh-终端与-sftp-工作流)
  - [0.3 从终端操作平滑过渡到批量自动化](#03-从终端操作平滑过渡到批量自动化)
  - [0.4 本地加密备份、Vault 与导出 CLI](#04-本地加密备份vault-与导出-cli)
- [第 1 章：核心概念、组件关系与执行顺序](#第-1-章核心概念组件关系与执行顺序)
  - [1.1 核心对象与关系](#11-核心对象与关系)
  - [1.2 端到端执行顺序](#12-端到端执行顺序)
  - [1.3 单个任务的执行流水线](#13-单个任务的执行流水线)
  - [1.4 与 Ansible 的关键差异](#14-与-ansible-的关键差异)
- [第 2 章：剧本结构与全字段参考](#第-2-章剧本结构与全字段参考)
  - [2.1 剧本顶层写法与字段](#21-剧本顶层写法与字段)
  - [2.2 `global` 全局配置](#22-global-全局配置)
  - [2.3 主机清单：`servers`、`inventory`、`group_vars` / `host_vars` 与动态脚本](#23-主机清单serversinventorygroup_vars--host_vars-与动态脚本)
  - [2.4 `plays` 编排阶段字段](#24-plays-编排阶段字段)
  - [2.5 `roles` 目录规范与路径解析](#25-roles-目录规范与路径解析)
  - [2.6 任务（`tasks` / `handlers`）公共字段](#26-任务tasks--handlers公共字段)
- [第 3 章：高级变量、主机事实、模板与表达式](#第-3-章高级变量主机事实模板与表达式)
  - [3.1 变量来源、作用域与初始化优先级](#31-变量来源作用域与初始化优先级)
  - [3.2 跨 Play 传递与 `hostvars` 跨主机引用](#32-跨-play-传递与-hostvars-跨主机引用)
  - [3.3 内置系统变量与 `setup` / `gather_facts` 事实清单](#33-内置系统变量与-setup--gather_facts-事实清单)
  - [3.4 `register` 结构与 `loop` 循环注册行为](#34-register-结构与-loop-循环注册行为)
  - [3.5 敏感变量保护、`***MASKED***` 脱敏与 Vault](#35-敏感变量保护masked-脱敏与-vault)
  - [3.6 模板插值、内置过滤器与 `gotmpl` 引擎](#36-模板插值内置过滤器与-gotmpl-引擎)
  - [3.7 CEL 条件与状态覆盖表达式](#37-cel-条件与状态覆盖表达式)
- [第 4 章：内置插件与编排指令完整参考](#第-4-章内置插件与编排指令完整参考)
  - [4.0 能力与行为速查表](#40-能力与行为速查表)
  - [4.1 流程与动态包含指令（3 个）](#41-流程与动态包含指令3-个)
  - [4.2 命令执行、交互与异步插件（3 个）](#42-命令执行交互与异步插件3-个)
  - [4.3 变量、事实、调试与断言插件（5 个）](#43-变量事实调试与断言插件5-个)
  - [4.4 文件、模板与传输插件（7 个）](#44-文件模板与传输插件7-个)
  - [4.5 HTTP 与端口/文件等待插件（2 个）](#45-http-与端口文件等待插件2-个)
  - [4.6 系统账号与计划任务插件（2 个）](#46-系统账号与计划任务插件2-个)
  - [4.7 软件包与系统服务插件（5 个）](#47-软件包与系统服务插件5-个)
  - [4.8 代码与容器部署插件（3 个）](#48-代码与容器部署插件3-个)
- [第 5 章：外部扩展插件体系](#第-5-章外部扩展插件体系)
  - [5.1 两种插件扩展方式与打包规范](#51-两种插件扩展方式与打包规范)
  - [5.2 安全治理闭环：安装、锁定、签名与本地审批](#52-安全治理闭环安装锁定签名与本地审批)
  - [5.3 权限清单与作用域模型（`scopes.json`）](#53-权限清单与作用域模型scopesjson)
  - [5.4 在剧本中调用外置插件](#54-在剧本中调用外置插件)
  - [5.5 外置插件从零开发与能力指南](docs/guides/PLUGIN_AUTHORING_GUIDE.md)
- [第 6 章：CLI 命令、输出诊断、MCP 与安全实践](#第-6-章cli-命令输出诊断mcp-与安全实践)
  - [6.1 命令行子命令全解](#61-命令行子命令全解)
  - [6.2 退出码与执行产物（JSON / JSONL / HTML）](#62-退出码与执行产物json--jsonl--html)
  - [6.3 只读 AI / MCP 服务](#63-只读-ai--mcp-服务)
  - [6.4 SSH 安全、传输防护与 Vault 加解密](#64-ssh-安全传输防护与-vault-加解密)
  - [6.5 桌面端与 Go SDK 入口](#65-桌面端与-go-sdk-入口)

---

## 第 0 章：桌面工作台快速上手

大多数用户使用 FleetKite 的自然路径并不是一上来手写复杂的 YAML，而是**先把它作为每天都会打开的本地 SSH + SFTP 工作台，再在需要批量操作时自然启用巡检、指令库和声明式剧本**。

### 0.1 首次启动：导入主机与安全验证

1. **导入现有主机（推荐）**：进入「资产管理 → 主机列表 → 更多操作 → 导入主机清单」，选择或拖入本机的 OpenSSH 配置文件（如 `~/.ssh/config`）或静态 Ansible YAML / INI 清单。在预览列表勾选要导入的主机并确认，已有相同地址与端口的记录会自动保留。
2. **集中管理 SSH 凭据**：在「资产管理 → SSH 凭证」中保存可复用的用户名、密码或本地私钥路径（密码在本地 SQLite 中加密保存，也支持在编辑凭证时选一台关联主机直接「试连」）。随后可在主机列表勾选多台主机「批量关联凭证」。
3. **只读巡检与首次主机密钥核对**：勾选最多 32 台 Linux 主机并点击「只读巡检」，首次遇到未知主机密钥时界面会展示 SHA-256 指纹，核对无误勾选信任后再写入本机 `~/.ssh/known_hosts`，随即汇总各台机器的主机名、操作系统、负载与磁盘用量。
4. **临时快速连接**：如果只是临时连一台新机器，无需入库——在终端页按 `⌘/Ctrl+K` 输入 `user@host[:port]`（或点击标签栏闪电按钮）即可直连，内存凭据在会话关闭时自动擦除。

![资产列表和导入主机清单入口](website/public/images/docs/host-inventory.webp)

![首次巡检前核对演示主机的 SSH 公钥指纹](website/public/images/docs/host-keys.webp)

![两台演示主机的只读巡检结果](website/public/images/docs/read-only-inspection.webp)

### 0.2 日常 SSH 终端与 SFTP 工作流

进入「终端」页面即可开始日常运维，所有核心能力围绕低延迟与不打断交互设计：

- **多标签与混合分屏**：双击分组树中的主机新建标签，也可点击「本机终端」与 SSH 标签混合使用；支持左右 / 上下分屏原地切换、双击标签克隆会话、右键点击终端顶部会话标签，绑定 5 种环境色标（生产红 / 预发橙 / 测试蓝 / 开发绿 / 运维紫），以及 `⌘/Ctrl+K` 快速切换标签、主机、快捷指令与交互宏。
- **非阻塞 SFTP 与 ZMODEM**：点击右侧工具栏「SFTP 文件」管理远端目录；大文件或目录的拖放上传/下载自动启用独立 SSH 通道并支持断点续传，不阻塞当前终端输入。可开启「跟随终端目录（Follow CWD）」让目录随 `cd` 自动跳转、双击普通文本文件（`<= 1 MiB`）在线修改并 `⌘/Ctrl+S` 写回，也支持终端内原生 `rz`/`sz`（ZMODEM）收发。
- **状态感知与安全排障**：
  - 点击状态栏波形图标展开**轻量资源监控条**（每 5 秒通过独立短生命周期只读会话采集 CPU、内存、Load、根分区磁盘与网卡吞吐，绝不向交互 PTY 注入命令）；
  - 在外观抽屉开启**关键词实时高亮**（如 `ERROR/FATAL`、`WARN`、`IPv4`、`HTTP 4xx/5xx`）、**心跳保活与自动重连**及**去 ANSI 实时会话录制**；
  - 若需穿过堡垒机、跳板选单或自动 `sudo`，可在右侧「快捷指令」抽屉配置多步**交互宏（Send-Expect）**或**自动应答**（仅在远端停在提示行静默等待时触发，防滚动输出误触）；按主机配置 SOCKS5 / HTTP / HTTPS 代理与持久端口转发（`-L` / `-D` / `-R`）。

![分屏终端与 SFTP 文件面板](website/public/images/docs/terminal-sftp-split.webp)

![SFTP 文本编辑器打开远端 service.yml](website/public/images/docs/sftp-editor.webp)

### 0.3 从终端操作平滑过渡到批量自动化

当你发现同样的排查或部署步骤需要在多台机器上反复执行时，可以沿下面 4 步平滑升级为可复用的自动化流程：

1. **多机广播**：在终端底栏点击「广播」勾选 2 台及以上已连接会话，即可同步向多台主机发送命令。
2. **快捷指令 → 一键生成剧本**：把常用命令沉淀到「快捷指令 → 指令库」（支持全局/分组/主机作用域与 `{{param:default|a|b}}` 参数占位符），勾选一条或多条指令即可一键生成剧本草稿。
3. **可视化编排与差异预检**：进入「剧本工作台」，用表格和任务抽屉编辑步骤（也可随时切到 YAML 源码视图编辑或用 [6.3 节 MCP](#63-只读-ai--mcp-服务) 让 AI 助手生成并离线校验）。点击右上角「差异预检」先以 `--check --diff` 确认实际变更，再点击「立即执行」；也可在终端右侧「快捷指令 → 关联剧本」中直接触发与当前主机匹配的剧本。

   运行弹窗可多选「指定标签」和「跳过标签」，同一标签只能选在一侧。候选来自已保存剧本及静态引用的任务文件和角色。通过变量动态引用的文件或角色可以在下拉框中手动补录标签。留空「限制主机目标」时按剧本原有目标执行。
4. **执行审计与失败直连终端**：所有剧本与即席命令运行都会进入「执行审计」（支持按项目/状态筛选、逐主机事件、变更 Diff 与离线 HTML 报告导出）。如果某台主机执行失败，直接在审计详情的「主机进展」中点击该主机即可打开 SSH 终端排查。

**开发版 · 安全编辑剧本**

修改扁平剧本的任务名会保留顶层角色和处理器。遇到 `0123`、`22.0` 或超出 JavaScript 安全整数范围等可能被改写的值，编辑器会保留 YAML 源码供直接修改。只有原意为字符串时才需要加引号。

保存时会离线检查内置插件参数和任务控制字段。停止容器可以省略镜像，单独执行 systemd 的 `daemon_reload` 可以省略单元名。HTTP 支持 `[200, 204]` 这样的状态码列表。`get_url.headers` 可直接填单条请求头，映射请用花括号包裹。通过项目任务抽屉选择外置插件后，保存独立任务文件会同时锁定所选版本。授权仍需单独完成，模板和依赖主机的条件仍在执行时检查。

首次保存前切换外置插件版本时，请在确认框中核对新旧版本号和各自 SHA-256 摘要的前 8 位。取消会保留当前版本和草稿。已有参数时，点击「填入示例参数」也会先请求确认，再覆盖同名字段。

**开发版 · 执行条件**。在任务或任务块表单中直接编辑 `when`。主剧本和任务文件的列表中，点击 `when` 标签即可打开编辑器。CEL 中直接引用变量名，无需加 `{{ }}`。例如，要限定在 Red Hat 系列系统上执行，可填写 `fleetkite_os_family == 'RedHat'`。清空该字段即可移除条件。只修改其他字段时，已有布尔值和嵌套条件列表会保留原类型。

保存时会检查 `when`、`failed_when`、`changed_when` 和 `until` 的 CEL 语法。用单个 `=` 判断相等时，编辑器会阻止保存并指出表达式内的行列位置，请改用 `==`。变量是否存在、条件是否成立，仍在执行时判断。

**剧本工作台**

剧本和角色都可在列表顶部搜索。用项目卡片下方的按钮固定、复制、执行、编辑或删除项目。固定项目优先显示。复制时保留已保存的配置、私有任务文件、角色、导入包资源和插件锁。副本有独立的执行历史，不继承定时任务和 Webhook。

卡片上的线条表示最近一次执行结果。绿色表示成功，红色表示失败或中断，蓝色表示排队或运行中，灰色表示未执行。卡片上的铅笔只修改项目名称。点击「更多操作 → 自动触发」可在当前页新建或编辑定时任务、管理 Webhook。未配置时点击卡片右上角的时钟也能新建。蓝色时钟会打开定时任务管理并高亮该项目的所有任务，包括已暂停的任务。

**剧本体检**

保存草稿后，点击详情页最近执行状态旁的「剧本体检」，或打开「更多操作 → 剧本体检」。体检离线核对目标匹配、任务参数、静态引用的角色与任务文件、项目插件版本锁和授权。报告按阻断问题、需复核和运行时确认分组。可按文件、任务和字段路径定位条件语法错误，再复核提权、删除等警告。动态引用和需要渲染的插件参数留到运行时确认。体检不会连接主机，无法证明登录成功或预测远端变更。

**开发版 · 安全体检**。内置体检跳过已禁用项。报告列出每台主机的已完成项数和应检项数，保留已确认的风险。只有至少一项适用且全部应检项都完成的主机才参与评分。例如，8 项中有 1 项超时，报告显示 7/8，分数显示为 `—`。平均分旁会标明参与评分的主机数。历史报告不重算。全网卡监听不能证明公网可达。SSH 日志抽样可能未覆盖完整的 24 小时，读取失败也不会计为零次。

**开发版 · 开始体检**

1. 进入「安全体检 → 开始体检」。默认选择「标准体检」的 16 项检查。只想排查常见问题可选「快速体检」的 8 项。两者都沿用工作区的开关、阈值和端口白名单。标准体检还覆盖文件权限、账号策略、系统支持周期、时间同步、强制访问控制、审计与日志、文件系统和重启提示。
2. 勾选主机，也可以按分组选择或选择全部主机。每次最多 32 台 Linux 主机。点击「开始体检」核对方案与资产，首次连接时核对 SSH 指纹。只读检查不会自动加固。页面会显示当前步骤、已用时间和已完成的主机数。完成后自动打开本次报告。
3. 想定期执行时，点击「设为定时任务」。原页面会打开与定时任务中心相同的弹框，带入所选范围和固定版本。设置执行周期和通知后保存，仍停留在安全体检页。分组和全部主机按每次执行时的资产列表解析。
4. 在「体检报告」查看风险、未完成的检查和脱敏证据，或导出离线 HTML。同一方案按资产 ID 和检查 ID 对比上次运行，只有明确通过才记为已解决。版本或检查口径变动会单列。

**自定义方案**

进入「方案管理」，在预设旁选择「自定义」。可以直接切换检查开关，展开单项修改参数，或切换到 YAML。「仅保存草稿」可供单机试跑。「保存并使用」会在本地固定方案版本并返回开始页，等待你选择主机和确认。已有定时任务不会跟随草稿修改。需要回退时，在定时任务中指定较早的版本。

如需检查 Nginx，先在插件管理安装并授权 `examples/plugins/service-status`，再添加服务检查并选择精确版本。保存时离线检查所有项目的 ID、条件、参数、版本锁和权限，包括停用项。外置插件只能申请 `facts.read` 和 `service.status`。版本缺失、摘要不符或授权撤销时停止运行。体检只接受只读方案，普通项目剧本在剧本工作台执行。

选择「生产体检」的 24 项方案会在标准方案后加上八个默认关闭的检查。先确认允许读取的目标，再逐项开启。YAML 必须显式填写 `audit.enabled`。用 `when` 限定适用资产，同一方案内相同检查和目标只能启用一次。读取失败记为未完成。现有方案、定时任务和外置插件权限保持不变。

| 检查 | 如何配置 |
| --- | --- |
| 证书到期 `certificate_expiry` | `target` 填本机 PEM 格式证书绝对路径（.pem 或 .crt）。仅查到期时间，`limit` 提前 1–3650 天预警，默认 30 天。 |
| 容器策略 `container_policy` | 指定 `docker:名称` 或 `podman:名称`。仅检查本地容器的运行、特权、健康、宿主网络与 PID 模式，报告不含环境变量。 |
| 关键服务 `critical_services` | 指定具体的 `.service` 单元，`expected` 填 `active` 或 `inactive`。 |
| 备份时效 `backup_freshness` | 指定备份目录绝对路径。只查目录直属非空普通文件的最新修改时间，`limit` 为 1–87600 小时，默认 24 小时。仍需单独验证备份能否恢复。 |
| 内核配置 `kernel_policy` | 从表单选择一项参数，`expected` 使用带引号的数字字符串，例如 `"1"`。 |
| 启动项变化 `startup_drift` | 采集已启用的 systemd 服务与定时器名称集合的摘要，无需 `target`。 |
| 日志异常 `log_anomalies` | 指定非 SSH 服务单元。只统计错误及以上级别事件，`limit` 为 1–1440 分钟，默认 60 分钟。 |
| SSH 授权变化 `ssh_authorization_drift` | 指定以 `/authorized_keys` 结尾的绝对路径。主机端计算公钥指纹集合摘要，报告不含密钥正文和注释。 |

启动项和 SSH 授权检查首次试跑时省略 `expected`。在报告证据中查看参照摘要，人工核实后将 64 位小写十六进制摘要填入 `expected`，再次试跑。确认前该项保持未完成。不同资产的参照值可能不同，请分开配置。

系统资源、时间同步、文件系统、重启提示、关键服务、备份时效和日志异常计入健康分，其他检查计入安全分。每项检查只计一次，单独出现的高 CPU 仅作提示。某一维度没有适用项或有检查未完成时，该维度显示 `—`。综合分按全部适用项扣分，缺测时不出综合分。历史报告保留原分数。

更新检查不刷新软件源，本地元数据超过七天或时间未知时标记未完成。系统支持周期采用 [Ubuntu 标准安全维护](https://ubuntu.com/about/release-cycle) 和 [Rocky Linux 主版本](https://docs.rockylinux.org/releases/) 的离线数据，版本 2026-12-20，有效至 2027-06-30。未知版本、数据过期或无法确认具体截止日期时不推断支持状态。

系统资源检查使用 `args.check: system_health`。磁盘阈值 `disk_medium_percent` 和 `disk_high_percent` 默认为 80、90，内存阈值 `mem_medium_percent` 和 `mem_high_percent` 默认为 85、95。阈值为 1 到 100 的整数，中危须低于高危。默认设置下磁盘使用率 84% 记为中危。

每项检查都需要唯一的 `audit.id`。执行条件 `when` 只能读取 `host.id`、`host.name`、`host.ip`、`host.port` 和 `host.user`。外置检查的 `audit.pass_when` 只能读取插件返回的 `result`。两种条件都使用布尔 CEL 表达式，不支持模板。以 `args.unit: nginx.service` 为例，若通过条件为 `result.exists && result.activeState == 'active'`，服务停止或不存在时按 `audit.severity` 记录风险。查询失败或缺少必要的结果字段时标记为未完成，保留已确认风险，整台主机不出正式分数。

**开发版 · 版本切换与编辑冲突**。在插件管理页切换已有版本或批量升级时，先查看对应项目引用的任务、新增权限和新版授权状态。已确定的参数不兼容会阻止该项目升级。切换版本不会继承旧版授权。保存主剧本、任务文件和角色文件时，若原内容已变化，先核对当前内容并保留需要的草稿，再决定是否重新加载。

在插件管理页切换版本、撤销授权、解除项目关联或卸载插件时，请核对确认框中的版本号和 SHA-256 摘要前 12 位。解除关联会保留任务文件，请在下次运行前移除或替换对应引用。

切到终端会保留草稿。从终端打开其他项目或离开编辑页时，如有未保存的修改，可点击「取消」或按 Esc 保留草稿。删除主机组或未绑定的 SSH 凭证也需要确认。

![剧本工作台的任务列表和 YAML 编辑入口](website/public/images/docs/playbook-workbench.webp)

![运行前启用预演与差异模式，并将目标限制为 staging](website/public/images/docs/diff-preview.webp)

![通过执行审计回看预检产生的配置文件差异](website/public/images/docs/execution-audit.webp)

### 0.4 本地加密备份、Vault 与导出 CLI

- **跨设备迁移工作区**：在「系统设置 → 数据与存储管理」导出加密 `.fkbackup` 备份（包含数据库、加密密钥、快捷指令、宏、项目素材、角色、执行日志、终端录制及已安装插件与审批）；在新设备恢复后一键切换工作区即可继续使用（SSH 私钥与 `known_hosts` 仍由本机独立管理）。
- **Vault 加密敏感值**：在「全局配置 → FleetKite Vault」设置工作区口令并直接生成 `$FLEETKITEVAULT$...` 密文，与 CLI `fleetkite vault` 完全互通。
- **无缝交接给 CLI / CI**：在剧本详情「更多操作 → 导出 CLI 配置」即可打包 `playbook.yml`、生效清单、引用角色与本地依赖为 ZIP，解压后用单文件 `fleetkite` 在任何跳板机或流水线中执行。

---

## 第 1 章：核心概念、组件关系与执行顺序

### 1.1 核心对象与关系

FleetKite 的剧本围绕六个核心层次组织，各对象职责如下：

```mermaid
flowchart LR
  Inv["主机清单<br/>servers / inventory / group_vars / host_vars"] --> Playbook["Playbook 剧本<br/>concurrency / global / vars / plays"]
  Playbook --> Play["Play 执行阶段<br/>hosts / serial / gather_facts / vars"]
  Play --> Roles["Roles 角色（可选）<br/>vars -> tasks -> handlers / templates"]
  Play --> Tasks["Tasks 任务列表<br/>内置插件 / 外置插件 / block / include_*"]
  Roles --> Tasks
  Tasks -->|"产生 changed 且声明 notify"| Handlers["Handlers 事件处理器<br/>Play 成功结束后按定义顺序各执行一次"]
  Tasks -->|"成功且定义 compensate"| Comp["Compensate 补偿栈<br/>Play 失败时按 LIFO 逆序执行"]
```

- **Inventory / Servers（主机清单）**：定义受控目标机器的地址、SSH 端口/账号/认证、跳板机、分组归属及主机/分组变量；支持静态清单、`group_vars/`、`host_vars/` 以及外部动态清单脚本。
- **Playbook（剧本）**：一个 YAML 或 JSON 配置文件，包含全局运行设置（`concurrency`、`global`）、顶层变量（`vars`）、主机清单，以及一组有序的 `plays`（若省略 `plays` 而直接填写顶层 `tasks` / `roles` / `handlers`，加载器会自动将其封装为名为 `Default Play`、目标是 `all` 的单个 Play）。
- **Play（编排阶段）**：将一组角色和任务映射到特定目标主机子集（`hosts`），控制该阶段的批次滚动策略（`serial`）、局部连接方式（`connection`）、是否自动采集主机事实（`gather_facts`）以及该阶段变量（`vars`）。
- **Roles（角色）**：可复用的目录化运维单元（`roles/<name>/`），包含 `tasks/`、`handlers/`、`vars/`、`templates/` 等资产。角色既可以在 Play 的 `roles:` 中静态加载，也可以作为任务在运行时通过 `include_role` 动态调用。
- **Tasks（任务）**：最小执行单元。通过 `type` 指定要调用的内置插件、外部扩展插件（`publisher/name`）或运行时包含指令（`include_tasks` / `include_vars` / `include_role`）；或通过 `block` / `rescue` / `always` 构成结构化异常块。
- **Handlers（事件处理器）**：声明在 `handlers:` 下的命名任务。仅当同一 Play 内有任务最终状态为 `changed` 且通过 `notify` 指定了其名称时才会被激活，并在该 Play 的全部任务成功完成后集中触发。
- **VariableStore（主机变量库）**：每个 `(Play, Host)` 隔离的运行时键值存储，承载全局/清单/Play/命令行变量、Facts、`register` 结果与 `set_fact`。

### 1.2 端到端执行顺序

从命令行或 SDK 启动一次运行，FleetKite 严格按以下步骤执行：

1. **配置加载与静态展开**
   - 读取剧本，若有外部动态清单脚本则执行并合并主机与分组；加载剧本同级目录下的 `group_vars/` 和 `host_vars/`。
   - 展开 `servers` 中的 IP 括号区间及 `inventory` 中的连字符范围、嵌套子组。
   - 若剧本包含 `plays`，直接采用；若使用顶层平铺 `tasks` / `roles` / `handlers`，自动生成 `Default Play`（`hosts: all`，继承顶层 `gather_facts`）。
   - 解析各 Play 的静态 `roles` 列表：按声明顺序读取每个角色的 `vars/main.yml` 合入全局 `vars`，并**将角色的 `tasks` 与 `handlers` 前置拼接到该 Play 自身 `tasks` / `handlers` 之前**。
   - 检查项目目录的 `plugins.lock.json` 与本机 `trust.json`（存在外置插件任务时强制校验指纹与授权）。

2. **Play 间串行推进**
   - 剧本中的多个 `plays` 严格**按列表顺序串行执行**（`Play 1` 全部批次完成 → `Play 2`）。
   - 在每个 Play 启动前，执行器会生成一份上一阶段留存的全局 `hostvars` 与本机缓存事实的只读快照（`snapshotFacts`）。
   - 根据 `play.hosts` 与 CLI 或桌面的目标限制取交集。完整清单仍可用于 `delegate_to` 和 `hostvars`。IPv6 地址与其他选择器混用时，请用逗号分隔。若整个剧本没有任何 Play 匹配到主机，CLI 返回 `3`（`no_targets`）。

3. **Play 内 `serial` 分批与并发控制**
   - 若配置了 `serial`（整数、百分比或渐进批次列表），目标主机按批次顺序推进。**批间熔断规则**：任一主机执行失败或不可达时，当前批次结算后，后续批次标记为已中止。失败、不可达及熔断未执行的主机从后续 Play 的目标移除，其他健康目标仍可继续。
   - 同批主机并发执行，受顶层 `concurrency` 或 CLI `--concurrency` 限制（默认 `5`）。当 Play 包含 `run_once` 或动态任务/角色包含时，同批主机按顶层任务对齐推进。

4. **单台主机在单个 Play 内的执行步骤**
   - 为当前主机创建全新的 `VariableStore`，按优先级注入静态变量、前置 Play 留存的事实、`play.vars`、CLI 变量、内置连接变量及 `hostvars` 快照。
   - **自动采集事实（`gather_facts`）**：当 `play.gather_facts` 为 `true`（默认开启）且未被 `--skip-tags always` 排除时，在任何角色任务与 Play 任务之前自动运行只读 `setup`（在 `--check` 预演模式和 `connection: local` 下同样正常运行）。
   - **顺序执行任务**：依次执行前置的角色任务与 Play 自身 `tasks`。遇到 `include_tasks` / `include_vars` / `include_role` 时在当前位置实时读取文件并就地展开。
   - **触发 `handlers`**：仅当当前主机在该 Play 内全部任务（含 `block/rescue/always`）最终成功时，按 Play 内 `handlers` 定义顺序（包括 `include_role` 动态追加的 handler）依次检查 `notifiedHandlers` 标记；被通知且未匹配 `--skip-tags` 的 handler **每名至多执行一次**。
   - **失败回滚 `compensate`**：若该主机在 Play 内最终失败，且非外部取消（`Ctrl+C`）或 `--check` 预演模式，执行器会按 **LIFO（后完成先补偿）** 顺序依次执行此前成功任务所登记的 `compensate` 动作。

### 1.3 单个任务的执行流水线

每执行一条任务，执行器按固定顺序处理各控制字段：

1. **标签筛选（`tags` / `--tags` / `--skip-tags`）**：决定当前任务（或块）是否进入执行；父级 `block`、`include_tasks`、`include_role` 的标签会向下继承到子任务。
2. **循环展开（`loop`）与条件评估（`when`）**：
   - 普通非循环任务先评估 `when`，不满足时跳过，保留已有的 `register` 值。
   - 有 `loop` 时先将集合解析为元素列表，然后对每一轮注入 `item`（及可选 `loop_control.indexed_items` 的 `index`/`value`）后再逐轮评估 `when`；循环完成或提前退出时恢复原有的 `item`、`index`、`value` 绑定。字典按键排序。
3. **`run_once` 检查** — 每批按目标顺序选首台仍参与该任务的主机，使用该主机的变量求值 `when` 和 `loop`。同批其他参与主机等待并接收注册结果和任务写入的事实。首台条件为假时整批跳过该任务。若声明了 `register`，共享结果中会标记 `skipped: true`。未忽略的失败传给同批参与主机。
4. **连接与路由解析**：按 `task.connection` → `play.connection` → `server.connection` → 默认 `ssh` 决定走 SSH 还是控制端本机 `local`；若指定 `delegate_to`，从清单查找目标主机并临时切换 `ip`/`user` 与 SSH 连接。
5. **参数模板渲染与敏感脱敏** — 展开 `args` 中的模板并登记敏感字段用于日志脱敏。
6. **提权（`become`）** — 按任务或继承配置设置提权，使用渲染后的命令构造提权包装。控制端 `connection: local` 的任务开启提权时会报错。
7. **插件执行与重试/异步**：
   - 若配置 `async > 0`：启动远端 `nohup setsid` 后台任务；`poll == 0` 立即返回 `fleetkite_job_id`；`poll > 0` 周期性轮询直到完成或超时。
   - 配置 `until` 时按 `retries`（默认 `3`）和 `delay`（默认 `5` 秒）重试，条件读取本次尝试的结果字段。未写 `register` 时，`result` 只在该条件里临时绑定。
   - 每次同步动作使用任务级 `timeout`、启动时默认任务超时或原有连接/任务默认值。委托和异步可以与 `loop` 组合，每项先求值条件再执行。
   - `--check` 模式下：支持安全预测的插件执行只读对比并返回 `ok`/`changed`（不真正修改目标）；不支持安全预测的插件或异步任务自动跳过（`status: skipped`）。
8. **结果注册与状态覆写**：
   - 将返回 `status`、`msg` 与插件 `Data` 展平写入 `register` 变量。
   - 若该任务未跳过、未失败且非预演模式，将其附带的 `compensate` 闭包压入本机 Play 补偿栈。
   - 若定义了 `failed_when` / `changed_when`，在上下文中注入 `result.*` 和 `result_<field>` 后重新求值，并**再次刷新 `register` 变量**以保留最终状态。
9. **事件通知与错误处理**：
   - 仅当最终状态为 `changed` 且任务成功时，记录其 `notify` 中的 handler 名称。
   - 若失败且 `ignore_errors: true`，记录警告并继续；否则向上返回错误（触发外层 `block` 的 `rescue`/`always` 或触发 Play 级 `compensate` 回滚）。

### 1.4 与 Ansible 的关键差异

| 对比维度 | Ansible 常见用法 | FleetKite 真实实现 |
| --- | --- | --- |
| **任务写法** | `shell: echo hi` 或 `ansible.builtin.file:` | 必须写明 `name`、`type`、`args` 三个固定结构键 |
| **条件语言** | Jinja2（`ansible_os_family == 'Debian'`、`res is failed`） | **CEL 表达式**（`fleetkite_os_family == 'Debian'`、`res.status == 'failed'`），见 [3.7 节](#37-cel-条件与状态覆盖表达式) |
| **模板语法** | 完整 Jinja2 + `{% if %}` + 丰富 Python filters | 默认仅做 `{{ var \| filter }}` 有限过滤器插值（不含 `{% if %}`）；需要条件/循环请使用 `template` 插件的 `engine: gotmpl` |
| **结果对象** | `stat` 返回 `res.stat.exists`；`loop` 返回 `res.results[]` | 所有字段直接展平（`res.exists`、`res.rc`）。循环另提供 `res.results`，顶层保留最后一次实际执行的结果字段 |
| **本地执行** | `delegate_to: localhost` / `local_action` | 设置 Play 或任务级的 `connection: local`（无需目标主机在清单存在） |
| **扩展机制** | Python 模块与 Galaxy Collection | 内置 27 插件 + 沙箱化 **JavaScript 脚本插件（Goja）** / **Go 编译 Wasm 插件（WASI）** |

---

## 第 2 章：剧本结构与全字段参考

### 2.1 剧本顶层写法与字段

FleetKite 支持 YAML 和 JSON 两种格式，提供三种顶层写法：

1. **标准多 Play 剧本（推荐）**：顶层映射包含 `servers`/`inventory`、`global`、`vars`、`plays[]`。
2. **单阶段平铺简化写法**：顶层直接写 `roles`、`tasks`、`handlers`（省略 `plays`），引擎会自动组装成单个名为 `Default Play`、选择器为 `all` 的 Play。
3. **纯 Play 列表**：顶层直接写 `- name: ... / hosts: ... / tasks: ...` 列表（需配合清单/默认目标或 `connection: local` 使用）。

**顶层配置字段一览**：

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `concurrency` | `integer` | `5` | 同一批次内允许同时执行的主机协程上限；`<= 0` 时自动取 `5`。CLI `--concurrency` 可覆盖此值 |
| `gather_facts` | `boolean` | `true` | 仅用于简化平铺写法（无 `plays` 时），透传给自动创建的 `Default Play` |
| `global` | `object` | `{}` | 全局默认连接、SSH 安全、提权、日志、传输安全、清单脚本与敏感脱敏规则 |
| `vars` | `object` | `{}` | 剧本级全局变量（会被 `inventory`、`play.vars`、CLI `-e` 等更高优先级变量覆盖） |
| `servers` | `array` | `[]` | 主机清单数组，支持 IP 括号区间展开（如 `192.0.2.[1-10]`） |
| `inventory` | `object` | `{}` | 按组组织的清单映射（`组名 -> { hosts, vars }`），组 `all` 可设置全量默认组变量 |
| `roles` | `array<string>` | `[]` | 平铺写法下为默认 Play 静态加载的角色名列表（当存在 `plays` 时请写在每个 `play.roles` 内） |
| `tasks` | `array<Task>` | `[]` | 平铺写法下的主任务列表 |
| `handlers` | `array<Task>` | `[]` | 平铺写法下的处理器列表 |
| `plays` | `array<Play>` | `[]` | 有序 Play 列表 |

```yaml
# 标准多 Play 剧本骨架示例
concurrency: 5
global:
  default_user: ops
  default_key_path: ~/.ssh/id_ed25519
  known_hosts_path: ~/.ssh/known_hosts
  strict_host_key_check: true

vars:
  app_env: prod

inventory:
  web:
    hosts:
      - 192.0.2.10-12
    vars:
      http_port: 8080

plays:
  - name: 部署应用
    hosts: web
    serial: 1
    gather_facts: true
    roles:
      - common
    tasks:
      - name: 输出主机系统信息
        type: debug
        args:
          msg: "Deploying to {{ ip }} ({{ fleetkite_os_family }})"
```

### 2.2 `global` 全局配置

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `default_port` | `integer` | `22` | 默认 SSH 端口（`1–65535`） |
| `default_user` | `string` | `root` | 默认 SSH 登录用户名 |
| `default_password` | `string` | `""` | 默认 SSH 登录密码（支持 Vault `$FLEETKITEVAULT$...` 密文） |
| `default_key_path` | `string` | `""` | 默认 SSH 私钥文件路径 |
| `default_key_passphrase` | `string` | `""` | 默认私钥口令（支持 Vault 密文） |
| `default_root_password` | `string` | `""` | 默认提权/Root 密码（同时作为 `become_password` 兜底；支持 Vault） |
| `use_ssh_agent` | `boolean` | `false` | 是否启用本机 `SSH_AUTH_SOCK` Agent 签名 |
| `proxy_jump` | `array` | `[]` | 全局跳板机链路（最多 **8 跳**）。每项可写 `"user@host:port"` 字符串，或 `{ host, port, user, password, key_path, key_passphrase, use_ssh_agent, known_hosts_path }` 对象 |
| `strict_host_key_check` | `boolean` | `true` | 是否严格校验目标主机及跳板机 SSH 公钥指纹 |
| `known_hosts_path` | `string` | `~/.ssh/known_hosts` | 指定 `known_hosts` 文件路径 |
| `become` | `boolean` | `false` | 全局默认是否开启提权 |
| `become_method` | `string` | `sudo` | 提权方式：`sudo` 或 `su` |
| `become_user` | `string` | `root` | 提权目标账号 |
| `become_password` | `string` | `""` | 提权密码（支持 Vault 密文；`sudo` 未配置时可回退 `default_root_password` / `server.root_password`） |
| `log_file` | `string` | `""` | 持久化日志文件路径（默认轮转压缩） |
| `log_level` | `string` | `info` | 日志级别：`debug`、`info`、`warn`、`error` |
| `max_log_size` | `integer` | `100` | 单日志文件最大体积（MB） |
| `max_log_files` | `integer` | `10` | 最多保留的历史日志文件数 |
| `transfer_security` | `object` | 见右侧 | 文件传输与外置插件目录安全限制：`allow_path_traversal`（`false`）、`require_absolute`（`true`）、`max_file_size`（默认 `104857600` 即 `100 MiB`）、`allowed_directories`（远端允许写入/下载路径白名单列表） |
| `inventory_script` | `object` | 见右侧 | 动态清单脚本安全限制：`timeout`（秒，默认 `30`）、`max_output_size`（字节，默认 `1 MiB`）、`allow_subdirs`（`false`）、`allowed_dirs`（允许脚本所在目录列表）、`require_executable` |
| `connection_pool` | `object` | 见右侧 | SSH 连接池配置：`max_idle_time`（默认 `"5m"`）、`max_pool_size`（默认 `100`）、`cleanup_interval`（默认 `"1m"`） |
| `sensitive` | `object` | `{}` | 扩展敏感日志脱敏规则：`keywords`（精确键名列表）、`patterns`（模糊子串匹配列表） |

### 2.3 主机清单：`servers`、`inventory`、`group_vars` / `host_vars` 与动态脚本

> [!WARNING]
> **开发版主机配置迁移说明**
>
> - `global.default_port`、`servers[].port` 以及 `inventory`、`group_vars` 和 `host_vars` 中用作连接参数的 `port` 或 `default_port` 必须是 1 到 65535 的整数。省略端口即可继承，最终默认值为 22。带引号的端口和 0 都会报错。
> - 连接开关使用不带引号的 `true` 或 `false`。`plays[].hosts` 写字符串，`servers[].groups` 写字符串列表，清单组的 `hosts` 写列表。
> - 每个 `servers[].ip` 模式最多包含 5 层方括号区间，展开后最多有 1000 个地址。`inventory` 中每个用连字符连接的 IPv4 区间最多包含 65536 个地址。区间须按升序填写，IPv4 各段不能带前导零。无效或超限的区间会导致加载失败。
>
> 迁移或修改后，建议先运行 `fleetkite validate --config playbook.yml` 离线核对。
>
> ```yaml
> global:
>   default_port: 2222
>   strict_host_key_check: true
> servers:
>   - ip: "192.0.2.[1-3]"
>     groups: [web]
> plays:
>   - hosts: web
>     gather_facts: false
>     tasks:
>       - type: debug
>         args: {msg: "{{ ip }}"}
> ```

#### 1. `servers[]` 单机配置字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `ip` | `string` | 目标 IP 或主机名；支持括号范围简写，例如 `192.0.2.[1-5]`（开发版每个模式最多展开 1000 个地址） |
| `port` | `integer` | 覆盖全局默认端口 |
| `user` | `string` | 覆盖全局默认登录用户 |
| `password` | `string` | 覆盖登录密码（支持 Vault） |
| `key_path` | `string` | 覆盖私钥路径 |
| `key_passphrase` | `string` | 覆盖私钥口令（支持 Vault） |
| `root_password` | `string` | 覆盖提权/Root 密码（支持 Vault） |
| `use_ssh_agent` | `boolean` | 覆盖是否使用 SSH Agent |
| `proxy_jump` | `array` / `null` | 覆盖全局跳板机；显式设为 `[]` 可禁用继承全局跳板机 |
| `connection` | `string` | 该主机默认连接方式：`ssh`（默认）或 `local` |
| `explicit_ssh_auth` | `boolean` | 显式禁止继续回退继承全局默认凭证 |
| `groups` | `array<string>` | 该主机所属分组名称列表 |
| `vars` | `object` | 该主机内联变量 |

#### 2. `inventory` 分组格式

`inventory` 映射支持以下主机条目形式：

```yaml
inventory:
  all:
    vars:
      env_name: staging
  web:
    hosts:
      - 192.0.2.10                          # 单 IP 或主机名
      - 192.0.2.20-25                       # 同网段简写区间
      - 192.0.2.30-192.0.2.32               # 起止完整 IP 区间
      - "192.0.2.40":                       # 内联主机专属变量
          user: deploy
          http_port: 9000
    vars:
      role: web-node
  prod:
    hosts:
      - web                                 # 引用另一个组名（会自动展开并做环路检测）
```

> [!NOTE]
> 在与 `inventory` 共存时，通过组变量或 `host_vars` 也可以直接配置连接键名：`user`/`default_user`、`port`/`default_port`、`password`/`default_password`、`key_path`/`default_key_path`、`key_passphrase`/`default_key_passphrase`、`root_password`/`default_root_password`、`connection`、`use_ssh_agent`。

#### 3. `group_vars/` 与 `host_vars/`

如果剧本所在目录（或 `--base-dir`）下存在 `group_vars/` 和 `host_vars/` 目录，FleetKite 会自动加载对应 YAML/JSON 文件（按 `<name>.yml` → `<name>.yaml` → `<name>.json` 顺序读取；也支持同名目录下的多个变量文件）：

- `group_vars/all.yml`：自动作用于所有主机；
- `group_vars/<group_name>.yml`：作用于该分组成员；
- `host_vars/<ip>.yml`（或资产名）：作用于特定主机。

当同一主机同时属于多个分组且定义了同名冲突变量时，FleetKite 按**组名字母序**后者覆盖前者，并在 `validate` / `inspect` 的 `warnings` 中给出冲突提示。

#### 4. 动态清单脚本（`inventory_script`）

如果 `global.inventory_script.allowed_dirs` 启用并配置了脚本，FleetKite 支持执行本地清单脚本（如 Python/Shell 输出 JSON），受 `timeout`（默认 30s）与 `max_output_size`（默认 1 MiB）保护。

#### 5. `hosts` 与 `--limit` 主机选择器语法

Play 的 `hosts` 字段与 CLI `--limit` 共享同一套选择器语法（`executor/inventory_filter.go`）：

- 全选：`all` 或 `*`
- 并集（逗号或冒号分隔）：`web,db` 或 `web:192.0.2.10`
- 交集（`&`）：`prod:&web`（同时属于 `prod` 与 `web` 的主机）
- 排除（`!`）：`all:!canary`、`web:!192.0.2.12`
- 通配符与端口精确匹配：`web*`、`192.0.2.*`、`192.0.2.10:2222`

### 2.4 `plays` 编排阶段字段

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `name` | `string` | — | Play 名称（展示在日志、摘要与 HTML 报告中） |
| `hosts` | `string` | — | 必填。主机选择器模式（如 `all`、`web,&prod`） |
| `connection` | `string` | `""` | 该 Play 默认连接方式：`ssh` 或 `local` |
| `gather_facts` | `boolean` | `true` | 是否在执行 `roles` / `tasks` 前自动采集主机事实（等价前置只读 `setup`，带隐式 `always` 标签） |
| `serial` | `int` / `string` / `array` | 无限制 | 滚动分批数量：整数（如 `2`）、百分比（如 `"25%"`，向下取整至少 1 台）、或渐进列表（如 `[1, "20%", "100%"]`）。任意批次存在失败主机时中止后续批次 |
| `vars` | `object` | `{}` | Play 级变量，仅在当前 Play 执行期有效 |
| `roles` | `array<string>` | `[]` | 静态引入的角色名称列表 |
| `tasks` | `array<Task>` | `[]` | 该 Play 的任务列表（会拼接在静态 `roles` 任务之后执行） |
| `handlers` | `array<Task>` | `[]` | 该 Play 的事件处理器列表（会拼接在静态 `roles` handlers 之后） |

### 2.5 `roles` 目录规范与路径解析

标准角色目录位于剧本目录（或项目私有工作空间）下的 `roles/<role_name>/`：

```text
roles/nginx_proxy/
├── tasks/
│   ├── main.yml       # 静态引用或默认 include_role 入口（不可缺失）
│   └── reload.yml     # 拆分的子任务文件
├── handlers/
│   └── main.yml       # 默认加载（存在则加入 Play；静态方式同样兼容 main.yaml）
├── vars/
│   └── main.yml       # 默认角色变量
├── templates/
│   └── site.conf.tpl  # 模板文件
└── files/
    └── cert.pem       # 静态上传文件
```

**关键查找规则（务必了解）**：

1. **角色目录优先级**：存在项目私有角色空间时，优先查找项目私有 `roles/<name>/`，未命中再回退到工作区公共 `roles/<name>/`。
2. **变量作用域差异**：
   - 静态写在 Play `roles:` 中时，`vars/main.yml` 在加载阶段合入全局 `vars`，`tasks` 和 `handlers` 前置注入 Play；
   - 通过任务 `include_role` 动态调用时，角色变量在**执行到该步骤时**才合入当前主机 `VariableStore`，角色 handlers 也会在此时动态注册到当前 Play，随后执行该角色的 `tasks`。
3. **角色内部相对路径差异**：
   - 在角色内部调用 `include_tasks` 时，路径按顺序查找：**当前任务文件所在目录** → **`roles/<name>/tasks/`** → **角色根目录**（`file: check.yml` 和 `file: tasks/check.yml` 均可用）。
   - 在角色内部调用 `include_vars` 时，路径按顺序查找：**`roles/<name>/vars/`** → **当前任务文件所在目录** → **角色根目录**。
   - **本地文件与模板（`template.src`、`transfer_file.local_path`、本地 `unarchive.src`）始终相对于角色根目录 `roles/<name>/` 解析**（例如 `src: templates/nginx.conf.tpl` 或 `local_path: files/app.bin`）。

### 2.6 任务（`tasks` / `handlers`）公共字段

任务和处理器列表中的每一项都必须是对象。`roles`、`tags` 和 `notify` 即使只有一项也要写成字符串列表。格式错误会标出位置，例如 `plays[0].tasks[1].tags`。动态包含会先检查整个文件的结构和执行控制字段，再执行首个动作。角色文件通过检查后才合入变量并注册处理器。开始执行后发生的错误不会自动撤销之前的动作。

**重试兼容性提醒**　内联任务、角色和包含文件都会把 `until: false` 解析为永不满足的条件。即使动作成功，也可能重复执行到次数耗尽。如需只执行一次，请省略 `until`。

**开发版**中，若 `failed_when`、`changed_when` 或 `until` 表达式无法求值，任务和注册变量均标记为 `failed`。即使任务设置了 `ignore_errors: true`，执行器也会返回错误，不会为此重复执行动作。首次执行可能已产生改动，重新运行前请先核实。在 `until` 循环中，引擎报错且返回结果时，`register` 会更新为 `failed` 并保存脱敏消息。若上层取消循环或最后一次尝试没有结果，则恢复循环前的变量绑定。

**开发版 · 写入与重试**　使用 `until` 时，执行器会跟踪外置插件、内置 `http` 和下列插件的写入结果。写入后报错，或写入结果不明且条件仍为假时，任务立即失败并更新注册变量。`ignore_errors: true` 和 `failed_when: false` 都无法触发下一次尝试。请先核对目标状态。

- **软件包、服务和账户**　`apt`、`yum`、`dnf`、`service`、`systemd` 和 `user` 在首次写入前查询失败仍可重试。变更命令返回非零退出码时可能已部分生效，请核对目标状态后再运行。即使后续查询失败，已完成的 `daemon-reload` 也算一次写入。
- **Git**　`git` 跟踪 `clone`、`fetch` 和 `checkout`。即使工作区没有变化，拉取成功后再查询版本失败也会停止重试。
- **文件**　`file` 的路径或属性查询报错时不会继续修改。使用 `transfer_file`、`template` 或 `get_url` 时，请在失败后核实目标文件。递归上传可能只完成了部分成员。文件已替换但权限设置失败时，请检查内容、所有者和权限。普通 SFTP 单文件上传只有在服务端明确不支持原子重命名时才改用普通重命名。
- **文本和归档**　`lineinfile` 备份成功后替换失败，或 `unarchive` 解压部分成员后失败，都会停止重试。请先检查备份、目标内容和权限。远端 `creates` 探测异常时，本次尝试不会解压。
- **定时任务**　`cron` 读取任务表失败时不会覆盖原表。只有确认目标用户没有任务表时才按空表初始化。提交后未收到退出状态时，请先用 `crontab -l` 核对目标用户的任务表。
- **容器**　`docker`、`podman` 单纯查询失败仍可重试。变更后失败时，即使回滚成功，也会停止本轮重试。重新运行前请检查容器 ID 和健康状态。
- **同步 `shell`**　丢失退出状态或进程被信号终止时停止重试。`expect_pairs` 没有逐条命令的退出状态，即使收到了提示符，条件仍为假时也会停止。普通命令若返回明确的非零退出码，仍可重试。这类命令可能已产生副作用，请把写入和只读轮询分开。
- **开发版异步 `shell`**　正值 `poll` 要求正值 `async`。需要重试查询时，用 `poll: 0` 启动作业一次，把 `until`、`retries` 和 `delay` 写在单独的 `async_status` 查询任务上。启动任务拒绝 `until`、非零的 `retries` 或 `delay`、`failed_when`、`changed_when` 和非空 `notify`。结果判断和通知请放在后续任务。
- **轮询结果**　使用 `poll > 0` 时，即使设置了 `ignore_errors: true`，轮询失败也会将注册变量标为 `status: failed`，保留作业 ID 和已确认的退出码。输出读取失败时没有 `stdout` 字段。上层取消时保留原变量。两种查询方式只接受 0 到 255 的十进制退出码，不允许符号、前导零或额外行。

**开发版插件参数**　`cron` 的 `minute: "0"` 以及 `lineinfile`、`unarchive` 的 `mode: "0644"` 等数字字符串要加引号。可选字段不用时直接省略，不能填 `null`。`cron` 的字符串参数不得含换行、回车或 NUL。`disabled`、`create`、`backup` 和 `remote_src` 建议使用布尔值，也接受不区分大小写的字符串 `true`、`false`、`yes`、`no`、`1`、`0`。这些开关和 `state` 的模板必须在执行前解析为合法值。

**开发版参数错误与重试**　内置插件在调用前校验渲染后的参数。校验失败、本地源路径无法解析、外置插件参数模板或参数结构校验失败时，当前任务立即报错。即使设置了 `until`，也不会等待下一轮。此时插件还没有执行，`failed_when` 和 `ignore_errors` 无法覆盖该错误。运行中的临时故障仍按原有重试和写入规则处理。

**开发版迁移提示**　给 `file.mode` 加引号（如 `"0644"`），给 `stat.follow` 传布尔值。`assert.that` 必须是非空白表达式或由这类表达式组成的非空列表。

`wait_for` 指定端口时使用 1 到 65535。仅指定 `host` 时省略 `port`，程序依次探测 22、80、443，任一端口可达即停止探测。`timeout: 0` 只检查一轮。`expect.timeout` 必须为正整数秒，`responses` 的值必须是字符串。提示符渲染后若重复或正则无效，命令不会发出。交互命令发出后，遇到错误或 `until` 未满足时不会自动重发。

**开发版交互与参数校验**　`shell.expect_pairs` 每项都要提供正则 `prompt` 和字符串 `answer`。只按回车时写 `answer: ""`。提示符和 `end_prompt` 会在发送命令前检查。后台任务没有交互终端，请移除这两个参数和需要密码交互的 `su`，或改为同步运行。轮询时把启动结果里的 `fleetkite_job_id` 传给 `async_status.jid`。

- `debug.msg`、`debug.var` 和 `fail.msg` 都使用字符串。`fail` 的插件参数 `args.when` 只接受字符串。需要布尔条件时，用任务级 `when`。
- `setup` 不接收用户参数。`set_fact` 至少要设置一个变量，`cacheable` 只控制缓存。
- `http.timeout` 使用 1 到 600 的整数秒。`status_code` 接受 1 到 100 个状态码，每个都在 100 到 599 之间。允许十进制字符串，小数会报错。

- `get_url` 和 `git` 的 `force` 需要合法布尔值。`get_url.args.timeout` 使用正整数秒或纯数字字符串，例如 `30` 或 `"30"`。请求头使用字符串映射或单行 `"Key: Value"`。
- `user.groups`、`transfer_file.exclude` 和 `template.delimiters` 必须是字符串列表。省略 `groups` 保留现有附加组，显式传入 `[]` 会清空附加组。`exclude` 和 `compression: gzip` 仅适用于递归上传。权限模式应写成 `mode: "0644"`。

开发版会区分文件写入前的失败和提交后丢失的回执。`text.ensure` 在 SFTP 暂存阶段失败，或 `fs.write`、`archive.extract` 等操作在发送写命令前无法创建会话时，若本次调用此前没有写入，`until` 仍可重试。重命名后丢失回执，或 `fs.mkdir`、`fs.absent`、`fs.symlink` 发出变更命令后返回异常结果时，请先检查目标路径。同一次插件调用中，后续读取失败不会清除先前的写入记录。

例如，POST 收到 503 时，服务端可能已经处理了请求。即使脚本正常返回或 `status_code` 接受 503，执行器也不会因为 `until` 为假再发一次。若未设置 `until` 或条件已满足，仍按插件正常返回的结果处理。只读请求和已确认成功的写入仍可重复执行。对非幂等操作，请只写一次，再用单独的只读任务轮询。

以下字段写在任务对象根层级（**与 `name`/`type`/`args` 平级，不要放进 `args` 内**）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `name` | `string` | 任务描述名称（日志与报表展示名；handler 通过它匹配 `notify`） |
| `type` | `string` | 插件名（如 `shell`、`file`、`fleetkite/tls-check`）或包含指令（`include_tasks` / `include_vars` / `include_role`）；使用 `block` 块时可省略 `type` |
| `args` | `object` | 传递给插件或指令的参数字典 |
| `when` | `string` / `boolean` / `array` | CEL 条件表达式或条件列表（列表各项之间为逻辑与 `AND`） |
| `tags` | `array<string>` | 任务标签；支持内置特殊标签 `always`（普通 `--tags` 下仍运行，除非 `--skip-tags always`）和 `never`（仅显式选中时才运行） |
| `loop` | `array` / `object` / `string` | 循环列表、映射字典，或引用列表/字典变量的模板字符串（如 `"{{ sites }}"`） |
| `loop_control` | `object` | `{ indexed_items: true, label: "..." }`。开启 `indexed_items` 后可获取索引 `index` 与元素 `value` |
| `register` | `string` | 将任务执行结果注册到指定变量名 |
| `ignore_errors` | `boolean` | 为 `true` 时，当前任务失败不会终止整个 Play（仅打印警告） |
| `changed_when` | `string` / `boolean` | 用 CEL 表达式或布尔值覆盖任务 `changed`/`ok` 状态汇报（如 `changed_when: "false"`） |
| `failed_when` | `string` / `boolean` | 用 CEL 表达式或布尔值自定义失败判定（可用 `result.*` 与 `result_<field>`） |
| `until` | `string` / `boolean` | 轮询重试结束条件（CEL 表达式）；搭配 `retries`、`delay` 使用 |
| `retries` | `integer` | `until` 最大尝试次数（默认 `3`） |
| `delay` | `integer` | `until` 每次重试等待秒数（默认 `5`） |
| `async` | `integer` | 远端后台异步超时秒数（`> 0` 时启用，目前配合含 `command` 的 `shell` 任务）；`--check` 模式下跳过 |
| `poll` | `integer` | 异步轮询间隔秒数；`0` 表示发射后立即返回 `fleetkite_job_id`（fire-and-forget） |
| `notify` | `array<string>` | 当前任务最终状态为 `changed` 时要通知执行的 handler 名称列表 |
| `diff` | `boolean` | 当 CLI 启用 `--diff` 时，单个任务可设为 `false` 以屏蔽差异展示（建议含密钥任务同步配合 `no_log: true`） |
| `no_log` | `boolean` | 为 `true` 时屏蔽日志输出、差异与桌面明细记录，且结果不写入跨 Play 事实缓存 |
| `run_once` | `boolean` | 每个 `serial` 批次由首台可用主机执行一次，结果与事实共享给同批参与主机 |
| `timeout` | `string` / `integer` | 单次任务动作的时限，如 `500ms`、`2m` 或整数秒。优先于运行默认任务超时 |
| `delegate_to` | `string` | 将本任务委托到清单中另一台主机 IP 执行（使用该主机的连接并临时替换 `ip` / `user`） |
| `connection` | `string` | 覆盖连接模式：`ssh` 或 `local` |
| `become` | `boolean` | 覆盖全局提权开关（`true` / `false`） |
| `become_method` | `string` | 覆盖提权方式：`sudo` 或 `su` |
| `become_user` | `string` | 覆盖提权目标用户名 |
| `become_password` | `string` | 覆盖提权密码（支持 Vault） |
| `block` | `array<Task>` | 主任务块可嵌套。子任务继承标签、提权、连接、委托和 `ignore_errors` 等设置，可显式覆盖。块本身禁用 `loop` |
| `rescue` | `array<Task>` | 当 `block` 内有任务失败时执行；若 `rescue` 全部成功，异常被捕获恢复，Play 继续执行 |
| `always` | `array<Task>` | 无论 `block` 与 `rescue` 成功或失败，离开该块前必然执行的清理任务 |
| `compensate` | `array<Task>` | 附着在普通任务上的回滚步骤列表；若该任务成功执行后当前 Play 在后续步骤失败，将按 LIFO 逆序执行已注册的补偿任务 |

- 任务控制字段严格区分类型。`no_log`、`become`、`run_once`、`ignore_errors` 使用布尔值。子任务显式设置 `ignore_errors: false` 可覆盖父级。内联任务、动态包含和静态角色均接受正整数秒或正时长作为 `timeout`。
- `retries` 和 `delay` 使用整数，非正值分别沿用默认的 3 次和 5 秒。正数 `delay` 最多为 9,223,372,036 秒。`async`、`poll` 使用非负整数秒，正值 `async` 仅适用于 `shell`。
- 动态任务与角色包含共用 64 层上限，同一调用链检测到循环时停止。重试以最终成功状态发布缓存事实和通知。`run_once` 块中成功缓存的事实会同步给同批参与主机，后续未缓存的同名赋值只影响当前 Play。
- SSH 连接池的 `max_pool_size` 同时限制已建立的连接和正在拨号的名额。每个活动租约独占连接，归还后可复用。满池时可淘汰空闲连接，全部名额都在使用时立即报错。

#### 从旧版 `run_once` 迁移

未设置 `serial` 时整个 Play 是一批。设置 `serial: 2` 时，例如四台主机会分成两批，任务最多实际执行两次。每批的首台可用主机决定是否执行，后续任务可以在同批任一主机读取注册值。只允许整个 Play 执行一次的动作应绑定到一个明确的清单主机，或放入单独面向该主机的 Play。

```yaml
- name: 读取本批发布标识
  type: shell
  run_once: true
  args:
    command: "printf '%s' release-2026"
  register: release_marker

- name: 验证本批发布标识
  type: assert
  args:
    that: ['release_marker.stdout == "release-2026"']
```

桌面运行详情在实际执行的主机上显示任务结果，其他主机的任务行标为跳过并注明共享来源。旧执行记录继续按记录时的原始事件回放。

任务超时可在桌面任务表单设置，或在运行项目时设置本次运行的默认值。CLI 使用 `--task-timeout 2m`，旧 `--timeout` 仍作为 SSH 连接时限与同步动作的后备值。任务级超时适用于每次动作尝试。外置插件继续受 60 秒上限保护。异步任务的 `async` 控制远端进程时限，显式任务超时或运行默认任务超时另约束控制端启动和等待。

---

## 第 3 章：高级变量、主机事实、模板与表达式

### 3.1 变量来源、作用域与初始化优先级

理解变量在何时写入、作用域多大、谁会覆盖谁，是编写复杂多阶段剧本的关键。

在每一个 Play 为每台主机启动执行时，都会创建独立的 `VariableStore`，并严格按以下顺序**从低到高**写入初始变量（**靠后序号覆盖前面同名键**）：

| 优先级（由低到高） | 来源 | 作用域 / 说明 |
| --- | --- | --- |
| **1（最低）** | 剧本顶层 `vars` + Play 静态 `roles` 的 `vars/main.yml` | 全局级；后加载角色的 `vars/main.yml` 会合并入 `GlobalVars` |
| **2** | 清单主机与分组变量（`TargetVars`） | 按顺序合并：`group_vars/all` & `inventory.all.vars` → 按组名字母序合并所属分组的 `inventory.<group>.vars` 与 `group_vars/<group>` → `host_vars/<ip\|name>` → `inventory.<group>` 内联主机变量 → `servers[].vars` |
| **3** | 本机前置 Play 事实缓存 | 前面已执行完毕的 Play 中由 `setup`（含 `gather_facts`）与 `set_fact`（显式 `cacheable: true`）保存到全局事实缓存的键值 |
| **4** | 当前 `play.vars` | 仅限当前 Play 阶段内部使用 |
| **5** | 命令行变量（`--var-file`、`-e`、`--extra-vars`） | 按在命令行中出现的先后顺序依次覆盖，最高静态外部注入 |
| **6（连接保留键）** | 运行时自动注入连接内置变量 | `ip`、`user`、`inventory_hostname`、`port`、`key_path`（非空时）、`password`（敏感）、`root_password`（敏感）及只读 `hostvars` |

**Play 运行期动态变更**（按执行先后直接更新当前主机当前 Play 的 `VariableStore`）：

1. Play 开头的自动 `gather_facts`（写入 `fleetkite_*`）；
2. 任务内的 `setup` 插件（写入/刷新 `fleetkite_*`）；
3. `set_fact` 插件（立即写入当前 `VariableStore`；若 `cacheable: true` 则同时持久写入跨 Play 事实缓存）；
4. 任意任务的 `register`（将当次执行结果对象写入指定变量名）；
5. `expect` 插件的可选 `output_var`；
6. `include_vars` 与 `include_role`（的 `vars_from`）在执行到达该任务时即时合并变量。

### 3.2 跨 Play 传递与 `hostvars` 跨主机引用

> [!IMPORTANT]
> FleetKite 中每个 Play 都会为每台主机重建 `VariableStore`：
> - 上一个 Play 中的 `register` 变量、普通 `set_fact`（未写 `cacheable: true`）和上一个 Play 的 `play.vars`，**不会**自动带入下一个 Play。
> - 只有 **`setup` 采集的 `fleetkite_*` 事实** 以及 **`set_fact` 中显式设置 `cacheable: true` 的变量**，才会存入全局事实缓存，在后续 Play 中自动恢复，并暴露给 `hostvars`。

#### `hostvars` 的生成时机与键名规则

开发版中，读取返回的字典与列表均为副本，修改副本不会改变下一次读取。单主机字段可按索引读取。遍历整个清单仍会复制所有主机数据，大型清单建议只取所需字段。

在**每一个 Play 启动前**，执行器会截取一次全局事实快照（`snapshotFacts`）：

- **同步范围**：因此，同一 Play 内某个主机动态 `set_fact` 的结果，不会实时出现在同一 Play 中另一台主机的 `hostvars` 里；跨主机协作需要拆分为 **Play 1（采集/计算并缓存）→ Play 2（通过 `hostvars` 读取其他主机数据）**。
- **数据结构**：每台主机在 `hostvars[label]` 下包含其静态目标变量（`TargetVars`，自动剔除敏感字段）、`inventory_hostname`、`port`，以及 `facts` 子对象（存放所有通过 `setup` 或 `set_fact cacheable: true` 缓存的变量）。
- **索引键（`label`）规则**：
  - 当该主机的 IP 在 `servers` 清单中唯一时：可同时通过 `hostvars["192.0.2.10"]` 或 `hostvars["ops@192.0.2.10:22"]` 访问；
  - 若清单中有多台目标使用同一 IP，已登记的资产使用 `hostvars["asset:<资产ID>"]`，其余目标使用 `hostvars["endpoint:user@ip:port"]`。IPv6 地址在端点中使用方括号。
- **安全过滤**：事实和 `hostvars` 会剔除敏感字段（如 `password`、`secret` 和 `token`）、嵌套的 `hostvars`、Vault 密文和含已知敏感值的字符串。列表保留原位置，敏感项替换为 `null` 或空字符串。

```yaml
# 跨 Play + hostvars 跨主机汇总示例
plays:
  - name: Play 1 - 各数据库节点生成状态标记并持久化缓存
    hosts: db
    tasks:
      - name: 获取集群标识
        type: shell
        args:
          command: "hostname -s"
        register: host_short
        changed_when: "false"

      - name: 持久化写入缓存事实（供后续 Play 与 hostvars 读取）
        type: set_fact
        args:
          db_node_name: "{{ host_short.stdout }}"
          cacheable: true

  - name: Play 2 - 应用服务器通过 hostvars 读取主库 IP 与节点名
    hosts: app
    tasks:
      - name: 展示主库信息
        type: debug
        args:
          msg: "Primary DB={{ hostvars['192.0.2.20'].inventory_hostname }}, name={{ hostvars['192.0.2.20'].facts.db_node_name }}, OS={{ hostvars['192.0.2.20'].facts.fleetkite_os_family }}"
```

### 3.3 内置系统变量与 `setup` / `gather_facts` 事实清单

#### 1. 执行器内置变量

- `ip`：当前连接目标主机的 IP/地址（`delegate_to` 时临时切换为委托目标 IP）；
- `user`：当前 SSH 登录用户名；
- `port`：当前 SSH 端口号；
- `inventory_hostname`：当前主机在清单中的原始 `ip` 字段（受 `delegate_to` 影响外保持不变）；
- `key_path`：当前主机使用的私钥路径（配置时存在）；
- `hostvars`：跨主机事实与静态变量快照；
- `item`：当前循环轮次的元素；当 `loop` 是映射（dict）时，`item` 为 `{ key: "...", value: ... }`；当启用 `loop_control.indexed_items: true` 时，`item` 变为 `{ index: 0, value: ... }`，且同时直接提供 `index` 和 `value`。

#### 2. `setup`（及默认 `gather_facts`）采集的 `fleetkite_*` 变量

| 变量名 | 示例值 / 结构 | 说明 |
| --- | --- | --- |
| `fleetkite_id` | `"ubuntu"` / `"rocky"` | 来自 `/etc/os-release` 的 `ID`（及其他 `/etc/os-release` 小写键如 `fleetkite_version_id`、`fleetkite_pretty_name`） |
| `fleetkite_os_family` | `"Debian"` / `"RedHat"` / `"SUSE"` / `"Archlinux"` / `"Alpine"` | 发行版家族归一化名称 |
| `fleetkite_architecture` | `"x86_64"` / `"aarch64"` / `"arm64"` | 来自 `uname -m` |
| `fleetkite_kernel` | `"6.8.0-45-generic"` | 来自 `uname -r` |
| `fleetkite_hostname` | `"web-01"` | 来自 `hostname` |
| `fleetkite_date_time.iso8601` | `"2026-11-27T05:10:00Z"` | 目标端时间对象 |
| `fleetkite_processor_vcpus` | `4` | CPU 逻辑核心数 |
| `fleetkite_processor_count` | `4` | 处理器线程记录数 |
| `fleetkite_processor` | `["Intel(R) Xeon..."]` | CPU 型号名称列表 |
| `fleetkite_memtotal_mb` / `fleetkite_memfree_mb` | `4096` / `1820` | 物理总内存 / 可用空闲内存（MiB，来自 `/proc/meminfo` `MemAvailable`/`MemFree`） |
| `fleetkite_swaptotal_mb` / `fleetkite_swapfree_mb` | `2048` / `2048` | Swap 总量与空闲（MiB） |
| `fleetkite_mounts` | `[{ device, size_total, size_available, mount }]` | 挂载点磁盘列表（容量单位为 MiB） |
| `fleetkite_default_ipv4` | `{ interface, gateway, address }` | 默认路由出口网卡、网关与 IPv4 地址（`ip route` 获取） |

### 3.4 `register` 结构与 `loop` 循环注册行为

1. **展平结构**：`register: my_res` 会生成一个直接包含 `status`、`msg` 以及插件所有返回字段的平面对象：
   - 通用字段：`my_res.status`（`"ok"` / `"changed"` / `"failed"` / `"skipped"`）、`my_res.msg`；
   - 插件字段直接挂载在第一层，例如 `my_res.rc`、`my_res.stdout`、`my_res.stdout_lines[0]`、`my_res.exists`、`my_res.status_code`、`my_res.json`。**不要**像 Ansible 那样多写一层 `.data` 或 `.stat`！

2. **循环结果** — 循环结束后，`my_res.results` 包含已处理的各项，按执行计划顺序排列，每项包含 `item`、状态及插件数据。条件不满足的项标记 `skipped: true`。未忽略的失败结束循环，已处理的结果仍可在 `rescue` 中读取。顶层保留最后一次实际执行的字段，另提供汇总布尔值 `changed` 和 `failed`。
   - 读取第一项输出可用 `my_res.results[0].stdout`。循环委托或异步任务可以从列表读取每项结果，例如 `jobs.results[0].fleetkite_job_id`。
   - 预演中可能出现跳过结果，依赖工作产物的后续任务应先检查状态。

### 3.5 敏感变量保护、`***MASKED***` 脱敏与 Vault

FleetKite 内置多层凭据保护机制：

1. **自动识别的敏感键**：
   - 精确键名：`password`、`root_password`、`secret`、`api_key`、`token`、`private_key`、`auth`（以及 `global.sensitive.keywords` 配置项）；
   - 模糊子串匹配：包含 `password`、`secret`、`token`、`key`、`auth`、`credential`、`passphrase`、`cookie` 的变量名（以及 `global.sensitive.patterns`）。
   - 开发版在创建执行器时保存当前剧本的 `global.sensitive` 规则快照。加载其他剧本不会改变这些规则。补偿任务沿用原任务的脱敏规则，并读取登记补偿时保存的变量副本。
2. **`***MASKED***` 与 `GetSensitive` 分流**：
   - 执行器运行期日志、错误消息以及 `debug` 打印普通模板视图（`GetAllForTemplate()`）时，敏感键会被替换为 `***MASKED***`；直接用 `vs.Get()` 读取精确敏感键名返回空字符串。
   - 而在 `template`、`expect`、`transfer_file`、`http` 等插件渲染目标文件或凭据头时，会通过安全解析器（`GetSensitive()`）在内存中自动取出**Vault 解密后的真实明文**，同时立即把真实明文值注册进日志脱敏器（Redactor），防止日志与 Diff 意外回显。
3. **Vault 加密**：通过 `fleetkite vault encrypt` 配合环境变量 `FLEETKITE_VAULT_PASS` 生成 `$FLEETKITEVAULT$...` 密文，可安全存放在剧本、清单或 `group_vars` 中。

### 3.6 模板插值、内置过滤器与 `gotmpl` 引擎

#### 1. 默认 `{{ ... }}` 插值与全部可用过滤器

FleetKite 在任务参数渲染及 `template` 插件（`engine: default`）中使用轻量级模板插值，支持点号访问嵌套字典及数组下标（如 `{{ fleetkite_mounts[0].mount }}`、`{{ cmd_res.stdout_lines[1] }}`），并内置以下 **14 个过滤器**（不可使用未列出的 Jinja2 过滤器）：

| 过滤器 | 用法示例 | 作用 |
| --- | --- | --- |
| `default('val')` | `{{ http_port \| default('8080') }}` | 当变量未定义或为空字符串时返回 `'val'` |
| `upper` / `lower` | `{{ env \| upper }}` | 字符串转全大写 / 全小写 |
| `trim` | `{{ res.stdout \| trim }}` | 去除首尾空白符 |
| `int` / `string` / `bool` | `{{ port_str \| int }}`、`{{ flag \| bool }}` | 类型转换（`bool` 识别 `true/yes/1` 与 `false/no/0`） |
| `replace('old','new')` | `{{ host \| replace('.','-') }}` | 替换全部子串（注意单引号紧贴逗号参数分隔 `'old','new'`） |
| `dirname` / `basename` | `{{ cfg_path \| dirname }}` | 取路径父目录 / 文件名 |
| `first` / `last` | `{{ items \| first }}` | 取数组第一个 / 最后一个元素 |
| `map(attribute='k')` | `{{ fleetkite_mounts \| map(attribute='mount') }}` | 从对象列表中提取指定键的值组成数组 |
| `json_query('path')` | `{{ api_res.json \| json_query('items[0].id') }}` | 从对象或 JSON 字符串中按点路径、`[idx]` 与 `*` 提取子值 |

> [!NOTE]
> - 默认普通插值遇到未定义的变量且未加 `default(...)` 时，会**保留原始文本** `{{ missing_var }}`（而调用外部扩展插件时则执行严格的 `RenderTypedTemplate` 校验，未解析占位符直接报错拦截）。
> - `template` 插件使用 `engine: default` 时**不支持 `{% if %}` 或 `{% for %}` 控制块**；若模板文件需要条件判断或循环遍历，请改用 `engine: gotmpl`。

#### 2. `template` 插件的 `engine: gotmpl`

设置 `args.engine: gotmpl`（可选 `delimiters: ["[[", "]]"]` 避免与内层文件本身的 `{{ }}` 冲突）即可启用 Go 标准 `text/template` 引擎，并默认开启 `missingkey=error`（引用缺失字段立即失败）。内置模板辅助函数包括：

`upper`、`lower`、`trim`、`quote`、`basename`、`dirname`、`replace`、`split`、`join`、`default`、`indent`、`toJson`、`toYaml`。

### 3.7 CEL 条件与状态覆盖表达式

`when`、`assert.that`、`failed_when`、`changed_when`、`until` 全部由 **CEL（Common Expression Language）** 引擎求值：

- **直接引用打平属性**：嵌套字典会自动按点路径注入环境，如 `when: "fleetkite_os_family == 'Debian' && fleetkite_processor_vcpus >= 2"`、`assert.that: ["probe.status_code == 200", "file_stat.exists"]`。
- `'worker' in group_names` 检查列表成员，`'owner' in labels` 检查字典键。右侧为字符串时，`'error' in result.stdout` 和 `result.stdout contains 'error'` 都用于查找子串。引号内的文本保持原样。嵌套字段与带点的同名变量同时存在时，优先使用嵌套字段。
- **`failed_when` 与 `changed_when` 专有上下文**：求值时可直接使用当前任务尚未提交的返回对象，同时支持两种写法：
  1. 对象属性形式：`result.rc != 0`、`"'ERROR' in result.stdout"`、`result.status == 'failed'`；
  2. 下划线快捷变量形式：`result_rc != 0`、`result_msg`、`result_status`、`"'FATAL' in result_stdout"`。
- **`until` 轮询变量规则**：当使用 `until` 时，若未写 `register`，执行器自动使用 `result` 作为默认注册变量名；表达式中既可写 `health.status_code == 200`，也可直接引用当轮返回数据的顶层键（如 `rc == 0`、`exists`）。

---

## 第 4 章：内置插件与编排指令完整参考

### 4.0 能力与行为速查表

FleetKite 当前内置 **27 个插件** 与 **3 个编排指令**（与 `fleetkite plugins list` 输出一致）：

| 名称 | 分类 | `--check` 预演 | `--diff` | `connection: local` | `become` 提权 | 典型 `register` 返回字段 |
| --- | --- | --- | --- | --- | --- | --- |
| `include_tasks` | 编排指令 | 继承子任务行为 | 取决于子任务 | 支持 | 继承到子任务 | — |
| `include_vars` | 编排指令 | 继承/正常加载 | — | 支持 | — | — |
| `include_role` | 编排指令 | 继承子任务行为 | 取决于子任务 | 支持 | 继承到子任务 | — |
| `shell` | 命令执行 | 跳过 | — | 支持 | 支持 | `stdout`, `stdout_lines`, `rc` |
| `async_status` | 异步查询 | 支持（只读） | — | 仅 SSH | — | `fleetkite_job_id`, `finished`, `rc`, `stdout` |
| `expect` | 交互命令 | 跳过 | — | 仅 SSH | 支持 | `command`, `output`, (`error`) |
| `setup` | 事实采集 | 支持（只读） | — | 支持 | — | `fleetkite_*` 全部主机事实 |
| `set_fact` | 变量注册 | 支持 | — | 支持 | — | `set_facts`, `cacheable` |
| `debug` | 调试输出 | 支持 | — | 支持 | — | `msg` / (`var`, `value`) / `variables` |
| `assert` | 断言校验 | 支持 | — | 支持 | — | `msg`, `evaluated`, `successful`, (`failed`, `failed_messages`) |
| `fail` | 主动失败 | 支持 | — | 支持 | — | `msg` |
| `file` | 路径管理 | 支持 | — | 支持 | 支持 | `status`, `msg` |
| `stat` | 文件元数据 | 支持（只读） | — | 支持 | — | `exists`, `path`, `name`, `size`, `perms`, `user`, `group`, `mtime`, `atime`, `isdir`, `isreg`, `islnk`, `checksum`, `md5` |
| `lineinfile` | 文本行编辑 | 支持 | 支持 | 支持 | 支持 | `diff`（开启 `--diff` 时） |
| `transfer_file` | SFTP 传输 | 支持 | 支持 | 仅 SSH | 支持 | `diff`（文本单文件 `--diff` 时） |
| `template` | 模板渲染 | 支持 | 支持 | 支持 | 支持 | `diff`（开启 `--diff` 时） |
| `unarchive` | 归档解压 | 支持 | — | 支持 | 支持 | `src`, `dest` |
| `get_url` | 远端下载 | 支持 | — | 支持 | 支持 | `url`, `dest` |
| `http` | HTTP 请求 | 仅放行只读方法 | — | 支持 | — | `status_code`, (`json`), (`content`) |
| `wait_for` | 端口/文件等待 | 支持（只读） | — | 支持（文件和 TCP） | — | `status`, `msg` |
| `user` | Linux 用户 | 跳过 | — | 仅 SSH | 支持 | (`stdout`) |
| `cron` | 计划任务 | 支持 | — | 仅 SSH | 支持 | `status`, `msg` |
| `apt` | Debian 软件包 | 支持 | — | 仅 SSH | 支持 | `status`, `msg` |
| `yum` / `dnf` | RedHat 软件包 | 支持 | — | 仅 SSH | 支持 | `status`, `msg` |
| `service` | 通用服务 | 支持 | — | 仅 SSH | 支持 | `status`, `msg` |
| `systemd` | Systemd 单元 | 跳过 | — | 仅 SSH | 不支持（需直连特权用户） | `status`, `msg` |
| `git` | Git 仓库 | 跳过 | — | 仅 SSH | — | `status`, `msg` |
| `docker` / `podman` | 容器管理 | 跳过 | — | 仅 SSH | — | `status`, `msg` |

> [!TIP]
> 任何插件均可在终端用 `./fleetkite plugins show <名称>` 查看即时注册参数与最小可运行片段。

---

### 4.1 流程与动态包含指令（3 个）

#### 1. `include_tasks` — 动态包含任务文件
- **用途**：运行到达该步骤时从本地读取一个 YAML 任务列表文件并按顺序展开执行。`validate` / `inspect` 对主剧本离线校验时仅记录声明，实际内容在运行期加载；支持继承父任务的 `when`（逐一评估）、`tags`、`become*`、`connection`、`delegate_to`。
- **输入参数**：
  - `file`（`string`，**必填**）：目标 YAML 任务文件路径；支持变量插值。在主剧本中相对工作区解析；在角色内优先按 `当前任务目录 -> roles/<name>/tasks/ -> roles/<name>/` 查找。
- **示例**：
  ```yaml
  # 根据主机系统家族按需加载对应初始化任务文件
  - name: 加载发行版专属软件安装流程
    type: include_tasks
    when: "fleetkite_os_family == 'Debian'"
    args:
      file: "tasks/debian_setup.yml"
  ```

#### 2. `include_vars` — 运行期动态合入变量文件
- **用途**：读取 YAML 字典文件并即时合并进当前主机当前 Play 的 `VariableStore`（覆盖同名已有变量）。
- **输入参数**：
  - `file`（`string`，**必填**）：变量 YAML 文件路径，支持变量插值。在角色内优先按 `roles/<name>/vars/ -> 当前任务目录 -> roles/<name>/` 查找。
- **示例**：
  ```yaml
  # 按环境或系统发行版动态加载覆盖参数
  - name: 加载对应环境配置变量
    type: include_vars
    args:
      file: "vars/{{ app_env }}.yml"

  - name: 引用刚合入的变量
    type: debug
    args:
      msg: "Loaded API endpoint: {{ api_base_url }}"
  ```

#### 3. `include_role` — 动态调用角色
- **用途**：按需在任意任务位置、配合 `when` / `loop` 执行指定角色的任务文件，并将该角色的变量与 `handlers` 动态合入当前主机与当前 Play 队列。
- **输入参数**：
  - `name`（`string`，**必填**）：角色目录名（单级安全名称，支持变量插值）。
  - `tasks_from`（`string`，可选，默认 `"main"`）：加载 `roles/<name>/tasks/` 下的指定文件（可省略 `.yml`/`.yaml` 后缀）。
  - `vars_from`（`string`，可选）：加载 `roles/<name>/vars/` 下变量文件；未显式指定且默认 `main` 不存在时跳过，显式指定不存在时报错。
  - `handlers_from`（`string`，可选）：加载 `roles/<name>/handlers/` 下处理器并注册到当前 Play 的 `handlers` 队列。
- **示例**：
  ```yaml
  # 按条件仅对特定节点动态触发角色中的某个维护子流程
  - name: 执行数据库备份子流程
    type: include_role
    when: "'db' in group_names_hint"
    args:
      name: postgres
      tasks_from: backup
      vars_from: prod
      handlers_from: main
  ```

---

### 4.2 命令执行、交互与异步插件（3 个）

#### 4. `shell` — 执行远端或控制端 Shell 命令
- **用途**：在远程 SSH 主机执行命令，或在 `connection: local` 下调用本机 `/bin/sh -c`（Windows 下 `cmd.exe`）执行命令；亦内置可选交互问答对 `expect_pairs`。
- **特性**：`--check` 跳过；支持 `connection: local`、`become`、`async`/`poll`。
- **输入参数**：
  - `command`（`string`，**必填**）：待执行命令文本（支持 `{{ ... }}` 与安全凭据渲染）。
  - `expect_pairs`（`array<{prompt, answer}>`，可选）：仅同步 SSH 使用。每项须含提示符正则和字符串回复。
  - `end_prompt`（`string`，可选，默认 `"[#$]\\s*$"`）：交互模式结束提示符正则。
- **`register` 输出字段**：
  - 同步模式：`rc`（`integer`，退出码）、`stdout`（`string`，裁剪空白的标准输出+错误合并文本）、`stdout_lines`（`array<string>`，按行拆分结果）。**注意**：命令退出码非 0 时任务本身状态为 `failed`（但同时返回以上字段），若需将非零退出码当作正常检查请配合 `ignore_errors: true` 或 `failed_when` / `changed_when`。
  - 异步发射（`async > 0, poll: 0`）：`fleetkite_job_id`、`pid`、`started: true`、`output_file`、`async`、`poll`；若 `poll > 0` 轮询结束后追加 `finished: true`、`rc`、`stdout`。
- **示例**：
  ```yaml
  # 只读检查服务版本并引用输出行
  - name: 查询 Nginx 版本（只读不报 changed）
    type: shell
    changed_when: "false"
    args:
      command: "nginx -v 2>&1"
    register: nginx_ver

  - name: 校验输出内容
    type: assert
    args:
      that:
        - "nginx_ver.rc == 0"
        - "'nginx/' in nginx_ver.stdout"

  # 长时间任务：后台异步执行并在后续步骤轮询查询
  - name: 后台运行耗时索引构建
    type: shell
    async: 120
    poll: 0
    args:
      command: "sleep 3 && echo REINDEX_OK"
    register: reindex_job
  ```

#### 5. `async_status` — 查询独立异步任务状态
- **用途**：查询之前由 `shell` 配 `async > 0, poll: 0` 启动的远端异步任务。
- **特性**：只读查询，支持 `--check`；多次查询安全，不会清理 `/tmp/<jid>`。注意被查询任务以非零退出码结束时，该任务返回结果中记录真实 `rc` 但查询动作自身不会报错中断。
- **输入参数**：
  - `jid`（`string`，**必填**）：异步任务注册结果中的 `fleetkite_job_id`（格式 `fleetkite_async_<纳秒时间戳>`）。
- **`register` 输出字段**：
  - 运行中：`fleetkite_job_id`、`finished: false`
  - 已完成：`fleetkite_job_id`、`finished: true`、`rc`（`integer`）、`stdout`（`string`）
- **示例**：
  ```yaml
  # 配合 until 轮询等待前述后台任务结束，再断言退出码
  - name: 轮询等待异步构建完成
    type: async_status
    args:
      jid: "{{ reindex_job.fleetkite_job_id }}"
    register: job_state
    until: "job_state.finished == true"
    retries: 20
    delay: 2

  - name: 验证异步任务成功
    type: assert
    args:
      that:
        - "job_state.rc == 0"
        - "job_state.stdout == 'REINDEX_OK'"
  ```

#### 6. `expect` — 交互式 PTY 命令自动应答
- **用途**：为带交互提示（如初始化脚本、密码确认、`passwd` 等）的命令提供正则匹配与自动回复（支持从 Vault 解密安全应答文本）。
- **特性**：`--check` 跳过；仅 SSH；支持 `become`；强烈建议涉密任务开启 `no_log: true`。
- **输入参数**：
  - `command`（`string`，**必填**）：要运行的命令。
  - `responses`（`object`，**必填**）：`提示正则 -> 回复内容` 字典，均支持安全模板渲染。
  - `timeout`（整数或十进制字符串，可选，默认 `30`）：正整数秒。
  - `end_prompt`（`string`，可选，默认 `#|\$|\%|\>`）：识别命令结束回归 Shell 提示符的正则。
  - `chdir`（`string`，可选）：执行前先切换到的远程工作目录。
  - `output_var`（`string`，可选）：除 `register` 外，额外将交互全部输出直接写入该变量名。
- **`register` 输出字段**：`command`（渲染后命令）、`output`（交互终端输出文本）；失败时额外带 `error`。
- **示例**：
  ```yaml
  # 自动化交互确认脚本，屏蔽日志防止泄露内部口令
  - name: 交互式初始化测试凭证
    type: expect
    no_log: true
    args:
      command: "/usr/local/bin/init-tool.sh"
      chdir: "/opt/tool"
      timeout: 60
      responses:
        "Enter passphrase:": "{{ tool_vault_secret }}"
        "Confirm \\(yes/no\\):": "yes"
      output_var: init_raw_log
    register: expect_res
  ```

---

### 4.3 变量、事实、调试与断言插件（5 个）

#### 7. `setup` — 采集 Linux 主机系统事实
- **用途**：收集受控主机操作系统、CPU、内存、挂载点、默认网卡 IPv4 及 `/etc/os-release` 字段并注入当前 `VariableStore`（`fleetkite_*`）。Play 默认开启 `gather_facts: true` 已会在阶段开始时自动执行一次；如果将 `gather_facts: false` 或需要刷新某项硬件变化后的状态，可显式调用。
- **特性**：只读，支持 `--check` 与 `connection: local`；执行成功的结果自动同步进跨 Play 事实缓存和 `hostvars`。
- **输入参数**：无。
- **`register` 输出字段**：完整 `fleetkite_*` 键值集合（同时已自动平铺写入当前主机变量作用域，无需 `register` 即可直接访问 `{{ fleetkite_os_family }}`）。
- **示例**：
  ```yaml
  - name: 显式采集/刷新系统事实
    type: setup
    register: sys_facts
  ```

#### 8. `set_fact` — 动态定义变量与跨 Play 持久化缓存
- **用途**：在任务运行期计算并设置自定义变量，供本主机后续任务使用；配合 `cacheable: true` 可持久化到后续 Play 与 `hostvars`。
- **特性**：支持 `--check` 与 `connection: local`。
- **输入参数**：
  - 任意自定义键名 `args.<var_name>`（`any`）：保留原始数据类型（数字、布尔、字符串、列表、字典）。支持对字符串和嵌套结构递归渲染 `{{ ... }}` 占位符。
  - `cacheable`（`boolean`，可选，默认 `false`）：为 `true` 时写入跨 Play 事实缓存（敏感值仍受脱敏过滤限制）。
- **`register` 输出字段**：`set_facts`（写入的变量名列表）、`cacheable`（布尔值）。
- **示例**：
  ```yaml
  # 设置基于系统家族的包名变量及跨 Play 共享标记
  - name: 推导日志目录并缓存主机状态
    type: set_fact
    args:
      app_port: 8443
      log_dir: "/var/log/{{ fleetkite_hostname }}"
      deploy_ready: true
      cacheable: true
  ```

#### 9. `debug` — 打印调试文本或变量值
- **用途**：在执行输出中打印指定消息、变量路径内容（受 `***MASKED***` 保护），或在两者皆省略时打印当前全部变量快照。
- **特性**：支持 `--check` 与 `connection: local`；默认返回 `status: ok`（不计作变更）。
- **输入参数**：
  - `msg`（`string`，可选）：格式化消息字符串（`var` 与 `msg` 优先处理 `var`）。
  - `var`（`string`，可选）：变量名或点路径（如 `res.stdout`、`fleetkite_default_ipv4.address`）。
  - `verbosity`（非负整数或十进制字符串，可选，默认 `0`）：当值 `> 0` 时直接跳过输出（当前未提供提升控制台 verbosity 级别的参数）。
- **`register` 输出字段**：指定 `var` 时返回 `var`、`value`；指定 `msg` 时返回 `msg`；均省略时返回 `variables`。
- **示例**：
  ```yaml
  - name: 打印探测到的网卡主 IP
    type: debug
    args:
      var: fleetkite_default_ipv4.address
  ```

#### 10. `assert` — 条件断言
- **用途**：验证一条或多条 CEL 表达式是否全为真；任意一条为假即判定任务失败并终止流程（除非 `ignore_errors: true` 或被 `rescue` 捕获）。
- **特性**：支持 `--check` 与 `connection: local`。
- **输入参数**：
  - `that`（`string` 或 `array<string>`，**必填**）：CEL 条件或条件列表。
  - `success_msg`（`string`，可选）：全部通过时消息。
  - `fail_msg`（`string`，可选）：断言失败时输出消息。
  - `quiet`（`boolean`，可选，默认 `false`）：为 `true` 时成功场景不携带 `evaluated`/`successful` 统计输出。
- **`register` 输出字段**：成功时含 `msg`、`evaluated`（总数）、`successful`（通过数）；失败时追加 `failed`（失败数）、`failed_messages`。
- **示例**：
  ```yaml
  - name: 校验生产主机最低硬件规格
    type: assert
    args:
      that:
        - "fleetkite_processor_vcpus >= 2"
        - "fleetkite_memtotal_mb >= 1800"
      fail_msg: "主机 {{ ip }} CPU 或内存不足，无法继续部署"
      success_msg: "硬件校验通过"
  ```

#### 11. `fail` — 主动中断当前主机执行
- **用途**：显式抛出可控的业务报错消息（推荐通过任务级 `when` 控制是否触发，搭配 `block` / `rescue` 或直接熔断）。
- **特性**：支持 `--check` 与 `connection: local`。
- **输入参数**：
  - `msg`（`string`，可选，默认 `"Failed as requested from task"`）：失败错误消息。
  - `when`（`string`，可选）：插件内简单布尔条件；**推荐使用任务级 CEL `when`**。
- **`register` 输出字段**：`msg`。
- **示例**：
  ```yaml
  - name: 禁止在非 Linux 兼容发行版继续
    type: fail
    when: "fleetkite_os_family != 'Debian' && fleetkite_os_family != 'RedHat'"
    args:
      msg: "当前不受支持的系统家族: {{ fleetkite_os_family }}"
  ```

---

### 4.4 文件、模板与传输插件（7 个）

#### 12. `file` — 路径创建、目录、空文件触达、权限与删除
- **用途**：幂等管理文件/目录存在性与权限/属主。
- **特性**：支持 `--check`；支持 `connection: local`（本机仅支持 `file`/`directory`/`touch`/`absent` 及 `mode`，不支持 `owner`/`group`）；远程操作支持 `become` 提权；`state: absent` 删除保护 `/etc` 等高危根目录（但仍可递归删除常规非空子目录，**请核对路径安全**）。
- **输入参数**：
  - `path`（`string`，**必填**）：目标路径（支持 `{{ ... }}` 渲染，远程建议绝对路径）。
  - `state`（`string`，可选，默认 `"file"`）：`"file"`（路径须存在或用于修改属性）、`"directory"`（递归创建目录）、`"touch"`（不存在则创建空文件或更新时间戳）、`"absent"`（删除文件或递归删除目录）。
  - `mode`（`string`，可选）：八进制权限字符串，**务必加引号**如 `'0755'`、`'0644'`（防止 YAML 当八进制数值解析）。
  - `owner` / `group`（`string`，可选）：目标属主 / 属组名（仅 SSH 模式生效）。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  # 幂等创建服务专用配置与日志目录
  - name: 创建应用运行目录
    type: file
    become: true
    args:
      path: "/opt/demoapp/{{ item }}"
      state: directory
      mode: "0755"
      owner: ops
      group: ops
    loop:
      - conf
      - logs
  ```

#### 13. `stat` — 读取文件/目录元数据与摘要
- **用途**：只读探测文件是否存在、文件类型、大小、权限、属主及 SHA-256 / MD5 哈希。
- **特性**：只读，支持 `--check` 与 `connection: local`。
- **输入参数**：
  - `path`（`string`，**必填**）：待检测路径。
  - `get_checksum`（`boolean`，可选，默认 `false`）：是否计算常规文件 SHA-256 哈希。
  - `get_md5`（`boolean`，可选，默认 `false`）：是否计算常规文件 MD5 哈希。
  - `follow`（`boolean`，可选，默认 `false`）：遇到符号链接时是否跟随目标元数据。
- **`register` 输出字段（直接展平在注册变量上）**：
  - 不存在时：`exists: false`、`path`；
  - 存在时：`exists: true`、`path`、`name`、`size`（整数，字节）、`perms`、`user`、`group`、`mtime`、`atime`、`isdir`、`isreg`、`islnk`、`ischr`、`isblk`、`isfifo`、`issock`；开启对应选项且为常规文件时另带 `checksum`（SHA-256）和/或 `md5`。
- **示例**：
  ```yaml
  - name: 检查配置文件是否存在及校验和
    type: stat
    args:
      path: /etc/demoapp/app.conf
      get_checksum: true
    register: cfg_stat

  - name: 当文件存在且非空时输出指纹
    type: debug
    when: "cfg_stat.exists && cfg_stat.isreg"
    args:
      msg: "size={{ cfg_stat.size }}, sha256={{ cfg_stat.checksum }}"
  ```

#### 14. `lineinfile` — 单行精确插入、替换与删除
- **用途**：幂等保障配置文件中某一行存在（支持正则匹配替换、在指定位置前/后插入、备份原文件）或删除匹配行。
- **特性**：支持 `--check`、`--diff`、`connection: local` 与 `become`（当采用 `become` 或 `local` 时采用完整文件内容快照与原子替换保证安全）。
- **输入参数**：
  - `path`（`string`，**必填**）：目标文件路径。
  - `state`（`string`，可选，默认 `"present"`）：`"present"`（确保存在）或 `"absent"`（删除匹配行）。
  - `line`（`string`，条件必填）：`state: present` 时必填；`absent` 时与 `regexp` 至少提供其一。
  - `regexp`（`string`，可选）：Go 正则表达式，用于匹配待替换（`present`）或待删除（`absent`）的已有行。
  - `create`（`boolean`，可选，默认 `false`）：文件不存在时是否允许新建。
  - `backup`（`boolean`，可选，默认 `false`）：变更前保存带时间戳 `.bak` 备份。
  - `insertafter` / `insertbefore`（`string`，可选）：插入锚点正则（支持特殊关键字 `EOF` / `BOF`）。
  - `mode` / `owner` / `group`（`string`，可选）：应用文件权限与属主。
- **`register` 输出字段**：当开启 `--diff` 且发生实际/预计变更时返回 `diff`。
- **示例**：
  ```yaml
  # 幂等关闭 SSH 密码认证并留存备份
  - name: 禁用 SSH 密码登录
    type: lineinfile
    become: true
    args:
      path: /etc/ssh/sshd_config
      regexp: "^#?PasswordAuthentication\\s+"
      line: "PasswordAuthentication no"
      backup: true
    notify:
      - 重载 SSH 服务
  ```

#### 15. `transfer_file` — SFTP 单文件、目录递归上传与远程下载
- **用途**：在控制端与远端主机间安全传输文件或整个目录（内置哈希去重、原子临时文件重命名、大小上限和目录白名单校验）。
- **特性**：支持 `--check`、支持 `--diff`（针对单文本上传）、支持 `become`（通过受控提权文件存储安全写入/拉取）；**仅限 SSH 模式**（不支持 `connection: local`）。
- **输入参数**：
  - `local_path`（`string`，**必填**）：控制端文件路径；相对路径相对角色根目录或剧本 `BaseDir` 解析，支持 `${ENV}` 和 `~/`。
  - `remote_path`（`string`，**必填**）：受控端**绝对路径**。
  - `direction`（`string`，可选，默认 `"upload"`）：`"upload"`（控制端 → 受控端）或 `"download"`（受控端 → 控制端）。
  - `recursive`（`boolean`，可选，默认 `false`）：为 `true` 时递归上传工作区内整个目录（最多 4096 项，禁止符号链接，仅支持 `upload`）。
  - `compression`（`string`，可选，默认 `"none"`）：仅在 `recursive: true` 时允许设 `"gzip"` 进行压缩流式上传。
  - `exclude`（`array<string>`，可选）：仅在 `recursive: true` 时生效，排除工作区相对路径或文件名通配模式（如 `"*.log"`、`"node_modules"`）。
  - `mode` / `owner` / `group`（`string`，可选）：设置远端目标文件权限（`become` 场景下与内容一并写入；普通 SFTP 单文件保留本地权限位）。
- **`register` 输出字段**：在开启 `--diff` 的文本单文件上传时返回 `diff`。
- **示例**：
  ```yaml
  # 递归上传静态站点（跳过临时文件并启用 gzip 压缩）
  - name: 同步静态站点文件
    type: transfer_file
    args:
      local_path: dist/web
      remote_path: /var/www/demoapp
      direction: upload
      recursive: true
      compression: gzip
      exclude:
        - "*.map"
        - ".DS_Store"
  ```

#### 16. `template` — 控制端渲染模板并安全部署
- **用途**：读取控制端模板文件，注入当前主机变量（敏感字段走内存 `secureResolver`）并在远端或本地（`local`）原子落盘，支持内容哈希幂等比对。
- **特性**：支持 `--check`、`--diff`、`connection: local`、`become`。
- **输入参数**：
  - `src`（`string`，**必填**）：控制端模板文件路径（相对当前角色根目录或剧本目录）。
  - `dest`（`string`，**必填**）：目标机写入路径。
  - `engine`（`string`，可选，默认 `"default"`）：`"default"`（轻量变量与过滤器插值）或 `"gotmpl"`（Go `text/template` 完整 `if`/`range` 与 `toJson`/`toYaml` 等函数）。
  - `delimiters`（`array<string>`，可选）：仅 `engine: gotmpl` 下可用，传两个非空且互异的定界符（如 `["[[", "]]"]`）。
  - `mode` / `owner` / `group`（`string`，可选）：目标文件权限与属主。
- **`register` 输出字段**：在开启 `--diff` 且发生变更时返回 `diff`。
- **示例**：
  ```yaml
  # 使用 Go 模板渲染带循环结构的 Nginx 配置（用 [[ ]] 避免与 Nginx 变量冲突）
  - name: 生成应用配置
    type: template
    become: true
    args:
      src: templates/app.conf.tmpl
      dest: /etc/demoapp/app.conf
      engine: gotmpl
      delimiters: ["[[", "]]"]
      mode: "0640"
    notify:
      - 重启 DemoApp
  ```

#### 17. `unarchive` — 解压压缩包至目标目录
- **用途**：将控制端本地压缩包先上传（或直接读取目标机已存在的压缩包）并解压至远端目录；支持 `connection: local` 在控制端本机解压（支持 `tar` / `tar.gz` / `tgz` / `tar.bz2` / `tbz2` / `zip`，并做严密成员路径穿越/数量/总大小检查）。
- **特性**：支持 `--check`、`connection: local`（本地不支持 `extra_opts`）、`become`。
- **输入参数**：
  - `src`（`string`，**必填**）：压缩包路径。
  - `dest`（`string`，**必填**）：目标解压目录（需已存在或随机制创建）。
  - `remote_src`（`boolean`，可选，默认 `false`）：`false` 表示从控制端上传 `src` 再解压；`true` 表示 `src` 已经在受控机上。
  - `creates`（`string`，可选）：幂等哨兵路径——若目标路径（文件或目录）已存在，则直接跳过解压返回 `ok`。
  - `extra_opts`（`string`，可选）：仅 SSH 模式下透传给 `tar` / `unzip` 的额外参数（如 `"--strip-components=1"`）。
  - `mode` / `owner` / `group`（`string`，可选）：本地模式可用于统一设定普通文件权限；远程 `mode`/`owner`/`group` 可在提权与权限设置流程中配合使用。
- **`register` 输出字段**：实际执行解压变更后包含 `src`、`dest`。
- **示例**：
  ```yaml
  - name: 解压发布包（存在 VERSION 文件时幂等跳过）
    type: unarchive
    args:
      src: fixtures/demoapp-pkg.tar.gz
      dest: /opt/demoapp
      creates: /opt/demoapp/VERSION
  ```

#### 18. `get_url` — 目标端或本地下载 HTTP(S) 资源
- **用途**：使用目标主机上的 `curl` 或 `wget`（`connection: local` 下使用 Go HTTP 客户端）下载制品文件并校验摘要。
- **特性**：支持 `--check`、`connection: local`、`become`。
- **输入参数**：
  - `url`（`string`，**必填**）：`http://` 或 `https://` 地址。
  - `dest`（`string`，**必填**）：保存路径（若以 `/` 结尾或已指向目录，自动追加 URL 文件名）。
  - `checksum`（`string`，可选）：期望校验和，格式 `<algo>:<hex>`（支持 `md5`、`sha1`、`sha256`、`sha512`，例如 `"sha256:abcd..."`）；目标文件已存在且校验一致时直接返回 `ok`。
  - `force`（`boolean`，可选，默认 `false`）：为 `true` 时即使文件存在也强制重新下载。
  - `timeout`（默认 `30`）以正整数秒指定下载超时。开发版也接受纯数字字符串。
  - `headers`（`object` 或 `string`，可选）：请求头键值对或单行 `"Key: Value"`。
  - `mode` / `owner` / `group`（`string`，可选）：下载后落盘权限。
- **`register` 输出字段**：成功变更后包含 `url`、`dest`。
- **示例**：
  ```yaml
  - name: 下载带 SHA-256 校验的发布归档
    type: get_url
    args:
      url: "https://releases.example.test/app-1.2.0.tar.gz"
      dest: /tmp/app-1.2.0.tar.gz
      checksum: "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
      mode: "0644"
  ```

---

### 4.5 HTTP 与端口/文件等待插件（2 个）

#### 19. `http` — 从控制端或受控端发起 HTTP(S) 请求
- **用途**：进行服务健康检查，或向内部 API / Webhook 发送 HTTP 请求并结构化解析响应状态、JSON 或原始响应体。

开发版在 `until` 中保护 `POST`、`PUT`、`PATCH` 和 `DELETE`。发出请求后报错会终止重试。即使 `status_code` 接受非 2xx 响应，条件未满足时也会停止并提示核实写入结果。建议用 `GET` 轮询。

- **特性**：`--check` 仅放行只读方法（`GET` / `HEAD` / `OPTIONS`），自动跳过写方法（`POST` / `PUT` / `PATCH` / `DELETE`）；默认**不跟随重定向**；支持 `connection: local`（仅允许 `location: control`）。
- **输入参数**：
  - `url`（`string`，**必填**）：目标 URL（请勿在 URL 中拼接明文账号密码；凭据请放请求头）。
  - `method`（`string`，可选，默认 `"GET"`）：`GET`、`HEAD`、`OPTIONS`、`POST`、`PUT`、`PATCH`、`DELETE`。
  - `location`（`string`，可选，默认 `"control"`）：`"control"`（由运行 FleetKite 的机器发起）或 `"target"`（经 SSH 隧道或受控端环回检测，适用于访问远端 `127.0.0.1` 内部端口）。
  - `headers`（`object`，可选）：HTTP 请求头字典（支持 Vault/敏感变量明文安全渲染）。
  - `status_code`（整数、十进制字符串或列表，可选，默认 `200`）：接受 1 到 100 个状态码，范围为 100 到 599。
  - `timeout`（整数或十进制字符串，可选，默认 `10`）：1 到 600 秒。
  - `body_format`（`string`，可选，默认 `"text"`）：`"text"` 或 `"json"`；设为 `"json"` 时尝试将响应体解码为对象并放入 `json` 字段。
  - `return_content`（`boolean`，可选，默认 `false`）：为 `true` 时将原始响应体文本暴露到 `content` 字段。
  - `json_body`（`any`，可选）：写请求附带的 JSON 请求体（会自动加 `Content-Type: application/json`）。
- **`register` 输出字段**：`status_code`（`integer`）；满足选项时附带 `json`、`content`。
- **示例**：
  ```yaml
  # 从受控端本地访问仅绑定 127.0.0.1 的健康接口并解析 JSON 状态
  - name: 探测本地微服务就绪接口
    type: http
    args:
      url: "http://127.0.0.1:8080/healthz"
      location: target
      method: GET
      status_code: [200, 204]
      body_format: json
      return_content: true
    register: api_health

  - name: 验证响应 JSON 字段
    type: assert
    args:
      that:
        - "api_health.status_code == 200"
        - "api_health.json.ready == true"
  ```

#### 20. `wait_for` — 等待 TCP 端口就绪/关闭或文件条件满足
- **用途**：轮询检测 TCP 端口监听状态、文件出现/消失或文件内正则出现/消失（常用于服务重启后就绪等待）。
- **特性**：只读等待，支持 `--check`；`connection: local` 支持文件检测和 TCP 探测。SSH 模式的 TCP 探测需要端口转发权限。
- **输入参数**：
  - `host`（`string`，可选，默认 `"127.0.0.1"`）：TCP 检测目标主机（相对于受控机连接视角）。
  - `port`（整数或十进制字符串，可选）：要检测的 TCP 端口号，范围为 1 到 65535。`port` 与 `path` 按需选一。
  - `path`（`string`，可选）：目标主机文件路径（与 `port` 二选一）。
  - `state`（`string`，可选，默认 `"started"`）：TCP 支持 `"started"` / `"stopped"`；文件支持 `"present"` / `"absent"`（对文件写法也兼容 `"started"` 表存在）。
  - `timeout`（整数或十进制字符串，可选，默认 `300`）：非负秒数，0 表示只检查一轮。
  - `delay`（整数或十进制字符串，可选，默认 `0`）：开始探测前的非负等待秒数。
  - `search_regex`（`string`，可选）：配合 `path` 使用，等待文件内容匹配该正则。
  - `exclude_regex`（`string`，可选）：配合 `path` 使用，等待文件内容不再匹配该正则。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 等待应用端口开放（最多等待 30 秒）
    type: wait_for
    args:
      host: 127.0.0.1
      port: 8080
      state: started
      delay: 1
      timeout: 30
  ```

---

### 4.6 系统账号与计划任务插件（2 个）

#### 21. `user` — 管理 Linux 用户账号
- **用途**：基于目标机 `useradd` / `usermod` / `userdel` / `chpasswd` 幂等创建、更新或删除本地用户账号。
- **特性**：`--check` 跳过；仅 SSH；支持 `become`；管理密码时建议搭配 Vault 并开启 `no_log: true`。
- **输入参数**：
  - `name`（`string`，**必填**）：账号用户名。
  - `state`（`string`，可选，默认 `"present"`）：`"present"` 或 `"absent"`。
  - `uid`（`integer` / `string`，可选）：指定数字 UID。
  - `group`（`string`，可选）：主用户组名。
  - `groups`（`array<string>`，可选）：附加用户组列表（省略时保留现有附加组，传入则精确设置）。
  - `shell`（`string`，可选）：登录 Shell（如 `"/bin/bash"`、`"/usr/sbin/nologin"`）。
  - `home`（`string`，可选）：指定家目录路径。
  - `comment`（`string`，可选）：GECOS 备注描述。
  - `create_home`（`boolean`，可选，默认 `true`）：新建用户时是否创建家目录。
  - `remove`（`boolean`，可选，默认 `false`）：`state: absent` 时是否连带清理家目录及邮件池（`-r`）。
  - `password`（`string`，可选）：账号密文或口令（强烈建议使用 Vault 密文）。
- **`register` 输出字段**：执行修改命令时返回 `stdout`。
- **示例**：
  ```yaml
  - name: 创建只读部署应用账号
    type: user
    become: true
    args:
      name: app_runner
      state: present
      shell: /usr/sbin/nologin
      create_home: true
  ```

#### 22. `cron` — 管理带命名标记的 Crontab 任务
- **用途**：在目标用户 `crontab` 中创建、更新、注释禁用（`disabled: true`）或移除由 `#FleetKite: <name>` 标记管理的计划任务，**绝不误删手工维护的其他行**。
- **特性**：支持 `--check`；仅 SSH；支持 `become`。
- **输入参数**：
  - `name`（`string`，**必填**）：任务唯一标识名称。
  - `state`（`string`，可选，默认 `"present"`）：`"present"` 或 `"absent"`。
  - `job`（`string`，条件必填）：`state: present` 时必填，待执行的命令。
  - `minute` / `hour` / `day` / `month` / `weekday`（`string`，可选，默认 `"*"`）：5 个标准 Cron 时间域。
  - `user`（`string`，可选）：待操作哪个用户的 crontab（省略则操作当前连接/提权用户）。
  - `disabled`（`boolean`，可选，默认 `false`）：为 `true` 时保留条目但在行首以 `#` 注释暂停执行。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 每天凌晨 2:30 清理临时文件
    type: cron
    become: true
    args:
      name: clean-demoapp-tmp
      user: root
      minute: "30"
      hour: "2"
      job: "/usr/bin/find /opt/demoapp/tmp -type f -mtime +7 -delete"
      state: present
      disabled: false
  ```

---

### 4.7 软件包与系统服务插件（5 个）

#### 23. `apt` — Debian / Ubuntu 软件包管理
- **用途**：基于 `dpkg -s` 幂等校验并用 `apt-get` 安装/卸载软件包（也支持传入受控机上的本地 `.deb` 文件路径安装）。
- **特性**：支持 `--check`；仅 SSH；支持 `become`。
- **输入参数**：
  - `name`（`string`，**必填**）：软件包名（或目标机 `.deb` 路径）。
  - `state`（`string`，可选，默认 `"present"`）：`"present"` 或 `"absent"`。
  - `update_cache`（`boolean`，可选，默认 `false`）：仅在即将实际安装/变更前刷新 `apt-get update`（支持布尔值或 `yes`/`no`）。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 确保 Debian/Ubuntu 主机装有 curl 与 jq
    type: apt
    become: true
    when: "fleetkite_os_family == 'Debian'"
    loop:
      - curl
      - jq
    args:
      name: "{{ item }}"
      state: present
      update_cache: false
  ```

#### 24. `yum` & 25. `dnf` — RedHat / Rocky / CentOS 软件包管理
- **用途**：基于 `rpm -q` 幂等检查并分别调用 `yum` 或 `dnf` 前端（`dnf` 在内部同时兼容回退）安装/移除软件。
- **特性**：支持 `--check`；仅 SSH；支持 `become`。
- **输入参数**：
  - `name`（`string`，**必填**）：软件包名。
  - `state`（`string`，可选，默认 `"present"`）：`"present"` 或 `"absent"`。
  - `update_cache`（`boolean`，可选，默认 `false`）：变更前刷新元数据缓存（`makecache`）。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 在 Rocky Linux 上安装常用基础工具
    type: dnf
    become: true
    when: "fleetkite_os_family == 'RedHat'"
    args:
      name: tar
      state: present
  ```

#### 26. `service` — 通用系统服务启停与开机自启
- **用途**：自动探测并调用目标机 `systemctl` 或 `service` / `chkconfig` 管理服务状态与自启设置。
- **特性**：支持 `--check`；仅 SSH；支持 `become`。
- **输入参数**：
  - `name`（`string`，**必填**）：服务名。
  - `state`（`string`，可选）：`"started"`、`"stopped"`、`"restarted"`、`"reloaded"`。
  - `enabled`（`boolean`，可选）：是否设置开机自启；省略时不改动现有自启策略。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 确保 cron 服务处于运行与开机自启状态
    type: service
    become: true
    args:
      name: cron
      state: started
      enabled: true
  ```

#### 27. `systemd` — Systemd 单元与 `daemon-reload` 管理
- **用途**：专用于 systemd Linux 主机，支持先执行 `systemctl daemon-reload` 再管理具体 `.service` 单元状态和自启。
- **执行顺序**：先校验参数，再按需重载单元定义。与 `service` 共用状态判断，启动、停止和开机自启所需的查询全部成功后才执行单元变更。查询失败会终止任务，已完成的 `daemon-reload` 不会撤销。显式重启和重载服务始终请求执行。
- **特性**：`--check` 跳过；仅 SSH。**注意**：当前 `systemd` 插件执行 `systemctl` 命令时不自动拼接 `become` 包装，操作需要特权的单元时请以 `root` 连接目标机。
- **输入参数**：
  - `name`（`string`，**必填**）：systemd 单元名（如 `nginx.service`）。
  - `daemon_reload`（`boolean`，可选，默认 `false`）：为 `true` 时先运行 `systemctl daemon-reload`（执行一次即记为 `changed`）。
  - `state`（`string`，可选）：`"started"`、`"stopped"`、`"restarted"`、`"reloaded"`。
  - `enabled`（`boolean`，可选）：是否 `enable`/`disable` 开机自启。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 重新加载 unit 配置并启动服务
    type: systemd
    args:
      name: demoapp.service
      daemon_reload: true
      state: started
      enabled: true
  ```

---

### 4.8 代码与容器部署插件（3 个）

#### 28. `git` — 在受控机克隆或更新 Git 仓库
- **用途**：检查远端 `.git` 目录后执行 `git clone` 或 `git fetch`/`checkout`，并在工作区有本地脏改动且 `force: false` 时安全拒绝覆盖。目录探测命令异常、返回非预期输出或无法读取已有仓库的 origin 时，任务会失败。
- **特性**：`--check` 跳过；仅 SSH。
- **输入参数**：
  - `repo`（`string`，**必填**）：仓库远端 URL 或受控机本地 bare/seed 路径。
  - `dest`（`string`，**必填**）：目标机检出目录。
  - `version`（`string`，可选，默认 `"HEAD"`）：分支、标签或 Commit 引用。
  - `force`（`boolean`，可选，默认 `false`）：为 `true` 时更新前重置本地工作区修改。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 检出发布分支代码
    type: git
    args:
      repo: "https://git.example.test/team/app.git"
      dest: /opt/app-src
      version: release-1.0
      force: false
  ```

#### 29. `docker` & 30. `podman` — 容器生命周期管理
- **用途**：分别封装 `docker` 与 `podman` 命令行进行幂等容器启停与清理：通过 `inspect` 比对运行态与镜像名，若镜像不一致则先创建候选容器，已运行且镜像匹配时幂等返回 `ok`。
- **重建与恢复**：旧容器在候选创建期间保持原状。开发版切换时会短暂停机。候选容器必须以原名进入 `running`。若镜像启用了健康检查，还须达到 `healthy`。处于 `starting` 时每秒检查一次，最多等待 60 秒或任务剩余时间。没有健康检查时仍需自行确认应用就绪。验证通过后才删除旧容器。切换失败时尝试恢复原名和原有启停状态，任务仍报失败。自动删除（`--rm`）或暂停的容器不执行重建。
- **中断恢复**。控制端需能写入 `$FLEETKITE_DATA_DIR/container-recovery`（默认 `~/.fleetkite/container-recovery`）。中断后，使用相同数据目录、SSH 地址和用户、引擎及容器名重跑。下次非检查操作会先按完整 ID 核对现场。提交前尝试恢复旧实例，提交后重新验证新实例并清理备份，然后执行本次请求。身份冲突或记录损坏时停止，请用 `docker ps -a --no-trunc` 或 `podman ps -a --no-trunc` 核对原名、`fk-old-`、`fk-new-` 和 ID。不同控制端之间不共享锁和恢复记录。
- **特性**：`--check` 跳过；仅 SSH；需要当前连接用户有权调用目标机对应容器引擎。
- **输入参数（两者相同）**：
  - `name`（`string`，**必填**）：容器名称。
  - `state`（`string`，可选，默认 `"started"`）：`"started"`、`"stopped"`、`"absent"`（强制移除 `rm -f`）。
  - `image`（`string`，`state: started` 时提供）：期望镜像名称及标签。
  - `ports`（`array<string>`，可选）：端口映射列表（映射为 `-p <entry>`）。
  - `env`（`object`，可选）：环境变量键值对（映射为 `-e K=V`）。
- **`register` 输出字段**：`status`、`msg`。
- **示例**：
  ```yaml
  - name: 运行 Nginx 反向代理容器
    type: docker
    args:
      name: edge-nginx
      image: nginx:alpine
      state: started
      ports:
        - "8080:80"
      env:
        NGINX_ENV: prod
  ```

---

## 第 5 章：外部扩展插件体系

开发版最多同时运行 4 个 Goja 工作进程和 4 个 Wasm 实例，排队计入单次 60 秒期限。Goja 需要能启动当前可执行文件，每次调用使用全新虚拟机，只有宿主能按审批执行远端操作。工作进程使用 96 MiB 的 Go 内存软目标，每 10 毫秒检查一次堆对象用量，超过 128 MiB 时退出。短时分配可能超过阈值。

Linux 上，Goja 工作进程还会将虚拟地址空间的软、硬限制（`RLIMIT_AS`）设为启动时虚拟地址空间用量加 512 MiB，保留更低的继承限制。若无法读取 `/proc/self/statm` 或设置限制，工作进程会在执行插件前退出。此限制针对虚拟地址空间，不能保证常驻内存（RSS）低于 512 MiB。其他平台继续使用 Go 堆检查。

当内置 27 个插件无法覆盖特定云厂商 API、内部配置格式、Webhook 通知或受控巡检需求时，可通过外置插件包扩展任务类型，且无需重新编译 FleetKite 核心引擎。

> [!TIP]
> 本章侧重外部插件的架构、打包规范、安全治理闭环与剧本调用方式；完整的插件编写教程与宿主 API 参考已独立成册，见 [外置插件从零开发与能力指南（PLUGIN_AUTHORING_GUIDE.md）](docs/guides/PLUGIN_AUTHORING_GUIDE.md)：
> - [两种插件实现方式与选型指南](docs/guides/PLUGIN_AUTHORING_GUIDE.md#1-两种插件实现方式与选型指南)
> - [教程一：从零编写 JavaScript 脚本插件（读探针场景）](docs/guides/PLUGIN_AUTHORING_GUIDE.md#2-教程一从零编写-javascript-脚本插件读探针场景)
> - [教程二：从零编写 Go / Wasm 编译插件（写资源场景）](docs/guides/PLUGIN_AUTHORING_GUIDE.md#3-教程二从零编写-go--wasm-编译插件写资源场景)
> - [外置插件能力与 API 完整参考（`host.*` / `std.*` / SDK）](docs/guides/PLUGIN_AUTHORING_GUIDE.md#4-外置插件能力与-api-完整参考按用途组织)
> - [常见错误排查与安全发布清单](docs/guides/PLUGIN_AUTHORING_GUIDE.md#5-常见错误排查与安全发布清单)

### 5.1 两种插件扩展方式与打包规范

FleetKite 提供两种基于沙箱隔离与统一权限模型的外部插件开发及运行方式：

| 维度 | JavaScript 脚本插件（Goja 运行时） | Go / Wasm 编译插件（WASI 运行时） |
| --- | --- | --- |
| **适用场景** | 轻量脚本逻辑、Webhook 通知、云 API、配置文件生成、快速自定义巡检 | 复杂强类型业务、需要依赖 Go 标准库、追求离线跨平台单文件分发的扩展 |
| **入口文件** | 纯 JS 脚本（如 `index.js`），导出 `module.exports = function (host, args) { ... }` | `GOOS=wasip1 GOARCH=wasm` 编译的 `plugin.wasm`（调用 `fkplugin.ServeTyped`） |
| **`manifest.yaml` 协议声明** | `runtime.type: goja`；`apiVersion: fleetkite.io/v1`（基础能力）或 `fleetkite.io/v1.5`（含 `assets/`、`std.*` 与扩展资源能力） | `runtime.type: wasm-wasi`、`runtime.entry: plugin.wasm`；`apiVersion: fleetkite.io/v2`（全量宿主能力） |
| **包体积上限** | `manifest.yaml` 等单非可执行成员 `<= 512 KiB`，元数据与 `assets/`（最多 64 个）总计 `<= 4 MiB` | `plugin.wasm <= 32 MiB`，元数据与 `assets/` 合计上限同样受限于 `4 MiB` |
| **宿主沙箱** | 无 Node/文件系统/直连网络权限；所有外部影响必须经由冻结注入的 `host.*` 并先过本机作用域审批 | 无主机文件系统和网络 Socket 权限；通过有限的宿主 ABI 与预算控制与核心通信 |

一个合法插件包必须由**目录**或同等结构的 **ZIP 包**构成，根目录包含 `manifest.yaml`（严格拒绝未知字段、单 YAML 文档）：

```yaml
apiVersion: fleetkite.io/v1.5          # 协议与能力等级：fleetkite.io/v1 | fleetkite.io/v1.5 | fleetkite.io/v2
kind: Plugin                            # 固定为 Plugin
id: fleetkite/feishu-webhook            # 格式：<publisher>/<name>（小写字母/数字/连字符）
version: 0.1.0                          # 严格 SemVer
title: 飞书自定义机器人通知
description: 向已批准的飞书 Webhook 发送文本消息。
runtime:
  type: goja                            # goja 或 wasm-wasi
  entry: index.js                       # goja 为 *.js，wasm-wasi 固定为 plugin.wasm
permissions:
  - http.request                        # 显式声明所需最小权限集合
argsSchema:                             # JSON Schema Draft-07，根必须为 object 且 additionalProperties: false
  type: object
  additionalProperties: false
  required: [text]
  properties:
    text: { type: string, minLength: 1 }
    secret: { type: string, x-sensitive: true }   # x-sensitive: true 触发全链路自动脱敏
examples:                               # 至少 1 个合法示例（安装/校验时自动对 argsSchema 试跑验证）
  - name: 发送部署通知
    args: { text: "Deploy succeeded" }
```

- **从零开发教程与全部宿主能力参考**：参见 [外置插件从零开发与能力指南](docs/guides/PLUGIN_AUTHORING_GUIDE.md)（包含 JS 与 Go/Wasm 完整可运行起步教程、全部 `host.*` / `std.*` / SDK 方法签名及边界说明）。
- **JavaScript 插件示例与编写教程**：参见 [外部插件示例集](examples/plugins/README.md) 与 [JavaScript 运维插件编写手册](examples/plugins/host-api-cookbook.md)。
- **Go / Wasm 编译插件 SDK 与样例**：参见 [Go / Wasm 插件 SDK](plugin-sdk/README.md)。

### 5.2 安全治理闭环：安装、锁定、签名与本地审批

所有外置插件共用同一套零信任执行流程，获得本机授权后才可执行。

从要使用该插件的剧本项目根目录运行以下命令。`./my-plugin` 是待安装的插件包目录，`./scopes.json` 是按下一节准备的审批文件。

```sh
# 1. （可选）离线验证插件包完整性与签名
fleetkite plugins verify ./my-plugin

# 2. （发布者可选）生成 Ed25519 私钥并为目录或 ZIP 签发 signature.json
fleetkite plugins keygen --out ~/publisher.key --pub-out ~/publisher.pub
fleetkite plugins sign ./my-plugin --key ~/publisher.key --output ./my-plugin-signed.zip

# 3. 安装到本地内容寻址缓存（$FLEETKITE_DATA_DIR/plugins/cache/<sha256>）
fleetkite plugins install ./my-plugin-signed.zip

# 4. 在项目目录绑定插件版本与完整 SHA-256 摘要（写入 plugins.lock.json）
fleetkite plugins lock acme/my-plugin --project .

# 5. 本机授权该 SHA-256 及具体最小作用范围（写入本机 trust.json）
fleetkite plugins trust acme/my-plugin --scopes ./scopes.json

# 如需取消授权：
fleetkite plugins revoke acme/my-plugin
```

> [!IMPORTANT]
> - `signature.json`（Ed25519）仅核验发布者公钥指纹，不代替本机权限审批；若包被篡改或签名损坏会直接拒绝且绝不降级。
> - 每次升级版本（内容 SHA-256 变更），即使 `id` 和 `version` 字段一致，也必须重新执行 `plugins lock` 与 `plugins trust`（可通过历史推荐快捷复用原非提权目录范围）。

### 5.3 权限清单与作用域模型（`scopes.json`）

- **全量能力权限**：
  - 基础只读与受限文本：`facts.read`、`service.status`、`text.ensure`；
  - 扩展文件与服务：`fs.read`、`fs.manage`、`service.ensure`；
  - 网络与外部请求：`http.request`（仅限预设白名单别名、方法与查询键；HTTPS 或无鉴权 loopback HTTP）、`net.probe`；
  - 受控固定命令与包制品：`cmd.query`、`cmd.change`（仅允许调用 Core 预审定型 Profile，如 `disk-usage`、`ufw-status`、`ufw-allow-port`、`firewalld-state`、`firewalld-add-runtime-port`、`systemd-daemon-reload`）、`pkg.query`、`pkg.ensure`、`artifact.fetch`、`archive.extract`（须配合 `artifact.fetch`）。
- **修饰门控权限**（不提供独立 `host.*` 函数，而是作为能力门卫存在）：
  - `text.ensure.become`（须配合 `text.ensure`）、`fs.become`（须配合 `fs.read` / `fs.manage` / `archive.extract`）；
  - `cmd.validate`（须配合 `fs.manage`，当前用于 `host.fs.write` 的配置写前验证器如 `json`、`yaml`、`nginx-site`）。
- **免额外权限的内置安全辅助能力**：
  - `host.log`（进度日志输出）、`host.sleep`（`0–30000` 毫秒可取消等待，check 模式亦可用）、`host.bundle.readAsset`（读取随包锁定的 `assets/` 只读 UTF-8 文本），以及 `std.*` 纯运算库（YAML/TOML/INI/Base64 编解码、Bcrypt/SHA-256/HMAC-SHA256、SemVer、CIDR、路径规整与有界 Go 模板渲染，受输入 `<= 64 KiB` / 单任务 4 次 bcrypt / 预算限制）。

**`scopes.json` 授权文件典型字段结构**：

```json
{
  "textRoots": [
    {
      "target": { "address": "192.0.2.10", "port": 22, "user": "ops" },
      "become": { "method": "sudo", "user": "root" },
      "roots": { "site": "/etc/nginx/fleetkite-sites" }
    }
  ],
  "httpEndpoints": {
    "webhook": { "method": "POST", "url": "https://hooks.example.test/services/T00/B00", "location": "control" }
  },
  "probeEndpoints": {
    "tls": { "host": "api.example.test", "port": 443, "location": "target", "tls": true }
  },
  "serviceUnits": {
    "nginx.service": ["reload"]
  },
  "commandProfiles": ["ufw-status", "ufw-allow-port"],
  "firewallPorts": [{ "port": 8443, "protocol": "tcp" }],
  "packages": ["nginx"],
  "artifactSources": {
    "release": {
      "url": "https://example.test/tool.tar.gz",
      "sha256": "<64位小写hex>",
      "format": "tar.gz",
      "redirectHosts": ["cdn.example.test"]
    }
  }
}
```

### 5.4 在剧本中调用外置插件

```yaml
global:
  transfer_security:
    # 涉及 fs.* / text.ensure / archive.extract 时，远端目标根目录必须列入白名单
    allowed_directories:
      - /etc/nginx/fleetkite-sites

plays:
  - name: 应用并校验自定义站点插件
    hosts: all
    become: true
    tasks:
      - name: 渲染并重载站点配置
        type: fleetkite/nginx-site
        args:
          root: site
          path: healthz.conf
          serverName: localhost
          listenPort: 18080
        register: site_out

      - name: 输出托管操作汇总
        type: debug
        args:
          var: site_out.host_operations
```

> [!NOTE]
> 外置插件任务当前仅允许在 `connection: ssh` 下运行（`connection: local` 会被执行器拦截报错）。如果剧本运行期间发现外置插件包含未被预审的新目标文件或参数超限，执行前即会被拒绝。

---

## 第 6 章：CLI 命令、输出诊断、MCP 与安全实践

### 6.1 命令行子命令全解

| 命令 | 常见用法 | 关键参数与行为 |
| --- | --- | --- |
| `run` | `fleetkite run --config playbook.yml [选项]` | `--config`（默认 `config.yml`，可用 `-` 从标准输入读入，最大 16 MiB）、`--base-dir`、`--format text\|json`、`--limit`、`--tags`、`--skip-tags`、`-e`/`--extra-vars`（可重复，支持 `k=v` / JSON / `@file`）、`--var-file`（可重复加载 YAML/JSON 映射）、`--concurrency`、`--timeout`（默认 `30s`）、`--task-timeout`（默认沿用 `--timeout`）、`--log`（文件或 `stdout`，JSON 模式下控制台日志自动输出至 stderr）、`--level`、`--check`（预检）、`--diff`（显示文件变更差异）、`--strict`、`--json-summary`（`"-"` 等同 `--format json`）、`--history`（追加 JSONL 历史）、`--report-html`（输出静态自包含 HTML 报表） |
| `validate` | `fleetkite validate --config playbook.yml [--strict] [--inline]` | 不建立 SSH 连接的离线校验；加 `--inline` 仅校验传入文本本身（不解析本地目录和清单）；加 `--strict` 将未知插件参数从警告提升为报错；支持 `--format json` |
| `inspect` | `fleetkite inspect --config playbook.yml [--limit ...] [--tags ...]` | 离线解析每个 Play 命中的主机集合（含真实有效端口与用户）、步骤顺序、预演行为标记（`supported`/`skipped`）和静态告警 |
| `plugins` | `fleetkite plugins <action> [参数]` | `list` / `show NAME` / `verify SRC` / `install SRC` / `keygen --out KEY [--pub-out PUB]` / `sign SRC --key KEY [--output OUT.zip]` / `lock ID [--project DIR]` / `trust ID [--roots F \| --scopes F] [--yes]` / `revoke ID`。可用 `--version`、`--sha256`、`--format json` |
| `schema` | `fleetkite schema [--format json\|text]` | 返回命令行各子命令、所有执行选项默认值、退出码语义及全量 Task 通用字段的机器可读元数据（`schema_version: 1`） |
| `diagnose` | `fleetkite diagnose --input summary.json [--format json\|text]` | 读取 `run` 的 JSON 汇总或 `--history` JSONL 末条记录，自动归纳失败类别（`ssh_host_key`、`ssh_auth`、`ssh_connection`、`check_mode_dependency`、`assertion`、`permission`、`missing_path`、`timeout`、`task_failed`、`no_targets` 等）并给出排查建议 |
| `templates` | `fleetkite templates list \| show NAME \| render NAME --host IP --user USER` | 离线输出内置只读草稿模板（`facts`、`file-stat`，无凭据生成）；`file-stat` 需 `--path`；`--port` 默认 `22` |
| `mcp` | `fleetkite mcp` | 基于标准输入输出（stdio，单行上限 4 MiB）提供只读 MCP 工具服务 |
| `convert` | `fleetkite convert playbook.yml` | 解析本地剧本并转换输出为规范 JSON（**注意**：可能包含解析后的明文连接配置） |
| `vault` | `FLEETKITE_VAULT_PASS=... fleetkite vault encrypt\|decrypt VALUE\|-` | 读取环境变量口令并基于 PBKDF2-HMAC-SHA256 + AES-256-GCM 加解密 `$FLEETKITEVAULT$...` 值 |
| `version` | `fleetkite version [--format text\|json]` | 打印当前构建版本与 Git Revision |
| `help` | `fleetkite help [command]` | 查看 CLI 全局或子命令帮助 |

> [!TIP]
> `--config`、`--var-file`、`--json-summary`、`--history`、`--report-html` 与 `--log` 会自动执行路径冲突检测（包括软链接解析后的真实路径）：禁止多个输出/输入写入同一个物理路径以免相互覆盖破坏。

### 6.2 退出码与执行产物（JSON / JSONL / HTML）

CLI 对所有命令维持稳定的退出码约定（可通过 `fleetkite schema` 查看）：

| 退出码 | 含义 | 常见原因 |
| --- | --- | --- |
| `0` | 成功 | 校验通过或所有执行主机均完成 |
| `1` | 执行失败 | 存在主机连接不可达、任务执行失败且未被忽略/捕获 |
| `2` | 用法或输入非法 | 命令行参数错误、YAML 语法或结构不合法、配置/插件锁定校验未通过 |
| `3` | 无匹配目标 | `play.hosts` 与 `--limit` 过滤后没有任何主机需要执行 |
| `4` | 产物写出失败 | 任务成功完成，但 `--json-summary`、`--history`、`--report-html` 写入文件或编码出错 |
| `130` | 已中止 | 收到 `SIGINT` / `SIGTERM`（Ctrl+C）中断信号 |

**开发版运行指标**　使用 `fleetkite run --config playbook.yml --level debug`。结束时，`RUN_METRICS` 记录动作尝试数、重试数、峰值并发、累计尝试耗时、总耗时和 SSH 连接池活动。尝试数包含补偿动作，累计尝试耗时不含重试等待，并发时可超过总耗时。`CEL_CACHE` 统计整个进程自上次清空缓存以来的命中和未命中次数。

开发版还会输出 `PLUGIN_RUNTIME scope=process`，记录 Goja 和 Wasm 的当前执行数、并发上限、累计执行和失败次数。排队时取消不计入执行数。`goja_heap_exits` 统计堆预算触发的退出，`goja_as_policy` 表示该平台是否启用地址空间限制，`goja_as_setup_failures` 统计设置限制失败的退出。这些进程级数据不含插件名和参数，不改变 JSON 报告。

**结构化报告字段概览**（`--format json` / `--json-summary`，`schema_version: 2`）：
- 顶层状态：`status`（`success` / `failed` / `stopped` / `no_targets`）、`check_mode`、`total_servers`、`success_servers`、`failed_servers`、`unreachable_servers`、`stopped_servers`；
- 统计计数：`statistics`（`total_plays`、`total_tasks`、`start_time`、`end_time`、`duration_ms`）与 `tasks`（`ok`、`changed`、`failed`、`skipped`、`compensation_ok`、`compensation_failed`、`compensation_skipped`）；
- 成功完成的 `block`、`include_tasks`、`include_vars` 和 `include_role` 各记一次 `ok`。子任务单独计数，父任务不重复计入变更。条件不满足时记为 `skipped`。若 `include_role` 失败且配置了 `ignore_errors: true`，该任务记为 `failed`，主机继续执行。
- 逐主机明细：`servers[]` 包含 `ip`/`port`/`user`/`status`/`unreachable`/`plays[]`/`errors[]`。

### 6.3 只读 AI / MCP 服务

运行 `fleetkite mcp` 可将 FleetKite 注册为标准 stdio MCP 工具后端，当前开放 **7 个严格只读（`ReadOnlyHint: true`）离线工具**，绝不会私自发起 SSH 或改动远端主机。这是降低新语法学习成本的推荐方式——你可以直接让 AI 助手查询真实插件参数、生成剧本并离线校验，确认无误后再交给桌面端或 CLI 预演运行。

1. `list_plugins`：列出全量内置插件、3 个包含指令及已安装外部插件，含 `--check` 支持说明；
2. `describe_plugin`：查询某个插件的完整参数 Schema、默认值、说明、Manifest 权限及示例 YAML；
3. `describe_cli`：返回 CLI 命令、选项、退出码与任务通用字段结构；
4. `validate_playbook`：针对传入文本执行离线静态语法与参数校验（相当于 `validate --inline`）；
5. `diagnose_execution`：输入 `run --format json` 的汇总对象并返回根因分类与处理动作；
6. `list_templates`：列出内建只读草稿模板及允许的输入参数；
7. `prepare_template`：根据输入参数离线生成供人工审核的 YAML 草稿。

**在 Claude Desktop、Cursor、Claude Code 等 stdio MCP 客户端中注册**

先将 `fleetkite` 放到 MCP 客户端进程的 `PATH` 中，再添加以下配置。

```json
{
  "mcpServers": {
    "fleetkite": {
      "command": "fleetkite",
      "args": ["mcp"]
    }
  }
}
```

**推荐工作流提示词示例**：
- **写剧本**：*“先调用 FleetKite MCP 的 `list_plugins` 和 `describe_plugin` 核对参数，帮我写一份在 Ubuntu/Rocky 主机上安装 Nginx、渲染站点配置并重载服务的剧本，再用 `validate_playbook` 离线校验到零报错后给我。”*
- **排障归因**：*“把下面这份 `fleetkite run --format json` 输出传给 `diagnose_execution`，帮我定位失败原因并给出修复步骤。”*

### 6.4 SSH 安全、传输防护与 Vault 加解密

- **强制已知主机验证**：`strict_host_key_check` 默认为 `true`，不仅校验证件目标机器，而且所有 `ProxyJump` 跳板机同样严格核验 `known_hosts`（并禁止跳板机自动首次信任）。
- **传输防护边界**：
  - 所有远程 SFTP 上传与下载默认拒绝路径穿越、拒绝非绝对远程路径，且默认限制单文件体积不超过 `100 MiB`；
  - 单文件写入通过临时 sibling + `Chmod` + `PosixRename` 原子提交，避免半写入损坏线上配置；
  - 递归目录上传限制在工作区安全路径内（最多 4096 项，禁止任何符号链接和他人可写父目录）；
  - 生产环境建议配合配置 `global.transfer_security.allowed_directories` 限定可写入的远程根目录范围。
- **Vault 规范**：
  ```sh
  export FLEETKITE_VAULT_PASS="strong-passphrase"
  fleetkite vault encrypt "my-db-secret"
  # 将输出类似 $FLEETKITEVAULT$eyJ2IjoidjIi... 写入 vars 或 servers[].password 后即可照常运行
  ```

### 6.5 桌面端与 Go SDK 入口

- **桌面客户端（macOS / Linux / Windows）**：基于 Wails v2 + React 构建，提供资产库与分组树、SSH 加密凭证、可视化剧本/多文件任务/4 目录角色编辑器、实时执行审计、SFTP/ZMODEM 独立非阻塞传输通道以及内置多标签/分屏 SSH 终端，详见 [FleetKite 桌面端说明](wails-app/README.md)。
- **Go SDK 与团队 Web 控制台**：集成方可直接引入 `sdk/` 模块在自身 Go 服务中调用执行器或运行团队控制台，相关接口定义见 `sdk/` 目录源码与 [产品总需求](docs/requirements/REQUIREMENTS.md)。
