import { memo, useCallback, useEffect, useRef, useState, type CSSProperties, type FormEvent, type KeyboardEvent } from 'react';
import { BrowserOpenURL, ClipboardGetText, ClipboardSetText, EventsOn } from '../../wailsjs/runtime/runtime';
import { useToast } from '../components/common/Toast';
import { Icon, IconButton } from '../components/common/ActionIcon';
import { useI18n } from '../i18n';
import { api, type Group, type LocalTerminalCapability, type TerminalTransfer } from '../services/api';
import { HostProfileDialog } from '../components/Inventory/HostProfileDialog';
import { TerminalInventory } from '../components/Terminal/TerminalInventory';
import { TerminalAppearanceDialog } from '../components/Terminal/TerminalAppearanceDialog';
import { TerminalProxy } from '../components/Terminal/TerminalProxy';
import type { AgentMode } from '../services/terminal-proxy';
import type { HostEditorTab } from '../components/Inventory/HostEditor';
import { TerminalFiles } from '../components/Terminal/TerminalFiles';
import { TerminalPlaybooks } from '../components/Terminal/TerminalPlaybooks';
import { TerminalMacros } from '../components/Terminal/TerminalMacros';
import { TerminalMonitorBar } from '../components/Terminal/TerminalMonitorBar';
import { TerminalQuickLauncher } from '../components/Terminal/TerminalQuickLauncher';
import { TerminalQuickConnectModal } from '../components/Terminal/TerminalQuickConnectModal';
import { CommandParameters, TerminalLibrary, TerminalModal, commandName,
  type RunCommand, type TerminalLibraryView } from '../components/Terminal/TerminalLibrary';
import { normalizeMacroShortcut, shortcutFromKeyboardEvent, terminalMacroShortcutsMessage,
  type TerminalMacro, type TerminalMacroState } from '../services/terminal-macros';
import { readTabColors, tabColorKey, tabColorPresets, validateExternalURL, writeTabColor } from '../services/terminal-tier2';
import { isLocalSession, localTabTitle, terminalEndpoint, terminalPhaseMessage, terminalPhases,
  type TerminalAsset, type TerminalHost, type TerminalPhase, type TerminalSessionKind } from '../services/terminal';
import { terminalActionMessage, terminalActionStatus, type TerminalAction, type TerminalActionState } from '../services/terminal-presets';
import { commandParameters, matchesScope, renderCommand, terminalBridge, type AutoRespondRule,
  type QuickCommand, type TerminalControl, type TerminalReport } from '../services/terminal-library';
import { isTransferActive, resolveCommandTargets } from '../services/terminal-playbooks';
import { paneIds, terminalLayout, type PaneBounds, type SplitDirection, type TerminalPane,
  type TerminalWorkspaceState } from '../services/terminal-layout';
import { normalizeTerminalAppearance, readTerminalAppearance, terminalAppearanceColors, terminalAppearanceKey,
  terminalAppearanceMessage, withTerminalAppearance, type TerminalAppearance } from '../services/terminal-appearance';
import { readTerminalPreferences, saveTerminalPreferences, terminalPreferencesMessage,
  type TerminalPreferences } from '../services/terminal-preferences';
import './TerminalWorkspace.css';

export type { TerminalHost } from '../services/terminal';

type Drawer = 'files' | 'command' | 'proxy' | 'appearance';
type Port = {
  token: string;
  send: (detail: TerminalControl) => void;
  action: (action: TerminalAction) => void;
  retry: (agentMode?: AgentMode) => void;
};
type Metrics = { cols?: number; rows?: number; rtt?: number; status?: string; hits?: number; action?: TerminalActionState };
type PanelReport = TerminalReport | { kind: 'action'; state: TerminalActionState } | { kind: 'reset' };
type ConfirmDialogState = {
  title: string;
  message: string;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => void;
};

function tabName(tab: TerminalPane) {
  return tab.host.name || tab.host.ip;
}

function preference(key: string): string | null {
  try { return localStorage.getItem(`fleetkite.terminal.${key}`); } catch { return null; }
}

function savePreference(key: string, value: string) {
  try { localStorage.setItem(`fleetkite.terminal.${key}`, value); } catch { /* Keep the session preference. */ }
}

function revoke(url: string) {
  void api.inventory.closeTerminal(new URL(url).hash.slice(1)).catch(() => {});
}

function boundsStyle({ x, y, width, height }: PaneBounds) {
  return { left: `${x}%`, top: `${y}%`, width: `${width}%`, height: `${height}%` };
}

const TerminalPanel = memo(function TerminalPanel({ tab, label, bounds, shown, focused, split, maximized, status, appearance,
  preferences, macroShortcuts, onActivate, onMaximize, onClose, onPhaseChange, register, report }: {
  tab: TerminalPane; label: string; bounds: PaneBounds; shown: boolean; focused: boolean; split: boolean; maximized: boolean; status?: string;
  appearance: TerminalAppearance; preferences: TerminalPreferences; macroShortcuts: string[];
  onActivate: (id: number) => void;
  onMaximize: (id: number) => void;
  onClose: (id: number) => void;
  onPhaseChange: (id: number, phase: TerminalPhase) => void;
  register: (id: number, port?: Port) => void;
  report: (id: number, detail: PanelReport) => void;
}) {
  const { t, language } = useI18n();
  const [sessionLanguage] = useState(language);
  const frame = useRef<HTMLIFrameElement>(null);
  const currentAppearance = useRef(appearance);
  currentAppearance.current = appearance;
  const currentPreferences = useRef(preferences);
  currentPreferences.current = preferences;
  const currentMacroShortcuts = useRef(macroShortcuts);
  currentMacroShortcuts.current = macroShortcuts;
  const [url, setURL] = useState('');
  const [startError, setStartError] = useState('');
  const issuedTabURL = useRef('');
  const [attempt, setAttempt] = useState<{ agentMode?: AgentMode }>({});

  useEffect(() => () => {
    if (issuedTabURL.current) revoke(issuedTabURL.current);
  }, []);
  const { id, host, phase } = tab;
  const local = isLocalSession(tab);

  const retry = useCallback((agentMode?: AgentMode) => {
    if (local) return;
    setURL('');
    setStartError('');
    report(id, { kind: 'reset' });
    onPhaseChange(id, 'connecting');
    setAttempt({ agentMode });
  }, [id, local, onPhaseChange, report]);

  useEffect(() => {
    let disposed = false;
    let origin = '';
    const receive = (event: MessageEvent) => {
      if (event.origin !== origin || event.source !== frame.current?.contentWindow) return;
      if (event.data?.type === terminalPhaseMessage && terminalPhases.includes(event.data.phase)) {
        onPhaseChange(id, event.data.phase);
      }
      if (event.data?.type === terminalActionStatus) report(id, { kind: 'action', state: event.data.state });
      if (event.data?.type === terminalBridge && event.data.detail) {
        if (event.data.detail.kind === 'ready') {
          syncAppearanceRef.current();
          syncPreferencesRef.current();
          if (!local) syncMacroShortcutsRef.current();
          return;
        }
        report(id, event.data.detail);
      }
    };
    window.addEventListener('message', receive);
    queueMicrotask(() => {
      if (disposed) return;
      const connection = local
        ? api.terminal.startLocalTab(sessionLanguage)
        : issuedTabURL.current
          ? api.terminal.reconnectTab(new URL(issuedTabURL.current).hash.slice(1), attempt.agentMode)
          : tab.initialURL
            ? Promise.resolve(tab.initialURL)
            : tab.quickConnectSource
              ? api.terminal.duplicateQuickConnectTab(tab.quickConnectSource)
              : api.terminal.startTab(host.id, sessionLanguage);
      connection.then(value => {
        if (disposed) { revoke(value); return; }
        issuedTabURL.current = value;
        const destination = new URL(value);
        origin = destination.origin;
        const token = destination.hash.slice(1);
        const post = (type: string, data: object) => frame.current?.contentWindow?.postMessage({ type, token, ...data }, origin);
        register(id, {
          token,
          send: detail => post(terminalBridge, { detail }),
          action: action => post(terminalActionMessage, { action }),
          retry: local ? () => {} : retry,
        });
        setURL(withTerminalAppearance(value, currentAppearance.current));
      }).catch(error => {
        if (disposed) return;
        setStartError(String(error));
        onPhaseChange(id, 'failed');
        register(id, { token: issuedTabURL.current ? new URL(issuedTabURL.current).hash.slice(1) : '',
          send: () => {}, action: () => {}, retry: local ? () => {} : retry });
      });
    });
    return () => {
      disposed = true;
      window.removeEventListener('message', receive);
      register(id);
    };
  }, [attempt, host.id, id, local, onPhaseChange, register, report, retry, sessionLanguage]);

  function syncAppearance() {
    if (!url) return;
    const destination = new URL(url);
    frame.current?.contentWindow?.postMessage({ type: terminalAppearanceMessage, token: destination.hash.slice(1),
      appearance: currentAppearance.current }, destination.origin);
  }
  const syncAppearanceRef = useRef(syncAppearance);
  syncAppearanceRef.current = syncAppearance;

  function syncPreferences() {
    if (!url) return;
    const destination = new URL(url);
    frame.current?.contentWindow?.postMessage({ type: terminalPreferencesMessage, token: destination.hash.slice(1),
      preferences: currentPreferences.current }, destination.origin);
  }
  const syncPreferencesRef = useRef(syncPreferences);
  syncPreferencesRef.current = syncPreferences;

  function syncMacroShortcuts() {
    if (!url || local) return;
    const destination = new URL(url);
    frame.current?.contentWindow?.postMessage({ type: terminalMacroShortcutsMessage, token: destination.hash.slice(1),
      shortcuts: currentMacroShortcuts.current }, destination.origin);
  }
  const syncMacroShortcutsRef = useRef(syncMacroShortcuts);
  syncMacroShortcutsRef.current = syncMacroShortcuts;

  useEffect(() => {
    syncAppearance();
  }, [url, appearance]);

  useEffect(() => {
    syncPreferences();
  }, [url, preferences]);

  useEffect(() => {
    syncMacroShortcuts();
  }, [url, local, macroShortcuts.join(',')]);

  return <section aria-label={label} aria-hidden={!shown} className="terminal-panel" data-focused={focused}
    data-session-kind={local ? 'local' : 'ssh'} data-split={split} style={boundsStyle(bounds)}>
    {split && <header className="terminal-pane-header" onClick={() => onActivate(id)}>
      <span className="terminal-tab-dot" data-phase={phase} aria-hidden="true" />
      <span className="terminal-pane-name" title={label}>{label}</span>
      <span className="terminal-pane-phase">{t(local && phase === 'disconnected' ? 'terminal.local.exited' : `terminal.${phase}`)}</span>
      <IconButton icon={maximized ? 'restorePane' : 'maximizePane'}
        label={t(maximized ? 'terminal.pane.restore' : 'terminal.pane.maximize')}
        onClick={event => { event.stopPropagation(); onMaximize(id); }} />
      <IconButton icon="close" label={t('terminal.pane.close', { pane: label })}
        onClick={event => { event.stopPropagation(); onClose(id); }} />
    </header>}
    <div className="terminal-panel-screen">
      {url && <iframe ref={frame} title={`${local ? 'Local' : 'SSH'} · ${tabName(tab)}`} src={url}
        tabIndex={shown ? 0 : -1} sandbox="allow-scripts allow-same-origin" referrerPolicy="no-referrer"
        onLoad={() => { syncAppearance(); syncPreferences(); if (!local) syncMacroShortcuts(); }} />}
      {!url && !startError && <p className="terminal-panel-message" role="status">{t('terminal.connecting')}</p>}
      {!startError && status && (phase === 'failed' || phase === 'disconnected') &&
        <p className="terminal-panel-diagnostic terminal-panel-message" role="status">{status}</p>}
      {(startError || phase === 'expired') && <div className="terminal-panel-message">
        <p role="alert">{startError ? t('terminal.startFailed', { error: startError }) : t('terminal.expired')}</p>
        {!local && <button type="button" className="btn btn-secondary btn-sm" onClick={() => retry()}>{t('terminal.retry')}</button>}
      </div>}
    </div>
  </section>;
});

export function TerminalWorkspace({ visible, state, onOpen, onOpenLocal, onClosePanes, onReorder, onSelectTab, onSelectPane,
  onSplit, onResizeSplit, onToggleMaximized, onPhaseChange, onOpenInventory, onOpenProject, onOpenAudit, onEditHost,
  onAddHost, onAddGroup, onHostSaved, hostRevision }: {
  visible: boolean; state: TerminalWorkspaceState;
  onOpen: (host: TerminalHost, initialURL?: string) => void;
  onOpenLocal?: () => void;
  onClosePanes: (ids: number[]) => void;
  onReorder?: (fromId: number, toId: number) => void;
  onSelectTab: (id?: number) => void;
  onSelectPane: (id: number) => void;
  onSplit: (pane: TerminalPane, direction: SplitDirection, quickConnectSource?: string) => void;
  onResizeSplit: (id: number, ratio: number, relative: boolean) => void;
  onToggleMaximized: (id: number) => void;
  onPhaseChange: (id: number, phase: TerminalPhase) => void; onOpenInventory: () => void;
  onOpenProject: (projectId: number) => void; onOpenAudit: () => void;
  onEditHost: (id: number, tab?: HostEditorTab) => void;
  onAddHost: (groupId?: number) => void;
  onAddGroup: () => void;
  onHostSaved?: () => void;
  hostRevision: number;
}) {
  const { t, language } = useI18n();
  const toast = useToast();
  const [hosts, setHosts] = useState<TerminalAsset[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [profileHost, setProfileHost] = useState<TerminalHost>();
  const [appearance, setAppearance] = useState(readTerminalAppearance);
  const [appearancePreview, setAppearancePreview] = useState<TerminalAppearance>();
  const [preferences, setPreferences] = useState<TerminalPreferences>(readTerminalPreferences);
  const [logPaths, setLogPaths] = useState<Record<number, string>>({});
  const [tabCwds, setTabCwds] = useState<Record<number, { path: string; revision: number }>>({});
  const [tabColors, setTabColors] = useState<Record<string, string>>(readTabColors);
  const [tabMenu, setTabMenu] = useState<{ id: number; x: number; y: number }>();
  const [draggingTabId, setDraggingTabId] = useState<number>();
  const [dragOverTabId, setDragOverTabId] = useState<number>();
  const [quickConnectQuery, setQuickConnectQuery] = useState<string | null>(null);
  const [reconnecting, setReconnecting] = useState<Record<number, { attempt: number; max: number }>>({});
  const [hostsCollapsed, setHostsCollapsed] = useState(false);
  const [drawer, setDrawer] = useState<Drawer | undefined>(() => {
    const saved = preference('drawer') as Drawer | null;
    return saved && ['files', 'command', 'proxy', 'appearance'].includes(saved) ? saved : undefined;
  });
  const [drawerWidth, setDrawerWidth] = useState(() => Math.max(260, Math.min(340, Number(preference('drawerWidth')) || 290)));
  const [resizingSplit, setResizingSplit] = useState(false);
  const [loading, setLoading] = useState(false);
  const [hostsError, setHostsError] = useState('');
  const [openingBrowser, setOpeningBrowser] = useState(false);
  const [ports, setPorts] = useState<Record<number, Port>>({});
  const [metrics, setMetrics] = useState<Record<number, Metrics>>({});
  const [fileVisited, setFileVisited] = useState<string[]>([]);
  const [transfers, setTransfers] = useState<TerminalTransfer[]>([]);
  const [commands, setCommands] = useState<QuickCommand[]>([]);
  const [rules, setRules] = useState<AutoRespondRule[]>([]);
  const [macros, setMacros] = useState<TerminalMacro[]>([]);
  const [macroStates, setMacroStates] = useState<Record<number, TerminalMacroState>>({});
  const [libraryError, setLibraryError] = useState('');
  const [libraryView, setLibraryView] = useState<TerminalLibraryView>('commands');
  const [libraryBusy, setLibraryBusy] = useState(false);
  const [responsesEnabled, setResponsesEnabled] = useState(false);
  const [secretPrompt, setSecretPrompt] = useState<{ tabId: number; id: string }>();
  const [confirmDialog, setConfirmDialog] = useState<ConfirmDialogState>();
  const [pinnedBar, setPinnedBar] = useState(() => preference('pinnedBar') !== 'false');
  const [palette, setPalette] = useState(false);
  const [pendingCommand, setPendingCommand] = useState<{ item: QuickCommand; execute: boolean; ids: number[]; source: number }>();
  const [pinMenu, setPinMenu] = useState<{ item: QuickCommand; x: number; y: number }>();
  const [broadcast, setBroadcast] = useState<number[]>([]);
  const [broadcastPaused, setBroadcastPaused] = useState(false);
  const [broadcastDraft, setBroadcastDraft] = useState<number[]>();
  const [autoNotice, setAutoNotice] = useState<{ id: number; text: string }>();
  const [composerText, setComposerText] = useState('');
  const [composerHistory, setComposerHistory] = useState<string[]>([]);
  const [composerHistoryIndex, setComposerHistoryIndex] = useState(-1);
  const [projectRevision, setProjectRevision] = useState(0);
  const [localCapability, setLocalCapability] = useState<LocalTerminalCapability>();
  const [localLabels, setLocalLabels] = useState<Record<number, string>>({});

  const tabList = useRef<HTMLDivElement>(null);
  const focusWhenConnected = useRef<number>();
  const reportRef = useRef<(id: number, detail: PanelReport) => void>();
  const libraryLock = useRef(false);
  const notifiedTransferFinals = useRef<Set<string>>(new Set());
  const wasConnectedRef = useRef<Set<number>>(new Set());
  const manualDisconnectRef = useRef<Set<number>>(new Set());
  const reconnectTimersRef = useRef<Record<number, number>>({});
  const reconnectAttemptsRef = useRef<Record<number, number>>({});

  const { tabs, panes, activeTabId } = state;
  const activeTab = tabs.find(tab => tab.id === activeTabId);
  const activePaneId = activeTab?.activePaneId;
  const panesById = new Map(panes.map(pane => [pane.id, pane]));
  const active = activePaneId === undefined ? undefined : panesById.get(activePaneId);
  const tabEntries = tabs.map(tab => ({ ...tab, pane: panesById.get(tab.activePaneId)! }));
  const menuTab = tabEntries.find(tab => tab.id === tabMenu?.id);
  const disconnectedTabs = tabs.filter(tab => paneIds(tab.layout).every(id =>
    ['disconnected', 'failed', 'expired'].includes(panesById.get(id)!.phase)));
  const isLocalActive = isLocalSession(active);
  const canSplit = !!active && (isLocalActive || active.host.id > 0 || !!ports[active.id]?.token);
  const activeSSHHost = active && !isLocalActive ? active.host : undefined;
  const connected = panes.filter(pane => pane.phase === 'connected');
  const sshConnected = connected.filter(tab => !isLocalSession(tab));
  const sshConnectedIds = sshConnected.map(tab => tab.id);
  const broadcastSelection = sshConnectedIds.filter(id => broadcastDraft?.includes(id));
  const allBroadcastSelected = broadcastSelection.length > 0 && broadcastSelection.length === sshConnectedIds.length;
  const liveBroadcast = broadcast.filter(id => sshConnectedIds.includes(id));
  const broadcasting = !broadcastPaused && liveBroadcast.length >= 2;
  const activeTargets = active && isLocalActive
    ? (active.phase === 'connected' ? [active.id] : [])
    : resolveCommandTargets(active?.id, sshConnectedIds, liveBroadcast, broadcasting);
  const composerBroadcasting = !isLocalActive && activeTargets.length >= 2;
  const displayedAppearance = appearancePreview ?? appearance;
  const colors = terminalAppearanceColors(displayedAppearance);
  const currentMetrics = active ? metrics[active.id] : undefined;
  const enabledFilesToken = drawer === 'files' && active?.phase === 'connected' && !isLocalActive ? ports[active.id]?.token : undefined;
  const groupIds = (tab: TerminalPane) => isLocalSession(tab) ? [] : (hosts.find(host => host.id === tab.host.id)?.groups ?? []);
  const activeGroupIds = active ? groupIds(active) : [];
  const scopedCommands = commands.filter(item => matchesScope(item, activeSSHHost?.id, activeGroupIds))
    .sort((a, b) => Number(b.scope_type !== 'global') - Number(a.scope_type !== 'global'));
  const scopedMacros = isLocalActive ? [] : macros.filter(item => item.enabled && matchesScope(item, activeSSHHost?.id, activeGroupIds));
  const registeredMacroShortcuts = Array.from(new Set(
    macros.filter(item => item.enabled).map(item => normalizeMacroShortcut(item.shortcut)).filter(Boolean)
  ));
  const pinned = scopedCommands.filter(item => item.pinned).sort((a, b) => a.pin_order - b.pin_order);
  const shownPaneIds = !visible || !activeTab ? [] : activeTab.maximizedPaneId === undefined
    ? paneIds(activeTab.layout) : [activeTab.maximizedPaneId];
  const activeTransferCount = transfers.filter(item => isTransferActive(item.phase)).length;
  const broadcastHosts = liveBroadcast
    .map(id => panes.find(pane => pane.id === id && !isLocalSession(pane))?.host)
    .filter((host): host is TerminalHost => !!host);

  const labelForTab = (tab: TerminalPane) => isLocalSession(tab)
    ? localTabTitle(localLabels[tab.id], t('terminal.local.tabTitle'))
    : tabName(tab);

  const endpointForTab = (tab: TerminalPane) => isLocalSession(tab)
    ? (localCapability?.shell || localLabels[tab.id] || t('terminal.local.title'))
    : terminalEndpoint(tab.host);

  const register = useCallback((id: number, port?: Port) => {
    setPorts(previous => {
      if (port) return { ...previous, [id]: port };
      if (!previous[id]) return previous;
      const next = { ...previous };
      delete next[id];
      return next;
    });
  }, []);
  const report = useCallback((id: number, detail: PanelReport) => reportRef.current?.(id, detail), []);

  const upsertTransfers = useCallback((incoming: TerminalTransfer[]) => {
    if (!incoming.length) return;
    setTransfers(previous => {
      const map = new Map(previous.map(item => [item.id, item]));
      for (const item of incoming) map.set(item.id, item);
      return Array.from(map.values()).sort((a, b) => b.started_at.localeCompare(a.started_at));
    });
  }, []);

  // 订阅后端 SFTP 异步传输进度事件，即使 SFTP 抽屉关闭也能实时感知状态与弹出通知。
  useEffect(() => {
    let alive = true;
    void api.terminal.listTransfers('').then(items => {
      if (alive && items.length) upsertTransfers(items);
    }).catch(() => {});

    let off: (() => void) | undefined;
    try {
      if (typeof window !== 'undefined' && typeof EventsOn === 'function') {
        off = EventsOn('terminal:transfer', (snapshot: TerminalTransfer) => {
          if (!alive || !snapshot?.id) return;
          upsertTransfers([snapshot]);
          if (!isTransferActive(snapshot.phase) && !notifiedTransferFinals.current.has(snapshot.id)) {
            notifiedTransferFinals.current.add(snapshot.id);
            if (snapshot.phase === 'completed') {
              toast.success(t(snapshot.direction === 'download' ? 'terminal.files.downloadCompleted' : 'terminal.files.uploadCompleted',
                { name: snapshot.name }));
            } else if (snapshot.phase === 'failed') {
              toast.error(t('terminal.files.transferFailed', { name: snapshot.name, error: snapshot.error || '' }));
            } else if (snapshot.phase === 'cancelled') {
              toast.info(t('terminal.files.transferCancelled', { name: snapshot.name }));
            }
          }
        });
      }
    } catch { /* Non-Wails browser preview */ }
    return () => {
      alive = false;
      off?.();
    };
  }, [t, toast, upsertTransfers]);

  useEffect(() => {
    if (!visible) return;
    let current = true;
    setLoading(true);
    setHostsError('');
    Promise.all([api.inventory.listHosts(), api.inventory.listGroups()]).then(([items, inventoryGroups]) => {
      if (!current) return;
      setHosts((items ?? []).map(({ id, name, ip, port, user, ssh_user, groups }) => ({ id, name, ip, port, user: ssh_user || user, groups })));
      setGroups(inventoryGroups ?? []);
    }).catch(error => { if (current) setHostsError(String(error)); }).finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [visible, hostRevision]);

  useEffect(() => {
    if (!visible) return;
    let current = true;
    void api.terminal.localCapability().then(cap => {
      if (current) setLocalCapability(cap);
    }).catch(() => {});
    if (!libraryLock.current) Promise.all([api.terminal.listCommands(), api.terminal.listResponses(), api.terminal.listMacros()]).then(([items, rules, macroItems]) => {
      if (!current || libraryLock.current) return;
      setCommands(items);
      setRules(rules);
      setMacros(macroItems);
    }).catch(error => { if (current) setLibraryError(String(error)); });
    return () => { current = false; };
  }, [visible]);

  useEffect(() => {
    if (enabledFilesToken) setFileVisited(items => items.includes(enabledFilesToken) ? items : [...items, enabledFilesToken]);
  }, [enabledFilesToken]);

  useEffect(() => {
    if (!visible || activeTabId === undefined) return;
    const list = tabList.current;
    const tab = document.getElementById(`terminal-tab-${activeTabId}`)?.parentElement;
    if (!list || !tab) return;
    const bounds = list.getBoundingClientRect();
    const item = tab.getBoundingClientRect();
    if (item.right > bounds.right) list.scrollLeft += item.right - bounds.right;
    if (item.left < bounds.left) list.scrollLeft -= bounds.left - item.left;
  }, [activeTabId, visible]);

  useEffect(() => {
    if (!visible || !active) return;
    if (active.phase === 'connecting') focusWhenConnected.current = active.id;
    if (active.phase !== 'connected' || focusWhenConnected.current !== active.id) return;
    focusWhenConnected.current = undefined;
    if (palette || pendingCommand || broadcastDraft || secretPrompt || confirmDialog || drawer === 'appearance' || drawer === 'proxy') return;
    window.requestAnimationFrame(() => ports[active.id]?.send({ kind: 'focus' }));
  }, [visible, activePaneId, active?.phase]);

  useEffect(() => {
    for (const tab of panes) {
      ports[tab.id]?.send({ kind: 'responses', enabled: !isLocalSession(tab) && responsesEnabled });
    }
  }, [responsesEnabled, rules, ports, panes.map(tab => `${tab.id}:${tab.kind}:${tab.phase}`).join(',')]);

  useEffect(() => {
    if (!broadcast.length || liveBroadcast.length === broadcast.length) return;
    setBroadcast(liveBroadcast.length < 2 ? [] : liveBroadcast);
  }, [liveBroadcast.length, broadcast.length]);

  useEffect(() => setResizingSplit(false), [activeTabId, activeTab?.maximizedPaneId, visible]);

  useEffect(() => {
    if (!autoNotice) return;
    const timer = window.setTimeout(() => setAutoNotice(undefined), 3600);
    return () => window.clearTimeout(timer);
  }, [autoNotice]);

  useEffect(() => {
    if (!visible || (!pinMenu && !tabMenu)) return;
    const close = () => { setPinMenu(undefined); setTabMenu(undefined); };
    const escape = (event: globalThis.KeyboardEvent) => { if (event.key === 'Escape') close(); };
    window.addEventListener('click', close);
    window.addEventListener('keydown', escape);
    return () => { window.removeEventListener('click', close); window.removeEventListener('keydown', escape); };
  }, [visible, pinMenu, tabMenu]);

  useEffect(() => {
    if (!visible) return;
    function shortcut(event: globalThis.KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === 'b') {
        event.preventDefault();
        setHostsCollapsed(value => !value);
        return;
      }
      if ((event.metaKey || event.ctrlKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        setPalette(true);
        return;
      }
      const target = event.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT')) return;
      const combo = shortcutFromKeyboardEvent(event);
      if (combo && active && !isLocalActive && active.phase === 'connected') {
        const matched = scopedMacros.find(item => normalizeMacroShortcut(item.shortcut) === combo);
        if (matched) {
          event.preventDefault();
          ports[active.id]?.send({ kind: 'macro-run', id: matched.id });
        }
      }
    }
    window.addEventListener('keydown', shortcut);
    return () => window.removeEventListener('keydown', shortcut);
  }, [visible, active, isLocalActive, scopedMacros, ports]);

  // 跟踪连接状态变化，支持断线指数退避自动重连（手动断开与过期会话绝不触发）
  useEffect(() => {
    const aliveIds = new Set(panes.map(pane => pane.id));
    for (const rawId of Object.keys(reconnectTimersRef.current)) {
      const id = Number(rawId);
      if (!aliveIds.has(id)) {
        window.clearTimeout(reconnectTimersRef.current[id]);
        delete reconnectTimersRef.current[id];
        delete reconnectAttemptsRef.current[id];
        wasConnectedRef.current.delete(id);
        manualDisconnectRef.current.delete(id);
      }
    }
    for (const tab of panes) {
      if (isLocalSession(tab)) continue;
      if (tab.phase === 'connected') {
        wasConnectedRef.current.add(tab.id);
        manualDisconnectRef.current.delete(tab.id);
        if (reconnectTimersRef.current[tab.id]) {
          window.clearTimeout(reconnectTimersRef.current[tab.id]);
          delete reconnectTimersRef.current[tab.id];
        }
        delete reconnectAttemptsRef.current[tab.id];
        setReconnecting(prev => {
          if (!prev[tab.id]) return prev;
          const next = { ...prev };
          delete next[tab.id];
          return next;
        });
      } else if (
        (tab.phase === 'disconnected' || tab.phase === 'failed') &&
        preferences.autoReconnect &&
        wasConnectedRef.current.has(tab.id) &&
        !manualDisconnectRef.current.has(tab.id) &&
        !reconnectTimersRef.current[tab.id]
      ) {
        const nextAttempt = (reconnectAttemptsRef.current[tab.id] ?? 0) + 1;
        if (nextAttempt <= preferences.autoReconnectMaxAttempts) {
          reconnectAttemptsRef.current[tab.id] = nextAttempt;
          const delay = Math.min(15000, 1500 * Math.pow(2, nextAttempt - 1));
          setReconnecting(prev => ({ ...prev, [tab.id]: { attempt: nextAttempt, max: preferences.autoReconnectMaxAttempts } }));
          reconnectTimersRef.current[tab.id] = window.setTimeout(() => {
            delete reconnectTimersRef.current[tab.id];
            ports[tab.id]?.retry();
          }, delay);
        } else {
          setReconnecting(prev => {
            if (!prev[tab.id]) return prev;
            const next = { ...prev };
            delete next[tab.id];
            return next;
          });
        }
      }
    }
  }, [panes, preferences.autoReconnect, preferences.autoReconnectMaxAttempts, ports]);

  useEffect(() => () => {
    for (const timer of Object.values(reconnectTimersRef.current)) window.clearTimeout(timer);
    reconnectTimersRef.current = {};
  }, []);

  reportRef.current = (id, detail) => {
    switch (detail.kind) {
      case 'input':
      case 'paste': {
        const sourceTab = panesById.get(id);
        if (visible && broadcasting && !isLocalSession(sourceTab) && liveBroadcast.includes(id) && shownPaneIds.includes(id)) {
          for (const target of liveBroadcast) if (target !== id) ports[target]?.send(detail);
        }
        break;
      }
      case 'focus':
        if (id !== activePaneId && shownPaneIds.includes(id)) onSelectPane(id);
        break;
      case 'shortcut':
        if (shownPaneIds.includes(id)) {
          if (detail.key === 'b') setHostsCollapsed(value => !value);
          else setPalette(true);
        }
        break;
      case 'copy':
        if (detail.text) {
          const write = typeof ClipboardSetText === 'function'
            ? ClipboardSetText(detail.text).catch(() => navigator.clipboard?.writeText(detail.text))
            : navigator.clipboard?.writeText(detail.text);
          void Promise.resolve(write).then(() => toast.info(t('terminal.copied'))).catch(() => {});
        }
        break;
      case 'request-paste': {
        const read = typeof ClipboardGetText === 'function'
          ? ClipboardGetText().catch(() => navigator.clipboard?.readText() ?? '')
          : (navigator.clipboard?.readText() ?? Promise.resolve(''));
        void Promise.resolve(read).then(text => {
          if (text) ports[id]?.send({ kind: 'paste', text });
        }).catch(() => {});
        break;
      }
      case 'log-export': {
        const targetTab = panesById.get(id);
        const hostName = targetTab ? labelForTab(targetTab) : 'terminal';
        void api.terminal.exportLog(hostName, detail.text).then(saved => {
          if (saved) toast.success(t('terminal.log.exported', { path: saved }));
        }).catch(error => toast.error(String(error)));
        break;
      }
      case 'session-label':
        if (detail.text) {
          setLocalLabels(prev => prev[id] === detail.text ? prev : { ...prev, [id]: detail.text });
        }
        break;
      case 'macro-shortcut': {
        const targetTab = panesById.get(id);
        if (!targetTab || isLocalSession(targetTab) || targetTab.phase !== 'connected') break;
        const tGroups = groupIds(targetTab);
        const matched = macros.find(item => item.enabled && matchesScope(item, targetTab.host.id, tGroups)
          && normalizeMacroShortcut(item.shortcut) === detail.text);
        if (matched) {
          ports[id]?.send({ kind: 'macro-run', id: matched.id });
        }
        break;
      }
      case 'macro-state': {
        setMacroStates(prev => ({
          ...prev,
          [id]: { name: detail.name, phase: detail.phase, step: detail.step, total: detail.total, error: detail.error },
        }));
        if (detail.phase === 'done') {
          toast.success(t('terminal.macros.done', { name: detail.name }));
        } else if (detail.phase === 'timeout') {
          toast.warning(t('terminal.macros.timeout', { name: detail.name, step: detail.step }));
        } else if (detail.phase === 'error') {
          toast.error(t('terminal.macros.failed', { name: detail.name || 'Macro', error: detail.error || '' }));
        }
        break;
      }
      case 'cwd':
        if (detail.text) {
          setTabCwds(prev => ({ ...prev, [id]: { path: detail.text, revision: (prev[id]?.revision ?? 0) + 1 } }));
        }
        break;
      case 'open-url': {
        const safe = validateExternalURL(detail.text);
        if (safe) BrowserOpenURL(safe);
        break;
      }
      case 'zmodem': {
        if (detail.state === 'downloading') {
          toast.info(t('terminal.zmodem.downloading'));
        } else if (detail.state === 'uploading') {
          toast.info(t('terminal.zmodem.uploading', { name: detail.name || '' }));
        } else if (detail.state === 'completed') {
          toast.success(t('terminal.zmodem.completed', { name: detail.name || '' }));
        } else if (detail.state === 'cancelled') {
          toast.info(t('terminal.zmodem.cancelled'));
        } else if (detail.state === 'error') {
          toast.error(t('terminal.zmodem.failed', { error: detail.error || '' }));
        }
        break;
      }
      case 'error':
        toast.error(detail.text);
        break;
      case 'response-secret':
        if (responsesEnabled && visible && id === activePaneId && !secretPrompt) setSecretPrompt({ id: detail.text, tabId: id });
        break;
      case 'response':
        setAutoNotice({ id, text: detail.text });
        toast.info(t('terminal.lib.triggered', { name: detail.text }));
        setMetrics(previous => ({ ...previous, [id]: { ...previous[id], hits: (previous[id]?.hits ?? 0) + 1 } }));
        break;
      default: {
        const update: Metrics = detail.kind === 'rtt' ? { rtt: detail.ms } : detail.kind === 'geometry'
          ? { cols: detail.cols, rows: detail.rows } : detail.kind === 'status' ? { status: detail.text }
          : detail.kind === 'action' ? { action: detail.state } : {};
        setMetrics(previous => ({ ...previous, [id]: detail.kind === 'reset' ? {} : { ...previous[id], ...update } }));
      }
    }
  };

  function toggleDrawer(next?: Drawer) {
    const value = next === drawer ? undefined : next;
    setAppearancePreview(undefined);
    setDrawer(value);
    savePreference('drawer', value ?? '');
  }

  function updateWidth(value: number, save = false) {
    const next = Math.round(Math.min(340, Math.max(drawer === 'proxy' ? 290 : 260, value)));
    setDrawerWidth(next);
    if (save) savePreference('drawerWidth', String(next));
  }

  function applyAppearance(value: TerminalAppearance) {
    const next = normalizeTerminalAppearance(value);
    setAppearance(next);
    try { localStorage.setItem(terminalAppearanceKey, JSON.stringify(next)); } catch { /* Keep the session preference. */ }
  }

  function stepFontSize(delta: number) {
    const base = appearancePreview ?? appearance;
    const nextFontSize = normalizeTerminalAppearance({ ...base, fontSize: base.fontSize + delta }).fontSize;
    if (appearancePreview) setAppearancePreview({ ...appearancePreview, fontSize: nextFontSize });
    applyAppearance({ ...appearance, fontSize: nextFontSize });
  }

  function updatePreferences(next: TerminalPreferences) {
    const saved = saveTerminalPreferences(next);
    setPreferences(saved);
    if (saved.keepAliveSeconds !== preferences.keepAliveSeconds) {
      for (const tab of sshConnected) {
        ports[tab.id]?.send({ kind: 'keepalive', seconds: saved.keepAliveSeconds });
      }
    }
  }

  function stopAutoReconnect(id: number) {
    manualDisconnectRef.current.add(id);
    if (reconnectTimersRef.current[id]) {
      window.clearTimeout(reconnectTimersRef.current[id]);
      delete reconnectTimersRef.current[id];
    }
    delete reconnectAttemptsRef.current[id];
    setReconnecting(prev => {
      if (!prev[id]) return prev;
      const next = { ...prev };
      delete next[id];
      return next;
    });
  }

  async function toggleSessionLog() {
    if (!active || active.phase !== 'connected') return;
    const token = ports[active.id]?.token;
    if (!token) return;
    try {
      if (logPaths[active.id]) {
        const stopped = await api.terminal.stopSessionLog(token);
        setLogPaths(prev => {
          const next = { ...prev };
          delete next[active.id];
          return next;
        });
        toast.success(t('terminal.log.recordingStopped', { path: stopped || logPaths[active.id] }));
      } else {
        const savedPath = await api.terminal.startSessionLog(token, labelForTab(active), preferences.logTimestamps);
        setLogPaths(prev => ({ ...prev, [active.id]: savedPath }));
        toast.info(t('terminal.log.recordingStarted', { path: savedPath }));
      }
    } catch (error) {
      toast.error(String(error));
    }
  }

  function closeTab(id: number) {
    const tab = tabs.find(item => item.id === id);
    if (tab) closePanes(paneIds(tab.layout));
  }

  function closeTabs(ids: number[]) {
    const closing = new Set(ids);
    closePanes(tabs.filter(tab => closing.has(tab.id)).flatMap(tab => paneIds(tab.layout)));
  }

  function closePanes(ids: number[]) {
    if (!ids.length) return;
    for (const id of ids) stopAutoReconnect(id);
    const tokens = new Set(ids.map(id => ports[id]?.token).filter(Boolean));
    setFileVisited(previous => previous.filter(value => !tokens.has(value)));
    setMetrics(previous => {
      const next = { ...previous };
      for (const id of ids) delete next[id];
      return next;
    });
    setTabCwds(previous => {
      const next = { ...previous };
      for (const id of ids) delete next[id];
      return next;
    });
    setLogPaths(previous => {
      const next = { ...previous };
      for (const id of ids) delete next[id];
      return next;
    });
    setLocalLabels(previous => {
      const next = { ...previous };
      for (const id of ids) delete next[id];
      return next;
    });
    onClosePanes(ids);
  }

  function cloneTab(tab: TerminalPane) {
    if (isLocalSession(tab)) {
      if (localCapability && !localCapability.supported) {
        toast.error(localCapability.reason || t('terminal.local.unsupported'));
        return;
      }
      onOpenLocal?.();
      return;
    }
    if (tab.host.id > 0) {
      onOpen(tab.host);
    } else {
      setQuickConnectQuery(`${tab.host.user ? `${tab.host.user}@` : ''}${tab.host.ip}${tab.host.port ? `:${tab.host.port}` : ''}`);
    }
  }

  function setHostTabColor(tab: TerminalPane, color?: string) {
    setTabColors(writeTabColor(tabColorKey(tab.host, tab.kind), color));
    setTabMenu(undefined);
  }

  function splitPane(direction: SplitDirection) {
    if (!active) return;
    const quickConnectSource = !isLocalActive && active.host.id <= 0 ? ports[active.id]?.token : undefined;
    if (!isLocalActive && active.host.id <= 0 && !quickConnectSource) return;
    onSplit(active, direction, quickConnectSource);
  }

  function activatePane(id: number) {
    onSelectPane(id);
    window.requestAnimationFrame(() => ports[id]?.send({ kind: 'focus' }));
  }

  function maximizePane(id: number) {
    onToggleMaximized(id);
    window.requestAnimationFrame(() => ports[id]?.send({ kind: 'focus' }));
  }

  function toggleConnection() {
    if (!active || active.phase === 'connecting') return;
    if (active.phase === 'connected') {
      stopAutoReconnect(active.id);
      ports[active.id]?.send({ kind: 'disconnect' });
    } else {
      if (isLocalActive) return;
      manualDisconnectRef.current.delete(active.id);
      if (reconnectTimersRef.current[active.id]) {
        window.clearTimeout(reconnectTimersRef.current[active.id]);
        delete reconnectTimersRef.current[active.id];
      }
      delete reconnectAttemptsRef.current[active.id];
      setReconnecting(prev => {
        if (!prev[active.id]) return prev;
        const next = { ...prev };
        delete next[active.id];
        return next;
      });
      ports[active.id]?.retry();
    }
  }

  async function openBrowser(host: TerminalHost) {
    setOpeningBrowser(true);
    let url = '';
    try {
      url = await api.inventory.startTerminal(host.id, language);
      BrowserOpenURL(withTerminalAppearance(url, appearance));
    } catch (error) {
      if (url) revoke(url);
      toast.error(t('terminal.startFailed', { error: String(error) }));
    } finally { setOpeningBrowser(false); }
  }

  function selectTab(id: number, focus = true) {
    onSelectTab(id);
    const paneId = tabs.find(tab => tab.id === id)?.activePaneId;
    if (focus && paneId !== undefined) window.requestAnimationFrame(() => ports[paneId]?.send({ kind: 'focus' }));
  }

  function moveTab(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const target = event.key === 'ArrowLeft' ? (index + tabs.length - 1) % tabs.length
      : event.key === 'ArrowRight' ? (index + 1) % tabs.length
      : event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : -1;
    if (target < 0) return;
    event.preventDefault();
    selectTab(tabs[target].id, false);
    document.getElementById(`terminal-tab-${tabs[target].id}`)?.focus();
  }

  async function modifyLibrary(work: () => Promise<void>) {
    if (libraryLock.current) return false;
    libraryLock.current = true;
    setLibraryBusy(true);
    setLibraryError('');
    try { await work(); return true; }
    catch (error) { setLibraryError(String(error)); toast.error(String(error)); return false; }
    finally { libraryLock.current = false; setLibraryBusy(false); }
  }

  function saveCommands(items: QuickCommand[]) {
    return modifyLibrary(async () => { await api.terminal.saveCommands(items); setCommands(items); });
  }

  function saveCommand(item: QuickCommand) {
    const saved = commands.find(command => item.id === command.id);
    const value = { ...item, updated_at: new Date().toISOString() };
    return saveCommands(saved ? commands.map(command => command.id === item.id ? value : command) : [...commands, value]);
  }

  function saveRules(items: AutoRespondRule[]) {
    return modifyLibrary(async () => { await api.terminal.saveResponses(items); setRules(items); });
  }

  function saveMacros(items: TerminalMacro[]) {
    return modifyLibrary(async () => { await api.terminal.saveMacros(items); setMacros(items); });
  }

  function requestRemoveMacro(id: string) {
    setConfirmDialog({
      title: t('terminal.lib.removeConfirmTitle'),
      message: t('terminal.lib.removeConfirm'),
      confirmLabel: t('inventory.delete'),
      danger: true,
      onConfirm: () => { void saveMacros(macros.filter(item => item.id !== id)); },
    });
  }

  function changePin(item: QuickCommand) {
    const pinOrder = commands.reduce((maximum, command) => Math.max(maximum, command.pin_order), -1) + 1;
    void saveCommands(commands.map(command => command.id === item.id ? { ...command, pinned: !item.pinned,
      pin_order: item.pinned ? item.pin_order : pinOrder } : command));
    setPinMenu(undefined);
  }

  function focusTerminal() {
    if (active) window.requestAnimationFrame(() => ports[active.id]?.send({ kind: 'focus' }));
  }

  function sendCommand(item: QuickCommand, rendered: ReturnType<typeof renderCommand>, execute: boolean, ids: number[], source: number) {
    const sourceTab = panesById.get(source);
    const connectedIDs = connected.map(tab => tab.id);
    if (!sourceTab || source !== activePaneId || !connectedIDs.includes(source)) {
      setPendingCommand(undefined);
      toast.error(t('terminal.lib.sessionChanged'));
      return;
    }
    const currentTargets = isLocalSession(sourceTab)
      ? [source]
      : resolveCommandTargets(source, sshConnectedIds, liveBroadcast, broadcasting);
    if (ids.length !== currentTargets.length || ids.some(id => !currentTargets.includes(id))) {
      setPendingCommand(undefined);
      toast.error(t('terminal.lib.sessionChanged'));
      return;
    }
    for (const id of ids) ports[id]?.send({ kind: 'quick', ...rendered, execute });
    setPendingCommand(undefined);
    focusTerminal();
    if (!libraryLock.current) void saveCommands(commands.map(command => command.id === item.id
      ? { ...command, use_count: command.use_count + 1 } : command));
  }

  const queueCommand: RunCommand = (item, explicit) => {
    setPalette(false);
    setPinMenu(undefined);
    if (!active || active.phase !== 'connected') return;
    const ids = isLocalActive ? [active.id] : resolveCommandTargets(active.id, sshConnectedIds, liveBroadcast, broadcasting);
    if (!ids.length) return;
    if (connected.some(tab => ids.includes(tab.id) && !matchesScope(item, isLocalSession(tab) ? undefined : tab.host.id, groupIds(tab)))) {
      toast.error(t('terminal.lib.scopeMismatch'));
      return;
    }
    const execute = explicit ?? (item.risk_level !== 'danger' && item.exec_mode === 'execute');
    if (commandParameters(item.command).length || execute && item.risk_level !== 'normal') {
      setPendingCommand({ item, execute, ids, source: active.id });
    } else {
      sendCommand(item, renderCommand(item.command, {}), execute, ids, active.id);
    }
  };

  function submitComposer(event?: FormEvent) {
    event?.preventDefault();
    const text = composerText.trim();
    if (!text || !active || active.phase !== 'connected') return;
    const ids = isLocalActive ? [active.id] : resolveCommandTargets(active.id, sshConnectedIds, liveBroadcast, broadcasting);
    if (!ids.length) return;
    for (const id of ids) ports[id]?.send({ kind: 'quick', text, left: 0, execute: true });
    setComposerText('');
    setComposerHistoryIndex(-1);
    setComposerHistory(prev => {
      const next = prev[0] === text ? prev : [text, ...prev];
      return next.slice(0, 50);
    });
  }

  function handleComposerKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      focusTerminal();
      return;
    }
    if (event.key === 'ArrowUp' && composerHistory.length) {
      event.preventDefault();
      const nextIndex = Math.min(composerHistoryIndex + 1, composerHistory.length - 1);
      setComposerHistoryIndex(nextIndex);
      setComposerText(composerHistory[nextIndex]);
    } else if (event.key === 'ArrowDown' && composerHistoryIndex >= 0) {
      event.preventDefault();
      const nextIndex = composerHistoryIndex - 1;
      setComposerHistoryIndex(nextIndex);
      setComposerText(nextIndex < 0 ? '' : composerHistory[nextIndex]);
    }
  }

  function toggleResponse() {
    if (responsesEnabled) {
      setSecretPrompt(undefined);
      setResponsesEnabled(false);
      return;
    }
    setConfirmDialog({
      title: t('terminal.lib.armResponsesTitle'),
      message: t('terminal.lib.armResponses'),
      confirmLabel: t('terminal.lib.armResponsesConfirm'),
      onConfirm: () => {
        setSecretPrompt(undefined);
        setResponsesEnabled(true);
      },
    });
  }

  function requestRemoveCommand(id: string) {
    setConfirmDialog({
      title: t('terminal.lib.removeConfirmTitle'),
      message: t('terminal.lib.removeConfirm'),
      confirmLabel: t('inventory.delete'),
      danger: true,
      onConfirm: () => { void saveCommands(commands.filter(item => item.id !== id)); },
    });
  }

  function requestRemoveRule(id: string) {
    setConfirmDialog({
      title: t('terminal.lib.removeConfirmTitle'),
      message: t('terminal.lib.removeConfirm'),
      confirmLabel: t('inventory.delete'),
      danger: true,
      onConfirm: () => { void saveRules(rules.filter(rule => rule.id !== id)); },
    });
  }

  function startBroadcast() {
    if (isLocalActive) return;
    setBroadcastDraft(liveBroadcast.length ? liveBroadcast : active && sshConnectedIds.includes(active.id) ? [active.id] : []);
  }

  function toggleBar() {
    setPinnedBar(!pinnedBar);
    savePreference('pinnedBar', String(!pinnedBar));
  }

  function handleCancelTransfer(id: string) {
    void api.terminal.cancelTransfer(id).catch(error => toast.error(String(error)));
  }

  function handleDismissTransfer(id: string) {
    void api.terminal.dismissTransfer(id).then(() => {
      setTransfers(prev => prev.filter(item => item.id !== id));
    }).catch(error => toast.error(String(error)));
  }

  function handleClearFinishedTransfers(token: string) {
    const finished = transfers.filter(item => item.token === token && !isTransferActive(item.phase));
    for (const item of finished) {
      void api.terminal.dismissTransfer(item.id).catch(() => {});
    }
    setTransfers(prev => prev.filter(item => item.token !== token || isTransferActive(item.phase)));
  }

  return <main className="terminal-workspace" aria-hidden={!visible} data-hosts-collapsed={hostsCollapsed}
    style={{ '--requested-drawer': `${drawer === 'proxy' ? Math.max(290, drawerWidth) : drawerWidth}px` } as CSSProperties}>
    <TerminalInventory hosts={hosts} groups={groups} activeHost={activeSSHHost} hidden={hostsCollapsed} loading={loading}
      error={hostsError} onOpen={onOpen} onProfile={setProfileHost} onEdit={host => onEditHost(host.id)} onProxy={host => onEditHost(host.id, 'proxy')}
      onAddGroup={onAddGroup} onAddHost={onAddHost} onInventory={onOpenInventory}
      onCollapse={() => setHostsCollapsed(true)} />
    <div className="terminal-session-area">
      <header className="terminal-tabbar">
        {hostsCollapsed && <IconButton icon="hosts" label={t('terminal.toggleHosts')} onClick={() => setHostsCollapsed(false)} />}
        <div ref={tabList} role="tablist" className="terminal-tabs" aria-label={t('terminal.sessions')}>
          {tabEntries.map(({ id, pane: tab }, index) => {
            const tabIsLocal = isLocalSession(tab);
            const tabLabel = labelForTab(tab);
            const tabColor = tabColors[tabColorKey(tab.host, tab.kind)];
            return <div
              className={`terminal-tab ${dragOverTabId === id ? 'is-drag-over' : ''}`}
              key={id}
              role="presentation"
              data-active={id === activeTabId}
              data-session-kind={tabIsLocal ? 'local' : 'ssh'}
              data-has-color={Boolean(tabColor)}
              style={tabColor ? { '--tab-accent': tabColor } as CSSProperties : undefined}
              draggable={Boolean(onReorder)}
              onDragStart={event => {
                setDraggingTabId(id);
                event.dataTransfer.effectAllowed = 'move';
                event.dataTransfer.setData('text/plain', String(id));
              }}
              onDragOver={event => {
                if (draggingTabId === undefined || draggingTabId === id) return;
                event.preventDefault();
                event.dataTransfer.dropEffect = 'move';
                setDragOverTabId(id);
              }}
              onDragLeave={() => {
                if (dragOverTabId === id) setDragOverTabId(undefined);
              }}
              onDrop={event => {
                event.preventDefault();
                const from = draggingTabId ?? Number(event.dataTransfer.getData('text/plain'));
                setDraggingTabId(undefined);
                setDragOverTabId(undefined);
                if (from && from !== id) onReorder?.(from, id);
              }}
              onDragEnd={() => {
                setDraggingTabId(undefined);
                setDragOverTabId(undefined);
              }}
              onContextMenu={event => {
                event.preventDefault();
                setTabMenu({
                  id,
                  x: Math.max(8, Math.min(event.clientX, window.innerWidth - 224)),
                  y: Math.max(8, Math.min(event.clientY, window.innerHeight - 230)),
                });
              }}
              onAuxClick={event => { if (event.button === 1) { event.preventDefault(); closeTab(id); } }}
            >
              <button type="button" role="tab" id={`terminal-tab-${id}`} aria-controls={`terminal-panel-${id}`}
                aria-selected={id === activeTabId} tabIndex={(activeTabId === undefined ? index === 0 : id === activeTabId) ? 0 : -1}
                onKeyDown={event => moveTab(event, index)} onClick={() => selectTab(id)}
                onDoubleClick={() => cloneTab(tab)}
                title={[endpointForTab(tab), !tabIsLocal ? groups.find(group => `group-${group.id}` === tab.host.branch)?.name : undefined,
                  t(tabIsLocal && tab.phase === 'disconnected' ? 'terminal.local.exited' : `terminal.${tab.phase}`)].filter(Boolean).join(' · ')}>
                <span className="terminal-tab-dot" data-phase={tab.phase} aria-hidden="true" />
                {tabIsLocal && <span className="terminal-tab-badge">{t('terminal.local.badge')}</span>}
                <span className="terminal-tab-name">{tabLabel}</span>
              </button>
              <IconButton icon="close" className="terminal-tab-close" label={t('terminal.close', { tab: tabLabel })}
                onClick={() => closeTab(id)} />
            </div>;
          })}
        </div>
        <IconButton icon="plus" label={t('terminal.startPage')} onClick={() => onSelectTab(undefined)} />
        <IconButton icon="bolt" label={t('terminal.quickConnect.title')} onClick={() => setQuickConnectQuery('')} />
        {onOpenLocal && <button
          type="button"
          className="terminal-local-launch"
          disabled={localCapability !== undefined && !localCapability.supported}
          title={localCapability && !localCapability.supported
            ? t('terminal.local.unsupportedReason', { reason: localCapability.reason || localCapability.platform })
            : t('terminal.local.openHint', { shell: localCapability?.shell || 'shell' })}
          onClick={onOpenLocal}
        >
          <Icon name="terminal" />
          <span>{t('terminal.local.open')}</span>
        </button>}
        <div className="terminal-tab-tools">
          <IconButton icon="copy" label={t('terminal.duplicate')} disabled={!active} onClick={() => active && cloneTab(active)} />
          <IconButton
            icon={active?.phase === 'connected' ? 'unlink' : 'link'}
            label={active && isLocalActive && active.phase !== 'connected'
              ? t('terminal.local.noReconnect')
              : t(active?.phase === 'connected' ? 'terminal.disconnect' : 'terminal.retry')}
            disabled={!active || active.phase === 'connecting' || (isLocalActive && active.phase !== 'connected')}
            onClick={toggleConnection}
          />
          <IconButton icon="split" label={t('terminal.split')} disabled={!canSplit} onClick={() => splitPane('horizontal')} />
          <IconButton icon="splitVertical" label={t('terminal.splitVertical')} disabled={!canSplit} onClick={() => splitPane('vertical')} />
          <IconButton
            icon="record"
            className={active && logPaths[active.id] ? 'is-recording' : ''}
            label={active && logPaths[active.id] ? t('terminal.log.stopRecording') : t('terminal.log.startRecording')}
            aria-pressed={Boolean(active && logPaths[active.id])}
            disabled={!active || active.phase !== 'connected'}
            onClick={() => void toggleSessionLog()}
          />
          <IconButton
            icon="exportFile"
            label={t('terminal.log.exportBuffer')}
            disabled={!active}
            onClick={() => active && ports[active.id]?.send({ kind: 'export-log', includeTimestamps: preferences.logTimestamps })}
          />
          <IconButton icon="external" label={t('terminal.browser')} disabled={!active || isLocalActive || active.host.id <= 0 || openingBrowser}
            onClick={() => active && !isLocalActive && active.host.id > 0 && void openBrowser(active.host)} />
        </div>
      </header>
      <div className="terminal-session-body">
        <div className="terminal-canvas" style={{ backgroundColor: colors.background, color: colors.foreground,
          '--terminal-chrome': colors.button, '--terminal-divider': colors.border } as CSSProperties}>
          {active && liveBroadcast.length >= 2 && <div className="terminal-broadcast-warning" role="status">
            <span>{t(broadcastPaused ? 'terminal.lib.broadcastPaused' : 'terminal.lib.broadcastActive', { count: liveBroadcast.length })}</span>
            <button type="button" onClick={() => setBroadcastPaused(!broadcastPaused)}>
              {t(broadcastPaused ? 'terminal.lib.resume' : 'terminal.lib.pause')}</button>
            <button type="button" onClick={() => { setBroadcast([]); setBroadcastPaused(false); }}>{t('terminal.lib.exit')}</button>
          </div>}
          <div className="terminal-panels" data-resizing={resizingSplit}>
            {tabs.slice().sort((first, second) => first.id - second.id).map(tab => {
              const shown = visible && tab.id === activeTabId;
              const layout = terminalLayout(tab);
              return <section key={tab.id} className="terminal-tab-panel" role="tabpanel" id={`terminal-panel-${tab.id}`}
                aria-labelledby={`terminal-tab-${tab.id}`} aria-hidden={!shown}>
                {/* Keep pane elements in place so changing the layout never reloads their iframes. */}
                {Array.from(layout.panes, ([id, bounds]) => {
                  const pane = panesById.get(id)!;
                  return <TerminalPanel key={id} tab={pane} label={labelForTab(pane)} bounds={bounds}
                    shown={shown && (tab.maximizedPaneId === undefined || tab.maximizedPaneId === id)}
                    focused={tab.activePaneId === id} split={!('paneId' in tab.layout)} maximized={tab.maximizedPaneId === id}
                    status={metrics[id]?.status} appearance={displayedAppearance} preferences={preferences}
                    macroShortcuts={registeredMacroShortcuts} onActivate={activatePane} onMaximize={maximizePane}
                    onClose={id => closePanes([id])} onPhaseChange={onPhaseChange} register={register} report={report} />;
                })}
                {shown && layout.dividers.map(({ id, direction, ratio, bounds }) => {
                  const vertical = direction === 'vertical';
                  return <div key={id} className="terminal-split-region" style={boundsStyle(bounds)}>
                    <div className="terminal-split-resizer" data-direction={direction}
                      style={vertical ? { top: `${ratio * 100}%` } : { left: `${ratio * 100}%` }}
                      role="separator" tabIndex={0}
                      title={t('terminal.splitResize')} aria-label={t('terminal.splitResize')}
                      aria-orientation={vertical ? 'horizontal' : 'vertical'}
                      aria-valuemin={20} aria-valuemax={80} aria-valuenow={Math.round(ratio * 100)}
                      onDoubleClick={() => onResizeSplit(id, 0.5, false)}
                      onKeyDown={event => {
                        const delta = event.key === (vertical ? 'ArrowDown' : 'ArrowRight') ? 0.05
                          : event.key === (vertical ? 'ArrowUp' : 'ArrowLeft') ? -0.05 : 0;
                        if (!delta) return;
                        event.preventDefault();
                        onResizeSplit(id, delta, true);
                      }}
                      onPointerDown={event => {
                        if (event.button !== 0) return;
                        event.currentTarget.setPointerCapture(event.pointerId);
                        setResizingSplit(true);
                      }}
                      onPointerMove={event => {
                        if (!event.currentTarget.hasPointerCapture(event.pointerId)) return;
                        const box = event.currentTarget.parentElement!.getBoundingClientRect();
                        const ratio = vertical ? (event.clientY - box.top) / Math.max(1, box.height)
                          : (event.clientX - box.left) / Math.max(1, box.width);
                        onResizeSplit(id, ratio, false);
                      }}
                      onPointerUp={() => setResizingSplit(false)}
                      onPointerCancel={() => setResizingSplit(false)}
                      onLostPointerCapture={() => setResizingSplit(false)} />
                  </div>;
                })}
              </section>;
            })}
            {!activeTab && <div className="terminal-workspace-empty">
              <span>{t('terminal.empty')}</span>
              {onOpenLocal && <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={localCapability !== undefined && !localCapability.supported}
                title={localCapability && !localCapability.supported
                  ? (localCapability.reason || t('terminal.local.unsupported'))
                  : t('terminal.local.openHint', { shell: localCapability?.shell || 'shell' })}
                onClick={onOpenLocal}
              >
                <Icon name="terminal" /> {t('terminal.local.open')}
              </button>}
              {localCapability && !localCapability.supported && <small className="terminal-workspace-error">
                {t('terminal.local.unsupportedReason', { reason: localCapability.reason || localCapability.platform })}
              </small>}
            </div>}
          </div>
          {active && <div className="terminal-pinbar">
            {pinnedBar && pinned.length > 0 && <div className="terminal-pins">
              {pinned.map(item => <button type="button" key={item.id} disabled={active.phase !== 'connected'} title={item.command}
                onClick={() => queueCommand(item)} onContextMenu={event => {
                  event.preventDefault();
                  setPinMenu({ item, x: Math.max(8, Math.min(event.clientX, window.innerWidth - 218)), y: Math.max(8, event.clientY - 70) });
                }}>{commandName(item, language === 'zh')}</button>)}
            </div>}
            <form className={`terminal-command-composer ${composerBroadcasting ? 'is-broadcast' : ''}`} onSubmit={submitComposer}>
              <input
                type="text"
                value={composerText}
                disabled={active.phase !== 'connected'}
                spellCheck={false}
                autoComplete="off"
                placeholder={composerBroadcasting
                  ? t('terminal.composer.broadcastPlaceholder', { count: activeTargets.length })
                  : t('terminal.composer.placeholder')}
                aria-label={composerBroadcasting
                  ? t('terminal.composer.broadcastSend', { count: activeTargets.length })
                  : t('terminal.composer.send')}
                onChange={event => { setComposerText(event.target.value); setComposerHistoryIndex(-1); }}
                onKeyDown={handleComposerKeyDown}
              />
              <IconButton
                icon="send"
                type="submit"
                className="terminal-composer-send"
                label={composerBroadcasting
                  ? t('terminal.composer.broadcastSend', { count: activeTargets.length })
                  : t('terminal.composer.send')}
                disabled={active.phase !== 'connected' || !composerText.trim()}
              />
            </form>
            <button type="button" className="terminal-broadcast-trigger" aria-pressed={broadcasting} disabled={isLocalActive || sshConnected.length < 2}
              onClick={startBroadcast}>{t('terminal.lib.broadcast')}</button>
          </div>}
          {active && !isLocalActive && <TerminalMonitorBar
            visible={visible}
            enabled={preferences.showMonitorBar}
            connected={active.phase === 'connected'}
            token={ports[active.id]?.token}
          />}
          <div className="terminal-statusbar">
            {active && <>
              {isLocalActive && <span className="terminal-status-local-badge">{t('terminal.local.badge')}</span>}
              <span className="terminal-status-endpoint" title={endpointForTab(active)}>
                {isLocalActive && tabCwds[active.id] ? `${endpointForTab(active)} · ${tabCwds[active.id]?.path}` : endpointForTab(active)}
              </span>
              <span className="terminal-connection-state" title={currentMetrics?.status}>
                <span className="terminal-tab-dot" data-phase={active.phase} />
                {t(isLocalActive && active.phase === 'disconnected' ? 'terminal.local.exited' : `terminal.${active.phase}`)}
              </span>
              {!isLocalActive && active.phase === 'connected' && currentMetrics?.rtt !== undefined && <span title={t('terminal.rtt')}>{currentMetrics.rtt}ms</span>}
              {logPaths[active.id] && <span className="terminal-status-recording" title={logPaths[active.id]}>{t('terminal.log.recordingBadge')}</span>}
              {!isLocalActive && macroStates[active.id]?.phase === 'running' && <span className="terminal-status-macro" role="status">
                {t('terminal.macros.running', { name: macroStates[active.id].name, step: macroStates[active.id].step, total: macroStates[active.id].total })}
                <button type="button" className="terminal-status-link" onClick={() => ports[active.id]?.send({ kind: 'macro-stop' })}>
                  {t('terminal.macros.stop')}
                </button>
              </span>}
              {!isLocalActive && reconnecting[active.id] && <span className="terminal-status-reconnecting" role="status">
                {t('terminal.reconnect.retrying', { attempt: reconnecting[active.id].attempt, max: reconnecting[active.id].max })}
                <button type="button" className="terminal-status-link" onClick={() => stopAutoReconnect(active.id)}>
                  {t('terminal.reconnect.stop')}
                </button>
              </span>}
              {!isLocalActive && autoNotice?.id === active.id && <span role="status" className="terminal-status-notice" title={autoNotice.text}>
                {t('terminal.lib.triggered', { name: autoNotice.text })}</span>}
            </>}
            <span className="terminal-status-spacer" />
            {active && <IconButton
              icon="activity"
              label={isLocalActive ? t('terminal.local.sshOnlyMonitor') : t('terminal.monitor.toggle')}
              aria-pressed={!isLocalActive && preferences.showMonitorBar}
              disabled={isLocalActive}
              onClick={() => updatePreferences({ ...preferences, showMonitorBar: !preferences.showMonitorBar })}
            />}
            {active && <><span>UTF-8</span><span title={t('terminal.geometry')}>{currentMetrics?.cols && currentMetrics?.rows ? `${currentMetrics.cols}×${currentMetrics.rows}` : '—'}</span></>}
            <IconButton icon="minus" label={t('terminal.fontDown')} onClick={() => stepFontSize(-1)} />
            <span>{displayedAppearance.fontSize}px</span>
            <IconButton icon="plus" label={t('terminal.fontUp')} onClick={() => stepFontSize(1)} />
          </div>
        </div>
        <div className="terminal-drawer" hidden={!drawer || !visible}>
          <div className="terminal-drawer-resize" role="separator" aria-orientation="vertical" tabIndex={0} aria-label={t('terminal.resizeDrawer')}
            aria-valuemin={drawer === 'proxy' ? 290 : 260} aria-valuemax={340}
            aria-valuenow={drawer === 'proxy' ? Math.max(290, drawerWidth) : drawerWidth}
            onKeyDown={event => {
              if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
              event.preventDefault();
              updateWidth(drawerWidth + (event.key === 'ArrowLeft' ? 8 : -8), true);
            }}
            onPointerDown={event => event.currentTarget.setPointerCapture(event.pointerId)}
            onPointerMove={event => { if (event.currentTarget.hasPointerCapture(event.pointerId)) updateWidth(window.innerWidth - 40 - event.clientX); }}
            onPointerUp={event => updateWidth(window.innerWidth - 40 - event.clientX, true)} />
          {Object.entries(ports).map(([id, port]) => port.token && (port.token === enabledFilesToken || fileVisited.includes(port.token)) &&
            panes.some(tab => tab.id === Number(id) && tab.phase === 'connected' && !isLocalSession(tab)) &&
            <TerminalFiles
              key={port.token}
              token={port.token}
              hidden={!visible || port.token !== enabledFilesToken}
              transfers={transfers.filter(item => item.token === port.token)}
              terminalCwd={tabCwds[Number(id)]?.path}
              cwdRevision={tabCwds[Number(id)]?.revision}
              followCwd={preferences.followCwd}
              onToggleFollowCwd={() => updatePreferences({ ...preferences, followCwd: !preferences.followCwd })}
              onTransferStarted={upsertTransfers}
              onCancelTransfer={handleCancelTransfer}
              onDismissTransfer={handleDismissTransfer}
              onClearFinishedTransfers={handleClearFinishedTransfers}
              onClose={() => toggleDrawer()}
            />)}
          {drawer === 'command' && visible && <TerminalLibrary view={libraryView} setView={setLibraryView} commands={scopedCommands}
            allCommands={commands} rules={rules} hosts={hosts} groups={groups} activeHost={activeSSHHost} activeGroupIds={activeGroupIds}
            connected={active?.phase === 'connected'} enabled={!isLocalActive && responsesEnabled}
            hits={currentMetrics?.hits ?? 0} pinnedBar={pinnedBar} busy={libraryBusy} error={libraryError} isLocal={isLocalActive}
            onClose={() => toggleDrawer()} onToggle={toggleResponse} onBar={toggleBar} onRun={queueCommand} onSaveCommand={saveCommand}
            onSaveRule={item => saveRules(rules.some(rule => rule.id === item.id)
              ? rules.map(rule => rule.id === item.id ? item : rule) : [...rules, item])}
            onRemoveCommand={requestRemoveCommand}
            onRemoveRule={requestRemoveRule}
            onPin={changePin}
            onImport={() => void modifyLibrary(async () => {
              const items = await api.terminal.importCommandFile();
              if (items) setCommands(items);
            })}
            onExport={() => void modifyLibrary(async () => { await api.terminal.exportCommandFile(); })}
            onPlaybookCreated={(projectId, openNow) => {
              setProjectRevision(value => value + 1);
              if (openNow) onOpenProject(projectId);
            }}
            macrosPanel={!isLocalActive ? <TerminalMacros
              macros={macros}
              commands={commands}
              hosts={hosts}
              groups={groups}
              activeHost={activeSSHHost}
              activeGroupIds={activeGroupIds}
              connected={active?.phase === 'connected'}
              busy={libraryBusy}
              runningState={active ? macroStates[active.id] : undefined}
              onSave={item => saveMacros(macros.some(existing => existing.id === item.id)
                ? macros.map(existing => existing.id === item.id ? item : existing) : [...macros, item])}
              onRemove={requestRemoveMacro}
              onRun={item => { if (active && !isLocalActive) { ports[active.id]?.send({ kind: 'macro-run', id: item.id }); focusTerminal(); } }}
              onStop={() => { if (active && !isLocalActive) ports[active.id]?.send({ kind: 'macro-stop' }); }}
            /> : undefined}>
            {!isLocalActive && <TerminalPlaybooks
              activeHost={activeSSHHost}
              activeGroupIds={activeGroupIds}
              groups={groups}
              broadcastHosts={broadcastHosts}
              projectRevision={projectRevision}
              onOpenProject={onOpenProject}
              onOpenAudit={onOpenAudit}
              onImportLegacyCommands={items => saveCommands([...commands, ...items])}
            />}
          </TerminalLibrary>}
          {drawer === 'proxy' && visible && !isLocalActive && <TerminalProxy key={active?.id ?? 'empty'} host={activeSSHHost}
            token={active && ports[active.id]?.token} phase={active?.phase}
            onAgentMode={mode => active && ports[active.id]?.retry(mode)}
            onEditConnection={() => active && onEditHost(active.host.id, 'proxy')} onClose={() => toggleDrawer()} />}
          {drawer && drawer !== 'command' && (drawer !== 'proxy' || isLocalActive) && (drawer !== 'files' || !enabledFilesToken || isLocalActive) && visible && <aside className="terminal-tools">
            <div className="terminal-tools-head">
              <h2>{t(drawer === 'appearance' ? 'terminal.appearance.title' : drawer === 'proxy' ? 'terminal.proxy' : 'terminal.files.title')}</h2>
              <IconButton icon="close" label={t('terminal.toolsClose')} onClick={() => toggleDrawer()} />
            </div>
            {drawer === 'appearance' ? <TerminalAppearanceDialog inline appearance={appearance} preferences={preferences}
              onPreview={setAppearancePreview} onApply={applyAppearance} onPreferencesChange={updatePreferences} onClose={() => toggleDrawer()} />
              : <p>{t(drawer === 'proxy' ? 'terminal.local.sshOnlyProxy' : isLocalActive ? 'terminal.local.sshOnlyFiles' : 'terminal.lib.connectFirst')}</p>}
          </aside>}
        </div>
        <div className="terminal-rail" role="toolbar" aria-label={t('terminal.toolRail')}>
          <div className="terminal-rail-item">
            <IconButton icon="folder" label={isLocalActive ? t('terminal.local.sshOnlyFiles') : t('terminal.files.title')}
              aria-pressed={drawer === 'files'} disabled={isLocalActive} onClick={() => toggleDrawer('files')} />
            {activeTransferCount > 0 && <span className="terminal-rail-badge" aria-label={t('terminal.files.transfersActive', { count: activeTransferCount })}>
              {activeTransferCount > 9 ? '9+' : activeTransferCount}
            </span>}
          </div>
          <IconButton icon="command" label={t('terminal.lib.title')} aria-pressed={drawer === 'command'} onClick={() => toggleDrawer('command')} />
          <IconButton icon="proxy" label={isLocalActive ? t('terminal.local.sshOnlyProxy') : t('terminal.proxy')}
            aria-pressed={drawer === 'proxy'} disabled={isLocalActive} onClick={() => toggleDrawer('proxy')} />
          <IconButton icon="appearance" label={t('terminal.appearance.settings')} aria-pressed={drawer === 'appearance'} onClick={() => toggleDrawer('appearance')} />
        </div>
      </div>
    </div>
    {visible && profileHost && <HostProfileDialog key={profileHost.id} host={profileHost} onClose={() => setProfileHost(undefined)} />}
    {visible && palette && <TerminalQuickLauncher
      tabs={tabEntries.map(({ id, pane }) => ({ ...pane, id }))}
      hosts={hosts}
      commands={scopedCommands}
      macros={scopedMacros}
      connected={active?.phase === 'connected'}
      activeIsLocal={isLocalActive}
      localCapability={localCapability}
      localLabels={Object.fromEntries(tabEntries.map(({ id, pane }) => [id, localLabels[pane.id]]))}
      onSelectTab={id => selectTab(id)}
      onOpenHost={host => onOpen(host)}
      onOpenLocal={onOpenLocal}
      onRunCommand={queueCommand}
      onRunMacro={macro => { if (active && !isLocalActive) { ports[active.id]?.send({ kind: 'macro-run', id: macro.id }); focusTerminal(); } }}
      onQuickConnect={initial => { setPalette(false); setQuickConnectQuery(initial); }}
      close={() => { setPalette(false); focusTerminal(); }}
    />}
    {visible && quickConnectQuery !== null && <TerminalQuickConnectModal
      initialQuery={quickConnectQuery}
      onConnected={(result, saved) => {
        setQuickConnectQuery(null);
        if (saved) onHostSaved?.();
        onOpen({
          id: result.host_id,
          name: result.name || result.ip,
          ip: result.ip,
          port: result.port,
          user: result.user,
        }, result.url);
      }}
      onClose={() => { setQuickConnectQuery(null); focusTerminal(); }}
    />}
    {visible && tabMenu && menuTab && <div className="terminal-tree-menu terminal-tab-context" style={{ top: tabMenu.y, left: tabMenu.x }}
      onClick={event => event.stopPropagation()}>
      <button type="button" onClick={() => { cloneTab(menuTab.pane); setTabMenu(undefined); }}>{t('terminal.duplicate')}</button>
      <div className="terminal-tab-color-row" role="group" aria-label={t('terminal.tabs.colorLabel')}>
        {tabColorPresets.map(preset => (
          <button
            type="button"
            key={preset.id}
            className={`terminal-tab-swatch ${tabColors[tabColorKey(menuTab.pane.host, menuTab.pane.kind)] === preset.color ? 'is-selected' : ''}`}
            style={{ backgroundColor: preset.color }}
            title={language === 'zh' ? preset.labelZh : preset.labelEn}
            aria-label={language === 'zh' ? preset.labelZh : preset.labelEn}
            onClick={() => setHostTabColor(menuTab.pane, preset.color)}
          />
        ))}
        <button
          type="button"
          className="terminal-tab-swatch is-clear"
          title={t('terminal.tabs.clearColor')}
          aria-label={t('terminal.tabs.clearColor')}
          onClick={() => setHostTabColor(menuTab.pane, undefined)}
        >×</button>
      </div>
      <button type="button" onClick={() => { closeTab(menuTab.id); setTabMenu(undefined); }}>{t('terminal.tabs.closeCurrent')}</button>
      <button type="button" disabled={tabs.length <= 1}
        onClick={() => { closeTabs(tabs.filter(item => item.id !== menuTab.id).map(item => item.id)); setTabMenu(undefined); }}>
        {t('terminal.tabs.closeOthers')}
      </button>
      <button type="button" disabled={!disconnectedTabs.length}
        onClick={() => {
          closeTabs(disconnectedTabs.map(tab => tab.id));
          setTabMenu(undefined);
        }}>
        {t('terminal.tabs.closeDisconnected')}
      </button>
    </div>}
    {visible && pendingCommand && <CommandParameters item={pendingCommand.item} execute={pendingCommand.execute} count={pendingCommand.ids.length}
      close={() => { setPendingCommand(undefined); focusTerminal(); }}
      submit={(rendered, execute) => sendCommand(pendingCommand.item, rendered, execute, pendingCommand.ids, pendingCommand.source)} />}
    {visible && pinMenu && <div className="terminal-tree-menu" style={{ top: pinMenu.y, left: pinMenu.x }}>
      <button type="button" onClick={() => queueCommand(pinMenu.item, false)}>{t('terminal.toolsInsert')}</button>
      <button type="button" onClick={() => changePin(pinMenu.item)}>{t('terminal.lib.unpin')}</button>
    </div>}
    {visible && broadcastDraft && <TerminalModal title={t('terminal.lib.broadcast')} close={() => setBroadcastDraft(undefined)}>
      <p>{t('terminal.lib.broadcastPick')}</p>
      <label className="terminal-broadcast-select-all">
        <input type="checkbox" checked={allBroadcastSelected} disabled={!sshConnectedIds.length}
          ref={input => { if (input) input.indeterminate = broadcastSelection.length > 0 && !allBroadcastSelected; }}
          onChange={event => setBroadcastDraft(event.currentTarget.checked ? sshConnectedIds : [])} />
        {t('terminal.lib.broadcastSelectAll')}
      </label>
      <div className="terminal-broadcast-targets">
        {sshConnected.map(tab => <label key={tab.id}><input type="checkbox" checked={broadcastDraft.includes(tab.id)}
          onChange={event => setBroadcastDraft(event.target.checked ? [...broadcastDraft, tab.id] : broadcastDraft.filter(id => id !== tab.id))} />
          <span>{tabName(tab)} <small>{terminalEndpoint(tab.host)} · #{tab.id}</small></span>
        </label>)}
      </div>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => setBroadcastDraft(undefined)}>{t('common.cancel')}</button>
        <button type="button" className="btn btn-primary btn-sm" disabled={broadcastSelection.length < 2}
          onClick={() => { setBroadcast(broadcastSelection); setBroadcastPaused(false); setBroadcastDraft(undefined); focusTerminal(); }}>
          {t('terminal.lib.enableBroadcast')}
        </button>
      </div>
    </TerminalModal>}
    {visible && secretPrompt && <TerminalModal title={t('terminal.lib.credential')} close={() => setSecretPrompt(undefined)}>
      <p>{t('terminal.lib.secretCheck', {
        name: rules.find(rule => rule.id === secretPrompt.id)?.name ?? '',
        host: panesById.get(secretPrompt.tabId)?.host.ip ?? '',
      })}</p>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" autoFocus onClick={() => setSecretPrompt(undefined)}>{t('common.cancel')}</button>
        <button type="button" className="btn btn-primary btn-sm"
          disabled={!responsesEnabled || !sshConnectedIds.includes(secretPrompt.tabId)}
          onClick={() => { ports[secretPrompt.tabId]?.send({ kind: 'approve', id: secretPrompt.id }); setSecretPrompt(undefined); }}>
          {t('terminal.lib.send_secret')}
        </button>
      </div>
    </TerminalModal>}
    {visible && confirmDialog && <TerminalModal title={confirmDialog.title} close={() => setConfirmDialog(undefined)}>
      <p>{confirmDialog.message}</p>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" autoFocus onClick={() => setConfirmDialog(undefined)}>{t('common.cancel')}</button>
        <button type="button" className={`btn btn-sm ${confirmDialog.danger ? 'btn-danger' : 'btn-primary'}`}
          onClick={() => { const run = confirmDialog.onConfirm; setConfirmDialog(undefined); run(); }}>
          {confirmDialog.confirmLabel}
        </button>
      </div>
    </TerminalModal>}
  </main>;
}
