# Cloudflare DNS 记录管理插件 (`fleetkite/cloudflare-dns`)

基于 Host API 的 `http.request` 权限，以最小权限模型管理 Cloudflare DNS 记录。通过声明式的 GET（查询）与精确 PATCH（更新）端点别名，在执行变更前自动核对当前记录内容；当现有记录已匹配期望值时保持幂等（`unchanged`），仅在实际发生漂移时发起更新。API Token 作为敏感凭据受到保护。

## 权限与作用域

- **权限需求**：`http.request`
- **审批配置**（`scopes.json`）：
  - `lookup` (GET)：允许在 Cloudflare API 的指定 Zone 下读取记录。需开启 `allowAuthorization: true` 和 `appendPathSegment: true`。
  - `update` (PATCH)：允许更新指定 Zone 下的记录。需开启 `allowAuthorization: true` 和 `appendPathSegment: true`。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "httpEndpoints": {
    "lookup": {
      "method": "GET",
      "url": "https://api.cloudflare.com/client/v4/zones/EXAMPLE_ZONE_ID/dns_records",
      "allowAuthorization": true,
      "appendPathSegment": true
    },
    "update": {
      "method": "PATCH",
      "url": "https://api.cloudflare.com/client/v4/zones/EXAMPLE_ZONE_ID/dns_records",
      "allowAuthorization": true,
      "appendPathSegment": true
    }
  }
}
```

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `token` | string | - | 是 | Cloudflare API Token（敏感凭据，`x-sensitive: true`） |
| `recordID` | string | - | 是 | 待管理的 DNS 记录 32 位十六进制 ID |
| `address` | string | - | 是 | 目标解析值（IP 地址或 CNAME 目标） |
| `type` | string | `A` | 否 | 记录类型，支持 `A`、`AAAA`、`CNAME` |
| `proxied` | boolean | - | 否 | 是否启用 Cloudflare 代理（CDN/WAF） |
| `lookupEndpoint` | string | `lookup` | 否 | 获批的 GET 端点别名 |
| `updateEndpoint` | string | `update` | 否 | 获批的 PATCH 端点别名 |

## 剧本调用示例 (`playbook.yml`)

[完整剧本](playbook.yml)包含 SSH 目标和任务配置。将示例中的 Zone ID、记录 ID 和 Token 换成项目使用的值。任务每个目标执行一次，修改单条记录时选择一个目标。 [Cloudflare DNS 记录 API](https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/edit/)

## 预演与行为说明

- 在 `--check`（预演）模式下，`lookup` 端点（GET 请求）正常执行以获取真实线上状态，而 `update` 端点（PATCH 请求）会被 Core 拦截并返回 `skipped: true`，插件回显 `DNS update skipped during preview` 与 `would_change` 动作状态。
- 若线上记录的内容与配置完全一致，插件跳过 PATCH 请求并返回 `unchanged`，实现严格的幂等执行。
- 自动化测试使用 Host API 测试桩。
