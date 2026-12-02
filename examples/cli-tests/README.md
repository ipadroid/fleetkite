# 可复用 CLI 功能测试

CLI 的完整配置和参数说明见 [用户手册](../../USER_GUIDE.md)。

本目录提供可重复运行的 YAML、素材、断言和清理任务。另有独立的 [真机驱动](../../scripts/live_cli_test.py) 和 SSH 辅助程序。

这套 YAML 与原来的 **134 项回归检查并非一一对应**。进程退出码、Ctrl+C、耗时上限、Vault 加解密、JSON 输入/输出、日志脱敏验证，以及隔离 Debian 容器与 SSH 隧道的搭建，仍由 Python 驱动负责。这里的 YAML 是整理后的新配置，本轮完成离线校验，尚未用这些新文件重新连接服务器实测。

## 配置与运行

以下命令从项目根目录执行，需要 Go 1.25 及以上：

```sh
go build -o ./fleetkite ./cmd
go build -o ./bin/cli-example-runner ./scripts/cli-example-runner
cp examples/cli-tests/connection.example.yml examples/cli-tests/connection.local.yml
chmod 600 examples/cli-tests/connection.local.yml
```

编辑 `connection.local.yml`：填写目标 IP、端口、账号，以及私钥和 known_hosts 的**绝对路径**。示例中的 `192.0.2.10` 是文档保留地址。使用自己核验过的主机指纹，保持 `strict_host_key_check: true`。使用密码时删除 `default_key_path`，增加 `default_password`；也可以填写通过 CLI Vault 生成的密文，并在运行前设置 `FLEETKITE_VAULT_PASS`。

```sh
# 只校验主配置，不连接服务器
./bin/cli-example-runner --command validate

# 执行默认分组（核心、文件、HTTP/交互），显示 diff 并输出统计
./bin/cli-example-runner -- --log stdout --timeout 60s --diff \
  --json-summary /tmp/fleetkite-yaml-summary.json

# 查看目标；任务清单展示外层结构，include_tasks 的任务在运行时展开
./bin/cli-example-runner --command inspect
```

`cli-example-runner` 把私有连接配置的 `global`、`servers`、`inventory`、`concurrency`、`vars` 合并进所选 YAML，再调用真正的 CLI。连接配置覆盖同名默认值，列表整体替换；配置文件不做环境变量字符串插值。合并文件位于所选 YAML 同目录，权限为 `0600`，正常结束或 CLI 返回错误后删除，确保角色和素材的相对路径保持有效。`--` 后面的参数原样传给 CLI，CLI 退出码也会保留。`connection.local.yml`、合并文件、下载产物都已加入 `.gitignore`。

`full.yml` 需要与连接配置合并后运行，`tasks/*.yml` 是被包含的任务列表。也可以手动把连接配置字段加到 `full.yml`，再直接用 `fleetkite run --config` 执行。

## 分组与环境要求

在 `connection.local.yml` 的 `vars` 中设置开关。每一轮自动生成 `/tmp/ma_cli_XXXXXXXX` 作为目录和资源名前缀，可反复执行；文件、上传/下载、模板、配置行、解压、用户、计划任务、服务、包查询、Git、容器的重复操作都带有幂等性断言。

| 文件 | 开关 | 内容与要求 |
| --- | --- | --- |
| `tasks/core.yml` | `enable_core: true`，默认开启 | shell、setup、register、set_fact、debug、assert、fail、条件、列表/索引/字典循环、重试、block/rescue/always、异步轮询与 `async_status` 查询、include_vars/include_tasks、通知 handler、run_once、no_log 示例 |
| `tasks/files.yml` | `enable_files: true`，默认开启 | file、SFTP 上传/下载、stat 和 SHA256/MD5、模板及权限、lineinfile 备份/diff/删除、tar.gz 解压；需要 SFTP、tar、GNU stat、摘要工具 |
| `tasks/http.yml` | `enable_http: true`，默认开启 | get_url 请求头、摘要、403、错误摘要保留原文件；wait_for 路径/内容/端口；shell/expect 自动应答；需要 Python 3.8+、curl 或 wget，以及 SSH 端口转发权限 |
| `tasks/accounts.yml` | `enable_accounts: true` | 唯一名称临时用户的创建/修改/删除、禁用 cron；需要 root、useradd/userdel、crontab。额外开启 `enable_become: true` 测 sudo、su 切换到临时用户 |
| `tasks/services.yml` | `enable_services: true` | 创建独立 sleep unit，测试 systemd/service 启停、重启和布尔 enabled；需要 root、systemd、`/usr/bin/sleep` |
| `tasks/packages.yml` | `enable_packages: true` | RedHat 系列走 yum，Debian 系列走 apt；验证已安装 bash 和随机缺失包的状态，不更新索引，不安装 git 等依赖 |
| `tasks/apt-install.yml` | `enable_apt_install: true` | 仅 Debian：构建唯一名称、无依赖、无维护脚本的 deb，测试安装/重复查询/移除；需要 root、dpkg-deb，适合专用测试机 |
| `tasks/git.yml` | `enable_git: true` | 本地 bare/seed 仓库、clone、分支更新、拒绝脏工作区、force 更新；需要预装 git，不改全局 Git 配置 |
| `tasks/docker.yml` | `enable_docker: true` | Docker 创建、重复操作、停止、再启动和移除；需要运行中的引擎及本地已有镜像 |
| `tasks/podman.yml` | `enable_podman: true` | 同上，使用 Podman；镜像由 `container_image` 指定，默认 nginx，不映射端口 |
| `roles/reuse_smoke/` | 自动执行 | 验证相对路径角色加载 |

上述全部分组涉及 24 个内置插件，但 apt/yum 受系统类型限制，系统和容器分组默认关闭，**默认运行不等于 24 插件全部执行**。`enable_become` 随账号分组执行。不要用 `--tags` 选择 `full.yml` 的内部任务：初始化与清理也有依赖，分组选择请使用开关。

HTTP 服务只绑定远端 `127.0.0.1:18081`；如果端口已占用会失败，不接管已有服务。需要换端口时，同步替换 `tasks/http.yml` 中的全部 `18081`。下载产物保留在本机 `examples/cli-tests/artifacts/<本轮前缀>/download.txt`。

历史实测中，apt 在临时 Debian 容器中验证，Docker 命令通过 Podman 兼容层验证；这里没有把“原生 Docker daemon 已实测”作为结论。精确复现原来全部检查请使用 Python 驱动，它还负责隔离容器、临时 SSH 服务及独立验证。

## 单独验证 CLI 行为与失败路径

```sh
# dry-run 专用配置：两个 /tmp/ma_cli_check_* 路径都不应被创建
./bin/cli-example-runner -suite examples/cli-tests/dry-run.yml -- --check --log stdout

# 标签过滤：只输出 selected-task-ran
./bin/cli-example-runner -suite examples/cli-tests/tags.yml -- --tags selected --log stdout

# 故意失败：命令退出码应为 1
./bin/cli-example-runner -suite examples/cli-tests/negative/shell-exit.yml -- --log stdout
echo $?

# 超时用例必须指定短超时，否则 sleep 10 会正常结束
./bin/cli-example-runner -suite examples/cli-tests/negative/timeout.yml -- --timeout 2s --log stdout

# 未知插件应在语法检查阶段就被拒绝
./bin/cli-example-runner -suite examples/cli-tests/negative/unknown-plugin.yml --command validate
```

| 失败配置 | 预期 |
| --- | --- |
| `negative/fail.yml` | fail 插件使 CLI 退出 1 |
| `negative/assert.yml` | 假断言使 CLI 退出 1 |
| `negative/shell-exit.yml` | 远端 rc=7，CLI 退出 1 |
| `negative/failed-when.yml` | 成功命令被条件判为失败，退出 1 |
| `negative/invalid-when.yml` | 未定义变量使条件求值失败，命令不执行，退出 1 |
| `negative/invalid-until.yml` | 无效 until 不能被当成成功，退出 1 |
| `negative/timeout.yml` | 配合 `--timeout 2s`，超时退出 1 |
| `negative/async-exit.yml` | 异步任务 rc=4，CLI 退出 1 |
| `negative/unknown-plugin.yml` | `validate` 应退出 2 |
| `negative/transfer-size.yml` | 上传超过 2 字节上限，退出 1；不要在连接配置中覆盖此安全测试的大小上限 |

负例需要检查进程退出码，不能把“CLI 非零退出”直接判为测试框架失败。错误摘要和 HTTP 403 在主套件内通过 rescue 后断言验证。`full.yml` 需要真实创建素材后再执行后续步骤，因此不要对它整体使用 `--check`；使用独立的 `dry-run.yml`。

## 清理与离线验证

`full.yml` 使用 `always` 调用 `tasks/cleanup.yml`，只处理本轮唯一目录、带所有权标记的账号、服务、包和容器；关键清理失败时保留目录和标记。正常结束会删除远端测试目录，本机下载产物保留供检查。断网或强制终止可能阻止远端清理：将日志中的目录和名称填到 `cleanup.yml` 的 `vars`，再运行：

```sh
./bin/cli-example-runner -suite examples/cli-tests/cleanup.yml -- --log stdout --timeout 60s
```

离线校验不需要真实凭据或服务器：

```sh
go test ./scripts/cli-example-runner -v
./bin/cli-example-runner -connection examples/cli-tests/connection.example.yml --command validate
```

Go 检查递归解析所有任务包含文件、角色、素材路径和插件参数，使用与执行器相同的 include 解码方式；同时验证连接合并、布尔开关、临时配置权限、CLI 失败后删除文件及退出码传递。离线语法检查不会验证服务器工具、权限或网络是否满足要求。
