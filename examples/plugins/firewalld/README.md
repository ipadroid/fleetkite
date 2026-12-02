# firewalld 运行时端口管理插件 (`fleetkite/firewalld`)

基于 Host API 的 `cmd.query` 与 `cmd.change` 权限，以受控的固定命令 Profile（`firewalld-state` 与 `firewalld-add-runtime-port`）管理 RHEL/CentOS/Rocky Linux 体系受控机上 firewalld 的默认 zone 运行时端口放行规则。

## 权限与作用域

- **权限需求**：
  - `cmd.query`：只读执行 `firewalld-state`（对应 `LC_ALL=C /usr/bin/firewall-cmd --state`）；
  - `cmd.change`：变更执行 `firewalld-add-runtime-port`（对应 `LC_ALL=C /usr/bin/firewall-cmd --add-port=<port>/<protocol>`）。
- **审批配置**（`scopes.json`）：
  - `commandProfiles`：严格批准 `["firewalld-state", "firewalld-add-runtime-port"]`；
  - `firewallPorts`：严格声明批准的端口和协议，如 `[{"port": 8443, "protocol": "tcp"}]`。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "commandProfiles": ["firewalld-state", "firewalld-add-runtime-port"],
  "firewallPorts": [{"port": 8443, "protocol": "tcp"}]
}
```

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `port` | integer | - | 是 | 准确的数字端口号（1 到 65535） |
| `protocol` | string | - | 是 | 传输层协议，限定 `tcp` 或 `udp` |

## 幂等与只读 API 边界说明

> [!IMPORTANT]
> **幂等性核对边界**：现有只读命令 Profile `firewalld-state` 执行 `firewall-cmd --state`，其输出仅包含守护进程的运行状态（如 `running`），不支持读取或列出当前默认 zone 已放行的端口规则。因此，**当前无法通过现有只读 API 验证端口规则是否已存在以实现规则级不变性判断（无法提前验证幂等）**。插件在确认 `firewalld-state` 为 `running` 后，将调用 `firewalld-add-runtime-port` 下发规则变更（`firewall-cmd` 后端会在端口已存在时返回 warning 或 success，但由 Host API 统一标记为变更）。

- **预演模式 (`--check`)**：在预演模式下，Core 拦截 `firewalld-add-runtime-port` 变更，返回 `skipped: true`，插件回显 `would_change`。
- **安全约束**：禁止执行任意未受审命令，只能操作审批范围内明确配置的数字端口。

[完整剧本](playbook.yml)包含 SSH 目标、提权和任务配置。修改主机信息后即可用于项目。
