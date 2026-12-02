# UFW 防火墙端口管理插件 (`fleetkite/ufw`)

基于 Host API 的 `cmd.query` 与 `cmd.change` 权限，以受控的固定命令 Profile（`ufw-status` 和 `ufw-allow-port`）管理 Ubuntu/Debian 体系受控机上的 UFW 端口放行规则。

## 权限与作用域

- **权限需求**：
  - `cmd.query`：只读执行 `ufw-status`（对应 `LC_ALL=C /usr/sbin/ufw status`）；
  - `cmd.change`：变更执行 `ufw-allow-port`（对应 `LC_ALL=C /usr/sbin/ufw allow <port>/<protocol>`）。
- **审批配置**（`scopes.json`）：
  - `commandProfiles`：严格批准 `["ufw-status", "ufw-allow-port"]`；
  - `firewallPorts`：严格声明批准的端口和协议，如 `[{"port": 8443, "protocol": "tcp"}]`。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "commandProfiles": ["ufw-status", "ufw-allow-port"],
  "firewallPorts": [{"port": 8443, "protocol": "tcp"}]
}
```

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `port` | integer | - | 是 | 准确的数字端口号（1 到 65535） |
| `protocol` | string | - | 是 | 传输层协议，限定 `tcp` 或 `udp` |

## 幂等与预演语义

- 插件按 UFW 状态表的目标、动作和来源三列匹配全来源入站放行规则。状态表出现 IPv6 规则时也核对对应的 IPv6 放行。UFW 处于 inactive 时，写入只配置规则，启用由操作者单独处理。
- **预演模式 (`--check`)**：在预演模式下，Core 拦截 `ufw-allow-port` 变更，返回 `skipped: true`，插件回显 `would_change`。
- **安全约束**：禁止执行任意未受审命令，只能操作审批范围内明确配置的数字端口。

[完整剧本](playbook.yml)包含 SSH 目标、提权和任务配置。修改主机信息后即可用于项目。
