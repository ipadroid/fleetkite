import { useCallback, useEffect, useRef, useState } from 'react';
import { EventsOn } from '../wailsjs/runtime/runtime.js';
import { Sidebar } from './components/Layout/Sidebar';
import { useCollapsedPanel } from './components/Layout/PanelToggle';
import { HostEditor, type HostEditorTab } from './components/Inventory/HostEditor';
import { GroupEditor } from './components/Inventory/GroupEditor';
import { Inventory } from './pages/Inventory';
import { Projects } from './pages/Projects';
import { History, type HistoryDestination } from './pages/History';
import { PluginManager } from './pages/PluginManager';
import { ScheduledTasks, type ScheduleDestination } from './pages/ScheduledTasks';
import { SecurityAudit, type SecurityDestination } from './pages/SecurityAudit';
import { Settings } from './pages/Settings';
import { GlobalConfig } from './pages/GlobalConfig';
import { Roles, type RoleDestination } from './pages/Roles';
import { PlaybookWizard } from './pages/PlaybookWizard';
import { TerminalWorkspace, type TerminalHost } from './pages/TerminalWorkspace';
import { closeTerminalPanes, focusTerminalPane, openTerminalTab, resizeTerminalSplit, splitTerminalPane, toggleTerminalPaneMaximized,
  type SplitDirection, type TerminalPane, type TerminalWorkspaceState } from './services/terminal-layout';
import type { DesktopNotificationEvent } from './services/api';
import { reorderById } from './services/terminal-tier2';
import type { TerminalPhase } from './services/terminal';
import { useConfirmation } from './components/common/useConfirmation';
import { I18nProvider, useI18n } from './i18n';
import { ToastProvider, useToast } from './components/common/Toast';
import './App.css';

function AppShell() {
  const { showToast } = useToast();
  const [sidebarCollapsed, toggleSidebar] = useCollapsedPanel('sidebar');
  const [activePage, setActivePage] = useState('inventory');
  const { t } = useI18n();
  const { requestConfirm, confirmation } = useConfirmation();
  const [draft, setDraft] = useState<{ projectId?: number }>();
  const onDraftChange = useCallback((dirty: boolean, projectId?: number) => {
    setDraft(dirty ? { projectId } : undefined);
  }, []);
  const [roleDestination, setRoleDestination] = useState<RoleDestination>();
  const [projectDestination, setProjectDestination] = useState<{ id: number; nonce: number }>();
  const [scheduleDestination, setScheduleDestination] = useState<ScheduleDestination>();
  const [securityDestination, setSecurityDestination] = useState<SecurityDestination>();
  const [historyDestination, setHistoryDestination] = useState<HistoryDestination>();
  const [terminalVisible, setTerminalVisible] = useState(false);
  const [hostEditor, setHostEditor] = useState<{ id?: number; tab: HostEditorTab; defaultGroupId?: number }>();
  const [groupEditorOpen, setGroupEditorOpen] = useState(false);
  const [hostRevision, setHostRevision] = useState(0);

  useEffect(() => {
    const cancel = EventsOn('scheduled:notification', (raw: unknown) => {
      const payload = raw as DesktopNotificationEvent | undefined;
      if (!payload || !payload.task_name) return;
      const summary = payload.summary_text ? ` (${payload.summary_text})` : '';
      const msg = `${payload.task_name}: ${payload.status}${summary}`;
      if (payload.status === 'success') {
        showToast(msg, 'success');
      } else if (payload.status === 'failed') {
        showToast(msg, 'error');
      } else if (payload.status === 'risk') {
        showToast(msg, 'warning');
      } else {
        showToast(msg, 'info');
      }
    });
    return () => {
      if (typeof cancel === 'function') cancel();
    };
  }, [showToast]);

  function editHost(id?: number, tab: HostEditorTab = 'details', defaultGroupId?: number) {
    setHostEditor({ id, tab, defaultGroupId });
  }
  const [terminalNavCollapsed, setTerminalNavCollapsed] = useState(true);
  const navCollapsed = terminalVisible ? terminalNavCollapsed : sidebarCollapsed;

  function enterTerminal() {
    if (!terminalVisible) setTerminalNavCollapsed(true);
    setTerminalVisible(true);
  }
  const [terminal, setTerminal] = useState<TerminalWorkspaceState>({ tabs: [], panes: [] });
  const nextTerminalId = useRef(0);

  async function navigate(page: string, target?: RoleDestination & { openCreate?: boolean }) {
    if (page === 'terminal') {
      enterTerminal();
      return;
    }
    const switchProject = page === 'projects' && target && target.projectId !== draft?.projectId;
    if (draft && (page !== activePage || switchProject) && !await requestConfirm({
      title: t('projects.discardDraftTitle'),
      message: t('projects.discardProjectDraftMessage'),
      confirmLabel: t('fileSwitch.discardAndSwitch'),
      danger: true,
    })) return;
    if (switchProject) setProjectDestination({ id: target.projectId, nonce: Date.now() });
    if (page === 'schedules' && target) {
      setScheduleDestination({ projectId: target.projectId, createNonce: target.openCreate ? Date.now() : undefined });
    }
    if (page !== activePage || target) setRoleDestination(page === 'roles' ? target : undefined);
    setTerminalVisible(false);
    setActivePage(page);
  }

  function openTerminal({ id, name, ip, port, user, ssh_user, branch }: TerminalHost & { ssh_user?: string }, initialURL?: string) {
    const pane: TerminalPane = {
      id: ++nextTerminalId.current,
      kind: 'ssh',
      host: { id, name, ip, port, user: ssh_user || user, branch },
      phase: 'connecting',
      ...(initialURL ? { initialURL } : {}),
    };
    setTerminal(current => openTerminalTab(current, pane));
    enterTerminal();
  }

  function openLocalTerminal() {
    const pane: TerminalPane = {
      id: ++nextTerminalId.current,
      kind: 'local',
      host: { id: 0, name: 'Local Shell', ip: '', port: 0, user: '' },
      phase: 'connecting',
    };
    setTerminal(current => openTerminalTab(current, pane));
    enterTerminal();
  }

  function splitTerminal(source: TerminalPane, direction: SplitDirection, quickConnectSource?: string) {
    const pane: TerminalPane = {
      id: ++nextTerminalId.current,
      kind: source.kind,
      host: source.host,
      phase: 'connecting',
      quickConnectSource,
    };
    setTerminal(current => splitTerminalPane(current, source.id, pane, direction));
  }

  function reorderTerminals(fromId: number, toId: number) {
    setTerminal(current => ({
      ...current,
      tabs: reorderById(current.tabs, fromId, toId, tab => tab.id),
    }));
  }

  const updateTerminal = useCallback((id: number, phase: TerminalPhase) => {
    setTerminal(current => ({ ...current, panes: current.panes.map(pane => pane.id === id ? { ...pane, phase } : pane) }));
  }, []);

  const renderPage = () => {
    switch (activePage) {
      case 'inventory':
        return <Inventory onOpenTerminal={openTerminal} onEditHost={editHost}
          onSecurityAudit={hostIds => {
            setSecurityDestination({ hostIds, nonce: Date.now() });
            navigate('security');
          }}
          hostRevision={hostRevision} />;
      case 'security':
        return <SecurityAudit
          destination={securityDestination}
          onOpenProject={projectId => void navigate('projects', { projectId })}
          onOpenSchedule={target => {
            setScheduleDestination({ targetType: 'security_audit', securityTarget: target, createNonce: Date.now() });
            navigate('schedules');
          }}
          onOpenTerminal={openTerminal}
        />;
      case 'projects':
        return <Projects onNavigate={navigate} onDraftChange={onDraftChange} onOpenTerminal={openTerminal}
          projectDestination={projectDestination}
          onOpenSchedules={(projectId, openCreate) => void navigate('schedules', { projectId, openCreate })}
          onOpenProjectRoles={destination => navigate('roles', destination)} />;
      case 'plugins':
        return <PluginManager />;
      case 'schedules':
        return <ScheduledTasks
          destination={scheduleDestination}
          onConsumeDestination={() => setScheduleDestination(undefined)}
          onOpenHistory={executionId => {
            setHistoryDestination({ executionId, nonce: Date.now() });
            navigate('history');
          }}
          onOpenSecurityReport={reportId => {
            setSecurityDestination({ reportId, nonce: Date.now() });
            navigate('security');
          }}
        />;
      case 'history':
        return <History onOpenTerminal={openTerminal} destination={historyDestination} />;
      case 'settings':
        return <Settings />;
      case 'global':
        return <GlobalConfig />;
      case 'roles':
        return <Roles destination={roleDestination} />;
      case 'wizard':
        return <PlaybookWizard
          onDone={() => setActivePage('projects')}
          onCancel={() => {
            onDraftChange(false);
            setActivePage('projects');
          }}
          onDraftChange={onDraftChange}
        />;
      default:
        return <Inventory onOpenTerminal={openTerminal} onEditHost={editHost} hostRevision={hostRevision} />;
    }
  };

  return <div className="app-container" data-sidebar-collapsed={navCollapsed} data-terminal={terminalVisible}>
    {confirmation}
    <Sidebar activePage={terminalVisible ? 'terminal' : activePage} onNavigate={navigate}
      collapsed={navCollapsed} onToggle={terminalVisible ? () => setTerminalNavCollapsed(value => !value) : toggleSidebar} />
    <div className="app-page" hidden={terminalVisible}>{renderPage()}</div>
    <TerminalWorkspace visible={terminalVisible} state={terminal}
      onOpen={openTerminal} onOpenLocal={openLocalTerminal} onReorder={reorderTerminals}
      onClosePanes={ids => setTerminal(current => closeTerminalPanes(current, ids))}
      onSplit={splitTerminal}
      onResizeSplit={(id, ratio, relative) => setTerminal(current => resizeTerminalSplit(current, id, ratio, relative))}
      onToggleMaximized={id => setTerminal(current => toggleTerminalPaneMaximized(current, id))}
      onPhaseChange={updateTerminal}
      onSelectTab={id => setTerminal(current => ({ ...current, activeTabId: id }))}
      onSelectPane={id => setTerminal(current => focusTerminalPane(current, id))}
      onOpenInventory={() => navigate('inventory')}
      onOpenProject={projectId => void navigate('projects', { projectId })}
      onOpenAudit={() => navigate('history')}
      onEditHost={editHost}
      onAddHost={groupId => editHost(undefined, 'details', groupId)}
      onAddGroup={() => setGroupEditorOpen(true)}
      onHostSaved={() => setHostRevision(value => value + 1)}
      hostRevision={hostRevision} />
    {hostEditor && <HostEditor key={`${hostEditor.id ?? 'new'}-${hostEditor.defaultGroupId ?? ''}`}
      hostID={hostEditor.id} initialTab={hostEditor.tab} defaultGroupId={hostEditor.defaultGroupId}
      onClose={() => setHostEditor(undefined)} onSaved={() => setHostRevision(value => value + 1)} />}
    {groupEditorOpen && <GroupEditor
      onClose={() => setGroupEditorOpen(false)}
      onSaved={() => setHostRevision(value => value + 1)} />}
  </div>;
}

function App() {
  return <I18nProvider><ToastProvider><AppShell /></ToastProvider></I18nProvider>;
}

export default App;
