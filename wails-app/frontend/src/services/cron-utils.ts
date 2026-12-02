export type CronMode = 'interval' | 'hourly' | 'daily' | 'weekly' | 'monthly' | 'custom';

export type CronIntervalUnit = 'minute' | 'hour';

export interface CronBuilderState {
  mode: CronMode;
  intervalUnit: CronIntervalUnit;
  intervalEvery: number;
  minute: number;
  hour: number;
  dayOfMonth: number;
  weekdays: number[]; // 0=周日, 1=周一 .. 6=周六
  customExpr: string;
}

export function createDefaultCronState(): CronBuilderState {
  return {
    mode: 'daily',
    intervalUnit: 'minute',
    intervalEvery: 15,
    minute: 0,
    hour: 2,
    dayOfMonth: 1,
    weekdays: [1, 3, 5],
    customExpr: '0 2 * * *',
  };
}

function clampInt(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, Math.trunc(value)));
}

function normalizeWeekdays(days: number[]): number[] {
  const seen = new Set<number>();
  for (const d of days) {
    if (!Number.isFinite(d)) continue;
    const normalized = d === 7 ? 0 : Math.trunc(d);
    if (normalized >= 0 && normalized <= 6) {
      seen.add(normalized);
    }
  }
  const sorted = Array.from(seen).sort((a, b) => {
    // 将周一(1)..周六(6)排在周日(0)前展示更符合习惯
    const orderA = a === 0 ? 7 : a;
    const orderB = b === 0 ? 7 : b;
    return orderA - orderB;
  });
  return sorted.length > 0 ? sorted : [1];
}

/**
 * 将图形化状态生成标准 5 位 Linux Cron 表达式。
 */
export function buildCronFromState(state: CronBuilderState): string {
  const minute = clampInt(state.minute, 0, 59);
  const hour = clampInt(state.hour, 0, 23);
  const dom = clampInt(state.dayOfMonth, 1, 31);

  switch (state.mode) {
    case 'interval': {
      if (state.intervalUnit === 'hour') {
        const every = clampInt(state.intervalEvery, 1, 23);
        return every === 1 ? '0 * * * *' : `0 */${every} * * *`;
      }
      const every = clampInt(state.intervalEvery, 1, 59);
      return every === 1 ? '* * * * *' : `*/${every} * * * *`;
    }
    case 'hourly':
      return `${minute} * * * *`;
    case 'daily':
      return `${minute} ${hour} * * *`;
    case 'weekly': {
      const days = normalizeWeekdays(state.weekdays);
      return `${minute} ${hour} * * ${days.join(',')}`;
    }
    case 'monthly':
      return `${minute} ${hour} ${dom} * *`;
    case 'custom':
    default:
      return state.customExpr.trim();
  }
}

function parseExactInt(token: string, min: number, max: number): number | null {
  if (!/^\d+$/.test(token)) return null;
  const n = Number(token);
  if (!Number.isInteger(n) || n < min || n > max) return null;
  return n;
}

/**
 * 将标准 5 位 Cron 表达式解析回图形化模式；超出图形模式范围的复杂表达式回退为 custom 模式。
 */
export function parseCronToState(expr: string): CronBuilderState {
  const trimmed = expr.trim().replace(/\s+/g, ' ');
  const base = createDefaultCronState();
  base.customExpr = trimmed || '* * * * *';

  const fields = trimmed.split(' ');
  if (fields.length !== 5) {
    return { ...base, mode: 'custom' };
  }
  const [minF, hourF, domF, monF, dowF] = fields;

  // 仅当 month 为通配符时，才可能匹配图形模式
  if (monF !== '*') {
    return { ...base, mode: 'custom' };
  }

  // 每分钟: * * * * *
  if (minF === '*' && hourF === '*' && domF === '*' && dowF === '*') {
    return { ...base, mode: 'interval', intervalUnit: 'minute', intervalEvery: 1 };
  }

  // 每 N 分钟: */n * * * *
  if (/^\*\/\d+$/.test(minF) && hourF === '*' && domF === '*' && dowF === '*') {
    const step = parseExactInt(minF.slice(2), 1, 59);
    if (step !== null) {
      return { ...base, mode: 'interval', intervalUnit: 'minute', intervalEvery: step };
    }
  }

  // 每 N 小时整点: 0 */n * * *
  if (minF === '0' && /^\*\/\d+$/.test(hourF) && domF === '*' && dowF === '*') {
    const step = parseExactInt(hourF.slice(2), 1, 23);
    if (step !== null) {
      return { ...base, mode: 'interval', intervalUnit: 'hour', intervalEvery: step };
    }
  }

  // 每小时第 M 分钟: m * * * *
  const exactMin = parseExactInt(minF, 0, 59);
  if (exactMin !== null && hourF === '*' && domF === '*' && dowF === '*') {
    if (exactMin === 0) {
      // 0 * * * * 可视作每小时 0 分，也与 interval 1 hour 等价；归为 hourly 更直观，interval 仅保留给步长
      return { ...base, mode: 'hourly', minute: 0 };
    }
    return { ...base, mode: 'hourly', minute: exactMin };
  }

  const exactHour = parseExactInt(hourF, 0, 23);
  if (exactMin !== null && exactHour !== null) {
    // 每天: m h * * *
    if (domF === '*' && dowF === '*') {
      return { ...base, mode: 'daily', minute: exactMin, hour: exactHour };
    }

    // 每月某天: m h d * *
    const exactDom = parseExactInt(domF, 1, 31);
    if (exactDom !== null && dowF === '*') {
      return { ...base, mode: 'monthly', minute: exactMin, hour: exactHour, dayOfMonth: exactDom };
    }

    // 每周某几天: m h * * 1,3,5
    if (domF === '*' && dowF !== '*') {
      const parts = dowF.split(',');
      const parsedDays: number[] = [];
      let valid = parts.length > 0;
      for (const p of parts) {
        const d = parseExactInt(p, 0, 7);
        if (d === null) {
          valid = false;
          break;
        }
        parsedDays.push(d === 7 ? 0 : d);
      }
      if (valid) {
        return {
          ...base,
          mode: 'weekly',
          minute: exactMin,
          hour: exactHour,
          weekdays: normalizeWeekdays(parsedDays),
        };
      }
    }
  }

  return { ...base, mode: 'custom' };
}

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

const WEEKDAY_ZH: Record<number, string> = {
  0: '周日',
  1: '周一',
  2: '周二',
  3: '周三',
  4: '周四',
  5: '周五',
  6: '周六',
};

const WEEKDAY_EN: Record<number, string> = {
  0: 'Sun',
  1: 'Mon',
  2: 'Tue',
  3: 'Wed',
  4: 'Thu',
  5: 'Fri',
  6: 'Sat',
};

/**
 * 为标准 5 位 Cron 表达式生成中英文人话周期摘要。
 */
export function describeCron(expr: string, lang: 'zh' | 'en'): string {
  const trimmed = expr.trim().replace(/\s+/g, ' ');
  if (!trimmed) {
    return lang === 'zh' ? '未设置表达式' : 'Empty expression';
  }
  const fields = trimmed.split(' ');
  if (fields.length !== 5) {
    return lang === 'zh' ? '需要标准 5 位 Cron（分 时 日 月 周）' : 'Requires standard 5-field Cron (min hour dom mon dow)';
  }

  const parsed = parseCronToState(trimmed);
  const hhmm = `${pad2(parsed.hour)}:${pad2(parsed.minute)}`;

  switch (parsed.mode) {
    case 'interval':
      if (parsed.intervalUnit === 'hour') {
        return lang === 'zh'
          ? `每隔 ${parsed.intervalEvery} 小时执行一次`
          : `Every ${parsed.intervalEvery} hour${parsed.intervalEvery > 1 ? 's' : ''}`;
      }
      if (parsed.intervalEvery === 1) {
        return lang === 'zh' ? '每分钟执行一次' : 'Every minute';
      }
      return lang === 'zh'
        ? `每隔 ${parsed.intervalEvery} 分钟执行一次`
        : `Every ${parsed.intervalEvery} minutes`;
    case 'hourly':
      return lang === 'zh'
        ? `每小时第 ${pad2(parsed.minute)} 分钟执行`
        : `Hourly at minute :${pad2(parsed.minute)}`;
    case 'daily':
      return lang === 'zh' ? `每天 ${hhmm} 执行` : `Daily at ${hhmm}`;
    case 'weekly': {
      const names = parsed.weekdays.map(d => (lang === 'zh' ? WEEKDAY_ZH[d] : WEEKDAY_EN[d]));
      return lang === 'zh'
        ? `每周 ${names.join('、')} ${hhmm} 执行`
        : `Weekly on ${names.join(', ')} at ${hhmm}`;
    }
    case 'monthly':
      return lang === 'zh'
        ? `每月 ${parsed.dayOfMonth} 日 ${hhmm} 执行`
        : `Monthly on day ${parsed.dayOfMonth} at ${hhmm}`;
    case 'custom':
    default:
      return lang === 'zh' ? `自定义 Cron: ${trimmed}` : `Custom Cron: ${trimmed}`;
  }
}
