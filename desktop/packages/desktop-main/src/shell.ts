import {
  app,
  BrowserWindow,
  clipboard,
  Menu,
  shell,
  type MenuItemConstructorOptions,
  type Session,
  type WebContents,
} from 'electron';
import {
  buildContextMenuModel,
  isAppDocument,
  isExternalUrl,
  pickDefaultSpellLanguage,
  spellLanguageChoices,
} from './shell-policy.js';

/**
 * Under automated tests nothing is really opened (there is no browser to open);
 * the addresses are recorded so a test can check what would have been.
 */
const recordedExternal: string[] | null = process.env.AGENTC_DESKTOP_TEST ? [] : null;
if (recordedExternal) {
  (globalThis as unknown as { __agentcOpenedExternal: string[] }).__agentcOpenedExternal = recordedExternal;
}

/** Opens web and mail links in the user's own browser or mail client; ignores everything else. */
export function openExternalSafe(raw: string): void {
  if (!isExternalUrl(raw)) return;
  if (recordedExternal) {
    recordedExternal.push(raw);
    return;
  }
  void shell.openExternal(raw).catch(() => {
    // No handler registered for the scheme: nothing useful to do.
  });
}

function languageLabel(code: string): string {
  try {
    const name = new Intl.DisplayNames(['en'], { type: 'language' }).of(code);
    if (name && name !== code) return name;
  } catch {
    // fall through to the bare code
  }
  return code;
}

function spellingSubmenu(ses: Session): MenuItemConstructorOptions[] {
  const active = ses.getSpellCheckerLanguages();
  const choices = spellLanguageChoices(ses.availableSpellCheckerLanguages, active, app.getLocale());
  const items: MenuItemConstructorOptions[] = [
    {
      label: 'Check spelling while typing',
      type: 'checkbox',
      checked: ses.isSpellCheckerEnabled(),
      click: (item) => ses.setSpellCheckerEnabled(item.checked),
    },
  ];
  if (choices.length > 0) items.push({ type: 'separator' });
  for (const code of choices) {
    items.push({
      label: languageLabel(code),
      type: 'checkbox',
      checked: active.includes(code),
      click: (item) => {
        const current = ses.getSpellCheckerLanguages();
        const next = item.checked ? [...new Set([...current, code])] : current.filter((c) => c !== code);
        try {
          ses.setSpellCheckerLanguages(next);
        } catch {
          // An unsupported code would throw; the menu only offers supported ones.
        }
      },
    });
  }
  return items;
}

/**
 * Electron shows no right-click menu unless the app builds one. Without it
 * there are no spelling suggestions and no Copy or Paste with the mouse.
 */
export function installContextMenu(wc: WebContents): void {
  wc.on('context-menu', (_event, params) => {
    const model = buildContextMenuModel(params);
    if (model.length === 0) return;
    const template: MenuItemConstructorOptions[] = model.map((entry): MenuItemConstructorOptions => {
      switch (entry.kind) {
        case 'separator':
          return { type: 'separator' };
        case 'suggestion':
          return { label: entry.word, click: () => wc.replaceMisspelling(entry.word) };
        case 'noSuggestions':
          return { label: 'No spelling suggestions', enabled: false };
        case 'addToDictionary':
          return {
            label: `Add “${entry.word}” to dictionary`,
            click: () => wc.session.addWordToSpellCheckerDictionary(entry.word),
          };
        case 'openLink':
          return { label: 'Open link in browser', click: () => openExternalSafe(entry.url) };
        case 'copyLink':
          return { label: 'Copy link address', click: () => clipboard.writeText(entry.url) };
        case 'copyImage':
          return { label: 'Copy image', click: () => wc.copyImageAt(params.x, params.y) };
        case 'role':
          return { role: entry.role, enabled: entry.enabled };
        case 'spellingOptions':
          return { label: 'Spelling', submenu: spellingSubmenu(wc.session) };
      }
    });
    const owner = BrowserWindow.fromWebContents(wc) ?? undefined;
    Menu.buildFromTemplate(template).popup({ window: owner });
  });
}

/**
 * The main window must only ever show the app. A link that slips through the
 * page's own handling would otherwise replace the whole app with that page, or
 * open it in a bare second window.
 */
export function installNavigationGuards(wc: WebContents, appEntryUrl: () => string): void {
  wc.setWindowOpenHandler(({ url }) => {
    openExternalSafe(url);
    return { action: 'deny' };
  });
  wc.on('will-navigate', (event, url) => {
    if (isAppDocument(appEntryUrl(), url)) return;
    event.preventDefault();
    openExternalSafe(url);
  });
  wc.on('will-attach-webview', (_event, webPreferences) => {
    // The preview pane shows arbitrary pages: never give it our preload or Node.
    delete (webPreferences as { preload?: string }).preload;
    webPreferences.nodeIntegration = false;
    webPreferences.contextIsolation = true;
  });
}

/** Preview panes (webview tags) may browse freely, but pop-ups go to the browser. */
export function installWebviewDefaults(): void {
  app.on('web-contents-created', (_event, contents) => {
    if (contents.getType() !== 'webview') return;
    contents.setWindowOpenHandler(({ url }) => {
      openExternalSafe(url);
      return { action: 'deny' };
    });
    installContextMenu(contents);
  });
}

/** Switches on a spelling language when Chromium chose none for this locale. */
export function ensureSpellcheckLanguage(ses: Session): void {
  try {
    if (ses.getSpellCheckerLanguages().length > 0) return;
    const pick = pickDefaultSpellLanguage(ses.availableSpellCheckerLanguages, app.getLocale());
    if (pick) ses.setSpellCheckerLanguages([pick]);
  } catch {
    // Spelling is a convenience; never block startup on it.
  }
}

/**
 * Replaces Electron's default menu. The menu bar stays hidden, but its
 * shortcuts are live, and two of the defaults are harmful here: Ctrl+W closes
 * the window (in a terminal it means "delete the previous word") and Ctrl+R
 * reloads the app in the middle of whatever the user was doing.
 */
export function installApplicationMenu(opts: { onQuit: () => void }): void {
  const template: MenuItemConstructorOptions[] = [
    {
      label: 'File',
      submenu: [
        { role: 'close', label: 'Close Window', accelerator: 'CmdOrCtrl+Shift+W' },
        { label: 'Quit', accelerator: 'CmdOrCtrl+Q', click: opts.onQuit },
      ],
    },
    {
      label: 'Edit',
      submenu: [
        { role: 'undo' },
        { role: 'redo' },
        { type: 'separator' },
        { role: 'cut' },
        { role: 'copy' },
        { role: 'paste' },
        { role: 'selectAll' },
      ],
    },
    {
      label: 'View',
      submenu: [
        { role: 'reload', accelerator: 'CmdOrCtrl+Shift+R' },
        { role: 'toggleDevTools' },
        { type: 'separator' },
        { role: 'resetZoom' },
        { role: 'zoomIn' },
        // Ctrl+= without Shift, which is what most keyboards send for "zoom in".
        { role: 'zoomIn', accelerator: 'CmdOrCtrl+=', visible: false },
        { role: 'zoomOut' },
        { type: 'separator' },
        { role: 'togglefullscreen' },
      ],
    },
    {
      label: 'Window',
      submenu: [{ role: 'minimize' }],
    },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}
