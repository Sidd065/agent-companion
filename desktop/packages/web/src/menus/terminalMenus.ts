import { copyEntry, SEPARATOR, type MenuEntry } from '../utils/contextMenu.js';

export interface TerminalMenuInput {
  /** Text selected in the terminal view itself (Shift+drag). */
  selection: string;
  /**
   * What the last mouse selection copied. Selecting with the mouse copies at once (the terminal's own program
   * does it), so there is usually nothing left to "copy": this offers it again in case the clipboard has moved on.
   */
  lastCopied: string;
  name: string;
  cwd?: string;
  /** The program has ended; the view shows what it left. */
  dead: boolean;
  mac: boolean;
  copied: (what: string) => void;
  paste: () => void;
  selectAll: () => void;
  quote: (text: string) => void;
  newShell: () => void;
  rename: () => void;
  kill: () => void;
}

/** Inside a terminal. */
export function terminalMenu(t: TerminalMenuInput): MenuEntry[] {
  const picked = t.selection || t.lastCopied;
  return [
    t.selection
      ? copyEntry('Copy', t.selection, () => t.copied('Selection'))
      : copyEntry('Copy the last selection again', t.lastCopied, () => t.copied('Selection')),
    { label: 'Paste', accelerator: t.mac ? 'Cmd+V' : 'Ctrl+Shift+V', enabled: !t.dead, run: t.paste },
    { label: 'Select everything on screen', run: t.selectAll },
    SEPARATOR,
    picked ? { label: 'Quote selection in my message', run: () => t.quote(picked) } : null,
    copyEntry('Copy folder path', t.cwd, () => t.copied('Folder path')),
    SEPARATOR,
    { label: 'New terminal', run: t.newShell },
    { label: 'Rename terminal…', run: t.rename },
    { label: t.dead ? 'Close terminal' : 'End terminal…', run: t.kill },
  ];
}

export interface TerminalTabMenuInput {
  name: string;
  cwd?: string;
  dead: boolean;
  selected: boolean;
  /** The conversation this terminal runs, when it runs one. */
  openConversation?: () => void;
  copied: (what: string) => void;
  select: () => void;
  rename: () => void;
  kill: () => void;
  newShell: () => void;
}

/** A terminal's tab. */
export function terminalTabMenu(t: TerminalTabMenuInput): MenuEntry[] {
  return [
    !t.selected && { label: 'Show', run: t.select },
    { label: 'Rename…', run: t.rename },
    t.openConversation && { label: 'Open its conversation as a thread', run: t.openConversation },
    SEPARATOR,
    copyEntry('Copy name', t.name, () => t.copied('Name')),
    copyEntry('Copy folder path', t.cwd, () => t.copied('Folder path')),
    SEPARATOR,
    { label: 'New terminal', run: t.newShell },
    { label: t.dead ? 'Close terminal' : 'End terminal…', run: t.kill },
  ];
}
