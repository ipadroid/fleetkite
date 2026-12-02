export type ForwardMode = 'local' | 'dynamic' | 'remote';

export interface ForwardRule {
  id: string;
  name: string;
  mode: ForwardMode;
  bindHost: string;
  bindPort: number;
  targetHost: string;
  targetPort: number;
  autoStart: boolean;
  closeWithSession: boolean;
}

export interface ActiveForward extends ForwardRule {
  status: 'stopped' | 'starting' | 'running' | 'error';
  lastError?: string;
  rxBytes: number;
  txBytes: number;
  startedAt?: string;
}

export interface TerminalProxyState {
  rules: ActiveForward[];
  route: { host: string; port: number; user: string }[] | null;
  agentRequested: boolean;
  agentForwarded: boolean;
  agentError?: string;
}

export interface TerminalAgent {
  available: boolean;
  keys: { fingerprint: string; comment: string }[];
  error?: string;
}

export type AgentMode = 'on' | 'off';

export function forwardEndpoint(host: string, port: number) {
  return `${host.includes(':') && !host.startsWith('[') ? `[${host}]` : host}:${port}`;
}
