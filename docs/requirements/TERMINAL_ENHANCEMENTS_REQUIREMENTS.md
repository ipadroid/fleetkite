# FleetKite 终端增强需求文档（1–3 梯队）

本文档登记 SSH 终端工作区第一至第三梯队共 10 项常用运维增强需求的设计边界、数据结构、安全策略与验收标准，总入口见 [产品总需求](REQUIREMENTS.md)。

---

## 第一梯队：核心高频交互与可靠性

### 1. 交互宏 / 登录后脚本（Send-Expect + 快捷键 + 凭据引用）
- **目标**：解决连接堡垒机、跳板机、网络设备或登录后 `sudo`/`su` 提权场景下的多步账号密码输入问题。
- **核心能力**：
  - 支持在终端工具抽屉的「交互宏」分段创建/编辑/删除宏，配置名称、作用域（全局 / 分组 / 主机）、可选全局/终端快捷键（如 `Cmd/Ctrl+Shift+1` 或 `Alt+Shift+1`）及「连接后自动执行（`run_on_connect`）」开关。
  - 每个宏包含 1–20 个有序步骤（`TerminalMacroStep`）：
    - `expect`：预期提示词文本或正则表达式（留空表示按 `delay_ms` 延时直接发送）；
    - `action_type`：`send_text`（明文文本）或 `send_secret`（引用资产凭据库 `SSHCredential` ID）；
    - `append_enter`（是否自动追加 `\r`）、`delay_ms`（0–10000ms）、`timeout_sec`（1–60s）。
  - **状态机与安全边界**：
    - 后端 `terminalMacroRunner` 对输出流去除 ANSI 转义控制符后做静默提示行确认（120ms 输出静默），避免历史滚屏文本误触发导致密码明文打在命令行提示符上；
    - `send_secret` 的明文密码仅在后端通过 `resolveSecret` 解析并直接写入 PTY `stdin`，绝不下发前端或 WebSocket；
    - 执行期间如用户手动键盘输入、超时或点击「中止」立即终止宏，并实时向前端推送步骤进度事件；
    - 连接成功后触发 `run_on_connect` 时优先匹配主机级 -> 分组级 -> 全局宏；若命中包含 `send_secret` 的全局宏，不静默下发密码而提示确认。
  - 随加密数据库 `terminal_macros` 表持久化，并纳入加密工作区备份 `.fkbackup` 与恢复流程。

### 2. 选中即复制 / 右键菜单
- **目标**：贴合桌面端与运维日常操作习惯，支持零点击复制和就地右键菜单操作。
- **核心能力**：
  - 行为偏好支持开启/关闭「选中即复制（`copyOnSelect`）」及切换右键模式（「右键弹出菜单（`menu`）」 / 「右键直接粘贴（`paste`）」）。
  - 跨源 `iframe` 场景通过父窗口桥接 Wails 运行时 `ClipboardSetText` / `ClipboardGetText`（普通浏览器预览回退 `navigator.clipboard`），规避 WebKit iframe 剪贴板权限拦截。
  - 右键菜单支持：复制（无选区禁用）、粘贴（多行内容复用现有确认弹窗）、复制当前行、在终端中搜索选中文本、全选、清屏、导出会话日志。

### 3. SSH 心跳保活（KeepAlive）与断线自动重连
- **目标**：避免 NAT/防火墙空闲断连，并在网络闪断时自动恢复会话。
- **核心能力**：
  - 后端支持可配置的心跳保活间隔（`0` 关闭 / `15s` / `30s` / `60s`，支持运行期动态更新）：按间隔向 SSH 连接发送 `keepalive@openssh.com` 并带 6s 单次超时保护，连续失败 3 次即主动判定死链断开（同时保留成功包用于状态栏 RTT 统计）。
  - **首次网络不可达恢复（2026-11-28）**：资产列表和终端主机列表使用相同的资产 ID 与连接配置；首次连接的 TCP `EHOSTUNREACH` / `ENETUNREACH` 在同一标签内额外重试最多 2 次，间隔 350 ms / 1 s，重试重新走正常主机名解析和 SSH 连接。连接取消时立即停止等待；认证、主机密钥、代理、拒绝连接、DNS 永久失败与超时不自动重试；仍失败则保留最后一次原始错误。此行为独立于连接成功后的自动重连开关。
  - **首次连接临时路由不可达恢复（2026-11-28）**：资产列表与终端主机树共享后端拨号逻辑；首次 TCP 拨号遇到 `EHOSTUNREACH` / `ENETUNREACH` 时，在同一标签内分别等待 350ms、1s 后最多再试两次，每次重新调用原拨号器。取消/关闭立即停止等待；持续失败保留最后原始错误。认证、主机密钥、代理、DNS 不存在、端口拒绝、长超时与会话启动错误不自动重试。此机制独立于仅适用于曾连接成功会话的自动重连设置。
  - 前端提供「断线自动重连（`autoReconnect`）」与最大重试次数配置（1–10 次，默认 3 次）：仅在曾成功建立连接且非用户主动点击断开/关闭时触发指数退避重连，并在状态栏提示重连进度与「停止重连」按钮。

### 4. 终端会话日志记录与导出
- **目标**：满足线上变更排查、故障复盘与合规留档需求。
- **核心能力**：
  - **缓冲导出**：状态栏/右键一键导出当前终端滚动缓冲为 `.log` 文本（合并自动换行，弹出系统保存对话框）。
  - **实时落盘录制**：工具栏支持一键开启/停止会话实时录制，后端 `terminalSessionLogger` 去除 ANSI 转义控制符后按行写入 `<dataDir>/terminal-logs/<主机>-<时间>.log`（`0600` 权限，可选 `[YYYY-MM-DD HH:MM:SS]` 行首时间戳），会话结束自动刷新关闭。

### 5. 关键词实时高亮
- **目标**：在查看 `tail -f`、`journalctl`、`docker logs` 等长输出时一眼定位错误、警告与关键网络实体。
- **核心能力**：
  - 在外观抽屉新增「行为与高亮」标签，提供总开关与内置/自定义正则规则编辑（默认内置 `ERROR/FATAL/PANIC/Exception`、`WARN/WARNING`、`IPv4`、`HTTP 4xx/5xx`）。
  - 前端通过 `xterm.registerDecoration` 渲染高对比前景/背景高亮（纯 `#RRGGBB` 色彩），严格跳过备用屏幕（`alternate` 如 `vim`/`htop`/`less`），单行与总装饰数量设上限防止长日志卡顿，不篡改真实 PTY 字节流。

---

## 第二梯队：高效日常增强

### 6. SFTP 跟随终端当前目录（Follow CWD）与文本在线编辑
- **目标**：消除终端 `cd` 后在 SFTP 面板重复找目录以及修改配置文件需下载再上传的繁琐步骤。
- **核心能力**：
  - 终端监听 `OSC 7`（`file://host/path`）并辅以保守的 shell 提示符路径回退识别，记录每标签 `cwd`；SFTP 面板提供「跟随终端目录」开关与「同步当前目录」按钮（路径不存在时静默忽略不报错）。
  - **目录跟随修复（2026-11-28）**：SSH 检测到 Bash 时，以内存文件描述符提供启动脚本，加载常规登录配置后为当前会话追加 `PROMPT_COMMAND` 钩子；不写服务器配置文件，保留原字符串/数组钩子，对完整 `$PWD` 做 URI 字节编码后发送 OSC 7。其他 Shell 或不允许检测的服务器沿用原生 Shell 与已有 OSC 7/提示符回退；嵌套 `sudo -i` 或新 Shell 不保证继承钩子。
  - 每次 OSC 7 上报均带动前端同步，即使路径相同；手动浏览 SFTP 后在下一次终端提示符出现时恢复跟随。开启跟随或重新显示面板时立即尝试同步；目录读取串行执行，等待请求只保留最新目标，旧响应不覆盖新目标，失败不记成功，下次上报或手动同步可重试。关闭跟随或隐藏面板后自动请求不再更新目录。
  - 后端新增 `ReadTerminalTextFile` / `WriteTerminalTextFile`，限制单文件 `<= 1 MiB` 且前 8 KiB 非二进制 UTF-8 文本；前端支持双击文件或点击行内编辑按钮打开等宽文本编辑器，支持未保存提示、`Cmd/Ctrl+S` 保存与失败报错。

### 7. 标签页管理增强
- **目标**：提升多主机并行运维时的标签组织和防误操作能力。
- **核心能力**：
  - 支持标签页拖拽排序（保留活跃标签与分屏关联）；
  - 支持标签右键菜单与快捷操作：克隆当前会话、为当前主机设置/清除环境色标（红/琥珀/绿/蓝/紫，并按主机记忆）、关闭当前标签、关闭其他标签、关闭全部已断开标签。

### 7a. 终端标签内嵌套分屏与默认页

- 每个标签保存自己的窗格布局和活跃窗格。单击左侧主机打开新的独立标签。
- 左右分屏在当前活跃窗格右边创建独立会话，上下分屏在其下方创建。新窗格自动聚焦并高亮。连续分屏只拆分当前活跃窗格。
- 分屏窗格右上角提供最大化、还原和关闭。还原恢复窗格数量、排列和拖拽比例，保留会话及滚动内容。关闭窗格后相邻分支填满空位，关闭最后一个窗格时移除该标签。
- 顶部 `+` 显示终端默认页及「本机终端」入口，切回已有标签时恢复该标签的布局。

### 7b. 广播输入会话全选

- 广播输入弹窗在会话列表上方提供「全选」复选框，一次选择所有当前已连接的 SSH 会话，再次点击可全部取消。部分勾选时显示半选状态，至少选中两个已连接的 SSH 会话才可开启广播。

### 8. 统一快速启动器（`Cmd/Ctrl+K`）与临时快速连接
- **目标**：键盘流一键切换标签、打开资产、运行指令或宏，并支持临时连接未入库主机。
- **核心能力**：
  - `Cmd/Ctrl+K` 面板升级为统一快速启动器，同时检索「已打开标签（切换）」、「主机资产（新建会话）」、「快捷指令」与「交互宏」，并在识别 `user@host[:port]` 或顶部操作项提供「临时快速连接」入口。
  - **临时快速连接**：支持解析 `user@host:port`（含 IPv6），可选密码/私钥/凭据库认证及可选「保存到资产库」；未入库连接凭证仅保存在当次内存会话票据中；**保持严格主机密钥校验**，遇到未知主机指纹时先阻断并回显指纹，需用户显式确认信任后再允许重试连接。

### 9. 轻量服务器资源监控条
- **目标**：在不遮挡主终端的前提下按需掌握目标主机基础资源水位。
- **核心能力**：
  - 状态栏提供可折叠的监控条开关（默认关闭并记忆偏好）。
  - 展开且标签已连接时，后端在当前 SSH 连接上通过独立短生命周期 `ssh.Session` 每 5s 低频只读采样 Linux `/proc/stat`、`/proc/meminfo`、`/proc/loadavg`、`df -Pk /`、`/proc/net/dev`（单飞互斥锁 + 3s 超时），展示 CPU%、内存、负载、磁盘% 与网卡吞吐，非 Linux 主机平滑显示不支持标记。

---

## 第三梯队：协议扩展与链接便捷

### 10. 终端内 URL 点击打开与 ZMODEM（`rz`/`sz`）传输支持
- **目标**：支持日志链接一键浏览以及无直连 SFTP 跳板环境下的传统文件互传。
- **核心能力**：
  - **URL 链接点击**：注册 `xterm` 链接识别器高亮 `http(s)://...`，按住 `Cmd/Ctrl + 单击` 严格校验 `http`/`https` 协议后通过系统浏览器打开。
  - **ZMODEM（`rz`/`sz`）**：后端实现零第三方协议依赖的原生 Go ZMODEM 状态机（支持 ZHEX/ZBIN/ZBIN32、ZDLE 转义、CRC-16/CRC-32 校验与 `CAN×5` 取消恢复）：
    - 检测到 `ZRQINIT`（远端 `sz`）弹出本地目录选择器保存文件（文件名做 `Base` 净化防穿越、自动处理重名与大小限制）；
    - 检测到 `ZRINIT`（远端 `rz`）弹出本地文件选择器上传；
    - 传输过程隔离原始帧防 xterm 乱码，进度与取消统一接入既有 `TerminalTransfer` 列表与状态栏提示。

---

## 状态与验收记录

| 编号 | 需求 | 状态 | 验收依据 |
| --- | --- | --- | --- |
| 1 | 交互宏 / 登录后脚本 | 已完成 | `sdk/store` 加密 `terminal_macros` 表与 `.fkbackup` 往返测试通过；`wails-app/terminal_macros_test.go` 验证 120ms 静默触发、延时直发、用户输入中断与超时中止；OrbStack Ubuntu 24.04 (`fleetkite-test-noble`) 与 Rocky Linux 10 (`fleetkite-test-rocky`) 实机 SSH PTY 多步 `Username:`→`Password:` 自动输入验收通过；前端 `test-terminal.mjs` 验证快捷键标准化与冲突检测 |
| 2 | 选中即复制 / 右键菜单 | 已完成 | `terminal.ts` 实现选中即复制、右键菜单（复制/粘贴/复制当前行/搜索选中词/全选/清屏/导出日志）与右键直接粘贴双模式，跨源 iframe 经 `TerminalWorkspace.tsx` 桥接 Wails `ClipboardSetText`/`ClipboardGetText`；前端 `npm test && npm run build` 通过 |
| 3 | SSH 心跳保活与断线自动重连 | 已完成 | `terminal_session.go` 实现可配置 `KeepAliveSec` 动态更新、6s 单次探测超时与连续 3 次失败死链断开并上报 RTT；`TerminalWorkspace.tsx` 实现指数退避自动重连（上限 1–10 次、仅曾连通过且非主动断开触发）与状态栏「停止重连」控制；`wails-app` `go test -race` 通过 |
| 3a | 首次连接临时路由不可达恢复（2026-11-28） | 已完成 | `TestTerminalInitialDialRetry` 覆盖首次成功、一次/两次路由失败后恢复及重试耗尽保留原始错误；不重试测试覆盖认证/主机密钥错误、端口拒绝、超时、DNS 不存在及非拨号错误；取消测试验证等待立即中止。`TestTerminalSocketRecoversInitialUnreachable` 注入首次 `EHOSTUNREACH`，通过真实本地 SSH 服务与 WebSocket 验证原标签第二次拨号即可到达 ready；桌面全量 `go test -race -count=1 ./...`、Node 22 + Go 1.26.0 `wails build` 及严格签名校验通过。截图报错发生于 TCP 拨号阶段，两入口共用资产配置，报错地址当前 TCP 可达；未能重现宿主机冷启动时的外部网络故障，未断言其具体系统原因 |
| 4 | 终端会话日志记录与导出 | 已完成 | `wails-app/terminal_logs.go` 与 `terminal_logs_test.go` 验证 ANSI 转义清洗、时间戳格式、`0600` 权限落盘与缓冲导出；前端状态栏与右键菜单集成录制开关与缓冲导出 |
| 5 | 关键词实时高亮 | 已完成 | `terminal-highlight.ts`、`terminal.ts` 与 `TerminalAppearanceDialog.tsx` 实现「行为与高亮」配置、内置+自定义正则 `#RRGGBB` 装饰渲染与宽字符（CJK）列宽对齐并跳过 `alternate` 备用屏幕；`test-terminal.mjs` 断言中文偏移与规则过滤通过 |
| 6 | SFTP 跟随当前目录与在线文本编辑 | 已完成 | `terminal.ts` 实现 OSC 7 监听与提示符路径回退；`TerminalFiles.tsx` 与 `TerminalFileEditor.tsx` 集成跟随开关、手动同步与 `Cmd/Ctrl+S` 在线等宽编辑（无 `window.confirm`）；`terminal_files.go` 限制 `<= 1 MiB` 非二进制 UTF-8 原子保存；OrbStack Ubuntu 24.04 与 Rocky Linux 10 实机 SFTP 验证文本覆写、`0640` 权限保留及 ELF 二进制拦截通过 |
| 6a | SFTP 目录跟随修复（2026-11-28） | 已完成 | `TestTerminalBashCwdHook` 验证 URI 编码、退出状态和字符串/数组提示符钩子保留；`TestOrbStackTerminalCwd` 在 Ubuntu 24.04 / Rocky 10 的真实 SSH PTY 中使用 basename 提示符验证 `/ → /etc → /var → 家目录`、空格/百分号/井号/中文路径、相同目录重复上报、SFTP 目录可读及两次重建 Shell；`TestOrbStackTerminalEnhancements` 回归 SFTP 文本编辑、交互宏与资源监控。前端 `npm test` 验证串行、最新请求、失败后重试与取消，`npm run build`、桌面 `go test -race -count=1 ./...`、Node 22 + Go 1.26.0 `wails build` 及严格签名校验通过。验收为自动化链路验证，未在阿里云主机或桌面界面点验；新钩子需重新连接 SSH 后生效 |
| 7 | 标签页管理增强 | 已完成 | `App.tsx` 与 `TerminalWorkspace.tsx` 实现标签拖拽重排、双击克隆、右键菜单（克隆、5 色主机级环境色标持久化、关闭当前/其他/已断开标签）；`test-terminal.mjs` 覆盖不可变重排逻辑 |
| 7a | 终端标签内嵌套分屏与默认页 | 已完成 | Node 26 下 `npm test` 覆盖嵌套位置、焦点、比例恢复、跨标签隔离与关闭；模拟桌面桥接的界面测试验证左侧主机开标签、左右和上下连续分屏、最大化还原保留原 iframe、关闭窗格、顶部 `+` 和本机终端入口；Go 竞态测试与临时 SSH 票据隔离测试通过；Node 26 + Go 1.26.0 打包及严格签名校验通过 |
| 7b | 广播输入会话全选 | 已完成 | 模拟桌面桥接的界面测试验证全选、全取消、半选、排除本机会话和未连接会话、断开后重新校验最少两项；Node 26 下 `npm test`、Wails 桌面打包和严格签名校验通过 |
| 8 | 统一快速启动器与临时快速连接 | 已完成 | `TerminalQuickLauncher.tsx` 升级 `Cmd/Ctrl+K` 聚合检索标签、主机、快捷指令、宏与 `user@host[:port]` 快速连接；`terminal_quick_connect.go` 与 `TerminalQuickConnectModal.tsx` 实现免入库内存票据（撤销清密、支持重连与 SFTP）、严格主机密钥校验与指纹确认重试及可选入库；`terminal_tier2_test.go` 与 `test-terminal.mjs` 验证通过 |
| 9 | 轻量服务器资源监控条 | 已完成 | `terminal_metrics.go` 与 `TerminalMonitorBar.tsx` 实现状态栏折叠开关与独立短 `ssh.Session` 5s 低频采样（单飞互斥 + 3s 超时，非 Linux 平滑降级）；`terminal_tier2_test.go` 覆盖差值计算与非 Linux 降级；OrbStack Ubuntu 24.04 与 Rocky Linux 10 实机双次采样验收通过 |
| 10 | 终端内 URL 点击与 ZMODEM（`rz`/`sz`） | 已完成 | `terminal.ts` 与 `TerminalWorkspace.tsx` 实现宽字符对齐 `http`/`https` 链接识别、`Cmd/Ctrl+单击` 严格协议校验打开与悬浮提示；`terminal_zmodem.go` 与 `terminal_zmodem_test.go` 实现原生 Go ZMODEM 状态机（ZHEX/ZBIN/ZBIN32、ZDLE、CRC-16/32、路径净化、原生弹窗、进度接入 `TerminalTransfer`、`ZFIN`/`OO` 干净收尾与 `CAN` 取消恢复），`-race` 测试全部通过 |
