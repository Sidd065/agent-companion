import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  ipcMain,
  Menu,
  nativeImage,
  Notification,
  screen,
  Tray,
  type NativeImage,
} from 'electron';
import { execFile, spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import type { PairedHostCredentials } from '@agentc/protocol';
import { detectLocalDaemon, requestLocalPairLink } from './local-daemon.js';
import {
  ensureSpellcheckLanguage,
  installAppContextMenus,
  installApplicationMenu,
  installContextMenu,
  installNavigationGuards,
  installWebviewDefaults,
  openExternalSafe,
} from './shell.js';
import { editorLaunch, editorsFor, sanitizeFileName, type EditorDef } from './shell-policy.js';
import { openDesktopStores, type DesktopStores, type WindowBounds } from './storage.js';
import { Updater } from './updater.js';

// Pre-ready Linux desktop identity (before app.whenReady!).
app.setName('Agent Companion');
if (process.platform === 'linux') {
  try {
    (app as unknown as { setDesktopName?: (n: string) => void }).setDesktopName?.('agent-companion.desktop');
  } catch {
    // ignore
  }
}

const isTestMode = Boolean(process.env.AGENTC_DESKTOP_TEST || process.env.AGENTC_DESKTOP_CONFIG_DIR);
const isMac = process.platform === 'darwin';
// The version the window shows and reports to the daemon is the one that was packaged (the same one the
// updater compares), not a number written into the source.
if (app.isPackaged && !process.env.AGENTC_DESKTOP_VERSION) {
  process.env.AGENTC_DESKTOP_VERSION = app.getVersion();
}
const gotLock = isTestMode ? true : app.requestSingleInstanceLock();
if (!gotLock) {
  app.quit();
}

let mainWindow: BrowserWindow | null = null;
let tray: Tray | null = null;
let stores: DesktopStores;
let updater: Updater | null = null;
let rendererReady = false;
let quitting = false;
const pendingDeepLinks: string[] = [];
const pendingCommands: string[] = [];

function extractDeepLink(argv: string[]): string | null {
  for (const a of argv) {
    if (a.startsWith('agentc://')) return a;
  }
  return null;
}

const startupLink = extractDeepLink(process.argv);
if (startupLink) pendingDeepLinks.push(startupLink);

function deliverDeepLink(link: string): void {
  if (rendererReady && mainWindow && !mainWindow.isDestroyed()) {
    mainWindow.webContents.send('app:deepLink', link);
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
  } else {
    pendingDeepLinks.push(link);
  }
}

app.on('second-instance', (_ev, argv) => {
  const link = extractDeepLink(argv);
  if (link) deliverDeepLink(link);
  if (mainWindow && !mainWindow.isDestroyed()) {
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
  }
});

app.on('open-url', (ev, url) => {
  ev.preventDefault();
  if (url.startsWith('agentc://')) deliverDeepLink(url);
});

function clampBounds(b: WindowBounds): WindowBounds {
  const displays = screen.getAllDisplays();
  const width = Math.max(400, Math.min(b.width || 1380, 3840));
  const height = Math.max(360, Math.min(b.height || 860, 2160));
  if (typeof b.x === 'number' && typeof b.y === 'number') {
    const visible = displays.some((d) => {
      const wa = d.workArea;
      return b.x! < wa.x + wa.width - 80 && b.x! + width > wa.x + 80 && b.y! < wa.y + wa.height - 80 && b.y! + height > wa.y + 80;
    });
    if (visible) return { x: b.x, y: b.y, width, height, maximized: b.maximized };
  }
  return { width, height, maximized: b.maximized };
}

function getWebDistIndex(): string {
  // Packaged inside resources/web/index.html or workspace ../web/dist/index.html
  const prodPath = path.join(process.resourcesPath, 'web', 'index.html');
  if (fs.existsSync(prodPath)) return prodPath;
  return path.resolve(__dirname, '../../web/dist/index.html');
}

function createMainWindow(): BrowserWindow {
  const saved = clampBounds(stores.bounds.read());
  const win = new BrowserWindow({
    x: saved.x,
    y: saved.y,
    width: saved.width,
    height: saved.height,
    minWidth: 400,
    minHeight: 360,
    show: false,
    backgroundColor: '#0c0d10',
    autoHideMenuBar: true,
    titleBarStyle: process.platform === 'linux' ? 'hidden' : 'hiddenInset',
    // macOS: the three window buttons, centred in the app's own 38px title bar (the page leaves room for them).
    ...(isMac ? { trafficLightPosition: { x: 14, y: 12 } } : {}),
    titleBarOverlay: {
      // #01000000 avoids Chromium Linux's #00000000 transparent overlay bug.
      color: '#01000000',
      symbolColor: '#a1a1aa',
      height: 38,
    },
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      webviewTag: true,
    },
  });

  if (saved.maximized) win.maximize();

  // Persist window bounds with 500ms debounce, ignoring minimized state.
  let boundsTimer: ReturnType<typeof setTimeout> | null = null;
  const saveBounds = () => {
    if (win.isDestroyed() || win.isMinimized()) return;
    if (boundsTimer) clearTimeout(boundsTimer);
    boundsTimer = setTimeout(() => {
      if (win.isDestroyed() || win.isMinimized()) return;
      const nb = win.getNormalBounds();
      stores.bounds.write({
        x: nb.x,
        y: nb.y,
        width: nb.width,
        height: nb.height,
        maximized: win.isMaximized(),
      });
    }, 500);
  };
  win.on('resize', saveBounds);
  win.on('move', saveBounds);
  win.on('maximize', saveBounds);
  win.on('unmaximize', saveBounds);

  // Ctrl+W is no longer intercepted here: in a terminal it deletes the previous
  // word and must reach the shell. The application menu (shell.ts) drops the
  // default "close window" shortcut, and the page closes its own tabs.
  const devUrl = process.env.AGENTC_DEV_URL;
  const entryUrl = devUrl || pathToFileURL(getWebDistIndex()).toString();
  installNavigationGuards(win.webContents, () => entryUrl);
  installContextMenu(win.webContents);

  win.on('focus', () => {
    try {
      app.setBadgeCount(0);
    } catch {
      // ignore
    }
    win.webContents.send('window:focus');
  });

  win.on('close', (ev) => {
    const settings = stores.settings.read();
    // "Keep running when the window is closed": in the tray on Linux, in the Dock on a Mac. The window is
    // only hidden, so the connections stay up and notifications keep coming.
    if (!quitting && settings.closeToTray === true && (tray || isMac)) {
      ev.preventDefault();
      if (isMac && win.isFullScreen()) {
        // Hiding a full-screen window leaves an empty black screen behind on macOS.
        win.once('leave-full-screen', () => win.hide());
        win.setFullScreen(false);
      } else {
        win.hide();
      }
    }
  });
  win.on('closed', () => {
    // On a Mac the app lives on without a window; the next one starts from scratch.
    if (mainWindow === win) {
      mainWindow = null;
      rendererReady = false;
    }
  });
  // The window buttons disappear in full screen on macOS, and with them the room the title bar keeps for them.
  win.on('enter-full-screen', () => win.webContents.send('window:fullScreen', true));
  win.on('leave-full-screen', () => win.webContents.send('window:fullScreen', false));

  win.once('ready-to-show', () => {
    win.show();
  });

  if (devUrl) {
    void win.loadURL(devUrl);
  } else {
    void win.loadFile(getWebDistIndex());
  }

  return win;
}

const KNOWN_EDITORS = editorsFor(process.platform);

/** Whether the editor is installed: a command on the PATH, or on macOS a program the system knows by name. */
function editorAvailable(ed: EditorDef): Promise<boolean> {
  return new Promise((resolve) => {
    if (isMac && ed.macApp) execFile('/usr/bin/open', ['-Ra', ed.macApp], (err) => resolve(!err));
    else execFile('which', [ed.command], (err) => resolve(!err));
  });
}

/**
 * The tray's picture: the app's icon. Packaging puts it in resources/ (packaging/build-linux.mjs); run from the
 * source tree it is the one in packaging/. Null when it cannot be found or read.
 */
function trayIcon(): NativeImage | null {
  const candidates = [path.join(process.resourcesPath, 'icon.png'), path.resolve(__dirname, '../../../packaging/icon.png')];
  for (const file of candidates) {
    if (!fs.existsSync(file)) continue;
    const img = nativeImage.createFromPath(file);
    if (!img.isEmpty()) return img.resize({ width: 32, height: 32, quality: 'best' });
  }
  return null;
}

function setupTray(): void {
  // Not on a Mac: the app has its place in the Dock there, and a tray entry without a picture is an empty gap
  // in the menu bar.
  if (isTestMode || tray || isMac) return;
  // Without a picture the tray entry is an empty gap nobody finds, and a window "closed to the tray" could not be
  // brought back: no tray then, and closing the window closes it (see 'close' above, which needs `tray`).
  const icon = trayIcon();
  if (!icon) return;
  try {
    tray = new Tray(icon);
    tray.setToolTip('Agent Companion');
    tray.setContextMenu(
      Menu.buildFromTemplate([
        {
          label: 'Show Agent Companion',
          click: () => {
            mainWindow?.show();
            mainWindow?.focus();
          },
        },
        { type: 'separator' },
        {
          label: 'Quit',
          click: () => {
            quitting = true;
            app.quit();
          },
        },
      ]),
    );
    tray.on('click', () => {
      if (mainWindow?.isVisible()) {
        mainWindow.focus();
      } else {
        mainWindow?.show();
      }
    });
  } catch {
    // Tray optional in headless/minimal environments
  }
}

function registerIpc(): void {
  ipcMain.handle('store:hosts:load', () => stores.hosts.read());
  ipcMain.handle('store:hosts:save', (_ev, hosts: PairedHostCredentials[]) => {
    stores.hosts.write(Array.isArray(hosts) ? hosts : []);
  });
  ipcMain.handle('store:settings:load', () => stores.settings.read());
  ipcMain.handle('store:settings:save', (_ev, settings: Record<string, unknown>) => {
    stores.settings.write(settings && typeof settings === 'object' ? settings : {});
  });
  ipcMain.handle('store:notes:load', () => stores.notes.read());
  ipcMain.handle('store:notes:save', (_ev, notes: Record<string, unknown>) => {
    stores.notes.write(notes && typeof notes === 'object' ? notes : {});
  });
  ipcMain.handle('local:detect', () => detectLocalDaemon());
  ipcMain.handle('local:pair', (_ev, customUrl?: string) => requestLocalPairLink(customUrl));
  ipcMain.handle('editors:list', async () => {
    const found = [];
    for (const ed of KNOWN_EDITORS) {
      if (await editorAvailable(ed)) found.push({ id: ed.id, name: ed.name, command: ed.command });
    }
    return found;
  });
  ipcMain.handle('editors:open', async (_ev, editorId: string, dirPath: string) => {
    const ed = KNOWN_EDITORS.find((e) => e.id === editorId) ?? KNOWN_EDITORS[KNOWN_EDITORS.length - 1];
    if (!dirPath) return false;
    try {
      const launch = editorLaunch(process.platform, ed, dirPath);
      const child = spawn(launch.command, launch.args, { detached: true, stdio: 'ignore' });
      child.unref();
      return true;
    } catch {
      return false;
    }
  });
  ipcMain.handle('shell:openExternal', (_ev, rawUrl: string) => {
    openExternalSafe(typeof rawUrl === 'string' ? rawUrl : '');
  });

  // Unsent messages: text per thread in one small file, attachments as separate files.
  const asRecord = (v: unknown): Record<string, unknown> =>
    v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
  ipcMain.handle('store:drafts:load', () => stores.drafts.read());
  ipcMain.handle('store:drafts:save', (_ev, drafts: unknown) => {
    stores.drafts.write(asRecord(drafts));
  });
  // Synchronous variants for the moment the window closes, when an async call may never run.
  ipcMain.on('store:drafts:saveSync', (ev, drafts: unknown) => {
    try {
      stores.drafts.write(asRecord(drafts));
    } catch {
      // nothing more can be done while closing
    }
    ev.returnValue = true;
  });
  ipcMain.handle('drafts:blob:put', (_ev, id: string, base64: string) => stores.draftBlobs.put(id, base64));
  ipcMain.handle('drafts:blob:get', (_ev, id: string) => stores.draftBlobs.get(id));
  ipcMain.handle('drafts:blob:delete', (_ev, id: string) => stores.draftBlobs.delete(id));
  ipcMain.handle('drafts:blob:prune', (_ev, keepIds: unknown) =>
    stores.draftBlobs.prune(Array.isArray(keepIds) ? (keepIds as string[]) : []),
  );

  // Where the user was (open thread, panels, sizes), restored on the next start.
  ipcMain.handle('store:ui:load', () => stores.ui.read());
  ipcMain.handle('store:ui:save', (_ev, state: unknown) => {
    stores.ui.write(asRecord(state));
  });
  ipcMain.on('store:ui:saveSync', (ev, state: unknown) => {
    try {
      stores.ui.write(asRecord(state));
    } catch {
      // nothing more can be done while closing
    }
    ev.returnValue = true;
  });

  // The terminal needs the clipboard without relying on browser paste shortcuts.
  // The "selection" is Linux's second clipboard: what is selected, pasted with a middle click. Other systems
  // have none, and Electron would quietly use the ordinary clipboard instead: selecting text in a terminal
  // would then overwrite what the user had copied.
  const hasSelectionClipboard = process.platform === 'linux';
  ipcMain.handle('clipboard:readText', (_ev, selection?: boolean) => {
    if (selection && !hasSelectionClipboard) return '';
    return clipboard.readText(selection ? 'selection' : 'clipboard');
  });
  ipcMain.handle('clipboard:writeText', (_ev, text: string, selection?: boolean) => {
    if (typeof text !== 'string' || (selection && !hasSelectionClipboard)) return;
    clipboard.writeText(text, selection ? 'selection' : 'clipboard');
  });

  // While the remote desktop has the keyboard, the keys are its: Ctrl+W there closes a window on the other
  // computer, not a tab here. The application menu's shortcuts are what would get in before the page.
  ipcMain.handle('keyboard:capture', (ev, on: boolean) => {
    ev.sender.setIgnoreMenuShortcuts(Boolean(on));
  });

  ipcMain.handle('file:saveText', async (_ev, opts: { defaultName?: string; text?: string }) => {
    const text = typeof opts?.text === 'string' ? opts.text : '';
    const name = sanitizeFileName(opts?.defaultName ?? '', 'conversation.md');
    try {
      // Automated tests cannot click through a native dialog: they name a folder instead.
      const testDir = isTestMode ? process.env.AGENTC_DESKTOP_SAVE_DIR : undefined;
      if (testDir) {
        const filePath = path.join(testDir, name);
        await fs.promises.mkdir(testDir, { recursive: true });
        await fs.promises.writeFile(filePath, text, 'utf8');
        return { saved: true, path: filePath };
      }
      const target = { defaultPath: path.join(app.getPath('downloads'), name) };
      const res =
        mainWindow && !mainWindow.isDestroyed()
          ? await dialog.showSaveDialog(mainWindow, target)
          : await dialog.showSaveDialog(target);
      if (res.canceled || !res.filePath) return { saved: false };
      await fs.promises.writeFile(res.filePath, text, 'utf8');
      return { saved: true, path: res.filePath };
    } catch (err) {
      return { saved: false, error: (err as Error).message };
    }
  });
  // A picture from a right-click menu: onto the clipboard, or into a file the user names.
  ipcMain.handle('clipboard:copyImageAt', (ev, x: number, y: number) => {
    if (!Number.isFinite(x) || !Number.isFinite(y)) return;
    const zoom = ev.sender.getZoomFactor() || 1;
    ev.sender.copyImageAt(Math.round(x * zoom), Math.round(y * zoom));
  });
  ipcMain.handle('file:saveBinary', async (_ev, opts: { defaultName?: string; base64?: string }) => {
    const name = sanitizeFileName(opts?.defaultName ?? '', 'picture.png');
    try {
      const data = Buffer.from(typeof opts?.base64 === 'string' ? opts.base64 : '', 'base64');
      if (data.length === 0) return { saved: false, error: 'Nothing to save.' };
      const testDir = isTestMode ? process.env.AGENTC_DESKTOP_SAVE_DIR : undefined;
      if (testDir) {
        const filePath = path.join(testDir, name);
        await fs.promises.mkdir(testDir, { recursive: true });
        await fs.promises.writeFile(filePath, data);
        return { saved: true, path: filePath };
      }
      const target = { defaultPath: path.join(app.getPath('downloads'), name) };
      const res =
        mainWindow && !mainWindow.isDestroyed()
          ? await dialog.showSaveDialog(mainWindow, target)
          : await dialog.showSaveDialog(target);
      if (res.canceled || !res.filePath) return { saved: false };
      await fs.promises.writeFile(res.filePath, data);
      return { saved: true, path: res.filePath };
    } catch (err) {
      return { saved: false, error: (err as Error).message };
    }
  });
  ipcMain.handle('notify:show', (_ev, opts: { title: string; body: string; hostId?: string; sessionId?: string }) => {
    if (process.env.AGENTC_DESKTOP_TEST) {
      // Tests read what would have been shown instead of raising notifications on the machine they run on.
      const g = globalThis as unknown as { __agentcNotifications?: Array<typeof opts> };
      (g.__agentcNotifications ??= []).push(opts);
      return;
    }
    if (!Notification.isSupported()) return;
    try {
      const n = new Notification({ title: opts.title, body: opts.body });
      n.on('click', () => {
        if (mainWindow && !mainWindow.isDestroyed()) {
          if (mainWindow.isMinimized()) mainWindow.restore();
          mainWindow.show();
          mainWindow.focus();
          mainWindow.webContents.send('notify:click', { hostId: opts.hostId, sessionId: opts.sessionId });
        }
      });
      n.show();
    } catch {
      // Never block or crash on dead D-Bus notification daemon
    }
  });
  ipcMain.handle('badge:set', (_ev, count: number) => {
    try {
      app.setBadgeCount(Math.max(0, Math.floor(count)));
    } catch {
      // ignore
    }
  });
  ipcMain.handle('window:titleBarTheme', (_ev, dark: boolean) => {
    try {
      mainWindow?.setTitleBarOverlay({
        color: '#01000000',
        symbolColor: dark ? '#a1a1aa' : '#52525b',
        height: 38,
      });
    } catch {
      // ignore
    }
  });
  // Updating the app itself.
  ipcMain.handle('update:state', () => updater?.snapshot ?? null);
  ipcMain.handle('update:check', () => updater?.check() ?? null);
  ipcMain.handle('update:install', () => updater?.update() ?? null);
  ipcMain.handle('update:restart', () => updater?.restart());
  ipcMain.handle('update:openPage', () => updater?.openPage());
  ipcMain.handle('update:showFile', () => updater?.showFile());

  ipcMain.handle('app:ready', () => {
    rendererReady = true;
    while (pendingDeepLinks.length > 0) {
      const next = pendingDeepLinks.shift();
      if (next && mainWindow && !mainWindow.isDestroyed()) {
        mainWindow.webContents.send('app:deepLink', next);
      }
    }
    while (pendingCommands.length > 0) {
      const next = pendingCommands.shift();
      if (next && mainWindow && !mainWindow.isDestroyed()) mainWindow.webContents.send('app:command', next);
    }
  });
}

app.whenReady().then(() => {
  process.env.HOSTNAME = os.hostname();
  const configDir = process.env.AGENTC_DESKTOP_CONFIG_DIR || path.join(app.getPath('userData'), 'agentc-desktop');
  stores = openDesktopStores(configDir);
  updater = new Updater(path.join(configDir, 'updates'), (state) => {
    if (mainWindow && !mainWindow.isDestroyed()) mainWindow.webContents.send('update:changed', state);
  });
  // On by default; "Check for updates automatically" in Settings switches it off.
  updater.schedule(() => (stores.settings.read() as { autoUpdateCheck?: boolean }).autoUpdateCheck !== false);
  registerIpc();
  installAppContextMenus();
  installApplicationMenu({
    onCommand: (command) => {
      if (command === 'quit') {
        quitting = true;
        app.quit();
        return;
      }
      // Settings and New Thread from the Mac menu bar: the page does those. Bring the window back first when
      // it was closed to the Dock.
      if (!mainWindow || mainWindow.isDestroyed()) mainWindow = createMainWindow();
      mainWindow.show();
      mainWindow.focus();
      // A window that was only just opened is told once its page says it is ready (as with pairing links).
      if (rendererReady) mainWindow.webContents.send('app:command', command);
      else pendingCommands.push(command);
    },
  });
  installWebviewDefaults();
  setupTray();
  mainWindow = createMainWindow();
  ensureSpellcheckLanguage(mainWindow.webContents.session);

  // macOS: a click on the Dock icon. Brings back the window that was closed to the Dock, or opens a new one.
  app.on('activate', () => {
    if (BrowserWindow.getAllWindows().length === 0) {
      mainWindow = createMainWindow();
    } else if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.show();
      mainWindow.focus();
    }
  });
});

app.on('before-quit', () => {
  quitting = true;
});

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') {
    app.quit();
  }
});
