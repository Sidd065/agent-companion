import { copyEntry, SEPARATOR, type MenuEntry } from '../utils/contextMenu.js';

/** What was under the pointer inside a message, besides the message itself. */
export interface MessagePointerContext {
  /** Text the user has selected in this message. */
  selection: string;
  /** A web link. */
  link?: string;
  /** The text of a code block. */
  code?: string;
  /** A picture: what can be done with it depends on where it comes from. */
  image?: { open?: () => void; copy?: () => void; save?: () => void };
}

export interface MessageMenuInput extends MessagePointerContext {
  role: 'user' | 'agent';
  /** The message as it was written: Markdown for an agent's reply. */
  text: string;
  /** The reply as it reads on screen, without the Markdown marks; '' when it is the same. */
  plainText?: string;
  /** A turn is running: the conversation cannot be cut back right now. */
  busy: boolean;
  copied: (what: string) => void;
  /** Adds the text, quoted, to the message being written. */
  quote: (text: string, label: string) => void;
  openLink: (url: string) => void;
  pasteIntoTerminal: (text: string) => void;
  /**
   * Left out for the first message of a thread: there is no conversation before it to branch from (a fork from
   * there would be a new thread).
   */
  fork?: () => void;
  /** User messages only. */
  rewind?: () => void;
  /** Agent replies only. */
  saveAsFile?: () => void;
}

const short = (text: string, n = 42) => (text.length > n ? `${text.slice(0, n).trimEnd()}…` : text);

/**
 * A message in a thread. What is under the pointer comes first (a link, a code block, a picture, a selection),
 * then the message as a whole, then what changes the conversation.
 */
export function messageMenu(m: MessageMenuInput): MenuEntry[] {
  return [
    m.link && { label: 'Open link in browser', run: () => m.openLink(m.link!) },
    copyEntry('Copy link address', m.link, () => m.copied('Link')),
    SEPARATOR,

    copyEntry('Copy code', m.code, () => m.copied('Code')),
    m.code && { label: 'Paste code into the terminal', run: () => m.pasteIntoTerminal(m.code!) },
    m.code && { label: 'Quote code in my message', run: () => m.quote('```\n' + m.code + '\n```', short(m.code!.split('\n')[0] ?? 'code')) },
    SEPARATOR,

    m.image?.open && { label: 'Open picture', run: m.image.open },
    m.image?.copy && { label: 'Copy picture', run: m.image.copy },
    m.image?.save && { label: 'Save picture as…', run: m.image.save },
    SEPARATOR,

    copyEntry('Copy selection', m.selection, () => m.copied('Selection')),
    m.selection && { label: 'Quote selection in my message', run: () => m.quote(`> ${m.selection.replace(/\n/g, '\n> ')}`, short(m.selection)) },
    SEPARATOR,

    copyEntry(m.role === 'agent' ? 'Copy reply' : 'Copy message', m.text, () => m.copied(m.role === 'agent' ? 'Reply' : 'Message')),
    m.role === 'agent' && m.plainText && m.plainText !== m.text ? copyEntry('Copy reply as plain text', m.plainText, () => m.copied('Reply')) : null,
    // Offered beside "Quote selection" too: on macOS a right-click selects the word under the pointer, so there
    // is always a selection there, and the whole reply must stay within reach.
    m.role === 'agent' && m.text ? { label: 'Quote reply in my message', run: () => m.quote(`> ${m.text.replace(/\n/g, '\n> ')}`, short(m.text)) } : null,
    m.saveAsFile && m.text ? { label: 'Save reply as a file…', run: m.saveAsFile } : null,
    SEPARATOR,

    m.fork && { label: 'Fork the thread from here', run: m.fork },
    // Rewinding removes everything after this message; not while the agent is still writing it.
    m.rewind && { label: 'Rewind to here…', enabled: !m.busy, run: m.rewind },
  ];
}

export interface ToolMenuInput {
  /** The command a command step ran. */
  command?: string | null;
  /** The step has output to copy (it may be shortened on screen: copying takes all of it). */
  hasOutput: boolean;
  /** The file a step read or changed. */
  filePath?: string | null;
  open: boolean;
  /** Only part of the output is on screen. */
  canShowMore: boolean;
  selection: string;
  copied: (what: string) => void;
  toggle: () => void;
  copyOutput: () => void;
  quoteOutput: () => void;
  showAll: () => void;
  pasteIntoTerminal: (text: string) => void;
  openFile: (path: string) => void;
}

/** A step of the agent's work: a command it ran, a file it read or changed. */
export function toolMenu(t: ToolMenuInput): MenuEntry[] {
  return [
    copyEntry('Copy selection', t.selection, () => t.copied('Selection')),
    SEPARATOR,
    copyEntry('Copy command', t.command, () => t.copied('Command')),
    t.command ? { label: 'Paste command into the terminal', run: () => t.pasteIntoTerminal(t.command!) } : null,
    t.hasOutput && { label: 'Copy output', run: t.copyOutput },
    t.hasOutput && { label: 'Quote output in my message', run: t.quoteOutput },
    SEPARATOR,
    t.filePath ? { label: 'Open file in Files', run: () => t.openFile(t.filePath!) } : null,
    copyEntry('Copy file path', t.filePath, () => t.copied('Path')),
    SEPARATOR,
    { label: t.open ? 'Collapse' : 'Expand', run: t.toggle },
    t.canShowMore && { label: 'Show the whole output', run: t.showAll },
  ];
}

export interface CheckpointMenuInput {
  turn: number;
  busy: boolean;
  openDiff: () => void;
  revert: () => void;
}

/** The record of what a turn changed in the folder. */
export function checkpointMenu(c: CheckpointMenuInput): MenuEntry[] {
  return [
    { label: `Show what turn ${c.turn} changed`, run: c.openDiff },
    SEPARATOR,
    { label: `Put the folder back to before turn ${c.turn}…`, enabled: !c.busy, run: c.revert },
  ];
}

export interface ThreadBackgroundMenuInput {
  hasWork: boolean;
  find: () => void;
  scrollToLatest: () => void;
  expandAll: () => void;
  collapseAll: () => void;
  exportMarkdown: () => void;
  selection: string;
  copied: (what: string) => void;
}

/** The thread itself: a right-click between the messages. */
export function threadBackgroundMenu(t: ThreadBackgroundMenuInput): MenuEntry[] {
  return [
    copyEntry('Copy selection', t.selection, () => t.copied('Selection')),
    SEPARATOR,
    { label: 'Find in this thread…', accelerator: 'CmdOrCtrl+F', run: t.find },
    { label: 'Go to the latest message', run: t.scrollToLatest },
    SEPARATOR,
    t.hasWork && { label: 'Show all steps', run: t.expandAll },
    t.hasWork && { label: 'Hide all steps', run: t.collapseAll },
    SEPARATOR,
    { label: 'Export as Markdown…', run: t.exportMarkdown },
  ];
}
