# FleetKite Host API v1.5 与文件传输设计

范围对应 Gemini 讨论剩余的三个开发项。验收目标为 macOS 控制端和 Ubuntu 24.04、Rocky Linux 10 受控端。

## 提权文件操作

- 保留任务 `become` 和 `transfer_security.allowed_directories` 的入口。文件管线支持 `sudo` 切换到指定账户，以及系统允许时通过非交互 `su` 切换。`su` 密码输入依赖系统 PAM 和终端，文件管线拒绝该模式。密码式 `sudo` 到 root 沿用受控暂存，密码式 `sudo` 到其他账户要求可复用 sudo 时间戳。
- 远端用实际有效 UID 判断目录与文件权限。祖先仅允许 root 或执行账户所有的受控目录。继续禁止符号链接、目标硬链接和不受信任的共享可写目录。快照身份、目录锁及同目录原子替换继续适用。新文件由有效账户创建，未指定的现有属性保留。

## 递归压缩传输

- 保留完整预检、排除规则、条目/字节限制、重复执行和 `--check` 结果。`compression: gzip` 将计划变更的内容以 gzip 压缩 tar 流走单一 SSH 会话。归档成员由 Core 编号，原始路径来自单独的 NUL 分隔清单，所有路径仍由原有策略预检。远端在权限为 0700 的临时目录解包，并逐文件在目标父目录创建临时文件和原子提交。
- 默认 `compression: none` 使用逐文件传输。gzip 适合低带宽链路上的可压缩素材，压缩、远端解包与本地文件校验都有时间成本。密码式 sudo 使用 gzip 时需要系统允许复用认证时间戳。
- 预演和无变更立即返回。传输/解包失败时目标保持预检时的状态。应用阶段保留逐文件提交语义，失败时先前已提交的条目可能已生效。
- 对比单文件 SFTP 路径和压缩传输的耗时与传输体积。分别检查传输阶段和整个任务，避免把单阶段提升算成全程收益。

## 插件 Host API v1.5

- 新包以 `apiVersion: fleetkite.io/v1.5` 声明。v1 包及已有授权继续可用。项目锁继续固定版本和 SHA-256。新权限及各自的授权范围仅对本机同一插件摘要生效。
- `http.request` 通过 `host.http.request(alias, body?)` 访问操作者批准的固定 URL 和方法。默认使用控制端网络，可在审批中选择目标端 SSH 隧道。使用 HTTPS 或明确批准的字面量 loopback HTTP。禁止重定向和环境代理，限制请求和响应大小及超时。GET 和 HEAD 可预演，写方法在预演时返回 `skipped`。
- `cmd.query` 和 `cmd.change` 通过 `host.cmd.query(profile)` 和 `host.cmd.change(profile)` 调用 Core 固定的运维命令。内置 profile 包括磁盘、systemd 和防火墙操作。审批明确选择 profile，模板参数按各自声明解析。变更命令在预演时跳过，由 Core 统计结果。
- `text.ensure.become` 依赖 `text.ensure`。仍调用 `host.text.ensure({root,path,content})`。当任务使用提权时，必须命中授权的 SSH 主机、端口、登录用户、提权方法和有效用户，且目标位于项目传输白名单内。授权目录及其子目录必须预先存在、由有效用户拥有且权限为 0700。文件必须为同一用户拥有的普通文本。预演通过 Core 生成 diff 并禁止写入。
- CLI 接受本地作用域文件。桌面审批提供 HTTP 目标、固定命令和提权目录输入。SDK、CLI、桌面复用 Core 校验。MCP 的插件目录暴露 Manifest 权限元数据。批准的 HTTP URL 属于本机信任配置，运行记录不写入 URL。

### JavaScript 签名

```typescript
host.http.request(alias: string, body?: JSONValue, options?: {authorization?: string; pathSegment?: string; query?: Record<string,string>}): {statusCode: number, content?: string, skipped: boolean}
host.cmd.query(profile: 'disk-usage' | 'ufw-status' | 'firewalld-state'): {stdout?: string, skipped: boolean}
host.cmd.change(profile: 'systemd-daemon-reload' | 'ufw-allow-port' | 'firewalld-add-runtime-port', options?: {port: number; protocol: 'tcp' | 'udp'}): {stdout?: string, skipped: boolean}
host.text.ensure(request: {root: string, path: string, content: string}): {action: 'create' | 'update' | 'unchanged', applied: boolean}
```

Go 侧 `HostAPI15` 增加 `RequestHTTP(context.Context, string, json.RawMessage)` 和 `RunCommand(context.Context, string, string)`，调用均返回结构化结果和 `error`。提权文本沿用 `HostAPI.EnsureText`，Core 根据任务身份选择路径。HTTP、固定命令及扩展资源调用合计每任务最多 32 次。命令在剧本选中的目标执行，磁盘与 firewalld 查询用 SSH 登录账号，UFW 状态查询及变更命令遵守任务的 `become`。

## 扩展能力与用法

| 能力 | Goja 调用 | 本机作用域与执行规则 |
| --- | --- | --- |
| 文件读取 | `host.fs.stat({root,path})`、`host.fs.readText({root,path})` | `fs.read` 和 `textRoots`，路径要位于项目传输白名单内。父目录由执行用户拥有、权限为 `0700`，读取支持最多 256 KiB 的 UTF-8 文本。 |
| 文件变更 | `host.fs.mkdir({root,path})`、`host.fs.absent({root,path})`、`host.fs.symlink({root,path,target})`、`host.fs.write({root,path,content,validate})` | `fs.manage` 和相同的目录审批。提权还需 `fs.become`。目录逐级创建，删除只允许普通文件、链接本身或空目录，同作用域软链指向普通文件。 |
| 写前校验 | `validate: 'json'`、`'yaml'` 或 `'nginx-site'` | JSON/YAML 在控制端校验，预演也会执行。Nginx 需要 `cmd.validate` 与 `nginx-site` profile，提交前校验私有暂存候选文件。预演记录远端语法校验跳过。 |
| 服务 | `host.service.ensure({unit,action})` | `service.ensure`，按 `serviceUnits` 批准精确 unit 和动作。支持 `start`、`stop`、`enable`、`disable`、`restart`、`reload`。主机级 `daemon-reload` 另走固定 profile。 |
| TCP/TLS | `host.net.probe(alias)` | `net.probe`，`probeEndpoints` 定义 host、port、location、tls。TLS 可返回 `notAfter`、`issuer`、`san`。用 `verified` 判断证书链与名称是否可信，`reachable` 表示完成了所选连接或握手。预演可探测。 |
| 云 API | `host.http.request(alias, body, options)` | `httpEndpoints` 固定 URL 和方法。可选 `location`、`allowAuthorization`、`appendPathSegment` 和 `queryKeys`。从插件显式参数构造 Authorization，仅允许 HTTPS。支持 PUT、PATCH、DELETE，所有写方法在预演中省略。 |
| 仓库包 | `host.pkg.query(name)`、`host.pkg.ensure(name)` | 分别需要 `pkg.query`、`pkg.ensure`，`packages` 批准精确仓库包名。按目标选择 apt 或 dnf/yum。支持查询和安装，预演查询当前状态且不安装。 |
| 二进制产物 | `host.artifact.fetch(alias)`、`host.archive.extract({alias,member,root,path,executable})` | 首个方法需要 `artifact.fetch` 与 `artifactSources`，后者另需 `archive.extract` 和目录审批。下载到当次调用的 Core 内存并核对 SHA-256。ZIP、tar.gz 可以选择单个成员，raw 使用空成员名。Core 限制压缩与展开体积并拒绝越界路径、链接和特殊条目。可选 `redirectHosts` 最多允许三次跳转到获批 HTTPS 主机。 |
| 防火墙 | `host.cmd.query('ufw-status')`、`host.cmd.query('firewalld-state')`、`host.cmd.change(profile,{port,protocol})` | 在 `commandProfiles` 选择 `ufw-allow-port` 或 `firewalld-add-runtime-port`，在 `firewallPorts` 批准具体数字端口和 TCP/UDP。变更按任务 `become` 执行，预演跳过。firewalld profile 更新默认 zone 的运行时规则。 |

v1.5 的 `host.log.debug/info/warn(message)` 写入 CLI 和桌面实时进度，适用 `no_log` 与敏感值脱敏。`host.sleep(ms)` 接受 0 至 30,000 的整数，响应任务取消。`host.bundle.readAsset('assets/...')` 从参加摘要的包快照读取 UTF-8 文本。包限 64 个资产、单成员 512 KiB，总解压内容不超过 4 MiB。

`std` 是只读命名空间。支持 `codec.yaml/toml/ini.parse/stringify`、`codec.base64.encode/decode`、`template.render(source, data, {engine:'gotmpl'})`、`crypto.sha256(text)`、`crypto.hmacSha256(key,text)`、`crypto.bcrypt(password)`、`ops.semver.compare/satisfies`、`ops.net.parseCIDR/contains` 和 POSIX `ops.path.join/clean`。哈希和 HMAC 返回小写十六进制。bcrypt 固定默认成本，每任务最多 4 次。包内模板首版支持有界的单层 `range`、条件、字段和少量字符串助手。YAML 对象键为字符串且禁用 alias，INI 使用 section 到字符串键值的映射，TOML 序列化拒绝 null。这些转换生成新文本，注释和原始排版不会保留。

变更和跳过结果由 Core 汇总为 `host_operations`，同时保留原有任务状态。一个任务可以同时有 `would_change` 和 `skipped`。文本 diff 在生成前遮蔽已知敏感值，二进制 diff 显示 SHA-256。精确匹配针对已知输入字符串，`register` 中面向后续计算的数据遵循现有变量语义。

以下调用片段分别放入带相应权限和作用域的插件：

```js
const cert = host.net.probe('tls');
const status = host.pkg.query('nginx');
host.artifact.fetch('release');
host.archive.extract({
  alias: 'release', member: 'node_exporter-linux-amd64/node_exporter',
  root: 'tools', path: 'node_exporter', executable: true,
});
host.cmd.change('ufw-allow-port', { port: 8443, protocol: 'tcp' });
```

见 [可运行样例](../../examples/plugins/README.md#运维能力扩展样例完整-host-api)。

## 验收

验证 v1/v1.5 双版本安装、锁定及摘要升级重新授权，非法作用域和既有 v1 行为。检查 HTTP 预演、实际请求和重定向边界，固定命令的查询与预演，以及提权文本的预演、实际写入、幂等和拒绝越界。双 Linux 测试机验证普通与提权递归上传、多个有效账户、排除规则、重复执行、预演不落盘及断流清理。最后运行三个 Go 模块和前端的回归并构建 macOS 桌面端。

### 真机结果

- Ubuntu 24.04 和 Rocky Linux 10 均完成 8 项文件/目录预演和实际变更，重复执行为 0 项变更。检查了普通 SSH、`sudo` 到 root 和非 root、非交互 `su` 到非 root。验证了有效用户、权限、排除规则、空目录和保留无关文件。
- 两台测试机分别用临时受限账户和 `sudo` 的 `timestamp_type=ppid` 验证密码认证切换到 `nobody`，逐文件和 gzip 两种传输路径都通过。测试账号、策略和临时 SSH 服务已清理。
- 双机都验证了只读磁盘和 HTTP 查询、阻止 HTTP 重定向、实际 POST 与 systemd 重载、预演跳过这两项变更，以及拒绝未经批准的 HTTP 地址、命令用法、执行身份、符号链接、路径穿越和 `su` 密码模式。
- Linux 执行器测试用截断的 gzip 验证解包失败不会改变目的文件，且暂存目录会清理。macOS 构建与竞态测试覆盖 Core、SDK、Wails；前端测试使用新 CLI 验证剧本和插件表单。
- MCP `describe_plugin` 返回 v1.5 及各项权限元数据，只在本机授权编辑入口返回已批准的具体 HTTP URL。macOS amd64 桌面包完成构建和签名校验，插件权限页面的验证覆盖前端测试和 Wails 接口测试。

### v1.5 扩展回归

- `fleetkite-test-noble` 与 `fleetkite-test-rocky` 上验证配置和 ZIP 制品的预演、实际执行与重复执行。预演未创建目标目录、配置、二进制或软链。两个实际配置变更各发送一次本机测试 Webhook。另验证了目标端 TCP 隧道探测、已安装包版本和目标二进制摘要。
- 在独立克隆 `fleetkite-test-v15-nginx-1124` 安装 Nginx，将测试私有目录纳入 include。预演报告远端校验跳过，实际写入并重载后 loopback 返回 204，重复执行无变更。临时使校验器不可执行，验证失败保留原配置、清理暂存文件。测试目录与 include 已清理。同一克隆用批准的 `hello` 包验证 APT 预演不安装、实际安装和重复无变更，随后移除测试包。
- 本地回归覆盖 Goja 取消、只读资产与摘要、纯计算、TLS 证书元数据、HTTP 路径和写请求预演、固定端口约束，以及归档越界、重名和 SHA-256 不匹配。

### 目录传输对比

每轮从 macOS 上传 80 个 128 KiB 文件到新目录。局域网结果取三次执行器完整耗时的中位数，包含 SSH、预检和提交。随机负载和可压缩负载均为 10 MiB。带宽实验对控制端到 Ubuntu 的转发限速为 512,000 B/s，另测一轮可压缩负载。

| 受控端与负载 | 逐文件 | gzip |
| --- | ---: | ---: |
| Ubuntu，局域网，可压缩 | 0.91 s | 3.16 s |
| Rocky，局域网，可压缩 | 0.82 s | 2.61 s |
| Ubuntu，局域网，随机 | 0.83 s | 2.53 s |
| Rocky，局域网，随机 | 0.81 s | 2.85 s |
| Ubuntu，限速链路，可压缩 | 27.25 s | 4.00 s |

压缩流大小为 70,850 B（可压缩负载）和 10,535,740 B（随机负载），两者均不含 SSH 协议开销。gzip 带来的收益取决于数据可压缩性、上行带宽与受控端处理时间。默认保持逐文件传输，剧本可按场景显式启用 gzip。
