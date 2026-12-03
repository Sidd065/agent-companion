import { copyEntry, SEPARATOR, type MenuEntry } from '../utils/contextMenu.js';
import type { MessagePointerContext } from './messageMenus.js';

export interface FolderMenuInput {
  path: string;
  copied: (what: string) => void;
  showInFiles: () => void;
  openTerminal: () => void;
  newThread: () => void;
}

/** A folder named somewhere on screen: the one a thread works in, for one. */
export function folderMenu(f: FolderMenuInput): MenuEntry[] {
  return [
    { label: 'Show in Files', run: f.showInFiles },
    { label: 'Open a terminal here', run: f.openTerminal },
    { label: 'New thread in this folder', run: f.newThread },
    SEPARATOR,
    copyEntry('Copy path', f.path, () => f.copied('Path')),
  ];
}

export interface RenderedTextMenuInput extends MessagePointerContext {
  copied: (what: string) => void;
  openLink: (url: string) => void;
  /** Left out where there is no message being written to quote into. */
  quote?: (text: string, label: string) => void;
  pasteIntoTerminal?: (text: string) => void;
}

const short = (text: string, n = 42) => (text.length > n ? `${text.slice(0, n).trimEnd()}…` : text);

/** Rendered text that is not a message of the thread: a side answer, a note, a document. */
export function renderedTextMenu(t: RenderedTextMenuInput): MenuEntry[] {
  return [
    t.link && { label: 'Open link in browser', run: () => t.openLink(t.link!) },
    copyEntry('Copy link address', t.link, () => t.copied('Link')),
    SEPARATOR,
    copyEntry('Copy code', t.code, () => t.copied('Code')),
    t.code && t.pasteIntoTerminal ? { label: 'Paste code into the terminal', run: () => t.pasteIntoTerminal!(t.code!) } : null,
    SEPARATOR,
    t.image?.open && { label: 'Open picture', run: t.image.open },
    t.image?.copy && { label: 'Copy picture', run: t.image.copy },
    t.image?.save && { label: 'Save picture as…', run: t.image.save },
    SEPARATOR,
    copyEntry('Copy selection', t.selection, () => t.copied('Selection')),
    t.selection && t.quote
      ? { label: 'Quote selection in my message', run: () => t.quote!(`> ${t.selection.replace(/\n/g, '\n> ')}`, short(t.selection)) }
      : null,
  ];
}

export interface TaskMenuInput {
  command: string;
  /** Still running. */
  running: boolean;
  outputOpen: boolean;
  /** What it has printed so far, when it is on screen. */
  output?: string;
  copied: (what: string) => void;
  toggleOutput: () => void;
  stop: () => void;
  pasteIntoTerminal: (text: string) => void;
}

/** A command an agent left running in the background. */
export function taskMenu(t: TaskMenuInput): MenuEntry[] {
  return [
    { label: t.outputOpen ? 'Hide output' : 'Show output', run: t.toggleOutput },
    copyEntry('Copy command', t.command, () => t.copied('Command')),
    copyEntry('Copy output', t.output, () => t.copied('Output')),
    t.command ? { label: 'Paste command into the terminal', run: () => t.pasteIntoTerminal(t.command) } : null,
    SEPARATOR,
    t.running && { label: 'Stop this command', run: t.stop },
  ];
}

export interface ScheduleMenuInput {
  name: string;
  prompt: string;
  cron: string;
  enabled: boolean;
  copied: (what: string) => void;
  runNow: () => void;
  edit: () => void;
  toggleEnabled: () => void;
  remove: () => void;
}

/** A scheduled task. */
export function scheduleMenu(s: ScheduleMenuInput): MenuEntry[] {
  return [
    { label: 'Run now', run: s.runNow },
    { label: 'Edit…', run: s.edit },
    { label: s.enabled ? 'Pause' : 'Resume', run: s.toggleEnabled },
    SEPARATOR,
    copyEntry('Copy prompt', s.prompt, () => s.copied('Prompt')),
    copyEntry('Copy schedule', s.cron, () => s.copied('Schedule')),
    SEPARATOR,
    { label: 'Delete…', run: s.remove },
  ];
}

export interface ChipMenuInput {
  label: string;
  /** The text the chip will add to the message, when it is text. */
  content?: string;
  copied: (what: string) => void;
  remove: () => void;
  /** Turns a quote into ordinary text of the message, so that it can be edited. */
  insertAsText?: () => void;
}

/** Something attached to the message being written: a quote, a file. */
export function chipMenu(c: ChipMenuInput): MenuEntry[] {
  return [
    c.insertAsText && { label: 'Turn into text of the message', run: c.insertAsText },
    copyEntry(c.content ? 'Copy quoted text' : 'Copy name', c.content || c.label, () => c.copied(c.content ? 'Text' : 'Name')),
    SEPARATOR,
    { label: 'Remove', run: c.remove },
  ];
}

export interface ConnectionMenuInput {
  text: string;
  canRetry: boolean;
  copied: (what: string) => void;
  retry: () => void;
  manage: () => void;
}

/** The line that says the connection is down. */
export function connectionMenu(c: ConnectionMenuInput): MenuEntry[] {
  return [
    c.canRetry && { label: 'Try again now', run: c.retry },
    { label: 'Computers and pairing…', run: c.manage },
    SEPARATOR,
    copyEntry('Copy what it says', c.text, () => c.copied('Message')),
  ];
}
