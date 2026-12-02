# Nginx 校验和重载示例

这个 JavaScript 脚本插件把包内模板渲染为单个 loopback 健康检查站点，使用获批的 `nginx-site` 校验 profile，提交后才重载 `nginx.service`。示例需要已安装并运行的 Nginx 和操作者准备的站点目录。

- 将站点目录加入目标 Nginx 的 `http` include，目录权限为 `0700`，由实际提权用户拥有。
- 替换 [playbook.yml](playbook.yml) 和 [scopes.example.json](scopes.example.json) 中的主机、用户、目录和私钥路径。审批的 `cmd.validate` profile 是 `nginx-site`，服务范围只有 `nginx.service` 的 `reload`。
- 安装、锁定和审批步骤见 [配置生成与 Webhook 示例](../host-api-demo/README.md)。使用 ID `fleetkite/nginx-site`。

`--check --diff` 会显示候选文本差异和预计重载，并注明远端 `nginx -t` 需要暂存文件，因而跳过。实际执行会在私有临时目录中用固定的 Nginx 配置包装待提交的站点片段。校验失败时保留原文件，服务任务不继续执行。校验范围是候选站点片段。其他已加载站点造成的冲突仍会在真实重载时报告。

该 profile 接受示例中的固定结构，监听 `127.0.0.1` 的非特权端口，响应状态为 200 或 204。任意 Nginx 配置与自定义校验器需要单独的能力评审。
