import type { DraftLike, RightTab, RightTabKind } from '../utils/multiHost.js';
import { sanitizeNotifSeqs } from './missedNotifications.js';

/**
 * Where the user was when the app closed: the open thread, the panels and
 * their sizes, and the choices made on the "new thread" screen. Restored on
 * the next start so the app reopens where it was left.
 */
export interface PersistedUiState {
  v: 1;
  activeHostId: string;
  activeSessionId: string | null;
  viewMode: 'thread' | 'draft' | 'usage' | 'schedules';
  sidebarOpen: boolean;
  infoCardOpen: boolean;
  terminalDrawerOpen: boolean;
  rightPanelOpen: boolean;
  rightPanelMaximized: boolean;
  rightTabs: RightTab[];
  activeRightTabId: string | null;
  rightWidth: number;
  termHeight: number;
  /** Host, folder, agent, model and mode last chosen for a new thread. */
  draft: (DraftLike & { projectId?: string }) | null;
  /** The highest notification number seen from each host, to show what was missed while away. */
  notifSeq?: Record<string, number>;
}

export const DEFAULT_RIGHT_WIDTH = 500;
export const DEFAULT_TERM_HEIGHT = 250;

const TAB_KINDS: RightTabKind[] = ['diff', 'files', 'side', 'artifacts', 'activity', 'notes', 'pr', 'git', 'terminal', 'browser'];
const VIEW_MODES = ['thread', 'draft', 'usage', 'schedules'] as const;
const DIFF_SCOPES = ['uncommitted', 'latest', 'turn', 'session', 'branch', 'staged'] as const;
const MAX_TABS = 12;

const str = (v: unknown, max = 4096): string => (typeof v === 'string' ? v.slice(0, max) : '');
const bool = (v: unknown, fallback: boolean): boolean => (typeof v === 'boolean' ? v : fallback);
const num = (v: unknown, fallback: number, min: number, max: number): number => {
  const n = typeof v === 'number' && Number.isFinite(v) ? v : fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
};

function sanitizeTab(raw: unknown): RightTab | null {
  if (!raw || typeof raw !== 'object') return null;
  const r = raw as Record<string, unknown>;
  const kind = r.kind as RightTabKind;
  const id = str(r.id, 200);
  if (!id || !TAB_KINDS.includes(kind)) return null;
  const tab: RightTab = { id, kind, title: str(r.title, 200) || kind };
  if (typeof r.hostId === 'string') tab.hostId = str(r.hostId, 200);
  if (DIFF_SCOPES.includes(r.diffScope as (typeof DIFF_SCOPES)[number])) {
    tab.diffScope = r.diffScope as RightTab['diffScope'];
  }
  if (typeof r.turnIndex === 'number' && Number.isFinite(r.turnIndex)) tab.turnIndex = r.turnIndex;
  if (typeof r.filePath === 'string') tab.filePath = str(r.filePath);
  if (typeof r.openFilePath === 'string') tab.openFilePath = str(r.openFilePath);
  if (typeof r.browserUrl === 'string') tab.browserUrl = str(r.browserUrl);
  if (typeof r.termId === 'string') tab.termId = str(r.termId, 200);
  return tab;
}

function sanitizeDraft(raw: unknown): PersistedUiState['draft'] {
  if (!raw || typeof raw !== 'object') return null;
  const r = raw as Record<string, unknown>;
  const hostId = str(r.hostId, 200);
  if (!hostId) return null;
  return {
    hostId,
    projectId: typeof r.projectId === 'string' && r.projectId ? str(r.projectId, 200) : undefined,
    cwd: str(r.cwd),
    agent: str(r.agent, 100),
    model: str(r.model, 300),
    mode: str(r.mode, 100),
    thought: str(r.thought, 40),
    skipPermissions: bool(r.skipPermissions, false),
    useWorktree: bool(r.useWorktree, false),
    baseBranch: str(r.baseBranch, 300),
    // A branch name belongs to one thread; never carry it into the next one.
    branchName: '',
  };
}

/** Turns whatever is on disk into a usable state, or null when there is nothing worth restoring. */
export function sanitizeUiState(raw: unknown): PersistedUiState | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  if (r.v !== 1) return null;
  const tabs = (Array.isArray(r.rightTabs) ? r.rightTabs : [])
    .map(sanitizeTab)
    .filter((t): t is RightTab => t !== null)
    .slice(0, MAX_TABS);
  const activeRightTabId = str(r.activeRightTabId, 200);
  const viewMode = VIEW_MODES.includes(r.viewMode as (typeof VIEW_MODES)[number])
    ? (r.viewMode as PersistedUiState['viewMode'])
    : 'draft';
  const activeSessionId = str(r.activeSessionId, 200) || null;
  return {
    v: 1,
    activeHostId: str(r.activeHostId, 200),
    activeSessionId,
    viewMode: viewMode === 'thread' && !activeSessionId ? 'draft' : viewMode,
    sidebarOpen: bool(r.sidebarOpen, true),
    infoCardOpen: bool(r.infoCardOpen, true),
    terminalDrawerOpen: bool(r.terminalDrawerOpen, false),
    rightPanelOpen: bool(r.rightPanelOpen, false) && tabs.length > 0,
    rightPanelMaximized: bool(r.rightPanelMaximized, false) && tabs.length > 0,
    rightTabs: tabs,
    activeRightTabId: tabs.some((t) => t.id === activeRightTabId) ? activeRightTabId : (tabs[tabs.length - 1]?.id ?? null),
    rightWidth: num(r.rightWidth, DEFAULT_RIGHT_WIDTH, 320, 2400),
    termHeight: num(r.termHeight, DEFAULT_TERM_HEIGHT, 140, 1600),
    draft: sanitizeDraft(r.draft),
    notifSeq: sanitizeNotifSeqs(r.notifSeq),
  };
}

const LS_UI = 'agentc.desktop.ui.v1';

export async function loadUiState(): Promise<PersistedUiState | null> {
  try {
    if (typeof window !== 'undefined' && window.agentcDesktop) {
      return sanitizeUiState(await window.agentcDesktop.loadUiState());
    }
    if (typeof localStorage !== 'undefined') {
      return sanitizeUiState(JSON.parse(localStorage.getItem(LS_UI) || 'null'));
    }
  } catch {
    // unreadable state is the same as none
  }
  return null;
}

export function saveUiState(state: PersistedUiState, sync = false): void {
  try {
    const doc = state as unknown as Record<string, unknown>;
    if (typeof window !== 'undefined' && window.agentcDesktop) {
      if (sync) window.agentcDesktop.saveUiStateSync(doc);
      else void window.agentcDesktop.saveUiState(doc);
    } else if (typeof localStorage !== 'undefined') {
      localStorage.setItem(LS_UI, JSON.stringify(doc));
    }
  } catch {
    // losing layout memory is never worth an error on screen
  }
}
