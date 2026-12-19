# 核心执行与插件审计

## 第一部分　问题诊断报告

基线为 `8c93aca`。以下位置均为修复前行号，可在根目录用 `git show 8c93aca:executor/task_action.go | cat -n` 等命令复核。范围按实际执行依赖选择，覆盖配置解析、批次调度、委托、重试、动态包含、内置动作、扩展包解析、审批、宿主调用、Goja、Wasm 与 Go 插件 SDK。内置动作按风险抽查，未逐一实测所有远端工具。P0 表示可能直接中断工作负载，P1 表示执行结果、资源或契约错误，P2 表示有明确维护或测试成本。

### P0 阻断或高危

| 编号与标题 | 位置 | 现象与根因 | 影响面 |
| --- | --- | --- | --- |
| D01 缺镜像仍可删容器 | `config/args.go:23–31`、`plugins/docker.go:21–30`、`plugins/podman.go:21–30`、`pkg/plugin/container.go:72–87` | 缺字段返回空串和 nil；两个校验器只判 err。默认 started 遇已有非空镜像会判为重建，先删除再用空镜像启动。 | 原容器可能被删除且替代实例无法启动。校验必须先于探测和写入。 |

### P1 重要缺陷与架构债务

| 编号与标题 | 位置 | 现象与根因 | 影响面 |
| --- | --- | --- | --- |
| D02 把探测异常当目标状态 | `pkg/plugin/container.go:34–51,73–87`、`plugins/service.go:50–88`、`plugins/yum.go:46–76`、`plugins/apt.go:43–85` | 非零退出、会话失败和确定不存在未充分区分，重建还丢弃删除错误。两个包管理器对无法识别的 state 走安装分支。 | 查询故障可能被报为已停止、已删除，或引发意外安装和重建。 |
| D03 任务控制失真 | `config/config.go:506–510,575–590`、`config/task_controls.go:37–44`、`executor/task_dispatch.go:199–203`、`executor/task_async.go:18–24,78–83,284–286` | 类型断言失败静默回退，秒数没有边界；正 async 优先于插件执行，内置动作只要有 command 即可能进入远端命令路径。 | 隐藏输出、提权及只执行一次的意图失效，异步任务绕开原插件语义。 |
| D04 批次上界溢出 | `config/config.go:1059–1072` | 先计算 idx + size 再与 total 比较。两台主机使用 [1, MaxInt] 时第二次加法溢出。 | 切片上界为负，进程 panic。 |
| D05 包含链无界 | `executor/task_include.go:65–101,302–321,355–386` | 两种动态包含都递归进入执行器，未跟踪活跃路径，角色还会提前合并变量。 | 自引用或互引反复读文件、增长执行 ID 和调用栈，耗尽资源。 |
| D06 并发任务相互断连 | `executor/conn_pool.go:122–149,163–169,188–195`、`executor/task_delegate.go:23–28`、`pkg/plugin/context.go:12–22,53–60`、`executor/task_action.go:260–266` | 池用 active 计数允许并行借用同一 client，取消回调必须关闭底层连接才能中断阻塞的通道协商。 | 同一委托目标的独立任务会一起断连。已在修复前用本地 SSH 夹具复现。 |
| D07 重试提前提交 | `executor/retry_logic.go:32,67–96`、`executor/task_action.go:127–146`、`executor/play_run.go:283–291` | 每次尝试都先写跨 Play 事实并通知 handler，随后才判断 until。 | 重试耗尽且允许继续时，失败任务仍能触发 handler 并传播缓存。 |
| D08 调试结果残留敏感值 | `pkg/plugin/vars.go:156–174,223–247,401–413`、`plugins/debug.go:53–78`、`executor/task_action.go:54–59,110–111,189–191` | 日志变量只检查顶层，嵌套读取会取原值，参数预展开和 register 早于最终消息脱敏。 | 调试消息及结构化结果可保留嵌套凭据，后续任务还能读到。 |
| D09 运行时契约不对称 | `pkg/extension/runtime.go:114–123,180–205,214–222`、`pkg/extension/runtime_support.go:31–39`、`pkg/extension/wasm_runtime.go:31–41,212–215`、`executor/extension_task.go:31–35` | 常规执行器校验入参，直接调用 Goja 缺少同等校验。部分辅助方法有限额，服务查询不在统一计数内。 | 直接调用者与常规路径接受不同输入，单次脚本可持续发起 SSH 查询直至超时。 |
| D10 项目锁读写不一致 | `pkg/extension/store.go:235–248,259–269,274–299,309–320,536–556` | 解码校验 ID、版本、摘要，写入前未共用该规则。解析器按值保存含 map 的结构体。 | 写入成功后可能无法重读，调用方改动原 map 会改变尚未解析的依赖。 |
| D11 SDK 等不到结束 | `plugin-sdk/fkplugin/server.go:176–179,407–410,420–437,498–526` | 子调用取消返回时 pending 与槽位仍依赖对端回复来清理，正常终态又要求 idle。 | 宿主保持连接却不回包时，后续调用或 ServeIO 可能一直等待，直到外部取消。 |

### P2 优化与坏味道

| 编号与标题 | 位置 | 现象与根因 | 影响面 |
| --- | --- | --- | --- |
| D12 重复校验与弱回归 | `plugins/docker.go:21–30`、`plugins/podman.go:21–30`、`executor/retry_logic_test.go:9–35,225–242` | 两个容器插件复制同一规则；部分重试测试自己实现默认值或表达式判断。 | 校验规则容易漂移，模拟逻辑通过也无法证明真实执行链的最终副作用。 |

## 第二部分　重构与架构设计方案

### 边界与数据流

1. `config` 负责把输入转换为 `Task`。保留字段缺省与显式类型错误的区别。静态校验和动态任务分派共用控制规则，批次按剩余长度裁剪。
2. `executor` 持有一次运行的解析器、SSH 池和事实缓存。包含链按 context 传递不可变父指针，不设进程级 visited。SSH 以连接身份匹配空闲客户端，活动租约独占客户端，容量耗尽时立即返回错误。取消可关闭该租约的底层传输。
3. 同步任务分为单次尝试、until 决策、最终发布。尝试更新 register 供条件读取，最后一次成功才写事实缓存，最终为 changed 才通知。这里不会撤销已执行的远端命令或本地主机变量写入。debug 在插值前使用脱敏副本。
4. 内置动作通过 `pkg/plugin.Plugin` 实现。容器和包管理分别共享参数解析器，草稿允许模板，实际执行必须严格校验。探测只产生已存在、已确认不存在、错误三种结果，错误时禁止继续修改。
5. 外置动作按项目 pin 选择已校验的包，使用运行开始时的批准快照。依赖方向为 executor → extension → plugin-sdk/protocol。Goja 与 Wasm 各自验证类型、审批和实际入参，再经白名单分派调用 Host。每次执行独立计数，宿主错误优先于脚本捕获后的返回值。
6. stdio 端只在互斥锁中转移请求所有权。回复与取消竞态中，谁删除 pending 谁释放槽位。已发送且取消的请求只保留 ID，允许一次迟到回复。未应答数量仍受协议硬上限约束。

### 精确契约

下列为已使用的签名摘录，按包分组。保留现有 Go API 和协议版本。

`pkg/plugin`

```go
type Result struct {
    Status string                 `json:"status"`
    Msg    string                 `json:"msg"`
    Data   map[string]interface{} `json:"data"`
}

type Plugin interface {
    Execute(ctx context.Context, conn ServerConnection, args map[string]interface{}) (Result, error)
    Validate(args map[string]interface{}) error
    Name() string
}

type CheckModePlugin interface { SupportsCheckMode() bool }
```

`pkg/extension`

```go
type Selected struct {
    Bundle   VerifiedBundle
    Approval Approval
}

type Invocation struct {
    Args  map[string]any
    Check bool
    Diff  bool
}

type Output struct {
    Message string         `json:"message"`
    Data    map[string]any `json:"data"`
}

type PluginRuntime interface {
    Execute(ctx context.Context, selected Selected, input Invocation, host HostAPI) (Output, error)
}

type HostAPI interface {
    Facts(ctx context.Context) (HostFacts, error)
    ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error)
    EnsureText(ctx context.Context, req TextRequest) (TextOutcome, error)
}
```

生命周期由宿主控制。后续重构已接入以下生产入口，签名按包分组。插件实现继续使用原有的 `Plugin` 和 `PluginRuntime` 接口。

`executor`

```go
type pluginInvocation struct {
    server  config.Server
    client  *util.SSHClient
    local   *plugin.LocalConnection
    timeout time.Duration
}

func (tr *TaskRunner) invokePlugin(ctx context.Context, call pluginInvocation, run func(context.Context, plugin.ServerConnection) actionExecution) actionExecution
```

`pkg/extension`

```go
const MaxInvocationDuration = 60 * time.Second

func (s Selected) Execute(ctx context.Context, input Invocation, host HostAPI) (Output, error)
```

安装、审批、撤销与卸载仍归 Store。正在运行的快照不会因撤销自动中断。每次尝试的创建与回收顺序见[执行器职责与插件生命周期](#action-lifecycle)。

### 兼容与迁移

- 先在已有剧本上校验控制字段，将带引号的布尔值、秒数改为原生类型，异步动作明确使用 shell。包含深度限 64，改写循环引用；同一文件可在兄弟节点和循环中重复使用。无效 serial 沿用单批回退，详见 `config/serial_test.go`。
- started 要求非空镜像，stopped 和 absent 无需镜像。更换镜像时先创建候选实例，切换失败时尝试恢复旧实例。恢复条件与人工处理边界见[重建失败恢复](#container-recovery)。对关键服务先在单主机预验证镜像、端口和运行参数。
- 对多个来源并发委托给同一目标的剧本，按同时持有的租约数设置 MaxPoolSize，包含来源主机保留的连接。不要用已归还租约的兼容方法 GetClient 跨任务保存连接。
- Goja 每次执行最多 256 次宿主调用，包含预取 facts。原细分额度继续生效。v1 保留既有输出键兼容性。无需改写锁文件、迁移信任库或重签插件包。取消 SDK 调用不会撤回已经发出的远端操作。
- 按第三部分依赖分别合入，以单批、单主机、混合版本插件回归后再扩大并发。回滚时从后向前撤销对应提交，保留项目锁和审批文件。若需撤回容器保护，先停用不完整的 started 任务。

## 第三部分　原子级任务拆解

目标路径均相对仓库根目录。验收命令默认 `GOTOOLCHAIN=go1.26.0`。每行只处理列出的职责，测试路径在相应任务中单列或与实现并列。

| 任务 ID | 前置依赖 | 目标文件 | 改动说明（按序） | 禁止修改的部分 | 验收标准 |
| --- | --- | --- | --- | --- | --- |
| T-01 | 无 | `pkg/plugin/container.go` | ① 新建 containerArgs，含 name、image、state、ports、env。② 实现 `parseContainerArgs(args map[string]any, allowTemplates bool) (containerArgs,error)`。③ 提供 ValidateContainerArgs，执行前以 false 再验。 | 不改变预演跳过策略 | started 缺图、空值、非字符串端口均在 SSH 前失败，stopped 无图可用。 |
| T-02 | T-01 | `plugins/docker.go`、`plugins/podman.go` | ① 两个 Validate 都返回 plugin.ValidateContainerArgs(args)。② 保留各自二进制名称。 | 不改 Register、Name | 两个 Validate 对相同入参返回相同判定。 |
| T-03 | T-02 | `pkg/plugin/container.go`、新建 `plugins/container_regression_test.go` | ① 分开获取 stdout、stderr 和退出状态。② 用 `containerInspectMissing(binary,name,stderr string,err error) bool` 匹配明确缺失。③ 首个冒号拆分状态及镜像，删除失败立刻返回。 | 不拆镜像内端口和标签 | `go test ./plugins -run Container`，异常探测无写命令，删除失败后无 run。 |
| T-04 | 无 | `plugins/apt.go`、`plugins/yum.go` | ① 共用 parsePackageArgs，仅接受 present/absent。② 以 LC_ALL=C 查询并核对退出码和消息。③ 保留本地 deb、版本和发行版选择器。 | 不改变 update_cache 时机及提权包装 | 未知状态、断连、工具失败均无安装或删除；已满足返回 ok。 |
| T-05 | T-04 | `plugins/service.go`、新建 `plugins/package_service_regression_test.go` | ① parseServiceArgs 分草稿与执行。② queryServiceStatus 按操作、返回文本及退出码判断。③ mock SSH 覆盖包与服务失败。 | 不把未知输出当已停止 | `go test ./plugins -run 'PackageState|AptInstalls|ServiceQuery|QuerySession'`。 |
| T-06 | 无 | `config/config.go`、`config/task_controls.go` | ① Task 记录 invalidControl。② 通用映射与静态角色共用 readExecutionControls。③ ValidateExecutionControls 校验类型、秒数范围和 async 适用性。 | 不改变外置插件缺 pin 的错误优先级 | 错误包含字段，显式 false、poll 为 0 正常保留。 |
| T-07 | T-06 | `config/config.go`、`config/serial_test.go` | ① 只保留正批量。② 以 `idx + min(size,total-idx)` 取上界。③ 加极大整数用例。 | 不改末项重复或无效值回退 | `go test ./config -run Serial`，各主机有序且只出现一次。 |
| T-08 | T-06 | `executor/task_include.go`、新建 `executor/task_include_test.go` | ① 实现 `enterDynamicInclude(ctx context.Context,taskName,path string) (context.Context,error)`。② 绝对路径解析符号链接。③ 检查祖先与深度，在合并角色变量前入链。 | 禁止全局去重，不改查找顺序 | `go test -race ./executor -run Dynamic -count=3`，自引、互引、超限失败，兄弟与多主机重复成功。 |
| T-09 | T-06 | `config/config_test.go` | ① 对相同字段分别走 LoadConfigFromYAML 和 ParseTaskList。② 用临时角色覆盖 null 及浮点输入。 | 不用自写解析替代生产函数 | `go test ./config -run 'TaskExecutionControl|StaticRoleRejects'`。 |
| T-10 | 无 | `executor/conn_pool.go`、新建 `executor/lease_test.go` | ① 连接身份与实例标识分离。② takeIdleLocked 只借活的空闲实例，拨号前后检查关闭和容量。③ 取消一个租约，用另一个执行命令再验证复用。 | 不删除阻塞协商的取消关闭逻辑 | `go test -race ./executor -run 'SSHLease|ReviewPool|RetainedSSH'`。 |
| T-11 | 无 | `executor/task_action.go`、`executor/retry_logic.go`、`executor/task_dispatch.go` | ① 单次与重试函数同时去掉 handlers 形参。② executeTaskAction 取得终态。③ 仅成功后 saveFacts，仅 changed 后通知。三处签名一起编译。 | 不影响当前尝试 register、no_log 和异步路径 | 失败及忽略失败均不新增通知，原通知保留。 |
| T-12 | 无 | `pkg/plugin/vars.go`、`plugins/debug.go` | ① GetAllForLogging 递归复制并遮蔽。② 新增 `func (values LoggingVariables) Lookup(name string) any`，在脱敏副本内查路径。③ debug 使用副本。 | 不改原始 Get、GetSensitive 或执行变量 | 全量、数组、嵌套叶子均无哨兵值，普通字段可读。 |
| T-12a | T-12 | `executor/task_loop.go`、`pkg/plugin/plugin.go` | ① 用 dictionaryBinding 保存原键、值、索引模式。② 嵌套列表覆盖外层字典绑定。③ 增加 ContextKeyLoggingVars 传递脱敏快照。 | 不覆盖原 ContextKeyVars | 字典标签保留，用户自定义 key 字段仍遮蔽。 |
| T-13 | T-11、T-12a | `executor/task_action.go`、新建 `executor/action_commit_test.go`、新建 `plugins/debug_mask_test.go` | ① debug 插值前切换变量副本，按原字典字段决定 value 是否遮蔽。② 真实入口断言 register。③ set_fact 搭配 until 验证发布时机。 | 不改其他插件的插值输入 | `go test ./executor ./plugins -run 'UntilPublishes|DebugMasks'`。 |
| T-14 | 无 | `pkg/extension/runtime.go`、`pkg/extension/extension_test.go` | ① Goja.Execute 在分派前检查运行时、审批和 Validate。② 每次执行创建 reserveHostCall，预取及所有桥接调用共用 MaxHostCalls。③ 捕获异常后复核 hostErr。 | 不更改 Wasm ABI、v1 输出键或细分额度 | `go test ./pkg/extension -run 'GojaValidatesDirect|GojaHostCallBudget'`，256 成功、257 失败、下一次恢复。 |
| T-15 | T-14（共享测试文件） | `pkg/extension/store.go`、`pkg/extension/extension_test.go` | ① 抽取 `validateProjectPins(pins map[string]Pin) error`。② 解码、更新、批量保存前复用。③ NewResolver 用 maps.Clone 复制值为结构体的映射。 | 不改 SHA-256、审批格式、原子替换和回滚 | `go test ./pkg/extension -run 'ProjectLock|ProjectPins|ResolverCaptures'`，非法写后原文件字节不变。 |
| T-16 | 无 | `plugin-sdk/fkplugin/server.go`、新建 `plugin-sdk/fkplugin/server_test.go` | ① 加 abandoned 映射。② CallHost 退出时与 receive 竞争删除 pending，只有删除方归还槽位。③ 迟到回复仅忽略一次，pending 与 abandoned 合计不超过 MaxInFlight。 | 不增加协议字段，不放行重复 ID | `(cd plugin-sdk && go test -race ./fkplugin -run 'CancelledHostCalls|UnansweredCalls' -count=50)`。 |
| T-17 | T-03、T-05、T-07 至 T-10、T-13 至 T-16 | `USER_GUIDE.md`、`USER_GUIDE.en.md` | ① 同步校验、包含与租约行为。② 用构建后的 CLI 验证六组合法和非法输入，再跑本地 debug 与 assert。 | 不改变版本、安装或发布配置 | 合法样本退出 0，非法样本退出 2，脱敏断言成功。 |
| T-18 | T-17 | `docs/requirements/CORE_PLUGIN_AUDIT.md`、`docs/requirements/PLUGIN_REQUIREMENTS.md` | ① 在各自模块运行竞态检查和 vet。② 回填证据，核对总需求与索引，移除本轮临时待办。 | 不覆盖已有文档改动或发布版本 | 各模块测试通过，基线到交付提交的 git diff --check 干净。 |

## 第四部分　实施排期与里程碑

下表为同等范围重新实施时的工程量估算，含开发、自测和评审。按 3 条并行工作线、每人日 8 小时计算，合计 40 人时，预计约 3 个工作日，非实际运行时长。

| 阶段 | 任务 ID | 人时 | 可并行执行的任务组 | 交付里程碑 |
| --- | --- | ---: | --- | --- |
| 1 输入与破坏性操作保护 | T-01、T-02、T-03、T-06、T-07、T-09 | 10 | 01 → 02 → 03 与 06 → 07、09 | 拒绝无效输入，批次边界安全，错误探测不重建容器 |
| 2 核心执行与资源 | T-08、T-10、T-11、T-12、T-12a、T-13 | 13 | 08、10、（11 与 12 → 13） | 包含链有界，取消独立，重试终态和调试输出有回归 |
| 3 插件执行与协议 | T-04、T-05、T-14、T-15、T-16 | 12 | 04 → 05、14 → 15、16，可与阶段 2 交叉 | 探测与修改分离，锁可重读，运行时与 SDK 限额可验证 |
| 4 集成与交付 | T-17、T-18 | 5 | CLI 验证和独立模块测试可并行，最后汇总 | 合并分支回归、文档、环境恢复和临时文件清理 |

### 验收状态

已完成本轮 D01–D12 修复和回归。基线复现了 SSH 串扰、重试提前发布、嵌套调试值和 register 脱敏问题。集成回归还发现自动生成的字典键被误遮蔽，修正后普通键、敏感值、索引模式和 SDK 原有用例均通过。

- 使用 Go 1.26.0。根模块运行 `go test -race -count=1 ./config ./executor ./pkg/plugin ./pkg/extension ./pkg/util ./plugins ./cmd`，并对相同范围运行 `go vet`。
- SDK 模块运行 `go test -race -count=1 .` 与 `go vet .`。插件 SDK 运行 `go test -race -count=1 ./fkplugin ./protocol` 和对应 vet，另对取消与未答请求限额运行 50 轮竞态测试。protocol 包自身无测试文件。
- CLI 的六组校验覆盖无镜像 Docker、无镜像停止 Podman、无效 yum 状态、字符串 no_log、非 shell 异步和合法 shell 异步。另运行本地 debug → register → assert。
- Ubuntu 24.04 实查 dpkg 缺包及 systemctl 缺失单元，Rocky Linux 10 实查 rpm 已安装及缺包。仅核对原生命令输出与退出码。容器启停、包变更与服务修改使用 SSH 测试夹具，未执行真实变更。

<a id="action-lifecycle"></a>
### 后续重构 · 执行器职责与插件生命周期

已完成。代码提交为 `7a0f4c0` 和 `e6bf71a`。

| 边界 | 入口与约束 |
| --- | --- |
| 批次调度 | `executor/play_batch.go` 的 `runPlayBatches` 负责 serial 和失败后停止后续批次。普通主机独立推进，`coordinatedBatch.stage` 区分普通片段、协调任务和最终 Handler，等待 run_once 时仍释放并发名额。 |
| 单次执行 | `executor/task_action.go` 的 `executeAttempt` 选择内置或外置动作。`builtin_task.go` 负责内置参数、脱敏和路径，`extension_task.go` 负责解析授权、准备 Host 和转换结果。 |
| 条件与重试 | `executor/action_result.go` 先提供本次 register，再应用 failed_when 和 changed_when，随后刷新 register。引擎错误不能被上述条件或 ignore_errors 消除。`executor/retry_logic.go` 的 `runAttempts` 通过回调执行，不持有连接或 Handler。单次超时可按 until 重试，父上下文取消后不启动下一次尝试。 |
| 最终提交 | `commitAction` 只接收无错误的 ok 或 changed。no_log 不写跨 Play 事实，只有 changed 才通知 Handler。异步 shell 继续使用原有作业协议。 |
| 调用资源 | 参数通过后才按需借用本次尝试的 SSH 连接。Play 预连接与委托租约仍由外层持有。拨号有独立超时。正常结束先解除取消回调并关闭会话，再取消子上下文，最后归还本次借用的连接。取消已开始时等待回调结束，失效连接不可复用。 |
| 运行时 | `pkg/extension/invocation.go` 按类型选择运行时，直接调用 Goja 或 Wasm 同样经过 `runInvocation`。检查运行时、审批、实参和宿主能力后，为调用创建分派表和最长 60 秒的上下文。更短的父期限优先。Goja 使用新虚拟机，Wasm 按次关闭实例并归还编译缓存引用。 |

验收使用 Go 1.26.0。根模块执行 `go test -race -count=1 ./config ./executor ./pkg/plugin ./pkg/extension ./pkg/util ./plugins ./cmd` 和相同范围的 `go vet`。SDK 根包、插件 SDK 的 fkplugin 和 protocol 同样通过竞态测试与 vet，protocol 无独立测试文件。

- `TestRetryExhaustion`、`TestRetryDecisions`、`TestRetryStopsDuringDelay` 使用虚拟时钟调用生产重试逻辑。重试和调用生命周期专项在竞态检测下连续通过 10 轮。
- `TestContextConnectionJoinsCancellation` 在修复前复现释放早于回调结束，修复后与正常解绑用例在竞态检测下通过 50 轮。`TestPluginInvocationLeaseLifetime` 覆盖成功、业务错误和外层租约归属。
- `TestExtensionInvocationLifecycle` 通过临时插件库、SSH 测试服务和真实 Goja 验证错误输入、超时后恢复、业务错误覆盖和实例隔离。`TestWasmSDKContract` 验证分派、并发隔离及调用结束后缓存引用为零。
- `TestTransportOrbStack` 在 Ubuntu 24.04 和 Rocky Linux 10 实测提权模板、超时重连、同步与异步取消、临时作业清理和本地时限。最终复测时 Rocky 主机名解析与当前地址不一致，使用临时 Go 测试覆盖文件指定 OrbStack 当前地址，沿用原主机密钥严格校验。未改仓库测试目标和系统解析配置。

<a id="container-recovery"></a>

## Docker / Podman 重建失败恢复

状态：已完成。补充 D01，取代 T-03 中先删除再运行的重建路径。首次创建、同镜像启停、显式删除和预演保持原有行为。

- 当 `state: started` 且镜像不同，核对原名、完整 ID、镜像、自动删除标记和状态。拒绝自动删除、暂停和过渡状态。用临时名创建候选，再次核对原实例快照。发现变化则只清理本次候选。
- 按 ID 将旧实例改名备份，必要时停止，候选改回目标名称后启动。按候选 ID 确认名称和 `running` 后才以非强制方式删除备份。清理失败时保留新服务并报告备份名称和 ID。
- 切换失败时只强制移除已确认的候选 ID，恢复旧实例名称，仅在原来运行时重启并复查。任务仍失败，并保留原始错误和恢复错误。此流程不保证零停机或应用就绪，不负责数据回滚。SSH 中断、超时、进程退出或外部并发改名可能需要人工恢复，见中英文用户指南。

验收依据：

- `go test -race -count=1 ./pkg/plugin ./plugins ./executor ./cmd` 和同范围 `go vet` 通过。两种引擎各 15 个重建用例覆盖快照变化、异常 ID、启动后退出、恢复和清理失败等。
- 在 Ubuntu 24.04 克隆 `fleetkite-test-recreate-1213-7b4` 内使用 Docker 29.1.3 和 Podman 4.9.3。临时 Go 测试通过 SSH 测试夹具把插件命令交给克隆内的真实引擎执行。用本地 BusyBox 镜像验证端口冲突、入口程序缺失、运行和停止状态恢复、自动删除保护、成功替换、重复执行及临时容器清理。失败恢复前后比对原名对应的完整 ID 和状态。测试通过，克隆已删除。

<a id="shared-plugin-operations"></a>

## 内置插件公共逻辑收敛

状态：已完成。实现见 `5ef8d58`。保留现有插件注册方式、参数名及结果结构。

- `plugins/remote_command.go` 中的 `runRemote` 负责一次非交互 SSH 会话及关闭，原样返回合并输出。`queryRemote` 只修剪首尾空白，`hasRemoteExitStatus` 排除信号终止，`applyRemoteChange` 封装原本就返回命令输出的变更操作。Git、setup、file 及以下五个插件复用相应路径。Git 仅在目录测试返回 1 且没有诊断输出时尝试克隆。需要区分标准输出和标准错误的容器探测、交互式命令、流式传输维持各自的会话管理。
- `plugins/package.go` 统一包参数校验、目标状态判断、预演、缓存刷新、提权和安装卸载。APT 保留 dpkg 中间状态、本地包和版本选择器处理。YUM 与 DNF 保留 RPM 探测、优先使用 DNF 的选择及兼容消息。
- `plugins/service_plan.go` 统一参数与状态查询。所有必要查询通过后才执行单元变更，异常退出、缺失单元或未识别的输出会中止操作。`service` 继续支持预演和提权，`systemd` 在预演时跳过，实际执行时先校验参数，再按需执行 daemon-reload，之后查询和变更单元。后续失败不撤销已经执行的 daemon-reload。显式 restart/reload 无须判断当前运行态。

验收依据：

- `go test -race -count=1 ./plugins ./pkg/plugin ./executor ./config ./cmd` 和同范围 `go vet` 通过。共享回归覆盖会话错误、退出码、输出、预演、提权、命令顺序、Git 分支回退和服务查询失败后禁止写入。
- 临时 Go 测试通过 SSH 测试夹具将命令交给真实工具。Ubuntu 24.04 克隆 `fleetkite-test-shared-1213-94c` 内安装和移除空白测试 deb 包，验证重复执行；用临时 systemd 单元验证两个插件的启动、重复启动、停止和缺失单元错误。已删除克隆。
- Rocky Linux 10 上仅执行 RPM 查询，验证 YUM 和 DNF 对已安装、未安装包的预演，恢复原停机状态。临时本地 Git 仓库验证克隆、重复执行、标签和分支解析，无外部网络操作。

<a id="execution-boundaries"></a>

## 任务控制、批次事实与连接池边界复核

已完成。下表行号以本轮修复前的 `3209e0a` 为准。

| 编号 | 复现与影响 | 修复与边界 |
| --- | --- | --- |
| D13 · P1 任务控制解析不一致 | `config/config.go:542–548,567–572`、`config/task_controls.go:15–47,107–114`。静态角色将整数秒解成不带单位的字符串，遗漏子任务显式的 `ignore_errors: false`，导致父级允许忽略错误时子任务也继续执行。普通任务会忽略错误类型的重试字段，过大的秒数在 `executor/retry_logic.go:62` 转换时可能溢出。 | `fdade74`、`2765258` 将四个字段纳入共用解析。整数秒统一为时长，子任务保留显式布尔值。重试次数和间隔要求整数，非正值沿用默认值，正间隔检查时长上限。静态角色类型错误附任务与字段名。 |
| D14 · P1 拨号超出连接池容量 | `executor/conn_pool.go:107–138,252–266`。容量为 1 时阻塞第一次拨号，第二次仍能建连。关闭池后在途拨号继续等待。 | `17cad15` 在锁内预留名额，锁外拨号，再将名额转为连接或释放。关闭时取消在途拨号。满池优先复用匹配连接，再淘汰空闲连接。新拨号失败不会恢复已淘汰的空闲连接。自定义拨号器需响应上下文取消。 |
| D15 · P1 同一资产连接到了旧端点 | `executor/inventory_filter.go:13–18`、`executor/conn_pool.go:99–106`。两次获取使用相同资产 ID 和凭据，仅变更端口，第二次复用了旧连接。 | `17cad15` 将资产标识与实际主机、端口、用户、认证和跳板配置共同用于连接匹配。连接身份区分默认拨号与自定义拨号，不比较两个自定义函数内部的路由状态。 |
| D16 · P1 批次参与主机丢失缓存事实 | `executor/task_once.go:96–116`、`executor/task_dispatch.go:168–177`。从单个返回结果推算缓存，无法表示块内多次提交。四台本地主机分两批，第二个 Play 仅两台首执行主机能读取缓存。 | `f8e7fe4` 将当前变量写入与成功提交的缓存值分开记录。嵌套 `run_once` 合并已提交事实，其他参与主机分别过滤并复制。未缓存的覆盖值只在本轮 Play 生效，`no_log` 和重试耗尽时的失败结果不进入缓存。 |

### 本轮验收依据

- Go 1.26.0 下，根模块的 `config`、`executor`、`pkg/plugin`、`pkg/extension`、`pkg/util`、`plugins`、`cmd` 和两个 SDK 模块的既有验收包通过竞态测试与静态检查。插件 SDK 的 `protocol` 包没有独立用例。最后一次修订后再次对 `config`、`executor`、`cmd` 执行 `go test -race -count=1` 和 `go vet`。
- 本地 SSH 测试服务与阻塞拨号器覆盖在途容量、失败归还、关闭取消、端点切换和活动租约隔离。上述专项与 `TestRunOnceSharesCommittedFactsAcrossPlays` 在竞态检测下通过 15 轮。Ubuntu 24.04 的 `TestTransportOrbStack` 通过提权、超时重连、同步和异步取消及清理验证。
- 使用 `2765258` 构建的 CLI 在临时项目验证两台本地主机、静态角色和两轮 Play，校验与运行均退出 0。字符串间隔、超大间隔、浮点次数、字符串布尔值和空超时各退出 2。子任务显式拒绝忽略失败时运行退出 1。

<a id="run-isolation"></a>

## 主机调度与运行隔离

已完成。位置对应本轮基线 `73e4f22`。统计差异另在 `963a34b` 的 CLI 中复现。

| 编号与级别 | 位置与现象 | 实施结果与兼容边界 |
| --- | --- | --- |
| D17 · P1 同一执行器重入 | `executor/play_run.go:47–58,66–67`。并发调用会覆盖对方的连接池、事实和计数器，先退出的调用会清空另一方的状态。 | `fad6c03` 用 `runState` 统一初始化与清理，重叠调用立即返回 `ErrRunnerBusy`。配置仍在运行之间修改，运行返回后读取汇总。 |
| D18 · P1 内置插件身份与能力 | `pkg/plugin/plugin.go:122–133`、`executor/builtin_task.go:12–21,43`。每次调用都查询可覆盖的全局注册表，按名称授予本地执行能力。同名替换后，单次运行可能使用两份实现。 | `3262f3a`、`fad6c03` 由原有 14 个插件实现可选接口 `LocalModePlugin`，缺省拒绝。每次运行固定名称和实现的对应关系，下次运行才看到后续注册。插件实例仍共享，插件自身须支持并发。 |
| D19 · P2 普通阶段协程过多 | `executor/play_batch.go:103–106,133,227–235`。含动态包含或单次执行的批次在初始化和普通阶段也为每台主机创建协程。 | `a62584c` 初始化、普通阶段和无需协调的处理器使用有界工作池。动态角色注册完成后重新判断处理器。可能相互等待的阶段仍允许每台主机单独等待，等待时交还并发名额。 |
| D20 · P1 主机变量重复复制 | `executor/play_run.go:214–216`、`executor/facts.go:34–45`、`executor/builtin_task.go:67–88`。每台主机先复制完整清单，每个调试任务再脱敏和扫描，即使只输出常量。 | `963a34b` 为每台主机保留独立的延迟加载器。首次读取时重新过滤已登记的敏感值。涉及敏感别名等需要主动扫描的清单保留原路径。首次读出后仍扫描可变数据。全量读取仍有二次方复制成本。 |
| D21 · P1 控制任务计数错误 | `executor/task_dispatch.go:168–184`、`executor/progress.go:119–129`、`executor/task_loop.go:82–86`。成功的块和动态包含返回空结果，普通路径计为跳过，循环路径计为成功。 | `018240c` 让成功的控制任务明确返回 `ok`。子任务变更单独计数，条件跳过仍为 `skipped`。忽略失败的 `include_role` 计为 `failed` 并继续执行。依赖旧统计的下游需更新预期，汇总格式不变。 |

### 基准与验收

Go 1.26.0，darwin/amd64，256 台模拟主机，调度并发度 4。下表取三轮中位数。基线在 `73e4f22` 上仅扩展基准，优化后使用 `963a34b`。分配量按十进制 MB 记录每轮累计分配，不表示峰值内存。固定文本用例无网络开销。

| 用例 | 基线耗时 | 优化后耗时 | 基线分配量 | 优化后分配量 |
| --- | ---: | ---: | ---: | ---: |
| 每主机 12 次固定文本 debug | 2202.51 ms | 31.57 ms | 1452.77 MB | 11.71 MB |
| 同上并插入一次 run_once | 2289.93 ms | 26.58 ms | 1427.80 MB | 13.74 MB |
| 从已有 Play 快照初始化所有主机 | 118.36 ms | 1.01 ms | 65.14 MB | 0.60 MB |
| 初始化并在每台主机读取全部 hostvars | 117.83 ms | 122.11 ms | 65.14 MB | 65.18 MB |

复测命令如下。

```sh
GOTOOLCHAIN=go1.26.0 go test ./executor -run '^$' -bench 'BenchmarkPlayScheduling/hosts=(64|256)$/(plain|run_once)$/balanced$|BenchmarkHostvarsPreparation/hosts=(64|256)$/(seed|read)' -count=3 -benchtime=200ms -benchmem
```

- `TestRunStateRejectsOverlapAndPinsBuiltin` 覆盖重入、运行中替换、静默任务、取消和下一轮复用。工作池、批次协调与处理器专项通过 10 轮竞态检测。主机变量专项验证并发首次读取、覆盖恢复、动态变量名、二次渲染、提权和脱敏。
- 在 Ubuntu 24.04 上执行 `TestTransportOrbStack`，验证 SSH 提权、超时重连、同步与异步任务取消和清理。
- 本地 CLI 以 1,024 个模拟目标、每批 32 个、两轮 Play 验证动态包含和跨批次缓存。修复前一次运行误计 2,016 次跳过。修复后并发度 1 和 8 都得到 1,024 台成功、3,073 次 ok、32 次变更、992 次跳过和零失败。`TestControlTaskOutcomes` 在修复前失败，修复后通过。
- 根模块的 `config`、`executor`、`pkg/plugin`、`pkg/extension`、`pkg/util`、`plugins`、`cmd` 及两个 SDK 的验收包通过 `go test -race -count=1` 与 `go vet`。插件 SDK 的 `protocol` 无独立测试。计数修复后再次验证 `executor`、`cmd` 和 SDK，并对控制任务、运行隔离与变量快照专项执行 10 轮竞态检测。

<a id="task-expression-boundaries"></a>

## 任务列表、条件求值与脚本异常

已完成。本轮基线为 `5914f05`。以下位置均指修复前的代码。

| 编号与级别 | 位置、现象与影响 | 实施结果与兼容边界 |
| --- | --- | --- |
| D22 · P0 脚本异常导致宿主崩溃 | `pkg/extension/runtime.go:69–72,177–181,398–410`、`executor/extension_task.go:157`。脚本抛出的对象保留在错误链中。读取错误消息时再次执行对象的字符串转换，转换抛错可引起 Go panic，中断同进程内其他任务。 | `932abf5` 在调用时限内复制字符串或对象自身的字符串消息，最多 4096 个 UTF-16 码元，并保留首帧位置。提取期间禁止 Host 调用。无法读取时使用通用消息。业务错误仍为 `ScriptError`，输出编码错误仍为引擎错误。此改动不提供进程隔离或 JS 堆内存硬上限。 |
| D23 · P1 列表元素和控制字段丢失 | `config/config.go:333–350,522–564,589–644,666–694`、`config/role_loader.go:49–62,81–91,105–115`。非对象任务、错误标签和处理器可能被跳过。内联任务的布尔 `until` 被忽略，静态角色却会按字符串执行。检查角色的处理器和变量文件时，权限等错误也会被当作文件缺失。 | `7c2ed2e` 统一任务列表解析，报告错误项路径。角色入口优先读取 `main.yml`，仅在缺失时回退到 `main.yaml`。结果条件接受字符串和布尔值。原本使用 `until: false` 表示禁用重试的剧本应删除该字段，否则即使动作成功也会重复尝试。 |
| D24 · P1 动态包含失败残留状态 | `executor/task_include.go:118–142,367–405`。角色文件解析失败后，变量和同名处理器可能已经生效。包含列表末尾的错误控制字段不能阻止较早的动作写入。 | `7c2ed2e` 通过 `config.ParseIncludedTasks` 递归检查结构、执行控制、连接、包含参数和补偿限制。角色文件通过检查且上下文未取消后再发布变量和处理器。插件绑定、参数渲染和嵌套包含文件仍在执行时解析，执行期失败不保证回滚。 |
| D25 · P1 CEL 缓存键冲突与容量不一致 | `pkg/util/expr.go:17–35,96–105,137–141`。拼接的变量名可与多变量签名相同，错误复用编译结果。容量判断、插入和清空计数分离，并发时可超过上限或少计。 | `58ae883`、`27c9fce` 使用带长度前缀的表达式和有序变量类型签名。缓存读写、清空和大小共用读写锁，容量固定为 5000。编译在锁外进行，同键竞争后复用已存程序。满容量时新键仍可执行，暂不缓存。 |
| D26 · P1 条件结果错误与额外分配 | `pkg/util/expr.go:44–94,154–161,201–231`。四次正则编译发生在每次求值前。字符串内的文本也被重写，列表和字典的成员测试被误转为字符串查找。嵌套字段与同名点路径变量的覆盖顺序取决于 map 遍历顺序。 | `27c9fce` 复用一次编译的匹配规则，跳过字面量和注释，仅将字符串变量的成员简写转换为子串查找。列表和字典使用 CEL 原生成员测试。冲突时优先采用嵌套字段，保留无冲突的点路径变量。 |
| D27 · P2 严格 JSON 解码重复 | `pkg/extension/store.go:643–663`、`pkg/extension/signature.go:372–392`。两处独立检查文件大小、重复键、未知字段和尾随内容，容易遗漏同步修改。 | `932abf5` 两条路径使用 `readJSONWithLimit`，各自保留原大小限制。 |

### 基准与验收

- Go 1.26.0，darwin/amd64。同一台机器执行 `go test ./pkg/util -run '^$' -bench '^BenchmarkEvaluateCondition_Cached$' -benchmem -count=3 -benchtime=400ms`。三轮中位耗时由 29,031 ns/op 降至 1,171 ns/op，分配量由 19,219 B/op 降至 512 B/op，分配次数由 187 降至 5。仅代表三个标量变量、缓存命中、无成员简写的单条条件。
- 修复前，`TestGojaExceptionIsolation` 在读取错误时触发 panic，`TestIncludePreflightPreservesHostState` 观察到变量、处理器和首个任务写入残留。`TestCELMembershipAndLiterals` 和 `TestCELNestedFieldPrecedence` 复现了字面量被改写、成员测试编译失败及点路径冲突。
- 本地 CLI 使用临时项目验证。错误任务项、错误处理器项和数字 `until` 各退出 2。`until: false` 配合 `retries: 1` 退出 1。忽略加载失败的动态角色后，原变量、列表成员、字典键、引号文本及子串断言全部通过，退出 0。
- Go 1.26.0 下，根模块的 `config`、`executor`、`pkg/plugin`、`pkg/extension`、`pkg/util`、`plugins`、`cmd`，以及 `sdk` 根包和 `plugin-sdk/fkplugin` 通过 `go test -race -count=1` 与 `go vet`。`plugin-sdk/protocol` 通过静态检查，无独立测试。任务列表、角色条件、动态包含预检查、Goja 异常、CEL 成员判断、同名字段与缓存并发专项通过 10 轮竞态检测。

<a id="target-input"></a>

## 主机选择、连接参数与区间展开

已完成。本轮基线为 `fedc36e`。问题位置均指修复前的代码。实现见 `2220605`、`3c25ace`。

| 编号与级别 | 位置、现象与影响 | 实施结果与兼容边界 |
| --- | --- | --- |
| D28 · P1 连接配置静默降级 | `config/config.go:309–330,366–487,772–776`。全局配置忽略 JSON 编解码错误，主机解析跳过错误类型。即使通过严格校验，字符串端口 `"2201"` 仍会变成 22，非法分组成员也会消失。 | `config/target_input.go` 按字段校验已知配置，错误标明路径且不输出凭据值。显式端口只接受 1 至 65535 的整数，省略时保留继承。连接池的显式时长必须为正。仍允许自定义扩展键、显式布尔假值和用空列表或 null 清除跳板机。 |
| D29 · P1 清单与预览选择不一致 | `config/inventory.go:260–319,480–546`、`config/config.go:490–509`、`sdk/runner.go:435–458`、`sdk/target_preview.go:46–53`。清单中的错误项被跳过。SDK 会用默认值替换错误的全局设置，并通过二次 YAML 编码将 22.0 转成整数。 | SDK 直接处理原始类型，目标预览和执行共用主机及 Play 选择字段解析。清单连接变量按来源报错。同一组内先合并组文件，再应用具体字段优先于 default_* 的规则。普通 `servers[].vars` 仍可保存应用自定义的 `port`。预览不加载角色或工作区变量文件。 |
| D30 · P1 区间展开不完整或失控 | `config/expander.go:11–55`、`config/config.go:626–643`、`config/inventory.go:325–421,444`。方括号区间会静默截断，横杠区间允许逆序、无效八位组及超大跨度。 | 单个方括号模式最多 5 层、合计 1000 项。清单内单个横杠 IPv4 区间最多 65536 个地址，支持完整 /16，拒绝前导零、逆序和越界。超限应拆分为多条。加载失败时不交付部分主机列表。公开函数 `ExpandInventoryHosts` 保持原签名，遇到非法区间返回 nil。上限按每个模式计算，未设整个清单的总量上限。 |

### 验收依据

- 在修复前复现了错误端口回退、混合分组丢项以及 SDK 预览和执行接受错误配置。修复后以本地 CLI 对 13 组输入分别执行 `validate` 与 `validate --strict`。每轮 10 组无效输入均退出 2，并返回字段路径。其余 3 组分别解析为 2201、65535 和默认值 22。未发起 SSH 连接。
- 目标校验、变量覆盖顺序及区间展开专项通过 10 轮竞态检测，SDK 预览与执行一致性专项通过 5 轮。覆盖最大整数端点、恰好 1000 项、跨网段、完整 /16、超限、逆序、无效输入和错误消息凭据保护。
- 使用 Go 1.26.0，根模块的 `config`、`executor`、`pkg/plugin`、`pkg/extension`、`pkg/util`、`plugins`、`cmd` 和 SDK 根包通过 `go test -race -count=1` 和 `go vet`。命令行及应用包均已构建，后者通过严格签名校验。

<a id="plugin-invocation-snapshot"></a>

## 插件参数快照与 Goja 编译复用

已完成。位置对应基线 `190b6d0`。实现和回归见 `60e061a`、`af68a2e`、`5a455e8` 与 `f6c9393`。

| 编号与级别 | 位置、现象与影响 | 实施结果与兼容边界 |
| --- | --- | --- |
| D31 · P1 校验和执行读取不同参数 | `executor/extension_task.go:35–47`、`pkg/extension/invocation.go:46–61`、`pkg/extension/runtime.go:182–197`、`pkg/extension/wasm_runtime.go:286–300`。预检、运行时校验及传给插件时分别序列化调用方的参数。自定义 JSON 编码器可以先返回字符串再返回布尔值，Goja 收到不符合 Schema 的值，Wasm 类型化插件在解码时失败。 | `Selected.Prepare` 在借用连接前生成并校验参数快照。`PreparedInvocation.Execute` 按次检查审批、上下文和 Host，Goja 与 Wasm 读取同一份已校验的 JSON。直接执行入口仍可使用。每次尝试各自准备参数，保留重试时的重新渲染。 |
| D32 · P1 缺少 Schema 时解引用空指针 | `pkg/extension/bundle.go:456–476`。手工组装的 `VerifiedBundle` 缺少已编译 Schema，普通校验和包含模板的草稿校验都可能触发 panic。 | 缺少 Schema 时两条路径都返回错误，执行前拒绝调用 Host。已验证的插件包格式和正常校验规则保持不变。 |
| D33 · P2 每次执行重复编译 | `pkg/extension/runtime.go:161–170,420–429`。每次调用都重新解析固定桥接脚本和入口源码，语法错误在预取事实之后才返回。 | 固定桥接脚本按进程编译一次。入口按文件名及源码 SHA-256 缓存最近使用的 8 个成功编译的程序。未命中时串行编译，排队可取消，命中无需等待编译。语法检查提前到预取事实之前。每次执行仍创建独立 VM、闭包、Host 和调用预算。 |

### 基准与验收

Go 1.26.0，darwin/amd64。基线 `6d909c6` 仅为 `190b6d0` 增加基准与测试。与改造后各执行五轮，取各指标中位数。用例重复执行同一插件，包含虚拟机初始化、参数校验和输出解码，无网络开销。分配量为每次调用累计分配的字节数。

| 用例 | 基线耗时 | 改造后耗时 | 基线分配量 | 改造后分配量 | 分配次数变化 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 字段读取和整数运算 | 370,367 ns | 175,719 ns | 152,179 B | 75,560 B | 2353 → 1085 |
| 32 项归一化、排序与汇总 | 897,036 ns | 493,592 ns | 305,370 B | 184,304 B | 5250 → 3278 |

```sh
GOTOOLCHAIN=go1.26.0 go test -run '^$' -bench '^BenchmarkGojaInvocation' -benchmem -benchtime=400ms -count=5 ./pkg/extension
GOTOOLCHAIN=go1.26.0 go test -race -count=10 -run 'Goja|Invocation|MissingPluginSchema' ./pkg/extension ./executor
```

- 修复前 `TestGojaUsesValidatedArguments` 与 `TestWasmSDKContract/validated_arguments` 均观察到两次编码。仅修运行时后，`TestExtensionInvocationLifecycle` 仍能观察到预检和执行各编码一次。接入快照后以上用例通过。Goja 与执行器专项通过 10 轮竞态检测，覆盖相同源码不同授权、并发执行、同键复用、淘汰、等待取消和失败后重试。
- 使用本地临时插件目录、临时信任库和回环 SSH 测试服务，依次完成 CLI 验证、安装、锁定、审批、严格校验和计划检查。普通执行与检查模式各调用插件 12 次，每次断言参数和模式，两轮各 24 次成功、零失败、零跳过。
- 根模块 `config`、`executor`、`pkg/plugin`、`pkg/extension`、`pkg/util`、`plugins`、`cmd`，以及 `sdk` 根包和 `plugin-sdk/fkplugin` 通过 `go test -race -count=1` 与 `go vet`。`plugin-sdk/protocol` 无独立用例，通过静态检查。macOS 构建和严格签名验证通过，Linux、Windows amd64 命令行交叉编译通过。
- 本节基线的 Goja 与宿主共用进程。后续的进程隔离和取消策略见[运行时与重建恢复](#runtime-recovery)。

<a id="runtime-recovery"></a>

## 运行时资源隔离、容器重建恢复与主机变量快照

2026-12-19 开发版已完成。以下行号以修复前的 `6451aa7` 为准，验收代码为 `a575315`。

| 问题 | 证据与影响 | 实现及边界 |
| --- | --- | --- |
| D34 · P1 脚本资源与宿主共用 | `pkg/extension/runtime.go:157–175` 在主进程编译和运行 Goja，调用栈与时限无法阻止堆增长。 `pkg/extension/wasm_runtime.go:35–46,63–68` 限制单实例线性内存，但并行实例数随任务数增长。 | `goja_process.go` 和 `goja_worker.go` 将编译和执行移到当前可执行文件的工作进程。进程空闲 30 秒回收，复用编译程序，每次新建 VM。父进程按次审核权限与 Host 额度，管道帧最大 2 MiB，输出仍限 1 MiB。Goja 和 Wasm 各有 4 个并发名额，等待计入时限。工作进程失败时不自动重放调用。 |
| D35 · P1 容器过早提交且中断后丢失上下文 | `pkg/plugin/container_recreate.go:26–51,83–121` 只在内存中持有临时名和两个 ID，确认进程运行就删除旧实例。 | `pkg/plugin/container_health.go` 轮询健康检查，每秒一次，最多等待 60 秒并服从任务取消。无检查时只确认运行态。 `pkg/plugin/container_recovery.go` 在创建前、取得候选 ID 后和健康确认后原子更新控制端记录。恢复先核对完整 ID、临时名与目标名，提交前尝试恢复旧容器，提交后再次验健康并清理备份。身份不明、记录异常或提交后健康未确认时保留记录并停止。 |
| D36 · P1 可变引用泄漏，单字段读取复制全清单 | `executor/facts.go:35–46`、`executor/play_run.go:194,218–225` 和 `pkg/plugin/vars.go:130–142,222` 以共享引用合入本机事实，首次取值构建完整清单，后续读取复用可变 map。 | 每个 Play 维护私有索引。单字段查找和简单单主机模板只复制需要的值，本机事实、全量视图、列表及嵌套对象在读取时隔离并重新过滤敏感值。一次全量读取中两个别名指向同一个副本。复杂表达式保留全量行为。 |

### 运维边界

- Goja 使用 96 MiB 的 Go 内存软目标。每 10 毫秒、发送 Host 请求前及返回结果前检查堆对象字节数，超过 128 MiB 退出工作进程。该值不限制操作系统驻留内存，突发分配可能越过阈值。运行环境需允许启动当前程序。进程间通信增加固定耗时，父进程分配统计不再包含子进程分配。
- 恢复记录在控制端 `$FLEETKITE_DATA_DIR/container-recovery`，默认根目录为 `~/.fleetkite`。按 SSH 连接地址、用户、引擎和名字加锁。标记包含容器 ID、临时名随机部分、原运行态及提交标志，不写入环境变量。要保留目录并使用相同连接身份。跨控制端、不同数据目录及旧版本留下的无记录备份需手动核对。检查模式跳过恢复。回滚只恢复容器名称和启停状态，无法撤销卷写入。
- 256 台主机依次初始化并读取一个字段的本地基准为 1.18 ms、约 611 KB。每台读取全清单为 123 ms、约 65 MB。明确请求全部主机数据的总体复制成本仍随主机数平方增长。

### 验收依据

- `TestGojaWorkerHeapLimit` 验证工作进程持有 130 MiB 数组时被终止，后续调用成功。工作进程、授权、调用配额与取消专项通过 3 轮竞态检测。CLI 与签名应用的工作进程分别连续验证 3 次参数、模式、独立全局变量和事实传输。
- `TestContainerReplacementRecovery` 在两种引擎的模拟 SSH 上覆盖创建回复丢失、改名、停止、切换、回滚、清理、名称冲突和 ID 不符。`TestContainerRecoveryLockAndCorruption` 验证等待取消和损坏记录无远端写入。容器专项通过 2 轮竞态检测。
- 在 Rocky Linux 10 临时克隆 `fleetkite-test-health-1219-1` 内安装 Podman 6.1.4，以本地最小镜像和测试 SSH 通道转发真实容器命令。停止旧容器后取消，下一次调用成功恢复。故障镜像触发回滚，健康镜像通过切换，再次执行返回 `ok`。实测发现并兼容 Podman 带双引号的容器缺失诊断。测试克隆已删除。Docker 仅做模拟 SSH 验证。
- `TestPlayHostvarsImmutableSameStoreCrossStoreExternalAndConcurrent` 和 `TestHostVarsSnapshotLookupAndTemplateFastPath` 覆盖可变值隔离、并发、延迟脱敏和按需读取。根模块七个核心包、SDK 和插件 SDK 的竞态测试及静态检查通过。macOS 打包和严格签名验证、Linux 和 Windows amd64 CLI 交叉编译、双语文档生产构建通过。

<a id="p2-modules-soak"></a>

## 配置与插件仓库职责拆分、持续负载和故障注入

基线为 `25616f6`，代码验收版本为 `b9df91a`。原位置均指基线。此次保留配置入口、授权时点、错误语义和磁盘格式。

| 项目 | 原位置与风险 | 实现与验收 |
| --- | --- | --- |
| D37 · P2 配置装配职责集中 | `config/config.go:231–837` 混合解析、角色合并、校验和执行策略，顶层与 Play 各自循环装配角色。 | `load.go` 读取和解析，`assemble.go` 按既有顺序应用默认值、加载变量、解析目标与路径，`role_loader.go` 统一加载角色。插件绑定、通用校验、主机默认值、批次计算分别见 `plugins.go`、`validation.go`、`server_policy.go`、`serial.go`。以上文件均位于 `config/`。 |
| D38 · P2 存储、授权与解析耦合 | `pkg/extension/store.go:216–710` 同时管理项目锁、审批、解析和持久化。授权查询有两条校验路径，批准和撤销各自加锁读写。 | `pkg/extension/` 下的 `store.go` 保留插件包管理，`project_lock.go` 管理版本固定，`resolver.go` 持有一次运行的快照，`trust.go` 统一授权检查与加锁更新，`persistence.go` 负责文件锁、严格解码和原子写入。批准先持有包锁再取授权锁。撤销不改变已有运行的快照。 |
| D39 · P2 缺少持续故障恢复验证 | `pkg/extension/goja_process.go:96–193` 与 `executor/conn_pool.go:99–211` 在请求中断时需要回收工作进程和连接名额。 | `TestGojaWorkerLostWriteReply` 在模拟写入后杀掉真实工作进程，检查写入仅发生一次、返回失败、进程已回收且同池下一次调用成功。`TestSSHLeaseDisconnectDuringCommand` 在本机 SSH 服务接收命令后断开 TCP，验证原命令失败、另一租约可用和原槽位重建，竞态检测连续通过 100 轮。 |

### 兼容验证与复跑方法

- Go 语法树对比确认配置包 63 项、插件扩展包 144 项公开声明不变。开发版 CLI 与上轮 `a575315` 对照，角色及区间展开、缺失角色、逆序区间、内联验证四例的输出和退出码一致。
- 用 `25616f6` 与 `b9df91a` 两份插件库交叉读写临时仓库。双方分别安装、固定并批准同一示例插件，另一方读回授权根并撤销，原版本仍可验证配置且拒绝执行。损坏的授权文件在批准和撤销失败后保持逐字节不变。
- `TestGojaWorkerSoak` 默认执行一批，调用数为工作池容量的两倍。指定时长后持续运行，每 512 次调用注入一次取消和一次宿主错误。逐次核对状态隔离，每批检查名额归还和空闲数上限，停止负载后等待生产空闲定时器清空池。长测需要额外留出回收和构建时间。

```sh
GOTOOLCHAIN=go1.26.0 FLEETKITE_TEST_GOJA_SOAK=3m go test -race -v -timeout 6m -count=1 -run '^TestGojaWorkerSoak$' ./pkg/extension
GOTOOLCHAIN=go1.26.0 go test -race -count=100 -timeout 2m -run '^TestSSHLeaseDisconnectDuringCommand$' ./executor
```

### 验收结果

2026-12-19 已完成开发版验收。合入后在竞态检测下持续 3 分钟，4 个工作槽、每批 8 个调用，共 54,848 次，成功 54,632 次，预期取消和宿主错误各 108 次。恢复探针成功，空闲池约 30 秒后清空。七个核心包、SDK 和插件 SDK 的测试与静态检查通过。长测使用本机进程与模拟宿主，未覆盖跨日运行或真实远端持续负载。

<a id="runner-policy-metrics"></a>

## 执行器脱敏隔离、异常终态与运行指标

基线 `dbff756`，代码版本 `4e49106`。原位置均指基线。

| 项目 | 原因与位置 | 开发版行为 |
| --- | --- | --- |
| D40 · P1 配置间脱敏规则污染 | `config/assemble.go:20–22` 在装配剧本时向进程全局追加规则，`executor/runner.go:79–89` 将敏感值写入调用方日志器。 | 配置加载无全局注册副作用。每个执行器在创建时合并默认规则和本配置，主机变量、事实过滤、字典循环、普通与异步动作、外置插件和补偿使用同一快照。父日志器仍遮蔽子执行器发现的值，新执行器只继承父级显式登记的值。 |
| D41 · P1 条件错误重放与错误状态不一致 | `executor/action_result.go:51–56` 在条件求值前写入注册变量，求值失败后未刷新。`executor/retry_logic.go:37–53` 会重试部分条件错误，等待中断时还可能残留上次的成功状态。`executor/compensation.go:44–45` 只复制顶层绑定。 | 三种结果条件求值异常均返回失败，保留动作数据并更新注册消息，不为此重试。合法条件未满足仍可重试。等待取消或最终尝试没有结果时恢复原绑定。补偿使用登记时的嵌套变量副本。已经发生的远端改动不会因表达式失败自动撤销。 |
| D42 · P2 缺少执行过程指标 | `executor/runner.go:15–42` 在结束后释放运行态，`executor/conn_pool.go:292–323` 只统计现存连接，`pkg/util/expr.go:17–36` 只提供缓存大小。 | 新增 `TaskRunner.Metrics()`、`SSHConnectionPool.Metrics()`、`util.CELCacheStats()` 和调试日志。保留 `GetStats()` 以及 JSON 报告 v2。 |

### 指标口径与集成约定

- 进度回调可读取 `runner.Metrics()` 值副本。运行结束后保留最后统计，下一次成功进入运行流程时重置。重叠请求返回 `ErrRunnerBusy`，不重置正在执行的计数。任务终态与 `Summary().Tasks` 使用同一计数器。
- `Attempts` 统计动作分发，包含重试、异步分发和补偿。条件跳过、控制结构以及只接收共享结果的主机不增加尝试数。`Retries` 仅计实际开始的后续尝试。`AttemptDuration` 为已结束尝试的累计耗时，不含重试间等待。`PeakInFlight` 记录同时分发的峰值。
- SSH 峰值为已借出连接数与在途拨号数之和。复用、拨号、失败、容量耗尽和拨号累计耗时在连接池关闭后保留。CEL 命中和未命中按进程累计，清空缓存时归零，并发首次查找和编译失败也可产生未命中。
- `fleetkite run --config playbook.yml --level debug` 输出 `RUN_METRICS` 和 `CEL_CACHE`，不附加主机名、剧本名、表达式或参数。外部 Go 调用方可以用 `runner.Redact(text)` 应用当前执行器的规则。旧的 `plugin.ConfigureSensitiveKeys` 仍用于显式修改进程默认值，不再由剧本调用。

### 验收结果

2026-12-19 已完成开发版验收。八个核心包、SDK 和插件 SDK 的竞态测试与静态检查通过。父日志器脱敏和同级执行器隔离专项通过 5 轮竞态检测。macOS 开发版 CLI 在本地剧本中依次完成动作、遇到条件求值错误、执行一次补偿，退出码为 1，记录 3 次尝试和 0 次重试。调试日志和 JSON 均未出现测试敏感值。双语指南与官网 CLI、剧本、变量共 6 个页面已同步，生产构建和内容检查通过。应用严格签名验证通过。本轮未开展长时间稳定性测试。

<a id="extension-write-retries"></a>

## 外置插件写入与重试、运行资源回收

基线 `129a43a`。开发版实现和双语说明见 `7e59490`。以下约定面向核心执行器，未增加插件权限、清单字段或 SDK 线协议字段。

| 编号 | 行为与边界 | 验收 |
| --- | --- | --- |
| D43 · P1 写入后重放 | 宿主记录已执行的写入和无法确认结果的写入。外置插件带 `until` 执行报错时，若存在其中一种记录，以 `extensionWriteError` 终止重试。脚本异常和写入后的 `failed_when` 失败同样终止，不能用 `ignore_errors` 允许重放。检查模式预演和无写入的普通错误保留原规则。 | `TestExtensionRetryContract`、`TestExtensionPostStopsAfterWriteFailure`、`TestExtensionWriteFailureBoundaries`。本地服务收到 POST 后断开连接，以及返回 202 后脚本抛错，配置三次尝试时各只收到一次。 |
| D44 · P1 注册变量 | 重试中发生引擎错误且有结果时，写入失败状态与脱敏后的消息、差异，保留动作数据。父上下文取消或末次没有结果时恢复原绑定。保留无重试的单次执行超时不注册结果的契约。 | `TestEvaluateAttemptPublishesFailedEngineResultAcrossRetry`、`TestEvaluateAttemptEngineCancellationSemantics`、`TestExtensionInvocationLifecycle`。 |
| D45 · P1 工作进程地址空间 | Linux Goja 子进程启动时读取 `/proc/self/statm`，按第一列页数计算虚拟地址空间基线。将 `RLIMIT_AS` 软硬上限分别收紧到基线加 512 MiB，保留更低的限制。设置失败在执行脚本前退出。非 Linux 保留原有堆保护。 | 在 `fleetkite-test-noble` 临时目录运行 linux/amd64 测试程序，通过 `/proc/<pid>/limits` 确认子进程两项限制均为 1847648256 字节，父进程无限制且未改变。低继承限制、堆预算、进程复用、丢回执测试通过。数值随启动基线变化，不代表 RSS 限额。 |
| D46 · P2 多主机快照 | `VariablesFor` 对静态点路径模板内引用的主机去重，每台只执行一次 `Lookup`。动态键、混合表达式及普通 CEL 继续全量读取。 | `TestHostVarsSnapshotMultiHostTemplateFastPath`。256 主机、两个不同主机名、三处引用的准备基准各跑三轮。临时覆盖旧版 vars.go 并按旧版校验完整清单长度，分配量由 66344514 降为 1332733 B/op。此测量不包含远端执行。 |
| D47 · P2 日志脱敏值累积 | 共享父日志器时，创建执行器后可登记 `defer runner.ReleaseSecretScope()`，最后一次运行及错误报告完成后释放。CLI 和 SDK 已接入。父级显式值、其他活跃作用域的同值、未释放的嵌套作用域仍受保护。释放后的执行器保留自身脱敏能力。 | `TestRunnerReleaseSecretScope`、`TestReleaseSecretScopeConcurrent`、`TestReleaseSecretScopeClearsBackingArray`。父级列表批量压缩并清除数组尾部引用。 |

**使用限制**　写入结果不明时的规则见下节。已确认成功的写入执行后若 `until` 仍为假，执行器会按配置再次运行整个动作。非幂等写入应与状态查询分成两个任务。没有跨进程去重或自动撤销已发生写入的保证。Linux 进程限制只适用于 Goja 工作进程。

**验收范围**　Go 1.26.0 下完成八个核心包、SDK 和插件 SDK 的竞态测试和静态检查。Node 26 完成双语官网构建，核对两种语言的 playbook 和 external-plugins 产物。macOS CLI 和应用构建通过，应用通过严格签名验证。未重启长时间稳定性测试。

<a id="write-outcomes-and-hostvars"></a>

## 写入结果、按需读取与插件运行指标

基线 `64f99bc`，开发版核心提交 `23040d4`。本轮沿用现有任务配置、JSON 报告和外置插件线协议。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D48 · P1 外置写入 | 使用宿主记录的 `WriteOutcome`。写入后出错立即停止。即使外置脚本把非 2xx 响应处理成成功，若写入结果不明且 `until` 为假，也返回 `actionWriteError` 并发布失败状态。未设置条件或已满足时保留脚本成功结果。 | `TestExtensionPostStopsAfterWriteFailure` 通过真实 Goja、本地 SSH 测试服务与 HTTP 接收端复现。设置三次尝试，处理 503 且条件不满足的 POST 从三次降到一次。丢失响应、脚本抛错、条件满足及无条件均各收到一次。 |
| D49 · P1 内置动作 | 新增可选接口 `WriteAwarePlugin`，保持 `Plugin.Execute` 兼容。内置 `http` 在调用 HTTP 客户端前标记写入结果待确认，收到 2xx 后标记已执行。状态码白名单独立于写入证据。 | `TestBuiltinHTTPRetryBoundary` 覆盖 POST 断流、PATCH 503、DELETE 接受 503、PUT 成功后解析失败，均仅请求一次。GET 遇到 503 后仍可重试成功。 |
| D50 · P1 动作参数 | 内置动作、外置动作、异步 shell 以及动态角色参数共用静态模板主机选择。参数和提权字段去重，动态引用、已激活快照以及需要二次解析的 debug 保留完整读取。 | `TestPrepareBuiltinArgsHostVarsLazyLoading` 和 `TestActionVariablesForArgsOverrideAndEager` 验证按需加载、显式覆盖及敏感值扫描。 |
| D51 · P2 CEL | `when`、`failed_when`、`changed_when`、`until` 通过 CEL 语法树识别静态主机。点路径保留可能含点的主机名前缀。动态索引、整表、绝对名称、超过 16 段的点路径与解析失败回退完整读取。 | `TestHostVarsConditionReadPaths` 检查四处调用。`TestVariablesForCELEquivalence` 对照全量求值，涵盖 IP、带点别名、作用域和成员测试。 |
| D52 · P2 运行指标 | `RuntimeMetricsSnapshot` 在同一个锁下读取 Goja 与 Wasm 的执行数、在途、失败和限制退出计数。排队取消不计数。完成运行时仅调试日志输出 `PLUGIN_RUNTIME scope=process`。 | `TestRuntimeMetrics` 系列验证两个运行时并发执行和取消。`TestDebugMetricsStayOutOfJSON` 验证输出位置。在 `fleetkite-test-noble` 运行 Goja 指标、堆预算退出及限制继承测试，子进程地址空间软硬上限均为 1848549376 字节，父进程保持无限制。 |

**性能复核**　使用 Go 1.26.0 在 darwin/amd64 运行 `BenchmarkActionInputHostvars256/literal-multi-dedup`，每轮为 256 台主机准备 debug 参数，三处引用涉及两台主机。通过 Go overlay 切换基线版本的 `executor/builtin_task.go` 与现实现，各跑三次，参数 `-benchmem -benchtime=250ms -count=3`。分配量中位数由 179396248 降至 1783925 B/op。基准包含参数渲染与脱敏，不包含远端执行或主机初始化。

**适用范围**　`http` 以调用客户端为保守边界，连接建立期间的错误也可能阻止重试。其他未声明写入结果的内置动作仍按原有规则重试。已确认写入成功且条件仍为假时，仍会重复整个动作。非幂等写入应单次执行并另设只读查询。平台策略开关只描述构建目标，设置失败计数不代表物理内存耗尽次数。

<a id="builtin-retry-boundaries"></a>

## 内置插件重试与写入回执

基线 `7bfddb4`，开发版核心提交 `a40b87f`。沿用 `WriteAwarePlugin`、现有任务参数和报告格式。各插件按单次调用收集证据，`WriteOutcome.Merge` 保留多步操作中已经确认的写入和后续无法确认的写入。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D53 · 同步 Shell | 建会话或交互初始化失败时无写入证据。丢失退出状态、信号终止或交互命令发出后无法确认退出时，禁止自动重放。普通命令收到明确的非零退出码时保留重试。 | `TestShellWriteOutcome` 系列覆盖本地、SSH、密码 su 与提示符。模拟端等待客户端应答后再返回启动标记。 |
| D54 · 容器 | Docker 和 Podman 按变更命令记录结果。检查、未变和纯查询不计入。重建、恢复或回滚不会抹掉先前写入。 | `TestContainerWriteOutcomeBasics`、`TestContainerWriteOutcomeRecreateAndRecovery` 覆盖会话、丢回执、回滚与提交后清理。 |
| D55 · 单文件 | `transfer_file` 以最终替换为提交点。SFTP 单文件仅在明确返回不支持 POSIX 重命名时回退。提权写入区分会话创建失败和已发出命令。 | `TestTransferFileWithOutcome_AppliedAndDroppedReplyNoSecondRename` 让回环服务端真实替换临时目录内的文件再丢弃应答，核对文件内容、一次 POSIX 重命名和零次普通重命名。 |
| D56 · 递归传输 | 分成员记录写入，已提交的成员不会因后续失败被漏记。压缩流仅有整体回执，发送后失败按结果不明处理。 | `TestTransferPrivilegedDirectoryWriteOutcomes`、`TestStreamDirectoryWriteOutcomes`、`TestPrivilegedWriteBeforeDispatch` 和 `TestPrivilegedDirectoryInvalidReceipt` 覆盖部分提交、预检、截断和无效回执。 |
| D57 · 下载与模板 | `get_url` 区分准备失败、替换结果不明、替换后属性设置失败。`template` 保留替换成功的证据，后续设置权限失败不能触发重放。 | `TestGetUrlPlugin_WriteOutcome_RemoteShellPhases` 以本地命令桩覆盖退出码冲突。`TestTemplateWriteRejectedAfterCommit` 验证目标内容、条件拒绝和独立重跑未变。 |

**执行器验收**　`TestBuiltinWriteRetryLostReceipt` 使用真实注册表和回环 SSH，对六个插件配置三次尝试、`until: false`、`failed_when: false` 和 `ignore_errors: true`。丢失回执的命令均只调用一次，注册变量更新为失败且不通知处理器。与单文件丢回执测试一起在竞态检测下连续通过十轮。`TestBuiltinWriteRetryPolling` 验证普通命令返回明确非零退出码和容器查询失败仍可重试。另在 Ubuntu 测试机 `fleetkite-test-noble` 临时目录运行专项测试，覆盖 Linux 压缩流截断。容器命令均由模拟 SSH 处理。

**使用边界**　确认成功但 `until` 条件仍为假时，仍可能重复动作。Shell 的明确退出码无法证明命令没有副作用。非幂等写入应单独执行，另设只读查询。异步 Shell 的启动与恢复流程不变。单文件临时文件和父目录准备不计作最终文件提交。未运行长稳测试。

<a id="management-retry-boundaries"></a>

## 管理类插件写入与重试

基线 `45aabc7`，开发版核心提交 `2817c34`。检查模式、未发生变更、纯查询和写前建会话失败不提供写入证据。变更命令开始执行后返回非零状态或丢失回执时，按结果不明处理。组合命令可能只完成了一部分，执行器不推断已完成的步骤。多个独立命令分别累计结果。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D58 · 软件包 | `apt`、`yum`、`dnf` 发出刷新及安装或卸载命令后报错时停止重试。 | `TestPackageMutationDispatch` 和 `TestPackageStateAndQueryRegression` 覆盖写前失败、无变更、预览、非零退出和丢回执。 |
| D59 · 服务 | `service` 的组合命令失败时不重放。`systemd` 的 `daemon-reload` 成功后再查询失败仍保留已写入标记。 | `TestServiceWriteOutcome` 检查命令顺序和多步写入并集。 |
| D60 · 用户 | `user` 通过 `getent` 查询账户，仅在退出码为 2 且无输出时视为缺失。查询失败不改动账户。错误省略失败的命令和输出。 | `TestUserReadOnlyLookupScript` 在本地 shell 用命令桩验证实际查询。`TestUserWriteOutcomePartial` 检查失败回执、脱敏和前一步写入。 |
| D61 · 文件 | `file` 区分路径检测未匹配和探测异常，拒绝无效属性回执。提权操作区分预览与实际变更。本地递归建目录失败可能已创建部分路径。 | `TestFileWriteOutcome`、`TestFileWritePrivilegedReceipt`、`TestFileWriteLocal` 覆盖三条路径。 |
| D62 · Git | `git` 累计 clone、fetch、checkout 回执。即使工作区版本未变，成功的 fetch 也可能已更新远端跟踪引用。 | `TestGitPluginWriteOutcome` 检查正常结果、查询失败、部分完成、丢回执和凭据脱敏。 |

**执行器验收**　`TestBuiltinWriteRetryLostReceipt` 扩展至 14 个插件，每个插件的变更命令仅发出一次。`TestBuiltinWriteRetryAfterConfirmedStep` 核对服务重载和 Git 拉取后的查询错误。两项在竞态检测下连续通过 10 轮。`TestBuiltinWriteRetryPolling` 确认软件包与文件的首次只读探测丢回执后仍可重试。Ubuntu 测试机上以回环 SSH、临时文件和命令桩复验，没有修改真实账户、服务或软件包。未执行长稳测试。

**使用边界**　此保护仅针对一次任务内的自动重试。变更成功而 `until` 仍为假时，执行器可以再次执行该动作。对重启等不可重复操作，请把写入和只读轮询拆成两个任务。

<a id="file-cron-retry-boundaries"></a>

## 文件和定时任务重试保护

基线 `b25b949`，开发版核心提交 `d571dbd`。在基线上，`lineinfile`、`cron` 和 `unarchive` 丢失回执时，配置三次尝试会发出三次目标变更。现在执行器收到 `WriteOutcome` 后，已写入再报错或无法确认变更结果时停止重试。只读失败、预览、单文件暂存失败均不算目标写入。同一次外置插件调用中，先前的写入记录会保留。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D63 · 行编辑 | 远程探测异常时停止。读取时排除标准错误。本地或提权备份成功后替换失败仍记作已写入。普通远程组合命令失败时无法区分已完成步骤，按结果不明处理。 | `TestLineInFileWriteOutcome`、`TestLineInFileLocalWriteOutcome`、`TestLineInFilePrivilegedWriteOutcome` |
| D64 · 定时任务 | 分开读取标准输出和诊断。读取失败时仅接受退出码 1、空输出且诊断为目标用户的单行 `no crontab for USER`。发出提交命令后丢失回执不重放。 | `TestCronWriteOutcomes`、`TestCronPreWriteFailuresLeaveNoWriteOutcome` |
| D65 · 解压 | `creates` 仅接受空输出及状态 0 或 1。上传失败不执行解压。本地逐项累计已落地的目录和文件，远程组合命令失败不推断完成进度。 | `TestUnarchiveWriteOutcomeRemote`、`TestUnarchiveWriteOutcomeLocal` |
| D66 · 外置文件 | `fs.mkdir`、`fs.absent`、`fs.symlink` 须收到完整的 `changed` 或 `unchanged` 单行回执。`fs.write`、`archive.extract` 与提权 `text.ensure` 区分建会话失败与写命令发出后失败。普通 `text.ensure` 以 SFTP 重命名为提交点。 | `TestExtensionManageFileReceiptsAndOutcomes`、`TestExtensionFileDispatch`、`TestExtensionTextSFTPCommit` |

**执行器验收**　`TestBuiltinWriteRetryLostReceipt` 覆盖 17 个插件，竞态检测下连续 10 轮验证目标变更各发出一次、失败状态写回注册变量且不通知处理器。`TestBuiltinWriteRetryPolling` 验证首次只读探测失败后可恢复。另在 Ubuntu 测试机 `fleetkite-test-noble` 临时目录复验回环 SSH、SFTP 和本地文件用例。未修改系统定时任务，未进行长稳测试。

**使用边界**　确认成功而 `until` 仍为假时，动作可以再次执行。失败不会自动撤销已解压的文件、备份或其他先前变更。对不宜重复的动作，应单独写入并通过只读任务轮询。

<a id="async-argument-boundaries"></a>

## 异步重试与插件参数校验

基线 `4129551`，开发版核心提交 `a37501a`。此前异步启动直接跳过普通重试和结果处理，轮询失败后注册变量还可能只记录启动成功。现在启动与查询分开配置，异步执行器在返回前一次性写入注册变量。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D67 · 异步控制 | 正值 `poll` 需要正值 `async`。异步 `shell` 拒绝 `until`、非零重试次数或延迟、结果条件和非空通知。动态包含预检失败时，前面的任务也不执行。 | `TestTaskExecutionControlValidation`、`TestIncludedAsyncRetryFailsBeforeFirstTask` |
| D68 · 回执与注册 | 两种轮询只接受 0 到 255 的规范十进制退出码，可带一个行尾 LF。内置轮询失败时保留已确认的作业信息，读不到输出时不添加 `stdout`。父上下文取消时保留原绑定。 | `TestParseAsyncExitStatus`、`TestAsyncPollFailureRegistration`、`TestAsyncPollingCancellationCleansUp`、`TestPlaybookAsyncStatusReadErrors` |
| D69 · 定时任务与行编辑 | 静态校验和执行共用参数解析。拒绝错误类型和显式空值。定时任务的字符串不接受回车、换行或 NUL。布尔开关与状态允许在静态阶段使用模板，执行时必须有效。 | `TestCronArgumentValidation`、`TestLineInFileArgumentValidation` |
| D70 · 解压来源 | `remote_src` 无效时，在本地路径解析前返回字段错误。无效参数不得触发目标写入。 | `TestUnarchiveOptionValidation`、`TestUnarchiveSourceRejectsInvalidRemoteFlag` |

**迁移**　使用 `poll: 0` 启动一次，在只读的 `async_status` 任务上设置 `until`、`retries` 和 `delay`。查询成功后另行检查 `rc`。后台命令退出码非零并不代表查询失败。

**验收**　macOS 下七组专项用例通过 10 轮竞态复测。在 Ubuntu 测试机 `fleetkite-test-noble` 的临时目录运行十组回环 SSH 和参数用例，全部通过。CLI 验证一份合法配置及五份错误配置，错误配置均返回退出码 2。未运行长稳测试。

<a id="plugin-argument-retries"></a>

## 插件参数校验与重试终止

基线 `a9522e9`，开发版核心提交 `8ed6ba1`。此前带 `until` 的任务在参数校验失败后仍会等待和重试。现在执行器按错误来源决定能否重试。插件执行后返回的普通错误即使含有相同文字，也继续遵守原有的重试和写入规则。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D71 · 参数预检 | 可选接口 `plugin.RenderedValidator` 在调用前检查渲染结果，旧插件沿用 `Validate`。内置参数、本地源路径解析、外置模板或参数结构校验失败时立即返回，原注册变量保持不变，不通知处理器。 | `TestInvalidRenderedArgumentsStopBeforeInvocation`、`TestArgumentRetryClassification`、`TestExtensionInvocationLifecycle` |
| D72 · 下载与检出 | `get_url` 和 `git` 校验 `force`。下载超时必须为正整数秒或相应十进制字符串。本地与远端都接受字符串映射或单行请求头。 | `TestGetUrlPlugin_OptionValidation`、`TestGetURLLocalHeaders`、`TestGitPluginArgumentValidation` |
| D73 · 账户和文件 | `user` 保留省略附加组和清空附加组的区别。组名、排除模式和模板分隔符列表拒绝非字符串元素。传输方向、递归、压缩、文件属性和模板引擎在文件操作前检查。 | `TestUserDefaultsGroupsAndNoInputMutation`、`TestPluginStringListsRejectCoercion`、`TestTransferArgumentValidation`、`TestTemplateExecuteRejectsInvalidArgsBeforeIO` |
| D74 · 离线校验 | 严格模式与内联模式接受经过静态校验且有执行前校验的布尔模板。未知参数和无效字面量仍会报错。 | `TestValidatePluginArgumentTypes` |

**验收**　普通、严格、内联三种模式各验证 5 份合法输入与 8 份非法输入。macOS 竞态检测与静态检查通过，Ubuntu 测试机 `fleetkite-test-noble` 临时目录内通过 14 组专项测试。远端写入使用模拟连接，未运行长稳测试。

<a id="plugin-preflight"></a>

## 文件、等待、断言和交互插件的执行前校验

基线 `23b54ef`，核心提交截至 `60e2e6c`。普通参数插值完成后，执行器调用可选的 `plugin.ArgumentPreparer` 处理插件特有的模板位置，再调用 `ValidateRendered`。预处理不得修改输入或执行外部操作。预处理和参数校验失败都沿用 D71 的终止语义。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D75 · 文件参数 | `file` 在访问文件前检查路径、状态及属性类型。`stat` 拒绝无效的 `follow`、`get_checksum`、`get_md5`，保留合法布尔模板。 | `TestFilePlugin_ArgsValidation`、`TestStatPlugin_InvalidArgsNoLeakZeroIO`、`TestValidatePluginArgumentTypes` |
| D76 · 等待条件 | `wait_for` 先校验端口、状态、正则和非负秒数，超时为 0 时只检查一轮。文件探测区分存在、不存在和回执异常，纯存在性探测不读取正文。缺少 SSH 转发客户端时不能判定端口已关闭。 | `TestWaitForPluginFileProbe`、`TestWaitForPluginMissingForwarder`、`TestWaitForPlugin_LocalPollingAndCancel` |
| D77 · 断言 | `assert.that` 接受非空白表达式字符串或由此组成的非空列表。`[]string` 和 `[]any` 均逐项校验并求值，错误类型不会触发类型断言崩溃。 | `TestAssertPlugin_StrictValidation`、`TestAssertPlugin_Execute_StringSliceAndStringBool` |
| D78 · 交互命令 | `expect` 在创建会话前渲染提示符键，拒绝重复键、非法正则、非字符串应答和非正超时。命令派发后缺少独立退出回执，失败或 `until` 未满足时停止重发。 | `TestInvalidRenderedArgumentsStopBeforeInvocation`、`TestExpectPlugin_ExecuteWithWriteOutcome`、`TestBuiltinWriteRetryLostReceipt/expect` |

**验收**　macOS 核心包和 SDK 竞态检测、静态检查通过。CLI 普通、严格、内联模式各验证 5 份合法和 8 份非法输入。Ubuntu 测试机 `fleetkite-test-noble` 临时目录内通过 41 组插件和 3 组执行器测试。SSH 写入使用回环模拟，未运行长稳测试。

<a id="builtin-contracts"></a>

## 内置插件参数契约与后台任务预检

基线 `42a2dd8`，开发版核心提交截至 `4b1b47b`。按真实注册表逐项检查，基线有 6 个插件缺少渲染后校验，另有 `http` 将小数秒截断。现在 27 个内置插件都实现了 `RenderedValidator`。第三方实现仍可使用原有 `Validate` 回退路径。

| 编号 | 执行约定 | 验收依据 |
| --- | --- | --- |
| D79 · 交互和后台命令 | `shell` 在派发前检查非空白命令、提示符正则和字符串回复。后台任务拒绝交互选项及需要密码应答的 `su`。渲染为空白的后台命令在拨号前失败。 | `TestShellArgs_InvalidRejectedWithoutIO`、`TestTaskExecutionControlValidation`、`TestAsyncShellPreflightBeforeDial` |
| D80 · 调试和失败条件 | `debug` 的错误参数不再触发全量输出，空参数仍可显示脱敏变量。`fail.args.when` 严格要求字符串，任务级条件保持原语义。 | `TestDebugArgsValidSemanticsAndMasking`、`TestFailArgsValidationRejectsInvalidInputs` |
| D81 · 数值边界 | 公共整数读取拒绝小数、非有限值和溢出。`http` 在请求前检查 1 到 600 整秒的超时和 1 到 100 项状态码，每项为 100 到 599。 | `TestIntegerArgumentsRejectTruncation`、`TestHTTPTimeoutValidation`、`TestHTTPStatusCodeValidation` |
| D82 · 作业和事实 | `async_status` 在查询前校验渲染后的作业 ID。`set_fact` 至少需要一个可写变量，`cacheable` 必须是有效布尔值。`setup` 只允许执行器的内部提权字段。 | `TestInvalidRenderedArgumentsStopBeforeInvocation`、`TestAsyncStatusArgsValidation`、`TestSetFactArgsValidation`、`TestSetupArgsValidation` |
| D83 · 注册表回归 | 在 `plugins/builtin_contract_test.go` 维护插件名、本地模式、检查模式、写入回执和非法输入样例。增删插件或改变能力时必须核对契约表。 | `TestBuiltinContractRegistryMatch`、`TestBuiltinContractCapabilitiesAndValidation`、`TestValidatePluginArgumentTypes` |

**验收**　macOS 核心包、SDK 与插件 SDK 的竞态检测及静态检查通过。Ubuntu 测试机 `fleetkite-test-noble` 临时目录内通过 24 组专项测试。CLI 普通、严格、内联模式各验证 10 份合法输入和 16 份非法输入。另用本地剧本验证正常运行、错误参数退出和非法渲染正则零重试，确认未创建命令目标文件。SSH 变更使用模拟连接，未运行长稳测试。
