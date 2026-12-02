import type { TerminalHost, TerminalPhase, TerminalSessionKind } from './terminal';

export interface TerminalPane {
  id: number;
  kind: TerminalSessionKind;
  host: TerminalHost;
  phase: TerminalPhase;
  initialURL?: string;
  quickConnectSource?: string;
}

export type SplitDirection = 'horizontal' | 'vertical';

type PaneNode = { paneId: number };
type SplitNode = {
  id: number;
  direction: SplitDirection;
  ratio: number;
  first: LayoutNode;
  second: LayoutNode;
};
type LayoutNode = PaneNode | SplitNode;

export interface TerminalTab {
  id: number;
  layout: LayoutNode;
  activePaneId: number;
  maximizedPaneId?: number;
}

export interface TerminalWorkspaceState {
  tabs: TerminalTab[];
  panes: TerminalPane[];
  activeTabId?: number;
}

export function paneIds(node: LayoutNode): number[] {
  return 'paneId' in node ? [node.paneId] : [...paneIds(node.first), ...paneIds(node.second)];
}

function updateLayout(node: LayoutNode, update: (node: LayoutNode) => LayoutNode): LayoutNode {
  const next = update(node);
  if (next !== node || 'paneId' in node) return next;
  const first = updateLayout(node.first, update);
  const second = updateLayout(node.second, update);
  return first === node.first && second === node.second ? node : { ...node, first, second };
}

function updateActiveTab(state: TerminalWorkspaceState, update: (tab: TerminalTab) => TerminalTab): TerminalWorkspaceState {
  const tab = state.tabs.find(item => item.id === state.activeTabId);
  if (!tab) return state;
  const next = update(tab);
  return next === tab ? state : { ...state, tabs: state.tabs.map(item => item === tab ? next : item) };
}

export function openTerminalTab(state: TerminalWorkspaceState, pane: TerminalPane): TerminalWorkspaceState {
  const tab = { id: pane.id, layout: { paneId: pane.id }, activePaneId: pane.id };
  return { tabs: [...state.tabs, tab], panes: [...state.panes, pane], activeTabId: tab.id };
}

export function splitTerminalPane(state: TerminalWorkspaceState, sourceId: number, pane: TerminalPane,
  direction: SplitDirection): TerminalWorkspaceState {
  const active = state.tabs.find(tab => tab.id === state.activeTabId);
  if (active?.activePaneId !== sourceId) return state;
  const next = updateActiveTab(state, tab => ({
    ...tab,
    layout: updateLayout(tab.layout, node => 'paneId' in node && node.paneId === sourceId
      ? { id: pane.id, direction, ratio: 0.5, first: node, second: { paneId: pane.id } }
      : node),
    activePaneId: pane.id,
    maximizedPaneId: undefined,
  }));
  return { ...next, panes: [...state.panes, pane] };
}

export function focusTerminalPane(state: TerminalWorkspaceState, id: number): TerminalWorkspaceState {
  return updateActiveTab(state, tab => {
    if (tab.activePaneId === id || tab.maximizedPaneId !== undefined || !paneIds(tab.layout).includes(id)) return tab;
    return { ...tab, activePaneId: id };
  });
}

export function toggleTerminalPaneMaximized(state: TerminalWorkspaceState, id: number): TerminalWorkspaceState {
  return updateActiveTab(state, tab => {
    if ('paneId' in tab.layout || !paneIds(tab.layout).includes(id)) return tab;
    return { ...tab, activePaneId: id, maximizedPaneId: tab.maximizedPaneId === id ? undefined : id };
  });
}

export function resizeTerminalSplit(state: TerminalWorkspaceState, id: number, ratio: number, relative: boolean): TerminalWorkspaceState {
  return updateActiveTab(state, tab => ({
    ...tab,
    layout: updateLayout(tab.layout, node => {
      if ('paneId' in node || node.id !== id) return node;
      const value = relative ? node.ratio + ratio : ratio;
      return { ...node, ratio: Math.max(0.2, Math.min(0.8, Math.round(value * 1000) / 1000)) };
    }),
  }));
}

function removePanes(node: LayoutNode, closing: ReadonlySet<number>): LayoutNode | undefined {
  if ('paneId' in node) return closing.has(node.paneId) ? undefined : node;
  const first = removePanes(node.first, closing);
  const second = removePanes(node.second, closing);
  if (!first || !second) return first ?? second;
  return first === node.first && second === node.second ? node : { ...node, first, second };
}

export function closeTerminalPanes(state: TerminalWorkspaceState, ids: number[]): TerminalWorkspaceState {
  if (!ids.length) return state;
  const closing = new Set(ids);
  const tabs = state.tabs.flatMap(tab => {
    const layout = removePanes(tab.layout, closing);
    if (!layout) return [];
    if (layout === tab.layout) return [tab];
    return [{
      ...tab,
      layout,
      activePaneId: closing.has(tab.activePaneId) ? paneIds(layout)[0] : tab.activePaneId,
      maximizedPaneId: 'paneId' in layout || (tab.maximizedPaneId !== undefined && closing.has(tab.maximizedPaneId))
        ? undefined : tab.maximizedPaneId,
    }];
  });
  let activeTabId = state.activeTabId;
  if (activeTabId !== undefined && !tabs.some(tab => tab.id === activeTabId)) {
    const index = state.tabs.findIndex(tab => tab.id === activeTabId);
    const openIds = new Set(tabs.map(tab => tab.id));
    const adjacent = state.tabs.slice(index + 1).find(tab => openIds.has(tab.id))
      ?? state.tabs.slice(0, index).reverse().find(tab => openIds.has(tab.id));
    activeTabId = adjacent?.id;
  }
  return { tabs, panes: state.panes.filter(pane => !closing.has(pane.id)), activeTabId };
}

export interface PaneBounds { x: number; y: number; width: number; height: number }
type Divider = { id: number; direction: SplitDirection; ratio: number; bounds: PaneBounds };

export function terminalLayout(tab?: TerminalTab) {
  const panes = new Map<number, PaneBounds>();
  const dividers: Divider[] = [];
  const full = { x: 0, y: 0, width: 100, height: 100 };

  function place(node: LayoutNode, bounds: PaneBounds) {
    if ('paneId' in node) {
      panes.set(node.paneId, bounds);
      return;
    }
    const { id, direction, ratio } = node;
    dividers.push({ id, direction, ratio, bounds });
    if (direction === 'horizontal') {
      const width = bounds.width * ratio;
      place(node.first, { ...bounds, width });
      place(node.second, { ...bounds, x: bounds.x + width, width: bounds.width - width });
    } else {
      const height = bounds.height * ratio;
      place(node.first, { ...bounds, height });
      place(node.second, { ...bounds, y: bounds.y + height, height: bounds.height - height });
    }
  }

  if (tab) place(tab.layout, full);
  if (tab?.maximizedPaneId !== undefined) {
    panes.set(tab.maximizedPaneId, full);
    return { panes, dividers: [] };
  }
  return { panes, dividers };
}
