# FleetKite Wails 客户端现代极简浅色风格 (Clean Modern Light Theme) UI 设计规范

## 1. 背景与目标
为了彻底解决早期客户端界面暗黑背景视觉压抑、布局扁平紧密、缺乏现代 SaaS 工具质感的问题，本次重构以“现代简洁浅色风格（Clean Modern Light SaaS Style）”为核心设计语言，对 Wails 客户端进行全方位重构。

主要视觉与交互指标：
1. **通透通亮的轻质画布**：由深黑/深蓝渐变彻底转向纯白表层（`#ffffff`）与极淡冷灰画布（`#f6f8fb`）；
2. **纯白极简侧边栏与胶囊激活项**：移除粗硬边框，导航项使用浅蓝微背景（`#eff6ff`）与极光蓝（`#2563eb`）圆角药丸胶囊高亮；
3. **多彩微图标与视觉层级**：不同功能、项目与状态配备柔和彩色的微图标（蓝、绿、橙、紫、粉、青），提升辨识度；
4. **大号指标卡片群（Metric Cards）**：Projects、Inventory、History 等核心页面顶部标配大字号（28px）核心指标卡片，集成浅色圆形微图标与环比/变化状态胶囊；
5. **双栏联动工作台架构（Master-Detail）**：剧本工作台支持左侧列表速览/搜索筛选，右侧联动展示面包屑、指标卡、YAML 编辑预览与一键执行。

---

## 2. 设计令牌系统 (Design Tokens)

### 2.1 色彩系统
```css
:root {
  /* 背景画布与表层 */
  --bg-canvas: #f6f8fb;
  --bg-surface: #ffffff;
  --bg-subtle: #f8fafc;
  --bg-muted: #f1f5f9;

  /* 主色调 (极光蓝) */
  --primary-50: #eff6ff;
  --primary-100: #dbeafe;
  --primary-500: #3b82f6;
  --primary-600: #2563eb;
  --primary-700: #1d4ed8;

  /* 边框与分割线 */
  --border-subtle: #f1f5f9;
  --border-default: #e2e8f0;
  --border-strong: #cbd5e1;

  /* 文本色阶 */
  --text-primary: #0f172a;
  --text-secondary: #475569;
  --text-muted: #64748b;
  --text-disabled: #94a3b8;

  /* 状态功能色 */
  --success-bg: #ecfdf5;
  --success-text: #059669;
  --warning-bg: #fffbeb;
  --warning-text: #d97706;
  --danger-bg: #fef2f2;
  --danger-text: #dc2626;
  --info-bg: #f0f9ff;
  --info-text: #0284c7;
}
```

### 2.2 阴影与圆角
- **圆角体系**：
  - 按钮/微胶囊：`8px` ~ `12px`；
  - 卡片容器：`12px` ~ `14px`；
  - 侧边栏激活胶囊：`8px`；
- **柔和弥散阴影**：
  - 卡片：`box-shadow: 0 1px 3px rgba(0, 0, 0, 0.04), 0 1px 2px rgba(0, 0, 0, 0.02);`
  - 浮层/模态框：`box-shadow: 0 20px 25px -5px rgba(0, 0, 0, 0.1), 0 10px 10px -5px rgba(0, 0, 0, 0.04);`

---

## 3. 页面重构架构

### 3.1 全局侧边栏 (`Sidebar.tsx`)
- 宽度设为标准的 `210px`，纯白高光，具有单像素精细右边框（`#eef2f6`）；
- 顶部为紫蓝渐变微徽标；
- 底部集成运行模式与版本号标签（`v2.0.0 Pro`）。

### 3.2 剧本工作台 (`Projects.tsx`)
- **左侧项目栏（340px）**：
  - 搜索框与漏斗筛选组合；
  - 分类 Tabs（全部 / 已就绪）；
  - “+ 新建项目”胶囊按钮；
  - 多彩微图标卡片列表，选中态带有左侧 `3px` 极光蓝高光线条。
- **右侧详情区**：
  - 顶部面包屑（`项目 / 网站重构`）；
  - 大号项目头卡，包含状态徽章、操作按钮栏（⚡ 执行、🔍 差异预检、✏ 编辑、🗑 删除）；
  - 三级功能 Tabs（概览看板、任务编排、Playbook YAML 预览）；
  - 顶部三大数据指标看板：任务总数、Play 阶段数、内置引擎模式；
  - 一键执行控制台集成。

### 3.3 资产管理 (`Inventory.tsx`)
- 顶部 4 张大号指标看板卡：
  1. 主机总数（浅蓝微图标）
  2. 主机分组（浅紫微图标）
  3. 连通在线（浅绿微图标 + 可达百分比胶囊）
  4. 探测异常（浅红微图标）
- 分段控制器（Segmented Pills）无缝切换主机与分组；
- 探测状态带绿色/红色微呼吸点，Ping 延迟高亮展示。

### 3.4 执行审计 (`History.tsx`)
- 顶部 4 张指标看板卡：总执行次数、成功执行数、异常失败数、实时活跃作业数；
- 圆角分段药丸（Pills）过滤状态切换：`全部`、`成功`、`失败`、`运行中`、`已中止`；
- 纯白现代卡片式流水表格，支持一键调起复盘控制台与差异视窗。

### 3.5 执行控制台与 Diff 视窗 (`ExecutionConsoleModal.tsx`, `DiffViewer.tsx`, `TerminalLog.tsx`)
- 模态框统一使用现代纯白顶栏，高饱和度状态指示光点；
- 顶部统计指标 OK / Changed / Failed 升级为圆角彩色小微胶囊；
- 选项卡采用现代药丸分段选择器（Segmented Pills）；
- Unified Diff 保持清晰高质感绿/红语法行高亮，支持一键复制代码。

### 3.6 剧本全要素可视化编排与 YAML 实时语法校验 (`Projects.tsx`, `TaskDrawer.tsx`, `playbookParser.ts`)
- **双模互通工作台**：
  - **紧凑任务表格 (Compact Table)**：表格列涵盖调序手柄（`⠿`）、序号、任务名称、插件类型图标徽标、关键参数摘要、执行控制微胶囊（`when`、`tags`、`loop`、`become`、`delegate_to`、`run_once`、`notify`、`ignore_errors`、`register`、`failed_when`、`changed_when`）及快捷操作按钮；
  - **原生拖拽与快捷微调**：按住 `⠿` 手柄支持跨行拖拽调序，同步提供「▲ 上移 / ▼ 下移」按钮；
  - **右侧滑出抽屉 (Task Drawer)**：内置 16 种常用插件 Schema 字典（涵盖核心命令、文件、服务、包管理，以及用例高频使用的 `debug`、`set_fact`、`setup`），动态渲染字段，带必填标记、占位提示与高级执行控制（条件 CEL `when`、变量 `register`、忽略错误 `ignore_errors`、重试 `retries`/`delay`、标签 `tags`、迭代 `loop`、委派 `delegate_to`、单次 `run_once`、提权覆盖 `become`/`become_user`/`become_method`、触发器 `notify`、判定 `failed_when`/`changed_when`）；
  - **受控清单与多层级变量配置 (Target Hosts & Inventory & Variables)**：
    - 支持受控目标表达式（`hosts: all`）；
    - **主机全局默认变量 (All Vars)**：提供 `inventory.all.vars` 专属展开编辑卡片；
    - **剧本内置受控分组与组变量 (Group Vars)**：支持添加/删除主机组，并在各组卡片上提供「📝 组变量」专属模态框（对应 `inventory.<group>.vars`）；
    - **剧本全局变量 (Playbook Vars)**：提供 Play 阶段级顶层变量（`vars: {...}`）展开式键值对编辑器；
  - **角色体系集成 (Roles)**：
    - 对接原生角色加载机制（`role_loader.go`），支持从系统角色库或自定义目录引入角色包（包含预设任务、变量与处理程序）；
    - 界面提供角色胶囊展示、快速绑定与移除功能，自动与 YAML `roles: [...]` 双向同步；
- **Playbook YAML 实时语法校验与双向无损序列化**：
  - 基于 `js-yaml` 实现即时语法解析，捕获 `YAMLException`；
  - 语法错误时呈现红色警示条并精确提示行号与原因（如 `⚠️ 语法错误 (第 12 行): duplicated mapping key`），保存按钮自动置灰拦截；合法时呈现绿色校验通过徽章；
  - 解析器（`parsePlaybookYaml`）与反序列化器（`dumpPlaybookYaml`）保证在可视化编排与 YAML 源码间切换、编辑、保存时实现 100% 双向无损互转与就地持久化。

### 3.7 全局运行参数配置 (`GlobalConfig.tsx`, `Sidebar.tsx`)
- 侧边栏一级导航常驻「🎛️ 全局配置」入口；
- 纯白现代卡片分区展示：
  1. 默认 SSH 端口、默认用户、密钥路径、密码；
  2. 全局提权配置（Become 提权开关、方法 sudo/su、目标用户）；
  3. **敏感数据加密密钥 (Ansible Vault Password)**：原位于系统设置页，现已规范迁移至全局配置中统一管理，支持安全输入、显示切换及 `localStorage` 自动持久化；
  4. 引擎调度并发数（Concurrency）、连接超时时间及日志输出等级。

### 3.8 全量多语言国际化深度适配 (`i18n/index.tsx`, 全页面组件)
- 建立统一双语国际化中心 (`I18nProvider`, `useI18n`)，支持中英双语即时切换：
  - **侧边栏 (Sidebar)**：一级导航、工作区分组、底部引擎状态全面国际化；
  - **全局配置 (GlobalConfig)**：四大配置卡片、输入标签、提示说明与保存状态 100% 国际化；
  - **系统设置 (Settings)**：语言外观、桌面通知与本地存储全量国际化，精简冗余项；
  - **剧本工作台 (Projects)**：项目列表、三大指标卡、三级 Tabs、目标清单表单、紧凑任务表格、调序手柄、任务抽屉 (TaskDrawer)、YAML 诊断提示与两个弹窗 100% 覆盖；
  - **资产管理 (Inventory)**：4 张指标概览卡、分段药丸切换、主机/分组表格、探测状态、弹窗表单 100% 覆盖；
  - **执行审计 (History)**：4 张审计指标卡、分段状态过滤器、执行流水表头、运行徽章、操作按钮全面国际化；
  - **控制台与 Diff (ExecutionConsoleModal, TerminalLog, DiffViewer)**：执行编号、回放状态、终止按钮、日志搜索/行数、自动滚屏、代码差异对比 100% 覆盖。
- 支持 `{lines}`、`{tasks}`、`{count}`、`{name}` 等动态参数正则插值。

---

## 4. 自动化验证与质量保障
- **前端门禁**：`npm test && npm run build`（TypeScript 严格模式 0 错误，打包 0 警告）；
- **后端门禁**：`go test -race ./...`（全工程竞态检测 100% 通过）；
- **原生打包验证**：`wails build` 成功输出 macOS 原生桌面包并正常运行。
