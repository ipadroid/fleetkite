# FleetKite 用户文档优化与同步需求

> 入口文档：[FleetKite 产品需求](REQUIREMENTS.md) · 任务跟踪：[TODO](../../TODO.md)

## 1. 背景与目标

在 FleetKite 多阶段功能演进完成后，用户入口文档（`README.md`）、用户手册（`USER_GUIDE.md`）以及外部插件开发文档中需要一次全面对齐源码的系统性重构，解决以下问题：

1. **按真实实现消除偏差与臆造风险**：对照 `config/`、`executor/`、`plugins/`、`pkg/`、`plugin-sdk/`、`cmd/` 与 `internal/workflow/` 逐项核对剧本结构、执行顺序、变量优先级与全部 27 个内置插件 + 3 个编排指令的输入输出，避免与 Ansible/Jinja2 混淆（如 CEL 表达式、`register` 展平结构与 `loop` 覆盖行为、跨 Play `hostvars`、`connection: local` 支持范围、`gotmpl` 与内置过滤器差异）。
2. **统一外部插件描述方式**：以描述性命名区分两种外部插件实现方式（**JavaScript 脚本插件（Goja 运行时）** 与 **Go / Wasm 编译插件（WASI 运行时）**），在面向用户的文档与示例 README 中移除以开发阶段号（如 `v1.5`、`v2.0`）作为插件类别的称呼；同时保留实际清单语法所需的真实协议字段（`apiVersion: fleetkite.io/v1` / `fleetkite.io/v1.5` / `fleetkite.io/v2`、`runtime.type: goja` / `wasm-wasi`）并明确各自用途。
3. **移除未正式发布前的历史迁移措辞**：产品尚未正式发版，用户文档中不保留“旧版兼容”“旧项目升级”“向后兼容旧语法”等误导描述，只说明现行确定语义。
4. **结构与入口清晰分工**：`README.md` 保持简洁清晰的项目入口定位；`USER_GUIDE.md` 作为详尽、可检索的完整参考手册，并同步修订 `plugin-sdk/README.md` 与 `examples/plugins/` 下的 README。

---

## 2. 需求范围

1. **`README.md`（入口重写）**：核心定位与能力、与 Ansible 的核心差异提示、两种外部插件方式简介、构建与首次校验/运行指南、CLI 命令速览、目录结构及已验证的文档导航链接（修复既有无效链接）。
2. **`USER_GUIDE.md`（详尽参考手册重写）**：
   - 第 1 章：剧本 / 清单 / Play / Roles / Tasks / Handlers / Compensate 的对象关系图与端到端执行顺序、单任务执行流水线、与 Ansible 的对照差异。
   - 第 2 章：剧本三种写法与顶层字段、`global` 全字段、`servers`/`inventory`/`group_vars`/`host_vars`/动态脚本与主机选择器、`plays` 字段、`roles` 路径解析规则与任务全量公共字段。
   - 第 3 章：6 层静态初始化优先级与运行时更新机制、跨 Play 隔离与 `set_fact cacheable: true` / `hostvars` 跨主机引用、`setup`/`gather_facts` 全部 `fleetkite_*` 事实、`register` 展平结构与 `loop` 覆盖语义、敏感变量 `***MASKED***` 脱敏与 Vault、14 个内置过滤器与 `gotmpl` 引擎、CEL 条件与 `result.*` / `result_<field>` 语法。
   - 第 4 章：能力速查表 + 全部 27 个内置插件与 3 个编排指令的输入参数表、预演/Diff/Local/Become 特性、`register` 返回字段、带用途注释的 YAML 示例与后续引用示例。
   - 第 5 章：描述性双体系外部插件详解、打包规范、签名/锁/本地审批工作流、全部权限与修饰权限及 `scopes.json`、剧本调用方式。
   - 第 6 章：12 个 CLI 子命令全解、退出码与结构化报告、7 个只读 MCP 工具、SSH/传输/Vault 安全实践与桌面端/SDK 入口。
3. **插件与示例文档同步（仅文档，不改任何代码）**：
   - 同步 `plugin-sdk/README.md` 与 `examples/plugins/README.md`、`examples/plugins/host-api-cookbook.md` 及相关样例子目录 README，消除开发阶段号类目命名与预发布迁移表述。
4. **需求文档入口维护**：按 [AGENTS.md](../../AGENTS.md) 在本专题文档记录范围与验收，并在 [产品总需求](REQUIREMENTS.md) 追加入口摘要与链接（不改动用户主树并行维护的大段章节）。

---

## 3. 验收标准

1. **真实性**：`README.md` 与 `USER_GUIDE.md` 所列全部 CLI 子命令/参数、退出码、27 个内置插件、3 个包含指令、变量优先级、`loop`/`register`/`hostvars` 行为、过滤器和权限名称与对应源码逐一核对一致，不存在臆造字段。
2. **术语规范**：用户文档中不再出现以开发阶段号（`v1.5`/`v2.0`）划分插件类别，以及面向正式发版前不存在的“旧版兼容/旧语法迁移”措辞。
3. **链接与示例完整性**：仓库内部相对链接全部指向真实存在的文件与有效标题锚点；仅修改 Markdown 文档，零源码变动。

---

## 4. 状态与验收依据

| 模块 | 状态 | 验收依据 |
| --- | --- | --- |
| `README.md` 与 `USER_GUIDE.md` 重写 | 已完成 | 已逐一核对 `cmd/main.go`、`cmd/execution.go`、`cmd/commands.go`、`cmd/plugins_manage.go`、`cmd/mcp.go`、`config/config.go`、`config/inventory.go`、`config/role_loader.go`、`executor/runner.go`、`executor/facts.go`、`executor/loop_handling.go`、`executor/reporting.go`、`plugins/*.go`、`pkg/extension/*.go`、`pkg/util/template.go`、`pkg/util/go_template.go`、`pkg/util/expr.go` 与 `internal/workflow/catalog.go`，覆盖全部 27 个内置插件、3 个包含指令及双外部插件体系 |
| `plugin-sdk` 与 `examples/plugins` 文档同步 | 已完成 | 同步更新 `plugin-sdk/README.md`、`examples/plugins/README.md`、`examples/plugins/host-api-cookbook.md` 及 8 个子示例 README，统一采用描述性插件命名（JavaScript 脚本插件与 Go / Wasm 编译插件）并说明真实 `manifest.yaml` `apiVersion`/`runtime.type` 用途 |
| 一致性、链接与零代码改动自查 | 已完成 | 已执行内部 Markdown 链接与锚点存在性脚本校验、关键字自查（确认用户文档无阶段号类目及非代码修改）、`git status` / `git diff` 核验仅包含文档变更 |
| 外置插件从零开发与能力指南（`docs/guides/PLUGIN_AUTHORING_GUIDE.md`） | 已完成 | 新增 JS（Goja）与 Go/Wasm（WASI）两条最小自足教程及按用途组织的全部 `host.*` / `std.*` / SDK 能力参考，并在 `README.md`、`USER_GUIDE.md`、`plugin-sdk/README.md` 补充入门链接；本地安全临时目录验证通过 CLI 校验/安装/锁定/审批/剧本校验、`wasip1` 编译与 `go test`、以及 `extension.Goja` / `extension.Wasm` 沙箱执行（未含真实远端 SSH `fleetkite run`） |

<a id="bilingual-user-documentation"></a>

## 5. 双语入口文档与桌面配图

- 中文 README 和用户手册在原有占位处插入隔离演示环境的实拍图。README 首屏展示工作台 GIF，手册按上手步骤展示资产导入入口、首次主机密钥核对、只读巡检、终端与 SFTP、剧本编排、差异预检和执行审计。
- 提供 `README.en.md` 和 `USER_GUIDE.en.md`，两组文档各提供中英文切换入口。英文手册覆盖桌面上手及第 1–6 章的参考主题，并注明配图为中文演示界面。文档通过仓库相对路径共用 `website/public/images/docs/` 下的媒体文件。README、用户手册和桌面端说明的站内文件链接与命令示例可在任意名称的检出目录使用。
- **状态**：已完成。检查了中英文 README 和用户手册的本地链接、标题锚点与图片路径，确认截图可解码。在名为 `fleetkite` 的临时检出目录再次验证这四份文档和桌面端说明，共 201 处相对链接及图片引用通过。英文手册核对了 27 个内置插件、三个包含指令的独立条目和 39 段可解析的 YAML 示例。官网静态构建通过，快速开始两种语言均引用同一张 10 帧 GIF。
