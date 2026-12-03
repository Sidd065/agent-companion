/**
 * Decisions the desktop shell makes about links, navigation, the right-click
 * menu and spelling languages. Kept free of Electron imports so the rules can
 * be unit tested; shell.ts turns them into real menus and handlers.
 */

const EXTERNAL_PROTOCOLS = new Set(['http:', 'https:', 'mailto:']);

/** True for URLs that belong in the user's browser or mail client. */
export function isExternalUrl(raw: string | undefined | null): boolean {
  if (!raw) return false;
  try {
    return EXTERNAL_PROTOCOLS.has(new URL(raw).protocol);
  } catch {
    return false;
  }
}

/**
 * True when `target` is the app's own page (a reload, or a change of hash or
 * query). Every other navigation of the main window would replace the app.
 */
export function isAppDocument(appEntryUrl: string, target: string): boolean {
  try {
    const a = new URL(appEntryUrl);
    const b = new URL(target);
    return a.protocol === b.protocol && a.host === b.host && a.pathname === b.pathname;
  } catch {
    return false;
  }
}

export interface ContextParamsLike {
  misspelledWord?: string;
  dictionarySuggestions?: string[];
  linkURL?: string;
  selectionText?: string;
  isEditable?: boolean;
  spellcheckEnabled?: boolean;
  mediaType?: string;
  hasImageContents?: boolean;
  editFlags?: {
    canUndo?: boolean;
    canRedo?: boolean;
    canCut?: boolean;
    canCopy?: boolean;
    canPaste?: boolean;
    canSelectAll?: boolean;
  };
}

export type EditRole = 'undo' | 'redo' | 'cut' | 'copy' | 'paste' | 'selectAll';

export type ContextMenuEntry =
  | { kind: 'separator' }
  | { kind: 'suggestion'; word: string }
  | { kind: 'noSuggestions' }
  | { kind: 'addToDictionary'; word: string }
  | { kind: 'openLink'; url: string }
  | { kind: 'copyLink'; url: string }
  | { kind: 'copyImage' }
  | { kind: 'role'; role: EditRole; enabled: boolean }
  | { kind: 'spellingOptions' };

const MAX_SUGGESTIONS = 6;

/** What the right-click menu contains for a given click, top to bottom. */
export function buildContextMenuModel(p: ContextParamsLike): ContextMenuEntry[] {
  const out: ContextMenuEntry[] = [];
  const sep = () => out.push({ kind: 'separator' });
  const flags = p.editFlags ?? {};
  const selection = (p.selectionText ?? '').trim();

  if (p.isEditable && p.misspelledWord) {
    const suggestions = (p.dictionarySuggestions ?? []).slice(0, MAX_SUGGESTIONS);
    if (suggestions.length === 0) out.push({ kind: 'noSuggestions' });
    for (const word of suggestions) out.push({ kind: 'suggestion', word });
    out.push({ kind: 'addToDictionary', word: p.misspelledWord });
    sep();
  }

  if (isExternalUrl(p.linkURL)) {
    out.push({ kind: 'openLink', url: p.linkURL! });
    out.push({ kind: 'copyLink', url: p.linkURL! });
    sep();
  }

  if (p.mediaType === 'image' && p.hasImageContents !== false) {
    out.push({ kind: 'copyImage' });
    sep();
  }

  if (p.isEditable) {
    out.push({ kind: 'role', role: 'undo', enabled: Boolean(flags.canUndo) });
    out.push({ kind: 'role', role: 'redo', enabled: Boolean(flags.canRedo) });
    sep();
    out.push({ kind: 'role', role: 'cut', enabled: Boolean(flags.canCut) });
    out.push({ kind: 'role', role: 'copy', enabled: Boolean(flags.canCopy) });
    out.push({ kind: 'role', role: 'paste', enabled: flags.canPaste !== false });
    out.push({ kind: 'role', role: 'selectAll', enabled: flags.canSelectAll !== false });
    if (p.spellcheckEnabled) {
      sep();
      out.push({ kind: 'spellingOptions' });
    }
  } else if (selection) {
    out.push({ kind: 'role', role: 'copy', enabled: true });
  }

  // No leading, trailing or doubled separators.
  const tidy: ContextMenuEntry[] = [];
  for (const e of out) {
    if (e.kind === 'separator' && (tidy.length === 0 || tidy[tidy.length - 1]!.kind === 'separator')) continue;
    tidy.push(e);
  }
  while (tidy.length > 0 && tidy[tidy.length - 1]!.kind === 'separator') tidy.pop();
  return tidy;
}

/**
 * The spelling language to switch on when none is active. Chromium ships no
 * dictionary for some locales (en-IN, for one), and then checks nothing at all.
 */
export function pickDefaultSpellLanguage(available: string[], locale: string): string | null {
  if (available.length === 0) return null;
  const has = (code: string) => available.includes(code);
  const loc = (locale || 'en-US').replace('_', '-');
  if (has(loc)) return loc;
  const [lang, region] = loc.split('-');
  if (lang === 'en') {
    const american = !region || ['US', 'CA', 'PH'].includes(region.toUpperCase());
    if (american && has('en-US')) return 'en-US';
    if (has('en-GB')) return 'en-GB';
    if (has('en-US')) return 'en-US';
  }
  if (lang && has(lang)) return lang;
  const sameLanguage = available.find((a) => a.split('-')[0] === lang);
  if (sameLanguage) return sameLanguage;
  return has('en-US') ? 'en-US' : available[0]!;
}

/** Languages offered in the spelling submenu: the active ones, the locale's, then common English. */
export function spellLanguageChoices(available: string[], active: string[], locale: string): string[] {
  const out: string[] = [];
  const add = (code: string | null | undefined) => {
    if (code && available.includes(code) && !out.includes(code)) out.push(code);
  };
  for (const a of active) add(a);
  add(pickDefaultSpellLanguage(available, locale));
  const lang = (locale || '').replace('_', '-').split('-')[0];
  for (const a of available) if (lang && a.split('-')[0] === lang) add(a);
  for (const a of ['en-US', 'en-GB', 'en-AU', 'en-CA']) add(a);
  return out.slice(0, 8);
}

const BLOB_ID_RE = /^[A-Za-z0-9_-]{1,96}$/;

/** Attachment ids become file names, so only a strict alphabet is accepted. */
export function isSafeBlobId(id: unknown): id is string {
  return typeof id === 'string' && BLOB_ID_RE.test(id);
}

/** A file name the user can keep: no path separators or control characters. */
export function sanitizeFileName(raw: string, fallback = 'export.md'): string {
  const cleaned = (raw || '')
    .replace(/[\u0000-\u001f\u007f/\\:*?"<>|]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    // No leading dots: the file must not be hidden, and "../" must not survive in any form.
    .replace(/^[.\s]+/, '');
  if (!cleaned) return fallback;
  return cleaned.length > 120 ? cleaned.slice(0, 120).trim() : cleaned;
}

/** One entry of a menu the page asks the main process to show (see the page's utils/contextMenu.ts). */
export interface AppMenuItem {
  id?: string;
  label?: string;
  type?: 'separator' | 'checkbox';
  enabled?: boolean;
  checked?: boolean;
  accelerator?: string;
  submenu?: AppMenuItem[];
}

const MENU_MAX_ITEMS = 120;
const MENU_MAX_DEPTH = 3;
const MENU_ID_RE = /^[0-9.]{1,24}$/;
const MENU_ACCELERATOR_RE = /^[A-Za-z0-9+=,.\-\[\]\/;'`\\ ]{1,40}$/;

/**
 * A menu description from the page, reduced to what a menu may contain. The page is the app's own code, but it
 * also shows text from agents and files: nothing it sends is trusted further than "labels and ids".
 */
export function sanitizeAppMenu(raw: unknown): AppMenuItem[] {
  let budget = MENU_MAX_ITEMS;
  const walk = (list: unknown, depth: number): AppMenuItem[] => {
    if (!Array.isArray(list) || depth > MENU_MAX_DEPTH) return [];
    const out: AppMenuItem[] = [];
    for (const entry of list) {
      if (budget <= 0) break;
      if (!entry || typeof entry !== 'object') continue;
      const e = entry as Record<string, unknown>;
      if (e.type === 'separator') {
        if (out.length > 0 && out[out.length - 1]!.type !== 'separator') out.push({ type: 'separator' });
        continue;
      }
      const label = typeof e.label === 'string' ? e.label.replace(/[\u0000-\u001f\u007f]+/g, ' ').trim().slice(0, 160) : '';
      if (!label) continue;
      budget--;
      const item: AppMenuItem = { label };
      if (Array.isArray(e.submenu)) {
        const sub = walk(e.submenu, depth + 1);
        if (sub.length === 0) continue;
        item.submenu = sub;
      } else {
        if (typeof e.id !== 'string' || !MENU_ID_RE.test(e.id)) continue;
        item.id = e.id;
      }
      if (e.enabled === false) item.enabled = false;
      if (e.type === 'checkbox') {
        item.type = 'checkbox';
        item.checked = e.checked === true;
      }
      if (typeof e.accelerator === 'string' && MENU_ACCELERATOR_RE.test(e.accelerator)) item.accelerator = e.accelerator;
      out.push(item);
    }
    while (out.length > 0 && out[out.length - 1]!.type === 'separator') out.pop();
    return out;
  };
  return walk(raw, 1);
}


/** What an entry of the application menu does when it is not one of the system's standard roles. */
export type AppMenuCommand = 'quit' | 'settings' | 'new-thread';

export interface AppMenuEntry {
  type?: 'separator';
  /** One of Electron's menu roles ("copy", "minimize", "hide", ...). */
  role?: string;
  label?: string;
  accelerator?: string;
  command?: AppMenuCommand;
  visible?: boolean;
  submenu?: AppMenuEntry[];
}

/**
 * The application menu, as data.
 *
 * On Linux the menu bar is hidden and the menu exists for its shortcuts. Two of Electron's defaults are harmful
 * here and are left out: Ctrl+W closes the window (in a terminal it means "delete the previous word") and
 * Ctrl+R reloads the app in the middle of whatever the user was doing.
 *
 * On macOS the menu is on screen, at the top, and a Mac program is expected to have one that reads like every
 * other: a first menu named after the program (About, Settings, Services, Hide, Quit), then File, Edit, View
 * and Window. Without the Edit menu, ⌘C and ⌘V would not even work in text fields.
 */
export function applicationMenuModel(platform: string, appName: string): AppMenuEntry[] {
  const mac = platform === 'darwin';
  const sep: AppMenuEntry = { type: 'separator' };
  const edit: AppMenuEntry = {
    label: 'Edit',
    submenu: [
      { role: 'undo' },
      { role: 'redo' },
      sep,
      { role: 'cut' },
      { role: 'copy' },
      { role: 'paste' },
      ...(mac ? [{ role: 'pasteAndMatchStyle' }, { role: 'delete' }] : []),
      { role: 'selectAll' },
    ],
  };
  const view: AppMenuEntry = {
    label: 'View',
    submenu: [
      { role: 'reload', accelerator: 'CmdOrCtrl+Shift+R' },
      { role: 'toggleDevTools' },
      sep,
      { role: 'resetZoom' },
      { role: 'zoomIn' },
      // Ctrl+= without Shift, which is what most keyboards send for "zoom in".
      { role: 'zoomIn', accelerator: 'CmdOrCtrl+=', visible: false },
      { role: 'zoomOut' },
      sep,
      { role: 'togglefullscreen' },
    ],
  };
  if (!mac) {
    return [
      {
        label: 'File',
        submenu: [
          { role: 'close', label: 'Close Window', accelerator: 'CmdOrCtrl+Shift+W' },
          { label: 'Quit', accelerator: 'CmdOrCtrl+Q', command: 'quit' },
        ],
      },
      edit,
      view,
      { label: 'Window', submenu: [{ role: 'minimize' }] },
    ];
  }
  return [
    {
      label: appName,
      submenu: [
        { role: 'about' },
        sep,
        // The page has this shortcut too and takes the key first; the entry is for the mouse, and for when
        // the shortcut was changed.
        { label: 'Settings…', accelerator: 'Cmd+,', command: 'settings' },
        sep,
        { role: 'services' },
        sep,
        { role: 'hide' },
        { role: 'hideOthers' },
        { role: 'unhide' },
        sep,
        { label: `Quit ${appName}`, accelerator: 'Cmd+Q', command: 'quit' },
      ],
    },
    {
      label: 'File',
      submenu: [
        { label: 'New Thread', accelerator: 'Cmd+N', command: 'new-thread' },
        sep,
        // ⌘W closes a tab of the side panel (the page does that), as in every program with tabs; the window
        // itself takes Shift.
        { role: 'close', label: 'Close Window', accelerator: 'Cmd+Shift+W' },
      ],
    },
    edit,
    view,
    { label: 'Window', submenu: [{ role: 'minimize' }, { role: 'zoom' }, sep, { role: 'front' }] },
  ];
}

/** A program the folder of a thread can be opened in. */
export interface EditorDef {
  id: string;
  name: string;
  /** The command that opens a folder, where programs are found by command (Linux). */
  command: string;
  /** The program's name as macOS knows it, where programs are found by name. */
  macApp?: string;
}

/**
 * The editors offered by "Open in editor". On Linux they are commands on the PATH. A Mac program started from
 * the Dock has a bare PATH without `code` or `cursor` on it, so there the programs are asked for by name.
 * The last entry is the system's file manager, which is always there.
 */
export function editorsFor(platform: string): EditorDef[] {
  const editors: EditorDef[] = [
    { id: 'code', name: 'VS Code', command: 'code', macApp: 'Visual Studio Code' },
    { id: 'cursor', name: 'Cursor', command: 'cursor', macApp: 'Cursor' },
    { id: 'zed', name: 'Zed', command: 'zed', macApp: 'Zed' },
    { id: 'windsurf', name: 'Windsurf', command: 'windsurf', macApp: 'Windsurf' },
    { id: 'codium', name: 'VSCodium', command: 'codium', macApp: 'VSCodium' },
    { id: 'subl', name: 'Sublime Text', command: 'subl', macApp: 'Sublime Text' },
  ];
  if (platform === 'darwin') {
    return [...editors, { id: 'files', name: 'Finder', command: 'open' }];
  }
  return [...editors.map(({ macApp: _macApp, ...rest }) => rest), { id: 'files', name: 'Files', command: 'xdg-open' }];
}

/** How an editor is started on a folder: the program to run and its arguments. */
export function editorLaunch(platform: string, editor: EditorDef, dir: string): { command: string; args: string[] } {
  if (platform === 'darwin' && editor.macApp) return { command: 'open', args: ['-a', editor.macApp, dir] };
  return { command: editor.command, args: [dir] };
}
