import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import {
  applyOps,
  applySnapshot,
  emptyTranscript,
  HostSupervisor,
  pairWithLink,
  type CallOptions,
  type TranscriptState,
} from '@agentc/client-core';
import type {
  AgentProfile,
  AsideItem,
  ClaudeSetupTokenEvent,
  CustomModel,
  DaemonInfo,
  DesktopInfo,
  Device,
  HostConnectionState,
  Notification,
  PairedHostCredentials,
  Project,
  Proposal,
  ProviderConfig,
  ProviderModelsResult,
  ScheduleRunRecord,
  ScheduledTask,
  SessionDetail,
  SessionSummary,
  TerminalInfo,
  TranscriptItem,
  TranscriptOp,
} from '@agentc/protocol';
import type { DetectedEditor, LocalDaemonStatus } from '../types/desktop.js';
import { buildProviderUpsertPayload } from '../utils/codexModels.js';
import { clientPlatform, isMacPlatform } from '../utils/platform.js';
import {
  clearWorkspacePinnedTabs,
  computeDraftForHostSwitch,
  upsertRightTab,
  type RightTab,
  type RightTabKind,
} from '../utils/multiHost.js';

export type { RightTab, RightTabKind };
import { allowsDesktopNotification, type SessionNoteRecord } from '../utils/sessionHelpers.js';
import { savedFollowUp, type FollowUp } from '../utils/followUp.js';
import { draftKeyFor, draftStore, NEW_THREAD_DRAFT_KEY, threadDraftKey, type DraftChip } from './draftStore.js';
import { makeOrigin, TextSync } from './textSync.js';
import { liveKey, liveStore, normalizeLive } from './liveStore.js';
import { pickMissed } from './missedNotifications.js';
import { applyTheme } from './themes.js';
import {
  DEFAULT_RIGHT_WIDTH,
  DEFAULT_TERM_HEIGHT,
  loadUiState,
  saveUiState,
  type PersistedUiState,
} from './uiState.js';

export interface ClientSettings {
  themeId: string;
  diffPalette: 'red-green' | 'blue-orange';
  diffViewMode: 'stacked' | 'split';
  diffWrap: boolean;
  diffIgnoreWhitespace: boolean;
  diffHideTests: boolean;
  toolVerbosity: 'showAll' | 'hideSuccessful' | 'hideAll' | 'zen';
  sendShortcut: 'enter' | 'mod-enter';
  /** A message sent while the agent works: steered into the turn, queued after it, or each agent's default. */
  followUp: FollowUp;
  showWorkingShelf: boolean;
  groupByProject: boolean;
  notificationsEnabled: boolean;
  notifyOnInput: boolean;
  notifyOnDone: boolean;
  notifyOnHalted: boolean;
  notifyOnProgress: boolean;
  expandToolCalls: boolean;
  agyAutoAllowReads: boolean;
  claudeAutoResume: boolean;
  sidebarWidth: number;
  closeToTray: boolean;
  renderMath: boolean;
  chatMaxWidth: number;
  fontSize: number;
  customCss: string;
  favoriteModels: string[];
  customModelsByScope: Record<string, CustomModel[]>;
  favoriteEditor: string;
  keybindings: Record<string, string>;
  /** Look for a newer version of the app now and then. */
  autoUpdateCheck: boolean;
  /**
   * Show the developer workbench: source control, pull requests and issues, threads in a new worktree, the
   * browser preview and "open in my editor". Off unless switched on: without it the app is a companion for
   * agents, and those are a different tool.
   */
  advancedWorkbench: boolean;
}

export const DEFAULT_SETTINGS: ClientSettings = {
  themeId: 'obsidian',
  diffPalette: 'red-green',
  diffViewMode: 'stacked',
  diffWrap: true,
  diffIgnoreWhitespace: false,
  diffHideTests: false,
  toolVerbosity: 'showAll',
  sendShortcut: 'enter',
  followUp: 'agent',
  showWorkingShelf: true,
  groupByProject: false,
  notificationsEnabled: true,
  notifyOnInput: true,
  notifyOnDone: true,
  notifyOnHalted: true,
  notifyOnProgress: false,
  expandToolCalls: false,
  agyAutoAllowReads: false,
  claudeAutoResume: false,
  sidebarWidth: 276,
  closeToTray: false,
  renderMath: true,
  chatMaxWidth: 860,
  fontSize: 13.5,
  customCss: '',
  favoriteModels: [],
  customModelsByScope: {},
  favoriteEditor: 'code',
  keybindings: {},
  autoUpdateCheck: true,
  advancedWorkbench: false,
};

export interface HostRuntime {
  creds: PairedHostCredentials;
  state: HostConnectionState;
  error?: string;
  /** While not connected: attempts made, when the next one starts (epoch ms, 0 = now or none), since when it is down. */
  attempt?: number;
  retryAt?: number;
  downSince?: number;
  info?: DaemonInfo;
  agents: AgentProfile[];
  projects: Project[];
  sessions: SessionSummary[];
  terminals: TerminalInfo[];
  devices: Device[];
  schedules: { tasks: ScheduledTask[]; runs: ScheduleRunRecord[] };
}

/** Quoted context attached to an unsent message. Stored per thread in the draft store. */
export type ComposerContextChip = DraftChip;

export interface ToastNotice {
  id: string;
  text: string;
  level: 'info' | 'success' | 'error';
  undoLabel?: string;
  onUndo?: () => void;
}

export interface DraftConfig {
  hostId: string;
  projectId?: string;
  cwd: string;
  agent: string;
  model: string;
  mode: string;
  thought: string;
  skipPermissions: boolean;
  useWorktree: boolean;
  baseBranch: string;
  branchName: string;
}

export type MainViewMode = 'thread' | 'draft' | 'usage' | 'schedules' | 'desktop';

export function threadKey(hostId: string, sessionId: string): string {
  return `${hostId}:${sessionId}`;
}

export function providerCatalogKey(hostId: string, provider: string): string {
  return `${hostId}:${provider}`;
}

export function customModelsScopeKey(hostId: string, provider: string): string {
  return `${hostId}:${provider.trim() || 'codex'}`;
}

function pruneHostPrefixMap<T>(prev: Record<string, T>, hostId: string): Record<string, T> {
  const prefix = `${hostId}:`;
  let changed = false;
  const next: Record<string, T> = {};
  for (const [k, v] of Object.entries(prev)) {
    if (k.startsWith(prefix)) {
      changed = true;
    } else {
      next[k] = v;
    }
  }
  return changed ? next : prev;
}

interface AppContextValue {
  hosts: Record<string, HostRuntime>;
  hostList: HostRuntime[];
  localDaemon: LocalDaemonStatus | null;
  editors: DetectedEditor[];
  settings: ClientSettings;
  updateSettings: (patch: Partial<ClientSettings>) => void;
  resetSettings: () => void;

  // Provider catalog & custom models
  providerCatalogs: Record<string, ProviderModelsResult>;
  loadProviderModels: (hostId: string, provider: string, refresh?: boolean) => Promise<ProviderModelsResult | null>;
  refreshHostInfo: (hostId: string) => Promise<DaemonInfo | null>;
  /**
   * Changes settings kept on a computer (`daemon.config.set`). Shown at once in `hosts[hostId].info.config`, then as
   * the computer has them after the change; when the change fails, the computer's settings are read again and the
   * error is passed on.
   */
  setHostConfig: (hostId: string, patch: Record<string, unknown>) => Promise<void>;
  saveCustomModelSlug: (hostId: string, provider: string, model: CustomModel) => Promise<void>;
  removeCustomModelSlug: (hostId: string, provider: string, slug: string) => Promise<void>;

  // Navigation & layout
  viewMode: MainViewMode;
  setViewMode: (m: MainViewMode) => void;
  /** The computer whose graphical desktop is shown (view mode "desktop"). */
  desktopHostId: string;
  /** What each computer last said about its desktop by itself (somebody looks, it was locked or unlocked). */
  desktopNews: Record<string, DesktopInfo>;
  /** Shows the desktop of a computer in place of the thread. */
  openDesktop: (hostId: string) => void;
  /** Back from the desktop to the thread that was open. */
  closeDesktop: () => void;
  activeHostId: string;
  setActiveHostId: (id: string) => void;
  activeSessionId: string | null;
  selectSession: (hostId: string, sessionId: string) => void;
  openDraft: (partial?: Partial<DraftConfig>) => void;
  draft: DraftConfig;
  setDraft: React.Dispatch<React.SetStateAction<DraftConfig>>;

  // Modals & layout panels
  sidebarOpen: boolean;
  setSidebarOpen: React.Dispatch<React.SetStateAction<boolean>>;
  infoCardOpen: boolean;
  setInfoCardOpen: React.Dispatch<React.SetStateAction<boolean>>;
  terminalDrawerOpen: boolean;
  setTerminalDrawerOpen: React.Dispatch<React.SetStateAction<boolean>>;
  rightPanelOpen: boolean;
  setRightPanelOpen: React.Dispatch<React.SetStateAction<boolean>>;
  rightPanelMaximized: boolean;
  setRightPanelMaximized: React.Dispatch<React.SetStateAction<boolean>>;
  rightTabs: RightTab[];
  rightTabFocusSeq: number;
  activeRightTabId: string | null;
  setActiveRightTabId: (id: string | null) => void;
  openRightTab: (tab: Omit<RightTab, 'id'> & { id?: string }) => void;
  closeRightTab: (id: string) => void;
  reopenClosedTab: () => void;
  /** Whether a tab was closed that "Reopen closed tab" could bring back. */
  hasClosedTab: () => boolean;

  pairModalOpen: boolean;
  setPairModalOpen: (v: boolean) => void;
  /** The thread whose share dialog is open (components/shell/ShareDialog). */
  shareFor: { hostId: string; sessionId: string } | null;
  setShareFor: (v: { hostId: string; sessionId: string } | null) => void;
  /** Whether a computer's daemon says it can do something (a name from its capabilities). */
  hostCan: (hostId: string, capability: string) => boolean;
  addProjectModalOpen: boolean;
  setAddProjectModalOpen: (v: boolean) => void;
  settingsModalOpen: boolean;
  setSettingsModalOpen: (v: boolean) => void;
  settingsInitialTab: string;
  openSettingsTab: (tab: string) => void;
  commandPaletteOpen: boolean;
  setCommandPaletteOpen: React.Dispatch<React.SetStateAction<boolean>>;

  // Active thread state
  activeHost: HostRuntime | null;
  activeSession: SessionSummary | null;
  activeDetail: SessionDetail | null;
  activeTranscript: TranscriptState;
  /** The host has sent the open thread's messages (an empty `activeTranscript` before that is not an empty thread). */
  activeTranscriptLoaded: boolean;
  /** Why the open thread's messages could not be loaded, while connected; '' otherwise. */
  activeTranscriptError: string;
  activeAsides: AsideItem[];
  allSessions: Array<SessionSummary & { hostId: string; hostName: string }>;
  allProjects: Array<Project & { hostId: string; hostName: string }>;

  // Client-side session notes & quick navigation signals
  sessionNotes: Record<string, SessionNoteRecord>;
  /** Hands what was typed in a thread (its unsent message, its notes) to its computer now, and waits for that. */
  settleThreadText: (hostId: string, sessionId: string) => Promise<void>;
  setSessionNote: (hostId: string, sessionId: string, text: string) => void;
  switchToPreviousThread: () => void;
  jumpToLastNotifiedThread: () => void;
  terminalCycleSignal: { delta: number; seq: number };
  cycleTerminal: (delta: number) => void;

  // Composer bridge
  /** Adds quoted context to the unsent message of whatever is on screen: a thread, or the new-thread screen. */
  addComposerChip: (chip: Omit<ComposerContextChip, 'id'>) => void;
  composerPrefill: string;
  setComposerPrefill: (s: string) => void;

  // Panel sizes, remembered between runs
  rightWidth: number;
  setRightWidth: React.Dispatch<React.SetStateAction<number>>;
  termHeight: number;
  setTermHeight: React.Dispatch<React.SetStateAction<number>>;
  /** Ctrl+W: closes the active right-panel tab, or hides the terminal drawer when there is none. */
  closeActiveTabOrDrawer: () => void;

  // Thread actions shared by the sidebar, title bar, thread header and slash commands
  renameSession: (hostId: string, sessionId: string, title: string) => Promise<boolean>;
  exportSession: (hostId: string, sessionId: string, title: string) => Promise<void>;

  // Toast & Undo
  toasts: ToastNotice[];
  pushToast: (t: Omit<ToastNotice, 'id'>) => void;
  dismissToast: (id: string) => void;
  triggerUndo: () => void;

  // RPC & Host Actions
  /**
   * Calls the host. A call made while the connection is down fails at once, unless `opts.waitForConnectionMs`
   * says how long it may wait for the connection to come back.
   */
  callHost: <T = unknown>(hostId: string, method: string, params?: unknown, timeoutMs?: number, opts?: CallOptions) => Promise<T>;
  /** Resolves when the host is connected; rejects after `timeoutMs` or when `signal` aborts. */
  waitForHost: (hostId: string, timeoutMs: number, signal?: AbortSignal) => Promise<void>;
  pairHostByLink: (rawLink: string, isLocal?: boolean) => Promise<PairedHostCredentials>;
  pairLocalHost: () => Promise<PairedHostCredentials>;
  refreshLocalDaemon: () => Promise<LocalDaemonStatus | null>;
  removeHost: (hostId: string) => Promise<void>;
  reconnectHost: (hostId: string) => void;
  renameHost: (hostId: string, name: string) => Promise<void>;
  refreshHostSessions: (hostId: string, force?: boolean) => Promise<void>;
  upsertHostTerminal: (hostId: string, term: TerminalInfo) => void;
  refreshHostTerminals: (hostId: string) => Promise<TerminalInfo[]>;
  /** Reads the host's scheduled tasks and their runs again into `hosts[hostId].schedules`; rejects when it cannot. */
  refreshHostSchedules: (hostId: string) => Promise<void>;
  subscribeSession: (hostId: string, sessionId: string) => Promise<void>;
}

/**
 * Exported for the page a share link opens (src/share), which shows a thread with the app's own components
 * around a store of its own that can do next to nothing.
 */
export const AppContext = createContext<AppContextValue | null>(null);

const LS_HOSTS = 'agentc.desktop.hosts.v1';
const LS_SETTINGS = 'agentc.desktop.settings.v1';
const LS_NOTES = 'agentc.desktop.notes.v1';
const LS_ORIGIN = 'agentc.desktop.origin.v1';

/** The capabilities of a daemon that keeps unsent messages and notes for all the user's devices. */
export const CAP_DRAFTS_SYNC = 'drafts.sync';
export const CAP_NOTES_SYNC = 'notes.sync';

/** The name this app goes by with the daemons, made up once (state/textSync.ts). */
function appOrigin(): string {
  try {
    const saved = localStorage.getItem(LS_ORIGIN);
    if (saved) return saved;
    const made = makeOrigin('desktop');
    localStorage.setItem(LS_ORIGIN, made);
    return made;
  } catch {
    return makeOrigin('desktop');
  }
}

async function loadSavedHosts(): Promise<PairedHostCredentials[]> {
  if (window.agentcDesktop) {
    return window.agentcDesktop.loadHosts();
  }
  try {
    return JSON.parse(localStorage.getItem(LS_HOSTS) || '[]') as PairedHostCredentials[];
  } catch {
    return [];
  }
}

async function persistHosts(hosts: PairedHostCredentials[]): Promise<void> {
  if (window.agentcDesktop) {
    await window.agentcDesktop.saveHosts(hosts);
  } else {
    localStorage.setItem(LS_HOSTS, JSON.stringify(hosts));
  }
}

async function loadSavedSettings(): Promise<Partial<ClientSettings>> {
  if (window.agentcDesktop) {
    return (await window.agentcDesktop.loadSettings()) as Partial<ClientSettings>;
  }
  try {
    return JSON.parse(localStorage.getItem(LS_SETTINGS) || '{}') as Partial<ClientSettings>;
  } catch {
    return {};
  }
}

async function persistSettings(s: ClientSettings): Promise<void> {
  if (window.agentcDesktop) {
    await window.agentcDesktop.saveSettings(s as unknown as Record<string, unknown>);
  } else {
    localStorage.setItem(LS_SETTINGS, JSON.stringify(s));
  }
}

async function loadSavedNotes(): Promise<Record<string, SessionNoteRecord>> {
  try {
    const raw = window.agentcDesktop
      ? await window.agentcDesktop.loadNotes()
      : (JSON.parse(localStorage.getItem(LS_NOTES) || '{}') as Record<string, unknown>);
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
    const out: Record<string, SessionNoteRecord> = {};
    for (const [k, v] of Object.entries(raw)) {
      if (v && typeof v === 'object' && typeof (v as { text?: unknown }).text === 'string') {
        const text = (v as { text: string }).text;
        if (text.trim()) {
          const synced = (v as { synced?: unknown }).synced;
          out[k] = {
            text,
            updatedAt: Number((v as { updatedAt?: unknown }).updatedAt) || 0,
            ...(typeof synced === 'string' ? { synced } : {}),
          };
        }
      }
    }
    return out;
  } catch {
    return {};
  }
}

async function persistNotes(notes: Record<string, SessionNoteRecord>): Promise<void> {
  if (window.agentcDesktop) {
    await window.agentcDesktop.saveNotes(notes as unknown as Record<string, unknown>);
  } else {
    localStorage.setItem(LS_NOTES, JSON.stringify(notes));
  }
}

export const AppProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const supervisorsRef = useRef<Map<string, HostSupervisor>>(new Map());
  const [hosts, setHosts] = useState<Record<string, HostRuntime>>({});
  const hostsRef = useRef(hosts);
  hostsRef.current = hosts;

  const [localDaemon, setLocalDaemon] = useState<LocalDaemonStatus | null>(null);
  const [editors, setEditors] = useState<DetectedEditor[]>([]);
  const [settings, setSettings] = useState<ClientSettings>(DEFAULT_SETTINGS);
  const [providerCatalogs, setProviderCatalogs] = useState<Record<string, ProviderModelsResult>>({});
  const catalogInFlightRef = useRef<Map<string, Promise<ProviderModelsResult | null>>>(new Map());

  const [viewMode, setViewMode] = useState<MainViewMode>('draft');
  const [desktopHostId, setDesktopHostId] = useState('');
  const [desktopNews, setDesktopNews] = useState<Record<string, DesktopInfo>>({});
  const [activeHostId, setActiveHostIdState] = useState<string>('');
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [draft, setDraft] = useState<DraftConfig>({
    hostId: '',
    cwd: '',
    agent: '',
    model: '',
    mode: 'supervised',
    thought: 'medium',
    skipPermissions: false,
    useWorktree: false,
    baseBranch: '',
    branchName: '',
  });
  const draftRef = useRef(draft);
  draftRef.current = draft;

  const [transcripts, setTranscripts] = useState<Record<string, TranscriptState>>({});
  const transcriptsRef = useRef(transcripts);
  transcriptsRef.current = transcripts;
  // Threads whose messages the host refused to send (by thread key), until the next attempt.
  const [transcriptErrors, setTranscriptErrors] = useState<Record<string, string>>({});
  const clearTranscriptError = useCallback((key: string) => {
    setTranscriptErrors((prev) => {
      if (!(key in prev)) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  }, []);

  const [details, setDetails] = useState<Record<string, SessionDetail>>({});
  const [asidesMap, setAsidesMap] = useState<Record<string, AsideItem[]>>({});
  const [sessionNotes, setSessionNotes] = useState<Record<string, SessionNoteRecord>>({});
  // The drafts and notes saved on this device have been read: only then is anything compared with a computer.
  const [storesLoaded, setStoresLoaded] = useState(false);
  const recentThreadsRef = useRef<Array<{ hostId: string; sessionId: string }>>([]);
  const lastNotifiedRef = useRef<{ hostId: string; sessionId: string } | null>(null);
  // The highest notification number seen from each host (saved with the layout), so that what was raised
  // while this app was disconnected or closed can be asked for on connecting.
  const notifSeqRef = useRef<Record<string, number>>({});
  const notifSeqSaveRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [terminalCycleSignal, setTerminalCycleSignal] = useState<{ delta: number; seq: number }>({
    delta: 0,
    seq: 0,
  });

  // Layout state
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [infoCardOpen, setInfoCardOpen] = useState(true);
  const [terminalDrawerOpen, setTerminalDrawerOpen] = useState(false);
  const [rightPanelOpen, setRightPanelOpen] = useState(false);
  const [rightPanelMaximized, setRightPanelMaximized] = useState(false);
  const [rightWidth, setRightWidth] = useState(DEFAULT_RIGHT_WIDTH);
  const [termHeight, setTermHeight] = useState(DEFAULT_TERM_HEIGHT);
  // False until saved state has been read, so the defaults above never overwrite it on disk.
  const [uiRestored, setUiRestored] = useState(false);
  // A thread reopened from the previous run: dropped again if its host says it no longer exists.
  const pendingRestoreRef = useRef<{ hostId: string; sessionId: string } | null>(null);
  const [rightTabs, setRightTabs] = useState<RightTab[]>([]);
  const rightTabsRef = useRef(rightTabs);
  rightTabsRef.current = rightTabs;
  const [rightTabFocusSeq, setRightTabFocusSeq] = useState(0);
  const [activeRightTabId, setActiveRightTabId] = useState<string | null>(null);
  const activeRightTabIdRef = useRef(activeRightTabId);
  activeRightTabIdRef.current = activeRightTabId;
  const closedTabsRef = useRef<RightTab[]>([]);

  const [pairModalOpen, setPairModalOpen] = useState(false);
  const [shareFor, setShareFor] = useState<{ hostId: string; sessionId: string } | null>(null);
  const hostCan = useCallback(
    (hostId: string, capability: string) => (hostsRef.current[hostId]?.info?.capabilities ?? []).includes(capability),
    [],
  );
  const [addProjectModalOpen, setAddProjectModalOpen] = useState(false);
  const [settingsModalOpen, setSettingsModalOpen] = useState(false);
  const [settingsInitialTab, setSettingsInitialTab] = useState('general');
  const [commandPaletteOpen, setCommandPaletteOpen] = useState(false);

  const [composerPrefill, setComposerPrefill] = useState('');
  const [toasts, setToasts] = useState<ToastNotice[]>([]);
  const lastUndoRef = useRef<{ fn: () => void; expiresAt: number } | null>(null);

  const pushToast = useCallback((t: Omit<ToastNotice, 'id'>) => {
    const id = `toast-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    if (t.onUndo) {
      lastUndoRef.current = { fn: t.onUndo, expiresAt: Date.now() + 5_500 };
    }
    setToasts((prev) => [...prev.slice(-4), { ...t, id }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((x) => x.id !== id));
    }, t.onUndo ? 5_200 : 3_800);
  }, []);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((x) => x.id !== id));
  }, []);

  const triggerUndo = useCallback(() => {
    const u = lastUndoRef.current;
    if (u && Date.now() <= u.expiresAt) {
      lastUndoRef.current = null;
      u.fn();
    }
  }, []);

  const openDesktop = useCallback((hostId: string) => {
    if (!hostId) return;
    setDesktopHostId(hostId);
    setViewMode('desktop');
  }, []);
  const closeDesktop = useCallback(() => {
    setViewMode(activeSessionRef.current ? 'thread' : 'draft');
  }, []);

  const openSettingsTab = useCallback((tab: string) => {
    setSettingsInitialTab(tab);
    setSettingsModalOpen(true);
  }, []);

  const updateSettings = useCallback((patch: Partial<ClientSettings>) => {
    setSettings((prev) => {
      const next = { ...prev, ...patch };
      void persistSettings(next);
      return next;
    });
  }, []);

  const resetSettings = useCallback(() => {
    setSettings(DEFAULT_SETTINGS);
    void persistSettings(DEFAULT_SETTINGS);
  }, []);

  // Apply theme & font size live
  useEffect(() => {
    applyTheme(settings.themeId, settings.diffPalette, settings.customCss);
    document.documentElement.style.fontSize = `${settings.fontSize}px`;
  }, [settings.themeId, settings.diffPalette, settings.customCss, settings.fontSize]);

  const viewModeRef = useRef(viewMode);
  viewModeRef.current = viewMode;
  const activeHostRef = useRef(activeHostId);
  activeHostRef.current = activeHostId;
  const activeSessionRef = useRef(activeSessionId);
  activeSessionRef.current = activeSessionId;
  const settingsRef = useRef(settings);
  settingsRef.current = settings;

  const applyWorkspaceTabReset = useCallback((nextHostId: string) => {
    const prev = rightTabsRef.current;
    const next = clearWorkspacePinnedTabs(prev, nextHostId);
    if (next !== prev) {
      rightTabsRef.current = next;
      setRightTabs(next);
    }
  }, []);

  const setActiveHostId = useCallback(
    (nextHostId: string) => {
      setActiveHostIdState(nextHostId);
      activeHostRef.current = nextHostId;
      applyWorkspaceTabReset(nextHostId);
      const targetHost = hostsRef.current[nextHostId];
      const curSessId = activeSessionRef.current;
      if (curSessId && (!targetHost || !targetHost.sessions.some((s) => s.id === curSessId))) {
        setActiveSessionId(null);
        activeSessionRef.current = null;
        setViewMode((m) => (m === 'thread' ? 'draft' : m));
      }
      setDraft((prev) => computeDraftForHostSwitch(prev, nextHostId, hostsRef.current));
    },
    [applyWorkspaceTabReset],
  );

  const callHost = useCallback(
    async <T = unknown,>(hostId: string, method: string, params?: unknown, timeoutMs?: number, opts?: CallOptions): Promise<T> => {
      const sup = supervisorsRef.current.get(hostId);
      if (!sup) throw new Error(`Unknown host ${hostId}`);
      return sup.call<T>(method, params, timeoutMs, opts);
    },
    [],
  );

  const waitForHost = useCallback(async (hostId: string, timeoutMs: number, signal?: AbortSignal): Promise<void> => {
    const sup = supervisorsRef.current.get(hostId);
    if (!sup) throw new Error(`Unknown host ${hostId}`);
    return sup.whenConnected(timeoutMs, signal);
  }, []);

  // ---- what the user writes for themselves in a thread, the same on all their devices ----
  // The unsent message and the notes of a thread are kept by its computer and shown by every app (textSync.ts).
  const sessionNotesRef = useRef<Record<string, SessionNoteRecord>>({});
  const writeNotes = useCallback((next: Record<string, SessionNoteRecord>) => {
    sessionNotesRef.current = next;
    setSessionNotes(next);
    void persistNotes(next);
  }, []);
  const sync = useMemo(() => {
    const origin = appOrigin();
    const drafts = new TextSync({
      canSync: (hostId) => hostCan(hostId, CAP_DRAFTS_SYNC),
      push: (hostId, sessionId, text) => callHost(hostId, 'session.draft.set', { id: sessionId, draft: text, origin }),
      read: (hostId, sessionId) => {
        const key = threadDraftKey(hostId, sessionId);
        const d = draftStore.get(key);
        return { text: d.text, editedAt: d.updatedAt, synced: draftStore.getSynced(key) };
      },
      replace: (hostId, sessionId, text) => draftStore.setText(threadDraftKey(hostId, sessionId), text),
      agreed: (hostId, sessionId, text) => draftStore.setSynced(threadDraftKey(hostId, sessionId), text),
    });
    const notes = new TextSync(
      {
        canSync: (hostId) => hostCan(hostId, CAP_NOTES_SYNC),
        push: (hostId, sessionId, text) => callHost(hostId, 'session.note.set', { id: sessionId, note: text, origin }),
        read: (hostId, sessionId) => {
          const r = sessionNotesRef.current[threadKey(hostId, sessionId)];
          return { text: r?.text ?? '', editedAt: r?.updatedAt ?? 0, synced: r?.synced };
        },
        replace: (hostId, sessionId, text) => {
          const key = threadKey(hostId, sessionId);
          const next = { ...sessionNotesRef.current };
          if (text.trim()) next[key] = { text, updatedAt: Date.now(), synced: text };
          else delete next[key];
          writeNotes(next);
        },
        agreed: (hostId, sessionId, text) => {
          const key = threadKey(hostId, sessionId);
          const cur = sessionNotesRef.current[key];
          // (Notes that are empty are not kept at all: there is nothing to remember about them.)
          if (!cur || cur.synced === text) return;
          writeNotes({ ...sessionNotesRef.current, [key]: { ...cur, synced: text } });
        },
      },
      800,
    );
    return { drafts, notes };
  }, [callHost, hostCan, writeNotes]);

  // Every change to a thread's unsent text, whoever made it, is looked at: typed here, it goes to the computer.
  useEffect(() => {
    draftStore.onTextChange = (key) => {
      if (key === NEW_THREAD_DRAFT_KEY) return;
      const i = key.indexOf(':');
      if (i > 0) sync.drafts.edited(key.slice(0, i), key.slice(i + 1));
    };
    return () => {
      draftStore.onTextChange = null;
    };
  }, [sync]);

  // What each computer has, as it says it: with its list of threads, and whenever a thread changes.
  const syncSeenRef = useRef<Map<string, string>>(new Map());
  useEffect(() => {
    if (!storesLoaded) return;
    const seen = syncSeenRef.current;
    for (const h of Object.values(hosts)) {
      const hostId = h.creds.id;
      if (h.state !== 'connected') continue;
      const canDrafts = hostCan(hostId, CAP_DRAFTS_SYNC);
      const canNotes = hostCan(hostId, CAP_NOTES_SYNC);
      if (!canDrafts && !canNotes) continue;
      for (const s of h.sessions) {
        const key = threadKey(hostId, s.id);
        if (canDrafts) {
          const mark = `${s.draftAt ?? 0}\u0000${s.draft ?? ''}`;
          if (seen.get(`d${key}`) !== mark) {
            seen.set(`d${key}`, mark);
            sync.drafts.remote(hostId, s.id, s.draft ?? '', s.draftAt ?? 0);
          }
        }
        if (canNotes) {
          const mark = `${s.noteAt ?? 0}\u0000${s.note ?? ''}`;
          if (seen.get(`n${key}`) !== mark) {
            seen.set(`n${key}`, mark);
            sync.notes.remote(hostId, s.id, s.note ?? '', s.noteAt ?? 0);
          }
        }
      }
    }
  }, [hosts, hostCan, sync, storesLoaded]);
  // A computer that was out of reach is compared with afresh when it is back.
  useEffect(() => {
    const seen = syncSeenRef.current;
    for (const h of Object.values(hosts)) {
      if (h.state === 'connected') continue;
      for (const k of Array.from(seen.keys())) if (k.slice(1).startsWith(`${h.creds.id}:`)) seen.delete(k);
    }
  }, [hosts]);

  const loadProviderModels = useCallback(
    async (hostId: string, provider: string, refresh = false): Promise<ProviderModelsResult | null> => {
      const prov = provider.trim() || 'codex';
      if (!hostId) return null;
      const sup = supervisorsRef.current.get(hostId);
      if (!sup || sup.connectionState !== 'connected') return null;

      const key = providerCatalogKey(hostId, prov);
      if (!refresh) {
        const existingPromise = catalogInFlightRef.current.get(key);
        if (existingPromise) return existingPromise;
      }

      const req = sup
        .call<ProviderModelsResult>('providers.models', { provider: prov, refresh })
        .then((res) => {
          if (res && typeof res === 'object') {
            setProviderCatalogs((prev) => ({ ...prev, [key]: res }));
            return res;
          }
          return null;
        })
        .catch(() => null)
        .finally(() => {
          if (catalogInFlightRef.current.get(key) === req) {
            catalogInFlightRef.current.delete(key);
          }
        });

      catalogInFlightRef.current.set(key, req);
      return req;
    },
    [],
  );

  // Changes made from here to the settings of each computer (setHostConfig), counted: an answer to daemon.info asked
  // before the latest change must not put the old values back.
  const hostConfigSeqRef = useRef<Record<string, number>>({});
  const refreshHostInfo = useCallback(async (hostId: string): Promise<DaemonInfo | null> => {
    if (!hostId) return null;
    const sup = supervisorsRef.current.get(hostId);
    if (!sup || sup.connectionState !== 'connected') return null;
    const configSeq = hostConfigSeqRef.current[hostId] ?? 0;
    try {
      const info = await sup.call<DaemonInfo>('daemon.info', {});
      if (info) {
        sup.info = info;
        setHosts((prev) => {
          const cur = prev[hostId];
          if (!cur) return prev;
          const changedSince = (hostConfigSeqRef.current[hostId] ?? 0) !== configSeq;
          return {
            ...prev,
            [hostId]: {
              ...cur,
              info: changedSince && cur.info?.config ? { ...info, config: cur.info.config } : info,
              agents: info.agents ?? cur.agents,
              projects: info.projects ?? cur.projects,
              sessions: info.sessions ?? cur.sessions,
            },
          };
        });
      }
      return info;
    } catch {
      return null;
    }
  }, []);

  const setHostConfig = useCallback(
    async (hostId: string, patch: Record<string, unknown>): Promise<void> => {
      const seq = (hostConfigSeqRef.current[hostId] ?? 0) + 1;
      hostConfigSeqRef.current[hostId] = seq;
      const writeConfig = (next: (cur: Record<string, unknown>) => Record<string, unknown>) =>
        setHosts((prev) => {
          const cur = prev[hostId];
          if (!cur?.info) return prev;
          return { ...prev, [hostId]: { ...cur, info: { ...cur.info, config: next(cur.info.config ?? {}) } } };
        });
      writeConfig((cur) => ({ ...cur, ...patch }));
      try {
        const res = await callHost<Record<string, unknown>>(hostId, 'daemon.config.set', patch);
        if (res && typeof res === 'object' && hostConfigSeqRef.current[hostId] === seq) writeConfig(() => res);
      } catch (e) {
        void refreshHostInfo(hostId);
        throw e;
      }
    },
    [callHost, refreshHostInfo],
  );

  const saveCustomModelSlug = useCallback(
    async (hostId: string, provider: string, model: CustomModel): Promise<void> => {
      const slug = model.slug.trim();
      const prov = provider.trim() || 'codex';
      if (!slug || !hostId) return;
      const scopeKey = customModelsScopeKey(hostId, prov);
      const entry: CustomModel = { slug, name: model.name?.trim() || slug };

      setSettings((prev) => {
        const prevMap =
          prev.customModelsByScope && typeof prev.customModelsByScope === 'object'
            ? prev.customModelsByScope
            : {};
        const curList = Array.isArray(prevMap[scopeKey]) ? prevMap[scopeKey] : [];
        const nextCustom = [...curList.filter((c) => c.slug !== slug), entry];
        const next: ClientSettings = {
          ...prev,
          customModelsByScope: {
            ...prevMap,
            [scopeKey]: nextCustom,
          },
        };
        void persistSettings(next);
        return next;
      });

      try {
        const listRes = await callHost<{ configs?: ProviderConfig[] }>(hostId, 'providers.list', {});
        const existing = (listRes?.configs ?? []).find((c) => c.id === prov);
        const mergedDaemonCustom = [
          ...(existing?.customModels ?? []).filter((c) => c.slug !== slug),
          entry,
        ];
        const payload = buildProviderUpsertPayload(existing, {
          id: prov,
          customModels: mergedDaemonCustom,
        });
        await callHost(hostId, 'providers.upsert', payload);
        await loadProviderModels(hostId, prov, false);
      } catch (e) {
        pushToast({ text: `Saved custom model locally (${(e as Error).message})`, level: 'info' });
      }
    },
    [callHost, loadProviderModels, pushToast],
  );

  const removeCustomModelSlug = useCallback(
    async (hostId: string, provider: string, slug: string): Promise<void> => {
      const target = slug.trim();
      const prov = provider.trim() || 'codex';
      if (!target || !hostId) return;
      const scopeKey = customModelsScopeKey(hostId, prov);

      setSettings((prev) => {
        const prevMap =
          prev.customModelsByScope && typeof prev.customModelsByScope === 'object'
            ? prev.customModelsByScope
            : {};
        const curList = Array.isArray(prevMap[scopeKey]) ? prevMap[scopeKey] : [];
        const next: ClientSettings = {
          ...prev,
          customModelsByScope: {
            ...prevMap,
            [scopeKey]: curList.filter((c) => c.slug !== target),
          },
        };
        void persistSettings(next);
        return next;
      });

      try {
        const listRes = await callHost<{ configs?: ProviderConfig[] }>(hostId, 'providers.list', {});
        const existing = (listRes?.configs ?? []).find((c) => c.id === prov);
        if (existing) {
          const nextDaemonCustom = (existing.customModels ?? []).filter((c) => c.slug !== target);
          const payload = buildProviderUpsertPayload(existing, {
            id: prov,
            customModels: nextDaemonCustom,
          });
          await callHost(hostId, 'providers.upsert', payload);
        }
        await loadProviderModels(hostId, prov, false);
      } catch (e) {
        pushToast({ text: `Remove custom model failed: ${(e as Error).message}`, level: 'error' });
      }
    },
    [callHost, loadProviderModels, pushToast],
  );

  const subscribeSession = useCallback(async (hostId: string, sessionId: string) => {
    const sup = supervisorsRef.current.get(hostId);
    if (!sup || sup.connectionState !== 'connected') return;
    const key = threadKey(hostId, sessionId);
    const cur = transcriptsRef.current[key];
    const since = cur?.seq ?? 0;
    const restoring =
      pendingRestoreRef.current?.hostId === hostId && pendingRestoreRef.current?.sessionId === sessionId;
    clearTranscriptError(key);
    try {
      await sup.call('session.subscribe', { id: sessionId, since });
      if (restoring) pendingRestoreRef.current = null;
      // Also fetch asides lazily
      const asides = await sup.call<AsideItem[]>('session.asides', { id: sessionId }).catch(() => []);
      setAsidesMap((prev) => ({ ...prev, [key]: Array.isArray(asides) ? asides : [] }));
    } catch (e) {
      // A dropped connection is retried on reconnect. But a thread the host refuses
      // while connected, and does not list, is gone (deleted from the phone, say):
      // show the new-thread screen instead of waiting for it forever.
      if (restoring) pendingRestoreRef.current = null;
      const stillSelected = activeHostRef.current === hostId && activeSessionRef.current === sessionId;
      const listed = hostsRef.current[hostId]?.sessions.some((x) => x.id === sessionId);
      if (sup.connectionState === 'connected' && stillSelected && !listed) {
        setActiveSessionId(null);
        activeSessionRef.current = null;
        setViewMode((m) => (m === 'thread' ? 'draft' : m));
        if (!restoring) pushToast({ text: 'That thread is no longer available on its host', level: 'info' });
      } else if (sup.connectionState === 'connected' && !transcriptsRef.current[key]) {
        // Still there, but its messages did not come: say so (with a way to try again) instead of an empty thread.
        const reason = (e as Error)?.message || 'no reply';
        setTranscriptErrors((prev) => ({ ...prev, [key]: reason }));
      }
    }
  }, [pushToast, clearTranscriptError]);

  const saveAllCreds = useCallback(() => {
    const list = Array.from(supervisorsRef.current.values()).map((s) => s.creds);
    void persistHosts(list);
  }, []);

  /** Shows a notification from a host, unless the user is looking at that thread or has that kind switched off. */
  const presentNotification = useCallback((hostId: string, n: Notification) => {
    if (n.sessionId) {
      lastNotifiedRef.current = { hostId, sessionId: n.sessionId };
    }
    const isCurrent = activeHostRef.current === hostId && activeSessionRef.current === n.sessionId && document.hasFocus();
    if (allowsDesktopNotification(n.kind, settingsRef.current) && !isCurrent) {
      if (window.agentcDesktop) {
        void window.agentcDesktop.showNotification({
          title: n.title || 'Agent Companion',
          body: n.body || '',
          hostId,
          sessionId: n.sessionId,
        });
      }
    }
  }, []);

  /** Remembers the highest notification number seen from a host, and saves it with the layout shortly after. */
  const noteNotifSeq = useCallback((hostId: string, seq: number | undefined) => {
    if (typeof seq !== 'number' || !Number.isFinite(seq) || seq <= (notifSeqRef.current[hostId] ?? 0)) return;
    notifSeqRef.current = { ...notifSeqRef.current, [hostId]: seq };
    if (notifSeqSaveRef.current) clearTimeout(notifSeqSaveRef.current);
    notifSeqSaveRef.current = setTimeout(() => {
      notifSeqSaveRef.current = null;
      if (uiRestoredRef.current) saveUiState({ ...uiSnapshotRef.current, notifSeq: notifSeqRef.current });
    }, 1500);
  }, []);

  /**
   * Asks a host that has just connected for the notifications raised while this app was away, and shows the
   * ones that are still news: a thread that finished, one that needs an answer, one a restart interrupted.
   */
  const catchUpNotifications = useCallback(
    (hostId: string, sup: HostSupervisor) => {
      const lastAtCall = notifSeqRef.current[hostId];
      void sup
        .call<Notification[]>('notifications.since', { seq: lastAtCall ?? 0 })
        .then((list) => {
          // Anything that arrived live in the meantime has been shown already.
          const last = lastAtCall === undefined ? undefined : Math.max(lastAtCall, notifSeqRef.current[hostId] ?? 0);
          const pick = pickMissed(Array.isArray(list) ? list : [], last, Date.now());
          noteNotifSeq(hostId, pick.maxSeq);
          for (const n of pick.show) presentNotification(hostId, n);
        })
        .catch(() => {});
    },
    [noteNotifSeq, presentNotification],
  );

  const handleServerEvent = useCallback(
    (hostId: string, event: string, data: unknown) => {
      switch (event) {
        case 'session.changed': {
          const sum = data as SessionSummary;
          setHosts((prev) => {
            const h = prev[hostId];
            if (!h) return prev;
            const exists = h.sessions.some((s) => s.id === sum.id);
            const nextSessions = exists
              ? h.sessions.map((s) => (s.id === sum.id ? sum : s))
              : [sum, ...h.sessions];
            nextSessions.sort((a, b) => (b.updatedAt || 0) - (a.updatedAt || 0));
            return { ...prev, [hostId]: { ...h, sessions: nextSessions } };
          });
          break;
        }
        case 'session.removed': {
          const { id } = data as { id: string };
          setHosts((prev) => {
            const h = prev[hostId];
            if (!h) return prev;
            return { ...prev, [hostId]: { ...h, sessions: h.sessions.filter((s) => s.id !== id) } };
          });
          draftStore.forget(threadDraftKey(hostId, id));
          sync.drafts.drop(hostId, id);
          sync.notes.drop(hostId, id);
          if (activeHostRef.current === hostId && activeSessionRef.current === id) {
            setActiveSessionId(null);
            activeSessionRef.current = null;
            setViewMode((m) => (m === 'thread' ? 'draft' : m));
          }
          break;
        }
        case 'sessions.invalidate': {
          const sup = supervisorsRef.current.get(hostId);
          if (sup?.connectionState === 'connected') {
            void sup.call<SessionSummary[]>('sessions.list', { force: false }).then((list) => {
              setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], sessions: list ?? [] } } : prev));
            }).catch(() => {});
          }
          break;
        }
        case 'session.snapshot': {
          const snap = data as { id: string; session: SessionDetail; seq: number; items: TranscriptItem[] };
          const key = threadKey(hostId, snap.id);
          setDetails((prev) => ({ ...prev, [key]: snap.session }));
          setTranscripts((prev) => ({ ...prev, [key]: applySnapshot(snap.items ?? [], snap.seq ?? 0) }));
          clearTranscriptError(key);
          break;
        }
        case 'session.delta': {
          const delta = data as { id: string; session: SessionDetail; seq: number; ops: TranscriptOp[] };
          const key = threadKey(hostId, delta.id);
          setDetails((prev) => ({ ...prev, [key]: delta.session }));
          setTranscripts((prev) => ({
            ...prev,
            [key]: applyOps(prev[key] ?? emptyTranscript(), delta.ops ?? [], delta.seq),
          }));
          clearTranscriptError(key);
          break;
        }
        case 'session.ops': {
          const payload = data as { id: string; ops: TranscriptOp[] };
          const key = threadKey(hostId, payload.id);
          setTranscripts((prev) => ({
            ...prev,
            [key]: applyOps(prev[key] ?? emptyTranscript(), payload.ops ?? []),
          }));
          break;
        }
        case 'session.config': {
          const payload = data as { id: string; session: SessionDetail };
          const key = threadKey(hostId, payload.id);
          setDetails((prev) => ({ ...prev, [key]: payload.session }));
          break;
        }
        case 'session.usage': {
          const u = data as { id: string; used: number; size: number };
          const key = threadKey(hostId, u.id);
          setDetails((prev) => (prev[key] ? { ...prev, [key]: { ...prev[key], contextUsed: u.used, contextSize: u.size } } : prev));
          break;
        }
        case 'session.aside': {
          const payload = data as { id: string; aside: AsideItem };
          const key = threadKey(hostId, payload.id);
          setAsidesMap((prev) => {
            const cur = prev[key] ?? [];
            const exists = cur.some((a) => a.id === payload.aside.id);
            const next = exists ? cur.map((a) => (a.id === payload.aside.id ? payload.aside : a)) : [...cur, payload.aside];
            return { ...prev, [key]: next };
          });
          break;
        }
        case 'session.proposals': {
          // Messages that holders of share links wrote and that wait for the owner.
          const payload = data as { id: string; proposals: Proposal[] };
          const key = threadKey(hostId, payload.id);
          setDetails((prev) => (prev[key] ? { ...prev, [key]: { ...prev[key], proposals: payload.proposals ?? [] } } : prev));
          break;
        }
        case 'session.asides': {
          const payload = data as { id: string; asides: AsideItem[] };
          const key = threadKey(hostId, payload.id);
          setAsidesMap((prev) => ({ ...prev, [key]: payload.asides ?? [] }));
          break;
        }
        case 'projects.changed': {
          const list = data as Project[];
          setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], projects: list ?? [] } } : prev));
          break;
        }
        case 'providers.changed': {
          const list = data as AgentProfile[];
          setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], agents: list ?? [] } } : prev));
          break;
        }
        case 'terms.changed': {
          const list = data as TerminalInfo[];
          setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], terminals: list ?? [] } } : prev));
          break;
        }
        case 'devices.changed': {
          const list = data as Device[];
          setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], devices: list ?? [] } } : prev));
          break;
        }
        case 'schedules.changed': {
          const sc = data as { tasks: ScheduledTask[]; runs: ScheduleRunRecord[] };
          setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], schedules: sc } } : prev));
          break;
        }
        case 'desktop.changed': {
          const about = data as DesktopInfo;
          if (about && typeof about === 'object') setDesktopNews((prev) => ({ ...prev, [hostId]: about }));
          break;
        }
        case 'host.url': {
          const payload = data as { url?: string };
          const nextUrl = payload?.url?.trim();
          const sup = supervisorsRef.current.get(hostId);
          if (sup && nextUrl && nextUrl !== sup.creds.url) {
            const updatedCreds = { ...sup.creds, url: nextUrl };
            sup.updateCredentials(updatedCreds);
            setHosts((prev) =>
              prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], creds: updatedCreds } } : prev,
            );
            const list = Array.from(supervisorsRef.current.values()).map((s) => s.creds);
            void persistHosts(list);
          }
          break;
        }
        case 'notify': {
          const n = data as Notification;
          noteNotifSeq(hostId, n.seq);
          presentNotification(hostId, n);
          break;
        }
        case 'session.live': {
          // What the open thread is doing in the background changed (a command started or ended, a subagent moved on).
          const d = data as { id?: string; live?: unknown } | null;
          if (d?.id) liveStore.set(liveKey(hostId, d.id), normalizeLive(d.live));
          break;
        }
        case 'claude.setupToken': {
          const ev = data as ClaudeSetupTokenEvent;
          if (ev?.status === 'saved') {
            pushToast({
              text: ev.message || 'Claude OAuth setup token captured and saved securely',
              level: 'success',
            });
          } else if (ev?.status === 'error') {
            pushToast({
              text: ev.message || 'Failed to save Claude OAuth setup token',
              level: 'error',
            });
          } else if (ev?.status === 'exited') {
            pushToast({
              text: ev.message || '`claude setup-token` exited without emitting a token',
              level: 'info',
            });
          }
          window.dispatchEvent(
            new CustomEvent('agentc:claude-setup-token', { detail: { hostId, event: ev } }),
          );
          break;
        }
        case 'trash.changed': {
          // A thread was deleted, restored or deleted for good (from any device): Recently deleted shows it.
          window.dispatchEvent(new CustomEvent('agentc:trash-changed', { detail: { hostId } }));
          break;
        }
        case 'claude.accounts': {
          // Claude accounts were added, renamed, removed or signed in (from any device): Settings shows them
          // afresh. (The agents to start a thread with come with providers.changed.)
          window.dispatchEvent(new CustomEvent('agentc:claude-accounts', { detail: { hostId } }));
          break;
        }
      }
    },
    [pushToast, noteNotifSeq, presentNotification, sync, clearTranscriptError],
  );

  const mountSupervisor = useCallback(
    (creds: PairedHostCredentials) => {
      const existing = supervisorsRef.current.get(creds.id);
      if (existing) {
        existing.updateCredentials(creds);
        setHosts((prev) => ({
          ...prev,
          [creds.id]: { ...(prev[creds.id] ?? makeEmptyHost(creds)), creds },
        }));
        return;
      }

      setHosts((prev) => ({
        ...prev,
        [creds.id]: makeEmptyHost(creds),
      }));

      const sup = new HostSupervisor(
        creds,
        {
          onStateChange: (hostId, state, error, detail) => {
            setHosts((prev) => {
              const cur = prev[hostId];
              if (!cur) return prev;
              return {
                ...prev,
                [hostId]: { ...cur, state, error, attempt: detail?.attempt, retryAt: detail?.retryAt, downSince: detail?.downSince },
              };
            });
          },
          onDaemonInfo: (hostId, info) => {
            setHosts((prev) => {
              const cur = prev[hostId];
              if (!cur) return prev;
              const nextHost: HostRuntime = {
                ...cur,
                info,
                agents: info.agents ?? [],
                projects: info.projects ?? cur.projects,
                sessions: info.sessions ?? cur.sessions,
              };
              const nextMap = { ...prev, [hostId]: nextHost };
              hostsRef.current = nextMap;
              return nextMap;
            });

            // Warm draft defaults if draft is bound to this host with empty cwd
            setDraft((prev) => {
              if (prev.hostId !== hostId || prev.cwd.trim()) return prev;
              return computeDraftForHostSwitch(prev, hostId, hostsRef.current);
            });

            // Warm Codex dynamic catalog eagerly when available
            if ((info.agents ?? []).some((a) => a.id === 'codex')) {
              void loadProviderModels(hostId, 'codex', false);
            }

            // Fetch terminals, devices, schedules in background
            void sup.call<TerminalInfo[]>('term.list').then((terms) => {
              setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], terminals: terms ?? [] } } : prev));
            }).catch(() => {});
            void sup.call<Device[]>('devices.list').then((devs) => {
              setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], devices: devs ?? [] } } : prev));
            }).catch(() => {});
            void sup.call<{ tasks: ScheduledTask[]; runs: ScheduleRunRecord[] }>('schedules.list').then((sc) => {
              if (sc) {
                setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], schedules: sc } } : prev));
              }
            }).catch(() => {});

            // Re-subscribe active session cleanly on reconnect!
            if (activeHostRef.current === hostId && activeSessionRef.current) {
              void subscribeSession(hostId, activeSessionRef.current);
            }
            // What was raised while this app was not connected to the host.
            catchUpNotifications(hostId, sup);
          },
          onCredentialsUpdated: (updated) => {
            setHosts((prev) => (prev[updated.id] ? { ...prev, [updated.id]: { ...prev[updated.id], creds: updated } } : prev));
            saveAllCreds();
          },
          onEvent: (hostId, event, data) => {
            handleServerEvent(hostId, event, data);
          },
        },
        {
          deviceName: window.agentcDesktop?.hostname
            ? `Desktop (${window.agentcDesktop.hostname})`
            : 'Agent Companion Web',
          platform: clientPlatform(),
          appVersion: window.agentcDesktop?.version ?? '0.6.18',
        },
      );
      supervisorsRef.current.set(creds.id, sup);
      sup.start();
    },
    [handleServerEvent, loadProviderModels, saveAllCreds, subscribeSession, catchUpNotifications],
  );

  const selectSession = useCallback(
    (hostId: string, sessionId: string) => {
      // What was being typed in the thread that is left goes to its computer now, not a moment later.
      sync.drafts.flush();
      if (
        activeHostRef.current !== hostId ||
        activeSessionRef.current !== sessionId ||
        viewModeRef.current !== 'thread'
      ) {
        applyWorkspaceTabReset(hostId);
      }
      recentThreadsRef.current = [
        { hostId, sessionId },
        ...recentThreadsRef.current.filter((x) => !(x.hostId === hostId && x.sessionId === sessionId)),
      ].slice(0, 24);
      setActiveHostIdState(hostId);
      activeHostRef.current = hostId;
      setActiveSessionId(sessionId);
      activeSessionRef.current = sessionId;
      setViewMode('thread');
      setDraft((prev) => computeDraftForHostSwitch(prev, hostId, hostsRef.current));
      void subscribeSession(hostId, sessionId);
    },
    [applyWorkspaceTabReset, subscribeSession, sync],
  );

  const setSessionNote = useCallback(
    (hostId: string, sessionId: string, text: string) => {
      if (!hostId || !sessionId) return;
      const key = threadKey(hostId, sessionId);
      const cur = sessionNotesRef.current[key];
      const next = { ...sessionNotesRef.current };
      if (!text.trim()) {
        delete next[key];
      } else {
        next[key] = { text, updatedAt: Date.now(), ...(cur?.synced !== undefined ? { synced: cur.synced } : {}) };
      }
      writeNotes(next);
      // To the thread's computer, for the user's other devices.
      sync.notes.edited(hostId, sessionId);
    },
    [sync, writeNotes],
  );

  const settleThreadText = useCallback(
    async (hostId: string, sessionId: string) => {
      await Promise.all([sync.drafts.settle(hostId, sessionId), sync.notes.settle(hostId, sessionId)]);
    },
    [sync],
  );

  const switchToPreviousThread = useCallback(() => {
    const curHost = activeHostRef.current;
    const curSess = activeSessionRef.current;
    const candidate = recentThreadsRef.current.find(
      (item) =>
        !(item.hostId === curHost && item.sessionId === curSess) &&
        hostsRef.current[item.hostId]?.sessions.some((s) => s.id === item.sessionId && !s.archived),
    );
    if (candidate) {
      selectSession(candidate.hostId, candidate.sessionId);
    }
  }, [selectSession]);

  const jumpToLastNotifiedThread = useCallback(() => {
    const target = lastNotifiedRef.current;
    if (target && hostsRef.current[target.hostId]?.sessions.some((s) => s.id === target.sessionId)) {
      selectSession(target.hostId, target.sessionId);
      return;
    }
    for (const h of Object.values(hostsRef.current)) {
      const attn = h.sessions.find(
        (s) => !s.archived && (s.pendingPermissions > 0 || Boolean(s.attention) || Boolean(s.interrupted)),
      );
      if (attn) {
        selectSession(h.creds.id, attn.id);
        return;
      }
    }
  }, [selectSession]);

  const cycleTerminal = useCallback((delta: number) => {
    setTerminalDrawerOpen(true);
    setTerminalCycleSignal((prev) => ({ delta, seq: prev.seq + 1 }));
  }, []);

  const openDraft = useCallback(
    (partial?: Partial<DraftConfig>) => {
      const targetHostId =
        partial?.hostId ||
        activeHostRef.current ||
        draftRef.current.hostId ||
        Object.keys(hostsRef.current)[0] ||
        '';
      if (targetHostId && targetHostId !== activeHostRef.current) {
        setActiveHostIdState(targetHostId);
        activeHostRef.current = targetHostId;
      }
      applyWorkspaceTabReset(targetHostId);
      setViewMode('draft');
      setActiveSessionId(null);
      activeSessionRef.current = null;
      setDraft((prev) => {
        const hostId = targetHostId || prev.hostId;
        const sameHost = !hostId || prev.hostId === hostId;
        const h = hostsRef.current[hostId];
        const matchedProj = partial?.projectId
          ? h?.projects.find((p) => p.id === partial.projectId)
          : undefined;
        const keepPrevAgent =
          sameHost &&
          Boolean(prev.agent) &&
          (!h?.agents.length || h.agents.some((a) => a.id === prev.agent && a.available));
        const defaultAgent =
          partial?.agent ||
          (keepPrevAgent ? prev.agent : '') ||
          matchedProj?.defaultAgent ||
          h?.agents.find((a) => a.available && a.id === 'claude')?.id ||
          h?.agents.find((a) => a.available && a.id === 'codex')?.id ||
          h?.agents.find((a) => a.available && a.id === 'agy')?.id ||
          h?.agents.find((a) => a.available)?.id ||
          'claude';
        const defaultCwd =
          partial?.cwd ||
          matchedProj?.path ||
          (sameHost ? prev.cwd : '') ||
          h?.projects[0]?.path ||
          h?.info?.home ||
          '~';
        const nextProjectId =
          partial && 'projectId' in partial
            ? partial.projectId
            : sameHost
              ? prev.projectId
              : h?.projects[0]?.id;
        return {
          ...prev,
          ...(sameHost ? {} : { baseBranch: '', branchName: '', useWorktree: false, model: '' }),
          ...partial,
          hostId,
          projectId: nextProjectId,
          agent: defaultAgent,
          cwd: defaultCwd,
        };
      });
    },
    [applyWorkspaceTabReset],
  );

  const pairHostByLink = useCallback(
    async (rawLink: string, isLocal = false): Promise<PairedHostCredentials> => {
      const { credentials } = await pairWithLink(rawLink, {
        deviceName: window.agentcDesktop?.hostname
          ? `Desktop (${window.agentcDesktop.hostname})`
          : 'Agent Companion Web',
        platform: clientPlatform(),
        appVersion: window.agentcDesktop?.version ?? '0.6.18',
        isLocal,
      });
      mountSupervisor(credentials);
      saveAllCreds();
      setActiveHostIdState(credentials.id);
      activeHostRef.current = credentials.id;
      if (!activeSessionRef.current) {
        setDraft((prev) => computeDraftForHostSwitch(prev, credentials.id, hostsRef.current));
      } else {
        setDraft((prev) => (prev.hostId ? prev : computeDraftForHostSwitch(prev, credentials.id, hostsRef.current)));
      }
      pushToast({ text: `Paired with ${credentials.name}`, level: 'success' });
      return credentials;
    },
    [mountSupervisor, pushToast, saveAllCreds],
  );

  const refreshLocalDaemon = useCallback(async () => {
    if (!window.agentcDesktop) return null;
    const status = await window.agentcDesktop.detectLocalDaemon();
    setLocalDaemon(status);
    return status;
  }, []);

  const pairLocalHost = useCallback(async () => {
    if (!window.agentcDesktop) throw new Error('One-click local pairing requires the desktop app.');
    const res = await window.agentcDesktop.requestLocalPairLink();
    return pairHostByLink(res.url, true);
  }, [pairHostByLink]);

  const removeHost = useCallback(
    async (hostId: string) => {
      const sup = supervisorsRef.current.get(hostId);
      if (sup) {
        sup.dispose();
        supervisorsRef.current.delete(hostId);
      }
      for (const k of Array.from(catalogInFlightRef.current.keys())) {
        if (k.startsWith(`${hostId}:`)) catalogInFlightRef.current.delete(k);
      }
      setHosts((prev) => {
        const copy = { ...prev };
        delete copy[hostId];
        hostsRef.current = copy;
        return copy;
      });
      draftStore.dropHost(hostId);
      sync.drafts.drop(hostId);
      sync.notes.drop(hostId);
      setDetails((prev) => pruneHostPrefixMap(prev, hostId));
      setTranscripts((prev) => pruneHostPrefixMap(prev, hostId));
      setTranscriptErrors((prev) => pruneHostPrefixMap(prev, hostId));
      setAsidesMap((prev) => pruneHostPrefixMap(prev, hostId));
      setProviderCatalogs((prev) => pruneHostPrefixMap(prev, hostId));
      {
        const next = pruneHostPrefixMap(sessionNotesRef.current, hostId);
        if (next !== sessionNotesRef.current) writeNotes(next);
      }
      setSettings((prev) => {
        const nextScoped = pruneHostPrefixMap(prev.customModelsByScope ?? {}, hostId);
        if (nextScoped === prev.customModelsByScope) return prev;
        const next = { ...prev, customModelsByScope: nextScoped };
        void persistSettings(next);
        return next;
      });

      const nextId = Array.from(supervisorsRef.current.keys())[0] ?? '';
      applyWorkspaceTabReset(nextId);
      if (activeHostRef.current === hostId) {
        setActiveHostIdState(nextId);
        activeHostRef.current = nextId;
        setActiveSessionId(null);
        activeSessionRef.current = null;
        setViewMode((m) => (m === 'thread' ? 'draft' : m));
      }
      setDraft((prev) =>
        prev.hostId === hostId ? computeDraftForHostSwitch(prev, nextId, hostsRef.current) : prev,
      );
      saveAllCreds();
    },
    [applyWorkspaceTabReset, saveAllCreds],
  );

  const reconnectHost = useCallback((hostId: string) => {
    supervisorsRef.current.get(hostId)?.reconnectNow();
  }, []);

  const renameHost = useCallback(
    async (hostId: string, name: string) => {
      const sup = supervisorsRef.current.get(hostId);
      if (!sup) return;
      sup.creds = { ...sup.creds, name: name.trim() || sup.creds.name };
      setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], creds: sup.creds } } : prev));
      saveAllCreds();
    },
    [saveAllCreds],
  );

  const refreshHostSessions = useCallback(async (hostId: string, force = false) => {
    const list = await callHost<SessionSummary[]>(hostId, 'sessions.list', { force });
    setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], sessions: list ?? [] } } : prev));
  }, [callHost]);

  const upsertHostTerminal = useCallback((hostId: string, term: TerminalInfo) => {
    if (!hostId || !term?.id) return;
    setHosts((prev) => {
      const cur = prev[hostId];
      if (!cur) return prev;
      const exists = cur.terminals.some((t) => t.id === term.id);
      const nextTerms = exists
        ? cur.terminals.map((t) => (t.id === term.id ? term : t))
        : [...cur.terminals, term];
      const nextMap = { ...prev, [hostId]: { ...cur, terminals: nextTerms } };
      hostsRef.current = nextMap;
      return nextMap;
    });
  }, []);

  const refreshHostTerminals = useCallback(
    async (hostId: string): Promise<TerminalInfo[]> => {
      if (!hostId) return [];
      try {
        const list = await callHost<TerminalInfo[]>(hostId, 'term.list');
        const safe = Array.isArray(list) ? list : [];
        setHosts((prev) => {
          const cur = prev[hostId];
          if (!cur) return prev;
          const nextMap = { ...prev, [hostId]: { ...cur, terminals: safe } };
          hostsRef.current = nextMap;
          return nextMap;
        });
        return safe;
      } catch {
        return hostsRef.current[hostId]?.terminals ?? [];
      }
    },
    [callHost],
  );

  const refreshHostSchedules = useCallback(
    async (hostId: string): Promise<void> => {
      if (!hostId) return;
      const sc = await callHost<{ tasks: ScheduledTask[]; runs: ScheduleRunRecord[] }>(hostId, 'schedules.list', {});
      const next = { tasks: Array.isArray(sc?.tasks) ? sc.tasks : [], runs: Array.isArray(sc?.runs) ? sc.runs : [] };
      setHosts((prev) => (prev[hostId] ? { ...prev, [hostId]: { ...prev[hostId], schedules: next } } : prev));
    },
    [callHost],
  );

  // macOS: "Settings…" and "New Thread" in the menu bar at the top of the screen.
  useEffect(
    () =>
      window.agentcDesktop?.onAppCommand?.((command) => {
        if (command === 'settings') openSettingsTab('general');
        else if (command === 'new-thread') openDraft();
      }),
    [openSettingsTab, openDraft],
  );

  // Right-panel tab management with pure updaters and Ctrl+Shift+T reopen stack (up to 20 tabs)
  const openRightTab = useCallback((tab: Omit<RightTab, 'id'> & { id?: string }) => {
    const { tabs: nextTabs, activeId: targetId } = upsertRightTab(
      rightTabsRef.current,
      tab,
      activeHostRef.current,
    );
    rightTabsRef.current = nextTabs;
    activeRightTabIdRef.current = targetId;
    setRightTabs(nextTabs);
    if (tab.filePath || tab.openFilePath || tab.line) {
      setRightTabFocusSeq((s) => s + 1);
    }
    setActiveRightTabId(targetId);
    setRightPanelOpen(true);
  }, []);

  const closeRightTab = useCallback((id: string) => {
    const prev = rightTabsRef.current;
    const target = prev.find((t) => t.id === id);
    if (target) {
      closedTabsRef.current = [target, ...closedTabsRef.current].slice(0, 20);
    }
    const next = prev.filter((t) => t.id !== id);
    rightTabsRef.current = next;
    setRightTabs(next);

    if (activeRightTabIdRef.current === id) {
      const nextActive = next[next.length - 1]?.id ?? null;
      activeRightTabIdRef.current = nextActive;
      setActiveRightTabId(nextActive);
    }
    if (next.length === 0) {
      setRightPanelOpen(false);
      setRightPanelMaximized(false);
    }
  }, []);

  const hasClosedTab = useCallback(() => closedTabsRef.current.length > 0, []);
  const reopenClosedTab = useCallback(() => {
    const popped = closedTabsRef.current.shift();
    if (!popped) return;
    openRightTab(popped);
  }, [openRightTab]);

  // Boot: load hosts, settings, editors, local daemon, subscribe Electron IPC
  useEffect(() => {
    let mounted = true;
    (async () => {
      const [savedHosts, savedSettings, savedNotes, savedUi] = await Promise.all([
        loadSavedHosts(),
        loadSavedSettings(),
        loadSavedNotes(),
        loadUiState(),
        draftStore.load(),
      ]);
      if (!mounted) return;
      sessionNotesRef.current = savedNotes;
      setSessionNotes(savedNotes);
      setStoresLoaded(true);
      const rawScoped = (savedSettings as Partial<ClientSettings>).customModelsByScope;
      const cleanScoped: Record<string, CustomModel[]> = {};
      if (rawScoped && typeof rawScoped === 'object' && !Array.isArray(rawScoped)) {
        for (const [k, v] of Object.entries(rawScoped)) {
          if (k.includes(':') && Array.isArray(v)) {
            cleanScoped[k] = v;
          }
        }
      }
      const {
        customModels: _legacyUnscoped,
        followUpBehavior: _legacyFollowUp,
        ...restSaved
      } = savedSettings as Partial<ClientSettings> & {
        customModels?: unknown;
        followUpBehavior?: unknown;
      };
      setSettings((prev) => ({
        ...prev,
        ...restSaved,
        // (Settings saved before "each agent's default" have followUpBehavior instead.)
        followUp: savedFollowUp(savedSettings as { followUp?: unknown; followUpBehavior?: unknown }),
        customModelsByScope: Object.keys(cleanScoped).length > 0 ? cleanScoped : prev.customModelsByScope,
      }));
      // Before any host connects: where each one's notifications had got to.
      notifSeqRef.current = savedUi?.notifSeq ?? {};
      for (const h of savedHosts) {
        mountSupervisor(h);
      }
      if (savedHosts.length > 0) {
        // Reopen where the user left off: same host, same thread, same panels.
        const known = (id?: string | null) => Boolean(id) && savedHosts.some((h) => h.id === id);
        const hostId = savedUi && known(savedUi.activeHostId) ? savedUi.activeHostId : savedHosts[0].id;
        setActiveHostIdState(hostId);
        activeHostRef.current = hostId;
        const savedDraft = savedUi?.draft && known(savedUi.draft.hostId) ? savedUi.draft : null;
        setDraft((prev) => (savedDraft ? { ...prev, ...savedDraft } : { ...prev, hostId }));
        if (savedUi) {
          setSidebarOpen(savedUi.sidebarOpen);
          setInfoCardOpen(savedUi.infoCardOpen);
          setTerminalDrawerOpen(savedUi.terminalDrawerOpen);
          setRightWidth(savedUi.rightWidth);
          setTermHeight(savedUi.termHeight);
          const tabs = savedUi.rightTabs.filter((t) => !t.hostId || known(t.hostId));
          const activeTab = tabs.some((t) => t.id === savedUi.activeRightTabId)
            ? savedUi.activeRightTabId
            : (tabs[tabs.length - 1]?.id ?? null);
          rightTabsRef.current = tabs;
          setRightTabs(tabs);
          activeRightTabIdRef.current = activeTab;
          setActiveRightTabId(activeTab);
          setRightPanelOpen(savedUi.rightPanelOpen && tabs.length > 0);
          setRightPanelMaximized(savedUi.rightPanelMaximized && tabs.length > 0);
          if (savedUi.viewMode === 'thread' && savedUi.activeSessionId && hostId === savedUi.activeHostId) {
            // The host subscribes to this thread as soon as it connects (see onDaemonInfo).
            pendingRestoreRef.current = { hostId, sessionId: savedUi.activeSessionId };
            setActiveSessionId(savedUi.activeSessionId);
            activeSessionRef.current = savedUi.activeSessionId;
            recentThreadsRef.current = [{ hostId, sessionId: savedUi.activeSessionId }];
            setViewMode('thread');
          } else if (savedUi.viewMode === 'usage' || savedUi.viewMode === 'schedules') {
            setViewMode(savedUi.viewMode);
          }
        }
      }
      setUiRestored(true);
      if (window.agentcDesktop) {
        const [ld, eds] = await Promise.all([
          window.agentcDesktop.detectLocalDaemon(),
          window.agentcDesktop.listEditors(),
        ]);
        if (!mounted) return;
        setLocalDaemon(ld);
        setEditors(eds);
        await window.agentcDesktop.signalReady();
      }
    })();

    const cleanups: Array<() => void> = [];
    if (window.agentcDesktop) {
      cleanups.push(
        window.agentcDesktop.onDeepLink((url) => {
          void pairHostByLink(url).catch((err) => {
            pushToast({ text: (err as Error).message, level: 'error' });
          });
        }),
      );
      cleanups.push(
        window.agentcDesktop.onNotificationClick((target) => {
          if (target.hostId && target.sessionId) {
            selectSession(target.hostId, target.sessionId);
          }
        }),
      );
      cleanups.push(
        window.agentcDesktop.onWindowFocus(() => {
          for (const sup of supervisorsRef.current.values()) {
            void sup.wakeup();
          }
        }),
      );
    }

    const onOnline = () => {
      for (const sup of supervisorsRef.current.values()) {
        void sup.wakeup();
      }
    };
    window.addEventListener('online', onOnline);
    return () => {
      mounted = false;
      window.removeEventListener('online', onOnline);
      cleanups.forEach((fn) => fn());
      for (const sup of supervisorsRef.current.values()) sup.dispose();
      supervisorsRef.current.clear();
    };
  }, [mountSupervisor, pairHostByLink, pushToast, selectSession]);

  const terminalDrawerOpenRef = useRef(terminalDrawerOpen);
  terminalDrawerOpenRef.current = terminalDrawerOpen;
  const closeActiveTabOrDrawer = useCallback(() => {
    const cur = activeRightTabIdRef.current;
    if (cur) {
      closeRightTab(cur);
    } else if (terminalDrawerOpenRef.current) {
      setTerminalDrawerOpen(false);
    } else if (isMacPlatform() && window.agentcDesktop) {
      // Nothing left to close inside the window. On a Mac the same key (⌘W) then closes the window itself, as
      // in every program with tabs there; the app stays in the Dock.
      window.close();
    }
  }, [closeRightTab]);

  // Remember where the user is, shortly after it changes and once more as the window closes.
  const uiSnapshot = useMemo<PersistedUiState>(
    () => ({
      v: 1,
      activeHostId,
      activeSessionId,
      // A desktop is not something to walk into by starting the app: it comes back on the thread behind it.
      viewMode: viewMode === 'desktop' ? (activeSessionId ? 'thread' : 'draft') : viewMode,
      sidebarOpen,
      infoCardOpen,
      terminalDrawerOpen,
      rightPanelOpen,
      rightPanelMaximized,
      rightTabs,
      activeRightTabId,
      rightWidth,
      termHeight,
      draft: draft.hostId ? draft : null,
    }),
    [
      activeHostId,
      activeSessionId,
      viewMode,
      sidebarOpen,
      infoCardOpen,
      terminalDrawerOpen,
      rightPanelOpen,
      rightPanelMaximized,
      rightTabs,
      activeRightTabId,
      rightWidth,
      termHeight,
      draft,
    ],
  );
  const uiSnapshotRef = useRef(uiSnapshot);
  uiSnapshotRef.current = uiSnapshot;
  const uiRestoredRef = useRef(uiRestored);
  uiRestoredRef.current = uiRestored;

  useEffect(() => {
    if (!uiRestored) return;
    const t = setTimeout(() => saveUiState({ ...uiSnapshot, notifSeq: notifSeqRef.current }), 400);
    return () => clearTimeout(t);
  }, [uiRestored, uiSnapshot]);

  useEffect(() => {
    const flush = () => {
      if (uiRestoredRef.current) saveUiState({ ...uiSnapshotRef.current, notifSeq: notifSeqRef.current }, true);
      // What was typed a moment ago goes to its computer before the window does.
      sync.drafts.flush();
      sync.notes.flush();
      draftStore.flushSync();
    };
    window.addEventListener('beforeunload', flush);
    return () => window.removeEventListener('beforeunload', flush);
  }, []);

  const renameSession = useCallback(
    async (hostId: string, sessionId: string, title: string): Promise<boolean> => {
      const next = title.trim();
      if (!hostId || !sessionId || !next) return false;
      try {
        await callHost(hostId, 'session.rename', { id: sessionId, title: next });
        return true;
      } catch (e) {
        pushToast({ text: `Rename failed: ${(e as Error).message}`, level: 'error' });
        return false;
      }
    },
    [callHost, pushToast],
  );

  const exportSession = useCallback(
    async (hostId: string, sessionId: string, title: string): Promise<void> => {
      if (!hostId || !sessionId) return;
      try {
        const res = await callHost<{ markdown?: string }>(hostId, 'session.export', { id: sessionId }, 120_000);
        const md = res?.markdown ?? '';
        if (!md.trim()) {
          pushToast({ text: 'This thread has nothing to export yet', level: 'info' });
          return;
        }
        const base =
          (title || '')
            .replace(/[^\p{L}\p{N} ._-]+/gu, ' ')
            .replace(/\s+/g, ' ')
            .trim()
            .slice(0, 80) || 'conversation';
        const name = `${base}.md`;
        if (window.agentcDesktop) {
          const out = await window.agentcDesktop.saveTextFile({ defaultName: name, text: md });
          if (out.saved) pushToast({ text: `Exported to ${out.path}`, level: 'success' });
          else if (out.error) pushToast({ text: `Export failed: ${out.error}`, level: 'error' });
        } else {
          const url = URL.createObjectURL(new Blob([md], { type: 'text/markdown' }));
          const a = document.createElement('a');
          a.href = url;
          a.download = name;
          a.click();
          setTimeout(() => URL.revokeObjectURL(url), 5_000);
        }
      } catch (e) {
        pushToast({ text: `Export failed: ${(e as Error).message}`, level: 'error' });
      }
    },
    [callHost, pushToast],
  );

  // Update desktop dock badge count with pending approvals across all hosts
  useEffect(() => {
    let pending = 0;
    for (const h of Object.values(hosts)) {
      for (const s of h.sessions) {
        if (!s.archived && !s.settled && (s.pendingPermissions > 0 || s.attention === 'permission' || s.attention === 'question' || s.attention === 'plan')) {
          pending++;
        }
      }
    }
    void window.agentcDesktop?.setBadgeCount(pending);
  }, [hosts]);

  const hostList = useMemo(() => Object.values(hosts), [hosts]);
  const activeHost = hosts[activeHostId] ?? hostList[0] ?? null;

  const activeSession = useMemo(() => {
    if (!activeHost || !activeSessionId) return null;
    return activeHost.sessions.find((s) => s.id === activeSessionId) ?? null;
  }, [activeHost, activeSessionId]);

  const activeKey = activeHost && activeSessionId ? threadKey(activeHost.creds.id, activeSessionId) : '';
  const activeDetail = activeKey ? details[activeKey] ?? null : null;
  const activeTranscript = activeKey ? transcripts[activeKey] ?? emptyTranscript() : emptyTranscript();
  const activeTranscriptLoaded = activeKey ? Boolean(transcripts[activeKey]) : false;
  const activeTranscriptError = activeKey ? transcriptErrors[activeKey] ?? '' : '';
  const activeAsides = activeKey ? asidesMap[activeKey] ?? [] : [];

  const allSessions = useMemo(() => {
    const out: Array<SessionSummary & { hostId: string; hostName: string }> = [];
    for (const h of hostList) {
      for (const s of h.sessions) {
        out.push({ ...s, hostId: h.creds.id, hostName: h.creds.name });
      }
    }
    out.sort((a, b) => (b.updatedAt || 0) - (a.updatedAt || 0));
    return out;
  }, [hostList]);

  const allProjects = useMemo(() => {
    const out: Array<Project & { hostId: string; hostName: string }> = [];
    for (const h of hostList) {
      for (const p of h.projects) {
        out.push({ ...p, hostId: h.creds.id, hostName: h.creds.name });
      }
    }
    return out;
  }, [hostList]);

  // Quoted context goes to the unsent message of what is on screen, and stays with that thread.
  const composerDraftKey = draftKeyFor(
    viewMode === 'thread' && activeSession ? 'thread' : 'draft',
    activeHost?.creds.id ?? '',
    activeSession?.id,
  );
  const composerDraftKeyRef = useRef(composerDraftKey);
  composerDraftKeyRef.current = composerDraftKey;
  const addComposerChip = useCallback((chip: Omit<ComposerContextChip, 'id'>) => {
    draftStore.addChip(composerDraftKeyRef.current, chip);
  }, []);

  const value: AppContextValue = {
    hosts,
    hostList,
    localDaemon,
    editors,
    settings,
    updateSettings,
    resetSettings,
    providerCatalogs,
    loadProviderModels,
    refreshHostInfo,
    setHostConfig,
    saveCustomModelSlug,
    removeCustomModelSlug,
    viewMode,
    setViewMode,
    desktopHostId,
    desktopNews,
    openDesktop,
    closeDesktop,
    activeHostId: activeHost?.creds.id ?? '',
    setActiveHostId,
    activeSessionId,
    selectSession,
    openDraft,
    draft,
    setDraft,
    sidebarOpen,
    setSidebarOpen,
    infoCardOpen,
    setInfoCardOpen,
    terminalDrawerOpen,
    setTerminalDrawerOpen,
    rightPanelOpen,
    setRightPanelOpen,
    rightPanelMaximized,
    setRightPanelMaximized,
    rightTabs,
    rightTabFocusSeq,
    activeRightTabId,
    setActiveRightTabId,
    openRightTab,
    closeRightTab,
    reopenClosedTab,
    hasClosedTab,
    pairModalOpen,
    setPairModalOpen,
    shareFor,
    setShareFor,
    hostCan,
    addProjectModalOpen,
    setAddProjectModalOpen,
    settingsModalOpen,
    setSettingsModalOpen,
    settingsInitialTab,
    openSettingsTab,
    commandPaletteOpen,
    setCommandPaletteOpen,
    activeHost,
    activeSession,
    activeDetail,
    activeTranscript,
    activeTranscriptLoaded,
    activeTranscriptError,
    activeAsides,
    allSessions,
    allProjects,
    sessionNotes,
    setSessionNote,
    settleThreadText,
    switchToPreviousThread,
    jumpToLastNotifiedThread,
    terminalCycleSignal,
    cycleTerminal,
    addComposerChip,
    composerPrefill,
    setComposerPrefill,
    rightWidth,
    setRightWidth,
    termHeight,
    setTermHeight,
    closeActiveTabOrDrawer,
    renameSession,
    exportSession,
    toasts,
    pushToast,
    dismissToast,
    triggerUndo,
    callHost,
    waitForHost,
    pairHostByLink,
    pairLocalHost,
    refreshLocalDaemon,
    removeHost,
    reconnectHost,
    renameHost,
    refreshHostSessions,
    upsertHostTerminal,
    refreshHostTerminals,
    refreshHostSchedules,
    subscribeSession,
  };

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
};

function makeEmptyHost(creds: PairedHostCredentials): HostRuntime {
  return {
    creds,
    state: 'disconnected',
    agents: [],
    projects: [],
    sessions: [],
    terminals: [],
    devices: [],
    schedules: { tasks: [], runs: [] },
  };
}

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp must be used within AppProvider');
  return ctx;
}
