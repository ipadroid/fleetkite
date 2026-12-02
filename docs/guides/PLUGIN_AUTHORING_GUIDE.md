# FleetKite 外置插件从零开发与能力指南

> 本指南面向初次编写 FleetKite 外置插件的开发者，提供 **JavaScript 脚本插件（Goja 运行时）** 与 **Go / Wasm 编译插件（WASI 运行时）** 两条从零到可运行的自足教程，并基于真实核心实现（`pkg/extension/`、`executor/extension_*.go` 与 `plugin-sdk/`）按用途完整列出所有可用方法、输入输出、权限审批范围、执行位置与预演边界。

---

## 目录

- [1. 两种插件实现方式与选型指南](#1-两种插件实现方式与选型指南)
- [2. 教程一：从零编写 JavaScript 脚本插件（读探针场景）](#2-教程一从零编写-javascript-脚本插件读探针场景)
- [3. 教程二：从零编写 Go / Wasm 编译插件（写资源场景）](#3-教程二从零编写-go--wasm-编译插件写资源场景)
- [4. 外置插件能力与 API 完整参考（按用途组织）](#4-外置插件能力与-api-完整参考按用途组织)
- [5. 常见错误排查与安全发布清单](#5-常见错误排查与安全发布清单)

---

## 1. 两种插件实现方式与选型指南

FleetKite 的外置插件运行在控制端沙箱内，**不能**直接访问控制端本地文件系统、环境变量、任意网络端口或发起不受控的 SSH 命令；一切外部观测与变更都必须通过 Core 注入的受控宿主能力完成，并遵循统一的安全闭环：**包完整性校验（可选 Ed25519 签名）→ SHA-256 内容寻址安装 → 项目锁文件固定（`plugins.lock.json`）→ 本机权限与作用域审批（`trust.json`）**。

### 1.1 JavaScript（Goja）vs Go / Wasm（WASI）如何选择

| 对比维度 | JavaScript 脚本插件（Goja 运行时） | Go / Wasm 编译插件（WASI 运行时） |
| --- | --- | --- |
| **构建工具链** | **零构建依赖**：纯文本 `.js` 文件直接运行，无需编译器 | **需要 Go `1.25+`**：交叉编译为 `GOOS=wasip1 GOARCH=wasm` 的 `plugin.wasm` |
| **依赖生态** | ES5.1+ / 部分 ES6 语法（Goja 引擎）；无 Node.js API / `require`；纯运算依赖宿主注入的 `std.*` | 使用 **Go 标准库** + `github.com/ipadroid/fleetkite/plugin-sdk`；可引入能编译到 WASI 的纯 Go 依赖，依赖所需的文件或网络访问仍受沙箱限制，不支持 CGO |
| **类型与测试体验** | 动态类型，主要通过集成测试或 CLI `validate` / `run` 调试 | 强类型参数结构体，支持用 `fkplugin.NewHost` + 内存 `Transport` 跑标准 `go test` 单元测试 |
| **包体积上限** | 入口 `.js` 等单成员 `<= 512 KiB`；元数据与 `assets/` 总计 `<= 4 MiB` | `plugin.wasm <= 32 MiB`；其余元数据与 `assets/` 仍受 `512 KiB` / `4 MiB` 限制 |
| **调用模式** | 同步 JS 函数，通过注入参数 `host` 与全局只读 `std` 对象调用宿主 | WASI Preview 1 线性内存 + 4 个宿主 ABI 导入；SDK 封装为 `fkplugin.ServeTyped` 与 `*fkplugin.Host` |
| **HTTP 客户端体验** | `host.http.request(alias, body, options)` 直接传 JSON | 除 `host.HTTP().Request` 外，还提供标准 `http.RoundTripper` 适配器（可注入 `http.Client`） |
| **典型推荐场景** | 轻量 Webhook 通知、配置模板渲染、简单 API 对接、快速自定义巡检、团队内高频迭代脚本 | 复杂逻辑与状态处理、需严格编译期类型校验、复用 Go 领域逻辑或标准 `http.Client` 封装、离线跨平台单文件分发 |

> **选型建议**：如果你只想在几分钟内把一段巡检、配置拼装或 Webhook 调用封装成可复用任务，优先选择 **JavaScript 脚本插件**；如果插件参数结构复杂、需要编写大量单元测试、或团队习惯用 Go 维护长期资产，选择 **Go / Wasm 编译插件**。

### 1.2 `manifest.yaml` 中的 `apiVersion` 与 `runtime` 字段

`manifest.yaml` 必须声明真实的协议字段 `apiVersion` 与 `runtime`，Core 据此决定加载哪种沙箱以及注入哪些能力：

| `apiVersion` | `runtime.type` | `runtime.entry` | 开放的宿主能力范围 |
| --- | --- | --- | --- |
| `fleetkite.io/v1` | `goja` | `<name>.js`（根目录 `.js` 文件） | 仅基础 3 项：`host.facts`、`host.service.status`、`host.text.ensure`；**不支持** `assets/`、`host.log`、`host.sleep`、`host.bundle`、`std.*` 及扩展资源能力 |
| `fleetkite.io/v1.5` | `goja` | `<name>.js`（根目录 `.js` 文件） | **JavaScript 完整能力集**：全部权限能力 + `assets/` + `host.log` + `host.sleep` + `host.bundle.readAsset` + `std.*` |
| `fleetkite.io/v2` | `wasm-wasi` | 固定为 `plugin.wasm` | **Go / Wasm 完整能力集**：全部权限能力 + `assets/` + `host.log` + `host.sleep` + `host.bundle.readAsset` + `host.Std()` |

> [!NOTE]
> - 协议绑定是严格的：`fleetkite.io/v1` 与 `fleetkite.io/v1.5` 只接受 `runtime.type: goja`；`fleetkite.io/v2` 只接受 `runtime.type: wasm-wasi` 且 `runtime.entry` 必须字面等于 `plugin.wasm`。
> - 编写新的 JavaScript 插件时，建议直接使用 `apiVersion: fleetkite.io/v1.5`，以便使用 `host.log`、资源能力和 `std.*`。

---

## 2. 教程一：从零编写 JavaScript 脚本插件（读探针场景）

本教程从零创建一个名为 `acme/endpoint-probe` 的**只读网络探针插件**：它读取受控端基础系统事实，探测一个本机已审批的 TCP 或 TLS 端点，记录宿主进度日志，并将探测结果返回给剧本的 `register` 变量供后续 `assert` / `debug` 使用。

> 更多 JavaScript 实战样例请参见：[外部插件示例集](../../examples/plugins/README.md) 与 [JavaScript 运维插件编写手册](../../examples/plugins/host-api-cookbook.md)。

### 2.1 准备目录结构

假设你已经在仓库根目录构建好了 `fleetkite` CLI（`go build -o ./fleetkite ./cmd`），现在在任意安全临时目录或工作目录中创建**插件源码目录**和**测试项目目录**（插件源码与项目目录分开维护，模拟真实分发流程）：

```text
/tmp/fk-js-walkthrough/
├── fleetkite-data/              # 本机插件缓存与审批库（通过 FLEETKITE_DATA_DIR 指定，隔离真实环境）
├── acme-endpoint-probe/         # 【插件包目录】
│   ├── manifest.yaml            # 插件清单与参数 Schema
│   └── index.js                 # 插件入口脚本
└── project/                     # 【使用插件的剧本工作区】
    ├── scopes.json              # 本机审批作用域文件（不提交给插件作者，由运维审批时提供）
    ├── playbook.yml             # 调用该插件的剧本
    └── plugins.lock.json        # 执行 fleetkite plugins lock 后自动生成
```

创建目录：

```sh
mkdir -p /tmp/fk-js-walkthrough/{fleetkite-data,acme-endpoint-probe,project}
export FLEETKITE_DATA_DIR=/tmp/fk-js-walkthrough/fleetkite-data
```

### 2.2 编写 `manifest.yaml`

在 `/tmp/fk-js-walkthrough/acme-endpoint-probe/manifest.yaml` 写入以下内容：

```yaml
apiVersion: fleetkite.io/v1.5
kind: Plugin
id: acme/endpoint-probe
version: 0.1.0
title: 端点可达性与 TLS 探测
description: 读取受控端系统事实并探测已审批的 TCP/TLS 端点，返回可达性与证书校验信息。
runtime:
  type: goja
  entry: index.js
permissions:
  - facts.read
  - net.probe
argsSchema:
  $schema: http://json-schema.org/draft-07/schema#
  type: object
  additionalProperties: false
  required: [endpoint]
  properties:
    endpoint:
      type: string
      title: 端点别名
      description: 本机 scopes.json 中 probeEndpoints 已审批的别名。
      minLength: 1
    require_verified_tls:
      type: boolean
      title: 强制校验证书链
      description: 设为 true 时，若证书未通过校验则判定任务失败。
      default: false
examples:
  - name: 探测本地或内网服务端点
    args:
      endpoint: app_tls
      require_verified_tls: false
```

关键规则核对：
1. `manifest.yaml` 必须是单个 YAML 文档，且**不允许未知字段**。
2. `id` 必须为 `<publisher>/<name>`（小写字母、数字、内部连字符 `-`），例如 `acme/endpoint-probe`。
3. `argsSchema` 根必须是 `type: object` 且显式声明 `additionalProperties: false`；`default` 仅用于文档/表单提示，**Core 不会在运行时自动填充默认值**，插件代码必须自己处理可选参数的默认行为。
4. `examples` 至少包含 1 项，且其 `args` 会在 `verify` / `install` 时立刻用 `argsSchema` 校验。

### 2.3 编写完整最小源代码 `index.js`

在 `/tmp/fk-js-walkthrough/acme-endpoint-probe/index.js` 写入以下内容：

```javascript
module.exports = function run(host, args) {
  // 1. 输出进度日志（无需额外权限；消息 <= 4096 字节）
  host.log.info("Probing approved endpoint alias: " + args.endpoint);

  // 2. 读取 Core 在执行前预取的受控端事实快照（需声明 facts.read）
  const facts = host.facts || {};

  // 3. 调用受控网络探针（需声明 net.probe 并在本机审批 probeEndpoints）
  const probe = host.net.probe(args.endpoint);
  if (!probe.reachable) {
    throw new Error("Approved endpoint " + args.endpoint + " is unreachable");
  }

  // 4. 自行处理可选参数的默认值（Core 不自动注入 schema default）
  const requireVerified = args.require_verified_tls === true;
  if (requireVerified && !probe.verified) {
    throw new Error("TLS certificate verification failed for endpoint " + args.endpoint);
  }

  // 5. 返回结构化结果；data 中禁止出现 status / msg / diff / host_operations 保留键
  return {
    message:
      "Endpoint " +
      args.endpoint +
      " reachable (os=" +
      (facts.osId || "unknown") +
      ", verified=" +
      String(!!probe.verified) +
      ")",
    data: {
      endpoint: args.endpoint,
      os_id: facts.osId || "",
      arch: facts.architecture || "",
      reachable: !!probe.reachable,
      verified: !!probe.verified,
      not_after: probe.notAfter || "",
      issuer: probe.issuer || "",
      san: Array.isArray(probe.san) ? probe.san : [],
      check_mode: !!(host.mode && host.mode.check),
    },
  };
};
```

编写要点：
- 入口文件在严格模式下包装执行，必须将处理函数赋值给 `module.exports`。
- 不要尝试使用 `require()`、`process`、`fs` 或 `fetch`——Goja 沙箱中不存在这些全局对象。
- 若脚本抛出普通 `Error`，Core 会将其视作**业务错误**（`ScriptError`），允许剧本使用 `failed_when` 或 `ignore_errors` 接管；若触发未授权能力、参数越界或超时取消，则由 Core 直接拦截报错。

### 2.4 校验、打包（可选）、安装、锁定与本机审批

1. **离线校验插件包**（同时检查 Manifest、Schema、`examples` 与文件上限）：

```sh
./fleetkite plugins verify /tmp/fk-js-walkthrough/acme-endpoint-probe
```

预期输出类似：

```text
Verified acme/endpoint-probe@0.1.0
SHA-256: <64位小写十六进制摘要>
Publisher: unsigned
```

> 如需打包成离线 ZIP 分发（目录与等价 ZIP 会计算得到**完全一致**的 SHA-256 摘要）：
> ```sh
> (cd /tmp/fk-js-walkthrough/acme-endpoint-probe && zip -q /tmp/fk-js-walkthrough/acme-endpoint-probe.zip manifest.yaml index.js)
> ./fleetkite plugins verify /tmp/fk-js-walkthrough/acme-endpoint-probe.zip
> ```

2. **安装到本机内容寻址缓存**：

```sh
./fleetkite plugins install /tmp/fk-js-walkthrough/acme-endpoint-probe
./fleetkite plugins list
./fleetkite plugins show acme/endpoint-probe
```

3. **在项目目录锁定插件版本与 SHA-256 摘要**（生成 `project/plugins.lock.json`）：

```sh
./fleetkite plugins lock acme/endpoint-probe --project /tmp/fk-js-walkthrough/project
cat /tmp/fk-js-walkthrough/project/plugins.lock.json
```

4. **准备本机审批作用域 `scopes.json` 并批准授权**（写入 `$FLEETKITE_DATA_DIR/plugins/trust.json`）：

在 `/tmp/fk-js-walkthrough/project/scopes.json` 中写入要批准的具体端点（例如从控制端探测本机或目标回环端口；也可按需设 `"location": "target"` 从受控端经 SSH 隧道探测）：

```json
{
  "probeEndpoints": {
    "app_tls": {
      "host": "127.0.0.1",
      "port": 443,
      "location": "control",
      "tls": true
    }
  }
}
```

执行审批（交互式确认或附加 `--yes` 跳过确认提示）：

```sh
./fleetkite plugins trust acme/endpoint-probe \
  --scopes /tmp/fk-js-walkthrough/project/scopes.json \
  --yes
```

> [!IMPORTANT]
> `scopes.json` 是运维操作者本机审批输入，**不应**打包进插件包内。其中批准的 `probeEndpoints`、`httpEndpoints` 等资源作用域在插件升级产生新 SHA-256 后**不会自动继承**，必须重新核对并 `trust`。

### 2.5 编写剧本并调用

在 `/tmp/fk-js-walkthrough/project/playbook.yml` 写入调用剧本（将 `192.0.2.10`、SSH 用户与密钥路径替换为你的授权测试主机）：

```yaml
global:
  known_hosts_path: ~/.ssh/known_hosts

servers:
  - ip: 192.0.2.10
    port: 22
    user: ops
    key_path: ~/.ssh/id_ed25519

plays:
  - name: 外置 JS 探针演示
    hosts: all
    gather_facts: false
    tasks:
      - name: 探测已审批的 TLS 端点
        type: acme/endpoint-probe
        args:
          endpoint: app_tls
          require_verified_tls: false
        register: probe_out

      - name: 校验探针返回结构并打印信息
        type: assert
        args:
          that:
            - probe_out.status == "ok"
            - probe_out.reachable == true
          success_msg: "端点 {{ probe_out.endpoint }} 可达，系统为 {{ probe_out.os_id }}"

      - name: 输出完整 register 内容
        type: debug
        args:
          var: probe_out
```

先离线校验剧本与插件锁定及参数 Schema，再预演与执行：

```sh
# 离线校验与执行计划检视（不建立 SSH 连接）
./fleetkite validate --config /tmp/fk-js-walkthrough/project/playbook.yml --strict
./fleetkite inspect  --config /tmp/fk-js-walkthrough/project/playbook.yml

# 预演（net.probe 与 facts.read 在 --check 下均正常执行）
./fleetkite run --config /tmp/fk-js-walkthrough/project/playbook.yml --check

# 正式运行并输出 JSON 汇总
./fleetkite run --config /tmp/fk-js-walkthrough/project/playbook.yml --format json
```

### 2.6 预期输出与 `register` 引用规则

外置插件任务执行后，Core 会把插件返回对象中的 `message`、`data` 以及托管操作信息**直接展平**到 `register` 变量中（不存在 `probe_out.data.*` 嵌套）：

| `register` 访问路径 | 来源 | 本教程预期值示例 |
| --- | --- | --- |
| `probe_out.status` | Core 统一任务状态 | `"ok"`（本例只读无变更；若发生文件/服务变更则为 `"changed"`） |
| `probe_out.msg` | 插件返回的 `message`（经过脱敏，预演变更时带 `[check mode]` 前缀） | `"Endpoint app_tls reachable (os=ubuntu, verified=true)"` |
| `probe_out.endpoint` / `probe_out.os_id` / `probe_out.reachable` / `probe_out.verified` / `probe_out.not_after` / `probe_out.san` | 插件返回的 `data` 各字段 | 直接通过 `probe_out.<字段名>` 在模板 `{{ ... }}` 或 CEL 条件中访问 |
| `probe_out.host_operations` | Core 记录的写/跳过操作轨迹（`v1.5`/`v2` 且存在资源操作记录时出现） | 本例只有只读操作，故不生成该字段；写操作场景见教程二 |

### 2.7 迭代调试与常见错误

1. **修改代码后如何生效**：每次改动 `index.js` 或 `manifest.yaml`，内容 SHA-256 都会改变。开发循环固定为：
   ```sh
   ./fleetkite plugins install /tmp/fk-js-walkthrough/acme-endpoint-probe
   ./fleetkite plugins lock acme/endpoint-probe --project /tmp/fk-js-walkthrough/project
   ./fleetkite plugins trust acme/endpoint-probe --scopes /tmp/fk-js-walkthrough/project/scopes.json --yes
   ```
2. **排查参数 Schema 问题**：先用 `./fleetkite plugins show acme/endpoint-probe --format json` 核对导出的参数列表，再用 `./fleetkite validate --config ... --strict` 捕获参数拼写或类型错误。
3. **快速对比 JS 运行时常见错误**：
   - `Host method "host.net.probe" is not approved`：通常忘记在 `manifest.yaml` 的 `permissions` 中声明 `net.probe`，或安装新摘要后未重新 `plugins trust`。
   - `external plugins require connection: ssh`：将外置插件放在了 `connection: local` 下运行，当前引擎要求外置插件使用 `connection: ssh`。
   - `plugin output data uses reserved key "status"`：插件在 `return { data: { ... } }` 中使用了保留键名 `status`、`msg`、`diff` 或 `host_operations`。

---

## 3. 教程二：从零编写 Go / Wasm 编译插件（写资源场景）

本教程从零创建一个名为 `acme/app-config` 的**资源写入插件**：它使用 Go 强类型参数，先通过 `host.Log().Info(...)` 打点，再用 `host.FS().Write(...)` 将受控配置原子写入受控端获批目录（启用写前 `json` 校验），完整支持 `--check --diff` 预演、幂等检测与 `register` 审计。

> 更多 Go / Wasm 样例请参见：[Go / Wasm 插件 SDK](../../plugin-sdk/README.md) 以及 `plugin-sdk/examples/` 下的 [probe](../../plugin-sdk/examples/probe/main.go)、[config](../../plugin-sdk/examples/config/main.go) 和 [cloudapi](../../plugin-sdk/examples/cloudapi/main.go)。

### 3.1 环境依赖与完整目录结构

- **控制端构建工具**：Go `1.25+`（标准库已内置 `GOOS=wasip1 GOARCH=wasm` 目标，无需额外安装 TinyGo 或外部 Wasm 工具链）。
- **SDK 依赖**：`github.com/ipadroid/fleetkite/plugin-sdk` 是仓库内的独立 Go 模块，**仅依赖 Go 标准库**（零外部第三方包依赖）。

建议采用**源码与发布产物分离**或同一开发目录结构（注意：若直接从目录安装，Core 只会读取 `manifest.yaml`、`plugin.wasm`、可选 `README.md`/`LICENSE`/`signature.json` 与 `assets/**`，自动忽略 `go.mod`/`*.go`；但打包为 ZIP 时**绝对不能**把 `.go` 或 `go.mod` 打进 ZIP）：

```text
/tmp/fk-wasm-walkthrough/
├── fleetkite-data/              # 本机插件缓存与审批库（FLEETKITE_DATA_DIR）
├── acme-app-config/             # 【Go 源码工程目录】
│   ├── go.mod
│   ├── main.go
│   ├── main_test.go
│   ├── manifest.yaml
│   └── plugin.wasm              # 编译生成的 WASI Preview 1 模块
└── project/                     # 【使用插件的剧本工作区】
    ├── scopes.json              # 本机 textRoots 审批作用域
    ├── playbook.yml
    └── plugins.lock.json
```

创建目录（请把 `<REPO_ROOT>` 替换为你的 FleetKite 仓库绝对路径）：

```sh
mkdir -p /tmp/fk-wasm-walkthrough/{fleetkite-data,acme-app-config,project}
export FLEETKITE_DATA_DIR=/tmp/fk-wasm-walkthrough/fleetkite-data
```

### 3.2 编写 `go.mod` 与 `manifest.yaml`

1. `/tmp/fk-wasm-walkthrough/acme-app-config/go.mod`：

```go
module example.com/acme-app-config

go 1.25.0

require github.com/ipadroid/fleetkite/plugin-sdk v0.0.0

// 离线/本地开发时指向 FleetKite 仓库内的 plugin-sdk 目录
replace github.com/ipadroid/fleetkite/plugin-sdk => <REPO_ROOT>/plugin-sdk
```

2. `/tmp/fk-wasm-walkthrough/acme-app-config/manifest.yaml`：

```yaml
apiVersion: fleetkite.io/v2
kind: Plugin
id: acme/app-config
version: 0.1.0
title: 应用 JSON 配置原子写入
description: 渲染并校检应用 JSON 配置，安全写入受控端获批目录，支持预演与 Diff。
runtime:
  type: wasm-wasi
  entry: plugin.wasm
permissions:
  - fs.manage
argsSchema:
  $schema: http://json-schema.org/draft-07/schema#
  type: object
  additionalProperties: false
  required: [root, path, app_name, port]
  properties:
    root:
      type: string
      title: 目录别名
      description: scopes.json 中 textRoots 批准的目录别名。
      minLength: 1
    path:
      type: string
      title: 相对文件路径
      description: 相对于获批根目录的文件路径（不允许 .. 或绝对路径）。
      minLength: 1
    app_name:
      type: string
      title: 应用名称
      description: 写入配置的应用名称。
      minLength: 1
      maxLength: 64
    port:
      type: integer
      title: 监听端口
      description: 应用监听端口（1024-65535）。
      minimum: 1024
      maximum: 65535
examples:
  - name: 写入示例应用配置
    args:
      root: appconf
      path: service.json
      app_name: billing-api
      port: 8080
```

> [!IMPORTANT]
> 当 `apiVersion` 为 `fleetkite.io/v2` 时，`runtime.type` 必须为 `wasm-wasi`，且 `runtime.entry` 必须固定为 `plugin.wasm`。

### 3.3 编写完整最小源代码 `main.go`

在 `/tmp/fk-wasm-walkthrough/acme-app-config/main.go` 写入以下内容：

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type configArgs struct {
	Root    string `json:"root"`
	Path    string `json:"path"`
	AppName string `json:"app_name"`
	Port    int    `json:"port"`
}

type appConfigDoc struct {
	AppName string `json:"app_name"`
	Port    int    `json:"port"`
}

func run(ctx context.Context, host *fkplugin.Host, args configArgs) (fkplugin.Output, error) {
	if err := host.Log().Info("Rendering JSON config for %s (port=%d)", args.AppName, args.Port); err != nil {
		return fkplugin.Output{}, err
	}

	raw, err := json.MarshalIndent(appConfigDoc{
		AppName: args.AppName,
		Port:    args.Port,
	}, "", "  ")
	if err != nil {
		return fkplugin.Output{}, err
	}

	outcome, err := host.FS().Write(ctx, fkplugin.FSWriteRequest{
		Root:     args.Root,
		Path:     args.Path,
		Content:  string(raw) + "\n",
		Validate: "json",
	})
	if err != nil {
		return fkplugin.Output{}, err
	}

	return fkplugin.OK("Config "+string(outcome.Status)).WithData(map[string]any{
		"operation":   outcome.Status,
		"target_path": args.Path,
		"preview":     host.Mode().Check,
	}), nil
}

func main() {
	if err := fkplugin.ServeTyped(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

### 3.4 编写单元测试 `main_test.go` 并编译 `plugin.wasm`

在本地不启动 Wasm 运行时或 SSH 的情况下，直接用 `fkplugin.NewHost` 与内存 `Transport` 测试插件逻辑：

`/tmp/fk-wasm-walkthrough/acme-app-config/main_test.go`：

```go
package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type memTransport struct {
	call func(ctx context.Context, method string, params, out any) error
	logs []string
}

func (m *memTransport) CallHost(ctx context.Context, method string, params, out any) error {
	return m.call(ctx, method, params, out)
}

func (m *memTransport) NotifyHost(method string, params any) error {
	if method == "host.log" {
		raw, _ := json.Marshal(params)
		m.logs = append(m.logs, string(raw))
		return nil
	}
	return errors.New("unexpected notification: " + method)
}

func TestRunCheckModeWrite(t *testing.T) {
	tr := &memTransport{
		call: func(_ context.Context, method string, params, out any) error {
			if method != "host.fs.write" {
				t.Fatalf("unexpected method: %s", method)
			}
			req := params.(fkplugin.FSWriteRequest)
			if req.Root != "appconf" || req.Path != "service.json" || req.Validate != "json" {
				t.Fatalf("unexpected write request: %+v", req)
			}
			*out.(*fkplugin.OperationOutcome) = fkplugin.OperationOutcome{
				Capability: "fs.write",
				Status:     fkplugin.WouldChange,
			}
			return nil
		},
	}

	host := fkplugin.NewHost(
		fkplugin.RunMode{Check: true, Diff: true},
		[]string{"host.log", "host.fs.write"},
		tr,
	)
	out, err := run(t.Context(), host, configArgs{
		Root: "appconf", Path: "service.json", AppName: "billing-api", Port: 8080,
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out.Data["operation"] != fkplugin.WouldChange || out.Data["preview"] != true || len(tr.logs) != 1 {
		t.Fatalf("unexpected output: %+v, logs=%v", out, tr.logs)
	}
}
```

运行标准 Go 单元测试，并编译为 WASI Preview 1 模块（注意：若当前目录位于仓库外且存在父级 `go.work`，可附加 `GOWORK=off` 确保独立编译）：

```sh
cd /tmp/fk-wasm-walkthrough/acme-app-config
GOWORK=off go test -v ./...
GOWORK=off GOOS=wasip1 GOARCH=wasm go build -trimpath -o plugin.wasm .
```

> 如需打包成跨控制端平台（macOS / Linux / Windows）的离线分发 ZIP，**只**收入运行期成员：
> ```sh
> zip -q /tmp/fk-wasm-walkthrough/acme-app-config.zip manifest.yaml plugin.wasm
> ```

### 3.5 安装、锁定与本机作用域审批

1. 校验、安装与锁定：

```sh
./fleetkite plugins verify /tmp/fk-wasm-walkthrough/acme-app-config
./fleetkite plugins install /tmp/fk-wasm-walkthrough/acme-app-config
./fleetkite plugins lock acme/app-config --project /tmp/fk-wasm-walkthrough/project
```

2. 准备 `/tmp/fk-wasm-walkthrough/project/scopes.json`：

```json
{
  "textRoots": [
    {
      "target": { "address": "192.0.2.10", "port": 22, "user": "ops" },
      "roots": { "appconf": "/home/ops/acme-app-config" }
    }
  ]
}
```

> [!IMPORTANT]
> 涉及 `fs.read`、`fs.manage`、`text.ensure` 或 `archive.extract` 时，**必须同时满足两项前提**：
> 1. 受控端目标目录 `/home/ops/acme-app-config` 须预先存在，由对应用户拥有且权限为 `0700`（若使用 `become` 提权写入如 `/etc/acme`，则 `scopes.json` 中须增加 `"become": {"method": "sudo", "user": "root"}` 且 `manifest.yaml` 须声明 `fs.become`）。
> 2. 剧本 `global.transfer_security.allowed_directories` **必须**包含该根目录（或允许其上级路径），否则 `fs.*` 调用会被拒绝。

执行本机审批：

```sh
./fleetkite plugins trust acme/app-config \
  --scopes /tmp/fk-wasm-walkthrough/project/scopes.json \
  --yes
```

### 3.6 剧本调用、`--check --diff` 与 `register` 引用

在 `/tmp/fk-wasm-walkthrough/project/playbook.yml` 中写入：

```yaml
global:
  known_hosts_path: ~/.ssh/known_hosts
  transfer_security:
    allowed_directories:
      - /home/ops/acme-app-config

servers:
  - ip: 192.0.2.10
    port: 22
    user: ops
    key_path: ~/.ssh/id_ed25519

plays:
  - name: 部署应用 JSON 配置
    hosts: all
    gather_facts: false
    tasks:
      - name: 校验并原子写入应用配置
        type: acme/app-config
        args:
          root: appconf
          path: service.json
          app_name: billing-api
          port: 8080
        register: cfg_out

      - name: 输出托管操作轨迹
        type: debug
        args:
          var: cfg_out.host_operations
```

运行校验、预演差异与正式下发：

```sh
./fleetkite validate --config /tmp/fk-wasm-walkthrough/project/playbook.yml --strict
./fleetkite inspect  --config /tmp/fk-wasm-walkthrough/project/playbook.yml

# 1. 首次预演（不写受控端磁盘，显示统一 Diff 与 would_change）
./fleetkite run --config /tmp/fk-wasm-walkthrough/project/playbook.yml --check --diff

# 2. 首次正式执行（写入磁盘，status 为 changed）
./fleetkite run --config /tmp/fk-wasm-walkthrough/project/playbook.yml --diff

# 3. 再次执行（内容未变，返回 status: ok，operation: unchanged）
./fleetkite run --config /tmp/fk-wasm-walkthrough/project/playbook.yml --diff
```

各阶段 `cfg_out` 注册变量核心字段说明：

| 阶段 | `cfg_out.status` | `cfg_out.msg` | `cfg_out.operation` | `cfg_out.host_operations` | `cfg_out.diff` |
| --- | --- | --- | --- | --- | --- |
| 首次 `--check --diff` | `"changed"` | `"[check mode] Config would_change"` | `"would_change"` | `[{"capability":"fs.write","status":"would_change"}]` | 统一 Diff（`--- /dev/null` → `+++ b/service.json`） |
| 首次正式运行 | `"changed"` | `"Config applied"` | `"applied"` | `[{"capability":"fs.write","status":"applied"}]` | 同上 |
| 二次正式运行（幂等） | `"ok"` | `"Config unchanged"` | `"unchanged"` | `[{"capability":"fs.write","status":"unchanged"}]` | 无（空） |

### 3.7 迭代调试与常见错误

1. **为什么 Wasm 插件修改后需要重编 + 重装**：每次 `GOOS=wasip1 GOARCH=wasm go build` 都会改变 `plugin.wasm` 的字节摘要，因此必须重新 `install` → `lock` → `trust`。日常开发应先用 `go test` + `fkplugin.NewHost` 验证逻辑，再编译并进入集成验证。
2. **诊断输出（`stdout` / `stderr`）去向**：Wasm guest 向 `os.Stdout` / `os.Stderr` 打印的诊断文本会被 Core 收集进最多 `64 KiB` 的诊断缓冲，并在任务结束时以 `debug` 级别日志发出（超限会被截断提示）。正常业务日志请始终调用 `host.Log().Info(...)`，最终数据只通过返回值 `fkplugin.Output` 提交。
3. **常见 Wasm 错误**：
   - `Wasm plugin requires a WASI command entry point _start`：编译未使用 `GOOS=wasip1 GOARCH=wasm`（例如误用了 `js/wasm` 或没有 `func main()`）。
   - `Wasm plugin exceeded the Host call budget`：单次任务内总 `host_call` 次数（包含 `Log`、`Sleep`、`Std`、`FS` 等）超过了 `256` 次，或资源类能力超过了 `32` 次。
   - `plugin output uses a reserved data key`：在 `WithData` 中使用了保留键 `status`、`msg`、`diff` 或 `host_operations`。

---

## 4. 外置插件能力与 API 完整参考（按用途组织）

本节依据 `pkg/extension/`、`executor/extension_*.go` 与 `plugin-sdk/` 的真实实现，逐项列出所有可用宿主能力。

### 4.0 全局预算、运行边界与状态语义

在查阅具体能力前，请牢记以下由 Core 强制执行的硬性边界：

| 约束维度 | JavaScript（Goja 运行时） | Go / Wasm（WASI 运行时） |
| --- | --- | --- |
| **单任务超时** | `min(任务/CLI --timeout, 60s)` | `min(任务/CLI --timeout, 60s)` |
| **资源类能力调用上限** | 每任务最多 **32 次**（`fs.*`/`service.ensure`/`net.probe`/`pkg.*`/`artifact.fetch`/`archive.extract`/`cmd.*`/`http.request` 合计） | 同左，每任务最多 **32 次** |
| **辅助与总宿主调用预算** | `host.log` / `host.sleep` / `host.bundle.readAsset` / `std.*` 合计每任务最多 **256 次** | 全部 `host.*`（含资源类、日志、等待、资产、`host.std.*`）合计每任务最多 **256 次** |
| **内存与结构限制** | JS 调用栈深度 `512`；单次传递值 JSON 大小 `<= 1 MiB`；数值须在 JS 安全整数范围 | 线性内存上限 `128 MiB`（2048 页）；请求 / 响应 / 输出单帧 `<= 1 MiB`；诊断缓冲 `64 KiB`；模块缓存 LRU 最多 `8` 个 |
| **执行连接限制** | 仅支持 `connection: ssh`（`connection: local` 被拒绝） | 同左 |
| **保留返回键** | `data` 顶层禁止出现 `status`、`msg`、`diff`、`host_operations` | 同左 |

**错误与预演统一语义**：
- **Core 错误 vs 业务错误**：权限缺失、作用域不匹配、宿主调用越界、任务超时/取消由 Core 直接返回错误，**不会被 `failed_when` / `ignore_errors` 吞掉**；仅脚本抛出的异常或 Go 插件返回的普通错误 / `fkplugin.Fail(...)` 属于业务错误，可参与 `failed_when` / `ignore_errors`。
- **敏感信息脱敏**：`argsSchema` 中带 `x-sensitive: true` 或 `x-ui: { widget: "password" }` 的参数值，以及已批准的 `httpEndpoints[].url`、`artifactSources[].url` 与 `become.password`，都会自动加入 Core 脱敏器，在日志、错误与 `--diff` 中替换为脱敏掩码。
- **同任务预演状态传递**：在 `--check` 模式下，同一个插件调用内前面的 `text.ensure` / `fs.write` / `fs.mkdir` / `fs.absent` 会更新内存中的 `planned` 虚拟状态，后续 `fs.stat` / `fs.readText` 会优先读取该虚拟状态（不写磁盘）。

---

### 4.1 主机事实与系统状态探测

#### 1) 读取主机只读事实（`facts.read`）

- **JS 调用（`v1` / `v1.5`）**：`host.facts`（**注意：是冻结属性对象，不是函数**）
- **Wasm SDK 调用（`v2`）**：`host.Facts(ctx context.Context) (fkplugin.HostFacts, error)`（底层 `host.facts`；SDK 内置单任务并发合并与缓存）
- **输出结构**：`{ osId?: string, osVersionId?: string, architecture?: string, serviceManager?: string }`（Go 结构体字段 `OSID`、`OSVersionID`、`Architecture`、`ServiceManager`）
- **权限与作用域**：需 `manifest.yaml` 声明 `facts.read`；**无需**在 `scopes.json` 配置额外作用域。
- **执行位置**：**受控端（Target via SSH）**，读取 `/etc/os-release`、`uname -m` 与 `/run/systemd/system`。
- **Check / Diff / 副作用**：纯只读，`--check` 照常执行，无副作用。
- **适用场景**：根据发行版（`ubuntu`/`rocky`）或架构（`x86_64`/`aarch64`）选择不同软件包名、制品别名或校验系统环境。

#### 2) 查询 systemd 服务状态（`service.status`）

- **JS 调用（`v1` / `v1.5`）**：`host.service.status(unit)`
- **Wasm SDK 调用（`v2`）**：`host.Service().Status(ctx context.Context, unit string) (fkplugin.ServiceStatus, error)`（底层 `host.service.status`）
- **输入约束**：`unit` 必须匹配 `^[A-Za-z0-9][A-Za-z0-9:_.@-]{0,247}\.service$`（如 `nginx.service`）。
- **输出结构**：`{ unit: string, exists: bool, loadState: string, activeState?: string, subState?: string, unitFileState?: string }`
- **权限与作用域**：需声明 `service.status`；**无需**额外 `scopes.json` 字段。
- **执行位置**：**受控端（Target via SSH）**，执行 `systemctl show`（支持任务级 `become`）。若目标主机无 systemd（退出码 44），Core 返回 `ErrUnsupported`；若此前未产生实际写变更，任务最终状态标记为 `skipped`。
- **Check / Diff / 副作用**：纯只读，`--check` 照常执行，无副作用。
- **示例**：参见 [service-status](../../examples/plugins/service-status/index.js) 与 [service-health](../../examples/plugins/service-health/README.md)。

---

### 4.2 文件、目录与软链接管理

> [!WARNING]
> **修饰型（门控）权限说明**：`text.ensure.become`、`fs.become` 与 `cmd.validate` **没有独立的 `host.*` 方法**（例如**不存在** `host.cmd.validate`）。它们仅作为已有文件调用的审批门控存在，具体触发条件见下表。

#### 1) 受限 UTF-8 文本管理（`text.ensure`）

- **JS 调用（`v1` / `v1.5`）**：`host.text.ensure({ root, path, content })`
- **Wasm SDK 调用（`v2`）**：`host.Text().Ensure(ctx context.Context, req fkplugin.TextRequest) (fkplugin.TextOutcome, error)`（底层 `host.text.ensure`）
- **输入约束**：`root` 为审批别名；`path` 为相对路径（禁止 `..` 与反斜杠）；`content` 为有效 UTF-8 且无 NUL 字节、`<= 256 KiB`。
- **输出结构**：`{ action: "create" | "update" | "unchanged", applied: bool }`
- **权限与作用域**：
  - 必选：`text.ensure` + `scopes.json` 中的 `textRoots[]`（必须精确匹配 SSH 目标 `{address, port, user}` 及根目录别名映射）。
  - 若任务开启 `become`：必须额外声明 **`text.ensure.become`**，且 `textRoots[]` 对应条目带有匹配的 `become: {method, user}`，并在剧本配置 `global.transfer_security.allowed_directories`。
- **执行位置**：**受控端（Target via SFTP/SSH）**。非提权模式要求根目录及父目录已存在、属主为 SSH 登录用户且权限严格为 `0700`；禁止符号链接父目录与多硬链接文件。
- **Check / Diff / 副作用**：`--check` 不写盘，预测并返回 `applied: false`；`--diff` 生成脱敏统一 Diff；通过 SFTP 临时文件 + `PosixRename` 原子替换。
- **示例**：参见 [test-text-file](../../examples/plugins/test-text-file/index.js) 与 [json-config](../../examples/plugins/json-config/README.md)。

#### 2) 文件状态与文本读取（`fs.read`）

- **JS 调用（`v1.5`）**：
  - `host.fs.stat({ root, path })`
  - `host.fs.readText({ root, path })`
- **Wasm SDK 调用（`v2`）**：
  - `host.FS().Stat(ctx, fkplugin.FSPathRequest{Root, Path}) (fkplugin.FSStat, error)`
  - `host.FS().ReadText(ctx, fkplugin.FSPathRequest{Root, Path}) (fkplugin.FSStat, error)`
- **输出结构**：`{ exists: bool, kind?: string, size?: int64, content?: string }`（`readText` 在文件存在时返回 UTF-8 `content`，上限 `256 KiB`；文件不存在时返回 `{ exists: false }`）
- **权限与作用域**：`fs.read` + `textRoots` + 剧本 `global.transfer_security.allowed_directories`；若任务开启 `become`，须额外声明 **`fs.become`** 与匹配 `become` 的 `textRoots` 条目。
- **执行位置**：**受控端（Target via SSH）**。
- **Check / Diff / 副作用**：只读，计入 32 次资源调用预算；`--check` 优先读取同任务先前的 `planned` 状态。

#### 3) 目录、删除、软链与写前校验写入（`fs.manage`）

- **JS 调用（`v1.5`）**：
  - `host.fs.mkdir({ root, path })`
  - `host.fs.absent({ root, path })`
  - `host.fs.symlink({ root, path, target })`（`target` 为同一 `root` 下已存在的常规文件相对路径）
  - `host.fs.write({ root, path, content, validate? })`（`validate` 可选 `""` / `"json"` / `"yaml"` / `"nginx-site"`）
- **Wasm SDK 调用（`v2`）**：
  - `host.FS().Mkdir(ctx, fkplugin.FSPathRequest{Root, Path}) (fkplugin.OperationOutcome, error)`
  - `host.FS().Absent(ctx, fkplugin.FSPathRequest{Root, Path}) (fkplugin.OperationOutcome, error)`
  - `host.FS().Symlink(ctx, fkplugin.FSSymlinkRequest{Root, Path, Target}) (fkplugin.OperationOutcome, error)`
  - `host.FS().Write(ctx, fkplugin.FSWriteRequest{Root, Path, Content, Validate}) (fkplugin.OperationOutcome, error)`
- **输出结构**：`OperationOutcome { capability: string, status: "unchanged"|"would_change"|"applied"|"skipped", reason?: string }`
- **权限与作用域**：
  - 基础：`fs.manage` + `textRoots` + 剧本 `global.transfer_security.allowed_directories`。
  - 提权：需额外声明 **`fs.become`** + 带 `become` 的 `textRoots` 条目。
  - 使用 `validate: "nginx-site"`：必须额外声明 **`cmd.validate`**（须同时有 `fs.manage`），且 `scopes.json` 中 `commandProfiles` 包含 `"nginx-site"`。
- **执行位置**：**受控端（Target via SSH）**。`"json"` / `"yaml"` 校验在控制端完成；`"nginx-site"` 在控制端正则校验受限 loopback server 片段（端口 `1024–65535`）后，再在远端私有临时目录用 `nginx -t` 校验并原子替换。`fs.absent` 硬编码拒绝 `/etc/passwd`、`/etc/ssh`、`/usr`、`/bin` 等受保护系统路径。
- **Check / Diff / 副作用**：均支持 `--check` 预测；`fs.write` 支持 `--diff`；在 `--check` 下使用 `validate: "nginx-site"` 时会额外记录 `fs.write.validate (skipped: target syntax validation requires a staged file)`。
- **示例**：参见 [host-api-demo](../../examples/plugins/host-api-demo/index.js)、[nginx-site](../../examples/plugins/nginx-site/index.js) 与 [plugin-sdk/examples/config](../../plugin-sdk/examples/config/main.go)。

---

### 4.3 系统服务控制

#### 控制 systemd unit 动作（`service.ensure`）

- **JS 调用（`v1.5`）**：`host.service.ensure({ unit, action })`
- **Wasm SDK 调用（`v2`）**：`host.Service().Ensure(ctx, fkplugin.ServiceEnsureRequest{Unit, Action}) (fkplugin.OperationOutcome, error)`
- **输入约束**：`action` 仅允许 `"start"` | `"stop"` | `"restart"` | `"reload"` | `"enable"` | `"disable"`。
- **输出结构**：`OperationOutcome { capability: "service.ensure", status, reason? }`
- **权限与作用域**：`service.ensure` + `scopes.json` 中的 `serviceUnits: { "<unit>.service": ["reload", ...] }`（最多 32 个 unit，每 unit 最多 6 个动作）。
- **执行位置**：**受控端（Target via SSH）**，执行 `/usr/bin/systemctl --no-ask-password <action> -- <unit>`（支持 `become`）。
- **Check / Diff / 副作用**：先查 `ServiceStatus`：`start`/`stop`/`enable`/`disable` 为幂等判断（已符合目标状态返回 `unchanged`）；`restart`/`reload` 始终触发变更；`--check` 不真正执行 `systemctl` 动作。
- **示例**：参见 [nginx-site](../../examples/plugins/nginx-site/README.md) 与 [node-exporter](../../examples/plugins/node-exporter/README.md)。

---

### 4.4 网络探针与受控 HTTP 请求

#### 1) TCP / TLS 端点探针（`net.probe`）

- **JS 调用（`v1.5`）**：`host.net.probe(alias)`
- **Wasm SDK 调用（`v2`）**：`host.Net().Probe(ctx, alias) (fkplugin.NetProbeResult, error)`
- **输出结构**：`{ reachable: bool, verified: bool, notAfter?: string(RFC3339), issuer?: string, san?: []string }`
- **权限与作用域**：`net.probe` + `scopes.json` 中的 `probeEndpoints: { "<alias>": { host, port, location: "control"|"target", tls?: bool } }`（1–16 个）。
- **执行位置**：`location: "control"` 从**控制端**拨号；`location: "target"` 经 SSH 隧道从**受控端**拨号；TLS 证书链验证与主机名核验在控制端完成（5 秒超时）。
- **Check / Diff / 副作用**：纯只读，`--check` 照常探测，无副作用。
- **示例**：参见 [tls-check](../../examples/plugins/tls-check/README.md) 与 [plugin-sdk/examples/probe](../../plugin-sdk/examples/probe/main.go)。

#### 2) 受控 HTTP 请求（`http.request`）

- **JS 调用（`v1.5`）**：`host.http.request(alias[, body[, options]])`
  - `body`：JSON 值（仅 `POST`/`PUT`/`PATCH` 允许，且序列化后 `<= 64 KiB`；`GET`/`HEAD`/`DELETE` 传 `undefined` 或省略）。
  - `options`：`{ authorization?: string, pathSegment?: string, query?: { [k]: string } }`。
- **Wasm SDK 调用（`v2`）**：
  - 直接调用：`host.HTTP().Request(ctx, alias, body any, opts *fkplugin.HTTPRequestOptions) (fkplugin.HTTPResponse, error)`
  - 标准库 `http.RoundTripper`：`host.HTTP().RoundTripper(alias string) http.RoundTripper`
    - 可直接传给 `http.Client{Transport: host.HTTP().RoundTripper(alias)}`。
    - 请求 URL 的 Host 由已批准别名决定（请求中只抽取最多 1 个安全 `pathSegment` 和 `query`）；仅允许 `application/json` 的 `Content-Type`/`Accept` 与单条 `Authorization`；若在 `--check` 下发起写请求，直接返回包装了 `fkplugin.ErrHTTPSkipped` 的错误。
- **输出结构**：`{ statusCode: int, content?: string, skipped: bool }`（响应体上限 `64 KiB`）。
- **权限与作用域**：`http.request` + `scopes.json` 中的 `httpEndpoints`（1–16 个）：
  - `method` 限 `GET` / `HEAD` / `POST` / `PUT` / `PATCH` / `DELETE`；
  - `url` 限 `https://...`，或无鉴权（`allowAuthorization: false`）的环回地址 `http://127.0.0.1` / `http://[::1]`，URL 本身不能含用户信息、query 或 fragment；
  - `location` 可选 `""` / `"control"` / `"target"`；
  - 动态路径段（`appendPathSegment: true`）、查询键白名单（`queryKeys` 最多 16 个）和 `allowAuthorization: true` 均须在审批时显式开启。
- **执行位置**：`location: "control"`（默认）从**控制端**发起；`location: "target"` 经 SSH 隧道从**受控端**发起。10 秒请求超时，**禁用重定向与环境代理**。
- **Check / Diff / 副作用**：`GET` / `HEAD` 在 `--check` 照常请求；写方法（`POST` / `PUT` / `PATCH` / `DELETE`）在 `--check` 时被拦截，返回 `{ skipped: true }`（Wasm `RoundTripper` 返回 `ErrHTTPSkipped`）并记录 `OperationSkipped`。
- **示例**：参见 [feishu-webhook](../../examples/plugins/feishu-webhook/README.md)、[cloudflare-dns](../../examples/plugins/cloudflare-dns/README.md) 与 [plugin-sdk/examples/cloudapi](../../plugin-sdk/examples/cloudapi/main.go)。

---

### 4.5 软件包与制品分发

#### 1) 仓库软件包查询与安装（`pkg.query` / `pkg.ensure`）

- **JS 调用（`v1.5`）**：`host.pkg.query(name)`、`host.pkg.ensure(name)`
- **Wasm SDK 调用（`v2`）**：`host.Pkg().Query(ctx, name) (fkplugin.PkgStatus, error)`、`host.Pkg().Ensure(ctx, name) (fkplugin.OperationOutcome, error)`
- **输出结构**：`Query` 返回 `{ installed: bool, version?: string }`；`Ensure` 返回 `OperationOutcome`。
- **权限与作用域**：`pkg.query` / `pkg.ensure` + `scopes.json` 中的 `packages: [...]`（1–32 个精确包名）。
- **执行位置**：**受控端（Target via SSH）**，支持 Ubuntu/Debian（`dpkg-query` + `apt-cache policy` + `apt-get`）与 RHEL 系（`rpm` + `dnf`/`yum`），安装支持 `become`；其他系统返回 `ErrUnsupported`。
- **Check / Diff / 副作用**：`pkg.query` 只读；`pkg.ensure` 在 `--check` 下仅探测并返回 `would_change` / `unchanged`，不实际装包。

#### 2) 远程制品下载校验与安全提取（`artifact.fetch` + `archive.extract`）

- **JS 调用（`v1.5`）**：
  - `host.artifact.fetch(alias)`
  - `host.archive.extract({ alias, member, root, path, executable? })`
- **Wasm SDK 调用（`v2`）**：
  - `host.Artifact().Fetch(ctx, alias) (fkplugin.ArtifactFetchResult, error)`
  - `host.Archive().Extract(ctx, fkplugin.ArchiveExtractRequest{Alias, Member, Root, Path, Executable}) (fkplugin.OperationOutcome, error)`
- **输出结构**：`Fetch` 返回 `{ alias, status }`；`Extract` 返回 `OperationOutcome`。
- **权限与作用域**：
  - `artifact.fetch` 必须配置 `scopes.json` 的 `artifactSources: { "<alias>": { url, sha256, format: "zip"|"tar.gz"|"raw", redirectHosts?: [...] } }`（1–8 个）；
  - `archive.extract` 必须**同时**声明 `artifact.fetch`（同一任务先 `fetch` 再 `extract`），且需配置 `textRoots` + 剧本 `allowed_directories`（提权需 `fs.become`）。
- **执行位置**：`artifact.fetch` 在**控制端**下载（30s 超时，单任务缓存上限 `48 MiB`，最多 3 次 HTTPS 跳转至已批准 `redirectHosts` 并清除 `Referer`）并强校验 SHA-256；`archive.extract` 在控制端解出单个常规成员（展开预算 `128 MiB`、最多 `4096` 项、拒绝软链/冲突路径，`raw` 格式 `member` 须为空串）后经 SSH/SFTP 写入**受控端**（`executable: true` 时设为 `0755`，否则 `0644`）。
- **Check / Diff / 副作用**：`fetch` 仅进任务内存缓存；`extract` 在 `--check` 下对比远端快照/属性，不写磁盘，支持 `--diff`（按 SHA-256 展示变更对比）。
- **示例**：参见 [node-exporter](../../examples/plugins/node-exporter/README.md)。

---

### 4.6 受控固定命令档案

插件不能执行自由 shell 命令，只能调用 Core 预审定型的命令 Profile：

- **JS 调用（`v1.5`）**：`host.cmd.query(profile)`、`host.cmd.change(profile[, { port, protocol }])`
- **Wasm SDK 调用（`v2`）**：`host.Cmd().Query(ctx, profile) (fkplugin.CmdResult, error)`、`host.Cmd().Change(ctx, profile, opts *fkplugin.CmdOptions) (fkplugin.CmdResult, error)`
- **输出结构**：`{ stdout?: string, skipped: bool }`（输出缓冲上限 `64 KiB`）。
- **全部内置合法 Profile 明细**（`pkg/extension/capabilities.go` & `executor/extension_network.go`）：

| Profile 名称 | 所需权限 | 实际执行命令（受控端） | 额外 `scopes.json` 要求 | `--check` 行为 |
| --- | --- | --- | --- | --- |
| `disk-usage` | `cmd.query` | `LC_ALL=C /usr/bin/df -Pk` | `commandProfiles: ["disk-usage"]` | 照常执行 |
| `ufw-status` | `cmd.query` | `LC_ALL=C /usr/sbin/ufw status`（支持 `become`） | `commandProfiles: ["ufw-status"]` | 照常执行 |
| `firewalld-state` | `cmd.query` | `LC_ALL=C /usr/bin/firewall-cmd --state` | `commandProfiles: ["firewalld-state"]` | 照常执行 |
| `systemd-daemon-reload` | `cmd.change` | `/usr/bin/systemctl --no-ask-password daemon-reload`（支持 `become`） | `commandProfiles: ["systemd-daemon-reload"]` | **跳过**（`skipped: true`） |
| `ufw-allow-port` | `cmd.change` | `LC_ALL=C /usr/sbin/ufw allow <port>/<protocol>`（支持 `become`） | `commandProfiles` + `firewallPorts: [{port, protocol}]` | **跳过**（`skipped: true`） |
| `firewalld-add-runtime-port` | `cmd.change` | `LC_ALL=C /usr/bin/firewall-cmd --add-port=<port>/<protocol>`（支持 `become`） | `commandProfiles` + `firewallPorts: [{port, protocol}]` | **跳过**（`skipped: true`） |
| `nginx-site` | `cmd.validate`（门控权限） | 仅通过 `fs.write({ ..., validate: "nginx-site" })` 触发，**不可直接用 `host.cmd.*` 调用** | `commandProfiles: ["nginx-site"]` + `textRoots` | 控制端做片段校验；远端 `nginx -t` 跳过 |

- **示例**：参见 [ufw](../../examples/plugins/ufw/README.md) 与 [firewalld](../../examples/plugins/firewalld/README.md)。

---

### 4.7 免授权内置辅助能力（日志 / 等待 / 包内资产）

以下能力在 JS（`fleetkite.io/v1.5`）和 Wasm（`fleetkite.io/v2`）中均**无需声明任何 `permissions`**，但在 Wasm 侧计入每任务 256 次 `host_call` 预算（JS 侧计入 256 次支持能力预算）：

| 能力 | JS 调用形式（`v1.5`） | Wasm SDK 调用形式（`v2`） | 输入/输出与边界 |
| --- | --- | --- | --- |
| **进度日志** | `host.log.debug(msg)`<br>`host.log.info(msg)`<br>`host.log.warn(msg)` | `host.Log().Debug(fmt, args...) error`<br>`host.Log().Info(fmt, args...) error`<br>`host.Log().Warn(fmt, args...) error` | 消息 `<= 4096` 字节；控制字符会被替换为 `' '` 并自动脱敏；`--check` 照常输出到控制端日志与实时进度流 |
| **宿主等待** | `host.sleep(ms)` | `host.Sleep(ctx, duration) error`<br>（另有本地兼容函数 `fkplugin.Sleep(ctx, d)`） | 控制端等待；仅接受 `0..30000` 整毫秒（Go `duration` 必须为 `0..30s` 且 `duration % time.Millisecond == 0`）；`0` 立即返回；即时响应取消与更短调用期 `deadline`；`--check` 可用 |
| **包内资产** | `host.bundle.readAsset(path)` | `host.Bundle().ReadAsset(ctx, path) (string, error)` | 在控制端读取随包摘要锁定的 `assets/...` UTF-8 文本文件（`<= 512 KiB`，无 NUL 字节）；`--check` 可用；`fleetkite.io/v1` 不可用 |

---

### 4.8 免授权纯运算标准库（`std.*` / `host.Std()` — 全部 18 个方法）

为方便插件在沙箱内处理 YAML/TOML/INI/Bcrypt/SemVer/CIDR/Template，Core 在控制端内建了统一的纯运算库：**无需权限**、无外部副作用、`--check` 下照常可用。

**统一硬限制**：
- 所有字符串或 JSON 参数输入总计 `<= 64 KiB`；
- 数值必须处于 JS 安全整数范围内；
- `bcrypt` 每任务最多调用 **4 次**，密码长度 `1–72` 字节；
- `template.render` 模板文本 `<= 8 KiB`、渲染结果 `<= 256 KiB`；
- 所有编解码均生成规范新文本，不保留原注释或排版。

| 类别 | JS 调用签名（`std.*`） | Wasm SDK 调用签名（`host.Std().*`） | 输入输出与边界说明 |
| --- | --- | --- | --- |
| **YAML 解析** | `std.codec.yaml.parse(source)` | `host.Std().Codec().YAML().Parse(ctx, source) (any, error)` | 解析单文档 YAML 2 JSON 域值；禁用 alias、`<<` 合并键、超过 32 层嵌套，mapping 键必须为字符串 |
| **YAML 序列化** | `std.codec.yaml.stringify(value)` | `host.Std().Codec().YAML().Stringify(ctx, value) (string, error)` | 将 JSON 域值编码为 YAML 字符串 |
| **TOML 解析** | `std.codec.toml.parse(source)` | `host.Std().Codec().TOML().Parse(ctx, source) (map[string]any, error)` | 解析 TOML 文档为 JSON 对象 |
| **TOML 序列化** | `std.codec.toml.stringify(data)` | `host.Std().Codec().TOML().Stringify(ctx, data) (string, error)` | `data` 必须为非 nil 对象；**拒绝任何 `null` 值** |
| **INI 解析** | `std.codec.ini.parse(source)` | `host.Std().Codec().INI().Parse(ctx, source) (map[string]map[string]string, error)` | 解析为 `section -> { key: string }` 两层映射 |
| **INI 序列化** | `std.codec.ini.stringify(data)` | `host.Std().Codec().INI().Stringify(ctx, data) (string, error)` | 仅接受两层字符串映射；section/key 须匹配规则且值禁止含 `\0\r\n` |
| **Base64 编码** | `std.codec.base64.encode(value)` | `host.Std().Codec().Base64().Encode(ctx, value) (string, error)` | 标准 Base64 编码 |
| **Base64 解码** | `std.codec.base64.decode(value)` | `host.Std().Codec().Base64().Decode(ctx, value) (string, error)` | 严格标准 Base64 解码，且结果必须为有效 UTF-8 |
| **Bcrypt 哈希** | `std.crypto.bcrypt(password)` | `host.Std().Crypto().Bcrypt(ctx, password) (string, error)` | `1–72` 字节，每任务最多 `4` 次 |
| **SHA-256** | `std.crypto.sha256(value)` | `host.Std().Crypto().SHA256(ctx, value) (string, error)` | 返回 64 位小写十六进制摘要 |
| **HMAC-SHA256** | `std.crypto.hmacSha256(key, message)` | `host.Std().Crypto().HMACSHA256(ctx, key, message) (string, error)` | 返回 64 位小写十六进制签名 |
| **SemVer 匹配** | `std.ops.semver.satisfies(version, constraint)` | `host.Std().Ops().SemVer().Satisfies(ctx, version, constraint) (bool, error)` | `version` 须为严格 SemVer（`<= 256B`），`constraint <= 1024B` |
| **SemVer 比较** | `std.ops.semver.compare(a, b)` | `host.Std().Ops().SemVer().Compare(ctx, a, b) (int, error)` | 返回 `-1`、`0` 或 `1` |
| **CIDR 规范化** | `std.ops.net.parseCIDR(cidr)` | `host.Std().Ops().Net().ParseCIDR(ctx, cidr) (string, error)` | 返回掩码归零后的标准 CIDR（如 `192.0.2.0/24`） |
| **CIDR 包含** | `std.ops.net.contains(cidr, target)` | `host.Std().Ops().Net().Contains(ctx, cidr, target) (bool, error)` | 判断单个 IP 或子网 CIDR 是否落在 `cidr` 内 |
| **路径规整** | `std.ops.path.clean(path)` | `host.Std().Ops().Path().Clean(ctx, path) (string, error)` | POSIX `path.Clean` |
| **路径拼接** | `std.ops.path.join(...parts)` | `host.Std().Ops().Path().Join(ctx, parts ...string) (string, error)` | 最多 32 个路径片段，POSIX `path.Join` |
| **受限模板渲染** | `std.template.render(source, data[, options])` | `host.Std().Template().Render(ctx, source, data, opts *fkplugin.TemplateOptions) (string, error)` | Go 模板（`options.engine` 省略或 `"gotmpl"`；可选 2 元素 `delimiters`）；缺键报错；仅开放 17 个安全函数标识符且禁止嵌套 `range` |

> `std.template.render` 受限函数白名单：`upper`、`lower`、`trim`、`basename`、`dirname`、`default`、`and`、`or`、`not`、`eq`、`ne`、`lt`、`le`、`gt`、`ge`、`index`、`len`。

---

## 5. 常见错误排查与安全发布清单

### 5.1 常见错误与原因对照

| 报错关键词 | 根因 | 解决方式 |
| --- | --- | --- |
| `plugin <id> has no pin in plugins.lock.json` | 剧本使用了外置插件，但所在项目目录没有锁定该插件 | 在项目目录运行 `fleetkite plugins lock <id> --project <dir>` |
| `plugin <id>@<ver> SHA-256 ... is not approved` | 未授权，或修改插件后生成了新摘要 | 运行 `fleetkite plugins trust <id> --scopes scopes.json` 审批最新摘要 |
| `file capabilities require transfer_security.allowed_directories` | 调用 `fs.read` / `fs.manage` / `archive.extract` / 提权文本时剧本未配置白名单 | 在剧本 `global.transfer_security.allowed_directories` 中添加对应远端根目录 |
| `file root alias is not approved for this SSH identity` | `scopes.json` 中 `textRoots[].target`（`address`/`port`/`user` 及可选 `become`）与当前任务不完全匹配 | 核对 `servers` 有效 IP/端口/用户及 `become` 身份，更新 `scopes.json` 后重审 |
| `text.ensure test directory ... must be owned by the SSH user and private (0700)` | 非提权远端目录未提前创建，或权限不是 `0700` | 在目标机先执行 `mkdir -p <dir> && chmod 0700 <dir>` |
| `external plugins require connection: ssh` | 在 `connection: local` 的 Play 或任务中调用了外置插件 | 改用 `connection: ssh` 连接目标主机（含本地测试用 `127.0.0.1` SSH） |
| `plugin output data uses reserved key ...` | 返回的 `data` 中包含 `status`、`msg`、`diff` 或 `host_operations` | 将自定义字段重命名（如改为 `probe_status`） |

### 5.2 签名发布与验收前检查清单

1. **可选 Ed25519 签名发布**（证明发布者私钥持有身份，不替代目标控制端本机 `plugins trust`）：
   ```sh
   ./fleetkite plugins keygen --out ~/publisher.key --pub-out ~/publisher.pub
   ./fleetkite plugins sign /path/to/plugin-dir --key ~/publisher.key --output /path/to/plugin-signed.zip
   ./fleetkite plugins verify /path/to/plugin-signed.zip
   ```
   > 私钥必须保持 `0600` 权限且**绝不能**放入插件目录或 ZIP 中（CLI 会显式拒绝目录内私钥）。
2. **发版前自查**：
   - `manifest.yaml` 仅包含单文档且无未知字段；`examples` 可通过 `argsSchema`；
   - 敏感输入字段已标记 `x-sensitive: true`（或 `x-ui: { widget: "password" }`）；
   - ZIP 包只含运行期文件（无 `.go`、`go.mod`、`*_test.go`、`scopes.json`）；
   - 已对目标插件跑通 `validate --strict`、`inspect`、`run --check --diff`、真实运行与幂等复跑。
