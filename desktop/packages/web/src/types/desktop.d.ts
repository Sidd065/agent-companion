import type { PairedHostCredentials } from '@agentc/protocol';

export interface LocalDaemonStatus {
  available: boolean;
  socketPath?: string;
  host?: string;
  hostId?: string;
  fingerprint?: string;
  version?: string;
  listenUrl?: string;
  publicUrl?: string;
  devices?: number;
  error?: string;
}

export interface DetectedEditor {
  id: string;
  name: string;
  command: string;
}

/** Where an update of the app stands. */
export interface AppUpdateState {
  status: 'idle' | 'checking' | 'up-to-date' | 'available' | 'downloading' | 'installing' | 'installed' | 'manual' | 'error';
  current: string;
  /** How this copy was installed; `unknown` can only be pointed to the download page. */
  kind: 'deb' | 'appimage' | 'mac' | 'unknown';
  latest?: string;
  title?: string;
  notes?: string;
  pageUrl?: string;
  /** 0..1 while downloading. */
  progress?: number;
  message?: string;
  /** When the app could not install the file itself: where it is and what to run. */
  file?: string;
  command?: string;
  checkedAt?: number;
}

export interface SaveTextFileResult {
  saved: boolean;
  path?: string;
  error?: string;
}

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
  /** Saves bytes (base64) where the user says: a picture from a message, for one. */
  saveBinaryFile(opts: { defaultName: string; base64: string }): Promise<SaveTextFileResult>;
  /** Copies the picture shown at that spot of the window. */
  copyImageAt(x: number, y: number): Promise<void>;
  /** Shows a menu of the system's own at that spot of the window; resolves with the chosen entry's id, or null. */
  showContextMenu(items: ContextMenuItem[], at?: { x: number; y: number }): Promise<string | null>;
  showNotification(opts: { title: string; body: string; hostId?: string; sessionId?: string }): Promise<void>;
  setBadgeCount(count: number): Promise<void>;
  signalReady(): Promise<void>;
  setTitleBarTheme(dark: boolean): Promise<void>;
  onDeepLink(cb: (url: string) => void): () => void;
  onNotificationClick(cb: (target: { hostId?: string; sessionId?: string }) => void): () => void;
  onWindowFocus(cb: () => void): () => void;
  /** macOS: the window went into or out of full screen (its buttons are hidden there). */
  onFullScreenChange?(cb: (fullScreen: boolean) => void): () => void;
  /** An entry of the menu bar that the page carries out: "settings", "new-thread". */
  onAppCommand?(cb: (command: string) => void): () => void;
}

declare global {
  interface Window {
    agentcDesktop?: DesktopBridge;
  }
}
