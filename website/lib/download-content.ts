import type { Lang } from '@/lib/i18n';

export type DownloadPlatform = {
  id: 'macos' | 'windows' | 'linux';
  name: string;
  /** The asset file names inside the GitHub release, in download order. */
  assets: string[];
  /** How the user installs what they just downloaded. */
  install: string[];
  note?: string;
};

export type FallbackRelease = {
  tagName: string;
  publishedAt: string;
  url: string;
  lines: string[];
};

export type ReleaseNotesContent = {
  title: string;
  subtitle: string;
  loadingLabel: string;
  latestBadge: string;
  fallbackBadge: string;
  fallbackNotice: string;
  publishedPrefix: string;
  viewRelease: string;
  viewAllReleases: string;
  retry: string;
  emptyBody: string;
  fallback: FallbackRelease;
};

export type DownloadContent = {
  title: string;
  description: string;
  releases: string;
  platforms: DownloadPlatform[];
  cliTitle: string;
  cliDescription: string;
  cliCommand: string;
  buildTitle: string;
  buildDescription: string;
  buildSteps: string[];
  releaseNotes: ReleaseNotesContent;
};

const content: Record<Lang, DownloadContent> = {
  zh: {
    title: '下载 FleetKite',
    description:
      '桌面端提供 macOS、Windows 与 Linux 构建；单文件 CLI 可直接用 Go 构建，或从发布页下载预编译二进制。',
    releases: '前往 GitHub Releases',
    platforms: [
      {
        id: 'macos',
        name: 'macOS',
        assets: ['FleetKite-macos-arm64.app.zip', 'FleetKite-macos-amd64.app.zip'],
        install: [
          '下载与你的机器匹配的架构：Apple 芯片选 arm64，Intel 选 amd64。',
          '解压后得到 FleetKite.app，拖入「应用程序」文件夹。',
          '首次启动若被 Gatekeeper 拦截，在「系统设置 → 隐私与安全性」中点击「仍要打开」。',
        ],
      },
      {
        id: 'windows',
        name: 'Windows',
        assets: ['FleetKite-windows-amd64.exe'],
        install: [
          '下载 FleetKite-windows-amd64.exe。',
          '双击运行即可；桌面端依赖系统自带的 Microsoft Edge WebView2 运行时。',
        ],
      },
      {
        id: 'linux',
        name: 'Linux',
        assets: ['FleetKite-linux-amd64.tar.gz'],
        install: [
          '下载并解压 FleetKite-linux-amd64.tar.gz。',
          '把 FleetKite 放入 PATH 中的目录，例如 /usr/local/bin。',
          '桌面端需要系统已安装 WebKitGTK 4.1 与 GTK 3 运行时（Debian/Ubuntu：libwebkit2gtk-4.1-0 libgtk-3-0）。',
        ],
      },
    ],
    cliTitle: '单文件 CLI',
    cliDescription:
      'CLI 与桌面端共用同一执行器，适合放进 CI/CD、跳板机或任何有 Go 1.25+ 的机器上。',
    cliCommand: 'go build -o ./fleetkite ./cmd',
    buildTitle: '从源码构建桌面端',
    buildDescription: '需要 Go 1.25+、Node.js 22+ 与 Wails v2 CLI。',
    buildSteps: [
      'cd wails-app',
      'npm --prefix frontend install',
      'wails build',
      '产物位于 wails-app/build/bin/（macOS 为 FleetKite.app）。',
    ],
    releaseNotes: {
      title: '版本发布说明',
      subtitle: '仅展示已正式发布的最新版本；数据优先实时获取自 GitHub Releases。',
      loadingLabel: '正在获取最新发布说明…',
      latestBadge: '最新发布',
      fallbackBadge: '已记录摘要',
      fallbackNotice:
        '暂时无法从 GitHub 获取最新版本，当前仅展示已记录的 v0.1.0 发布摘要，可能并非最新版本。',
      publishedPrefix: '发布于',
      viewRelease: '查看该版本详情',
      viewAllReleases: '查看全部发布',
      retry: '重试',
      emptyBody: '该版本未填写正文说明，请前往 GitHub Releases 查看详情。',
      fallback: {
        tagName: 'v0.1.0',
        publishedAt: '2026-12-02T14:59:54Z',
        url: 'https://github.com/ipadroid/fleetkite/releases/tag/v0.1.0',
        lines: [
          'FleetKite 的首个公开版本。它将 SSH 终端、SFTP 文件管理和无 Agent 的 Linux 批量运维整合到同一个桌面工作台，并提供独立 CLI。',
          '- 桌面版支持多机巡检、可视化剧本编排、变更预检与执行审计。',
          '- 桌面下载支持 macOS（Apple 芯片和 Intel）、Windows amd64 和 Linux amd64。CLI 支持 macOS 和 Linux 的 amd64／arm64，以及 Windows amd64。',
          '- 资产列表提供 SHA-256 校验文件。',
        ],
      },
    },
  },
  en: {
    title: 'Download FleetKite',
    description:
      'The desktop app is built for macOS, Windows and Linux; the single-file CLI can be built with Go or downloaded as a prebuilt binary.',
    releases: 'Go to GitHub Releases',
    platforms: [
      {
        id: 'macos',
        name: 'macOS',
        assets: ['FleetKite-macos-arm64.app.zip', 'FleetKite-macos-amd64.app.zip'],
        install: [
          'Download the build that matches your machine: arm64 for Apple silicon, amd64 for Intel.',
          'Unzip it to get FleetKite.app, then drag it into your Applications folder.',
          'If Gatekeeper blocks the first launch, click "Open Anyway" under System Settings → Privacy & Security.',
        ],
      },
      {
        id: 'windows',
        name: 'Windows',
        assets: ['FleetKite-windows-amd64.exe'],
        install: [
          'Download FleetKite-windows-amd64.exe.',
          'Run it; the desktop app uses the Microsoft Edge WebView2 runtime that ships with Windows.',
        ],
      },
      {
        id: 'linux',
        name: 'Linux',
        assets: ['FleetKite-linux-amd64.tar.gz'],
        install: [
          'Download and extract FleetKite-linux-amd64.tar.gz.',
          'Put the FleetKite binary in a directory on your PATH, such as /usr/local/bin.',
          'The desktop app needs the WebKitGTK 4.1 and GTK 3 runtimes (Debian/Ubuntu: libwebkit2gtk-4.1-0 libgtk-3-0).',
        ],
      },
    ],
    cliTitle: 'The single-file CLI',
    cliDescription:
      'The CLI shares one executor with the desktop app, which makes it the right fit for CI/CD, jump hosts and any machine with Go 1.25+.',
    cliCommand: 'go build -o ./fleetkite ./cmd',
    buildTitle: 'Build the desktop app from source',
    buildDescription: 'Requires Go 1.25+, Node.js 22+ and the Wails v2 CLI.',
    buildSteps: [
      'cd wails-app',
      'npm --prefix frontend install',
      'wails build',
      'The build lands in wails-app/build/bin/ (FleetKite.app on macOS).',
    ],
    releaseNotes: {
      title: 'Release notes',
      subtitle: 'Only official releases are shown, loaded live from GitHub Releases when available.',
      loadingLabel: 'Loading the latest release notes…',
      latestBadge: 'Latest release',
      fallbackBadge: 'Archived summary',
      fallbackNotice:
        'Unable to reach GitHub for the latest release right now. Showing the recorded summary for v0.1.0, which may not be the latest version.',
      publishedPrefix: 'Published',
      viewRelease: 'View release on GitHub',
      viewAllReleases: 'View all releases',
      retry: 'Retry',
      emptyBody: 'No release notes body was provided. View the full details on GitHub Releases.',
      fallback: {
        tagName: 'v0.1.0',
        publishedAt: '2026-12-02T14:59:54Z',
        url: 'https://github.com/ipadroid/fleetkite/releases/tag/v0.1.0',
        lines: [
          "FleetKite's first public release brings together an SSH terminal, SFTP file management, and agentless Linux automation in a desktop workbench and a standalone CLI.",
          '- Desktop builds are available for macOS (Apple silicon and Intel), Windows amd64, and Linux amd64.',
          '- CLI builds cover macOS and Linux (amd64/arm64) as well as Windows amd64.',
          '- SHA-256 checksums are included with the release assets.',
        ],
      },
    },
  },
};

export const download = content;
