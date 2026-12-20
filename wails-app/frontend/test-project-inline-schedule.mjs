import assert from 'node:assert/strict';
import fs from 'node:fs';

const modal = fs.readFileSync(
  new URL('./src/components/Schedule/ScheduledTaskModal.tsx', import.meta.url),
  'utf8',
);
const dialog = fs.readFileSync(
  new URL('./src/components/Project/ProjectAutomationDialog.tsx', import.meta.url),
  'utf8',
);
const page = fs.readFileSync(
  new URL('./src/pages/ScheduledTasks.tsx', import.meta.url),
  'utf8',
);
const css = fs.readFileSync(
  new URL('./src/pages/ScheduledTasks.css', import.meta.url),
  'utf8',
);

// 1. ScheduledTaskModal 支持锁定项目，且提交时强制使用锁定项目 ID
{
  assert.match(modal, /lockProject\?: boolean;/);
  assert.match(modal, /lockProject = false,/);
  assert.match(modal, /const lockedProjectRef =\s*targetType === 'playbook' && lockProject && defaultProjectId\s*\?\s*String\(defaultProjectId\)\s*:\s*targetRef;/);
  assert.match(modal, /disabled=\{busy \|\| lockProject\}/);
  assert.match(modal, /if \(lockProject\) return;/);
  assert.match(modal, /value=\{lockedProjectRef\}/);
  assert.match(modal, /targetType === 'security_audit'\s*\?\s*formatSecurityAuditTargetRef\(currentAuditTarget\)\s*:\s*lockedProjectRef/);
  assert.match(modal, /targetType === 'playbook' \? !lockedProjectRef : Boolean\(auditTargetValidationKey\)/);
  // 保留安全体检锁定类型能力
  assert.match(modal, /lockTargetType/);
}

// 2. ProjectAutomationDialog 原位复用 ScheduledTaskModal、无页面跳转、处理原生 dialog 层级并保留 Webhook
{
  // 移除旧跳转 prop 与跳转按钮
  assert.doesNotMatch(dialog, /onOpenSchedules/);
  assert.doesNotMatch(dialog, /automation\.openCenter/);

  // 新增可选刷新回调并复用 ScheduledTaskModal
  assert.match(dialog, /onSchedulesChanged\?: \(\) => void;/);
  assert.match(dialog, /import \{ ScheduledTaskModal \} from '\.\.\/Schedule\/ScheduledTaskModal';/);
  assert.match(dialog, /const EMPTY_GROUPS: Group\[] = \[\];/);
  assert.match(dialog, /const EMPTY_HOSTS: Host\[] = \[\];/);
  assert.match(dialog, /defaultProjectId=\{projectID\}/);
  assert.match(dialog, /defaultTargetType="playbook"/);
  assert.match(dialog, /lockTargetType=\{true\}/);
  assert.match(dialog, /lockProject=\{true\}/);
  assert.match(dialog, /projects=\{projectOptions\}/);
  assert.match(dialog, /api\.schedules\.listChannels\(\)/);
  assert.match(dialog, /onRetryChannels=/);

  // 原生 dialog 层级管理：子模态打开时暂关，关闭后恢复，不误触发父级 onClose
  assert.match(dialog, /suspendedForModalRef/);
  assert.match(dialog, /if \(taskModalOpen\) \{\s*suspendedForModalRef\.current = true;\s*if \(dialog\.current\?\.open\) dialog\.current\.close\(\);\s*return;\s*\}/);
  assert.match(dialog, /if \(!dialog\.current\?\.open\) dialog\.current\?\.showModal\(\);/);
  assert.match(dialog, /onClose=\{\(\) => \{ if \(!suspendedForModalRef\.current\) onClose\(\); \}\}/);
  assert.match(dialog, /onCancel=\{event => \{ if \(busy \|\| taskModalOpen\) event\.preventDefault\(\); \}\}/);

  // 创建、编辑、保存后刷新与通知父页
  assert.match(dialog, /openTaskModal\(null\)/);
  assert.match(dialog, /openTaskModal\(task\)/);
  assert.match(dialog, /toast\.success\(t\('schedules\.taskSaved'\)\);/);
  assert.match(dialog, /void refreshAutomation\(\)\.catch/);
  assert.match(dialog, /onSchedulesChanged\?\.\(\);/);

  // 保留 Webhook 能力
  assert.match(dialog, /api\.projects\.rotateWebhook\(projectID\)/);
  assert.match(dialog, /api\.projects\.disableWebhook\(projectID\)/);
  assert.match(dialog, /state\.webhook_url/);
  assert.match(dialog, /automation\.tokenHint/);
}

// 3. ScheduledTasks 接收 destination.projectId（无 createNonce）高亮全部相关条目并滚动到第一条
{
  assert.match(page, /function isProjectTask\(task: ScheduledTask, projectId: number\): boolean/);
  assert.match(page, /const targetType = task\.target_type \|\| 'playbook';/);
  assert.match(page, /if \(targetType !== 'playbook'\) return false;/);
  assert.match(page, /return task\.target_ref\.trim\(\) === String\(projectId\);/);

  // 消费 destination（createNonce 与仅 projectId 两条分支）
  assert.match(page, /if \(destination\.createNonce\)/);
  assert.match(page, /typeof destination\.projectId === 'number' && Number\.isFinite\(destination\.projectId\) && destination\.projectId > 0/);
  assert.match(page, /setSearchQuery\(''\);/);
  assert.match(page, /setStatusFilter\('all'\);/);
  assert.match(page, /setHighlightedProjectId\(destination\.projectId\);/);
  assert.match(page, /setPendingScrollProjectId\(destination\.projectId\);/);
  assert.match(page, /onConsumeDestination\?\.\(\);/);

  // 滚动一次后清除 pendingScrollProjectId，避免刷新拉回滚动位置，同时保留 highlightedProjectId
  assert.match(page, /const firstMatch = filteredTasks\.find\(\(item\) => isProjectTask\(item, pendingScrollProjectId\)\);/);
  assert.match(page, /scrollIntoView\?\.\(\{ behavior: 'smooth', block: 'center' \}\);/);
  assert.match(page, /setPendingScrollProjectId\(null\);/);

  // 高亮所有匹配行与无任务/多项目提示横幅（中英文）
  assert.match(page, /className=\{isHighlighted \? 'schedule-row-highlighted' : undefined\}/);
  assert.match(page, /data-highlighted=\{isHighlighted \? 'true' : undefined\}/);
  assert.match(page, /schedule-highlight-banner/);
  assert.match(page, /No scheduled tasks found for project/);
  assert.match(page, /未找到项目 .* 关联的定时任务/);
  assert.match(page, /Clear highlight/);
  assert.match(page, /清除高亮/);
  assert.match(page, /setHighlightedProjectId\(null\);/);

  // 确认横幅只在 tasks tab 出现一次
  assert.equal((page.match(/className="schedule-highlight-banner"/g) || []).length, 1);

  // CSS 样式存在
  assert.match(css, /\.schedule-highlight-banner\s*\{/);
  assert.match(css, /\.table tbody tr\.schedule-row-highlighted\s*\{/);
  assert.match(css, /\.table tbody tr\.schedule-row-highlighted:hover\s*\{/);
}

// 4. 行为等价验证：提取 isProjectTask 匹配多项目、默认 playbook 类型、安全体检及无任务场景
{
  const isProjectTask = (task, projectId) => {
    const targetType = task.target_type || 'playbook';
    if (targetType !== 'playbook') return false;
    return task.target_ref.trim() === String(projectId);
  };

  const sample = [
    { id: 1, target_type: 'playbook', target_ref: '10' },
    { id: 2, target_type: '', target_ref: ' 10 ' },
    { id: 3, target_type: 'playbook', target_ref: '20' },
    { id: 4, target_type: 'security_audit', target_ref: '{"scope":"all"}' },
    { id: 5, target_type: 'security_audit', target_ref: '10' },
  ];

  assert.deepEqual(sample.filter((t) => isProjectTask(t, 10)).map((t) => t.id), [1, 2]);
  assert.deepEqual(sample.filter((t) => isProjectTask(t, 20)).map((t) => t.id), [3]);
  assert.deepEqual(sample.filter((t) => isProjectTask(t, 999)).map((t) => t.id), []);
}

console.log('project inline schedule tests passed.');
