import { contextBridge, ipcRenderer } from 'electron';
import type { PairedHostCredentials } from '@agentc/protocol';
import type { LocalDaemonStatus } from './local-daemon.js';

export interface DetectedEditor {
  id: string;
  name: string;
  command: string;
}

/** Where an update of the app stands. Mirrors `UpdateState` in the main process. */
export interface AppUpdateState {
  status: 'idle' | 'checking' | 'up-to-date' | 'available' | 'downloading' | 'installing' | 'installed' | 'manual' | 'error';
  current: string;
  kind: 'deb' | 'appimage' | 'unknown';
  latest?: string;
  title?: string;
  notes?: string;
  pageUrl?: string;
  progress?: number;
  message?: string;
  file?: string;
  command?: string;
  checkedAt?: number;
}

export interface SaveTextFileResult {
  saved: boolean;
  path?: string;
  error?: string;
}

/** One entry of a right-click menu (see the page's utils/contextMenu.ts). */
export interface ContextMenuItem {
  id?: string;
  label?: string;
  type?: 'separator' | 'checkbox';
  enabled?: boolean;
  checked?: boolean;
  accelerator?: string;
  submenu?: ContextMenuItem[];
}

export interface DesktopBridge {
  isDesktop: true;
  platform: string;
  version: string;
  hostname: string;
  loadHosts(): Promise<PairedHostCredentials[]>;
  saveHosts(hosts: PairedHostCredentials[]): Promise<void>;
  loadSettings(): Promise<Record<string, unknown>>;
  saveSettings(settings: Record<string, unknown>): Promise<void>;
  loadNotes(): Promise<Record<string, unknown>>;
  saveNotes(notes: Record<string, unknown>): Promise<void>;
  /** Unsent message text per thread. */
  loadDrafts(): Promise<Record<string, unknown>>;
  saveDrafts(drafts: Record<string, unknown>): Promise<void>;
  /** Blocking save for the moment the window closes. */
  saveDraftsSync(drafts: Record<string, unknown>): void;
  putDraftAttachment(id: string, base64: string): Promise<boolean>;
  getDraftAttachment(id: string): Promise<string | null>;
  deleteDraftAttachment(id: string): Promise<void>;
  pruneDraftAttachments(keepIds: string[]): Promise<number>;
  /** Where the user was: open thread, panels, sizes. */
  loadUiState(): Promise<Record<string, unknown>>;
  saveUiState(state: Record<string, unknown>): Promise<void>;
  saveUiStateSync(state: Record<string, unknown>): void;
  /** `selection` reads or writes the X11 primary selection (middle-click paste). */
  readClipboardText(selection?: boolean): Promise<string>;
  writeClipboardText(text: string, selection?: boolean): Promise<void>;
  /** While on, the application menu's shortcuts are not acted on: every key goes to the page (the remote desktop). */
  setKeyboardCapture(on: boolean): Promise<void>;
  /** Asks where to save, then writes the text there. */
  saveTextFile(opts: { defaultName: string; text: string }): Promise<SaveTextFileResult>;
  /** Saves bytes (base64) where the user says: a picture from a message, for one. */
  saveBinaryFile(opts: { defaultName: string; base64: string }): Promise<SaveTextFileResult>;
  /** Copies the picture shown at that spot of the window. */
  copyImageAt(x: number, y: number): Promise<void>;
  /** Shows a menu of the system's own at that spot of the window; resolves with the chosen entry's id, or null. */
  showContextMenu(items: ContextMenuItem[], at?: { x: number; y: number }): Promise<string | null>;
  /** Updating the app itself. */
  getUpdateState(): Promise<AppUpdateState | null>;
  checkForUpdate(): Promise<AppUpdateState | null>;
  /** Downloads, checks and installs the new version. */
  installUpdate(): Promise<AppUpdateState | null>;
  restartForUpdate(): Promise<void>;
  openUpdatePage(): Promise<void>;
  showUpdateFile(): Promise<void>;
  onUpdateState(cb: (state: AppUpdateState) => void): () => void;
  detectLocalDaemon(): Promise<LocalDaemonStatus>;
  requestLocalPairLink(customUrl?: string): Promise<{ url: string; host: string; fingerprint: string }>;
  listEditors(): Promise<DetectedEditor[]>;
  openInEditor(editorId: string, dirPath: string): Promise<boolean>;
  openExternal(url: string): Promise<void>;
  showNotification(opts: { title: string; body: string; hostId?: string; sessionId?: string }): Promise<void>;
  setBadgeCount(count: number): Promise<void>;
  signalReady(): Promise<void>;
  setTitleBarTheme(dark: boolean): Promise<void>;
  onDeepLink(cb: (url: string) => void): () => void;
  onNotificationClick(cb: (target: { hostId?: string; sessionId?: string }) => void): () => void;
  onWindowFocus(cb: () => void): () => void;
  /** macOS: the window went into or out of full screen (its buttons are hidden there). */
  onFullScreenChange(cb: (fullScreen: boolean) => void): () => void;
  /** An entry of the menu bar that the page carries out: "settings", "new-thread". */
  onAppCommand(cb: (command: string) => void): () => void;
}

const bridge: DesktopBridge = {
  isDesktop: true,
  platform: process.platform,
  version: process.env.AGENTC_DESKTOP_VERSION || '0.6.12',
  hostname: process.env.HOSTNAME || (process.platform === 'darwin' ? 'mac' : 'linux-desktop'),
  loadHosts: () => ipcRenderer.invoke('store:hosts:load'),
  saveHosts: (hosts) => ipcRenderer.invoke('store:hosts:save', hosts),
  loadSettings: () => ipcRenderer.invoke('store:settings:load'),
  saveSettings: (settings) => ipcRenderer.invoke('store:settings:save', settings),
  loadNotes: () => ipcRenderer.invoke('store:notes:load'),
  saveNotes: (notes) => ipcRenderer.invoke('store:notes:save', notes),
  loadDrafts: () => ipcRenderer.invoke('store:drafts:load'),
  saveDrafts: (drafts) => ipcRenderer.invoke('store:drafts:save', drafts),
  saveDraftsSync: (drafts) => {
    ipcRenderer.sendSync('store:drafts:saveSync', drafts);
  },
  putDraftAttachment: (id, base64) => ipcRenderer.invoke('drafts:blob:put', id, base64),
  getDraftAttachment: (id) => ipcRenderer.invoke('drafts:blob:get', id),
  deleteDraftAttachment: (id) => ipcRenderer.invoke('drafts:blob:delete', id),
  pruneDraftAttachments: (keepIds) => ipcRenderer.invoke('drafts:blob:prune', keepIds),
  loadUiState: () => ipcRenderer.invoke('store:ui:load'),
  saveUiState: (state) => ipcRenderer.invoke('store:ui:save', state),
  saveUiStateSync: (state) => {
    ipcRenderer.sendSync('store:ui:saveSync', state);
  },
  readClipboardText: (selection) => ipcRenderer.invoke('clipboard:readText', selection),
  writeClipboardText: (text, selection) => ipcRenderer.invoke('clipboard:writeText', text, selection),
  setKeyboardCapture: (on) => ipcRenderer.invoke('keyboard:capture', on),
  saveTextFile: (opts) => ipcRenderer.invoke('file:saveText', opts),
  saveBinaryFile: (opts) => ipcRenderer.invoke('file:saveBinary', opts),
  copyImageAt: (x, y) => ipcRenderer.invoke('clipboard:copyImageAt', x, y),
  showContextMenu: (items, at) => ipcRenderer.invoke('contextMenu:show', items, at),
  getUpdateState: () => ipcRenderer.invoke('update:state'),
  checkForUpdate: () => ipcRenderer.invoke('update:check'),
  installUpdate: () => ipcRenderer.invoke('update:install'),
  restartForUpdate: () => ipcRenderer.invoke('update:restart'),
  openUpdatePage: () => ipcRenderer.invoke('update:openPage'),
  showUpdateFile: () => ipcRenderer.invoke('update:showFile'),
  onUpdateState: (cb) => {
    const listener = (_: unknown, state: AppUpdateState) => cb(state);
    ipcRenderer.on('update:changed', listener);
    return () => ipcRenderer.removeListener('update:changed', listener);
  },
  detectLocalDaemon: () => ipcRenderer.invoke('local:detect'),
  requestLocalPairLink: (customUrl) => ipcRenderer.invoke('local:pair', customUrl),
  listEditors: () => ipcRenderer.invoke('editors:list'),
  openInEditor: (editorId, dirPath) => ipcRenderer.invoke('editors:open', editorId, dirPath),
  openExternal: (url) => ipcRenderer.invoke('shell:openExternal', url),
  showNotification: (opts) => ipcRenderer.invoke('notify:show', opts),
  setBadgeCount: (count) => ipcRenderer.invoke('badge:set', count),
  signalReady: () => ipcRenderer.invoke('app:ready'),
  setTitleBarTheme: (dark) => ipcRenderer.invoke('window:titleBarTheme', dark),
  onDeepLink: (cb) => {
    const listener = (_: unknown, url: string) => cb(url);
    ipcRenderer.on('app:deepLink', listener);
    return () => ipcRenderer.removeListener('app:deepLink', listener);
  },
  onNotificationClick: (cb) => {
    const listener = (_: unknown, target: { hostId?: string; sessionId?: string }) => cb(target);
    ipcRenderer.on('notify:click', listener);
    return () => ipcRenderer.removeListener('notify:click', listener);
  },
  onWindowFocus: (cb) => {
    const listener = () => cb();
    ipcRenderer.on('window:focus', listener);
    return () => ipcRenderer.removeListener('window:focus', listener);
  },
  onFullScreenChange: (cb) => {
    const listener = (_: unknown, full: boolean) => cb(Boolean(full));
    ipcRenderer.on('window:fullScreen', listener);
    return () => ipcRenderer.removeListener('window:fullScreen', listener);
  },
  onAppCommand: (cb) => {
    const listener = (_: unknown, command: string) => cb(command);
    ipcRenderer.on('app:command', listener);
    return () => ipcRenderer.removeListener('app:command', listener);
  },
};

contextBridge.exposeInMainWorld('agentcDesktop', bridge);
