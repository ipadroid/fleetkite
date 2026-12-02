# 需求文档

- 新增或变更需求都在[产品总需求](docs/requirements/REQUIREMENTS.md)留入口。插件需求详见[插件系统需求](docs/requirements/PLUGIN_REQUIREMENTS.md)。其他较大需求在 `docs/requirements/` 单列专题并更新[文档索引](docs/README.md)。总需求为这些文档补充摘要和链接。
- 计划中、开发中、未完成或暂缓的需求登记到 [TODO](TODO.md)，附需求链接。验证完成后，在需求文档状态章节标记「已完成」并注明验收依据，再移出 TODO。

## 官网同步

- 用户可见的功能、界面入口、CLI 命令、插件参数或安装方式变更时，同步更新仓库文档和 `website/` 对应的中英文页面。修改内置插件接口后，按[官网说明](website/README.md)重新生成插件参考。纯内部改动检查文档是否受影响即可。
- 官网有改动时，在 `website/` 运行 `npm run build` 验证，并随功能改动一起提交。
- 交付时用中文说明官网是否受影响、更新了哪些页面及验证结果。

# 智能体分工

- 主智能体负责需求分析、复杂功能与架构设计、故障诊断、关键结果复核和最终验收。简单任务直接完成。重大重构先定方案，再按边界拆分任务。
- 子智能体按给定范围开发、自测或执行例行测试与回归。经 T3 委派，每次使用独立工作树。简述上下文、需求、设计、开发边界、测试环境、验收条件和所需证据。执行方记录结果与偏差，超出方案交回主智能体判断。主智能体独立验收。
- Gemini 首选 Antigravity（`antigravity`）的 `gemini-4-hydrogen`。额度耗尽或服务不可用时，改用可用的备用模型，沿用相同任务限制。
  - OpenCode（`opencode`）用 `minimax/MiniMax-M3.1-Flash`。Claude（`claudeAgent`）用 `MiniMax-M3.1-Flash`。
  - 备用模型若严重偏离方案、结论错误或缺少可复核证据，由主智能体接手核查并暂停使用，经小范围验证后恢复。
- 用户提到「原来的 agent」时，按子智能体名称、已分配任务和委派记录定位并接续原线程。无法定位或接续时先说明，另起替代线程须经用户同意。独立任务可另行委派。

# 本地集成测试

用户授权在以下本机 OrbStack 虚拟机上测试 FleetKite 脚本、SSH、SFTP 和剧本。

| 虚拟机 | 系统 | SSH 主机名 |
| --- | --- | --- |
| `ubuntu` | Ubuntu 24.10（旧环境兼容） | `ubuntu.orb.local` |
| `fleetkite-test-noble` | Ubuntu 24.04 LTS | `fleetkite-test-noble.orb.local` |
| `rocky` | Rocky Linux 10 | `rocky.orb.local` |
| `fleetkite-test-rocky` | Rocky Linux 10 测试克隆 | `fleetkite-test-rocky.orb.local` |

- 测试前用 `orbctl list` 确认目标和运行状态，按需启动。可用 `orbctl run -m <虚拟机名> <命令>` 在机内执行。SSH 使用已配置的测试凭证，仓库仅存示例值。产物放在机内专用临时目录。
- 可能影响系统、登录或数据，或难以回滚的测试，须先用 `orbctl clone <源虚拟机> <克隆名>` 克隆。使用唯一的 `fleetkite-test-` 前缀名称，启动后确认目标。仅操作克隆的虚拟磁盘，避开宿主机挂载目录和共享服务。记录克隆名、关键步骤和结果。

# 打包与 GitHub 发布

- 仓库根目录的 [VERSION](VERSION) 是各平台 CLI 和桌面端的唯一版本来源。CLI 的 `fleetkite version` 和桌面端设置页在本地构建显示 `0.1.0-dev`，正式构建显示 `0.1.0`。macOS 和 Windows 的原生包元数据使用数字版本。
- CLI 用 `./build.sh` 构建。开发改动合入当前分支后，主智能体用 Node 26 从仓库根目录运行 `GOTOOLCHAIN=go1.26.0 bash scripts/build-desktop.sh` 打包桌面端。
- 用 `codesign --verify --deep --strict` 校验 `wails-app/build/bin/FleetKite.app`，交付时附上应用包路径。仅清理本次构建产生的源码变动，保留用户原有改动。
- 发版时提交 `VERSION` 并推送分支，再给对应提交打标签并推送（首版为 `v0.1.0`）。普通分支推送不触发发布构建。
- GitHub Actions 校验标签与该提交的 `VERSION` 一致，再用同一套脚本构建并上传到 Release 草稿。核对草稿和产物后手动发布。详见[版本管理](docs/requirements/WEBSITE_REQUIREMENTS.md#release-version)。
- Linux 发布 amd64 和 arm64 的 CLI，以及 amd64 桌面端。桌面端以可执行文件的 `.tar.gz` 压缩包分发，版本在应用设置页查看。
