import assert from 'node:assert/strict';
import {
  buildCronFromState,
  createDefaultCronState,
  describeCron,
  parseCronToState,
} from './src/services/cron-utils.ts';

// 1. 每 N 分钟 / 每小时 / 每天 / 每周 / 每月 双向转换测试
{
  const interval5 = { ...createDefaultCronState(), mode: 'interval', intervalUnit: 'minute', intervalEvery: 5 };
  assert.equal(buildCronFromState(interval5), '*/5 * * * *');
  const parsed5 = parseCronToState('*/5 * * * *');
  assert.equal(parsed5.mode, 'interval');
  assert.equal(parsed5.intervalUnit, 'minute');
  assert.equal(parsed5.intervalEvery, 5);
  assert.equal(describeCron('*/5 * * * *', 'zh'), '每隔 5 分钟执行一次');
  assert.equal(describeCron('*/5 * * * *', 'en'), 'Every 5 minutes');
}

{
  const interval1Min = { ...createDefaultCronState(), mode: 'interval', intervalUnit: 'minute', intervalEvery: 1 };
  assert.equal(buildCronFromState(interval1Min), '* * * * *');
  const parsed1Min = parseCronToState('* * * * *');
  assert.equal(parsed1Min.mode, 'interval');
  assert.equal(parsed1Min.intervalEvery, 1);
  assert.equal(describeCron('* * * * *', 'zh'), '每分钟执行一次');
}

{
  const interval4Hour = { ...createDefaultCronState(), mode: 'interval', intervalUnit: 'hour', intervalEvery: 4 };
  assert.equal(buildCronFromState(interval4Hour), '0 */4 * * *');
  const parsed4Hour = parseCronToState('0 */4 * * *');
  assert.equal(parsed4Hour.mode, 'interval');
  assert.equal(parsed4Hour.intervalUnit, 'hour');
  assert.equal(parsed4Hour.intervalEvery, 4);
  assert.equal(describeCron('0 */4 * * *', 'en'), 'Every 4 hours');
}

{
  const hourly = { ...createDefaultCronState(), mode: 'hourly', minute: 15 };
  assert.equal(buildCronFromState(hourly), '15 * * * *');
  const parsedHourly = parseCronToState('15 * * * *');
  assert.equal(parsedHourly.mode, 'hourly');
  assert.equal(parsedHourly.minute, 15);
  assert.equal(describeCron('15 * * * *', 'zh'), '每小时第 15 分钟执行');
}

{
  const daily = { ...createDefaultCronState(), mode: 'daily', hour: 3, minute: 30 };
  assert.equal(buildCronFromState(daily), '30 3 * * *');
  const parsedDaily = parseCronToState('30 3 * * *');
  assert.equal(parsedDaily.mode, 'daily');
  assert.equal(parsedDaily.hour, 3);
  assert.equal(parsedDaily.minute, 30);
  assert.equal(describeCron('30 3 * * *', 'zh'), '每天 03:30 执行');
}

{
  const weekly = { ...createDefaultCronState(), mode: 'weekly', hour: 9, minute: 5, weekdays: [5, 1, 7] };
  assert.equal(buildCronFromState(weekly), '5 9 * * 1,5,0');
  const parsedWeekly = parseCronToState('5 9 * * 7,1,5');
  assert.equal(parsedWeekly.mode, 'weekly');
  assert.deepEqual(parsedWeekly.weekdays, [1, 5, 0]);
  assert.match(describeCron('5 9 * * 1,5,0', 'zh'), /周一、周五、周日 09:05/);
  assert.match(describeCron('5 9 * * 1,5,0', 'en'), /Mon, Fri, Sun at 09:05/);
}

{
  const monthly = { ...createDefaultCronState(), mode: 'monthly', dayOfMonth: 18, hour: 22, minute: 0 };
  assert.equal(buildCronFromState(monthly), '0 22 18 * *');
  const parsedMonthly = parseCronToState('0 22 18 * *');
  assert.equal(parsedMonthly.mode, 'monthly');
  assert.equal(parsedMonthly.dayOfMonth, 18);
  assert.equal(describeCron('0 22 18 * *', 'zh'), '每月 18 日 22:00 执行');
}

// 2. 复杂表达式回退到 custom 模式
{
  const custom = parseCronToState('0 9 1,15 * 1-5');
  assert.equal(custom.mode, 'custom');
  assert.equal(custom.customExpr, '0 9 1,15 * 1-5');
  assert.equal(buildCronFromState(custom), '0 9 1,15 * 1-5');
  assert.equal(describeCron('0 9 1,15 * 1-5', 'en'), 'Custom Cron: 0 9 1,15 * 1-5');
}

console.log('cron-utils bidirectional generation & parsing tests passed.');
