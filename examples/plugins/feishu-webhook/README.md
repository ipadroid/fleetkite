# 飞书自定义机器人通知插件 (`fleetkite/feishu-webhook`)

基于 Host API 的 `http.request` 权限，向飞书群聊自定义机器人 Webhook 发送格式化文本消息通知。支持飞书官方规定的可选 HMAC-SHA256 签名校验，签名密钥作为敏感参数处理。

## 权限与作用域

- **权限需求**：`http.request`
- **审批配置**（`scopes.json`）：在 `httpEndpoints` 中定义具体端点别名。
  - Webhook URL 应为飞书开放平台提供的机器人 Webhook 完整地址；
  - 严格限制请求方法为 `POST`。

### 示例审批配置 (`scopes.example.json`)

```json
{
  "httpEndpoints": {
    "feishu": {
      "method": "POST",
      "url": "https://open.feishu.cn/open-apis/bot/v2/hook/00000000-0000-0000-0000-000000000000"
    }
  }
}
```

## 参数说明

| 参数 | 类型 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- | --- |
| `text` | string | - | 是 | 发送的文本消息内容（1 到 4096 字符） |
| `endpoint` | string | `feishu` | 否 | 获批的 HTTP 端点别名 |
| `secret` | string | - | 否 | 飞书自定义机器人安全设置中的密钥（敏感凭据，`x-sensitive: true`） |

## 签名校验原理

传入 `secret` 时，插件按秒级时间戳计算 HMAC-SHA256 并将 Base64 签名放入请求。 [飞书自定义机器人指南](https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot?lang=zh-CN)

## 剧本调用示例 (`playbook.yml`)

[完整剧本](playbook.yml)包含 SSH 目标和任务配置。修改主机信息后即可用于项目。机器人启用了签名时，在任务中传入 `secret`。任务每个目标执行一次，单次通知请选择一个目标。

## 预演与行为说明

- 在 `--check`（预演）模式下，Core 会拦截 HTTP POST 写入，返回 `skipped: true`，插件回显 `Feishu notification skipped during preview`，避免在预演中产生告警噪音。
- 在实际执行时，插件校验 HTTP 响应码及飞书返回的业务 `code`，若发生异常或鉴权失败将阻断并提示详细错误信息。
