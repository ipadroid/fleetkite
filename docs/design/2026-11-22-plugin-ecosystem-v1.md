# FleetKite 插件 v1 规范草案

需要提权文本、受控 HTTP、可选包内资产或文件与服务等能力时，使用 [Host API v1.5 扩展规范](2026-11-23-fleetkite-host-api-and-file-transfer.md)。

首版供 FleetKite 团队在本地编写、安装、调试和离线复用 Goja 插件。保留现有内置插件及剧本语法。两款验收插件分别为 `fleetkite/service-status` 和 `fleetkite/test-text-file`。

## Manifest 与包格式

每个插件包在根目录包含 `manifest.yaml` 和一个 JavaScript 入口，可附带 `README.md`、`LICENSE`。离线包使用 ZIP，两种来源使用相同的文件布局。目录安装只读取这几项，可在同一个开发目录保留测试与工具文件。ZIP 拒绝多余成员、重复路径、符号链接和非普通文件。包解析限制文件大小和总解压大小，校验完成后才可原子发布到本机插件缓存。来源接口负责产出包内容，包校验、安装、信任和运行共用同一条路径。v1 来源为 `directory` 和 `archive`，后续可以接入 Git 或 registry。

```yaml
apiVersion: fleetkite.io/v1
kind: Plugin
id: fleetkite/service-status
version: 0.1.0
title: 服务状态查询
description: 读取 Linux systemd 服务的加载、运行和启用状态。
runtime:
  type: goja
  entry: index.js
permissions:
  - service.status
argsSchema:
  type: object
  additionalProperties: false
  required: [unit]
  properties:
    unit:
      type: string
      title: 服务单元
      description: 完整的 systemd 服务单元名。
      minLength: 1
      maxLength: 256
      examples: [systemd-journald.service]
examples:
  - name: 查询 journald 状态
    args:
      unit: systemd-journald.service
```

| 字段 | v1 规则 |
| --- | --- |
| `apiVersion`、`kind` | 必填，分别为 `fleetkite.io/v1` 和 `Plugin`。未知版本和字段报错。 |
| `id`、`version` | 必填。ID 为 `namespace/name`，两段各 1–63 个字符，使用小写 ASCII 字母、数字及内部连字符。官方示例使用 `fleetkite/`。命名空间只用于标识，审批仍以实际摘要为准。带命名空间的 ID 无法覆盖旧内置插件。版本使用精确 SemVer。 |
| `title`、`description` | 必填的展示文字。目录中以 `id` 作为任务类型和查询键。 |
| `runtime` | 必填。v1 只识别 `goja`。`entry` 为包根目录下的单个 `.js` 文件名。 |
| `permissions` | 必填。可为空，枚举为 `facts.read`、`service.status`、`text.ensure`。每项权限都参与本机审批。 |
| `argsSchema` | 必填，采用 JSON Schema Draft-07，根为 `object`，显式设置 `additionalProperties: false`。允许文档注解 `title`、`description`、`examples`、`default`，以及可选的 `x-ui.widget` 和 `x-sensitive`。引用只能指向同一份 Schema 内的 `#/...`。 |
| `examples` | 至少一个示例，包含 `name` 和可直接使用的 `args`。入库时校验示例。 |

`x-ui.widget` 首版支持 `text`、`textarea`、`password`，未指定时从 Schema 推导控件。桌面遇到暂未支持的复合 Schema 时提供 YAML 编辑，仍使用统一后端校验。`x-sensitive: true` 和 `password` 字段都接入 Core 的敏感值处理。`default` 用作帮助和表单填写提示，Core 不隐式写入默认值。插件可以在自己的脚本中处理省略参数，示例应明确展示常用值。 [JSON Schema Draft-07 验证规范](https://json-schema.org/draft-07/draft-handrews-json-schema-validation-01)

`apiVersion` 固定 v1 的 API 与能力语义。`check` 和 `diff` 支持情况由 Core 根据已声明能力派生，Manifest 没有自行授予权限或保证可预演的开关。

### 面向使用者的参数规约

插件作者通过同一份 Manifest 说明怎么填写参数。结构和约束写在 `argsSchema` 的 JSON Schema 中，字段名、用途和示例分别使用 `title`、`description` 和 `examples`。可选默认值用 `default` 说明，由插件实现实际行为。包级别的 `examples` 提供完整、可校验的任务参数，复杂参数的示例应覆盖子字段及数组项结构。

| Manifest 表达的结构 | 桌面编辑方式 |
| --- | --- |
| 字符串、数字、布尔值、枚举 | 使用对应控件，并展示必填、说明、示例或默认值。 |
| 固定字段的对象列表，子字段为标量或枚举 | 每项独立编辑，提供添加和移除动作。 |
| 复杂对象、联合类型、动态键及其他无法映射的结构 | 提供 YAML 编辑、可查看和填入的示例。 |

保存任务前，桌面用所选插件包的 SHA-256 调用引擎的草稿校验，并显示问题对应的参数路径，例如 `/checks/0`。表单和高级任务 YAML 共用此校验。涉及模板的值仍在运行时按渲染结果校验，执行入口负责最终检查。通过同一份 Schema 校验的真实示例可供 CLI 和 MCP 展示。

### 剧本与参数解析

```yaml
- name: 查询 journald 状态
  type: fleetkite/service-status
  args:
    unit: systemd-journald.service
  register: journald
```

1. 编辑与语法检查阶段从 Manifest 校验字面量和字段结构，含变量的值保留到执行期校验。
2. 执行阶段先渲染显式 `args`。整个字段是单个 `{{ ... }}` 时，保留已有模板求值器的最终值类型，包括滤镜处理后的布尔值、数字、对象、数组和显式 `null`。混合文字的插值仍是字符串。未解析引用报错，并指出字段路径。执行阶段递归校验渲染后的参数，禁止隐式字符串转数字等类型转换。整数超出 JavaScript 的安全整数范围时显式报错，避免静默丢失精度。
3. 执行适配器单独传递任务身份、`become` 和连接上下文。旧插件注入的 `_become_*` 字段不进入脚本参数。 [现有参数渲染](../../pkg/plugin/plugin.go) · [现有提权逻辑](../../executor/become_logic.go)

CLI `plugins list/show`、MCP `list_plugins/describe_plugin` 和桌面插件表单从同一份解析后的描述符读取字段、示例和支持的执行模式。检查或预览元数据时只解析包与锁文件，不执行入口脚本。项目视图按锁定版本和摘要展示，脱离项目查询时遇到多个候选会列出它们，调用者可用版本或摘要消除歧义。

## Host API

### Go 接口

```go
type PluginRuntime interface {
    Execute(ctx context.Context, selected Selected, input Invocation, host HostAPI) (Output, error)
}

type Invocation struct {
    Args  map[string]any
    Check bool
    Diff  bool
}

type Output struct {
    Message string
    Data    map[string]any
}

type HostAPI interface {
    Facts(ctx context.Context) (HostFacts, error) // facts.read
    ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error) // service.status
    EnsureText(ctx context.Context, req TextRequest) (TextOutcome, error)  // text.ensure
}

type HostFacts struct {
    OSID           string `json:"osId,omitempty"`
    OSVersionID    string `json:"osVersionId,omitempty"`
    Architecture   string `json:"architecture,omitempty"`
    ServiceManager string `json:"serviceManager,omitempty"`
}

type ServiceStatus struct {
    Unit          string `json:"unit"`
    Exists        bool   `json:"exists"`
    LoadState     string `json:"loadState"`
    ActiveState   string `json:"activeState,omitempty"`
    SubState      string `json:"subState,omitempty"`
    UnitFileState string `json:"unitFileState,omitempty"`
}

type TextRequest struct {
    Root    string `json:"root"`
    Path    string `json:"path"`
    Content string `json:"content"`
}

type TextOutcome struct {
    Action  string `json:"action"` // unchanged, create, update
    Applied bool   `json:"applied"`
}
```

`VerifiedBundle` 表示执行前已校验的 Manifest、入口内容和摘要快照。`Selected` 同时包含该包的本机审批。Core 为每次调用绑定目标主机、审批权限、工作范围、执行模式及有效 `become`。`HostAPI` 用该绑定值判定权限和执行模式，脚本没有办法为单次调用指定不同的策略。Goja 每次任务调用使用独立 VM，限制调用栈深度为 512，执行时间为任务超时与 60 秒两者中较短的值。所有 Host 调用收到同一个任务上下文或其子上下文，SSH 读取、写入与取消都要响应它。`vm.Interrupt` 负责停止 JS，Go 侧需要自行实现取消。 [Goja `Runtime.Interrupt`](https://pkg.go.dev/github.com/dop251/goja#Runtime.Interrupt)

### JS 签名

```ts
type JSONValue = null | boolean | number | string | JSONValue[] | { [key: string]: JSONValue };
type Args = Readonly<Record<string, JSONValue>>;

interface HostFacts {
  readonly osId?: string;
  readonly osVersionId?: string;
  readonly architecture?: string;
  readonly serviceManager?: string;
}

interface ServiceStatus {
  unit: string;
  exists: boolean;
  loadState: string;
  activeState?: string;
  subState?: string;
  unitFileState?: string;
}

interface TextRequest { root: string; path: string; content: string }
interface TextOutcome { action: 'unchanged' | 'create' | 'update'; applied: boolean }

interface Host {
  readonly mode: { readonly check: boolean; readonly diff: boolean };
  readonly facts?: HostFacts;
  readonly service?: { readonly status: (unit: string) => ServiceStatus };
  readonly text?: { readonly ensure: (req: TextRequest) => TextOutcome };
}

interface Output { message?: string; data?: Record<string, JSONValue> }
type Run = (host: Host, args: Args) => Output;
```

入口写成 `module.exports = function run(host, args) { ... }`。调用与结果均为同步。`args` 和 `host.facts` 为深度只读的快照。只有 Manifest 声明且本机批准了 `facts.read`，Core 才会在启动脚本前调用 `HostAPI.Facts(ctx)` 填充 `host.facts`。已知事实只限四项，未知字段省略。脚本没有 `vars.get`、任意 SSH 命令、控制端文件系统、网络、进程、环境变量或 `require`。Go 侧只绑定获准的 API 并在调用时复核权限。权限拒绝、超时和取消保留在 Core 的任务结果中，脚本捕获 JS 异常也不能将其改为成功。

脚本返回消息和供 `register` 使用的 JSON 数据。Core 产生任务 `ok`、`changed`、`skipped`、`failed`，并保留现有任务层的 `changed_when`、`failed_when` 和 `ignore_errors`。信任、权限和取消等 Core 错误在条件处理前返回，保留真实错误。脚本抛出 JS `Error` 表示业务失败，可由 `failed_when` 或 `ignore_errors` 处理。脚本数据的顶层包含 `status`、`msg` 或 `diff` 时，Core 拒绝这份输出并报告键名。`no_log` 和脱敏适用于日志、注册结果的展示和审计，供后续任务使用的注册值仍遵循现有变量语义。

### 服务状态查询

`host.service.status(unit)` 由 Core 在当前目标经 SSH 调用固定的 `systemctl show` 查询，仅取 `Id`、`LoadState`、`ActiveState`、`SubState` 和 `UnitFileState`。Core 验证单个 `.service` 单元名并安全构造参数，禁止通配符、额外选项或多单元查询。允许 `sshd.service`、`foo@bar.service` 这样的名字。应用任务的 `become` 设置，插件无权传 `sudo` 选项。

查询已停止或失败的服务仍可得出有效数据。确认单元未安装时返回 `exists: false`、`loadState: 'not-found'`。权限失败、连接失败和无法识别的输出保留为错误。没有可用 systemd 的主机返回不支持标记，由 Core 在本次调用未发生写入时报告 `skipped`。如果调用此前已经发生写入，Core 保留已发生的变更并报告失败。Ubuntu 和 Rocky 通过同一个查询接口，使用各系统实际存在的服务名。该查询在 `--check` 下照常运行，任务自身无变更。 [systemctl 官方文档](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html)

### 测试目录内的文本管理

`fleetkite/test-text-file` 使用 `text.ensure` 权限，要求三个字符串参数 `root`、`path` 和 `content`。

```yaml
- name: 管理测试文件
  type: fleetkite/test-text-file
  args:
    root: test
    path: hello.txt
    content: "FleetKite plugin regression\n"
  register: text_file
```

`root` 由本机信任配置映射到当前目标主机上预建的独占测试目录。`path` 为其中的相对路径，支持多级子目录。实际执行与预演均要求所有父目录已存在，缺失时报告具体目录。Core 拒绝越界、符号链接、非普通文件，以及超过 256 KiB 或非 UTF-8 的内容。测试准备步骤以执行所用的 SSH 用户创建独占目录。Core 校验目标根和沿途目录的访问条件，后端无法保证目录边界时拒绝执行。

- **实际执行**。Core 读取并逐字节比较当前内容。相同内容返回 `unchanged`。首次创建或内容变化时在同目录原子提交，返回 `create` 或 `update`，且 `applied: true`。首版使用 SSH 登录身份的 SFTP，文件任务启用 `become` 时明确报出该能力暂不支持提权。Core 在可维持已有文件访问属性时才替换该文件。
- **预演**。只读当前状态，根据同一比较逻辑返回 `create`、`update` 或 `unchanged`，且 `applied: false`。预演期间不创建临时文件、不建目录、不提交变更。同一次任务调用中，只要有任意一次 `host.text.ensure` 返回 `create` 或 `update`，Core 就派生 `changed`。预演遵循同一规则并附带预演标记。
- **Diff**。实际执行和预演均由 Core 生成上限为 64 KiB 的统一差异，只有有效 `--diff` 且未设置 `no_log` 时才纳入输出。超限有明确标记。适用敏感值脱敏，脚本只收到 `action` 和 `applied`。未来如果开放不可安全预测的写能力，Core 在预演中拦截并标记 `skipped`。

## 项目锁文件与本机信任文件

### `plugins.lock.json`

CLI 项目的锁文件与主剧本位于同一目录。桌面 ZIP 项目使用包根目录，其他桌面项目使用 ID 对应的私有项目目录。锁文件随桌面导出 CLI 配置携带。每个项目内同一 ID 只锁定一个版本。使用外部插件的项目必须有匹配条目，内置插件无需锁定。项目导入会校验结构并显示缺失依赖，安装和信任由操作者显式完成。下方摘要为示例占位值。

```json
{
  "version": 1,
  "plugins": {
    "fleetkite/service-status": {
      "version": "0.1.0",
      "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    },
    "fleetkite/test-text-file": {
      "version": "0.1.0",
      "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
  }
}
```

摘要以包内容为准。对每个包成员的原始字节算 SHA-256，以大小写敏感的 ASCII 文件名排序，将 `64 位小写摘要 + 单个空格 + 文件名 + LF` 逐条拼接，再对拼接结果算 SHA-256。ZIP 的压缩方式、时间戳和条目顺序不参与摘要，目录与 ZIP 可产生同一身份。Manifest 版本、插件 ID 和实际摘要都必须与锁记录一致。运行用一份已验证的入口和 Manifest 快照，运行中安装或修改包不会更换该次运行的版本。动态包含的任务同样从快照中解析插件。

### `<FleetKite 数据目录>/plugins/trust.json`

仅在本机存储。信任以 `plugin ID + sha256` 为键，记录用户批准的能力和目标约束。项目不能创建或修改本机信任。缓存和信任文件仅供当前用户访问，更新时原子写入。

```json
{
  "version": 1,
  "approvals": {
    "fleetkite/service-status": {
      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": {
        "grants": ["service.status"],
        "approvedAt": "2026-11-22T09:00:00Z"
      }
    },
    "fleetkite/test-text-file": {
      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb": {
        "grants": ["text.ensure"],
        "approvedAt": "2026-11-22T09:00:00Z",
        "textRoots": [
          {
            "target": { "address": "rocky.orb.local", "port": 22, "user": "fleetkite-test" },
            "roots": { "test": "/var/tmp/fleetkite-plugin-test" }
          }
        ]
      }
    }
  }
}
```

`target` 匹配 Core 最终选中的 SSH 地址、端口和登录用户，按明确目标批准文件根。`grants` 只能授权 Manifest 已声明的能力，缺少所需能力的插件无法执行。内容变更或升级产生的新摘要必须重新批准。旧摘要的历史批准仅对原内容有效，可显式撤销，项目回退到相同的旧包时可以重新使用仍有效的历史批准。CLI 审批新摘要时，省略 `--roots` 会显示同一插件上次批准的目录范围，并等待显式确认。审批信息及本地安装路径不随项目导出。离线迁移通过项目导出包及单独的离线插件包完成。

## 首版验收

在 Ubuntu 24.04 LTS 和 Rocky Linux 10 的 OrbStack 环境复跑现有 CLI、桌面基线，再验证两个样例。服务查询核对实际 systemd 状态，并覆盖缺失单元。文本插件依次验证首次预演和 Diff、远端未创建文件、实际写入并读取核对、重复执行无变更、更新预演和原内容保持。记录各主机的退出状态、注册值、变更和 Diff。

同一包从目录和 ZIP 安装时摘要一致。CLI、MCP、桌面展示同版本元数据。导出到另一份本地数据目录执行时，逐项验证缺包、未信任、已信任、升级后需重批。边界用例覆盖模板类型错误、未授权路径、取消以及既有内置插件兼容。可能损坏系统或影响登录的验证按仓库约定在独立克隆机上进行。 [OrbStack 测试约定](../../AGENTS.md)
