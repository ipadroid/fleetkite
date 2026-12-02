import { useEffect, useMemo, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { matchesCommand, type QuickCommand } from '../../services/terminal-library';
import type { TerminalMacro } from '../../services/terminal-macros';
import type { LocalTerminalCapability } from '../../services/api';
import { isLocalSession, localTabTitle, terminalEndpoint, type TerminalAsset, type TerminalHost, type TerminalSessionKind } from '../../services/terminal';
import { parseQuickConnectQuery } from '../../services/terminal-tier2';
import { TerminalModal, commandName, type RunCommand } from './TerminalLibrary';

type LauncherItem =
  | { id: string; kind: 'local'; title: string; subtitle: string }
  | { id: string; kind: 'quick-connect'; title: string; subtitle: string; query: string }
  | { id: string; kind: 'tab'; title: string; subtitle: string; tabId: number; phase: string; sessionKind?: TerminalSessionKind }
  | { id: string; kind: 'host'; title: string; subtitle: string; host: TerminalHost }
  | { id: string; kind: 'command'; title: string; subtitle: string; command: QuickCommand }
  | { id: string; kind: 'macro'; title: string; subtitle: string; macro: TerminalMacro };

function fuzzyMatch(haystack: string, query: string): boolean {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return true;
  const text = haystack.toLocaleLowerCase();
  return q.split(/\s+/).every(part => text.includes(part));
}

export function TerminalQuickLauncher({
  tabs,
  hosts,
  commands,
  macros,
  connected,
  activeIsLocal = false,
  localCapability,
  localLabels = {},
  onSelectTab,
  onOpenHost,
  onOpenLocal,
  onRunCommand,
  onRunMacro,
  onQuickConnect,
  close,
}: {
  tabs: { id: number; kind?: TerminalSessionKind; host: TerminalHost; phase: string }[];
  hosts: TerminalAsset[];
  commands: QuickCommand[];
  macros: TerminalMacro[];
  connected: boolean;
  activeIsLocal?: boolean;
  localCapability?: LocalTerminalCapability;
  localLabels?: Record<number, string>;
  onSelectTab: (tabId: number) => void;
  onOpenHost: (host: TerminalHost) => void;
  onOpenLocal?: () => void;
  onRunCommand: RunCommand;
  onRunMacro: (macro: TerminalMacro) => void;
  onQuickConnect: (initialQuery: string) => void;
  close: () => void;
}) {
  const { t, language } = useI18n();
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(0);
  const optionRefs = useRef<(HTMLButtonElement | null)[]>([]);

  const items = useMemo<LauncherItem[]>(() => {
    const out: LauncherItem[] = [];
    const parsedQuick = parseQuickConnectQuery(query);
    if (parsedQuick) {
      const label = `${parsedQuick.user ? `${parsedQuick.user}@` : ''}${parsedQuick.host}${parsedQuick.port ? `:${parsedQuick.port}` : ''}`;
      out.push({
        id: 'quick-connect-inline',
        kind: 'quick-connect',
        title: t('terminal.launcher.quickConnectTo', { target: label }),
        subtitle: t('terminal.quickConnect.subtitle'),
        query: query.trim(),
      });
    }

    if (onOpenLocal && localCapability?.supported && fuzzyMatch(`local shell terminal 本机 终端 ${localCapability.shell ?? ''}`, query)) {
      out.push({
        id: 'open-local-shell',
        kind: 'local',
        title: t('terminal.local.open'),
        subtitle: localCapability.shell || t('terminal.local.title'),
      });
    }

    for (const tab of tabs) {
      const local = isLocalSession(tab);
      const name = local
        ? localTabTitle(localLabels[tab.id], t('terminal.local.tabTitle'))
        : (tab.host.name || tab.host.ip);
      const ep = local
        ? (localCapability?.shell || t('terminal.local.title'))
        : terminalEndpoint(tab.host);
      if (fuzzyMatch(`${name} ${ep} ${local ? 'local 本机' : ''}`, query)) {
        out.push({ id: `tab-${tab.id}`, kind: 'tab', title: name, subtitle: ep, tabId: tab.id, phase: tab.phase, sessionKind: tab.kind });
      }
    }

    for (const host of hosts) {
      const name = host.name || host.ip;
      const ep = terminalEndpoint(host);
      if (fuzzyMatch(`${name} ${ep}`, query)) {
        out.push({ id: `host-${host.id}`, kind: 'host', title: name, subtitle: ep, host });
      }
    }

    if (connected) {
      if (!activeIsLocal) {
        for (const macro of macros) {
          if (fuzzyMatch(`${macro.name} ${macro.shortcut || ''}`, query)) {
            out.push({
              id: `macro-${macro.id}`,
              kind: 'macro',
              title: macro.name,
              subtitle: macro.shortcut || t('terminal.macros.stepsCount', { count: macro.steps.length }),
              macro,
            });
          }
        }
      }
      for (const cmd of commands) {
        const display = commandName(cmd, language === 'zh');
        if (matchesCommand(cmd, query, display)) {
          out.push({ id: `cmd-${cmd.id}`, kind: 'command', title: display, subtitle: cmd.command, command: cmd });
        }
      }
    }

    if (!parsedQuick) {
      out.push({
        id: 'quick-connect-open',
        kind: 'quick-connect',
        title: t('terminal.quickConnect.title'),
        subtitle: t('terminal.quickConnect.subtitle'),
        query: query.trim(),
      });
    }
    return out.slice(0, 60);
  }, [tabs, hosts, commands, macros, connected, activeIsLocal, localCapability, localLabels, onOpenLocal, query, language, t]);

  useEffect(() => {
    setSelected(prev => Math.min(prev, Math.max(0, items.length - 1)));
  }, [items.length]);

  useEffect(() => {
    optionRefs.current[selected]?.scrollIntoView({ block: 'nearest' });
  }, [selected, query]);

  function execute(item: LauncherItem) {
    switch (item.kind) {
      case 'local':
        onOpenLocal?.();
        close();
        break;
      case 'quick-connect':
        onQuickConnect(item.query);
        break;
      case 'tab':
        onSelectTab(item.tabId);
        close();
        break;
      case 'host':
        onOpenHost(item.host);
        close();
        break;
      case 'macro':
        onRunMacro(item.macro);
        close();
        break;
      case 'command':
        onRunCommand(item.command);
        break;
    }
  }

  const badgeLabel = (item: LauncherItem) => {
    if (item.kind === 'local') return t('terminal.local.badge');
    if (item.kind === 'tab' && item.sessionKind === 'local') return t('terminal.local.badge');
    return t(`terminal.launcher.kind.${item.kind}`);
  };

  return <TerminalModal title={t('terminal.launcher.title')} close={close}>
    <input
      autoFocus
      type="search"
      className="form-input"
      placeholder={t('terminal.launcher.placeholder')}
      aria-label={t('terminal.launcher.placeholder')}
      value={query}
      onChange={event => { setQuery(event.target.value); setSelected(0); }}
      onKeyDown={event => {
        if (event.key === 'Enter' && items[selected]) {
          event.preventDefault();
          execute(items[selected]);
        } else if ((event.key === 'ArrowDown' || event.key === 'ArrowUp') && items.length) {
          event.preventDefault();
          setSelected((selected + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length);
        }
      }}
    />
    <div className="terminal-palette-results">
      {items.map((item, index) => <button
        type="button"
        key={item.id}
        data-active={index === selected}
        ref={el => { optionRefs.current[index] = el; }}
        onClick={() => execute(item)}
      >
        <span className="terminal-launcher-row">
          <span className={`terminal-launcher-kind is-${item.kind === 'tab' && item.sessionKind === 'local' ? 'local' : item.kind}`}>
            {badgeLabel(item)}
          </span>
          <strong>{item.title}</strong>
        </span>
        <code>{item.subtitle}</code>
      </button>)}
      {!items.length && <p>{t('terminal.noMatches')}</p>}
    </div>
  </TerminalModal>;
}
