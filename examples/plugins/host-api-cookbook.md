# JavaScript 运维插件 Host API 用法

下面的片段可放入 JavaScript 脚本插件（`manifest.yaml` 声明 `apiVersion: fleetkite.io/v1.5` 与 `runtime.type: goja`）的 `module.exports = function (host, args) { ... }`。在 Manifest 中声明对应权限，在本机审批文件填写目标范围。完整的包、剧本和安装流程见 [配置示例](host-api-demo/README.md) 和 [Nginx 站点示例](nginx-site/README.md)。

## TCP 和 TLS 证书巡检

声明 `net.probe`。在 `scopes.json` 里为具体主机和端口建立别名。选择 `target` 时从受控机经 SSH 隧道连接。

```json
{
  "probeEndpoints": {
    "cert": {"host":"api.example.test","port":443,"location":"target","tls":true}
  }
}
```

```js
const cert = host.net.probe('cert');
if (!cert.reachable) throw new Error('TLS handshake failed');
const days = Math.floor((Date.parse(cert.notAfter) - Date.now()) / 86400000);
return { message: 'Certificate expires in ' + days + ' days',
         data: { days, verified: cert.verified, issuer: cert.issuer, san: cert.san } };
```

TLS 握手可返回已过期或私有 CA 签发的证书，`verified` 反映控制端信任链和主机名校验。预演照常探测。

## Webhook 与云 API

普通 Webhook 可使用固定 POST 端点，参见 [可运行的 POST 示例](host-api-demo/index.js)。云 API 需要动态字段时，审批范围可以按方法拆分。以下批准读取和修改指定 zone 下由参数给出的记录 ID。Manifest 声明 `http.request`，把 token 参数标为 `x-sensitive: true`。

```json
{
  "httpEndpoints": {
    "lookup": {
      "method":"GET",
      "url":"https://api.cloudflare.com/client/v4/zones/EXAMPLE_ZONE/dns_records",
      "allowAuthorization":true,
      "appendPathSegment":true
    },
    "update": {
      "method":"PATCH",
      "url":"https://api.cloudflare.com/client/v4/zones/EXAMPLE_ZONE/dns_records",
      "allowAuthorization":true,
      "appendPathSegment":true
    }
  }
}
```

```js
const authorization = 'Bearer ' + args.token;
const options = { authorization, pathSegment: args.recordID };
const query = host.http.request('lookup', undefined, options);
if (query.statusCode !== 200) throw new Error('DNS query returned ' + query.statusCode);
const { success, result } = JSON.parse(query.content);
if (!success || result.type !== 'A') throw new Error('Expected an A record');
if (result.content === args.address) return { message: 'DNS record unchanged' };
const update = host.http.request('update', { content: args.address }, options);
if (!update.skipped && update.statusCode !== 200) throw new Error('DNS update returned ' + update.statusCode);
return { message: update.skipped ? 'DNS update skipped during preview' : 'DNS record updated' };
```

`--check` 可执行单记录 GET，拦截 PATCH。部署时把示例 zone 和 token 分别替换为操作者批准的值。 [Cloudflare DNS Records API](https://developers.cloudflare.com/api/resources/dns/subresources/records/)

## 系统包与 node_exporter 制品

仓库包声明 `pkg.query` 或 `pkg.ensure`，并审批 `{"packages":["nginx"]}`。脚本可用 `host.pkg.query('nginx')` 获取当前版本，或用 `host.pkg.ensure('nginx')` 安装已批准的包。预演查询状态，实际安装从受控机已配置的仓库解析候选和依赖。

部署二进制制品时声明 `artifact.fetch` 与 `archive.extract`。通过 `artifactSources` 固定 ZIP、tar.gz 或 raw 源、完整 SHA-256 和必要的 HTTPS 跳转主机。通过 `textRoots` 批准输出目录，并在剧本中配置项目传输范围。选中对应目标架构的制品。

```js
host.artifact.fetch('release');
const install = host.archive.extract({
  alias: 'release',
  member: args.releaseDirectory + '/node_exporter',
  root: 'tools',
  path: 'node_exporter',
  executable: true,
});
return { message: 'node_exporter ' + install.status };
```

Core 下载并验证制品，提交单个成员。预演可下载到受限内存并计算 SHA-256 diff，实际执行才写目标文件。若要启动服务，另行配置 unit 与批准的服务动作。

## UFW 与 firewalld 固定 profile

声明 `cmd.query` 与 `cmd.change`。按目标选择 profile，审批明确的端口和协议。以下是 UFW 示例：

```json
{
  "commandProfiles": ["ufw-status", "ufw-allow-port"],
  "firewallPorts": [{"port":8443,"protocol":"tcp"}]
}
```

```js
const current = host.cmd.query('ufw-status');
const change = host.cmd.change('ufw-allow-port', { port: 8443, protocol: 'tcp' });
return { message: change.skipped ? 'Firewall change skipped during preview' : 'Approved rule requested',
         data: { queried: !!current.stdout } };
```

在 firewalld 主机上使用 `firewalld-state` 和 `firewalld-add-runtime-port`，后者只修改默认 zone 的运行时规则。读取与修改严格按实际获批的 profile 执行。需要对二次执行做规则级不变性判断时，要按工具的结构化规则或精确字段判断。
