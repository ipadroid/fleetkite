import { useEffect, useMemo, useRef, useState, type MouseEvent, type KeyboardEvent } from 'react';
import { ClipboardSetText } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import { terminalEndpoint, terminalHostGroups, type TerminalAsset, type TerminalHost } from '../../services/terminal';
import { type Group } from '../../services/api';
import { IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';

type MenuTarget = { host: TerminalHost } | { key: string; groupId?: number };
type MenuState = MenuTarget & { x: number; y: number; trigger: HTMLButtonElement };

function groupIdFromBranchKey(key: string): number | undefined {
  const match = key.match(/^group-(\d+)$/);
  return match ? Number(match[1]) : undefined;
}

export function TerminalInventory({ hosts, groups, activeHost, hidden, loading, error, onOpen, onProfile, onEdit, onProxy, onAddGroup, onAddHost, onInventory, onCollapse }: {
  hosts: TerminalAsset[];
  groups: Group[];
  activeHost?: TerminalHost;
  hidden: boolean;
  loading: boolean;
  error: string;
  onOpen: (host: TerminalHost) => void;
  onProfile: (host: TerminalHost) => void;
  onEdit: (host: TerminalHost) => void;
  onProxy: (host: TerminalHost) => void;
  onAddGroup: () => void;
  onAddHost: (groupId?: number) => void;
  onInventory: () => void;
  onCollapse: () => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [query, setQuery] = useState('');
  const [collapsed, setCollapsed] = useState(() => new Set<string>());
  const [searchCollapsed, setSearchCollapsed] = useState(() => new Set<string>());
  const [menu, setMenu] = useState<MenuState>();
  const menuElement = useRef<HTMLDivElement>(null);
  const ungrouped = t('inventory.ungrouped');
  const branches = useMemo(() => terminalHostGroups(hosts, groups, ungrouped, query), [hosts, groups, ungrouped, query]);
  const visibleBranches = useMemo(() => {
    if (query.trim()) return branches;
    return branches.filter(branch => branch.key !== 'ungrouped' || branch.hosts.length > 0);
  }, [branches, query]);
  const matching = branches.filter(branch => branch.hosts.some(host => host.id === activeHost?.id));
  const activeBranch = matching.find(branch => branch.key === activeHost?.branch)?.key ?? matching[0]?.key;
  const closed = query.trim() ? searchCollapsed : collapsed;

  useEffect(() => {
    if (!menu) return;
    menuElement.current?.querySelector('button')?.focus();
    function outside(event: PointerEvent) {
      if (!menuElement.current?.contains(event.target as Node)) setMenu(undefined);
    }
    function dismiss() { setMenu(undefined); }
    document.addEventListener('pointerdown', outside);
    window.addEventListener('resize', dismiss);
    window.addEventListener('blur', dismiss);
    return () => {
      document.removeEventListener('pointerdown', outside);
      window.removeEventListener('resize', dismiss);
      window.removeEventListener('blur', dismiss);
    };
  }, [menu]);

  function toggleGroup(key: string) {
    const setClosed = query.trim() ? setSearchCollapsed : setCollapsed;
    setClosed(previous => {
      const next = new Set(previous);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  }

  function openMenu(event: MouseEvent<HTMLButtonElement> | KeyboardEvent<HTMLButtonElement>, target: MenuTarget) {
    event.preventDefault();
    const trigger = event.currentTarget;
    const rect = trigger.getBoundingClientRect();
    const keyboard = 'key' in event || (event.clientX === 0 && event.clientY === 0);
    const x = keyboard ? rect.left : event.clientX;
    const y = keyboard ? rect.bottom : event.clientY;
    const menuHeight = 'host' in target ? 212 : 55;
    setMenu({ ...target, trigger, x: Math.max(8, Math.min(x, window.innerWidth - 228)),
      y: Math.max(8, Math.min(y, window.innerHeight - menuHeight)) });
  }

  function keyboardMenu(event: KeyboardEvent<HTMLButtonElement>, target: MenuTarget) {
    if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) openMenu(event, target);
  }

  function closeMenu() {
    menu?.trigger.focus();
    setMenu(undefined);
  }

  function connect(host: TerminalHost) {
    onOpen(host);
  }

  async function copyAddress(host: TerminalHost) {
    closeMenu();
    try {
      if (!(await ClipboardSetText(terminalEndpoint(host)))) throw new Error('Clipboard unavailable');
      toast.success(t('terminal.addressCopied'));
    } catch {
      toast.error(t('terminal.copyFailed'));
    }
  }

  return <aside className="terminal-inventory" hidden={hidden} aria-label={t('terminal.inventory')}>
    <header className="terminal-inventory-header">
      <div className="terminal-inventory-heading">
        <h2>{t('terminal.inventory')}</h2>
        <IconButton icon="hosts" label={t('terminal.toggleHosts')} onClick={onCollapse} />
      </div>
      <div className="terminal-inventory-search">
        <input className="form-input" type="search" value={query} placeholder={t('terminal.searchHosts')}
          aria-label={t('terminal.searchHosts')} onChange={event => { setQuery(event.target.value); setSearchCollapsed(new Set()); }} />
        <IconButton icon="plus" label={t('inventory.addNewGroup')} disabled={loading || !!error}
          onClick={onAddGroup} />
      </div>
    </header>
    <div className="terminal-tree-scroll">
      {error ? <p className="terminal-workspace-error" role="alert">{t('terminal.hostsFailed', { error })}</p>
        : loading && !visibleBranches.length ? <p role="status">{t('common.loading')}</p>
        : visibleBranches.length ? <ul className="terminal-tree">
          {visibleBranches.map(branch => {
            const expanded = !closed.has(branch.key);
            const groupId = groupIdFromBranchKey(branch.key);
            return <li key={branch.key}>
              <button type="button" className="terminal-tree-group" aria-expanded={expanded}
                aria-controls={`terminal-tree-${branch.key}`} aria-haspopup="true" onClick={() => toggleGroup(branch.key)}
                onContextMenu={event => openMenu(event, { key: branch.key, groupId })}
                onKeyDown={event => keyboardMenu(event, { key: branch.key, groupId })}>
                <span className="terminal-tree-chevron" aria-hidden="true" />
                <span className="terminal-tree-group-name" title={branch.name}>{branch.name}</span>
                <span className="terminal-tree-count">{branch.hosts.length}</span>
              </button>
              <ul className="terminal-tree-members" id={`terminal-tree-${branch.key}`} hidden={!expanded}>
                {branch.hosts.length ? branch.hosts.map(host => <li key={host.id}>
                  <button type="button" className="terminal-tree-host"
                    aria-pressed={activeHost?.id === host.id && activeBranch === branch.key} aria-haspopup="true"
                    title={terminalEndpoint(host)}
                    onClick={() => connect({ ...host, branch: branch.key })}
                    onContextMenu={event => openMenu(event, { host: { ...host, branch: branch.key } })}
                    onKeyDown={event => {
                      keyboardMenu(event, { host: { ...host, branch: branch.key } });
                    }}>
                    <span className="terminal-tree-host-label">{host.name || host.ip}</span>
                    <small>{terminalEndpoint(host)}</small>
                  </button>
                </li>) : <li className="terminal-tree-empty">{t('terminal.emptyGroup')}</li>}
              </ul>
            </li>;
          })}
        </ul>
        : <p>{t(query.trim() ? 'terminal.noMatches' : 'terminal.noHosts')}</p>}
    </div>
    {!loading && !hosts.length && !error && <footer className="terminal-inventory-footer">
      <button type="button" className="btn btn-secondary btn-sm" onClick={() => onAddHost()}>{t('inventory.addNewHost')}</button>
      <button type="button" className="btn btn-secondary btn-sm" onClick={onInventory}>{t('nav.inventory')}</button>
    </footer>}
    {menu && <div className="terminal-tree-menu" role="menu" aria-label={t('terminal.hostActions')}
      ref={menuElement} style={{ left: menu.x, top: menu.y }}
      onKeyDown={event => {
        if (event.key === 'Escape') { event.preventDefault(); closeMenu(); }
        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault();
          const items = Array.from(event.currentTarget.querySelectorAll('button'));
          const index = items.indexOf(document.activeElement as HTMLButtonElement);
          const direction = event.key === 'ArrowDown' ? 1 : -1;
          items[(index + direction + items.length) % items.length]?.focus();
        }
      }}
      onBlur={event => {
        // WebKit can blur the current item before a click without focusing the clicked button.
        if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setMenu(undefined);
      }}>
      {'host' in menu ? <>
        <button type="button" role="menuitem" onClick={() => { closeMenu(); connect(menu.host); }}>{t('terminal.new')}</button>
        <button type="button" role="menuitem" onClick={() => { closeMenu(); onProfile(menu.host); }}>{t('inventory.profileTitle')}</button>
        <button type="button" role="menuitem" onClick={() => { closeMenu(); onEdit(menu.host); }}>{t('inventory.editHost')}</button>
        <button type="button" role="menuitem" onClick={() => { closeMenu(); onProxy(menu.host); }}>{t('terminal.proxy')}</button>
        <button type="button" role="menuitem" onClick={() => void copyAddress(menu.host)}>{t('terminal.copyAddress')}</button>
      </> : <button type="button" role="menuitem" onClick={() => { const gid = menu.groupId; closeMenu(); onAddHost(gid); }}>
        {t('inventory.addNewHost')}
      </button>}
    </div>}
  </aside>;
}
