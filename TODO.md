# FleetKite TODO

登记计划中、开发中、未完成及暂缓的需求，并链接到对应文档。完成并验证后，在需求文档末尾更新状态及验收依据，并从此清单移除对应条目。

## 暂缓

- [执行引擎 v1 的架构改造](docs/requirements/ENGINE_HARDENING_REQUIREMENTS.md#7-v1-架构评审对照)。已完成模板渲染、主机变量初始化和本轮运行资源优化，保留对照表中的暂缓项。
- [在线插件分发](docs/requirements/PLUGIN_REQUIREMENTS.md#112-未完成--暂缓)。包括 Git 或 Registry 安装、在线发现和更新。当前继续使用本地目录或 ZIP 安装和审批。
- [团队 Web 控制台扩展](docs/requirements/REQUIREMENTS.md#72-未完成--暂缓)。包括资产、凭据、剧本编辑、终端和图形化授权管理。当前保留已有的项目运行和执行审计能力。
- [子进程插件运行时](docs/requirements/PLUGIN_REQUIREMENTS.md#112-未完成--暂缓)。涵盖依赖 CGO 或系统库等无法编译到 WASI 的插件。

## 开发中

- [官网与发布流水线](docs/requirements/WEBSITE_REQUIREMENTS.md)。`website/` 官网与两套 GitHub Actions 工作流已写好并通过本地构建与浏览器验证，等待仓库推送后由 CI 实测四个平台的桌面端构建与 Cloudflare Pages 部署。

## 需求文档

- [FleetKite 产品需求](docs/requirements/REQUIREMENTS.md)
- [一键安全体检与可控加固需求](docs/requirements/SECURITY_AUDIT_REQUIREMENTS.md)
- [定时任务中心与结果通知需求](docs/requirements/SCHEDULED_TASKS_REQUIREMENTS.md)
- [终端增强需求（1–3 梯队）](docs/requirements/TERMINAL_ENHANCEMENTS_REQUIREMENTS.md)
- [插件系统需求](docs/requirements/PLUGIN_REQUIREMENTS.md)
- [多文件任务、角色管理与执行语义增强需求](docs/requirements/ROLE_TASKS_AND_EXECUTION_REQUIREMENTS.md)
- [执行引擎缺陷修复与代码整理需求](docs/requirements/ENGINE_HARDENING_REQUIREMENTS.md)
- [官网与发布流水线需求](docs/requirements/WEBSITE_REQUIREMENTS.md)
