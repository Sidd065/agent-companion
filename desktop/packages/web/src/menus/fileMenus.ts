import { copyEntry, SEPARATOR, type MenuEntry } from '../utils/contextMenu.js';

/** `path` as seen from `base`, when it lies inside it; '' otherwise. */
export function relativeTo(base: string, path: string): string {
  const b = base.replace(/\/+$/, '');
  if (!b || !path.startsWith(`${b}/`)) return '';
  return path.slice(b.length + 1);
}

export interface FileEntryMenuInput {
  name: string;
  path: string;
  isDir: boolean;
  /** The folder the open thread works in: paths are also offered relative to it. */
  threadDir?: string;
  /** Home folders and the like, which the panel does not rename or delete. */
  isProtected: boolean;
  copied: (what: string) => void;
  open: () => void;
  mention: () => void;
  newThreadHere: () => void;
  openTerminalHere: () => void;
  rename: () => void;
  remove: () => void;
}

/** A file or folder in the Files panel. */
export function fileEntryMenu(f: FileEntryMenuInput): MenuEntry[] {
  const rel = f.threadDir ? relativeTo(f.threadDir, f.path) : '';
  return [
    { label: f.isDir ? 'Open folder' : 'Open', run: f.open },
    { label: 'Mention in my message', run: f.mention },
    SEPARATOR,
    copyEntry('Copy path', f.path, () => f.copied('Path')),
    copyEntry('Copy path from the thread\'s folder', rel, () => f.copied('Path')),
    copyEntry('Copy name', f.name, () => f.copied('Name')),
    SEPARATOR,
    f.isDir && { label: 'New thread in this folder', run: f.newThreadHere },
    f.isDir && { label: 'Open a terminal here', run: f.openTerminalHere },
    SEPARATOR,
    !f.isProtected && { label: 'Rename…', run: f.rename },
    !f.isProtected && { label: 'Delete…', run: f.remove },
  ];
}

export interface FileListMenuInput {
  dir: string;
  showHidden: boolean;
  copied: (what: string) => void;
  newFile: () => void;
  newFolder: () => void;
  upload: () => void;
  refresh: () => void;
  toggleHidden: () => void;
  newThreadHere: () => void;
  openTerminalHere: () => void;
}

/** The folder being shown: a right-click beside the files. */
export function fileListMenu(d: FileListMenuInput): MenuEntry[] {
  return [
    { label: 'New file…', run: d.newFile },
    { label: 'New folder…', run: d.newFolder },
    { label: 'Upload a file…', run: d.upload },
    SEPARATOR,
    { label: 'New thread in this folder', enabled: Boolean(d.dir), run: d.newThreadHere },
    { label: 'Open a terminal here', enabled: Boolean(d.dir), run: d.openTerminalHere },
    copyEntry('Copy folder path', d.dir, () => d.copied('Folder path')),
    SEPARATOR,
    { label: 'Show hidden files', checked: d.showHidden, run: d.toggleHidden },
    { label: 'Refresh', run: d.refresh },
  ];
}

export interface FileLineMenuInput {
  path: string;
  line: number;
  text: string;
  selection: string;
  copied: (what: string) => void;
  quote: () => void;
}

/** A line of a file being read. */
export function fileLineMenu(l: FileLineMenuInput): MenuEntry[] {
  return [
    copyEntry('Copy selection', l.selection, () => l.copied('Selection')),
    copyEntry('Copy line', l.text, () => l.copied('Line')),
    copyEntry('Copy path and line number', `${l.path}:${l.line}`, () => l.copied('Location')),
    SEPARATOR,
    { label: 'Quote line in my message', run: l.quote },
  ];
}

export interface PanelTabMenuInput {
  title: string;
  count: number;
  /** A tab was closed earlier and can come back. */
  canReopen: boolean;
  maximized: boolean;
  mac: boolean;
  close: () => void;
  closeOthers: () => void;
  closeAll: () => void;
  reopen: () => void;
  toggleMaximized: () => void;
}

/** A tab of the side panel. */
export function panelTabMenu(t: PanelTabMenuInput): MenuEntry[] {
  return [
    { label: 'Close tab', accelerator: t.mac ? 'Cmd+W' : 'Ctrl+W', run: t.close },
    { label: 'Close other tabs', enabled: t.count > 1, run: t.closeOthers },
    { label: 'Close all tabs', run: t.closeAll },
    SEPARATOR,
    { label: 'Reopen closed tab', enabled: t.canReopen, run: t.reopen },
    { label: t.maximized ? 'Back to side by side' : 'Use the whole window', run: t.toggleMaximized },
  ];
}
