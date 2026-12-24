# FleetKite

**简体中文** · [English](README.en.md)

**FleetKite** 是一款**轻量原生、全本地加密的跨平台 SSH 桌面工作台与无 Agent 批量运维工具**（Go + Wails）。

平时，它是一套干净、顺手的现代 **SSH 终端 + SFTP 文件工作台**；当你需要同时管理几台到上百台 Linux 服务器时，不用折腾 Python 环境，也不需要在受控端预装任何守护进程，顺手就能完成**批量只读巡检、多机命令广播、差异预检（`--check --diff`）与声明式剧本编排**——并且桌面端与单文件 `fleetkite` CLI 共用同一核心引擎，还自带只读 MCP 服务让 AI 助手帮你写并校验剧本。

![FleetKite 桌面工作台左侧菜单的 10 个功能页演示](website/public/images/docs/desktop-workbench.gif)

---

## 为什么选择 FleetKite？

- **原生轻量，数据全在本地**：桌面端基于 Wails v2（非 Electron），无需注册账号、不强制云同步；主机资产、SSH 凭据、快捷指令、交互宏与工作区均可本地加密保存并通过 `.fkbackup` 单文件离线迁移。
- **从“日常连 SSH”自然过渡到“批量自动化”**：
  1. **第 1 分钟**：导入现有 `~/.ssh/config` 或 Ansible Inventory，当成干净顺手的 SSH + SFTP 工具直接用；
  2. **需要批量排查时**：勾选多台主机一键「只读巡检」，或在终端底栏开启「多机广播」；
  3. **重复操作多了**：把常用命令存进「快捷指令库」，勾选几条即可一键生成可复用剧本，在终端旁直接预检/运行；
  4. **出了故障**：在执行审计里点击失败主机，一键直连该主机的 SSH 终端排障。
- **无远程 Agent、无远端 Python 依赖**：核心引擎由 Go 编写，直接复用目标 Linux 主机已有的 OpenSSH、SFTP 与基础 Unix/Linux 工具链（支持 `ProxyJump` 多跳跳板机与 `known_hosts` 严格指纹核验）。
- **桌面端与单文件 CLI 同源**：桌面编排好的项目可一键导出为 CLI 配置包，放到 CI/CD 或跳板机里直接用单文件 `fleetkite` 执行，行为完全一致。
- **AI 辅助写剧本，无需死背语法**：内置只读 `fleetkite mcp` 与离线 `validate` / `schema`，让 Claude、Cursor 等 AI 助手自动查询全部 27 个内置插件参数、生成并离线校验剧本，绝不私自发起 SSH 连接。

---

## 核心能力一览

### 1. 现代 SSH 终端与 SFTP 文件工作台

- **高频终端体验**：多标签与本机终端混合分屏（左右 / 上下原地切换）、主机环境色标、统一快速启动器（`⌘/Ctrl+K`）、免入库临时快速连接、选中即复制与自定义右键菜单、关键词实时高亮、输出搜索与 URL 点击。
- **运维提效套件**：轻量主机资源监控条（独立只读会话低频采集 CPU / 内存 / Load / 磁盘 / 网卡，绝不污染当前 PTY）、实时会话录制与去 ANSI 导出、多机命令广播、参数化快捷指令库、静默提示行防误触发「自动应答」、堡垒机/提权多步「交互宏」。
- **非阻塞 SFTP 与 ZMODEM**：文件与目录异步上传/下载走独立 SSH 通道不卡终端、支持拖放与断点续传、跟随终端目录（Follow CWD）、内置 `<= 1 MiB` 文本在线编辑、原生 ZMODEM（`rz`/`sz`）收发。
- **企业网络与安全**：按主机独立配置 SOCKS5 / HTTP CONNECT / HTTPS CONNECT 代理与持久端口转发（`-L` / `-D` / `-R`）、SSH Agent 转发、分阶段 SSH 连接故障诊断、心跳保活与自动重连。

![带环境色标的 SSH 分屏终端与右侧 SFTP 目录](website/public/images/docs/terminal-sftp-split.webp)

### 2. 资产管理、清单导入与一键巡检

- **低摩擦导入**：一键导入静态 Ansible YAML / INI 清单或 OpenSSH `~/.ssh/config`（带预览、端口沿用与冲突提示），并支持授权网段端口发现。
- **凭据与主机密钥治理**：命名 SSH 凭证库（支持批量关联与编辑前试连）、首次连接未知主机密钥显式核对 SHA-256 指纹再写入 `known_hosts`、一键 SSH 采集主机系统与硬件档案。
- **批量巡检与安全体检**。资产管理支持只读巡检与即席命令。「安全体检」提供快速 8 项、标准 16 项（默认）与生产 24 项预设，生产新增的 8 项按需启用。选择最多 32 台 Linux 主机，确认后运行只读检查，或在原页打开定时任务弹框设置周期和通知。支持自定义方案、固定版本、风险对比、离线 HTML 报告与单独生成加固剧本。

![包含演示主机、分组和清单导入入口的资产列表](website/public/images/docs/host-inventory.webp)

![两台主机的只读巡检结果](website/public/images/docs/read-only-inspection.webp)

### 3. 可视化剧本编排、差异预检与执行审计

- **双模式工作台**：表格拖拽 + 任务抽屉的可视化编排，与深色 YAML 源码编辑实时同步；支持创建向导、项目级多文件任务、公共/项目角色 4 目录管理（`tasks`/`vars`/`handlers`/`templates`），以及 `block / rescue / always` 嵌套。
- **确定性编排引擎**：内置 **27 个运维插件** 与 **3 个运行时包含指令**（`include_tasks`、`include_vars`、`include_role`），覆盖命令、文件与模板、SFTP（含目录递归与 `gzip` 流压缩）、服务、软件包（`apt`/`yum`/`dnf`）、用户/计划任务、HTTP 探针、Git 与 Docker/Podman；支持自动 `gather_facts`、`serial` 滚动发布与批间熔断、失败逆序（LIFO）`compensate` 补偿、`notify / handlers`、`async / poll`、`become` 提权及 `when` / `until` / `failed_when` / `changed_when`。
- **执行前可见、执行后可查**：`--check` 预演与 `--diff` 差异输出；完整执行审计保留逐主机任务事件、变更差异、离线独立 HTML 报告与失败原因；独立**定时任务中心**支持图形化标准 5 位 Cron、未来 5 次触发预览、加密通知渠道（原生桌面弹窗 + 飞书/钉钉/企业微信/Telegram/Slack/Discord/自定义 Webhook）与 Linux `crontab` 导出；**审计详情中的失败主机可直接点击跳转 SSH 终端**。

![剧本工作台的任务列表、YAML 切换和差异预检入口](website/public/images/docs/playbook-workbench.webp)

![执行审计回放中显示配置文件的差异](website/public/images/docs/execution-audit.webp)

### 4. 单文件 CLI、AI 辅助（MCP）、沙箱插件与团队控制台

- **自动化友好 CLI**：支持 `--format json`、`--json-summary`、`--history`（JSONL）、`--report-html`、`fleetkite vault`（AES-256-GCM 敏感字段加密）、`fleetkite schema` 与 `fleetkite diagnose` 故障归因。
- **只读 AI / MCP 服务**：运行 `fleetkite mcp` 暴露 7 个离线只读工具，辅助 AI 工具编写、校验与诊断剧本。
- **双引擎外部插件扩展**：支持 **JavaScript 脚本插件（Goja 沙箱运行时）** 与 **Go / Wasm 编译插件（WASI 沙箱运行时）**，共用统一零信任治理闭环：**SHA-256 内容寻址安装 → 项目依赖锁定（`plugins.lock.json`）→ 可选 Ed25519 发布者签名校验 → 本机显式权限与作用域审批（`trust.json`）**；开发指南见 [外置插件从零开发与能力指南](docs/guides/PLUGIN_AUTHORING_GUIDE.md)。开发版将 Goja 放入独立工作进程，限制两种运行时的并发数，并为容器重建增加健康检查和中断恢复。
- **Go SDK 与团队 Web 控制台**：可嵌入 `sdk/` 到自有 Go 服务，或运行独立的 `fleetkite-web` 为团队提供只读审阅与受控执行（`viewer` / `operator` 角色与 `web-audit.jsonl` 审计）。

---

## 快速开始

### 方式一：使用桌面工作台（推荐）

> [!TIP]
> **[TODO: 发版后补充预编译安装包下载链接]**
> 发布 GitHub Releases 后，可在此处直接提供 macOS（`.dmg` / Homebrew）、Windows（`.exe`）与 Linux（AppImage / `.deb`）一键下载链接。

从仓库根目录开始构建桌面端，需要 Go `1.25+`、Node.js `22+` 与 Wails v2 CLI。

```sh
bash scripts/build-desktop.sh
# 构建产物位于 wails-app/build/bin/（macOS 为 FleetKite.app）
```

**打开后 3 步即可上手**：
1. 在 **资产管理 → 更多操作 → 导入主机清单** 中选择或拖入你的 `~/.ssh/config`（或 Ansible Inventory）；
2. 勾选任意 Linux 主机点击 **只读巡检** 验证连通性并核对主机密钥指纹，或直接切到 **终端** 双击主机开始日常工作；
3. 在终端中将常用运维命令保存到 **快捷指令库**，需要批量复用时勾选多条一键生成剧本，或前往 **剧本工作台** 编排并预检运行。

更多桌面端功能说明请阅读 [FleetKite 桌面端说明](wails-app/README.md) 与 [用户手册 · 第 0 章：桌面工作台快速上手](USER_GUIDE.md#第-0-章桌面工作台快速上手)。

### 方式二：使用单文件 CLI（CI/CD 与命令行）

**环境要求**：控制端需 Go `1.25+`；受控端为开启 OpenSSH 的 Linux 主机（文件传输需启用 SFTP；提权或特定插件需目标端具备对应命令，如 `sudo`/`su`、`stat`、`tar`、`systemctl`、`dpkg`/`rpm` 等）。

```sh
# 1. 在仓库根目录构建命令行可执行文件
go build -o ./fleetkite ./cmd

# 2. 查看内置插件目录与指定插件的完整参数说明
./fleetkite plugins list
./fleetkite plugins show shell

# 3. 离线校验剧本语法、主机匹配与参数（不建立 SSH 连接）
./fleetkite validate --config examples/ops-playbooks/01-system-inspection.yml --strict
./fleetkite inspect  --config examples/ops-playbooks/01-system-inspection.yml

# 4. 使用内建只读模板快速生成一份剧本草稿
./fleetkite templates render facts --host 192.0.2.10 --user ops > facts.yml

# 5. 预演变更与差异（dry-run），确认无误后再正式运行
./fleetkite run --config facts.yml --check --diff
./fleetkite run --config facts.yml --format json
```

> [!TIP]
> 在运行远程剧本前，请确认默认开启的 `strict_host_key_check: true` 能够从 `~/.ssh/known_hosts`（或 `global.known_hosts_path`）匹配到目标主机的公钥指纹；若剧本暂不连接远程主机，可在 Play 中设置 `connection: local` 或将 `gather_facts: false`。

### 方式三：让 AI 助手帮你写并校验剧本（MCP）

可在 Claude Desktop、Cursor、Claude Code 等支持 stdio 的客户端中注册只读 MCP 工具。先将 `fleetkite` 放到 MCP 客户端进程的 `PATH` 中，再添加以下配置。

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

配置完成后，可以直接对 AI 说：

> “先用 FleetKite MCP 查询可用插件和参数，帮我写一份部署 Nginx 并重载配置的剧本，然后调用 `validate_playbook` 离线校验通过后再给我。”

`fleetkite mcp` 暴露的 7 个工具全部为**严格只读离线工具**，绝不会私自发起 SSH 连接或修改任何远端主机；生成后的 YAML 可以直接粘贴进桌面端剧本工作台或用 CLI `--check --diff` 预演。

---

## 与 Ansible 的关系及核心差异

FleetKite 借鉴了 Ansible 的 Inventory、Playbook、Role、Handler 与事实采集（Facts）概念，但在语法和引擎实现上保持轻量与强约束，并非完整兼容 Ansible：

| 维度 | FleetKite 实际实现 | 使用时需注意的差异 |
| --- | --- | --- |
| **任务格式** | 显式 `name` / `type` / `args` 对象结构 | 不支持 Ansible 模块名直接作为顶层键的简写，也不支持 `key=value` 自由参数串 |
| **条件表达式** | 基于 CEL（Common Expression Language） | 使用 `when`、`assert.that`、`failed_when`、`changed_when`、`until`（支持 `result.*` / `result_<key>` 与 `'sub' in str`） |
| **模板插值与渲染** | 双大括号 `{{ var \| filter }}` 确定性过滤器子集；`template` 插件可选 `engine: gotmpl` | 非完整 Python Jinja2；默认不开放任意 Python 方法或未内置过滤器 |
| **结果注册（`register`）** | 插件返回字段直接展平到注册变量本身 | 如 `res.stdout`、`res.rc`、`info.exists`（无 `.data` 或 `.stat` 嵌套）；循环在顶层保留最后一次实际执行的字段，并提供 `.results` 列表和 `.changed` / `.failed` 汇总 |
| **生态定位** | 内置 27 插件 + 沙箱化 JS/Wasm 外部插件 | 不直接运行 Ansible Collection / Galaxy 或远程 Python 模块 |

完整语法、变量优先级、跨 Play 事实缓存（`hostvars`）与全部插件清单请阅读 [用户手册](USER_GUIDE.md)。

---

## 常用 CLI 命令速览

| 命令 | 用途 |
| --- | --- |
| `fleetkite run` | 执行剧本（支持 `--check`、`--diff`、`--limit`、`--tags`/`--skip-tags`、`-e`/`--var-file`、`--format json`、`--report-html`） |
| `fleetkite validate` | 离线校验剧本结构、主机/分组与可见参数（支持 `--inline`、`--strict`、`--config -`） |
| `fleetkite inspect` | 离线预览各 Play 匹配主机、执行步骤、预演支持度及静态告警 |
| `fleetkite plugins` | 查看插件列表/详情，以及外部插件包的 `verify` / `install` / `lock` / `trust` / `revoke` / `keygen` / `sign` |
| `fleetkite schema` | 输出 CLI 命令、选项、退出码与任务通用字段的机器可读元数据 |
| `fleetkite diagnose` | 对 `--json-summary` 或 `--history` JSONL 结果进行失败分类并给出排查建议 |
| `fleetkite templates` | 列出或离线渲染内置只读剧本草稿（`facts`、`file-stat`） |
| `fleetkite mcp` | 启动基于 stdio 的只读 MCP 服务，向 AI 工具暴露插件元数据、离线校验与故障诊断能力 |
| `fleetkite vault` | 配合环境变量 `FLEETKITE_VAULT_PASS` 加解密敏感变量值 |
| `fleetkite convert` | 将本地 YAML/JSON 剧本标准化转换并输出为 JSON |
| `fleetkite version` / `help` | 查看构建版本与命令帮助 |

---

## 仓库目录结构

```text
.
├── cmd/                        # fleetkite CLI 主程序与 MCP 入口
├── config/                     # 剧本解析、Inventory 展开、Role 加载与配置校验
├── executor/                   # 并发执行器、连接池、变量/事实缓存、SFTP/提权文件存储、报表
├── plugins/                    # 27 个内置核心插件实现
├── pkg/
│   ├── plugin/                 # 内置插件接口、VariableStore 与脱敏机制
│   ├── extension/              # 外部插件包解析、签名、锁/信任存储、Goja 与 Wasm 运行时
│   └── util/                   # SSH/ProxyJump、Vault 加解密、模板引擎与 CEL 求值器
├── plugin-sdk/                 # 独立 Go 模块：用于编写与单元测试 Go / Wasm 编译插件
├── sdk/                        # 供集成方嵌入的 Go SDK 及团队 Web 控制台入口
├── internal/workflow/          # 目录元数据、离线检查、故障诊断与模板渲染共享逻辑
├── examples/
│   ├── ops-playbooks/          # 7 套生产级运维实战剧本与测试驱动
│   ├── cli-tests/              # CLI 回归套件与自动化测试夹具
│   ├── plugins/                # JavaScript 脚本插件示例、安全审批配置与验收脚本
│   └── desktop-plugin-tests/   # 桌面端导入与回归测试包
├── wails-app/                  # 跨平台桌面端应用（Wails v2 + React + TypeScript）
├── docs/                       # 产品需求、插件规范与设计文档
├── USER_GUIDE.md               # 详尽用户手册（桌面上手 + 剧本/插件/CLI 完整参考）
└── AGENTS.md                   # 开发与维护协作规范
```

---

## 延伸阅读

- [文档索引](docs/README.md)汇总产品需求、使用指南、历史设计和开发复盘。
- [用户手册（USER_GUIDE.md）](USER_GUIDE.md)：桌面工作台快速上手、完整剧本结构、执行顺序、变量/事实/`hostvars` 优先级、全部 27 个内置插件与 3 个指令参数示例、外部插件机制、CLI 及 MCP 完整参考。
- [FleetKite 桌面端说明（wails-app/README.md）](wails-app/README.md)：SSH 终端、SFTP/ZMODEM、资产与凭证、可视化剧本/角色编辑、代理转发、定时/Webhook 队列与工作区加密备份的详细操作指南。
- [实战运维剧本库](examples/ops-playbooks/README.md)：集群巡检、安全基线、应用发布、跨发行版装机、容灾回滚与滚动维护示例。
- [外置插件从零开发与能力指南](docs/guides/PLUGIN_AUTHORING_GUIDE.md)：JavaScript（Goja）与 Go/Wasm（WASI）从零实战教程、全部宿主能力/标准库 API 签名及边界参考。
- [外部插件示例集](examples/plugins/README.md) & [运维插件编写手册](examples/plugins/host-api-cookbook.md)：JavaScript 脚本插件编写、权限审批、Ed25519 签名与典型场景示例。
- [Go / Wasm 插件 SDK](plugin-sdk/README.md)：使用 Go + WASI Preview 1 构建跨平台编译插件。
- [开发协作规范（AGENTS.md）](AGENTS.md) · [产品总需求](docs/requirements/REQUIREMENTS.md) · [插件系统需求](docs/requirements/PLUGIN_REQUIREMENTS.md) · [文档范围与验收](docs/requirements/USER_DOCUMENTATION_REQUIREMENTS.md)

## 开源协议

FleetKite 的原创源代码采用 [Apache License 2.0](LICENSE)。第三方组件保留各自的许可证，见[第三方许可说明](THIRD_PARTY_NOTICES.md)。本许可不授予 FleetKite 名称、标志或其他商标的使用权，但不限制 Apache License 2.0 第 6 条允许的使用。
