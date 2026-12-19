#!/usr/bin/env python3
"""Generate the plugin reference pages for the documentation site.

The parameter tables come from the engine itself
(`fleetkite plugins show --format json`), so the documented parameters cannot
drift from the registered ones. The prose — what a plugin is for, how it
behaves under `--check`, what it registers — lives here, because that part is
judgement rather than machine-readable fact.

Run from the repository root:

    go build -o /tmp/fleetkite ./cmd
    python3 website/scripts/gen-plugin-docs.py /tmp/fleetkite

The two generated pages are committed; re-run this script and commit the
result when the engine's plugin surface changes.
"""

import json
import os
import re
import subprocess
import sys
from pathlib import Path

# --- prose ---------------------------------------------------------------
# Each entry: (purpose, behaviour, register fields, example)
PROSE = {
    "include_tasks": (
        "运行到达该步骤时从本地读取一个 YAML 任务列表文件并按顺序展开执行。`validate` / `inspect` 对主剧本离线校验时仅记录声明，实际内容在运行期加载；支持继承父任务的 `when`（逐一评估）、`tags`、`become*`、`connection`、`delegate_to`。",
        "在角色内优先按 `当前任务目录 -> roles/<name>/tasks/ -> roles/<name>/` 查找目标文件。",
        "—",
        """```yaml
- name: 加载发行版专属软件安装流程
  type: include_tasks
  when: "fleetkite_os_family == 'Debian'"
  args:
    file: "tasks/debian_setup.yml"
```""",
    ),
    "include_vars": (
        "读取 YAML 字典文件并即时合并进当前主机当前 Play 的 `VariableStore`（覆盖同名已有变量）。",
        "在角色内优先按 `roles/<name>/vars/ -> 当前任务目录 -> roles/<name>/` 查找。",
        "—",
        """```yaml
- name: 加载对应环境配置变量
  type: include_vars
  args:
    file: "vars/{{ app_env }}.yml"

- name: 引用刚合入的变量
  type: debug
  args:
    msg: "Loaded API endpoint: {{ api_base_url }}"
```""",
    ),
    "include_role": (
        "按需在任意任务位置、配合 `when` / `loop` 执行指定角色的任务文件，并将该角色的变量与 `handlers` 动态合入当前主机与当前 Play 队列。",
        "`vars_from` 未显式指定且默认 `main` 不存在时跳过，显式指定不存在时报错。",
        "—",
        """```yaml
- name: 执行数据库备份子流程
  type: include_role
  when: "'db' in group_names_hint"
  args:
    name: postgres
    tasks_from: backup
    vars_from: prod
    handlers_from: main
```""",
    ),
    "shell": (
        "在远程 SSH 主机执行命令，或在 `connection: local` 下调用本机 `/bin/sh -c`（Windows 下 `cmd.exe`）执行命令；亦内置可选交互问答对 `expect_pairs`。",
        "`--check` 跳过；支持 `connection: local`、`become`、`async` / `poll`。命令退出码非 0 时任务状态为 `failed`（但仍返回以下字段），若需将非零退出码当作正常检查请配合 `ignore_errors: true` 或 `failed_when` / `changed_when`。",
        "同步模式返回 `rc`（退出码）、`stdout`（标准输出与错误合并文本）、`stdout_lines`（按行拆分）。异步发射返回 `fleetkite_job_id`、`pid`、`started`、`output_file`；`poll > 0` 轮询结束后追加 `finished`、`rc`、`stdout`。",
        """```yaml
- name: 查询 Nginx 版本（只读不报 changed）
  type: shell
  changed_when: "false"
  args:
    command: "nginx -v 2>&1"
  register: nginx_ver

- name: 校验输出内容
  type: assert
  args:
    that:
      - "nginx_ver.rc == 0"
      - "'nginx/' in nginx_ver.stdout"
```""",
    ),
    "async_status": (
        "查询之前由 `shell` 配 `async > 0, poll: 0` 启动的远端异步任务。",
        "只读查询，支持 `--check`；多次查询安全，不会清理 `/tmp/<jid>`。被查询任务以非零退出码结束时，结果中记录真实 `rc`，但查询动作自身不会报错中断。",
        "运行中返回 `fleetkite_job_id`、`finished: false`；已完成返回 `fleetkite_job_id`、`finished: true`、`rc`、`stdout`。",
        """```yaml
- name: 轮询等待异步构建完成
  type: async_status
  args:
    jid: "{{ reindex_job.fleetkite_job_id }}"
  register: job_state
  until: "job_state.finished == true"
  retries: 20
  delay: 2
```""",
    ),
    "expect": (
        "为带交互提示（如初始化脚本、密码确认、`passwd` 等）的命令提供正则匹配与自动回复（支持从 Vault 解密安全应答文本）。",
        "`--check` 跳过；仅 SSH；支持 `become`；强烈建议涉密任务开启 `no_log: true`。",
        "`command`（渲染后命令）、`output`（交互终端输出文本）；失败时额外带 `error`。",
        """```yaml
- name: 交互式初始化测试凭证
  type: expect
  no_log: true
  args:
    command: "/usr/local/bin/init-tool.sh"
    chdir: "/opt/tool"
    timeout: 60
    responses:
      "Enter passphrase:": "{{ tool_vault_secret }}"
      "Confirm \\\\(yes/no\\\\):": "yes"
```""",
    ),
    "setup": (
        "收集受控主机操作系统、CPU、内存、挂载点、默认网卡 IPv4 及 `/etc/os-release` 字段并注入当前 `VariableStore`（`fleetkite_*`）。Play 默认开启 `gather_facts: true` 已会在阶段开始时自动执行一次；如果将 `gather_facts: false` 或需要刷新某项硬件变化后的状态，可显式调用。",
        "只读，支持 `--check` 与 `connection: local`；执行成功的结果自动同步进跨 Play 事实缓存和 `hostvars`。",
        "完整 `fleetkite_*` 键值集合（同时已自动平铺写入当前主机变量作用域，无需 `register` 即可直接访问 `{{ fleetkite_os_family }}`）。",
        """```yaml
- name: 显式采集/刷新系统事实
  type: setup
  register: sys_facts
```""",
    ),
    "set_fact": (
        "在任务运行期计算并设置自定义变量，供本主机后续任务使用；配合 `cacheable: true` 可持久化到后续 Play 与 `hostvars`。",
        "支持 `--check` 与 `connection: local`。变量保留原始数据类型（数字、布尔、字符串、列表、字典），并对字符串和嵌套结构递归渲染 `{{ ... }}` 占位符。",
        "`set_facts`（写入的变量名列表）、`cacheable`（布尔值）。",
        """```yaml
- name: 推导日志目录并缓存主机状态
  type: set_fact
  args:
    app_port: 8443
    log_dir: "/var/log/{{ fleetkite_hostname }}"
    deploy_ready: true
    cacheable: true
```""",
    ),
    "debug": (
        "在执行输出中打印指定消息、变量路径内容（受 `***MASKED***` 保护），或在两者皆省略时打印当前全部变量快照。",
        "支持 `--check` 与 `connection: local`；默认返回 `status: ok`，不计作变更。",
        "指定 `var` 时返回 `var`、`value`；指定 `msg` 时返回 `msg`；均省略时返回 `variables`。",
        """```yaml
- name: 打印探测到的网卡主 IP
  type: debug
  args:
    var: fleetkite_default_ipv4.address
```""",
    ),
    "assert": (
        "验证一条或多条 CEL 表达式是否全为真；任意一条为假即判定任务失败并终止流程（除非 `ignore_errors: true` 或被 `rescue` 捕获）。",
        "支持 `--check` 与 `connection: local`。",
        "成功时含 `msg`、`evaluated`（总数）、`successful`（通过数）；失败时追加 `failed`（失败数）、`failed_messages`。",
        """```yaml
- name: 校验生产主机最低硬件规格
  type: assert
  args:
    that:
      - "fleetkite_processor_vcpus >= 2"
      - "fleetkite_memtotal_mb >= 1800"
    fail_msg: "主机 {{ ip }} CPU 或内存不足，无法继续部署"
```""",
    ),
    "fail": (
        "显式抛出可控的业务报错消息（推荐通过任务级 `when` 控制是否触发，搭配 `block` / `rescue` 或直接熔断）。",
        "支持 `--check` 与 `connection: local`。",
        "`msg`。",
        """```yaml
- name: 禁止在非 Linux 兼容发行版继续
  type: fail
  when: "fleetkite_os_family != 'Debian' && fleetkite_os_family != 'RedHat'"
  args:
    msg: "当前不受支持的系统家族: {{ fleetkite_os_family }}"
```""",
    ),
    "file": (
        "幂等管理文件 / 目录存在性与权限 / 属主。",
        "支持 `--check`；支持 `connection: local`（本机仅支持 `file` / `directory` / `touch` / `absent` 及 `mode`，不支持 `owner` / `group`）；远程操作支持 `become` 提权；`state: absent` 删除保护 `/etc` 等高危根目录（但仍可递归删除常规非空子目录，**请核对路径安全**）。",
        "`status`、`msg`。",
        """```yaml
- name: 创建应用运行目录
  type: file
  become: true
  args:
    path: "/opt/demoapp/{{ item }}"
    state: directory
    mode: "0755"
    owner: ops
    group: ops
  loop:
    - conf
    - logs
```""",
    ),
    "stat": (
        "只读探测文件是否存在、文件类型、大小、权限、属主及 SHA-256 / MD5 哈希。",
        "只读，支持 `--check` 与 `connection: local`。",
        "不存在时返回 `exists: false` 与 `path`；存在时返回 `exists`、`path`、`name`、`size`（字节）、`perms`、`user`、`group`、`mtime`、`atime`、`isdir`、`isreg`、`islnk`、`ischr`、`isblk`、`isfifo`、`issock`，开启对应选项且为常规文件时另带 `checksum`（SHA-256）和 / 或 `md5`。",
        """```yaml
- name: 检查配置文件是否存在及校验和
  type: stat
  args:
    path: /etc/demoapp/app.conf
    get_checksum: true
  register: cfg_stat
```""",
    ),
    "lineinfile": (
        "幂等保障配置文件中某一行存在（支持正则匹配替换、在指定位置前 / 后插入、备份原文件）或删除匹配行。",
        "支持 `--check`、`--diff`、`connection: local` 与 `become`（当采用 `become` 或 `local` 时采用完整文件内容快照与原子替换保证安全）。",
        "当开启 `--diff` 且发生实际 / 预计变更时返回 `diff`。",
        """```yaml
- name: 禁用 SSH 密码登录
  type: lineinfile
  become: true
  args:
    path: /etc/ssh/sshd_config
    regexp: "^#?PasswordAuthentication\\\\s+"
    line: "PasswordAuthentication no"
    backup: true
  notify:
    - 重载 SSH 服务
```""",
    ),
    "transfer_file": (
        "在控制端与远端主机间安全传输文件或整个目录（内置哈希去重、原子临时文件重命名、大小上限和目录白名单校验）。",
        "支持 `--check`、支持 `--diff`（针对单文本上传）、支持 `become`（通过受控提权文件存储安全写入 / 拉取）；**仅限 SSH 模式**（不支持 `connection: local`）。",
        "在开启 `--diff` 的文本单文件上传时返回 `diff`。",
        """```yaml
- name: 同步静态站点文件
  type: transfer_file
  args:
    local_path: dist/web
    remote_path: /var/www/demoapp
    direction: upload
    recursive: true
    compression: gzip
    exclude:
      - "*.map"
      - ".DS_Store"
```""",
    ),
    "template": (
        "读取控制端模板文件，注入当前主机变量（敏感字段走内存 `secureResolver`）并在远端或本地原子落盘，支持内容哈希幂等比对。",
        "支持 `--check`、`--diff`、`connection: local`、`become`。`engine: gotmpl` 提供 Go `text/template` 的完整 `if` / `range` 与 `toJson` / `toYaml` 等函数。",
        "在开启 `--diff` 且发生变更时返回 `diff`。",
        """```yaml
- name: 生成应用配置
  type: template
  become: true
  args:
    src: templates/app.conf.tmpl
    dest: /etc/demoapp/app.conf
    engine: gotmpl
    delimiters: ["[[", "]]"]
    mode: "0640"
  notify:
    - 重启 DemoApp
```""",
    ),
    "unarchive": (
        "将控制端本地压缩包先上传（或直接读取目标机已存在的压缩包）并解压至远端目录；支持 `connection: local` 在控制端本机解压（支持 `tar` / `tar.gz` / `tgz` / `tar.bz2` / `tbz2` / `zip`，并做严密成员路径穿越 / 数量 / 总大小检查）。",
        "支持 `--check`、`connection: local`（本地不支持 `extra_opts`）、`become`。",
        "实际执行解压变更后包含 `src`、`dest`。",
        """```yaml
- name: 解压发布包（存在 VERSION 文件时幂等跳过）
  type: unarchive
  args:
    src: fixtures/demoapp-pkg.tar.gz
    dest: /opt/demoapp
    creates: /opt/demoapp/VERSION
```""",
    ),
    "get_url": (
        "使用目标主机上的 `curl` 或 `wget`（`connection: local` 下使用 Go HTTP 客户端）下载制品文件并校验摘要。",
        "支持 `--check`、`connection: local`、`become`。目标文件已存在且校验一致时直接返回 `ok`。",
        "成功变更后包含 `url`、`dest`。",
        """```yaml
- name: 下载带 SHA-256 校验的发布归档
  type: get_url
  args:
    url: "https://releases.example.test/app-1.2.0.tar.gz"
    dest: /tmp/app-1.2.0.tar.gz
    checksum: "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
    mode: "0644"
```""",
    ),
    "http": (
        "进行服务健康检查，或向内部 API / Webhook 发送 HTTP 请求并结构化解析响应状态、JSON 或原始响应体。",
        "`--check` 仅放行只读方法（`GET` / `HEAD` / `OPTIONS`），自动跳过写方法（`POST` / `PUT` / `PATCH` / `DELETE`）；默认**不跟随重定向**；支持 `connection: local`（仅允许 `location: control`）。",
        "`status_code`（整数）；满足选项时附带 `json`、`content`。",
        """```yaml
- name: 探测本地微服务就绪接口
  type: http
  args:
    url: "http://127.0.0.1:8080/healthz"
    location: target
    method: GET
    status_code: [200, 204]
    body_format: json
    return_content: true
  register: api_health
```""",
    ),
    "wait_for": (
        "轮询检测 TCP 端口监听状态、文件出现 / 消失或文件内正则出现 / 消失（常用于服务重启后就绪等待）。",
        "只读等待，支持 `--check`；`connection: local` 支持文件检测和 TCP 探测。SSH 模式的 TCP 探测需要端口转发权限。",
        "`status`、`msg`。",
        """```yaml
- name: 等待应用端口开放（最多等待 30 秒）
  type: wait_for
  args:
    host: 127.0.0.1
    port: 8080
    state: started
    delay: 1
    timeout: 30
```""",
    ),
    "user": (
        "基于目标机 `useradd` / `usermod` / `userdel` / `chpasswd` 幂等创建、更新或删除本地用户账号。",
        "`--check` 跳过；仅 SSH；支持 `become`；管理密码时建议搭配 Vault 并开启 `no_log: true`。",
        "执行修改命令时返回 `stdout`。",
        """```yaml
- name: 创建只读部署应用账号
  type: user
  become: true
  args:
    name: app_runner
    state: present
    shell: /usr/sbin/nologin
    create_home: true
```""",
    ),
    "cron": (
        "在目标用户 `crontab` 中创建、更新、注释禁用（`disabled: true`）或移除由 `#FleetKite: <name>` 标记管理的计划任务，**绝不误删手工维护的其他行**。",
        "支持 `--check`；仅 SSH；支持 `become`。",
        "`status`、`msg`。",
        """```yaml
- name: 每天凌晨 2:30 清理临时文件
  type: cron
  become: true
  args:
    name: clean-demoapp-tmp
    user: root
    minute: "30"
    hour: "2"
    job: "/usr/bin/find /opt/demoapp/tmp -type f -mtime +7 -delete"
    state: present
```""",
    ),
    "apt": (
        "基于 `dpkg -s` 幂等校验并用 `apt-get` 安装 / 卸载软件包（也支持传入受控机上的本地 `.deb` 文件路径安装）。",
        "支持 `--check`；仅 SSH；支持 `become`。",
        "`status`、`msg`。",
        """```yaml
- name: 确保 Debian/Ubuntu 主机装有 curl 与 jq
  type: apt
  become: true
  when: "fleetkite_os_family == 'Debian'"
  loop:
    - curl
    - jq
  args:
    name: "{{ item }}"
    state: present
```""",
    ),
    "yum": (
        "基于 `rpm -q` 幂等检查并调用 `yum` 前端安装 / 移除软件。",
        "支持 `--check`；仅 SSH；支持 `become`。",
        "`status`、`msg`。",
        """```yaml
- name: 在 Rocky Linux 上安装常用基础工具
  type: yum
  become: true
  when: "fleetkite_os_family == 'RedHat'"
  args:
    name: tar
    state: present
```""",
    ),
    "dnf": (
        "基于 `rpm -q` 幂等检查并调用 `dnf` 前端安装 / 移除软件（内部同时兼容回退到 `yum`）。",
        "支持 `--check`；仅 SSH；支持 `become`。",
        "`status`、`msg`。",
        """```yaml
- name: 在 Rocky Linux 上安装常用基础工具
  type: dnf
  become: true
  when: "fleetkite_os_family == 'RedHat'"
  args:
    name: tar
    state: present
```""",
    ),
    "service": (
        "管理服务的启停和开机自启设置。开发版使用 `systemctl`，需要目标主机支持 systemd。",
        "支持 `--check`；仅 SSH；支持 `become`。",
        "`status`、`msg`。",
        """```yaml
- name: 确保 cron 服务处于运行与开机自启状态
  type: service
  become: true
  args:
    name: cron
    state: started
    enabled: true
```""",
    ),
    "systemd": (
        "专用于 systemd Linux 主机，支持先执行 `systemctl daemon-reload` 再管理具体 `.service` 单元状态和自启。",
        "`--check` 跳过；仅 SSH。**注意**：当前 `systemd` 插件执行 `systemctl` 命令时不自动拼接 `become` 包装，操作需要特权的单元时请以 `root` 连接目标机。",
        "`status`、`msg`。",
        """```yaml
- name: 重新加载 unit 配置并启动服务
  type: systemd
  args:
    name: demoapp.service
    daemon_reload: true
    state: started
    enabled: true
```""",
    ),
    "git": (
        "检查远端 `.git` 目录后执行 `git clone` 或 `git fetch` / `checkout`，并在工作区有本地脏改动且 `force: false` 时安全拒绝覆盖。",
        "`--check` 跳过；仅 SSH。",
        "`status`、`msg`。",
        """```yaml
- name: 检出发布分支代码
  type: git
  args:
    repo: "https://git.example.test/team/app.git"
    dest: /opt/app-src
    version: release-1.0
    force: false
```""",
    ),
    "docker": (
        "通过 `docker` 启停或删除容器。`state: started` 需要指定 `image`。容器已运行且镜像名匹配时返回 `ok`。更换镜像前，请核对下方的版本说明。",
        "`--check` 跳过；仅 SSH；需要当前连接用户有权调用目标机对应容器引擎。",
        "`status`、`msg`。",
        """```yaml
- name: 运行 Nginx 反向代理容器
  type: docker
  args:
    name: edge-nginx
    image: nginx:alpine
    state: started
    ports:
      - "8080:80"
    env:
      NGINX_ENV: prod
```""",
    ),
    "podman": (
        "通过 `podman` 启停或删除容器。`state: started` 需要指定 `image`。开发版的镜像切换与恢复步骤见 [Docker](#docker)。",
        "`--check` 跳过；仅 SSH；需要当前连接用户有权调用目标机对应容器引擎。",
        "`status`、`msg`。",
        """```yaml
- name: 运行 Nginx 反向代理容器
  type: podman
  args:
    name: edge-nginx
    image: nginx:alpine
    state: started
    ports:
      - "8080:80"
```""",
    ),
}

# The English page uses the engine's own English strings for the parameter
# descriptions and a short English purpose line per plugin.
EN_PURPOSE = {
    "include_tasks": "Load a YAML task list from the local filesystem and expand it in place when the run reaches this step.",
    "include_vars": "Read a YAML mapping and merge it into the current host's VariableStore for the current play.",
    "include_role": "Call a role's tasks at run time, merging its variables and handlers into the current play.",
    "shell": "Run a command on the remote host, or on the controller under `connection: local`.",
    "async_status": "Query the status and output of a detached async task on the target.",
    "expect": "Answer known prompts of an interactive command with regular expressions.",
    "setup": "Collect Linux system facts into the `fleetkite_*` variables.",
    "set_fact": "Define variables at run time, optionally persisting them into later plays.",
    "debug": "Print a message, a variable's value, or the whole variable snapshot.",
    "assert": "Require one or more CEL expressions to be true.",
    "fail": "Fail the task with an explicit message.",
    "file": "Manage paths and their permissions.",
    "stat": "Read file and directory metadata and checksums.",
    "lineinfile": "Ensure a line is present in a file, or remove matching lines.",
    "transfer_file": "Upload or download a file over SFTP.",
    "template": "Render a controller-side template to a remote file.",
    "unarchive": "Extract an archive into a remote directory.",
    "get_url": "Download a URL to the target.",
    "http": "Send an HTTP(S) request from the controller or the target.",
    "wait_for": "Wait for a TCP port or a file condition to be met.",
    "user": "Create, update, or remove a Linux account.",
    "cron": "Manage a named crontab entry.",
    "apt": "Install or remove a Debian-family package.",
    "yum": "Install or remove a Red Hat-family package using YUM.",
    "dnf": "Install or remove a Red Hat-family package using DNF.",
    "service": "Manage a service and its startup state. Development builds require systemd and use `systemctl`.",
    "systemd": "Manage a systemd unit and reload its definitions.",
    "git": "Clone or update a Git checkout on the target.",
    "docker": "Start, stop, or remove a Docker container. Supply `image` for `state: started`. A running container with a matching image name returns `ok`.",
    "podman": "Start, stop, or remove a Podman container. Supply `image` for `state: started`. For image changes in development builds, see [Docker](#docker).",
}

# Keep development-only guarantees separate from the released CLI's behaviour.
DEV_NOTES = {
    "debug": (
        "开发版要求 `msg` 和 `var` 为字符串，`verbosity` 为非负整数或对应的十进制字符串。无参数时仍显示脱敏变量。参数类型错误时停止执行，避免意外列出全部变量。",
        "Development builds require strings for `msg` and `var` and a nonnegative integer or decimal string for `verbosity`. Omitting all arguments still prints the masked variables. Invalid types stop execution before any variables are printed.",
    ),
    "fail": (
        "开发版要求 `msg` 和插件参数 `args.when` 为字符串。需要布尔条件时，请把 `when` 放在任务级别。",
        "Development builds require strings for `msg` and the plugin argument `args.when`. Use task-level `when` for boolean conditions.",
    ),
    "setup": (
        "开发版拒绝额外参数。省略 `args` 或传入空映射即可采集事实。",
        "Development builds reject extra arguments. Omit `args` or pass an empty map to gather facts.",
    ),
    "set_fact": (
        "开发版要求至少设置一个变量。单独指定 `cacheable` 无效。该选项的模板必须解析为合法布尔值。",
        "Development builds require at least one assignment. Setting only `cacheable` fails validation. Its template must resolve to a valid boolean.",
    ),
    "expect": (
        "开发版要求 `timeout` 为正整数秒，`responses` 的值为字符串。提示符渲染后若重复或正则无效，命令不会发出。交互命令发出后，执行出错或 `until` 未满足时不会自动重发。请先核实目标状态。",
        "Development builds require a positive timeout in seconds and string values in `responses`. Invalid or duplicate prompt patterns after rendering prevent dispatch. Once sent, the interactive command is never retried on error or an unmet `until` condition. Check the target state before rerunning.",
    ),
    "wait_for": (
        "开发版只接受 1 到 65535 的端口。仅给出 `host` 时会依次探测 22、80、443，任一可达即停止探测。`timeout: 0` 只检查一轮。文件存在性探测不读取正文，异常回执会报错。",
        "Development builds accept ports 1 through 65535. With only `host`, probing stops at the first reachable port among 22, 80 and 443. Set `timeout: 0` to check once. Existence checks skip file contents and reject malformed replies.",
    ),
    "stat": (
        "开发版在访问文件前校验 `follow`、`get_checksum` 和 `get_md5`。请用布尔值，避免传入整数或空值。",
        "Development builds check `follow`, `get_checksum` and `get_md5` before accessing files. Use booleans and avoid integers or null.",
    ),
    "assert": (
        "开发版要求 `that` 为非空白表达式字符串，或由这类字符串组成的非空列表。请给布尔字面量表达式加引号，如 `that: 'true'`。",
        "Development builds require `that` to be a nonblank expression string or a nonempty list of such strings. Quote boolean expressions such as `that: 'true'`.",
    ),
    "async_status": (
        "开发版在查询前检查 `jid`，它必须由 `fleetkite_async_` 和十进制数字组成。只接受 0 到 255 的十进制退出码，不接受符号、前导零或多余行。查询成功后请检查 `rc`，非零表示后台命令失败。",
        "Development builds require `jid` to start with `fleetkite_async_` followed by decimal digits. They accept only decimal exit codes from 0 to 255 without signs, leading zeros or extra lines. Check `rc` after a successful query. A nonzero code means the background command failed.",
    ),
    "lineinfile": (
        "开发版在读取文件失败时停止本次尝试。备份成功后替换失败，或无法确认远端变更结果时，`until` 不会重试。请检查备份和目标内容。 `create`、`backup` 使用布尔值，权限写成字符串，如 `mode: \"0644\"`。",
        "In development builds, a failed file read stops the attempt. If replacement fails after backup or the remote change cannot be confirmed, `until` stops. Check the backup and destination contents. Use booleans for `create` and `backup` and quote file modes such as `mode: \"0644\"`.",
    ),
    "cron": (
        "开发版会分开读取任务表和诊断信息。只有退出码为 1、标准输出为空且诊断仅为目标用户的 `no crontab for USER` 时，才把读取失败视为没有任务表。提交失败或丢失回执时，`until` 停止重试。 时间字段须为字符串，如 `minute: \"0\"`。字符串不得包含换行、回车或 NUL。",
        "Development builds read the table and diagnostics separately. A failed read means an absent table only with exit code 1, empty stdout and a single `no crontab for USER` diagnostic for the target user. A failed submission or lost reply stops `until` retries. Quote schedule fields such as `minute: \"0\"`. Strings cannot contain line breaks or NUL.",
    ),
    "unarchive": (
        "开发版在远端 `creates` 探测异常时停止本次尝试。解压命令发出后报错，或本地已写入部分成员后失败，`until` 会停止重试。已解压的内容会保留。 `remote_src` 必须能解析为布尔值，否则在选择来源前报错。",
        "In development builds, an unexpected remote `creates` probe result stops the attempt. An error after dispatching extraction or after writing some local entries stops `until` retries. Extracted files remain in place. An invalid `remote_src` boolean stops the task before source selection.",
    ),
    "shell": (
        "开发版的同步命令丢失退出状态或被信号终止时，`until` 不会重试。使用 `expect_pairs` 时，即使收到提示符，条件未满足也会停止。明确的非零退出码仍允许重试。请单独执行非幂等写入。同步 SSH 的每个应答项需要提示符正则和字符串回复。异步启动不支持 `expect_pairs`、`end_prompt`、需要密码交互的 `su`、重试、结果条件或通知。使用 `poll: 0` 启动一次，再用 `async_status` 轮询。",
        "In development builds, `until` stops if a synchronous command loses its exit status or terminates by signal. With `expect_pairs`, an unmet condition stops retries even after a prompt. A confirmed nonzero exit code still permits retries. Run non-idempotent writes separately. Synchronous SSH requires a prompt regex and a string answer for each pair. Async launches reject `expect_pairs`, `end_prompt`, password-based `su`, retries, result conditions and notifications. Launch once with `poll: 0` and retry `async_status` instead.",
    ),
    "transfer_file": (
        "开发版在文件已提交后出错或提交结果不明时停止 `until` 重试。递归上传可能部分完成，压缩流没有逐项回执。普通单文件 SFTP 上传仅在服务器明确表示不支持 POSIX 重命名时回退到普通重命名。仅递归上传允许使用 `exclude` 和 gzip 压缩。`exclude` 只接受字符串列表，`direction` 只接受 `upload` 或 `download`。",
        "In development builds, `until` stops on failure after commit or when the result is unknown. Recursive uploads may be partial. Compressed streams have no per-entry receipt. Single-file SFTP uploads fall back to ordinary rename only when the server explicitly reports POSIX rename as unsupported. Only recursive uploads support `exclude` and gzip compression. Use a list of strings for `exclude` and either `upload` or `download` for `direction`.",
    ),
    "template": (
        "开发版中，若文件已替换但 `chmod` 失败，或替换结果无法确认，`until` 会停止重试。请核对目标内容和权限。读取源文件前会检查 `engine`、属性类型和分隔符。自定义 `delimiters` 要求 `gotmpl` 和两个不同的非空字符串。",
        "In development builds, `until` stops if `chmod` fails after replacement or the replacement cannot be confirmed. Check the target contents and mode. The plugin checks the engine, attribute types and delimiters before reading the source. Custom `delimiters` require `gotmpl` and two distinct nonempty strings.",
    ),
    "get_url": (
        "开发版允许 `until` 重试已确认的下载或校验失败。如果无法确认目标文件是否替换，或替换后设置属性失败，执行器会停止重试。下载超时只接受正整数秒或纯数字字符串。`headers` 支持字符串映射或单行 `\"Key: Value\"`，本地和远端使用相同格式。",
        "In development builds, `until` can retry confirmed download or checksum failures. It stops if replacement is uncertain or an attribute change fails after replacement. The download timeout accepts positive whole seconds or a decimal string. Both local and remote downloads take a map of strings or one `\"Key: Value\"` line in `headers`.",
    ),
    "podman": (
        "开发版在容器变更后报错或变更结果不明时停止 `until` 重试。即使回滚成功，也请先核对容器状态。",
        "In development builds, `until` stops after a failed or unconfirmed container mutation. Check container state even if rollback succeeded.",
    ),
    "http": (
        "开发版在 `until` 中保护 `POST`、`PUT`、`PATCH` 和 `DELETE`。发出请求后报错会终止重试。即使 `status_code` 接受非 2xx 响应，条件未满足时也会停止并提示核实写入结果。建议用 `GET` 轮询。超时为 1 到 600 整秒。状态码范围为 100 到 599，最多 100 项。两者均接受十进制字符串，拒绝小数。",
        "In development builds, `until` stops retrying `POST`, `PUT`, `PATCH` and `DELETE` after an error following dispatch. Even when `status_code` accepts a non-2xx response, an unmet condition stops the task because the write outcome is unknown. Use `GET` for polling. Specify 1 to 600 whole seconds and 1 to 100 status codes from 100 to 599. Both accept decimal strings and reject fractional values.",
    ),
    "apt": (
        "开发版只接受 `present` 或 `absent`。查询失败时不会安装或卸载。发出变更命令后报错会停止 `until` 重试，缓存刷新可能已经完成。",
        "Development builds accept only `present` or `absent`. Query failures prevent installation or removal. An error after dispatch stops `until` retries. The cache refresh may have completed.",
    ),
    "systemd": (
        "开发版在执行 `daemon-reload` 后查询失败，或某一步变更失败时停止 `until` 重试。请核对服务的运行状态和开机启动设置。",
        "In development builds, `until` stops if a query fails after `daemon-reload` or a mutation fails. Check both the active and enabled states.",
    ),
    "service": (
        "开发版在变更前查询状态。组合命令失败时，部分操作可能已经生效，`until` 不会重复发送命令。",
        "Development builds check unit state before making changes. A combined command may partially succeed, so `until` stops if the command fails.",
    ),
    "user": (
        "开发版使用 `getent` 查询账户。查询报错时不会改动账户。更新多项属性时，前面的修改可能已经生效，后续失败会停止 `until` 重试。错误消息省略失败命令及其输出。使用 0 到 4294967295 的整数或相应十进制字符串指定 `uid`。省略 `groups` 保留附加组，传入空列表会清空附加组。",
        "Development builds use `getent` to look up accounts. Lookup errors prevent changes. If a later update fails, `until` stops because earlier updates may have succeeded. Errors omit the failed command and its output. Use an integer from 0 to 4294967295 or its decimal string for `uid`. Omit `groups` to preserve supplementary groups. An empty list clears them.",
    ),
    "file": (
        "开发版在远端路径探测异常或属性查询失败时停止当前尝试。变更命令失败或回执丢失时，`until` 不会重复写入。请先核对路径和权限。`mode`、`owner` 和 `group` 使用字符串。",
        "Development builds stop the current attempt if a remote probe or attribute query fails. If a mutation fails or its reply is lost, `until` stops. Verify the path and permissions before rerunning. Use strings for `mode`, `owner` and `group`.",
    ),
    "git": (
        "开发版在目录探测异常或无法读取 `origin` 时停止当前尝试。`clone`、`fetch` 或 `checkout` 发出后若发生错误，`until` 会停止重试。即使工作区没有变化，`fetch` 也可能更新远端跟踪引用。省略 `version` 时使用 `HEAD`。`force` 的模板必须解析为有效布尔值，否则执行器会在查询仓库之前报错。",
        "Development builds stop the current attempt on an unexpected directory probe or unreadable `origin`. Errors after dispatching `clone`, `fetch` or `checkout` stop `until` retries. A fetch can update remote-tracking refs without changing the working tree. Omitting `version` selects `HEAD`. A `force` template must resolve to a valid boolean before the repository is queried.",
    ),
    "docker": (
        """**Docker 与 Podman 镜像切换**

在 v0.1.0 中，镜像名不匹配时会先尝试删除原容器，再启动新容器。升级前请保存原配置，并准备好手动恢复。开发版按以下步骤切换。

1. 引擎先创建候选容器，原容器保持原状。暂停或配置了 `--rm` 的容器无法自动替换。
2. 切换时服务会短暂中断。候选容器必须以原名进入 `running`。若镜像启用了健康检查，还须达到 `healthy`。处于 `starting` 时每秒检查一次，最多等待 60 秒或任务剩余时间。没有健康检查时仍需自行确认应用就绪。验证通过后才删除旧容器。
3. 切换失败时，引擎尝试恢复原名和原有启停状态。即使恢复成功，任务也会报错。容器变更后报错或变更结果不明时，开发版会停止 `until` 重试。

控制端需能写入 `$FLEETKITE_DATA_DIR/container-recovery`（默认 `~/.fleetkite/container-recovery`）。中断后，使用相同数据目录、SSH 地址和用户、引擎及容器名重跑。下次非检查操作会先按完整 ID 核对现场。提交前尝试恢复旧实例，提交后重新验证新实例并清理备份，然后执行本次请求。身份冲突或记录损坏时停止，请用 `docker ps -a --no-trunc` 或 `podman ps -a --no-trunc` 核对原名、`fk-old-`、`fk-new-` 和 ID。不同控制端之间不共享锁和恢复记录。""",
        """**Docker and Podman image changes**

When image names differ, v0.1.0 attempts to remove the original container before starting its replacement. Save the original configuration and plan for manual recovery. Development builds use the following procedure.

1. FleetKite creates a candidate while leaving the original in place. It cannot replace paused containers or those configured with `--rm`.
2. Expect a brief interruption during the switch. The candidate must be `running` under the requested name. When the image defines a health check, it must also be `healthy`. FleetKite polls `starting` once per second for up to 60 seconds or the remaining task time, whichever is shorter. Verify application readiness separately for images without a health check. FleetKite removes the original after verification.
3. If the switch fails, FleetKite tries to restore the original name and running or stopped state. The task reports failure even if recovery succeeds. In development builds, `until` stops after a failed or unconfirmed container mutation.

The controller needs write access to `$FLEETKITE_DATA_DIR/container-recovery` (default `~/.fleetkite/container-recovery`). After an interruption, use the same data directory, SSH address and user, engine and container name. The next non-check operation verifies full IDs before applying the requested state. It attempts to restore the old instance before commit or rechecks the new instance and removes the backup after commit. On conflicting identities or an invalid journal, inspect names, `fk-old-`, `fk-new-` and IDs with `docker ps -a --no-trunc` or `podman ps -a --no-trunc`. Separate controllers do not share locks or journals.""",
    ),
}

DEV_NOTES["yum"] = DEV_NOTES["dnf"] = DEV_NOTES["apt"]

# The overview table. Every cell carries both the Chinese and the English
# wording, because the two pages are generated from the same run and must not
# drift apart.
#
# name -> (category, check mode, diff, connection local, become, register)
# with each value a (zh, en) pair.
OVERVIEW = {
    "include_tasks": ("编排指令", "Orchestration", "继承子任务行为", "Inherits its subtasks", "取决于子任务", "Depends on the subtasks", "支持", "Supported", "继承到子任务", "Inherited by the subtasks", "—", "—"),
    "include_vars": ("编排指令", "Orchestration", "继承 / 正常加载", "Inherited / loaded normally", "—", "—", "支持", "Supported", "—", "—", "—", "—"),
    "include_role": ("编排指令", "Orchestration", "继承子任务行为", "Inherits its subtasks", "取决于子任务", "Depends on the subtasks", "支持", "Supported", "继承到子任务", "Inherited by the subtasks", "—", "—"),
    "shell": ("命令执行", "Command execution", "跳过", "Skipped", "—", "—", "支持", "Supported", "支持", "Supported", "`stdout`, `stdout_lines`, `rc`", "`stdout`, `stdout_lines`, `rc`"),
    "async_status": ("异步查询", "Async query", "支持（只读）", "Supported (read-only)", "—", "—", "仅 SSH", "SSH only", "—", "—", "`fleetkite_job_id`, `finished`, `rc`, `stdout`", "`fleetkite_job_id`, `finished`, `rc`, `stdout`"),
    "expect": ("交互命令", "Interactive command", "跳过", "Skipped", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`command`, `output`（失败时 `error`）", "`command`, `output` (plus `error` on failure)"),
    "setup": ("事实采集", "Fact collection", "支持（只读）", "Supported (read-only)", "—", "—", "支持", "Supported", "—", "—", "`fleetkite_*` 全部主机事实", "the whole `fleetkite_*` fact set"),
    "set_fact": ("变量注册", "Variable registration", "支持", "Supported", "—", "—", "支持", "Supported", "—", "—", "`set_facts`, `cacheable`", "`set_facts`, `cacheable`"),
    "debug": ("调试输出", "Debug output", "支持", "Supported", "—", "—", "支持", "Supported", "—", "—", "`msg` / `var`, `value` / `variables`", "`msg` / `var`, `value` / `variables`"),
    "assert": ("断言校验", "Assertion", "支持", "Supported", "—", "—", "支持", "Supported", "—", "—", "`msg`, `evaluated`, `successful`（失败时 `failed`, `failed_messages`）", "`msg`, `evaluated`, `successful` (plus `failed`, `failed_messages` on failure)"),
    "fail": ("主动失败", "Explicit failure", "支持", "Supported", "—", "—", "支持", "Supported", "—", "—", "`msg`", "`msg`"),
    "file": ("路径管理", "Path management", "支持", "Supported", "—", "—", "支持", "Supported", "支持", "Supported", "`status`, `msg`", "`status`, `msg`"),
    "stat": ("文件元数据", "File metadata", "支持（只读）", "Supported (read-only)", "—", "—", "支持", "Supported", "—", "—", "`exists`, `path`, `size`, `perms`, `user`, `group`, `mtime`, `isdir`, `isreg`, `checksum`, `md5`", "`exists`, `path`, `size`, `perms`, `user`, `group`, `mtime`, `isdir`, `isreg`, `checksum`, `md5`"),
    "lineinfile": ("文本行编辑", "Line editing", "支持", "Supported", "支持", "Supported", "支持", "Supported", "支持", "Supported", "`diff`（开启 `--diff` 时）", "`diff` (with `--diff`)"),
    "transfer_file": ("SFTP 传输", "SFTP transfer", "支持", "Supported", "支持", "Supported", "仅 SSH", "SSH only", "支持", "Supported", "`diff`（文本单文件 `--diff` 时）", "`diff` (for a single text file with `--diff`)"),
    "template": ("模板渲染", "Template rendering", "支持", "Supported", "支持", "Supported", "支持", "Supported", "支持", "Supported", "`diff`（开启 `--diff` 时）", "`diff` (with `--diff`)"),
    "unarchive": ("归档解压", "Archive extraction", "支持", "Supported", "—", "—", "支持", "Supported", "支持", "Supported", "`src`, `dest`", "`src`, `dest`"),
    "get_url": ("远端下载", "Remote download", "支持", "Supported", "—", "—", "支持", "Supported", "支持", "Supported", "`url`, `dest`", "`url`, `dest`"),
    "http": ("HTTP 请求", "HTTP request", "仅放行只读方法", "Read-only methods only", "—", "—", "支持", "Supported", "—", "—", "`status_code`（可选 `json`, `content`）", "`status_code` (plus `json`, `content`)"),
    "wait_for": ("端口 / 文件等待", "Port / file wait", "支持（只读）", "Supported (read-only)", "—", "—", "支持（文件和 TCP）", "Supported (files and TCP)", "—", "—", "`status`, `msg`", "`status`, `msg`"),
    "user": ("Linux 用户", "Linux account", "跳过", "Skipped", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`stdout`", "`stdout`"),
    "cron": ("计划任务", "Scheduled task", "支持", "Supported", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`status`, `msg`", "`status`, `msg`"),
    "apt": ("Debian 软件包", "Debian package", "支持", "Supported", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`status`, `msg`", "`status`, `msg`"),
    "yum` / `dnf": ("RedHat 软件包", "Red Hat package", "支持", "Supported", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`status`, `msg`", "`status`, `msg`"),
    "service": ("通用服务", "Generic service", "支持", "Supported", "—", "—", "仅 SSH", "SSH only", "支持", "Supported", "`status`, `msg`", "`status`, `msg`"),
    "systemd": ("Systemd 单元", "Systemd unit", "跳过", "Skipped", "—", "—", "仅 SSH", "SSH only", "不支持（需直连特权用户）", "Not supported (connect as a privileged user)", "`status`, `msg`", "`status`, `msg`"),
    "git": ("Git 仓库", "Git checkout", "跳过", "Skipped", "—", "—", "仅 SSH", "SSH only", "—", "—", "`status`, `msg`", "`status`, `msg`"),
    "docker` / `podman": ("容器管理", "Container", "跳过", "Skipped", "—", "—", "仅 SSH", "SSH only", "—", "—", "`status`, `msg`", "`status`, `msg`"),
}

ORDER = [
    "include_tasks", "include_vars", "include_role",
    "shell", "async_status", "expect",
    "setup", "set_fact", "debug", "assert", "fail",
    "file", "stat", "lineinfile", "transfer_file", "template", "unarchive", "get_url",
    "http", "wait_for",
    "user", "cron",
    "apt", "yum", "dnf",
    "service", "systemd",
    "git",
    "docker", "podman",
]


def escape_angle(text: str) -> str:
    """Escape `<` outside fenced code blocks.

    MDX parses a `<name>` in prose as a JSX element, so a path such as
    `roles/<name>/tasks/` breaks the build. Inside a fenced block the angle
    bracket is literal and must stay as it is.
    """
    out = []
    in_fence = False
    for line in text.split("\n"):
        if line.lstrip().startswith("```"):
            in_fence = not in_fence
            out.append(line)
            continue
        out.append(line if in_fence else "".join(
            part if index % 2 else part.replace("<", "&lt;")
            for index, part in enumerate(re.split(r"(`[^`]*`)", line))
        ))
    return "\n".join(out)


def plugin_schemas(binary: str) -> dict:
    env = dict(os.environ, FLEETKITE_DATA_DIR=os.environ.get("FLEETKITE_DATA_DIR", "/tmp/fkdata"))
    schemas = {}
    for name in ORDER:
        result = subprocess.run(
            [binary, "plugins", "show", name, "--format", "json"],
            capture_output=True, text=True, env=env,
        )
        if result.returncode != 0:
            print(f"!! {name}: {result.stderr.strip()}", file=sys.stderr)
            continue
        schemas[name] = json.loads(result.stdout)
    return schemas


def arg_table(schema: dict, zh: bool) -> str:
    args = schema.get("arguments", [])
    if not args:
        return "_无参数。_\n" if zh else "_No arguments._\n"

    if zh:
        lines = ["| 参数 | 类型 | 必填 | 默认值 | 说明 |", "| --- | --- | --- | --- | --- |"]
    else:
        lines = ["| Argument | Type | Required | Default | Description |", "| --- | --- | --- | --- | --- |"]

    for arg in args:
        default = arg.get("default", "")
        values = arg.get("values")
        if values:
            default = ", ".join(f"`{v}`" for v in values)
        elif isinstance(default, bool):
            default = f"`{json.dumps(default)}`"
        elif default is not None and default != "":
            default = f"`{default}`"
        lines.append(
            "| `{name}` | {type} | {req} | {default} | {desc} |".format(
                name=arg["name"],
                type=arg.get("type", ""),
                req=("是" if zh else "yes") if arg.get("required") else "",
                default=default or "—",
                desc=escape_angle(arg.get("description", "")),
            )
        )
    return "\n".join(lines) + "\n"


def build_zh(schemas: dict) -> str:
    out = [
        "---",
        "title: 内置插件",
        "description: 27 个内置插件与 3 个编排指令的完整参考。",
        "---",
        "",
        "FleetKite 内置 **27 个插件** 与 **3 个编排指令**（与 `fleetkite plugins list` 输出一致）。",
        "",
        "本页的参数表由引擎自身导出，"
        "因此不会与实际注册的参数产生偏差；"
        "任何时候都可以用 `fleetkite plugins show <名称>` 拿到同样的信息。",
        "",
        "## 能力与行为速查表",
        "",
        "| 名称 | 分类 | `--check` 预演 | `--diff` | `connection: local` | `become` 提权 | 典型 `register` 返回字段 |",
        "| --- | --- | --- | --- | --- | --- | --- |",
    ]
    for name, row in OVERVIEW.items():
        cells = [row[i] for i in range(0, 12, 2)]
        out.append("| `" + name + "` | " + " | ".join(cells) + " |")

    out += ["", "## 插件详情", ""]
    for name in ORDER:
        purpose, behaviour, register, example = PROSE[name]
        out += [
            f"### `{name}`",
            "",
            escape_angle(purpose),
            "",
            escape_angle(behaviour),
            "",
            *([DEV_NOTES[name][0], ""] if name in DEV_NOTES else []),
            "**参数**：",
            "",
            arg_table(schemas[name], True),
            "",
            f"**`register` 输出字段**：{register}",
            "",
            "**示例**：",
            "",
            example,
            "",
        ]
    return "\n".join(out)


def build_en(schemas: dict) -> str:
    out = [
        "---",
        "title: Built-in Plugins",
        "description: The complete reference for 27 built-in plugins and 3 orchestration directives.",
        "---",
        "",
        "FleetKite ships **27 plugins** and **3 orchestration directives** (the same set `fleetkite plugins list` prints).",
        "",
        "The parameter tables on this page are exported by the engine itself, "
        "so they cannot drift from the arguments that are actually registered; "
        "`fleetkite plugins show <name>` prints the same information at any time.",
        "",
        "## Capability and behaviour at a glance",
        "",
        "| Name | Category | `--check` preview | `--diff` | `connection: local` | `become` | Typical `register` fields |",
        "| --- | --- | --- | --- | --- | --- | --- |",
    ]
    for name, row in OVERVIEW.items():
        cells = [row[i] for i in range(1, 12, 2)]
        out.append("| `" + name + "` | " + " | ".join(cells) + " |")

    out += ["", "## Plugin details", ""]
    for name in ORDER:
        purpose, behaviour, register, example = PROSE[name]
        out += [
            f"### `{name}`",
            "",
            escape_angle(EN_PURPOSE[name]),
            "",
            *([DEV_NOTES[name][1], ""] if name in DEV_NOTES else []),
            "**Arguments**:",
            "",
            arg_table(schemas[name], False),
            "",
            f"**`register` fields**: {register}",
            "",
            "**Example**:",
            "",
            example,
            "",
        ]
    return "\n".join(out)


def main() -> None:
    binary = sys.argv[1] if len(sys.argv) > 1 else "fleetkite"
    schemas = plugin_schemas(binary)
    out_dir = Path(__file__).resolve().parent.parent / "content" / "docs"
    (out_dir / "plugins.mdx").write_text(build_zh(schemas), encoding="utf-8")
    (out_dir / "plugins.en.mdx").write_text(build_en(schemas), encoding="utf-8")
    print(f"wrote {out_dir}/plugins.mdx and {out_dir}/plugins.en.mdx")


if __name__ == "__main__":
    main()
