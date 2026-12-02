# 配置生成、预演与 Webhook 示例

这个 JavaScript 脚本插件渲染包内 Go 模板，创建目标机子目录，以 JSON 校验保护配置写入，再读取结果并查询磁盘。可用 `notify: true` 在配置有变更时调用本机获批的 Webhook。模板内容随插件摘要锁定。

准备一台使用已核验 known_hosts 的 Linux SSH 主机，为实际登录用户预建专用目录，权限为 `0700`。将 [playbook.yml](playbook.yml) 和 [scopes.example.json](scopes.example.json) 复制到自己的项目目录，分别保存为 `playbook.yml` 和 `scopes.json`。两份文件的目标地址、端口、用户与目录应一致。Webhook URL 应由操作者提供，默认剧本关闭通知。

```sh
fleetkite plugins install /path/to/fleetkite/examples/plugins/host-api-demo
fleetkite plugins lock fleetkite/host-api-demo --project .
fleetkite plugins trust fleetkite/host-api-demo --scopes scopes.json
fleetkite validate --config playbook.yml
fleetkite run --config playbook.yml --check --diff
fleetkite run --config playbook.yml --diff
fleetkite run --config playbook.yml --diff
```

首次预演显示 `would_change` 和配置 diff，目标目录与文件保持原状。开启通知时，Core 会记录 POST `skipped`。首次实际执行写入文件并回读校验，重复执行为 `unchanged`。日志中的进度消息来自 `host.log`。`register` 数据中的 `host_operations` 保留各次变更和预演跳过原因。

离线发包可在样例目录执行 `zip -r /tmp/host-api-demo.zip manifest.yaml index.js assets README.md`。目录与同内容 ZIP 的摘要一致。项目剧本和审批文件留在项目与操作者本机。
