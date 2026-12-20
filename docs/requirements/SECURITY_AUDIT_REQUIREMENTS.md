# FleetKite 一键安全体检与可控加固需求

> 入口文档：[产品总需求](REQUIREMENTS.md) · 联动文档：[定时任务中心与结果通知需求](SCHEDULED_TASKS_REQUIREMENTS.md) · 任务跟踪：[TODO](../../TODO.md)
> 原有基线规则和传统巡检剧本已交付。开发版已完成[安全体检设计](SECURITY_AUDIT_PLAYBOOK_DESIGN.md)的 SA01 至 SA05。只读方案可按快速八项、标准十六项或生产二十四项（新增八项默认关闭）创建，支持单机试跑和本地发布。手动或定时体检可选择固定版本。历史对比、迁移预览和回退见[第 8 节](SECURITY_AUDIT_PLAYBOOK_DESIGN.md#8-评分对比与实施顺序)。

## 1. 背景与目标

中小团队、个人开发者与 VPS 运维者普遍担心服务器安全（SSH 密码爆破、数据库/Docker 端口公网裸奔、防火墙未启、异常计划任务、磁盘耗尽等），但面临三重障碍：

1. 专业安全中心（Wazuh、OpenSCAP、商业 Agent）部署重、占用小鸡内存、报告晦涩难懂；
2. 看不懂复杂英文日志，不知道当前哪些配置真正高危、该如何排优先级；
3. 想手动加固 SSH 或防火墙时，最怕改错配置把自己锁在服务器门外。

本需求利用 FleetKite **无 Agent、本地 SSH 资产与凭据复用、Diff 预检、以及已落地的定时任务与 IM 通知体系**，提供开箱即用的 **「一键安全体检」**：

- **零侵入只读扫描**：一键对最多 32 台 Linux 主机执行 8 大核心安全与健康基线检查，输出 0–100 健康评分与红/黄/蓝/绿人话风险单；
- **防锁死可控加固**：针对高频风险项（SSH 加固、基础防火墙、Fail2ban），支持一键生成自带安全前置校验的 FleetKite 标准加固剧本并跳转至「剧本工作台」，用户通过「差异预检（`--check --diff`）」确认变更后再执行，绝不静默修改线上配置；
- **无缝接入定时任务与告警推送**：基于定时任务中心预留的 `target_type = "security_audit"`，支持按 Cron 定期自动体检，并在发现高危/中危风险或主机不可达时通过原生桌面弹窗及飞书/钉钉/企业微信/Telegram/Slack/Discord/自定义 Webhook 推送脱敏风险摘要。

---

## 2. 范围与边界

### 2.1 范围内

1. **8 项只读 Linux 安全与健康基线检查（`sdk/securityaudit`）**：
   - 仅使用可移植 POSIX / 标准 Linux 只读命令，不提权写文件、不安装软件、绝不读取 SSH 私钥或 `/etc/shadow` 密码哈希；
   - 覆盖 8 个维度：
     1. `ssh_config`：SSH 静态配置文本（`PermitRootLogin`、`PasswordAuthentication`、`PermitEmptyPasswords`、端口、公钥条数），不据此断言特定登录上下文中的实际生效配置；
     2. `ssh_bruteforce`：标注 SSH 失败登录统计来源。区分 journalctl 近 24 小时查询与日志文件末尾最多 5000 行抽样，读取失败不记为零；
     3. `exposed_ports`：全网卡监听（`0.0.0.0` / `::` / `*`）TCP/UDP 端口及高危服务识别，公网可达性需另行确认（Docker `2375`、Redis `6379`、MySQL `3306`、PostgreSQL `5432`、MongoDB `27017`、ES `9200`/`9300`、Memcached `11211`、Telnet `23`、FTP `21`、RDP `3389`）；
     4. `firewall_fail2ban`：防火墙（`ufw` / `firewalld` / `nft` / `iptables`）与 `fail2ban` 激活状态；
     5. `privileged_accounts`：非 `root` 的 `UID 0` 账号与无密码 `sudo` 风险排查；
     6. `persistence_check`：计划任务可疑下载执行模式（如 `curl|sh`、`wget|bash`、`/tmp/`、`base64 -d`）及高 CPU 占用进程快照；
     7. `system_health`：持久磁盘分区使用率、内存占用率与系统负载（对比 CPU 核数）；
     8. `pending_updates`：只读解析本地更新缓存，分别判定安全和常规更新。缓存不可读或安全更新查询失败时标记未完成，不主动刷新缓存。
   - 统一风险级别：`high`（高危）、`medium`（中危）、`low`（低危）、`info`（提示/权限受限）、`pass`（安全）。
   - 每项独立记录已判定（`checked`）、未完成（`incomplete`）或已禁用（`disabled`）。未完成时保留已确认的风险，不能计为通过。
   - 主机至少有一项适用且已完成全部应检项才评分。显示每台主机的完成数和应检数，平均分只计入已评分主机并注明台数。无分时显示 `—`，保留真实 0 分与历史报告原评分。
   - 健康评分：单机满分 100（每项 `high` 扣 20、`medium` 扣 10、`low` 扣 3，最低 0），聚合报告含平均分、各风险级别总数、已扫描主机数与不可达主机数。
   - 权限不足导致某项无法读取（如非 root 读取 `/var/log/auth.log`）时，说明未完成原因，缺少独立风险证据时显示 `info`。
2. **报告持久化、导出与备份覆盖（`sdk/store`）**：
   - 新增 `security_audit_reports` 表保存每次体检报告元数据与脱敏结构化 JSON，自动随 `.fkbackup` 工作区加密备份迁移。
   - 支持导出自包含的离线 HTML 安全体检报告。
3. **防锁死可控加固剧本生成（`sdk/securityaudit` + `wails-app`）**：
   - 内置 3 套经过规范校验的加固剧本模板：
     - `harden_ssh`：先校验当前登录账号 `~/.ssh/authorized_keys` 非空（无公钥直接 `fail` 中止以防锁死），再通过 `lineinfile`（带 `backup: true`）关闭空密码、禁止 root 密码登录、关闭密码登录，最后运行 `sshd -t` 校验配置语法无误再重载 SSHD；
     - `enable_firewall`：按 `fleetkite_os_family` 适配 `ufw`（Debian/Ubuntu）或 `firewalld`（Rocky/RHEL），强制先放行当前 SSH 端口再启用防火墙防断连；
     - `install_fail2ban`：按发行版安装 `fail2ban`，写入最小化 `/etc/fail2ban/jail.d/fleetkite-sshd.local` 并启动服务。
   - 用户在体检报告中点击「生成加固剧本」时，在「剧本工作台」创建一个新的剧本项目（绑定目标主机列表，不会自动执行），并跳转至该项目页提示用户先点「差异预检」再决定执行。
4. **无缝接入「定时任务中心」与「结果通知」（`sdk/store` + `wails-app` + `frontend`）**：
   - 开放 `scheduled_tasks.target_type = "security_audit"`，`target_ref` 以结构化 JSON 保存扫描目标（`{"scope":"all"}`、`{"scope":"groups","group_ids":[...]}` 或 `{"scope":"hosts","host_ids":[...]}`）。
   - 定时安全体检执行完毕后写入 `security_audit_reports`，回写 `scheduled_tasks` 最近状态与报告 ID，并按通知策略触发原生桌面通知与加密 IM Webhook：
     - `on_failure`：扫描失败、存在不可达主机或发现**高危（`high > 0`）**风险时推送；
     - `on_change_or_failure`：上述情况或发现**中危及以上（`high + medium > 0`）**风险时推送；
     - `always`：每次体检结束均推送健康分与风险汇总；
     - `none`：不通知。
   - 推送摘要仅包含任务名、平均分或无分标记、参与评分台数、高/中/低危项计数、不可达主机数及最突出的高/中危项标题（严格脱敏）。
5. **桌面端 UI 交互（`wails-app/frontend`）**：
   - 左侧导航新增 **「安全体检」**（位于「终端」下方、「剧本工作台」上方），资产管理主机列表勾选主机后也提供「安全体检」快捷入口。
   - 体检前复用既有 `CheckReadOnlyInspectionHostKeys` / `TrustReadOnlyInspectionHostKeys` 首次主机密钥指纹核对弹窗，遵循 `strict_host_key_check: true`。
   - 体检页面展示：目标选择器（全部主机 / 按分组 / 指定主机）、一键体检、「设为定时体检」快捷入口、健康分与红黄蓝绿风险统计卡、逐主机风险明细（按高→中→低→信息→安全排序，含风险说明、脱敏证据、修复建议、「生成防锁死加固剧本」按钮与「打开 SSH 终端排查」按钮）、历史报告列表（支持删除应用内确认弹窗与导出 HTML 报告）。
   - 定时任务编辑弹窗支持在「剧本项目」与「一键安全体检」两种目标类型间切换；列表点击 `security_audit` 任务的上次执行结果可直接跳转「安全体检」页打开对应报告。
   - 全部可见文案接入 `zh` / `en` i18n，禁止使用 `window.confirm` / `window.alert` / `window.prompt`。

### 2.1.1 增强能力：自定义巡检剧本（方案 A）与基线规则配置（方案 B）

1. **方案 B — 可持久化基线规则配置（零代码防误报）**：
   - 新增工作区级基线规则配置 `security_audit_policy`（SQLite 单行持久化，随 `.fkbackup` 加密备份迁移，支持一键恢复默认）：
     - **检查项开关**：可单独启用或跳过 8 项内置检查中的任意项（内置采集脚本排除禁用项，报告标记为 `disabled`，不计入应检数；全部禁用时在连接前提示至少启用一项）；
     - **全网卡监听端口白名单**：支持配置逗号分隔端口号列表（如 `3306,6379`），白名单端口不再触发高/中危告警；
     - **可调告警阈值**：SSH 失败登录高危/中危阈值（默认 `200`/`20`）、磁盘高危/中危使用率 %（默认 `90`/`80`）、内存高危/中危使用率 %（默认 `95`/`85`）、高 CPU 进程阈值 %（默认 `85`）、全网暴露端口过多中危阈值（默认 `8`）。
   - 手动安全体检与定时安全体检统一应用当前生效基线规则。
2. **方案 A — 透明查看采集脚本、一键另存为标准巡检剧本及自定义剧本生成安全报告**：
   - **查看只读采集脚本**：安全体检页提供「查看采集脚本」弹窗，完整展示当前内置 8 项检查所执行的只读脚本并支持一键复制；
   - **一键「另存为巡检剧本」**：根据当前所选主机与生效基线规则，生成一份结构清晰、带中文注释、经 `workflow.ValidateInline` 校验通过的标准 FleetKite YAML 多任务剧本（按启用项拆分为独立只读 `shell` 任务，保留 `===FK_AUDIT:<section>===` 分段标记，并在注释中给出 `===FK_AUDIT_CUSTOM:<severity>|<title>===` 自定义检查项写法示例），写入「剧本工作台」并跳转；
   - **双报告通路（剧本工作台报告 + 安全体检报告）**：
     - 在「剧本工作台」直接运行该剧本时，可在「执行审计」查看逐主机任务日志与执行审计 HTML 报告；
     - 在「安全体检」页与「定时任务」(`target_type = "security_audit"`) 中均支持选择 **「执行方式：内置基线 / 自定义巡检剧本（选定项目 ID）」**；选择自定义剧本运行时，通过 `ExecutionRunner` 执行该剧本并汇总每台主机的任务输出与状态：
       - 若输出包含 `===FK_AUDIT:<section>===` 或 `===FK_AUDIT_CUSTOM:<high|medium|low|info|pass>|<标题>===`（支持 `SUMMARY:`、`RECOMMENDATION:` 行），由解析器按当前基线规则生成完整 0–100 评分与红/黄/蓝/绿安全体检报告；
       - 若输出不含上述标记（普通自定义剧本），平滑降级按各任务成功/失败状态生成对应 `pass` / `high` 检查项，保证任何自定义剧本均能产出完整的安全体检报告、离线 HTML 导出与定时高/中危 IM 告警！

### 2.2 范围外（本期不做）

- 不在受控端安装任何常驻安全 Agent 或内核监控模块（eBPF/auditd）。
- 不提供自动静默执行加固修改（所有加固必须经用户审阅生成的剧本并自主运行）。
- 不做 Windows / macOS 受控端安全体检（受控端限定为 Linux）。

---

## 3. 验收标准

1. **后端单元与竞态测试**：
   - `sdk/` `go test -race -count=1 ./...` 通过，覆盖：全部 8 项采集解析器的高/中/低/信息/安全/畸形输出与边界用例、评分计算、3 套加固剧本模板可被 `config` 与 `workflow.ValidateInline` 严格校验通过、`security_audit_reports` 存储与 `.fkbackup` 备份往返、`scheduled_tasks` 对 `target_type = "security_audit"` 的校验与目标解析。
   - `wails-app/` `go test -race -count=1 ./...` 通过，覆盖：基于本地 SSH 测试桩的端到端安全体检扫描与报告生成、部分主机不可达容错、定时安全体检触发与 `on_failure`/`on_change_or_failure`/`always` 通知策略（含高危/中危触发 Webhook 断言）、加固剧本生成入库、HTML 报告导出。
2. **真机集成验证（OrbStack）**：
   - 在授权的 OrbStack 测试虚拟机（`fleetkite-test-noble` Ubuntu 24.04 与 `fleetkite-test-rocky` Rocky Linux 10）上实机验证只读 8 项安全体检采集与解析准确无误、零远端写入。
3. **前端测试与打包**：
   - Node 22 下 `wails-app/frontend` `npm test`（含安全体检辅助逻辑测试与全量 `zh`/`en` i18n 键对等校验）与 `npm run build` 全部通过。
   - 合入主分支后使用 Node 22 + `GOTOOLCHAIN=go1.26.0 wails build` 构建并完成 `codesign --verify --deep --strict wails-app/build/bin/FleetKite.app`。

---

## 4. 状态与验收依据

| 模块 | 状态 | 验收依据 |
| --- | --- | --- |
| Linux 8 项安全体检引擎、评分、加固剧本生成器与报告存储（`sdk`） | 已完成 | `sdk/securityaudit`（`script.go`、`parser.go`、`remediation.go`、`html.go`）、`sdk/security_audit.go` 与 `sdk/store/security_audit.go`、`sdk/store/scheduled_tasks.go` 实现硬编码只读 8 项采集脚本与解析评分、3 套防锁死可控加固剧本（`harden_ssh` 含 `ignore_errors: true` 公钥存在探测 + 中文 `assert` 防锁死门禁 + `sshd -t`、`enable_firewall` 先放行 SSH 端口、`install_fail2ban`；全部经 `workflow.ValidateInline` 校验零错）、`html/template` 离线 HTML 报告、`security_audit_reports` 存储及 `.fkbackup` 备份往返；`cd sdk && GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./...` 5 个包全量通过 |
| 桌面体检运行、定时体检调度与风险告警通知（`wails-app`） | 已完成 | `wails-app/security_audit.go`、`wails-app/scheduled_tasks.go`、`wails-app/notifications.go`、`wails-app/project_automation.go` 实现手动/按范围安全体检、防锁死加固剧本入库（绝不自动执行）、HTML 报告导出及 `target_type = "security_audit"` 定时调度与高/中危通知推送；`cd wails-app && GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./...` 全量通过；OrbStack 真机只读体检验证 `TestOrbStackSecurityAuditReadOnly` 在 `fleetkite-test-noble`（Ubuntu 24.04.5 LTS，score=64）与 `fleetkite-test-rocky`（Rocky Linux 10.3，score=60）双机实测通过 |
| 前端安全体检工作台、加固联动与定时任务目标扩展（`wails-app/frontend`） | 已完成 | `Sidebar.tsx`、`App.tsx`、`Inventory.tsx`、`SecurityAudit.tsx`、`SecurityAudit.css`、`security-audit-utils.ts`、`ScheduledTaskModal.tsx`、`ScheduledTasks.tsx` 与 `i18n/index.tsx` 实现独立导航、资产快捷入口、首次 SSH 指纹核验、实时进度、评分/风险筛选/脱敏证据、加固剧本跳转、定时任务 `security_audit` 切换与 `risk` 徽章跳转、应用内确认弹窗（零 `window.confirm`）；Node v22.14.0 下 `npm test`（11 套件含 `test-security-audit.mjs` 与 1546 对 `zh`/`en` 校验）、`npm run build`、`GOTOOLCHAIN=go1.26.0 wails build` 与 `codesign --verify --deep --strict wails-app/build/bin/FleetKite.app` 全部通过（打包桌面端实机点击视觉未在本轮运行） |
| 基线规则配置（方案 B）与自定义巡检剧本报告闭环（方案 A） | 已完成 | `sdk/securityaudit/policy.go`、`audit_playbook.go`、`parser.go`、`sdk/security_audit.go`、`sdk/store/security_audit.go`、`wails-app/security_audit.go`、`wails-app/scheduled_tasks.go`、`AuditPolicyModal.tsx`、`AuditScriptModal.tsx`、`SecurityAudit.tsx` 与 `ScheduledTaskModal.tsx` 实现工作区级基线规则（8 项开关、公网端口白名单、6 项告警阈值与 `.fkbackup` 备份覆盖）、只读脚本查看/复制、一键另存为标准巡检剧本（经 `workflow.ValidateInline` 校验零错）、`===FK_AUDIT_CUSTOM:...===` 自定义检查项协议与普通剧本任务兜底映射，以及在「安全体检」与「定时任务」中直接运行自定义巡检剧本生成 0–100 评分报告与 IM 告警；`sdk` 与 `wails-app` 全量 `go test -race -count=1 ./...`、Node v22.14.0 前端 `npm test`（11 套件含 1591 对 i18n 校验）与 `npm run build`、`GOTOOLCHAIN=go1.26.0 wails build` 与 `codesign --verify --deep --strict` 全部通过 |
