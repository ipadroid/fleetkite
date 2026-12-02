# FleetKite Go / Wasm 编译插件 SDK

Go 插件使用 `fkplugin.ServeTyped` 定义强类型任务入口。发布产物基于 WASI Preview 1（`manifest.yaml` 中声明 `apiVersion: fleetkite.io/v2`、`runtime.type: wasm-wasi`、`runtime.entry: plugin.wasm`），同一产物可在各控制端平台安装复用。日常单元测试可用 `fkplugin.NewHost` 和内存 `Transport`，从零编写教程与全量 SDK 能力参考参见 [外置插件从零开发与能力指南](../docs/guides/PLUGIN_AUTHORING_GUIDE.md)，插件治理与命令行用法参见 [用户手册](../USER_GUIDE.md#第-5-章外部扩展插件体系)。

## 构建一个插件包

从本目录选择 `probe`、`config` 或 `cloudapi`。给每个包选择独立目录。

```sh
example=config
package_dir="$(mktemp -d)"
cp "examples/$example/manifest.yaml" "$package_dir/"
GOOS=wasip1 GOARCH=wasm go build -trimpath -o "$package_dir/plugin.wasm" "./examples/$example"
fleetkite plugins install "$package_dir"
```

在项目目录锁定对应 ID，并使用 `fleetkite plugins trust ID --scopes scopes.json` 审批该摘要。剧本使用该插件 ID 作为任务类型，参数见对应 Manifest。目标主机使用项目原有的连接设置。

## 示例和授权范围

- `fleetkite/wasm-probe` 需要 `probeEndpoints.ssh`。示例值为 `{"host":"127.0.0.1","port":22,"location":"target"}`，探测由目标端发起，实际执行和预演都只读。
- `fleetkite/wasm-config` 需要 `textRoots` 中匹配目标身份的 `config` 目录别名，目录也要出现在项目传输白名单。首次 `--check --diff` 显示 `would_change`，实际执行提交配置，重复执行返回 `unchanged`。
- `fleetkite/wasm-cloudapi` 需要 `httpEndpoints.record` 固定为 `PATCH`，启用 `appendPathSegment`。Cloudflare 的示例前缀为 `https://api.cloudflare.com/client/v4/zones/ZONE_ID/dns_records`。使用 HTTPS 时可按需批准 `allowAuthorization`。Token 由操作者传入敏感任务参数。预演返回 `ErrHTTPSkipped`，不发起 PATCH。

`RoundTripper` 支持获批的请求方法、一个可追加路径段、获批查询键、JSON 请求体和获批的 Authorization 头。请求的目标 URL 由别名决定。未获批的方法或路径在发出网络请求前被拦截。示例演示可注入标准 HTTP transport 的 Go 客户端接入方式。

## 运行环境

SDK 模块只依赖 Go 标准库。WASI 构建通过同步宿主 ABI 执行 `host.*`，多个 Go goroutine 会按完整请求和响应串行访问同一实例。控制端的不同任务可独立并行。Core 持有所有连接和审批，同时处理取消、预演、差异与诊断脱敏。插件等待可使用 `host.Sleep(ctx, duration)` 调用宿主 `host.sleep`（校验 0–30000 整毫秒并响应任务/调用取消，实际执行与 check 模式均可用）；包级 `fkplugin.Sleep(ctx, duration)` 保留用于插件内本地等待兼容。纯运算辅助可通过 `host.Std()`（涵盖 `Codec().YAML/TOML/INI/Base64`、`Crypto().Bcrypt/SHA256/HMACSHA256`、`Ops().SemVer/Net/Path` 与 `Template().Render`）经 `host.std.*` 调用宿主实现，无需额外权限并受每任务调用预算、输入 ≤ 64 KiB、模板 ≤ 8 KiB 与每任务 bcrypt 4 次上限约束。 [Wasm 运行时规范](../docs/design/2026-11-24-plugin-runtime-v2.md)
