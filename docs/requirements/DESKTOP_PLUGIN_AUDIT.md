# 桌面图形化编排与插件契约审查

## 项目变更保护与离线预检

- 任务与任务块表单允许直接编辑或清除顶层 `when`，与插件参数分开保存，保留布尔值与嵌套列表。离线保存和体检共用 CEL 语法检查，覆盖 `when`、`failed_when`、`changed_when`、`until`。错误定位至任务、字段和表达式内行列，不回显表达式，不执行条件或预判变量存在性。
- 体检报告复用桌面主题，按严重程度汇总，长路径和多条问题允许换行与滚动。

- 已保存项目的体检和升级前的兼容性检查共用静态任务扫描。体检检查本地清单与目标、内置参数、插件精确摘要和授权，区分阻断、提示和待运行时确认。只检查项目内可定位的文件，不执行脚本、不登录主机。动态引用不计为已验证。
- 升级检查只比对目标插件的参数与新增权限，不改变锁文件和授权。单项目及批量切换都要展示影响，遇到已知不兼容时保留原锁。确认后重新检查项目，并按原 SHA-256 比较版本锁。
- 主剧本、独立任务与角色文件使用打开时的内容作基线。保存冲突不得覆盖新内容或新增插件锁。多文件角色在写入首个文件前检查整批基线，包括缺失与空文件的区别。此保护不承诺跨进程事务或崩溃恢复。

## 确认框和跨文件草稿复测

剩余 8 处浏览器确认调用已迁移到应用内弹窗。前端测试扫描全部 TypeScript 和 TSX 文件中的直接调用。主剧本与独立文件仅把仍被引用的版本选择计入待保存状态，取消跨项目跳转不会提前设置目标。

- macOS 独立工作区中，主机组确认框显示测试组名，默认聚焦取消。插件管理页按 Esc 保留 0.1.0，确认切换到 0.2.0 后卸载按钮禁用。审批样例插件的只读权限后撤销，重启时 SDK 回读锁定 0.2.0，两个版本均未授权。
- 窗口自动化中断后，使用临时 React 组件测试连接同一测试工作区的 Go SDK。解除关联、卸载 0.2.0 和删除未绑定的测试 SSH 凭证在取消时均无写入，确认后各提交一次。重新读取项目后只剩 0.1.0，项目锁无关联，主剧本与任务文件内容不变。
- 临时组件测试另覆盖终端预设的取消、焦点恢复和删除，终端跳转同一项目或其他项目、取消跳转定时任务、跨文件放弃草稿，以及锁冲突后保留版本并重新保存。这些路径未全部在原生窗口逐项点击。未连接主机或执行插件任务。

## macOS 窗口复测

在独立工作区用打包后的应用复测 DA-03 和 DA-13，发现首次选择非推荐版本会退回默认值。原生 WebView 未显示 `TaskDrawer.tsx` 调用的 `window.confirm`，版本切换和已有参数的示例填入均依赖它。两处均已改用应用内 `ConfirmDialog`，并将任务抽屉加入禁止浏览器确认框的回归检查。

- 在主剧本里输入 HTTP 超时 601 秒，保存任务被拒绝。改为 18 秒并将状态码改为 `[200, 201, 204]` 后保存，重启应用回读一致。
- 在独立任务文件中用两个未授权的 `fleetkite/service-status` 版本测试。取消切换保留 0.2.0 和输入中的服务名，确认切换后重新打开草稿显示待锁定 0.1.0。取消填入示例保留草稿，确认后服务名更新为 `systemd-journald.service`。
- 保存文件并关闭测试实例后，SDK 重新读取的插件目录、项目锁和 CLI 对示例插件的校验结果均指向同一份 0.1.0 包，完整 SHA-256 一致。两个版本均未获得授权。测试未执行剧本或连接主机。

## 首轮修复与离线验收记录

2026-12-20，代码验证至 `46e3772`。DA-01 至 DA-14 已完成代码修复与离线验证。后文保留修复前的复现输入和基线行号，供回归排查。

| 编号 | 修复结果与验证 |
| --- | --- |
| DA-01、02 | 扁平剧本保留角色和处理器。修改任务名、迁移到显式 Play 前后，SDK 均得到两个任务、一个处理器和角色变量。对前导零、超出安全范围的整数等无法可靠往返的输入，阻止可视化覆盖，保留 YAML 源码编辑。验证了 `0123` 仍由 SDK 解析为 83，`9007199254740993` 保持原值。 |
| DA-03、13 | 独立任务文件按草稿所选版本回显。保存时校验精确摘要并同步项目锁，写入失败回滚新增锁定，冲突不覆盖已有文件。保存不会自动批准插件。 |
| DA-04、07、09、10 | 保留布尔模板、字符串与复合值，补齐条件必填及字段。桌面解析器输出经 CLI 严格校验，27 个内置示例、停止容器、单独重载 systemd 和 HTTP 多状态码通过，7 个非法样例均被拒绝。 |
| DA-05、12 | 摘要对嵌套敏感字段脱敏，复杂敏感类型保留 YAML 编辑。以所选版本的数组内对象敏感字段验证，静态渲染结果不含测试明文。 |
| DA-06、08、14 | 保存前复用 Go 草稿校验及注册表本机能力。覆盖嵌套任务、显式连接覆盖和提权冲突。任务列表区分显式关闭与省略，补充重试、异步等控制标记。 |
| DA-11 | 外置插件含模板的草稿检查可判定的嵌套、模式及复合约束，未知值延后，执行时仍做完整 Schema 校验。 |

复测时可在 `wails-app/frontend` 设置 `FLEETKITE_TEST_CLI` 为本地 CLI 的绝对路径并运行 `npm test`。本次通过 TypeScript 检查、桌面和 SDK 的 Go 测试、配置与插件包竞态测试、官网静态构建及 macOS Intel 应用签名校验。未执行桌面窗口点击流程、真实主机操作、长稳或故障注入测试。

## 原始审查基线

2026-12-20，基线 `51c91b7`。优先级按实际后果评定，P0 表示建议阻止相关的可视化覆盖保存，直到能保证执行语义不变。

**结论**　27 个内置插件名称全部匹配。逐个将 CLI 的 27 份默认示例参数填入桌面解析器，再交给 CLI 严格静态校验，全部通过。边界值、合法的替代写法、任务文件版本锁和 YAML 往返仍有偏差。不能从示例通过推断真实项目编辑安全，也不能将全部偏差归因于最近一次重构。

本页位置相对仓库根目录。表格中 `Project/` 指 `wails-app/frontend/src/components/Project/`，`pages/` 指 `wails-app/frontend/src/pages/`。证据分为临时项目中调用 SDK 准备执行、直接调用桌面解析函数与 CLI、源码路径复核三类。没有操控桌面窗口或派发真实主机命令。

## P0　只改任务名称也会改变执行计划

### DA-01　扁平剧本迁移时漏执行角色

[playbookParser.ts:80](../../wails-app/frontend/src/components/Project/playbookParser.ts#L80) 对无 `plays` 的剧本返回空角色列表。[同文件:205–220](../../wails-app/frontend/src/components/Project/playbookParser.ts#L205) 写回时只将部分键迁到新建的 Play。`roles` 仍在根节点。[config/role_loader.go:59–80](../../config/role_loader.go#L59) 会加载根角色，但只有没有显式 Play 时才将根任务放进默认 Play。

复现时，在临时项目的 `roles/common/tasks/main.yml` 放入 `- {name: role_step, type: debug}`，加载下文，修改任务名并保存。SDK 的 `prepareExecution` 在修改前得到两项任务，首项为 `[common] role_step`。修改后只剩改名后的任务。两次均通过。全局 handler 数量均为 1，仍参与合并与校验。

```yaml
servers: [{ip: 192.0.2.1, port: 0123}]
roles: [common]
handlers: [{name: handler, type: debug}]
tasks: [{name: one, type: set_fact, args: {id: 9007199254740993}}]
```

**修复与验收**　普通编辑保留原文档层级。确需转为显式 Play 时，按有效任务顺序迁移根角色和任务，防止角色重复加载。分别覆盖只有角色、角色加普通任务、已有多 Play 和全局 handler。对比保存前后 SDK 的任务序列、角色变量及 handler，允许的差异仅为用户修改的字段。

### DA-02　端口、整数和显式类型被全量重写

[playbookParser.ts:26–28、59](../../wails-app/frontend/src/components/Project/playbookParser.ts#L26) 先经 js-yaml 解码，再经 JSON 克隆和[整篇序列化:201–242](../../wails-app/frontend/src/components/Project/playbookParser.ts#L201)。[sdk/runner.go:346–352、460–464](../../sdk/runner.go#L346) 使用 Go YAML 解析项目，整数规则和 JavaScript 不同。

沿用 DA-01 的项目，修改前 SDK 读到端口 **83** 和 ID **9007199254740993**，修改后为 **123** 和 **9007199254740992**。另测 `port: 22.0` 由后端拒绝变为可通过的整数 `22`。在 `gather_facts: "false"` 的项目中，[解析:79](../../wails-app/frontend/src/components/Project/playbookParser.ts#L79) 和写回第 217–219 行把原本不合法的字符串变为布尔 `true`。

**修复与验收**　优先让 Go 端以 YAML 节点为单位修改指定路径，保留其余节点的标量类型和原值。短期对无法无损转换的文档禁止自动覆盖，保留 YAML 编辑入口。覆盖主剧本、独立任务文件和角色，比较未编辑字段的实际 Go 类型、端口和整数值。无效值应交给用户纠正。

## P1　执行、版本与参数保护

| 编号与位置 | 复现和影响 | 修复与验收 |
|---|---|---|
| DA-03 独立任务文件丢失首次锁定。Project/TaskDrawer.tsx:154–177、221–235，Project/ProjectTaskFileEditor.tsx:113–120、320–329，Project/useProjectTaskFiles.ts:156–162，sdk/project_tasks.go:376–392 | 选择已安装但未锁定的外置插件，抽屉校验所选摘要后返回任务和版本，文件编辑器只接收任务。临时 SDK 项目用 `fleetkite/service-status` 复现，草稿校验通过，文件保存后解析器报 `has no pin in plugins.lock.json`。主剧本同摘要对照成功。动态包含到达该插件时会失败，见 executor/extension_task.go:21–25、pkg/extension/resolver.go:43–46。 | 文件草稿保留所选摘要、回显并过滤已删除引用。复用 sdk/plugin_management.go:221–253 的锁与保存事务。未能实现原子保存前，独立任务文件只允许选择已锁定版本。验收首次使用、重开、取消、摘要冲突及写文件失败回滚。 |
| DA-04 布尔模板及文本语义被改写。Project/TaskDrawer.tsx:323–346，Project/playbookParser.ts:276–298，plugins/arguments.go:19–23，config/args.go:109–119 | 已导入的 `service.enabled: "{{ flag }}"` 或 `"yes"` 未触碰时保留，字段进入 draft 后解析器仅将字符串 `true` 视为真，其余值变成 false。下拉切换后原值选项也会消失。另测 `debug.msg` 只含空格时被删除，无 var 时触发输出全部脱敏变量，见 plugins/debug.go:94–119。 | 将继承、真、假、原始表达式作为不同状态。字符串保留有效空白，清除字段需显式操作。验证改名、修改再还原、空白消息和无参数 debug 原有行为。 |
| DA-05 任务摘要暴露嵌套敏感值。Project/pluginSchema.ts:256–262，pages/Projects.tsx:1397–1400、1476–1478，Project/ProjectTaskFileEditor.tsx:189–190、232–234 | 摘要仅检查顶层键，直接序列化子对象。用模拟值复现 `set_fact.cfg.password` 和外置插件 `nested.opaque` 标记 `x-sensitive: true` 时，摘要和悬浮提示用的文本均含原值。顶层敏感键及任务自身 `no_log: true` 有保护。 | 递归处理对象和列表，按实际版本的 schema 与敏感键规则生成一份安全摘要。未取得外置定义时只显示键。验证摘要文本及 title 都不包含测试哨兵，参考 pkg/extension/bundle.go:567–615。 |
| DA-06 内置任务缺少保存前语义校验。Project/TaskDrawer.tsx:115–132、147–177，Project/useProjectPlaybook.ts:74–79、149–159，sdk/sdk.go:303–309 | 抽屉只对有摘要的外置插件调用校验。主剧本保存只检查结构，内置任务可以带无效参数落库。下表是实测反例。运行前仍有 config/task_validation.go:34–63、101–122 和 executor/builtin_task.go:52–60 的保护。 | 新增无 I/O 的 Go 草稿校验入口，复用静态插件校验与控制字段规则，返回任务路径和字段。主剧本、向导、独立文件、角色和嵌套补偿共用。保留草稿能力，清楚区分语法通过和可执行。模板未求值时不得调用严格渲染后校验。 |
| DA-07 合法操作被错误要求补参。Project/pluginSchema.ts:65–74、94、100、117，Project/playbookParser.ts:309–315 | Docker 和 Podman 停止已有容器时被要求填镜像。仅执行 `systemd.daemon_reload: true` 时被要求填服务名。三者 CLI 均接受。另有 cron 的模板状态在未确定 present 时就被要求填 job。 | 根据 pkg/plugin/container.go:53–59、plugins/service_plan.go:52–57、plugins/cron.go:82–92 确定条件必填，标星与保存使用同一判定。同时修正 internal/workflow/catalog.go:78–81、159–160 中 systemd 复用的无条件必填元数据。 |
| DA-08 任务可选不支持的执行位置。Project/TaskDrawer.tsx:240–247、315，plugins/local_mode_test.go:43–74，executor/builtin_task.go:36–43 | 27 个内置插件中仅 14 个声明本机能力。表单对所有插件都提供 local。以 apt 为例，CLI 静态校验也可通过，执行器遇到该组合才拒绝。本机加提权另有明确限制。 | 从真实注册表读取能力，明确不支持时禁选并提示。对继承连接等到目标确定后再判断。验收 27 项能力矩阵、显式 SSH 覆盖、local 与 become 的组合。 |

### DA-06 的回归输入

以下输入均被桌面参数解析器或结构检查接受，CLI 的 `validate --inline --strict` 返回退出码 2。各例应给出准确字段路径并保留草稿。

| 任务 | 输入 | 引擎依据 |
|---|---|---|
| http | `url: https://example.invalid`，`timeout: 601` | plugins/http.go:106–118 |
| wait_for | `port: 65536` | plugins/wait_for.go:73–84 |
| shell | `command: echo ok`，`expect_pairs: [{prompt: "[", answer: ok}]` | plugins/shell.go:130–131 |
| shell | 任务级 `async: 10, poll: 0`，参数含 command 和 `end_prompt: done` | config/task_controls.go:154–175 |
| set_fact | 仅 `cacheable: true` | plugins/set_fact.go:27–42 |
| template | 已填 src 和 dest，`delimiters: [1, 2]` | plugins/template.go:77–85 |
| transfer_file | 已填两端路径，`direction: download, recursive: true` | plugins/transfer.go:86–98 |

## P2　合法输入覆盖与信息展示

| 编号与位置 | 偏差及证据 | 修复与验收 |
|---|---|---|
| DA-09 复合类型和模板。Project/pluginSchema.ts:84–89、103–105、132–140，Project/playbookParser.ts:285–305 | 实测表单拒绝 Go 接受的 `http.status_code: [200, 204]`、POST 的 `json_body: [1, 2]`、`http.timeout: "{{ secs }}"`、`wait_for.port: "{{ port }}"`。get_url 的单行头 `X-Foo:123` 被拒，`X-Foo: 123` 则被读成含数字的映射。合法 CEL 字符串 `[1, 2].size() == 2` 被误判为 YAML 列表。 | 提供单值、列表、表达式或原始 YAML 模式。按 plugins/http.go:91–151、plugins/get_url.go:108–148、plugins/assert.go:34–54 和 plugins/wait_for.go:73–84 核对。分别验证新建、改动、原样保存，保证未触碰的导入值继续保留原类型。 |
| DA-10 显式字段缺口。Project/pluginSchema.ts:90–91、125–128，internal/workflow/catalog.go:112–113、161–164 | 对照 CLI 目录发现 `fail.args.when` 和 `template.owner/group` 无独立控件。前者与任务级 when 不同。set_fact 使用开放式映射，可填写 cacheable，不计作缺失。 | 补齐独立字段，标出插件局部条件和属性适用范围。以 plugins/fail.go:32–42、plugins/template.go:64–66 为准，保留未编辑的扩展字段。 |
| DA-11 外置草稿漏检已确定值。pkg/extension/bundle.go:480–517，sdk/plugin_management.go:257–267 | 在含模板的草稿里，patternProperties 只判断键是否匹配。实测 `name: "{{ app }}"` 且 `count_a: oops`，对 `^count_` 要求整数时草稿问题列表为空。将 name 换为 app 后才报告 `/count_a` 类型错误。顶层复合约束也未完整求值。 | 校验所有匹配且值已知的子 schema。无法确定的约束明确标为待渲染，保留 pkg/extension/invocation.go:24–28 的完整校验。测试模板与非法常量并存、多个匹配模式、合法延迟求值。 |
| DA-12 外置字段类型与敏感展示耦合。Project/pluginSchema.ts:199–225、235–246，Project/PluginListField.tsx:49–66 | 实测标记 `x-sensitive: true` 的对象参数被当成 password 字符串提交。源码还显示对象列表里的数字使用 number 控件，无法正常回显模板；生成列表字段时没有检查 items 自身的复合约束。 | 将展示方式与序列化类型分离。不支持的嵌套模板、复合约束回退到 YAML。验证敏感对象、整数、列表和字符串均能保持类型，并与 DA-05 的脱敏规则一致。 |
| DA-13 外置版本变更时初始编辑模式可能不匹配。Project/TaskDrawer.tsx:56–83、221–236、294–303 | 源码复核。首次打开时先调用 setPins，再读取上一次渲染的 definitions。两个版本的 yamlOnly 不同时，可能按错误版本选择表单。版本切换也未同步重选编辑模式。保存仍按更新后的摘要校验，未证实会执行错误版本。 | 打开时根据本次 initialPins 计算定义，切换版本时重新判断模式并预览参数差异。测试两个 schema 不同的版本交替选择、关闭后重开。 |
| DA-14 控制字段展示。Project/playbookParser.ts:126、146–168，pages/Projects.tsx:1499–1512、1547、1577、1607、1667–1678 | 源码复核。标记列无法区分显式 false 与省略，也没有呈现 async、poll、until 等关键组合。when 数组直接用 && 拼接，嵌套条件可能失去分组。未编辑时 rawTask 仍保留原始值。 | 使用三态标记、带括号的条件摘要，展示异步、重试和连接位置。验收显式 false、继承和嵌套数组，原文回读不变。 |

## 建议修复顺序与验证边界

1. 先保护 DA-01、DA-02 的保存路径，同时补 DA-05 的敏感摘要测试。对同一 fixture 运行桌面解析与 SDK 准备执行，核对有效任务和目标，不依赖文本快照。
2. 单独处理 DA-03、DA-13 的版本选择和锁事务。锁定与审批各自生效，保存项目不应自动批准插件。
3. 统一 DA-04、DA-06 至 DA-12 的字段、能力和预检。Go 注册表负责能力，静态校验器负责组合和边界，桌面只处理输入、提示和无损回读。DA-14 可独立改进。
4. 以 `wails-app/frontend/test-playbook.mjs:162–166、220–244` 为基础增加双向反例。现有 CLI 联测依赖 `FLEETKITE_TEST_CLI`，仅核对名称或各一个正例不足以覆盖以上情况。

### 本轮通过的现有测试

在仓库根目录使用 Go 1.26.0、Node 26。CLI 取自本地构建 `4b1b47b`，与审查基线之间没有 Go 源码差异。

```bash
export GOTOOLCHAIN=go1.26.0
export FLEETKITE_TEST_CLI="$PWD/bin/4b1b47b/fleetkite-mac"
(
  cd wails-app/frontend
  for f in test-playbook.mjs test-plugin-approval.mjs test-multifile.mjs test-projects.mjs; do
    node --experimental-strip-types "$f" || exit 1
  done
  node_modules/.bin/tsc --noEmit
)
go test -mod=readonly -count=1 -run '^Test(BuiltinContract.*|RegisteredPluginsLocalModeSet)$' ./plugins
(cd wails-app && go test -mod=readonly -count=1 -run '^TestApp_ProjectRoleAndTaskFiles$' .)
(cd sdk && go test -mod=readonly -count=1 -run '^Test(PluginProjectBundleRoundTrip|ManagePluginLifecycle|PluginTaskDraftReportsInvalidNestedArgument|DynamicIncludeReportsPluginApprovalWhenReached|IncludeRoleReportsPluginApprovalWhenReached|PluginApprovalInventoryUsesEffectiveSSHAndSnapshotsGroups)$' .)
```

另用临时 Go 测试覆盖文件验证 DA-01、DA-02、DA-03、DA-11，并用 Node 直接调用桌面解析和摘要函数。临时测试只做复现，未纳入仓库。未执行应用窗口端到端操作、真实主机测试、长稳或故障注入。没有修改业务逻辑，也没有发布。
