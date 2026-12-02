export const terminalActionMessage = 'fleetkite:terminal-action';
export const terminalActionStatus = 'fleetkite:terminal-action-status';

export interface TerminalStep {
  prompt: string;
  reply: string;
  secret: boolean;
  timeout: number;
}

export interface TerminalPreset {
  id: string;
  name: string;
  command: string;
  steps: TerminalStep[];
}

export type TerminalAction =
  | { kind: 'command'; command: string; execute: boolean }
  | { kind: 'workflow'; command: string; steps: TerminalStep[] }
  | { kind: 'stop' };

export type TerminalActionState = { phase: 'waiting' | 'done' | 'stopped' | 'timeout' | 'rejected'; step: number };

const utf8 = new TextEncoder();
export function validTerminalLine(value: unknown, limit: number): value is string {
  return typeof value === 'string' && utf8.encode(value).length <= limit && !/[\x00-\x1f\x7f-\x9f]/.test(value);
}

export function validWorkflow(command: unknown, steps: unknown): steps is TerminalStep[] {
  return validTerminalLine(command, 4096) && Boolean(command.trim()) && Array.isArray(steps) && steps.length <= 20 &&
    steps.every(step => step && validTerminalLine(step.prompt, 512) && step.prompt.trim() && validTerminalLine(step.reply, 4096) &&
      Number.isInteger(step.timeout) && step.timeout >= 1 && step.timeout <= 120);
}

// Keep partial prompts across writes and ignore terminal control sequences.
export class PromptMatcher {
  private mode: 'text' | 'escape' | 'csi' | 'string' | 'stringEnd' = 'text';
  private line = '';

  feed(output: string) {
    for (const character of output) {
      switch (this.mode) {
        case 'escape':
          this.mode = character === '[' ? 'csi' : ']PX^_'.includes(character) ? 'string' : 'text';
          break;
        case 'csi':
          if (character >= '@' && character <= '~') this.mode = 'text';
          break;
        case 'string':
          if (character === '\x1b') this.mode = 'stringEnd';
          else if (character === '\x07' || character === '\x9c') this.mode = 'text';
          break;
        case 'stringEnd':
          this.mode = character === '\\' ? 'text' : 'string';
          break;
        case 'text':
          if (character === '\x1b') this.mode = 'escape';
          else if (character === '\x9b') this.mode = 'csi';
          else if ('\x90\x98\x9d\x9e\x9f'.includes(character)) this.mode = 'string';
          else if (character === '\r' || character === '\n') this.line = '';
          else if (character === '\b') this.line = this.line.slice(0, -1);
          else if (character >= ' ' && !/[\x7f-\x9f]/.test(character)) {
            this.line += character;
            if (this.line.length > 4096) this.line = this.line.slice(-2048);
          }
      }
    }
    return this.line.trimEnd();
  }
}

export class TerminalWorkflow {
  private steps: TerminalStep[] = [];
  private matcher = new PromptMatcher();
  private timer?: ReturnType<typeof setTimeout>;
  private index = 0;
  private send: (text: string) => boolean;
  private notify: (state: TerminalActionState) => void;

  constructor(send: (text: string) => boolean, notify: (state: TerminalActionState) => void) {
    this.send = send;
    this.notify = notify;
  }

  start(command: string, steps: TerminalStep[]) {
    if (this.active || !steps.length || !validWorkflow(command, steps)) {
      if (!this.active) this.notify({ phase: 'rejected', step: 0 });
      return;
    }
    this.steps = steps.slice();
    this.index = 0;
    if (this.send(command + '\r')) this.wait();
    else this.finish('rejected');
  }

  get active() { return this.steps.length > 0; }

  receive(output: string) {
    const step = this.steps[this.index];
    if (!step || !this.matcher.feed(output).endsWith(step.prompt.trimEnd())) return;
    if (!this.send(step.reply + '\r')) {
      this.finish('rejected');
      return;
    }
    this.index++;
    if (this.index === this.steps.length) this.finish('done');
    else this.wait();
  }

  stop() {
    if (this.active) this.finish('stopped');
  }

  private wait() {
    clearTimeout(this.timer);
    this.matcher = new PromptMatcher();
    this.notify({ phase: 'waiting', step: this.index + 1 });
    this.timer = setTimeout(() => this.finish('timeout'), this.steps[this.index].timeout * 1000);
  }

  private finish(phase: TerminalActionState['phase']) {
    clearTimeout(this.timer);
    const step = phase === 'done' ? this.index : this.index + 1;
    this.steps = [];
    this.notify({ phase, step });
  }
}
