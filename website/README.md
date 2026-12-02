# FleetKite 官网

FleetKite 的官网与文档站。Next.js 16 + Fumadocs 16 + Tailwind CSS 4，构建为静态产物并部署到 Cloudflare Pages。

需求与验收条件见 [官网与发布流水线需求](../docs/requirements/WEBSITE_REQUIREMENTS.md)。

## 本地开发

```sh
cd website
npm install
npm run dev
```

开发服务器在 <http://localhost:3000>。`/` 会跳转到 `/zh`。

## 构建

```sh
npm run build
```

产物写入 `out/`，可直接用任意静态服务器托管。

## 目录

```
website/
├── app/
│   ├── (root)/              # / 的跳转页
│   ├── [lang]/
│   │   ├── (home)/          # 首页与下载页
│   │   └── docs/            # 文档站
│   └── api/search/          # 导出的搜索索引
├── components/              # Provider、搜索、落地页与 MDX 组件
├── content/docs/            # 文档正文：*.mdx 为中文，*.en.mdx 为英文
├── lib/                     # 文档源、i18n、SEO 与页面文案
├── public/                  # 静态资源
└── scripts/                 # 生成脚本
```

## 内容约定

- **中文是默认语言**：未加后缀的 `*.mdx` 是中文，`*.en.mdx` 是英文；`meta.json` 与 `meta.en.json` 分别控制两种语言的侧边栏顺序。
- **正文里的站内链接不写语言前缀**：`components/locale-link.tsx` 在渲染时补上当前语言，所以同一份正文可以服务两种语言。
- **文档正文不要手写 `<`**：MDX 会把它当成 JSX 标签，路径里的 `<name>` 要写成 `&lt;name>`。

## 插件参考由引擎导出

内置插件的参数表不是手写的，而是从引擎本身导出的，因此不会与实际注册的参数不一致：

```sh
go build -o /tmp/fleetkite ./cmd
python3 website/scripts/gen-plugin-docs.py /tmp/fleetkite
```

脚本会重写 `content/docs/plugins.mdx` 与 `content/docs/plugins.en.mdx`。引擎的插件接口变化时重新运行并提交结果。

## Open Graph 图片

`public/og.png` 由品牌图形绘制，改动图形后重新生成：

```sh
python3 website/scripts/make-og.py
```

脚本依赖 Pillow，且字体路径是 macOS 专用的；换平台时需要调整字体路径。

## 部署

`wrangler.toml` 记录 Cloudflare Pages 的项目名与输出目录，工作流与手动部署读同一处：

```sh
cd website
npx wrangler@4 pages deploy --branch=main
```

需要的 secret：`CLOUDFLARE_API_TOKEN`、`CLOUDFLARE_ACCOUNT_ID`。
