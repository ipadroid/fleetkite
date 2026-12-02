# Prometheus node_exporter 部署插件 (`fleetkite/node-exporter`)

基于 Host API 的 `artifact.fetch`、`archive.extract`、`fs.become` 与 `service.ensure` 权限，以强完整性校验（固定 SHA-256）下载官方发布包，安全提取单一可执行二进制文件到受控机已批准的根目录，并在更新时触发预备好的 systemd 服务。

## 权限与作用域

- **权限需求**：
  - `artifact.fetch`：拉取受审批源的归档包（如 `tar.gz` 或 `zip`）；
  - `archive.extract`：从归档安全提取指定路径的二进制成员；
  - `fs.become`：沿用任务的 sudo 身份写入已批准的安装目录；
  - `service.ensure`：管理预备好的 systemd unit 状态（如触发 `restart`）。
- **审批配置**（`scopes.json`）：
  - `artifactSources`：固定 URL、SHA-256 校验和、压缩格式与重定向域名列表；
  - `textRoots`：受控机上用于存放二进制文件的目录白名单别名；
  - `serviceUnits`：允许执行动作的具体 systemd 单元及动作列表。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "textRoots": [{
    "target": {"address": "host.example.test", "port": 22, "user": "ops"},
    "become": {"method": "sudo", "user": "root"},
    "roots": {"bin": "/opt/fleetkite-node-exporter"}
  }],
  "artifactSources": {
    "release": {
      "url": "https://github.com/prometheus/node_exporter/releases/download/v1.8.2/node_exporter-1.8.2.linux-amd64.tar.gz",
      "sha256": "6809dd0b3ec45fd6e992c19071d6b5253aed3ead7bf0686885a51d85c6643c66",
      "format": "tar.gz",
      "redirectHosts": ["release-assets.githubusercontent.com"]
    }
  },
  "serviceUnits": {
    "node_exporter.service": ["start", "restart"]
  }
}
```

示例固定 Linux amd64 发行包，摘要来自 [node_exporter v1.8.2 官方发布](https://github.com/prometheus/node_exporter/releases/tag/v1.8.2)。更换架构或版本时，同步更新 URL、SHA-256 和归档成员。

## 前置准备与 Unit 配置

**重要说明**：出于沙箱安全边界设计，外置插件不支持未受控的任意 shell 执行或动态生成未获批的 unit 文件。受控机需提前准备好 `node_exporter.service` unit（通常由基础镜像或系统角色预置）。插件通过 `service.ensure` 严格调用获批的 unit 动作（如 `restart`）。

预先创建由 root 拥有、权限为 `0700` 的 `/opt/fleetkite-node-exporter`。系统角色需预先创建 `prometheus` 用户，配置并让 systemd 加载 unit。以下是 `/etc/systemd/system/node_exporter.service` 示例：
```ini
[Unit]
Description=Prometheus Node Exporter
After=network.target

[Service]
Type=simple
User=prometheus
BindReadOnlyPaths=/opt/fleetkite-node-exporter/node_exporter:/run/fleetkite-node-exporter-bin
ExecStart=/run/fleetkite-node-exporter-bin --web.listen-address=127.0.0.1:9100
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

systemd 在服务自己的挂载空间中将二进制绑定到只读路径，`prometheus` 用户可执行该文件，FleetKite 的安装目录仍保持私有。

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `member` | string | - | 是 | 归档内部二进制相对路径（如 `node_exporter-1.8.2.linux-amd64/node_exporter`） |
| `root` | string | - | 是 | 获批的目标目录别名（如 `bin`） |
| `path` | string | `node_exporter` | 否 | 目标目录下的相对文件名称 |
| `source` | string | `release` | 否 | 获批的制品源别名 |
| `serviceUnit` | string | - | 否 | 安装或更新后需要触发的已预备 systemd 单元 |
| `serviceAction` | string | `restart` | 否 | `restart` 在二进制改变时执行，`start` 确保服务运行 |

## 剧本调用示例 (`playbook.yml`)

[完整剧本](playbook.yml)指定 SSH 目标、传输范围和 sudo 身份。主机信息与作用域中的目标配置需保持一致。

## 预演与行为说明

- 在 `--check` 模式下，Core 校验制品 SHA-256 并计算解压差异。若目标文件已为最新内容，`install.status` 为 `unchanged`，不触发服务重启；若发生变更，`install.status` 为 `would_change`，服务状态会被预演标记。
- 二进制提取强制启用可执行位（`executable: true`）。
