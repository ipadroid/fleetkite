# FleetKite 插件 v2.0 Wasm 运行时

v2.0 使用 wazero 运行 WASI Preview 1 模块。Go SDK 沿用 `fkplugin.ServeTyped`、`Host`、`Transport` Mock 和各客户端 API。Go 插件通过 `GOOS=wasip1 GOARCH=wasm` 构建一次，在 Linux、macOS 和 Windows 使用同一制品。领域 SDK 由插件自行携带，需要目标端资源时调用 Core 已批准的 Host 方法。 [Go WASI 支持](https://go.dev/blog/wasi) · [wazero](https://wazero.io/)

## 包与审批

- Manifest 使用 `apiVersion: fleetkite.io/v2`，`runtime: {type: wasm-wasi, entry: plugin.wasm}`。入口最大 32 MiB，其余文件沿用 4 MiB 内容上限和 v1.5 资产约束。插件包的项目锁和本机授权仍按确定性 SHA-256 绑定 Manifest、入口与其他成员。
- CLI、SDK 和桌面沿用现有 Manifest 元数据、审批和参数表单。权限和资源范围与 Goja 使用同一套 Core 校验。审批后才执行模块，批准的别名及匹配的任务身份决定实际可用的范围。
- v1/v1.5 保持 Goja。子进程运行时留待需要 CGO、系统库或无法编译至 WASI 的场景单独评审。

## 执行环境

- 同一控制端进程按已验证的包摘要缓存有限数量的编译模块。每个任务新建模块实例，退出后关闭实例。解释器作为首发引擎，桌面分发沿用现有代码签名配置。
- 每实例最多 128 MiB 线性内存，函数表也有独立上限。任务时限取剧本任务超时与 60 秒的较短者。取消会中断 guest 和受控 Host 调用。WASI 时钟、等待与随机数由 Core 提供，等待受任务取消约束。
- WASI 不提供控制端目录、环境变量、网络端点或可读 stdin。stdout 和 stderr 合计最多保留 64 KiB，作为诊断经现有 `no_log` 与脱敏规则。超限时用提示代替原文。

## 宿主 ABI

Wasm 使用 WASI command 形式，导出无参无返回的 `_start` 和名为 `memory` 的线性内存。通过 `fleetkite` 的四个导入调用 Core。JSON 载荷上限 1 MiB，请求、响应及输出相互独立。ABI 首版版本为字符串 `"1"`。

| 导入 | 用途 |
| --- | --- |
| `get_input() -> u32` | 准备输入缓冲并返回字节数。对象包含 `protocolVersion`、`approvedMethods`、`args`、`mode` 及任务截止时间。 |
| `host_call(ptr, len) -> u32` | 使用 `{method,params}` 同步调用一个经批准的 Host 方法，返回响应长度。可选 `deadline` 只能缩短任务时限。 |
| `host_read(ptr, len) -> u32` | 把待取的输入或 Host 响应复制到 guest 提供的线性内存，消费该缓冲。 |
| `set_output(ptr, len) -> u32` | 提交唯一的终态结果，返回 1 表示接受。 |

Host 响应和任务终态使用 `{result}` 或 `{error:{code,message}}`。0 表示 ABI 调用失败。错误内存范围、非法调用次序、越权、超限和 trap 均由 Core 判为任务错误。只有业务错误允许由剧本的 `failed_when` 或 `ignore_errors` 处理。

ABI 是同步回调，同一实例依次处理调用。SDK 保留并发可用的 Go 客户端接口，序列化每次 `host_call` 与配套的 `host_read`。不同任务的实例可以并行。Core 保留 v1.5 敏感 I/O 的 32 次子预算，并对任务全部 SDK 回调设 256 次上限。预演、diff、任务日志、补偿和目标资源访问继续走现有 Core 路径。

## 验收

- 以同一个 `plugin.wasm` 验证只读探针、受控配置写入和 `http.RoundTripper`。覆盖安装、锁定、摘要授权、方法审批、实际结果、`--check` 和 `--diff`。
- 验证任务取消、内存和载荷上限、直接宿主文件访问隔离、诊断脱敏以及 Goja 回归。对无法实跑的平台区分交叉编译和运行验证。


## 本轮验证记录

- 在 macOS 控制端用同一批 Wasm 包跑通了 `fleetkite-test-noble`（Ubuntu 24.04）和 `fleetkite-test-rocky`（Rocky Linux 10）。预演显示 JSON diff，未创建文件或发出 PATCH。实际写入、已批准的 PATCH、TCP 探测和 `no_log` 均通过。
- 在 Ubuntu 24.04 控制端用相同 Wasm 制品跑通了探针、预演、写入、幂等和 PATCH。SSH 使用临时 loopback 监听和临时凭据，测试结束后清理。
- Windows amd64 CLI 和 Wails 桌面端交叉编译通过。目录包与 ZIP 包的 SHA-256 一致。macOS 和 Linux 进行了运行验证。
