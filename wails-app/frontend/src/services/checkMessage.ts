// Backend diagnostics contain only fixed descriptions and optional validated plugin IDs.
const zhMessages: Record<string, string> = {
  'Issue limit exceeded. Review the project before continuing.': '问题过多，已截断列表。请先处理现有问题再重新检查。',
  'Previous package unavailable. Review all requested permissions.': '无法读取旧版本，请核对新版的全部权限。',
  'incompatible plugin arguments. Review the task against this version.': '参数与当前选择的版本不兼容，请对照插件说明检查此任务。',
  'Template arguments require validation after rendering.': '模板参数需在渲染后校验。',
  'Invalid project configuration.': '项目配置无效。',
  'Invalid playbook structure or control fields.': '剧本结构或任务控制字段无效。',
  'Privilege escalation enabled by default.': '已默认开启提权。',
  'Invalid task or connection. Check the YAML draft for details.': '任务或连接配置无效，请在 YAML 编辑器中校验草稿。',
  'Cannot read the plugin lock.': '插件锁文件无法读取或格式无效。',
  'missing project pin.': '项目尚未锁定该插件版本。',
  'pinned package missing or invalid.': '锁定的插件包缺失或校验失败。',
  'approval missing or invalid.': '锁定的版本尚未获得有效授权。',
  'No plays or tasks defined.': '剧本中未定义 Play 或任务。',
  'No static tasks found.': '未找到静态任务。',
  'Invalid inventory or host configuration.': '主机清单或主机配置无效。',
  'Cannot resolve asset inventory or SSH credentials.': '无法解析资产清单或 SSH 凭据引用。',
  'Invalid host address or connection mode.': '主机地址或连接模式无效。',
  'Missing target selector.': '未指定目标主机。',
  'Play selects no hosts.': '此 Play 没有匹配的主机。',
  'Some target selectors did not match.': '部分目标选择条件没有匹配项。',
  'No matching hosts.': '整个项目没有匹配的主机。',
  'Invalid task arguments or controls.': '任务参数或控制字段无效。',
  'Task explicitly requests privilege escalation.': '任务明确要求提权。',
  'Task requests removal.': '任务将尝试删除资源。',
  'Task enables force.': '任务启用了强制操作。',
  'Source depends on runtime values.': '源文件取决于运行时参数。',
  'Dynamic or external source was not inspected.': '未检查动态路径或工作区外的源文件。',
  'Local source missing, inaccessible or wrong type.': '本地源文件不存在、不可访问或类型不符。',
};

export function checkMessage(message: string, zh: boolean): string {
  if (!zh) return message;
  const prefix = message.match(/^[\w.-]+\/[\w.-]+: /)?.[0] ?? '';
  const detail = message.slice(prefix.length);
  return Object.hasOwn(zhMessages, detail) ? prefix + zhMessages[detail] : message;
}
