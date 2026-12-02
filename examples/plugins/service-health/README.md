# 多服务健康检查

`fleetkite/service-health` 在每台目标机上顺序查询 1 至 24 个不同的 systemd 服务。适合发布前后巡检、核对开机启动策略，以及发现服务遗漏。权限为 `service.status`，在实际运行与 `--check` 中均为只读。

## 配置检查项

| 参数 | 默认值 | 用法 |
| --- | --- | --- |
| `checks[].unit` | 必填 | 填写完整单元名，例如 `sshd.service` 或 `worker@blue.service`。同名检查只配置一次。 |
| `checks[].presence` | `required` | `optional` 跳过缺失单元。 `absent` 要求单元不存在，省略状态条件。 |
| `checks[].active_state` | `active` | 精确比较 systemd 运行状态。可选 `inactive`、`failed` 等，`any` 跳过此条件。 |
| `checks[].unit_file_state` | `any` | 精确比较 systemd 单元文件状态。 `enabled-runtime`、`disabled`、`static` 等均有各自的值。 |
| `on_mismatch` | `report` | `report` 返回完整报告。 `fail` 为任务记失败并给出异常摘要。 |

运行状态与开机启动策略由两个字段分别判断。例如一个 `active` 服务的 `unit_file_state` 仍可能是 `disabled`。需要持久启用时使用精确的 `enabled`。 [systemctl 状态定义](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html#is-enabled%20UNIT%E2%80%A6)

`register` 可读取 `healthy`、`counts`（`total`、`passed`、`mismatched`、`skipped`）和 `services`。服务列表保留配置顺序，每项含期望、实际状态和具体不匹配字段。需要同时保留报告与失败标记时，使用 `report` 配合 `register: service_health` 和 `failed_when: "service_health.healthy == false"`。 [可复用剧本](playbook.yml)

## 使用与验证

从仓库根目录执行下列命令，`--project` 指向剧本所在目录。桌面端也可在插件管理页安装本目录或 ZIP，并授权 `service.status` 后绑定到项目。

```sh
fleetkite plugins install examples/plugins/service-health
fleetkite plugins trust fleetkite/service-health
fleetkite plugins lock fleetkite/service-health --project /absolute/path/to/project
fleetkite plugins show fleetkite/service-health
go test ./examples/plugins/service-health
```

制作离线 ZIP 时将 `manifest.yaml`、`index.js` 和可选的 `README.md` 放在 ZIP 根目录。剧本中的 journald 检查适用于运行 systemd 的 Linux。将可选的监控单元名替换成项目实际使用的单元名即可。
