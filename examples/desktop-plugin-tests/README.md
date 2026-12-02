# FleetKite 桌面插件回归

本套件复用仓库的 CLI 回归用例。测试包一共包含 **24 个内置插件**，以及 `include_tasks`、`include_vars`。实际运行覆盖多少，取决于启用的用例和远端环境。

## 导入与运行

1. 准备测试包 ZIP。如果从源码生成，在仓库根目录执行 `sh examples/desktop-plugin-tests/prepare.sh`，再将脚本打印路径所在的整个目录压缩成 ZIP。
2. 在「剧本工作台」点「导入 YAML / ZIP」，选择测试包 ZIP。桌面会把素材装入该项目的专用目录，并打开导入的剧本。`reuse_smoke` 随包导入，可在「角色管理」左栏展开该项目后查看，也可从工作台的「包内角色」打开。
3. 选中导入的项目，在「目标主机与分组」为 `fk_plugin_test` 创建空分组。打开「资产管理」，仅把专用 Linux 测试机加入此组，并先确认该主机可以正常探测。剧本从桌面资产读取主机和 SSH 凭据。
4. 保存手工修改后点「运行」，选择「立即执行」。默认用例会创建临时目录等测试资源，需要实际执行。确认默认用例通过后，再逐项开启下表中的可选用例。可以在 Playbook YAML 的顶层 `vars` 改开关，也可以在该资产分组的变量表格填写同名布尔值 `true`。资产分组变量会覆盖剧本顶层同名变量。

默认用例使用 Linux、Bash、SFTP、GNU stat、tar、校验工具、Python 3 和 curl 或 wget。HTTP 临时服务只监听目标主机的 `127.0.0.1:18081`，端口检查需要 SSH TCP 转发支持。该回环端口应空闲。建议在专用测试机上运行，尤其是开启会安装包或创建账号、服务、容器的用例时。

## 覆盖分组

| 场景 | 默认 | 插件及要求 |
| --- | --- | --- |
| 核心执行、交互和文件 | 开启 | `setup`、`shell`、`set_fact`、`debug`、`assert`、`fail`、`file`、`stat`、`transfer_file`、`template`、`lineinfile`、`unarchive`、`wait_for`、`get_url`、`expect`，以及两个 include 特殊任务 |
| 本地 Git 仓库 | `enable_git` | `git`；目标需装 Git，用例只操作临时本地仓库 |
| 软件包查询 | `enable_packages` | Debian/Ubuntu 运行 `apt`，Red Hat 系运行 `yum`；至少用两种系统各跑一轮才能覆盖两者 |
| 临时账号和计划任务 | `enable_accounts` | `user`、`cron`；需要 root、useradd/userdel 和 crontab。加开 `enable_become` 可验证 sudo/su |
| 临时系统服务 | `enable_services` | `systemd`、`service`；需要正在运行 systemd 的主机和 root |
| Debian 本地包安装、重复执行、移除 | `enable_apt_install` | 增加 `apt` 写入场景；需要 Debian 系统、dpkg-deb 和 root |
| 容器启停与清理 | `enable_docker`、`enable_podman` | 分别测试 `docker`、`podman`；需要相应的引擎和已准备好的 `container_image` |

## 判断结果

- 执行状态应为「成功」，并且日志有 `FLEETKITE_PLUGIN_SUITE_PASSED`。完成标记出现在测试任务和清理结束后。
- 有些用例会故意触发错误，再由 `rescue` 校验预期结果。验收时以最终状态和后续断言结果为准。
- 文件下载的验证产物保存在测试工作空间的 `artifacts/<本轮目录名>/download.txt`。重复执行会创建独立的临时远端目录。
- 确认可选用例在任务明细中实际运行。只看到默认用例通过，表示验证了默认覆盖范围。

## 离线检查

安装或构建好 FleetKite CLI 后，在测试包目录执行：

```sh
sh verify.sh /path/to/fleetkite
```

脚本检查入口及包含文件的任务语法，并核对包内的 26 种任务类型。它使用文档示例 IP 做语法验证，实际的插件运行结果由桌面执行确认。
