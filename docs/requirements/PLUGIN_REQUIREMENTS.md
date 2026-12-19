# FleetKite 插件系统需求

> 状态：现行需求汇总（2026-11-24）。本文是插件体系的**专文**，定义包格式、权限与作用域、Host API、Wasm 运行时、审批流程与各端一致性。
>
> 上位文档：[产品需求文档](REQUIREMENTS.md)（插件部分只给概述与链接）。使用说明：[外置插件从零开发与能力指南](../guides/PLUGIN_AUTHORING_GUIDE.md)、[用户手册 · 外部扩展插件体系](../../USER_GUIDE.md#第-5-章外部扩展插件体系)、[Go 插件 SDK](../../plugin-sdk/README.md)、[社区插件样例](../../examples/plugins/README.md)。
>
> 历史设计稿：[插件 v1 规范草案](../design/2026-11-22-plugin-ecosystem-v1.md)、[Host API v1.5 与文件传输设计](../design/2026-11-23-fleetkite-host-api-and-file-transfer.md)、[插件 v2.0 Wasm 运行时](../design/2026-11-24-plugin-runtime-v2.md)。

---

## 1. 定位与设计目标

### 1.1 目标

让运维团队能在**不修改 FleetKite 内核**的前提下扩展自动化能力，同时保证：

1. **插件不能自我扩权**：能访问什么由 Manifest 声明 + 本机审批共同决定，插件无法在运行时扩大范围；
2. **行为可预演**：插件任务与内置插件共享 `--check` / `--diff` 语义；
3. **可移植**：同一份包在 Linux / macOS / Windows 控制端安装后行为一致（Wasm v2）；
4. **可审计**：包内容以摘要为身份，摘要变化必须重新审批；
5. **失败可控**：取消、超时、配额、脱敏在 Core 侧统一执行。

### 1.2 体系划分

| 层 | 位置 | 职责 |
| --- | --- | --- |
| Core（可信执行面） | `pkg/extension/`、`executor/extension_*.go` | Manifest 与包校验、摘要计算、审批与作用域校验、Host 方法注册表与真实后端、check/diff 语义、取消、超时、脱敏、配额 |
| 作者 SDK（不可信插件面） | `plugin-sdk/`（独立 Go module，仅依赖标准库） | 作者侧的协议实现、类型与调用糖；只做客户端自查，真实授权由 Core 决定 |
| 内置插件（另一套体系） | `plugins/`、`pkg/plugin/` | FleetKite 自带的任务类型，与外部插件并列注册在同一目录 |

`pkg/extension/invocation.go` 中的 `Selected.Execute` 按 Manifest 的 `runtime.type` 选择 `goja` 或 `wasm-wasi`。未知类型直接返回错误。

---

## 2. 包格式与 Manifest

### 2.1 apiVersion 与运行时矩阵

| apiVersion | runtime.type | entry | 状态 |
| --- | --- | --- | --- |
| `fleetkite.io/v1` | `goja` | 单个 `.js` 文件 | 已完成 |
| `fleetkite.io/v1.5` | `goja` | 单个 `.js` 文件 | 已完成 |
| `fleetkite.io/v2` | `wasm-wasi` | 固定为 `plugin.wasm` | 已完成 |

约束：`v1` / `v1.5` 只接受 `goja`；`v2` 只接受 `wasm-wasi` 且入口名必须是 `plugin.wasm`；不存在"v1.5 + wasm"的组合。

### 2.2 Manifest 字段

必填：`apiVersion`、`kind`（固定 `Plugin`）、`id`、`version`、`title`、`description`、`runtime`、`permissions`、`argsSchema`、`examples`。

| 字段 | 规则 |
| --- | --- |
| `id` | `namespace/name`，两段各 1–63 字符，小写 ASCII 字母、数字与内部连字符；带命名空间的 ID 不能覆盖内置插件 |
| `version` | 精确 SemVer |
| `runtime` | `type` + `entry`；`entry` 位于包根目录 |
| `permissions` | 不可为空、不可重复、必须是合法权限；参与本机审批 |
| `argsSchema` | JSON Schema **Draft-07**，根必须是 `type: object` 且显式 `additionalProperties: false` |
| `examples` | 至少一条，含 `name` 与可直接使用的 `args`；入库前用 `argsSchema` 校验 |

未知字段一律报错；YAML 必须恰好一个文档。

`argsSchema` 细则：只接受 `http://json-schema.org/draft-07/schema#`；`$id` 不支持；`$ref` 只允许同一份 Schema 内的本地引用；外部引用被禁用。文档注解支持 `title`、`description`、`examples`、`default`、`x-sensitive: true`、`x-ui.widget`（`text` / `textarea` / `password`）。

### 2.3 包内容与体积上限

| 项目 | 上限 |
| --- | --- |
| 包成员 | 512 KiB（可选 `signature.json` 上限 4 KiB） |
| 资产条目数 | 64 |
| 元数据 + 资产合计 | 4 MiB |
| Wasm 入口 | 32 MiB |
| 资产路径 | 必须匹配 `assets/...` 形式，目录可用但不允许穿越 |

包可包含：`manifest.yaml`、入口文件、可选 `README.md` / `LICENSE`、可选 `signature.json`、可选 `assets/**`（`assets` 仅对非 v1 的 apiVersion 开放）。

来源：

- **目录来源**：只读取上表列出的成员，同一开发目录可以保留测试与工具文件。
- **ZIP 来源**：拒绝多余成员、重复路径、符号链接与非普通文件；拒绝路径穿越。

安装来源目前**只有**本地目录与本地 ZIP 两种（见第 11 章）。

---

## 3. 身份、锁定与审批

### 3.1 摘要（内容身份）

摘要按**已校验成员集合**计算：

```
对每个成员按文件名字典序累加： "<sha256hex(文件字节)> <成员名>\n"
digest = sha256( 累加结果 ) 的十六进制小写
```

ZIP 的压缩方式、时间戳与条目顺序不参与摘要，因此**同一份内容打成目录或 ZIP 会得到相同摘要**。安装后重新读取缓存会重算并比对，不一致即判定缓存损坏。

### 3.2 项目锁文件 `plugins.lock.json`

- 位置：项目目录（桌面 ZIP 项目为包根目录，其他桌面项目为 ID 对应的私有项目目录）；随桌面导出 CLI 配置携带。
- 结构：`{"version":1,"plugins":{"<id>":{"version":"x.y.z","sha256":"<64 位小写十六进制>"}}}`。
- 规则：同一项目内同一 ID 只锁定一个版本；使用外部插件的项目必须有匹配条目，内置插件无需锁定；导入时校验结构并显示缺失依赖。
- 写入：文件锁 + 临时文件原子替换；元数据 ≤ 1 MiB。
- 项目关联用于固定版本。没有任务引用的条目保留在项目锁中，并可在插件管理中维护。运行和预演只解析被引用的插件，闲置条目的安装或授权状态不影响运行。

### 3.3 本机信任文件 `trust.json`

- 位置：`<数据目录>/plugins/trust.json`，只保存在本机，项目**不能**创建或修改它。
- 桌面端的加密工作区备份可携带该文件、按摘要保存的安装包和项目锁，并在用户解锁备份后解包到独立工作区。启用该工作区后，审批仍只对原摘要和作用域有效。项目 ZIP 导入不携带本机审批。
- 结构：`{"version":1,"approvals":{"<插件 ID>":{"<摘要>":{"grants":[...],"approvedAt":"...","textRoots":[...], ...}}}}`。
- 审批规则：
  - `grants` 只能来自 Manifest 已声明的权限，且 **Manifest 的每个权限都必须被批准**，缺一即拒绝执行；
  - 文件类权限至少需要一个 `textRoots` 作用域；有 `textRoots` 也必须存在文件类权限；
  - 作用域须通过统一的目录、目标身份与端点校验；
  - 内容变更或升级产生的新摘要必须重新批准；旧摘要的历史批准只对原内容有效，可显式撤销，项目回退到旧包时可复用仍有效的历史批准。
- 桌面端确认运行或预演时，检查主剧本及展开后的角色、处理器和嵌套任务中声明的插件。预检失败在确认框展示具体插件、版本和错误，审批问题提供插件管理入口。
- `include_tasks` 在运行到该步骤并解析文件后校验其中引用的插件。运行开始时读取项目锁和审批快照，插件首次被解析时校验固定摘要和授权，之后复用该版本。校验失败时拒绝调用插件，并在任务日志和审计明细中记录原因。

### 3.4 作用域词汇表

| 作用域字段 | 作用 | 数量上限 |
| --- | --- | --- |
| `textRoots` | 目录别名 → 目标主机（address/port/user）+ 路径 + 可选提权身份 | 按审批约束 |
| `httpEndpoints` | 端点别名 → 固定 URL、方法、`location`、`allowAuthorization`、`appendPathSegment`、`queryKeys` | 1–16 |
| `commandProfiles` | 固定命令档案名 | 按审批约束 |
| `firewallPorts` | 数字端口 + `tcp`/`udp` | ≤ 32 |
| `serviceUnits` | systemd unit + 允许的动作（`start`/`stop`/`restart`/`reload`/`enable`/`disable`） | unit 1–32，每 unit 动作 ≤ 6 |
| `probeEndpoints` | 探针别名 → host/port/`location`/`tls` | 1–16 |
| `packages` | 仓库包名 | ≤ 32 |
| `artifactSources` | 制品别名 → URL、SHA-256、格式（`zip`/`tar.gz`/`raw`）、`redirectHosts` | 1–8 |

固定命令档案：`disk-usage`、`systemd-daemon-reload`、`nginx-site`、`ufw-status`、`firewalld-state`、`ufw-allow-port`、`firewalld-add-runtime-port`。

### 3.5 升级与重新审批

1. 安装新版本产生新摘要 → 旧摘要的审批不适用。
2. 审批新摘要时的**建议作用域**只继承最近一次审批中的普通 `textRoots`，并且**剔除带提权的条目**；`httpEndpoints`、`commandProfiles` 等资源类作用域**一律不继承**，必须显式重新输入。
3. 桌面列出正在使用较早版本的项目（"升级项目"），授权新版后可逐个切换。
4. 切换项目固定前会比对旧摘要，摘要变化时要求刷新项目，避免"用旧审批跑新内容"。
5. 仍被项目固定的插件不允许卸载，需先解除关联或切换版本。

### 3.6 插件签名与发布者身份（可选）

目录与 ZIP 均支持可选根文件 `signature.json`：

- **信封格式**：严格 JSON（禁止重复键、未知字段、尾随数据及 `null` 值），体积上限 4 KiB，包含 `version: 1`、可选 `algorithm: "ed25519"`、标准 Base64（含 `=` 填充、无空白）的 32 字节 Ed25519 `publicKey` 与 64 字节 `signature`。
- **验签消息**：ASCII 前缀 `FleetKite plugin signature v1\n` + 不含 `signature.json` 的既有排序文件摘要（64 位小写十六进制） + `\n`。
- **摘要与兼容**：安装、项目锁定与本机审批的包摘要 `Digest` 继续采用第 3.1 节算法（签名包包含 `signature.json`，未签名包与既有摘要完全兼容）。
- **严格失败**：只要包内存在 `signature.json`，任何格式错误、验签失败或内容篡改都会直接拒绝读取/安装/缓存加载，**绝不降级为未签名包**。
- **发布者身份**：验签成功后计算公钥原始字节的 SHA-256 小写十六进制指纹作为 `publisher`，通过插件目录（`plugins list|show|verify|install`、MCP、SDK、桌面端）公开。
- **信任边界**：`publisher` 仅证明发布者持有对应签名私钥，**不触发自动授权**，也不引入在线 PKI 或在线分发；本机 `trust.json` 授权仍完全独立。签名私钥仅保存在本地签名端（`0600`），禁止进入插件目录、ZIP 包或输出日志。

---

## 4. 权限模型

### 4.1 权限清单

| 权限 | 含义 | 允许版本 |
| --- | --- | --- |
| `facts.read` | 读取四项只读事实（`osId`/`osVersionId`/`architecture`/`serviceManager`） | v1 / v1.5 / v2 |
| `service.status` | 查询 systemd unit 状态 | v1 / v1.5 / v2 |
| `text.ensure` | 在已授权目录内创建/更新 UTF-8 文本 | v1 / v1.5 / v2 |
| `text.ensure.become` | 允许 `text.ensure` 走提权路径 | v1.5 / v2 |
| `fs.read` | 读取已授权目录内的文件内容与元数据 | v1.5 / v2 |
| `fs.manage` | 建目录、删文件、建软链、写文件 | v1.5 / v2 |
| `fs.become` | 允许文件类操作走提权路径 | v1.5 / v2 |
| `cmd.query` | 调用只读固定命令档案 | v1.5 / v2 |
| `cmd.change` | 调用变更类固定命令档案 | v1.5 / v2 |
| `cmd.validate` | 允许对写前校验使用指定命令档案 | v1.5 / v2 |
| `http.request` | 调用已批准的固定 HTTP 端点 | v1.5 / v2 |
| `net.probe` | 对已批准的端点做 TCP/TLS 探针 | v1.5 / v2 |
| `pkg.query` / `pkg.ensure` | 查询 / 安装已批准的仓库包 | v1.5 / v2 |
| `artifact.fetch` | 下载已批准的制品并核对 SHA-256 | v1.5 / v2 |
| `archive.extract` | 从已批准制品中解出成员 | v1.5 / v2 |
| `service.ensure` | 对已批准的 unit 执行动作 | v1.5 / v2 |

权限依赖约束：`text.ensure.become` 需要 `text.ensure`；`fs.become` 需要 `fs.read`/`fs.manage`/`archive.extract` 之一；`cmd.validate` 需要 `fs.manage`；`archive.extract` 需要 `artifact.fetch`。

### 4.2 修饰型权限（没有独立 Host 方法）

`text.ensure.become`、`fs.become`、`cmd.validate` **不是**独立能力方法，而是**门控型权限**：

- `text.ensure.become` / `fs.become`：允许对应调用在满足"命中已批准的 SSH 主机、端口、登录用户、提权方法与有效用户，且目标位于项目传输白名单内"时走提权路径；提权目录须预先存在、由有效用户拥有且权限 `0700`。
- `cmd.validate`：不提供 `host.cmd.validate`；写前校验通过 `host.fs.write({..., validate: "nginx-site"})` 生效，Core 在已批准的 `nginx-site` 命令档案存在时执行 Nginx 语法校验；校验失败保留原配置并清理暂存文件。

**文档要求：** 面向插件作者介绍权限时必须说明这一区分，避免作者误以为存在 `host.cmd.validate` 方法。

### 4.3 无需权限即可使用的能力

`host.log.debug/info/warn`（消息 ≤ 4096 字节）、`host.sleep`（整数毫秒 0–30000，受任务与调用上下文取消约束，实际执行与 check 模式均可用）、`host.bundle.readAsset(path)`（读取参加摘要的包内资产）以及 `host.std.*`（Wasm 宿主纯运算能力，对应 Goja `std.*` 全部 18 个方法，受 64 KiB 输入 / 8 KiB 模板与每任务 4 次 bcrypt 上限约束）在对应运行时均可用，且**不要求任何权限**——它们不接触目标主机外部资源。

---

## 5. Host API 能力矩阵

### 5.1 Goja v1（`fleetkite.io/v1`）

| 能力 | 形式 |
| --- | --- |
| 只读事实 | `host.facts`（脚本执行前由 Core 预取的值快照） |
| 服务状态 | `host.service.status(unit)` |
| 文本管理 | `host.text.ensure({root, path, content})` |

v1 插件没有 `require`、没有 `vars.get`、没有任意 SSH 命令、没有控制端文件系统 / 网络 / 进程 / 环境变量访问。调用栈上限 512，超时 60 秒。

### 5.2 Goja v1.5（`fleetkite.io/v1.5`）

在 v1 之上追加：

| 命名空间 | 方法 |
| --- | --- |
| `host.fs` | `stat`、`readText`、`mkdir`、`absent`、`symlink`、`write`（可带 `validate`） |
| `host.service` | `ensure({unit, action})` |
| `host.net` | `probe(alias)`（可返回 `notAfter`、`issuer`、`san`，含 `verified` 与 `reachable`） |
| `host.pkg` | `query(name)`、`ensure(name)` |
| `host.artifact` | `fetch(alias)` |
| `host.archive` | `extract({alias, member, root, path, executable})` |
| `host.cmd` | `query(profile[, options])`、`change(profile[, options])` |
| `host.http` | `request(alias[, body[, options]])` |
| `host.log` | `debug` / `info` / `warn` |
| `host.sleep` | `sleep(ms)`，0–30000，受任务取消约束 |
| `host.bundle` | `readAsset(path)` |
| `std.*` | `codec.yaml/toml/ini.parse/stringify`、`codec.base64.encode/decode`、`crypto.sha256`、`crypto.hmacSha256`、`crypto.bcrypt`、`ops.semver.compare/satisfies`、`ops.net.parseCIDR/contains`、`ops.path.join/clean`、`template.render` |

`std.*` 边界：YAML 禁用 alias 与过深嵌套；INI 为 section → 字符串键值；TOML 序列化拒绝 null；转换生成新文本，不保留注释与原始排版；bcrypt 每任务最多 4 次；`std` 输入 ≤ 64 KiB；模板 ≤ 8 KiB。

HTTP 边界：只允许获批的方法、一个可追加路径段、获批查询键、JSON 请求体与获批的 Authorization 头；目标 URL 由别名决定；禁止重定向与环境代理；限制请求 / 响应大小与超时；写方法（PUT/PATCH/DELETE）在预演时跳过并返回 `skipped`。

### 5.3 Wasm v2（`fleetkite.io/v2`）

Wasm 侧只提供 v2 ABI 中**已接线**的能力：

| 能力 | 说明 |
| --- | --- |
| `facts.read`、`service.status`、`text.ensure` | 与 Goja 同一套 Core 实现 |
| `fs.read` / `fs.manage` / `fs.become` | 同上 |
| `service.ensure`、`net.probe`、`pkg.*`、`artifact.fetch`、`archive.extract` | 同上 |
| `cmd.query` / `cmd.change` | 同上 |
| `http.request` | 同上 |
| `host.log` | 走 `host_call`，计入 Host 调用预算 |
| `host.sleep` | 走 `host_call`，计入 Host 调用预算；要求 JSON 对象 `{ "ms": <0..30000 整数> }`，0 立即返回且遵守取消，实际执行与 check 模式均可用 |
| `host.bundle.readAsset` | 同上 |
| `host.std.*` | 走 `host_call`，计入 Host 调用预算；与 Goja 共用 18 个 `std.*` 方法及既有契约（输入 ≤ 64 KiB、模板 ≤ 8 KiB、每任务独立 bcrypt 最多 4 次，遵守 YAML/TOML/INI/Base64/SemVer/Net/Path/Template 错误边界），无需额外权限，实际执行与 check 模式均可用 |

SDK 提供 `Host.Sleep(ctx, duration)` 调用宿主 `host.sleep`（校验 0–30000 整毫秒，保留包级 `fkplugin.Sleep(ctx, duration)` 本地兼容），并提供 `Host.Std()`（`Codec` / `Crypto` / `Ops` / `Template` 类型化客户端）调用 `host.std.*`。

**Wasm 侧当前没有的能力（与 Goja 的显式差异）：**

- WASI **不提供**控制端目录、环境变量、网络端点与可读 stdin；
- `cmd.validate` 同样只能通过 `fs.write(validate: ...)` 生效。

### 5.4 结果语义

- Core 汇总变更与跳过结果为 `host_operations`，同时保留原有任务状态；同一任务可以同时出现 `would_change` 与 `skipped`。
- 文本 diff 在生成前遮蔽已知敏感值；二进制 diff 显示 SHA-256。
- 脚本输出的顶层包含 `status`、`msg` 或 `diff` 时，Core 拒绝该输出并报告键名。
- Core 错误（信任、权限、取消）在条件处理前返回，保留真实错误；只有业务错误允许由 `failed_when` / `ignore_errors` 处理。

---

## 6. Wasm v2 运行时需求

### 6.1 宿主 ABI

Wasm 模块使用 WASI command 形式：导出无参无返回的 `_start` 与名为 `memory` 的线性内存，通过 `fleetkite` 模块的四个导入与 Core 交互。

| 导入 | 用途 |
| --- | --- |
| `get_input() -> u32` | 准备输入缓冲并返回字节数；对象含 `protocolVersion`、`approvedMethods`、`args`、`mode` 与任务截止时间 |
| `host_call(ptr, len) -> u32` | 以 `{method, params}` 同步调用一个已批准的 Host 方法，返回响应长度；可选 `deadline` 只能缩短任务时限 |
| `host_read(ptr, len) -> u32` | 把输入或 Host 响应复制到 guest 的线性内存并消费缓冲 |
| `set_output(ptr, len) -> u32` | 提交唯一终态结果，返回 1 表示接受 |

ABI 版本字符串为 `"1"`。请求、响应与输出的 JSON 载荷上限各 1 MiB。调用序列是状态机：`get_input` → 任意次 `host_call` + `host_read` → `set_output`；次序错乱、越权、超限与 trap 都判为任务错误。

### 6.2 限额

| 项目 | 值 |
| --- | --- |
| 线性内存 | 128 MiB（2048 页） |
| 载荷（请求 / 响应 / 输出） | 各 1 MiB |
| Host 调用预算 | 256 次 / 任务 |
| 敏感 I/O 子预算 | 32 次 / 任务 |
| stdout + stderr 诊断缓冲 | 64 KiB，超限以提示替换原文 |
| 编译模块缓存 | 最多 8 个（LRU 淘汰） |
| 表 / 结构向量 | 分别 ≤ 2^16 / 2^17 |
| 任务时限 | 剧本任务超时与 60 秒取短 |

### 6.3 审批与作用域在 Wasm 路径的一致性

- `Wasm.Execute` 先执行与 Goja **完全相同**的审批校验；
- 随包下发的 `approvedMethods` 即 Core 按审批注册的方法名集合；guest 侧 `Host.checkMethod` 再自查一次，未在集合内的方法直接返回"方法未找到"；
- `host_call` 只接受 `host.` 前缀、方法名长度受限；
- Host 错误对 guest 只返回通用失败，真实原因由 Core 记录并脱敏。

### 6.4 取消、隔离与预演

- 取消：Core 使用 `WithCloseOnContextDone(true)` 的解释器运行时，取消会中断 guest 与受控 Host 调用；guest 可用更短的 `deadline`；等待受任务取消约束。
- 隔离：每个任务新建模块实例，退出后关闭实例；运行中安装或修改包不会更换该次运行的版本；动态包含的任务同样从快照解析插件。
- 预演：`mode`（`check` / `diff`）随输入下发；写方法在预演时被 Core 拦截并标记 `skipped`，插件读到 `Skipped=true`（例如 SDK 抛出 `ErrHTTPSkipped`）。

---

## 7. Go 插件 SDK 需求

- 模块：`github.com/ipadroid/fleetkite/plugin-sdk`，**只依赖 Go 标准库**。
- 入口：`fkplugin.ServeTyped`（Wasm）与 stdio 版 `fkplugin.Serve`；握手 `plugin.initialize` → `plugin.run`，取消通知 `plugin.cancel`（宽限 250 ms）；每进程只允许一次 `plugin.run`。
- 线上协议：JSON-RPC 2.0 行帧，单帧 ≤ 1 MiB，最多 8 个在途请求，最多 256 次 Host 调用。
- 作者侧客户端：`fkplugin.Host` 提供 `Service`、`Text`、`FS`、`HTTP`、`Net`、`Pkg`、`Artifact`、`Archive`、`Cmd`、`Bundle`、`Log`、`Std`（`Codec` / `Crypto` / `Ops` / `Template`）客户端与 `Sleep(ctx, duration)`（调用 `host.sleep` 并校验 0–30000 整毫秒；保留包级 `fkplugin.Sleep` 本地兼容），以及 `HTTP().RoundTripper()` 注入标准 HTTP transport 的用法。
- 测试：`fkplugin.NewHost` + 内存 `Transport` 可在普通 Go 环境下做单元测试，保留 Go 接口与类型。
- 构建：`GOOS=wasip1 GOARCH=wasm go build -trimpath -o plugin.wasm ./examples/<name>`；同一制品在各控制端平台安装。
- 三个示例：`probe`（`facts.read` + `net.probe`）、`config`（`fs.manage`）、`cloudapi`（`http.request`，经 `http.RoundTripper`）。

---

## 8. 参数表单与校验约定

- 同一份 Manifest 驱动四处的参数描述：CLI `plugins show`、MCP `describe_plugin`、桌面插件表单与 MCP 工具目录。
- 结构映射：字符串 / 数字 / 布尔 / 枚举 → 对应控件；固定字段的对象列表 → 每项独立编辑；复杂对象、联合类型、动态键 → 提供 YAML 编辑与可填入的示例。
- 校验分两段：**编辑与语法检查阶段**从 Manifest 校验字面量与字段结构，含变量的值保留到执行期；**执行阶段**先渲染 `args`，再递归校验渲染后的参数，禁止隐式字符串转数字。
- 整字段为单个 `{{ ... }}` 时保留求值器最终类型（含滤镜后的布尔、数字、对象、数组与显式 `null`）；混合文字插值仍是字符串；未解析引用报错并指出字段路径；超出 JavaScript 安全整数范围显式报错。
- 表单与高级任务 YAML 共用同一份后端校验，问题路径可定位到 `/checks/0` 这类参数路径。
- `x-sensitive: true` 与 `password` 控件接入 Core 的敏感值处理。
- Manifest 的 `default` 只作提示，**Core 不隐式写入默认值**。
- `check` / `diff` 支持情况由 Core 依据已声明能力派生，Manifest 不能自行声明"保证可预演"。

---

## 9. 各端一致性要求

| 能力 | CLI | SDK | 桌面 | MCP |
| --- | --- | --- | --- | --- |
| 安装（目录 / ZIP） | `plugins install` | `InstallPlugin` | 「从目录安装」/「安装 ZIP」 | — |
| 签名与校验 | `plugins keygen\|sign\|verify` | `GenerateSigningKeypair` / `SignDirectory` / `WriteSignedArchive` | 展示 `publisher` 指纹 | — |
| 查看元数据 | `plugins list\|show` | `PluginManagement` / `DescribePlugin` | 插件管理页 | `list_plugins` / `describe_plugin` |
| 项目固定 | `plugins lock` | `SetProjectPin` / `ChangeProjectPlugin` | 项目首次保存自动固定 | — |
| 审批 | `plugins trust`（`--roots` / `--scopes`） | `ApprovePlugin(WithScopes)` | 「审查并授权」对话框 | — |
| 撤销 | `plugins revoke` | `RevokePlugin` | 撤销审批 | — |
| 卸载 | — | `UninstallPlugin`（被项目固定时拒绝） | 卸载按钮 | — |
| 任务参数校验 | `plugins show` 示例 | `ValidatePluginTask` | 保存前校验 | `describe_plugin` 元数据 |

一致性要求：

1. 同一包在四处展示的元数据、参数与示例必须一致；
2. 审批只在**本机**发生，项目不能自带审批；
3. 已批准的 HTTP URL 属于本机信任配置，运行记录与日志**不写入 URL**（CLI 与 SDK 的展示路径会清空 URL，只显示别名、方法、格式与 SHA-256）；
4. 预演与 diff 语义与内置插件一致。

---

## 10. 验收要求

| 维度 | 要求 |
| --- | --- |
| 格式与身份 | 目录与 ZIP 安装得到相同摘要；摘要不符即拒绝执行；项目锁与本机信任按摘要绑定 |
| 审批边界 | 缺权限、越权端点、未审批目录、错误执行身份、路径穿越、符号链接越界一律拒绝 |
| 预演与幂等 | 预演不落盘、不发写请求、不发 PATCH；重复执行返回"无变更" |
| 取消与配额 | 取消能中断任务；内存、载荷、调用次数超限被 Core 拦截 |
| 隔离 | 插件读不到控制端文件、环境变量与网络端点 |
| 脱敏 | 敏感参数不进入日志、差异与审计 |
| 一致性 | CLI / SDK / 桌面 / MCP 展示与校验结果一致 |
| 真机范围 | Ubuntu 24.04 与 Rocky Linux 10（授权克隆机）；macOS 控制端；Windows 交叉编译 |

真机验收入口：`examples/plugins/verify.py`（安装、锁定、审批、预演、写入、幂等、越界拒绝）与 `examples/plugins/playbook.yml`。

---

### 维护约定

- 新增或变更插件需求时，在本文登记详细需求，并在[产品总需求](REQUIREMENTS.md#59-插件系统概述)加入摘要和对应链接。计划中、开发中、未完成或暂缓的项登记到 [TODO](../../TODO.md)。完成并验证后，更新本文第 11 章和总需求中的对应状态，记录验收依据并移除对应待办。

1. 插件能力的新增或语义变更，必须同时更新：Core 实现（`pkg/extension/`、`executor/extension_*.go`）、作者 SDK（`plugin-sdk/`）、Manifest 权限与作用域校验、四端一致性测试与本文第 4–6 章。
2. 新增 Host 方法必须先在 `pkg/extension/host_dispatch.go` 的注册表里按审批注册，再暴露给运行时；未注册的方法一律返回"未获批准"。
3. 权限词汇表、命令档案名、作用域字段名以代码字面量为准；文档与代码不一致时以代码为准并修订本文。
4. 插件样例一律放在 `examples/plugins/`，保留 `manifest.yaml`、入口、剧本与作用域示例；真实凭据不得入库。
5. 插件的真机验证只在显式授权的克隆机上进行，且不得由普通离线测试触发。

---

## 11. 特性状态清单

状态口径同 [产品需求文档 · 第 7 章](REQUIREMENTS.md#7-特性状态清单)。

### 11.1 已完成

- [内置插件重试与写入回执](CORE_PLUGIN_AUDIT.md#builtin-retry-boundaries)覆盖 `shell`、`docker`、`podman`、`transfer_file`、`get_url` 和 `template`。多步写入累积证据，回滚不清空记录。
- [管理类插件写入与重试](CORE_PLUGIN_AUDIT.md#management-retry-boundaries)覆盖软件包、服务、用户、文件及 Git，规定多步回执保留与失败脱敏。
- [文件和定时任务重试保护](CORE_PLUGIN_AUDIT.md#file-cron-retry-boundaries)规定如何区分只读失败、临时文件暂存、部分落地和变更回执丢失。
- [异步重试与插件参数校验](CORE_PLUGIN_AUDIT.md#async-argument-boundaries)规定异步查询的退出码格式和三个内置插件的参数校验规则。
- [插件参数校验与重试终止](CORE_PLUGIN_AUDIT.md#plugin-argument-retries)说明渲染后校验接口、参数类型和插件调用前的失败处理。
- [文件、等待、断言和交互插件的执行前校验](CORE_PLUGIN_AUDIT.md#plugin-preflight)说明模板键预处理、参数校验顺序和交互命令重发边界。
- [内置插件参数契约与后台任务预检](CORE_PLUGIN_AUDIT.md#builtin-contracts)说明新增内置插件时需要维护的契约表和非法输入回归。
- [写入结果、按需读取与插件运行指标](CORE_PLUGIN_AUDIT.md#write-outcomes-and-hostvars)已在开发版接入。内置插件可通过 `WriteAwarePlugin` 返回写入证据，首个接入的是 `http`。外置插件使用宿主记录。两者均不依赖插件输出中的字段决定是否重试。
- [写入重试与 Linux 进程限制](CORE_PLUGIN_AUDIT.md#extension-write-retries)适用于开发版。外置插件执行出错且已写入或写入结果不明时，终止外层 `until` 重试。Linux Goja 子进程将虚拟地址空间软硬上限收紧至启动用量加 512 MiB，原有更低限制继续生效。
- [运行时资源隔离](CORE_PLUGIN_AUDIT.md#runtime-recovery)已完成开发版验收。Goja 由当前程序启动工作进程，宿主保留审批、凭据和 Host 调度。每个宿主最多同时执行 4 个 Goja 调用和 4 个 Wasm 实例。等待名额计入 60 秒调用时限。Goja 的 128 MiB 堆对象采样阈值允许短时超出，Wasm 每个实例的线性内存上限保持 128 MiB。
- [参数快照与编译复用](CORE_PLUGIN_AUDIT.md#plugin-invocation-snapshot)已完成。Goja 和 Wasm 直接使用已校验的参数快照。每个 Goja 工作进程最多复用 8 个入口编译程序，桥接脚本单独编译一次。虚拟机、授权检查和调用预算仍按次隔离。验收见 `TestExtensionInvocationLifecycle`、`TestGojaUsesValidatedArguments`、`TestWasmSDKContract/validated_arguments`、`TestGojaProgramCacheIdentityAndLRU` 和 `TestGojaInvocationIsolationConcurrent`。
- [Goja 异常隔离](CORE_PLUGIN_AUDIT.md#task-expression-boundaries)已完成。脚本异常在调用时限内提取字符串或对象自身的字符串消息，正文最多 4096 个 UTF-16 码元。提取时禁止调用 Host API。调用结束后，错误链不再持有脚本抛出的异常对象。验收见 `TestGojaExceptionIsolation`、`TestGojaExceptionInspectionHasNoHostAccess` 和 `TestGojaExceptionSnapshotBoundsAndOutput`。
- [同步插件调用生命周期](CORE_PLUGIN_AUDIT.md#action-lifecycle)已统一。宿主管理每次尝试的连接、超时和取消回收。Goja 与 Wasm 共用运行前校验，按次隔离执行状态，复用 Wasm 编译缓存。现有插件接口、协议和审批格式保持兼容。验收见 `TestPluginInvocationLeaseLifetime`、`TestExtensionInvocationLifecycle`、`TestWasmSDKContract` 和 `TestContextConnectionJoinsCancellation`。
- [核心执行与插件审计](CORE_PLUGIN_AUDIT.md)覆盖运行时、项目锁和 SDK 取消。Goja 直接执行先检查运行时、审批和参数，每次执行共享 256 次 Host 调用额度，预取 facts 计一次。原有细分限额仍然适用。解析器固定创建时的 pin 映射，非法 pin 不得写入。
- stdio 子调用取消后释放本地槽位。已发送请求仍计入 8 个未应答请求的上限，允许一次迟到回复。验收见 `TestGojaHostCallBudget`、`TestResolverCapturesProjectPins`、`TestProjectLockRejectsInvalidPinWrites`、`TestServeIOCancelledHostCallsReleaseSlots` 和 `TestUnansweredCallsRespectWireLimit`。

**包与身份**

- v1 / v1.5 / v2 三种 apiVersion，Manifest 全字段校验与未知字段拒绝。
- 目录与 ZIP 两种来源，包成员与体积上限校验，ZIP 拒绝多余成员、重复路径、符号链接与非普通文件。
- 内容摘要算法（成员名排序 + 逐成员摘要拼接后二次哈希），目录与 ZIP 摘要一致。
- 插件签名与发布者身份：目录与 ZIP 统一支持可选 `signature.json`（Ed25519、严格 JSON、≤ 4 KiB），验签通过后暴露公钥 SHA-256 指纹 `publisher`；提供 `plugins keygen|sign|verify` 本地工作流，任何无效/篡改签名拒绝且不降级，本机审批仍独立。`pkg/extension`、`cmd` 与 `sdk` 测试覆盖目录与 ZIP 一致性、缓存重读、未签名兼容、篡改拒绝、无授权拦截及元数据公开。
- 项目锁 `plugins.lock.json` 与本机信任 `trust.json`，按"插件 ID + 摘要"绑定审批。
- 加密工作区备份中的插件迁移已完成。SDK 工作区往返回归验证安装包、项目锁和原审批作用域一并恢复，未获审批的插件仍需审批。
- 闲置的项目关联无需审批即可保留。SDK 回归验证无引用、主剧本直接引用及动态包含的校验时机，桌面回归验证确认框中的审批提示、插件管理入口与重试。
- 作用域校验：目录、端点、命令档案、unit、探针、包、制品、防火墙端口及其数量上限。

**Goja v1 / v1.5 运行时**

- v1 能力：`host.facts`、`host.service.status`、`host.text.ensure`。
- v1.5 能力：`host.fs.*`、`host.service.ensure`、`host.net.probe`、`host.pkg.*`、`host.artifact.fetch`、`host.archive.extract`、`host.cmd.*`、`host.http.request`、`host.log.*`、`host.sleep`、`host.bundle.readAsset` 与 `std.*`。
- 写前校验（`json` / `yaml` / `nginx-site`）、敏感值脱敏、`host_operations` 汇总、diff 上限与截断提示。

**Wasm v2 运行时**

- `wazero` + WASI Preview 1 运行时、四个宿主导入与调用序列状态机。
- 内存 / 载荷 / 调用次数 / 诊断缓冲 / 模块缓存限额，取消与 deadline 传递，审批与 `approvedMethods` 传递，check/diff 模式传递。
- 用户已确认 Wasm 版已构建。
- 同一 Wasm 制品在 macOS 与 Ubuntu 控制端完成运行验证，Windows amd64 CLI 与桌面端交叉编译通过。
- Go 插件 SDK：`fkplugin` 协议、作者客户端、`wasip1` 传输、三个可构建示例（probe / config / cloudapi）。
- 宿主 `host.sleep`：在统一 `hostDispatcher` 内建注册（无需额外授权，实际执行与 check 模式均可用），严格校验 `{"ms": 0..30000}` 整毫秒并遵守上下文取消与截止时间；`plugin-sdk` 提供 `Host.Sleep` 并保留包级 `fkplugin.Sleep` 本地兼容。根模块 `go test ./pkg/extension` 与 `plugin-sdk` `go test ./...` 覆盖输入边界、畸形 JSON、取消/超时及真实编译 WASI guest 经 `host_call` 的成功与超时/取消路径。
- 宿主 `host.std.*`：与 Goja `std.*` 共用纯运算逻辑与契约，在统一 `hostDispatcher` 注册全部 18 个 `host.std.<path>` 方法（无需额外授权，计入现有 `host_call` 预算，每任务独立 bcrypt 4 次上限，输入 ≤ 64 KiB、模板 ≤ 8 KiB）；`plugin-sdk` 提供 `Host.Std()` 类型化客户端（仅依赖标准库）。`go test -count=1 ./pkg/extension` 与 `plugin-sdk` `go test ./...` 覆盖全部方法与 Goja 回归、畸形/恶意输入边界、预算与任务隔离及真实编译 WASI guest 集成路径。

**治理与体验**

- CLI `plugins install|list|show|lock|trust|revoke`（含 `--roots` / `--scopes` / `--sha256` / `--yes`）。
- SDK 与桌面的安装、审批、升级切换、卸载保护与参数校验。
- 桌面插件管理页主题样式统一：`PluginManager.css` 复用全局浅色主题变量对齐标题、正文、ID/版本、哈希、发布者与帮助文字层级，未签名提示采用正文样式而非哈希样式（前端 `npm test`、`npm run build` 与 `git diff --check` 通过；未进行实机桌面端视觉验证）。
- MCP `list_plugins` / `describe_plugin` 暴露 Manifest 权限元数据。
- 样例插件：v1 的 `service-status`、`test-text-file`、`service-health`、`json-config`；v1.5 的 `host-api-demo`、`nginx-site`、`tls-check`、`feishu-webhook`、`cloudflare-dns`、`node-exporter`、`ufw`、`firewalld`。
- 用户侧插件文档对齐：在 `README.md`、`USER_GUIDE.md`、`plugin-sdk/README.md` 与 `examples/plugins/` 下 README 统一以描述性名称介绍 JavaScript 脚本插件（Goja）与 Go / Wasm 编译插件（WASI）并说明 `apiVersion` 协议字段，详情与验收见 [用户文档优化与同步需求](USER_DOCUMENTATION_REQUIREMENTS.md)。
- 外置插件从零开发与能力指南（[docs/guides/PLUGIN_AUTHORING_GUIDE.md](../guides/PLUGIN_AUTHORING_GUIDE.md)）：补充 JavaScript（Goja）读探针与 Go/Wasm（WASI）写资源两条自足最小教程，并按用途对照 `pkg/extension`、`executor/extension_*.go` 与 `plugin-sdk` 梳理全部 `host.*`/`std.*`/SDK 能力签名、权限/作用域、执行位置与预演边界。已在本地安全临时目录完成 CLI（`verify`/`install`/`list`/`show`/`lock`/`trust`/`validate --strict`/`inspect`）、Wasm 单元测试与 `wasip1` 编译以及 `extension.Goja` / `extension.Wasm` 沙箱执行验证（未在真实远端 SSH 主机上运行 `fleetkite run`）。

### 11.2 未完成 / 暂缓

待办及暂缓事项见 [TODO](../../TODO.md)。

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 在线插件分发（registry / 市场 / Git 来源 / 远程安装） | 暂缓 | 当前只接受本地目录与本地 ZIP；v1 规范已预留"后续可以接入 Git 或 registry" |
| 子进程插件运行时（需 CGO / 系统库 / 无法编译到 WASI） | 暂缓 | 需要时单独评审；当前 v1/v1.5 用 Goja，v2.0 用 WASI |
| `host.cmd.validate` 独立方法 | 不提供 | 以门控型权限存在，通过 `fs.write(validate: ...)` 生效 |
| 团队 Web 扩展（更多角色、自助管理、在线插件） | 暂缓 | 当前仅 `viewer` / `operator` 与项目级授权 |
