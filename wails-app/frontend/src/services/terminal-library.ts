export type Scope = { scope_type: 'global' | 'group' | 'host'; scope_id?: number };
export type QuickCommand = Scope & {
  id: string; name: string; command: string; category: 'system' | 'docker' | 'network' | 'custom';
  tags: string[]; exec_mode: 'execute' | 'insert'; risk_level: 'normal' | 'confirm' | 'danger';
  pinned: boolean; pin_order: number; use_count: number; created_at?: string; updated_at?: string;
};
export type AutoRespondRule = Scope & {
  id: string; name: string; pattern: string; is_regex: boolean; action_type: 'send_text' | 'send_secret' | 'run_command' | 'notify';
  response_text?: string; secret_ref?: number; command_id?: string; append_enter: boolean; one_shot: boolean; cooldown_ms: number; enabled: boolean;
};

export const terminalBridge = 'fleetkite:terminal-bridge';

export type TerminalControl =
  | { kind: 'disconnect' | 'focus' | 'clear' | 'select-all' | 'copy-selection' | 'macro-stop' }
  | { kind: 'input'; data: string; binary: boolean }
  | { kind: 'paste'; text: string }
  | { kind: 'quick'; text: string; execute: boolean; left: number }
  | { kind: 'responses'; enabled: boolean }
  | { kind: 'approve'; id: string }
  | { kind: 'export-log'; includeTimestamps: boolean }
  | { kind: 'keepalive'; seconds: number }
  | { kind: 'macro-run'; id: string };

export type TerminalReport =
  | { kind: 'geometry'; cols: number; rows: number }
  | { kind: 'input'; data: string; binary: boolean }
  | { kind: 'paste'; text: string }
  | { kind: 'shortcut'; key: 'b' | 'k' }
  | { kind: 'rtt'; ms: number }
  | { kind: 'error' | 'response' | 'response-secret' | 'status' | 'copy' | 'log-export' | 'cwd' | 'open-url' | 'macro-shortcut' | 'session-label'; text: string }
  | { kind: 'macro-state'; name: string; phase: string; step: number; total: number; error?: string }
  | { kind: 'zmodem'; state: string; name?: string; error?: string }
  | { kind: 'focus' | 'ready' | 'request-paste' };

export function matchesScope(scope: Scope, hostId?: number, groups: number[] = []) {
  return scope.scope_type === 'global' || (scope.scope_type === 'host'
    ? hostId !== undefined && hostId === scope.scope_id : scope.scope_id !== undefined && groups.includes(scope.scope_id));
}

const parameterPattern = /\{\{([\w\u0080-\uffff-]+)(?::([^{}\r\n]*))?\}\}/g;

export function commandParameters(command: string) {
  const params = new Map<string, { name: string; value: string; options?: string[] }>();
  for (const [, name, initial = ''] of command.matchAll(parameterPattern)) {
    if (params.has(name)) continue;
    const options = initial.includes('|') ? initial.split('|') : undefined;
    params.set(name, { name, value: options?.[0] ?? initial, options });
  }
  return [...params.values()];
}

export function renderCommand(command: string, values: Record<string, string>) {
  // Split the cursor marker before substitution so parameter values remain literal.
  const [first, ...remaining] = command.split('${cursor}');
  const substitute = (text: string) => text.replace(parameterPattern, (_, name: string) =>
    Object.prototype.hasOwnProperty.call(values, name) ? values[name] : '');
  const prefix = substitute(first);
  const tail = substitute(remaining.join(''));
  return { text: prefix + tail, left: Array.from(tail).length };
}

export function matchesCommand(item: QuickCommand, query: string, displayName = item.name) {
  const text = [item.name, displayName, item.command, ...(item.tags ?? [])].join(' ').toLocaleLowerCase();
  return query.trim().toLocaleLowerCase().split(/\s+/).every(part => {
    if (text.includes(part)) return true;
    let index = 0;
    for (const char of part) {
      const next = text.indexOf(char, index);
      if (next < 0) return false;
      index = next + 1;
    }
    return true;
  });
}

export function terminalEntryID() {
  return Array.from(crypto.getRandomValues(new Uint32Array(3)), value => value.toString(16)).join('-');
}
