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
  },
};

export const download = content;
