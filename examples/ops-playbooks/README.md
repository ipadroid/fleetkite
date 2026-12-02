# FleetKite 运维工程师常用操作实战剧本库 (Ops Playbooks)

本目录为面向真实生产环境运维场景设计的剧本库与集成测试套件。涵盖了集群日常巡检、系统安全加固、微服务发布治理、跨发行版软件安装、容灾自愈回滚、以及滚动轮转维护等高频核心场景。

## 目录结构

```text
examples/ops-playbooks/
├── 01-system-inspection.yml            # 剧本 1：集群日常自动化巡检与指标评估
├── 02-security-baseline.yml             # 剧本 2：服务器安全基线与环境初始化加固
├── 03-app-deployment-lifecycle.yml      # 剧本 3：企业级应用栈部署、配置渲染与生命周期管理
├── 04-cross-platform-provisioning.yml   # 剧本 4：跨发行版操作系统基础软件栈与工具链安装
├── 05-resilience-and-rollback.yml       # 剧本 5：高可用编排、容灾恢复与事务回滚机制
├── 06-rolling-maintenance-cluster.yml   # 剧本 6：集群多节点滚动轮转维护与灰度发布
├── 99-cleanup.yml                       # 剧本 99：自动化现场复原与测试资源清理
├── run-all-tests.sh                     # 一键语法校验与真机端到端全量自动化测试驱动
└── fixtures/                            # 模板与发布包素材
    ├── app.conf.tpl                     # 微服务多环境动态配置模板
    ├── demoapp-pkg.tar.gz               # 应用前端与静态发布包
    ├── demoapp.service.tpl              # systemd 服务描述模板
    └── motd.tpl                         # 登录安全提示横幅模板
```

## 测试覆盖的插件与核心特性

| 剧本 | 运维场景 | 重点测试插件与语言特性 |
| --- | --- | --- |
| **01-system-inspection** | 集群健康巡检与大盘收集 | `setup`, `shell`, `set_fact`, `assert`, `debug`, CEL 表达式, 变量注册 |
| **02-security-baseline** | 系统安全基线初始化 | `user`, `file`, `lineinfile`, `cron` (添加/禁用/启用), `template`, `stat`, `assert` |
| **03-app-deployment** | 微服务全生命周期发布 | `file` (loop), `transfer_file` (SFTP 上传), `unarchive` (幂等 creates), `template` (过滤器), `systemd` (daemon_reload/自启), `wait_for` (端口探测), `notify`/`handlers` |
| **04-cross-platform** | 跨平台多发行版工具纳管 | `setup`, `apt` (Debian/Ubuntu), `yum` (RedHat/Rocky), 条件执行 `when: fleetkite_os_family == ...` |
| **05-resilience-and-rollback** | 容灾恢复与事务回滚 | `block/rescue/always` 事务保护, `fail` 主动熔断, `until/retries/delay` 轮询重试, `async/poll` 异步后台任务与状态回收 |
| **06-rolling-maintenance** | 灰度分批轮转维护 | `serial: 1` 逐节点滚动控制, `run_once: true` 全局协调, 节点排空标记与健康自检 |
| **99-cleanup** | 环境清理与现场复原 | 服务下线、系统服务单元注销、计划任务与测试账号安全删除 |

## 快速运行

### 前置要求

- 目标机器：支持 SSH 登录的 Linux 系统（本套件在 OrbStack 下 Ubuntu 24.04 LTS 与 Rocky Linux 10 测试通过）。
- 配置凭据：剧本顶层 `global` 中需指定 `default_key_path` 与 `known_hosts_path`（使用绝对路径）。

### 一键执行全量测试

```bash
chmod +x examples/ops-playbooks/run-all-tests.sh
./examples/ops-playbooks/run-all-tests.sh
```

### 单独执行某个剧本

```bash
# 离线严格语法校验
./fleetkite validate --config examples/ops-playbooks/01-system-inspection.yml --strict

# 在线执行并输出详细日志
./fleetkite run --config examples/ops-playbooks/01-system-inspection.yml

# 以结构化 JSON 输出执行结果
./fleetkite run --config examples/ops-playbooks/01-system-inspection.yml --format json
```

## 测试实测输出样例

在 2 台虚拟机并发执行实测汇总报告：

```text
================================================================================
 执行测试总结报告
================================================================================
剧本名称                               | 状态       | 耗时
--------------------------------------------------------------------------------
01-system-inspection.yml               | SUCCESS    | 1s
02-security-baseline.yml               | SUCCESS    | 3s
03-app-deployment-lifecycle.yml        | SUCCESS    | 5s
04-cross-platform-provisioning.yml     | SUCCESS    | 1s
05-resilience-and-rollback.yml         | SUCCESS    | 3s
06-rolling-maintenance-cluster.yml     | SUCCESS    | 1s
================================================================================
总计运行: 6 个剧本 | 成功: 6 | 失败: 0
 结论: 全部运维场景剧本测试通过！FleetKite 各模块功能运行正常！
```
