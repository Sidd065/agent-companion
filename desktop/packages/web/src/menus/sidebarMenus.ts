import type { ThreadActions, ThreadTarget } from '../state/threadActions.js';
import { copyEntry, SEPARATOR, type MenuEntry } from '../utils/contextMenu.js';
import { plainInlineTitle } from '../utils/sessionHelpers.js';

export interface ThreadMenuInput {
  thread: ThreadTarget;
  /** The thread is the one on screen: "Open" would do nothing. */
  isOpen: boolean;
  actions: ThreadActions;
  open: () => void;
  /** Starts renaming where the thread is shown (in its row, or in the title bar). */
  rename: () => void;
  /** Says "copied" in whatever way the place does. */
  copied?: (what: string) => void;
}

/**
 * A thread, wherever it is shown: its row in the sidebar, its title in the title bar.
 * Top: what you do to keep the list in order. Middle: carrying the work on somewhere else. Bottom: getting rid
 * of it.
 */
export function threadMenu({ thread: s, isOpen, actions, open, rename, copied }: ThreadMenuInput): MenuEntry[] {
  const busy = s.state === 'running' || s.state === 'starting';
  const title = plainInlineTitle(s.title);
  return [
    !isOpen && { label: 'Open', run: open },
    !isOpen && SEPARATOR,
    { label: 'Rename', accelerator: 'F2', run: rename },
    { label: s.pinned ? 'Unpin' : 'Pin to top', run: () => actions.pin(s, !s.pinned) },
    { label: s.settled ? 'Move back to Active' : 'Settle (done for now)', run: () => actions.settle(s, !s.settled) },
    SEPARATOR,
    { label: 'New thread in this folder', enabled: Boolean(s.cwd), run: () => actions.newThreadInFolder(s) },
    { label: 'Fork into a new thread', run: () => actions.fork(s) },
    { label: 'Hand off to another agent…', run: () => actions.handOff(s) },
    // A link that shows the thread in a browser to someone who is not paired. Not offered for a computer
    // whose daemon cannot make one.
    actions.canShare(s) && { label: s.shares ? 'Share… (it is shared)' : 'Share…', run: () => actions.share(s) },
    { label: 'Continue in a terminal', run: () => actions.continueInTerminal(s) },
    // Between turns only: the agent cannot summarise what it is in the middle of.
    { label: 'Compact context', enabled: !busy && s.turns > 0, run: () => actions.compact(s) },
    SEPARATOR,
    { label: 'Show folder in Files', enabled: Boolean(s.cwd), run: () => actions.showFolder(s) },
    { label: 'Export as Markdown…', run: () => actions.exportMarkdown(s) },
    {
      label: 'Copy',
      submenu: [
        copyEntry('Title', title, () => copied?.('Title')),
        copyEntry('Folder path', s.cwd, () => copied?.('Folder path')),
        copyEntry('Branch name', s.branch, () => copied?.('Branch name')),
        copyEntry('Thread ID', s.id, () => copied?.('Thread ID')),
      ],
    },
    SEPARATOR,
    { label: s.archived ? 'Restore from archive' : 'Archive', run: () => actions.archive(s, !s.archived) },
    { label: 'Delete…', run: () => actions.remove(s) },
  ];
}

export interface ProjectMenuInput {
  name: string;
  path: string;
  /** Only this project's threads are listed right now. */
  filtered: boolean;
  newThread: () => void;
  toggleFilter: () => void;
  showInFiles: () => void;
  openTerminal: () => void;
  /** Takes it off the list (the folder and its threads stay). */
  remove: () => void;
  copied?: (what: string) => void;
}

/** A project in the sidebar's list. */
export function projectMenu(p: ProjectMenuInput): MenuEntry[] {
  return [
    { label: `New thread in ${p.name}`, run: p.newThread },
    { label: p.filtered ? 'Show all threads' : 'Show only its threads', run: p.toggleFilter },
    SEPARATOR,
    { label: 'Show folder in Files', enabled: Boolean(p.path), run: p.showInFiles },
    { label: 'Open a terminal here', enabled: Boolean(p.path), run: p.openTerminal },
    SEPARATOR,
    copyEntry('Copy folder path', p.path, () => p.copied?.('Folder path')),
    SEPARATOR,
    { label: 'Remove project…', run: p.remove },
  ];
}

export interface HostMenuInput {
  name: string;
  connected: boolean;
  /** Only this computer's threads are listed right now. */
  filtered: boolean;
  /** More than one computer is paired: filtering by computer means something. */
  several: boolean;
  url?: string;
  newThread: () => void;
  toggleFilter: () => void;
  reconnect: () => void;
  openHealth: () => void;
  /** Shows its graphical desktop. Left out for a computer whose daemon does not show desktops. */
  openDesktop?: () => void;
  manage: () => void;
  copied?: (what: string) => void;
}

/** A paired computer: its chip in the sidebar, its name in a thread's header. */
export function hostMenu(h: HostMenuInput): MenuEntry[] {
  return [
    { label: `New thread on ${h.name}`, enabled: h.connected, run: h.newThread },
    h.openDesktop && { label: 'Its desktop', enabled: h.connected, run: h.openDesktop },
    h.several && { label: h.filtered ? 'Show threads of all computers' : 'Show only its threads', run: h.toggleFilter },
    SEPARATOR,
    // Offered always: "connected" can be minutes out of date after a sleep.
    { label: h.connected ? 'Reconnect' : 'Reconnect now', run: h.reconnect },
    { label: 'Health and processes…', enabled: h.connected, run: h.openHealth },
    SEPARATOR,
    copyEntry('Copy address', h.url, () => h.copied?.('Address')),
    { label: 'Rename, unpair…', run: h.manage },
  ];
}

export interface SidebarMenuInput {
  groupByProject: boolean;
  showWorkingShelf: boolean;
  newThread: () => void;
  addProject: () => void;
  pairComputer: () => void;
  toggleGroupByProject: () => void;
  toggleWorkingShelf: () => void;
  openArchive: () => void;
  openRecentlyDeleted: () => void;
}

/** The sidebar itself: an empty stretch of it, or one of its headings. */
export function sidebarMenu(s: SidebarMenuInput): MenuEntry[] {
  return [
    { label: 'New thread', run: s.newThread },
    { label: 'Add a project…', run: s.addProject },
    { label: 'Pair a computer…', run: s.pairComputer },
    SEPARATOR,
    { label: 'Group threads by project', checked: s.groupByProject, run: s.toggleGroupByProject },
    { label: 'Keep working threads in their own section', checked: s.showWorkingShelf, run: s.toggleWorkingShelf },
    SEPARATOR,
    { label: 'Archived threads…', run: s.openArchive },
    { label: 'Recently deleted…', run: s.openRecentlyDeleted },
  ];
}
