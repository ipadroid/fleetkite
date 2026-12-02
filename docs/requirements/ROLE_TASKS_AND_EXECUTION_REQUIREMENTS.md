# FleetKite 多文件任务、角色管理与执行语义增强需求

> 入口文档：[FleetKite 产品需求](REQUIREMENTS.md) · 任务跟踪：[TODO](../../TODO.md)

## 1. 背景与目标

当前 FleetKite 在角色、多文件任务组织和 Play 执行语义方面存在以下短板：

1. **角色多文件不可见、不可编辑**：桌面端角色管理仅读写固定的 4 个单文件（`tasks/main.yml`、`vars/main.yml`、`handlers/main.yml`、`templates/main.j2`），无法新建、展示、编辑或删除角色目录下的其他拆分任务文件、变量文件、处理器文件与多模板文件。
2. **项目级任务文件缺乏管理入口**：如 `fleetkite-desktop-plugin-tests` 一类通过主剧本 `include_tasks` 拆分的项目级任务文件（`tasks/*.yml` 及其他被引用的相对路径任务文件）在剧本工作台中无法浏览、创建或在线编辑。
3. **角色内 `include_tasks` / `include_vars` 路径基准与 Ansible 不一致**：角色入口任务当前以角色根目录作为基准路径，按 Ansible 习惯在 `tasks/main.yml` 中写 `file: install.yml` 无法自动定位到 `roles/<name>/tasks/install.yml`。
4. **缺少动态角色编排能力 `include_role`**：Play 级 `roles` 固定在 `tasks` 之前执行，缺少类似 Ansible 的 `include_role` 任务以按条件、循环或穿插顺序调用角色及其指定 `tasks_from` / `vars_from` / `handlers_from`。
5. **缺少 Play 默认 `gather_facts` 能力**：角色先于 Play 任务执行，若未在 Play 开始前自动采集主机事实，角色模板与条件无法直接使用 `fleetkite_*` 事实变量。

本需求旨在上述 5 个方面全面对齐 Ansible 常用心智模型，同时保持对既有 FleetKite 剧本与工作区的向后兼容。

---

## 2. 核心需求明细

### 2.1 Play 默认自动采集事实（`gather_facts`）

- Play 新增字段 `gather_facts?: boolean`，未显式设置时默认为 `true`（对齐 Ansible）；顶层平铺剧本支持 `gather_facts` 并透传至默认 Play。
- 当 `gather_facts` 为 `true` 时，Play 在执行 `roles` 与 `tasks` 之前，对每台匹配主机自动执行一次只读事实采集（复用内置 `setup` 插件）：
  - 写入当前主机变量库（`fleetkite_*`）并同步进跨 Play 的事实缓存（`hostvars`）。
  - 具备隐式 `always` 标签语义（普通 `--tags` 筛选不会跳过自动采集，显式 `--skip-tags always` 或 `gather_facts: false` 时跳过）。
  - 在 `--check` 差异预检模式下正常执行只读采集，保证后续预检任务与条件表达式具备事实变量。
  - `connection: local` 时在本机采集；非 `local` 且 `gather_facts: true` 时连接目标主机执行；纯离线或免连接场景显式设置 `gather_facts: false`。
- 剧本详情的 Play 配置区支持可视化查看与切换 `gather_facts`，YAML 双向编辑保留该字段。

### 2.2 角色内路径解析兼容 Ansible 与项目私有任务目录

- **角色内 `include_tasks` 路径解析**：
  - 优先相对当前任务文件所在目录（如 `roles/<name>/tasks/` 或其子目录）查找，其次尝试 `roles/<name>/tasks/`，最后回退兼容 `roles/<name>/`（保留既有 `file: tasks/foo.yml` 写法可用）。
  - 角色内被包含任务继续保留角色根目录语义，确保 `template.src`、`transfer_file.local_path`、本地 `unarchive.src` 仍相对角色根目录解析。
- **角色内 `include_vars` 路径解析**：
  - 优先相对 `roles/<name>/vars/` 查找，其次当前任务文件目录，最后回退兼容 `roles/<name>/`。
- **普通新建项目的私有任务目录**：
  - ZIP 导入项目沿用其独立 `project-bundles/<bundle>/` 目录；
  - 普通桌面项目（`BundleDirectory` 为空）的私有任务文件存放于该项目私有资产目录（`project-roles/<id>/` 下，如 `tasks/*.yml`），互不冲突；
  - 运行 `include_tasks` / `include_vars` 时优先查找项目私有目录，未命中再回退全局工作区 `BaseDir`；
  - 导出 CLI 配置包时自动打包项目私有目录下的 `tasks/` 及静态引用的附属文件。

### 2.3 动态角色任务 `include_role`

- 作为与 `include_tasks`、`include_vars` 同级的执行器特殊任务类型，接入配置校验、`schema` 目录、前端任务编排器与外置插件运行时审批校验。
- 支持参数（`args`）：
  - `name`（必填，字符串，支持模板渲染）：角色名，遵循现有查找优先级（项目角色 → 公共/工作区角色），校验单级安全目录名。
  - `tasks_from`（可选，默认 `main`）：相对 `roles/<name>/tasks/`，省略后缀时依次匹配 `.yml` / `.yaml`；禁止路径穿越。
  - `vars_from`（可选，默认 `main`）：相对 `roles/<name>/vars/`；未显式指定且文件不存在时忽略，显式指定不存在时报错。
  - `handlers_from`（可选，默认 `main`）：相对 `roles/<name>/handlers/`；未显式指定且文件不存在时忽略，显式指定不存在时报错。
- 执行行为：
  - 支持 `when`、`loop`、`tags`、`ignore_errors`、`delegate_to`、`become` 等通用控制字段。
  - 角色变量合并至当前主机 `VariableStore`；角色 handlers 动态注册到当前 Play 的 handlers 队列，供 `notify` 触发。
  - 角色内任务执行前经过外置插件锁与审批校验（与 `include_tasks` 一致）。
  - 导出 CLI 配置包时自动识别静态 `include_role` 引用的角色并递归打包。

### 2.4 角色管理页全 4 类目录多文件支持（方案 A）

- 左侧栏保持清晰的公共角色与项目角色列表结构不变。
- 右侧 4 个标签页（**任务定义 `tasks/`**、**角色变量 `vars/`**、**事件处理器 `handlers/`**、**渲染模板 `templates/`**）全部支持多文件管理：
  - 每个标签页在编辑工具栏用当前文件的可搜索下拉框切换该目录下的文件。入口文件置顶并保留保护标识，当前文件的未保存状态常显。旁边提供「新建文件」，当前文件的更多菜单提供重命名和删除；只输入新文件名时保留原目录。文件切换及删除沿用应用内确认，读取目标文件失败时保留当前草稿。
  - 公共角色与项目角色均具备同等的多文件读写、新建、重命名与删除能力；后端统一采用 `os.OpenRoot` 防路径穿越与符号链接越权，并保护角色入口文件 `tasks/main.yml`（或 `tasks/main.yaml`）不被删除或移走。
  - 保留双模式实时同步：`tasks/*.yml` 与 `handlers/*.yml` 支持可视化任务编排 + YAML 源码；`vars/*.yml` 支持键值对编辑器 + YAML 源码；`templates/*` 支持文本编辑与变量占位符插入。
  - 在任务可视化列表中点击 `include_tasks` 行的目标文件路径，可直接切换至该角色内对应任务文件；若文件尚未创建，支持一键新建并打开编辑。

### 2.5 剧本工作台项目级任务文件管理（双范围扫描）

- 扫描范围同时覆盖两类：
  1. 项目 `tasks/` 目录（含子目录）下的全部 `.yml` / `.yaml` 文件；
  2. 主剧本及已扫描任务文件中静态 `include_tasks` 引用的其他安全相对路径 `.yml` / `.yaml` 文件（如 `fixtures/included.yml`），已存在可直接编辑，尚未存在标出状态并支持一键创建。
- 剧本详情在编辑工具栏使用同款可搜索下拉框，主剧本置顶，按任务和引用文件分组，支持新建、重命名和删除。
- 切换到具体任务文件时，复用任务可视化编排 + YAML 源码双模式编辑器，并支持在主剧本或子任务文件的可视化列表中点击 `include_tasks` 行路径直接跳转/新建对应文件。
- 后端禁止通过项目任务文件接口读写 `roles/` 内文件、主剧本 `playbook.yml` 或越出项目目录的路径。

---

## 3. 验收标准

1. **核心执行器与 CLI**：
   - `go test -race -count=1 ./...`（主模块、SDK、Wails、plugin-sdk）全部通过。
   - 单元测试覆盖：`gather_facts` 默认开启与 `false` 关闭、`connection: local` 与远程 SSH 自动采集、角色直接读取自动采集的 `fleetkite_*` 事实、`checkMode` 自动采集；角色内 `include_tasks` / `include_vars` 优先相对 `tasks/` / `vars/` 且向后兼容角色根目录；`include_role` 的 `name` / `tasks_from` / `vars_from` / `handlers_from` / `when` / `loop` / `notify` / 外置插件校验 / CLI 导出；普通项目私有 `tasks/*.yml` 执行优先级与导出打包。
   - OrbStack 虚拟机（`fleetkite-test-noble` / `fleetkite-test-rocky`）实机集成验证：真实 SSH 下 Play 默认 `gather_facts`、角色内相对 `tasks/` 的 `include_tasks`、`include_role`（含 `tasks_from` 与 `notify` handler）及 `examples/desktop-plugin-tests` 回归通过。
2. **桌面端后端与前端**：
   - 公共角色与项目角色的 4 目录多文件 CRUD 安全测试（含路径穿越、符号链接拦截、`tasks/main.yml` 删除保护）。
   - 项目级任务文件扫描与 CRUD 测试（覆盖 ZIP bundle 项目与普通新建项目、双范围扫描、未创建引用文件一键创建）。
   - 前端 `npm test`（含中英文 i18n 全量键对等校验与新增单元测试）与 `npm run build` 通过。
   - 本机 `wails build` 构建 `wails-app/build/bin/FleetKite.app` 并通过 `codesign --verify --deep --strict`。

---

## 4. 状态与验收依据

| 模块 | 状态 | 验收依据 |
| --- | --- | --- |
| Play 默认 `gather_facts` | 已完成 | `config/config.go`、`executor/runner.go`、`plugins/setup.go`、`executor/ansible_compat_test.go` 与 `playbookParser.ts` / `Projects.tsx` 实现 Play 默认 `gather_facts: true`（含 `checkMode`、`connection: local`、`--tags`/`--skip-tags always` 与 `gather_facts: false`）；全量 4 个 Go 模块 `go test -race -count=1 ./...` 与 OrbStack Ubuntu 24.04 (`fleetkite-test-noble`) / Rocky Linux 10 (`fleetkite-test-rocky`) 真实 SSH（含 `--check`）实测通过 |
| 角色内路径兼容 Ansible 与项目私有任务目录 | 已完成 | `config/role_loader.go`、`executor/runner.go`、`executor/compensation.go` 与 `sdk/export.go` 实现角色内 `include_tasks`/`include_vars` 优先相对 `tasks/`/`vars/` 并向后兼容角色根目录，保持 `template.src`/`transfer_file.local_path` 相对角色根目录，并支持普通项目 `project-roles/<id>/` 私有任务目录优先解析与 CLI 导出打包；单元测试与 OrbStack 双机真实 SSH 验证通过 |
| `include_role` 任务与导出/校验 | 已完成 | `config/config.go`、`config/task_tags.go`、`internal/workflow/catalog.go`、`executor/runner.go`、`sdk/export.go`、`pluginSchema.ts` 与 `test-playbook.mjs` 实现 `include_role`（`name`、`tasks_from`、`vars_from`、`handlers_from`、`when`、`loop`、`notify` 动态注册 handlers、运行时插件审批与 CLI 导出）；`FLEETKITE_TEST_CLI` 联调校验、Go `-race` 测试与 OrbStack 双机真实 SSH 执行通过 |
| 角色全 4 目录多文件管理（后端 + 前端方案 A） | 已完成 | `sdk/role_files.go`、`wails-app/app.go`、`FileSwitchBar.tsx`、`ConfirmDialog.tsx`、`taskFilePaths.ts` 与 `Roles.tsx` 实现公共角色与项目角色全 4 个 Tab（`tasks`/`vars`/`handlers`/`templates`）多文件安全 CRUD（`os.OpenRoot` 防越权、原子写入、`tasks/main.yml(yaml)` 保护、`include_tasks` 行直达/一键创建与全应用内弹窗）；`sdk/role_files_test.go`、`wails-app/app_test.go` 与前端 `npm test`（含 1221 对 i18n 校验与 `test-multifile.mjs`）通过 |
| 角色文件紧凑选择器 | 已完成 | macOS 独立工作区的角色四个目录各含 24 个附加文件，验证搜索、回车切换、取消或确认放弃草稿、模板默认后缀，以及原目录重命名和删除后回到入口。前端全量测试、SDK 角色文件测试、Wails 打包和 macOS 严格签名校验通过。 |
| 剧本工作台项目级任务文件管理（双范围扫描） | 已完成 | `sdk/project_tasks.go`、`wails-app/app.go`、`ProjectTaskFileEditor.tsx` 与 `Projects.tsx` 实现 `tasks/` 目录 + 静态 `include_tasks` 引用双范围扫描（覆盖 ZIP bundle 与普通项目私有目录）、主剧本与任务文件切换编辑/新建/重命名/删除、缺失引用文件一键创建与任务行直达；`sdk/project_tasks_test.go`、`wails-app/app_test.go`、`npm test`、`npm run build`、`wails build` 与 `codesign --verify --deep --strict` 通过 |
