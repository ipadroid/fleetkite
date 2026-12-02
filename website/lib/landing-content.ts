import type { Lang } from '@/lib/i18n';

export type LandingContent = {
  badge: string;
  title: string;
  subtitle: string;
  start: string;
  install: string;
  /** The answer-shaped paragraph: one self-contained block that names the
   * product, the category, the licence and the differentiators, so an engine
   * can quote it without stitching two pages together. */
  about: string;
  featuresTitle: string;
  features: {
    icon: 'terminal' | 'inventory' | 'playbook' | 'cli';
    title: string;
    body: string;
  }[];
  stepsTitle: string;
  steps: { title: string; body: string }[];
  faqTitle: string;
  faq: { q: string; a: string }[];
  footer: { copyright: string; platforms: string };
};

const content: Record<Lang, LandingContent> = {
  zh: {
    badge: '开源 · 跨平台 · 无 Agent',
    title: 'FleetKite：轻量原生的 SSH 工作台与批量运维工具',
    subtitle:
      '平时是一套干净顺手的 SSH 终端与 SFTP 文件工作台；需要同时管理几台到上百台 Linux 服务器时，不用折腾 Python 环境，也不需要在受控端预装守护进程——勾选主机即可只读巡检、广播命令、预检差异并执行剧本。',
    start: '快速开始',
    install: '下载',
    about:
      'FleetKite 是一款用 Go 编写的开源 SSH 自动化运维工具，也是一套原生跨平台的 SSH 桌面工作台。它读取 YAML 或 JSON 剧本，在远程 Linux 主机上执行任务，不需要在被控端安装常驻 Agent；桌面端在此之上提供多标签终端、SFTP 面板、资产管理、一键只读巡检、安全体检、可视化剧本编排与执行审计。桌面端与单文件 CLI 共用同一套执行器与 27 个内置插件，并附带只读 MCP 服务，让 AI 助手在完全离线的前提下帮你编写和校验剧本。',
    featuresTitle: '核心能力',
    features: [
      {
        icon: 'terminal',
        title: '现代 SSH 终端与 SFTP 工作台',
        body: '多标签与本机终端混合分屏、主机环境色标、⌘/Ctrl+K 快速打开主机、关键词实时高亮、输出搜索与 URL 点击；独立的 SFTP 通道异步上传下载，支持拖放、断点续传与跟随终端目录。',
      },
      {
        icon: 'inventory',
        title: '资产管理、清单导入与一键巡检',
        body: '一键导入静态 Ansible YAML / INI 清单或 OpenSSH ~/.ssh/config，命名 SSH 凭证库与主机密钥指纹核验；勾选最多 32 台主机执行只读巡检，或在独立安全体检工作台跑 8 项无 Agent 基线扫描并输出健康评分。',
      },
      {
        icon: 'playbook',
        title: '可视化剧本编排、差异预检与执行审计',
        body: '表格拖拽与 YAML 源码双向同步的编排工作台，公共与项目角色 4 目录管理，block / rescue / always 嵌套；执行前 --check 预演与 --diff 差异输出，执行后保留逐主机事件、变更差异与离线 HTML 报告。',
      },
      {
        icon: 'cli',
        title: '单文件 CLI、只读 MCP 与沙箱插件',
        body: '自动化友好的 CLI（--format json、--history、--report-html、fleetkite vault / schema / diagnose）；只读 MCP 服务暴露 7 个离线工具；JavaScript 与 Go/Wasm 双引擎外置插件经内容寻址安装、锁定与本机审批。',
      },
    ],
    stepsTitle: '从连上第一台机器到批量执行',
    steps: [
      {
        title: '导入主机清单',
        body: '在资产管理里导入 ~/.ssh/config 或 Ansible Inventory，或直接用单文件 CLI 跑一份剧本。',
      },
      {
        title: '只读巡检验证连通性',
        body: '勾选主机执行只读巡检，首次连接时核对 SHA-256 指纹，把资产与凭据一并收进本地加密库。',
      },
      {
        title: '编排并预检差异',
        body: '把常用命令存进快捷指令库，勾选几条生成可复用剧本，在终端旁直接预检再运行。',
      },
      {
        title: '复盘与排障',
        body: '在执行审计里点击失败主机，一键直连该主机的 SSH 终端排障。',
      },
    ],
    faqTitle: '常见问题',
    faq: [
      {
        q: 'FleetKite 和 Ansible 是什么关系？',
        a: 'FleetKite 借鉴了 Ansible 的部分概念（inventory、group_vars、host_vars、roles、handlers、become、tags、serial、check mode、diff），但不是 Playbook 的完整兼容实现：条件表达式使用 CEL 而非 Jinja2，模板只支持项目实现的变量访问与有限过滤器，任务写法固定为 name / type / args。',
      },
      {
        q: '需要在被控端安装 Agent 吗？',
        a: '不需要。核心引擎由 Go 编写，直接复用目标 Linux 主机已有的 OpenSSH、SFTP 与基础 Unix/Linux 工具链，并支持 ProxyJump 多跳跳板机与 known_hosts 严格指纹核验。',
      },
      {
        q: '数据会被上传到云端吗？',
        a: '不会。无需注册账号、不强制云同步；主机资产、SSH 凭据、快捷指令、交互宏与工作区均本地加密保存，并可通过 .fkbackup 单文件离线迁移。',
      },
      {
        q: '桌面端和 CLI 的行为一致吗？',
        a: '一致。桌面编排好的项目可一键导出为 CLI 配置包，放到 CI/CD 或跳板机里用单文件 fleetkite 执行，两者共用同一执行器与插件实现。',
      },
    ],
    footer: {
      copyright: 'FleetKite · 开源项目',
      platforms: 'macOS · Windows · Linux',
    },
  },
  en: {
    badge: 'Open source · Cross-platform · Agentless',
    title: 'FleetKite: a native SSH workbench and batch operations tool',
    subtitle:
      'Most days it is a clean, quick SSH terminal and SFTP file workbench. When you need to manage a handful or a hundred Linux servers at once, you need no Python environment and no agent on the managed host: select the hosts to run read-only inspections, broadcast commands, preview diffs and execute playbooks.',
    start: 'Get started',
    install: 'Download',
    about:
      'FleetKite is an open-source SSH automation tool written in Go, and a native cross-platform SSH desktop workbench around it. It reads YAML or JSON playbooks and runs tasks on remote Linux hosts without installing a resident agent; on top of that the desktop app adds multi-tab terminals, an SFTP panel, asset management, one-click read-only inspection, security audits, visual playbook authoring and execution audit. The desktop app and the single-file CLI share one executor and 27 built-in plugins, and a read-only MCP service lets AI assistants write and validate playbooks entirely offline.',
    featuresTitle: 'What it does',
    features: [
      {
        icon: 'terminal',
        title: 'A modern SSH terminal and SFTP workbench',
        body: 'Multi-tab and local split panes, per-host colour labels, ⌘/Ctrl+K host switcher, live keyword highlighting, output search and clickable URLs; a separate SFTP channel moves files without blocking the terminal, with drag-and-drop, resumable transfers and follow-CWD.',
      },
      {
        icon: 'inventory',
        title: 'Assets, inventory import and one-click inspection',
        body: 'Import static Ansible YAML / INI inventories or OpenSSH ~/.ssh/config, keep credentials in a named library, and verify host key fingerprints on first contact; select up to 32 hosts for read-only inspection, or run 8 agentless baseline checks in the security audit workbench with a 0-100 score.',
      },
      {
        icon: 'playbook',
        title: 'Visual playbook authoring, diff preview and audit',
        body: 'A table-driven workbench that stays in sync with the YAML source, public and project roles across 4 directories, and nested block / rescue / always; --check dry runs and --diff output before anything changes, and every run leaves per-host events, diffs and an offline HTML report behind.',
      },
      {
        icon: 'cli',
        title: 'A single-file CLI, a read-only MCP service and sandboxed plugins',
        body: 'An automation-friendly CLI (--format json, --history, --report-html, fleetkite vault / schema / diagnose); a read-only MCP service exposing 7 offline tools; and external plugins in JavaScript or Go/Wasm, installed by content address, locked and approved per machine.',
      },
    ],
    stepsTitle: 'From the first connection to a batch run',
    steps: [
      {
        title: 'Import your inventory',
        body: 'Import ~/.ssh/config or an Ansible Inventory in the asset manager, or point the single-file CLI at a playbook.',
      },
      {
        title: 'Inspect to verify connectivity',
        body: 'Select hosts for a read-only inspection, confirm the SHA-256 fingerprint on first contact, and keep assets and credentials in the encrypted local store.',
      },
      {
        title: 'Author and preview the diff',
        body: 'Save the commands you repeat into the quick-command library, pick a few to generate a reusable playbook, and preview it beside the terminal before running it.',
      },
      {
        title: 'Review and troubleshoot',
        body: 'Click a failed host in the execution audit to open its SSH terminal directly.',
      },
    ],
    faqTitle: 'Questions',
    faq: [
      {
        q: 'How does FleetKite relate to Ansible?',
        a: 'FleetKite borrows some Ansible concepts (inventory, group_vars, host_vars, roles, handlers, become, tags, serial, check mode, diff), but it is not a fully compatible Playbook implementation: conditions use CEL rather than Jinja2, templates support only the project’s own variable access and filter set, and tasks are written as name / type / args.',
      },
      {
        q: 'Do I need an agent on the managed host?',
        a: 'No. The engine is written in Go and reuses the OpenSSH, SFTP and base Unix/Linux tooling already on the target host, with ProxyJump multi-hop support and strict known_hosts fingerprint verification.',
      },
      {
        q: 'Is any of my data uploaded to the cloud?',
        a: 'No. There is no account to create and no mandatory sync; host assets, SSH credentials, quick commands, interaction macros and the workspace are all stored encrypted locally and migrate as a single .fkbackup file.',
      },
      {
        q: 'Do the desktop app and the CLI behave the same?',
        a: 'Yes. A project authored on the desktop exports to a CLI config bundle that runs under the single-file fleetkite in CI or on a jump host; both share the same executor and plugin implementations.',
      },
    ],
    footer: {
      copyright: 'FleetKite · Open source',
      platforms: 'macOS · Windows · Linux',
    },
  },
};

export const landing = content;
