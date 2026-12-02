# TLS 证书与端点巡检插件 (`fleetkite/tls-check`)

基于 Host API 的 `net.probe` 权限，对经过审批授权的 TLS 端点进行连接探测与证书状态巡检，提取证书有效期、颁发者（Issuer）、使用者备用名称（SAN）和校验状态，支持设置到期警告阈值与阻断式告警。

## 权限与作用域

- **权限需求**：`net.probe`
- **审批配置**（`scopes.json`）：在 `probeEndpoints` 中定义具体端点别名。
  - `location: "target"`：从受控端经目标网络发起探测；
  - `location: "control"`：从控制端发起探测。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "probeEndpoints": {
    "cert": {
      "host": "api.example.test",
      "port": 443,
      "location": "target",
      "tls": true
    }
  }
}
```

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `endpoint` | string | `cert` | 否 | 获批的探测端点别名 |
| `warnDays` | integer | `30` | 否 | 到期预警阈值天数（大于等于 0） |
| `failOnExpiring` | boolean | `false` | 否 | 若证书已过期或在阈值内即将到期，是否抛出错误终止任务 |

## 剧本调用示例

[完整剧本](playbook.yml)包含 SSH 目标和任务配置。修改主机信息后即可用于项目。

## 预演与行为说明

- 证书探测为只读操作，在 `--check`（预演）模式与实际执行时均执行探测并返回当前证书真实状态。
- 若 TLS 握手失败或端点不可达，插件抛出错误。
- 证书若由私有 CA 签发且未注入信任链，`verified` 字段为 `false`，但仍会正常解析并返回证书的有效期与主体信息。
