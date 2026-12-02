# FleetKite 官网与发布流水线需求

> 状态：开发中（2026-12-02）。本文描述 FleetKite 官网（`website/`）与 GitHub Actions 发布流水线的需求、验收条件与一次性配置步骤。
>
> 配套文档：
> - [产品总需求](REQUIREMENTS.md)
> - [用户手册](../../USER_GUIDE.md)：官网文档站的内容来源
> - [桌面端说明](../../wails-app/README.md)
> - [官网开发复盘](../retrospectives/WEBSITE_LESSONS.md)

---

## 1. 背景与目标

FleetKite 已有完整的 README、用户手册与需求文档，但缺少一个面向外部访问者的官网。官网要同时承担两个职责：

1. **产品门面** —— 说明 FleetKite 是什么、解决什么问题、怎么下载；
2. **文档站** —— 把散落在仓库里的手册、插件参考与 CLI 参考整理成可检索的双语站点。

发布流水线则是官网与桌面端分发的配套设施：把构建从开发者本机搬到 CI，让版本发布可重复、可追溯。

## 2. 官网需求

### 2.1 技术栈与结构

- **框架**：Next.js 16（App Router）+ React 19 + Fumadocs 16 + Tailwind CSS 4。
- **输出方式**：静态导出（`output: 'export'`）。站点没有服务端，搜索在浏览器内完成，Cloudflare Pages 直接托管导出的 HTML。
- **目录**：`website/` 位于仓库根目录，与 Go 模块并列。
- **文档来源**：全部内容来自本仓库的 `README.md`、`USER_GUIDE.md`、`wails-app/README.md` 与 `docs/`，不引入仓库之外的说法。

### 2.2 双语

- 中文为默认语言（`content/docs/*.mdx`），英文为 `content/docs/*.en.mdx`；`meta.json` / `meta.en.json` 分别控制两种语言的侧边栏顺序。
- 路由带语言前缀：`/zh/...` 与 `/en/...`。站点根路径 `/` 以 301 跳转到 `/zh`（Cloudflare Pages 的 `_redirects`；`next dev` 下由 meta refresh 兜底）。
- 文档正文中的内部链接不写语言前缀，由 `components/locale-link.tsx` 在渲染时补上当前语言，保证读者留在同一语言。
- Fumadocs 自带的界面文案（侧边栏、搜索框、目录）使用 `@fumadocs/language` 的中文语言包。

### 2.3 板块

| 板块 | 内容 |
| --- | --- |
| 首页 | 定位陈述、四大核心能力、四步上手路径、常见问题 |
| 文档站 | 概览、快速开始、安装与构建、桌面工作台、核心概念、剧本结构、变量与模板、内置插件、外部插件、CLI 与 MCP、安全实践 |
| 下载页 | 四个平台的产物与安装步骤、单文件 CLI、从源码构建 |

### 2.4 插件参考的可维护性

内置插件的参数表由 `website/scripts/gen-plugin-docs.py` 从引擎自身导出：

```sh
go build -o /tmp/fleetkite ./cmd
python3 website/scripts/gen-plugin-docs.py /tmp/fleetkite
```

脚本调用 `fleetkite plugins show <名称> --format json`，因此**文档里的参数与实际注册的参数不可能不一致**。引擎的插件接口变化时重新运行脚本并提交结果即可。

### 2.5 SEO

- 每页有独立的 title、description、canonical 与 hreflang（仅列出实际存在的语言版本）。
- 首页与下载页嵌入 Open Graph / Twitter 卡片，图片为 `website/public/og.png`（由 `website/scripts/make-og.py` 用品牌图形绘制）。
- 结构化数据：首页嵌 FAQPage，文档页嵌 TechArticle，全站嵌 Organization。
- `robots.txt` 与 `sitemap.xml` 由 Next.js 的 `app/robots.ts` 与 `app/sitemap.ts` 生成。

### 2.6 搜索

搜索索引导出到 `/api/search`，浏览器端用 Fumadocs 的静态搜索客户端在本地检索。索引按语言分开，中文查询不返回英文结果。

## 3. 发布流水线需求

两套工作流彼此独立，触发条件与产物都不同。

### 3.1 `.github/workflows/build.yml` —— 打包构建

**触发**：推送 `v*` 标签，或手动指定已存在的 `v*` 标签。两种触发按目标标签共用同一个并发组。

**产物**：

| Job | Runner | 产物 |
| --- | --- | --- |
| `cli` | `ubuntu-latest` | 五个目标的单文件 `fleetkite`（Linux amd64/arm64、macOS amd64/arm64、Windows amd64） |
| `desktop-macos` | `macos-15` | `FleetKite-macos-arm64.app.zip`、`FleetKite-macos-amd64.app.zip` |
| `desktop-windows` | `windows-latest` | `FleetKite-windows-amd64.exe`（及同名 zip） |
| `desktop-linux` | `ubuntu-24.04` | `FleetKite-linux-amd64.tar.gz` |

**约束**：

- 桌面端在对应操作系统的 runner 上构建，使用该系统的 WebView 工具链。五个 CLI 目标在同一个 job 内交叉编译。
- Linux 构建需要 `libwebkit2gtk-4.1-dev` 与 `-tags webkit2_41`：Ubuntu 24.04 只有 WebKitGTK 4.1，缺标签会链接失败。
- Wails CLI 版本与 `wails-app/go.mod` 中的 `wails/v2` 版本一致（v2.12.0），否则生成的绑定与运行时对不上。
- macOS 用 `ditto` 打包 `.app`：普通 `zip` 会压平包内的符号链接，macOS 拒绝启动这样的应用。
- 预检从 `refs/tags/<tag>` 解析提交。标签推送的事件 SHA 必须与标签对象或其提交匹配，各平台均检出预检输出的同一提交 SHA。
- 所有构建成功后才收集产物。上传前重新核对标签指向的提交，已公开的 Release 会被拒绝覆盖。草稿由人工确认后公开。
- 构建任务只拥有仓库读取权限，只有 Release 任务拥有仓库写入权限。Linux 校验清单使用文件名，可在资产下载目录直接运行 `sha256sum -c FleetKite-linux-SHA256SUMS`。

**不做**：代码签名与公证。未签名的产物会被 Gatekeeper 拦截，需要用户手动放行；引入签名需要 Apple Developer 凭据与密钥管理，是独立的一轮工作。

### 3.2 `.github/workflows/website.yml` —— 网站部署

**触发**：推送 `main` 且改动命中 `website/**` 或工作流自身；或对同一路径的 pull request；或手动触发。

**行为**：

- `npm ci` → `next build` → `wrangler pages deploy`。
- 向 `main` 推送或在 `main` 手动触发时部署。Pull request 只构建。
- 项目名、输出目录统一写在 `website/wrangler.toml`，工作流与手动部署读同一处。
- 通过 `npx wrangler` 而不是 `cloudflare/wrangler-action`：后者会把 wrangler 装进 `website/`，改动 `package.json` 与 lockfile。

**需要的 secret**：

| Secret | 用途 |
| --- | --- |
| `CLOUDFLARE_API_TOKEN` | Cloudflare API 令牌，需要 Pages 编辑权限 |
| `CLOUDFLARE_ACCOUNT_ID` | Cloudflare 账户 ID |

### 3.3 一次性配置

1. Cloudflare Pages 项目使用 `fleetkite`，生产域名为 `fleetkite.pages.dev`，生产分支设为 `main`。工作流直接上传构建结果 `out/`。
2. 在仓库的 Settings → Secrets and variables → Actions 中加入上面两个 secret。
3. 推送仓库到 GitHub 后，工作流才会运行。

<a id="release-version"></a>

### 3.4 版本管理

- 仓库根目录的 [VERSION](../../VERSION) 是桌面端和 CLI 的唯一数字版本来源，首次公开版为 `0.1.0`。
- 本地从仓库根目录运行 `./build.sh` 构建 CLI，或运行 `bash scripts/build-desktop.sh` 打包桌面端。CLI 的 `fleetkite version` 和桌面端设置页显示如 `0.1.0-dev` 的开发版本，macOS 和 Windows 的原生包元数据使用数字版本。
- 发版时修改并提交 `VERSION`，推送包含该提交的分支，随后在该提交上创建并推送对应标签（例如 `git tag -a v0.1.0 -m "FleetKite v0.1.0"`、`git push origin v0.1.0`）。
- Workflow 在标签对应的提交中读取 `VERSION` 并校验 `v` 加数字版本的完整标签。匹配后使用相同的本地构建入口生成正式包。CLI 和桌面端设置页显示 `0.1.0`，GitHub Release 草稿使用 `v0.1.0`。

## 4. 验收条件

| 项 | 依据 |
| --- | --- |
| 站点构建通过，30 个页面全部导出 | `npm run build` 输出 `/zh`、`/en` 各 11 个文档页、首页、下载页 |
| 中英文内容与侧边栏正确分离 | 浏览器实测：`/zh/docs` 显示中文侧边栏与中文正文，`/en/docs` 显示英文；搜索「巡检」只返回中文结果，搜索「inspection」只返回英文结果 |
| 内部链接不跨语言、不 404 | 导出产物中所有站内页面链接逐条解析，均指向存在的页面；浏览器网络面板无 404 |
| 无 React 水合报错 | 浏览器控制台无错误 |
| 搜索索引可用 | `/api/search` 返回 200，索引按语言分片 |
| 插件参数与引擎一致 | `gen-plugin-docs.py` 从 `fleetkite plugins show --format json` 导出，无手工转录 |
| 两套工作流语法正确 | `actionlint` 通过 |
| 发布配置修正 | 已完成本地验证。同名分支与标签、轻量及附注标签、标签变更拒绝上传、草稿与已发布版本分支均通过本地夹具验证。Linux 产物移到下载目录后通过校验。Pages 项目名与站点域名一致。生产部署和 GitHub Release 上传仍需 CI 实测。 |
| 桌面端四个平台可构建 | 本机 `wails build -platform darwin/amd64` 与 `darwin/arm64` 通过，`codesign --verify --deep --strict` 通过；五个 CLI 目标交叉编译通过 |
| CLI 与桌面端统一版本 | 已完成本地验证。macOS CLI 和桌面端分别产出 `0.1.0-dev` 与 `0.1.0`，两种 macOS 应用包的元数据均为 `0.1.0` 且通过严格签名校验。匹配标签通过，错误标签被拒绝，Wails 构建失败后恢复项目配置。Windows amd64 和 Linux arm64 的正式 CLI 交叉编译通过，工作流通过 `actionlint`。GitHub Actions 的正式构建仍待首次推送标签验证。 |

## 5. 不在本轮范围

- 代码签名与公证（需要 Apple Developer 凭据）。
- 站内更新日志（需要先有 Release 产物的稳定格式）。
- 与其他产品的对比页。
- 搜索索引的服务端检索（站点是静态的，浏览器内检索已足够）。

<a id="desktop-docs-media"></a>

### 2.7 文档可读性与界面示例（2026-12-02）

- 中英文核心概念页以带文字说明的矢量关系图展示核心对象；插件参考生成时保留行内代码的尖括号。
- 桌面工作台与快速开始的中英文页面按操作步骤配图，涵盖资产与凭据、首次主机密钥核对、只读巡检、终端与 SFTP、剧本预检和执行审计。工作台简介和快速开始页顶部共用一个实拍 GIF，按左侧菜单顺序展示 10 个功能页，终端色标的操作位置明确为会话标签栏。
- 验收：`npm run build` 成功导出 30 个页面；中英文静态页面包含关系图、截图与演示，生成脚本验证行内代码与普通文本的转义；截图使用隔离工作区，不包含用户的主机或凭据。
- 桌面截图与演示状态：已完成。使用 FleetKite macOS 实例和两台仅监听本机的演示 SSH 容器取景。只读巡检通过，剧本预检在审计中生成配置 Diff，远端文件保持原值。四个静态文档页面中的媒体引用已逐一核对。工作台 GIF 逐帧核对了全部 10 个左侧菜单入口。快速开始的中英文导出页面在第一个步骤前引用同一 GIF，并为减少动态效果的系统设置提供静态图。
