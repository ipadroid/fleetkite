# FleetKite 插件样例

`service-status` 查询 systemd 服务状态，`test-text-file` 管理专用测试目录内的 UTF-8 文件。两个样例及其回归剧本用于内部验证。完整契约见 [插件生态与安全契约](../../docs/design/2026-11-22-plugin-ecosystem-v1.md)。

## 在桌面端管理插件

打开左侧「插件管理」，选择「从目录安装」或「安装 ZIP」。安装后选中对应版本，核对摘要和能力，点击「审查并授权」。带有 `text.ensure` 的插件可以在弹窗内多选资产组和单台主机，填入统一目录别名和路径，再在待确认清单逐台调整。清单外的 SSH 地址也可手动录入。分组选择在审批时展开成具体的主机地址、端口和 SSH 用户，后来加入分组的主机需要单独审批。直接在剧本工作台添加插件任务。首次保存时，项目会锁定所选版本。安装同名新版后，「升级项目」会列出正在使用较早版本的项目，可以授权新版并勾选本次要切换的项目。仍被桌面项目锁定的版本，可以在解除关联或切换版本后卸载。

以下两个扩展示例使用同样的安装与授权流程。

- [多服务健康检查](service-health/README.md) 对多个 systemd 服务一次检查和汇总。
- [JSON 配置管理](json-config/README.md) 批量生成版本稳定的 JSON 配置文件，并支持预演和 Diff。

在任务编辑器展开「查看用法示例」可以填入插件作者提供的示例参数。清单型参数会按项目逐项填写，复杂参数也可使用高级任务 YAML。保存任务前，编辑器会检查参数是否满足这个版本的 Manifest。

## 本地编写与安装

插件包包含 `manifest.yaml` 和 JavaScript 入口。目录和同内容的 ZIP 可互换。安装后可查看元数据。执行需要把插件钉在项目的锁文件，并批准本机要授予的权限。

```sh
go build -o /tmp/fleetkite-plugin-cli ./cmd
go build -o /tmp/fleetkite-plugin-example-runner ./scripts/cli-example-runner
export FLEETKITE_DATA_DIR=/absolute/path/to/fleetkite-data

/tmp/fleetkite-plugin-cli plugins install examples/plugins/service-status
/tmp/fleetkite-plugin-cli plugins install examples/plugins/test-text-file
/tmp/fleetkite-plugin-cli plugins list
/tmp/fleetkite-plugin-cli plugins show fleetkite/test-text-file --format json
/tmp/fleetkite-plugin-cli plugins lock fleetkite/service-status --project /absolute/path/to/project
/tmp/fleetkite-plugin-cli plugins lock fleetkite/test-text-file --project /absolute/path/to/project
/tmp/fleetkite-plugin-cli plugins trust fleetkite/service-status
/tmp/fleetkite-plugin-cli plugins trust fleetkite/test-text-file --roots /absolute/path/to/roots.json
```

`roots.json` 的地址、端口和用户应与 Core 实际使用的 SSH 配置一致。目标目录及所用子目录由 SSH 登录用户预先创建，权限设为 `0700`。更换版本后可以省略 `--roots`，确认是否复用显示的历史范围。同一个 ID 安装了多个包时，用 `--sha256` 指定要锁定或审批的包。

```json
[
  {
    "target": {"address": "host.example.test", "port": 22, "user": "ops"},
    "roots": {"test": "/home/ops/fleetkite-plugin-tests"}
  }
]
```

制作离线包时把 `manifest.yaml` 和 `index.js` 放在 ZIP 根目录。例如在对应样例目录执行 `zip service-status.zip manifest.yaml index.js`，另一台机器使用 `plugins install service-status.zip` 即可。桌面导入 ZIP 项目时，`playbook.yml` 和 `plugins.lock.json` 一起放在根目录。目标桌面端使用同一个 `FLEETKITE_DATA_DIR` 时能读取 CLI 已安装的包和审批。桌面导出会携带锁文件，迁移后在新机器安装和审批相同摘要。

## 本地签名与发布者身份

需要对外发布可验证来源的插件包时，可在本地生成 Ed25519 私钥（PKCS#8 PEM，`0600` 权限，置于插件目录之外）并为目录或 ZIP 生成 `signature.json`：

```sh
# 1. 生成签名私钥（私钥放在插件目录之外，绝不随包分发或写入日志）
/tmp/fleetkite-plugin-cli plugins keygen --out /tmp/publisher.key --pub-out /tmp/publisher.pub

# 2. 为插件目录签名生成 signature.json，或直接输出签名后的离线 ZIP
/tmp/fleetkite-plugin-cli plugins sign examples/plugins/service-status --key /tmp/publisher.key --output /tmp/service-status-signed.zip

# 3. 离线校验签名并查看发布者指纹（publisher）与包摘要
/tmp/fleetkite-plugin-cli plugins verify /tmp/service-status-signed.zip
/tmp/fleetkite-plugin-cli plugins install /tmp/service-status-signed.zip
/tmp/fleetkite-plugin-cli plugins show fleetkite/service-status --format json
```

使用 `--output` 时必须指定尚不存在的输出文件。

签名仅证明发布者持有对应的签名私钥；在目标控制端执行前，仍须通过 `plugins lock` 与 `plugins trust`（或桌面端「审查并授权」）完成独立的本机权限审批。任何无效或被篡改的 `signature.json` 都会被直接拒绝，不会降级为未签名包。

## 运维能力扩展样例（完整 Host API）

以下样例在 `manifest.yaml` 中声明完整 Host 能力集（`apiVersion: fleetkite.io/v1.5`、`runtime.type: goja`），演示资源目录访问、标准运算库、提权文件写入、HTTP/Webhook、TLS 探针与固定命令 Profile 等能力：

- [配置生成、预演与 Webhook](host-api-demo/README.md) 有完整包、资产、剧本和审批配置。
- [Nginx 写前校验与服务重载](nginx-site/README.md) 演示提权文件操作和精确 unit 授权。
- [TLS 证书巡检](tls-check/README.md) 使用已审批探针巡检证书有效性、到期天数与 SAN。
- [飞书 Webhook 通知](feishu-webhook/README.md) 使用飞书文本消息格式，支持 HMAC-SHA256 签名。
- [Cloudflare DNS 管理](cloudflare-dns/README.md) 声明式管理 DNS 记录，通过 GET + PATCH 保持执行幂等。
- [node_exporter 安装](node-exporter/README.md) 校验官方制品的 SHA-256，解压部署二进制并管理已预置的服务。
- [UFW 端口规则](ufw/README.md) 使用固定 profile `ufw-status` 和 `ufw-allow-port` 进行精确端口放行与幂等匹配。
- [firewalld 端口规则](firewalld/README.md) 使用固定 profile `firewalld-state` 与 `firewalld-add-runtime-port` 管理运行时规则。
- [运维插件用法](host-api-cookbook.md) 包含 TCP/TLS、Webhook 与云 API、node_exporter 和防火墙的权限与代码片段。
- [扩展 Host API 与文件传输参考](../../docs/design/2026-11-23-fleetkite-host-api-and-file-transfer.md#扩展能力与用法) 包含 TCP/TLS 巡检、制品部署、包管理及防火墙 profile 的调用方式。

这些样例附带独立剧本和作用域文件。将剧本复制到项目目录，按插件 README 调整主机和参数，再安装目录、锁定插件并审批范围。完整命令见 [配置示例的安装步骤](host-api-demo/README.md)。

## 真机验收

在 Ubuntu 24.04 LTS 和 Rocky Linux 10 上准备可用的 OpenSSH、已核验的 known_hosts、运行中的 journald，以及 SSH 用户拥有的专用私有目录和私有 `nested/` 子目录。下列脚本需要 Python 3.9 或更高版本，不需要安装 Python 库。

```sh
python3 examples/plugins/verify.py \
  --cli /tmp/fleetkite-plugin-cli \
  --runner /tmp/fleetkite-plugin-example-runner \
  --host ubuntu-qa.example.test --host rocky-qa.example.test \
  --user ops --key /absolute/path/to/test-key \
  --known-hosts /absolute/path/to/test-known-hosts \
  --remote-root /home/ops/fleetkite-plugin-tests \
  --report-dir /tmp/fleetkite-plugin-acceptance
```

脚本在私有临时本机数据目录中安装、锁定和审批样例，验证目录及 ZIP 的摘要一致性，再运行 `playbook.yml`。它通过独立 SSH 调用核对系统实际状态及文件字节，通过执行结果验证预演 Diff、真实写入、重复无变更、缺失父目录和越界拒绝。每轮报告保留在指定目录，测试文件在结束时清理。
