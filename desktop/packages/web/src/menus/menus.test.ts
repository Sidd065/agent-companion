import { describe, expect, it, vi } from 'vitest';
import type { ThreadActions, ThreadTarget } from '../state/threadActions.js';
import { menuLabels, serializeMenu, type MenuEntry } from '../utils/contextMenu.js';
import { fileEntryMenu, fileLineMenu, fileListMenu, panelTabMenu, relativeTo } from './fileMenus.js';
import { checkpointMenu, messageMenu, threadBackgroundMenu, toolMenu, type MessageMenuInput } from './messageMenus.js';
import { chipMenu, connectionMenu, folderMenu, renderedTextMenu, scheduleMenu, taskMenu } from './miscMenus.js';
import { hostMenu, projectMenu, sidebarMenu, threadMenu } from './sidebarMenus.js';
import { terminalMenu, terminalTabMenu } from './terminalMenus.js';

const noop = () => {};

/** Chooses an entry the way the menu does: by its label, through the ids that cross to the main process. */
function choose(menu: MenuEntry[], label: string): void {
  const { items, actions } = serializeMenu(menu);
  const find = (list: typeof items, prefix: string): string | undefined => {
    for (const it of list) {
      const name = `${prefix}${it.label ?? ''}`;
      if (it.submenu) {
        const hit = find(it.submenu, `${name} > `);
        if (hit) return hit;
      } else if (name === label) return it.id;
    }
    return undefined;
  };
  const id = find(items, '');
  if (!id) throw new Error(`no entry "${label}" in: ${menuLabels(menu).join(' | ')}`);
  const run = actions.get(id);
  if (!run) throw new Error(`"${label}" is greyed out`);
  void run();
}

function thread(over: Partial<ThreadTarget> = {}): ThreadTarget {
  return {
    hostId: 'h1',
    id: 'thread-1',
    agent: 'claude',
    title: '**Fix** the `parser`',
    cwd: '/srv/app',
    state: 'idle',
    turns: 3,
    archived: false,
    pinned: false,
    settled: false,
    branch: 'fix/parser',
    ...over,
  } as ThreadTarget;
}

function actions(): ThreadActions {
  return {
    pin: vi.fn(),
    settle: vi.fn(),
    archive: vi.fn(),
    remove: vi.fn(),
    snooze: vi.fn(),
    fork: vi.fn(),
    compact: vi.fn(),
    continueInTerminal: vi.fn(),
    exportMarkdown: vi.fn(),
    handOff: vi.fn(),
    canShare: vi.fn(() => true),
    share: vi.fn(),
    newThreadInFolder: vi.fn(),
    showFolder: vi.fn(),
  } as unknown as ThreadActions;
}

describe('a thread', () => {
  it('offers, in this order: keeping the list tidy, carrying the work on, getting rid of it', () => {
    const menu = threadMenu({ thread: thread(), isOpen: false, actions: actions(), open: noop, rename: noop });
    expect(menuLabels(menu)).toEqual([
      'Open',
      '---',
      'Rename',
      'Pin to top',
      'Settle (done for now)',
      '---',
      'New thread in this folder',
      'Fork into a new thread',
      'Hand off to another agent…',
      'Share…',
      'Continue in a terminal',
      'Compact context',
      '---',
      'Show folder in Files',
      'Export as Markdown…',
      'Copy > Title',
      'Copy > Folder path',
      'Copy > Branch name',
      'Copy > Thread ID',
      '---',
      'Archive',
      'Delete…',
    ]);
  });

  it('has no "Open" for the thread that is on screen, and says the opposite for what is already so', () => {
    const menu = threadMenu({
      thread: thread({ pinned: true, settled: true, archived: true }),
      isOpen: true,
      actions: actions(),
      open: noop,
      rename: noop,
    });
    const labels = menuLabels(menu);
    expect(labels[0]).toBe('Rename');
    expect(labels).toContain('Unpin');
    expect(labels).toContain('Move back to Active');
    expect(labels).toContain('Restore from archive');
    expect(labels).not.toContain('Open');
  });

  it('cannot compact a thread that is in the middle of a turn, or that has said nothing yet', () => {
    const at = (over: Partial<ThreadTarget>) =>
      menuLabels(threadMenu({ thread: thread(over), isOpen: true, actions: actions(), open: noop, rename: noop }));
    expect(at({ state: 'running' })).toContain('Compact context (off)');
    expect(at({ state: 'starting' })).toContain('Compact context (off)');
    expect(at({ turns: 0 })).toContain('Compact context (off)');
    expect(at({ state: 'idle', turns: 1 })).toContain('Compact context');
  });

  it('greys out what needs a folder, and leaves out what there is nothing to copy of', () => {
    const labels = menuLabels(
      threadMenu({ thread: thread({ cwd: '', branch: undefined }), isOpen: true, actions: actions(), open: noop, rename: noop }),
    );
    expect(labels).toContain('New thread in this folder (off)');
    expect(labels).toContain('Show folder in Files (off)');
    expect(labels).toContain('Copy > Title');
    expect(labels).not.toContain('Copy > Folder path');
    expect(labels).not.toContain('Copy > Branch name');
  });

  it('does to the thread what the entry says', () => {
    const a = actions();
    const t = thread({ pinned: true });
    const rename = vi.fn();
    const open = vi.fn();
    const menu = threadMenu({ thread: t, isOpen: false, actions: a, open, rename });
    choose(menu, 'Open');
    choose(menu, 'Rename');
    choose(menu, 'Unpin');
    choose(menu, 'Settle (done for now)');
    choose(menu, 'Archive');
    choose(menu, 'Delete…');
    choose(menu, 'Fork into a new thread');
    choose(menu, 'Hand off to another agent…');
    choose(menu, 'Continue in a terminal');
    choose(menu, 'Compact context');
    choose(menu, 'New thread in this folder');
    choose(menu, 'Show folder in Files');
    choose(menu, 'Export as Markdown…');
    expect(open).toHaveBeenCalledTimes(1);
    expect(rename).toHaveBeenCalledTimes(1);
    expect(a.pin).toHaveBeenCalledWith(t, false);
    expect(a.settle).toHaveBeenCalledWith(t, true);
    expect(a.archive).toHaveBeenCalledWith(t, true);
    expect(a.remove).toHaveBeenCalledWith(t);
    expect(a.fork).toHaveBeenCalledWith(t);
    expect(a.handOff).toHaveBeenCalledWith(t);
    expect(a.continueInTerminal).toHaveBeenCalledWith(t);
    expect(a.compact).toHaveBeenCalledWith(t);
    expect(a.newThreadInFolder).toHaveBeenCalledWith(t);
    expect(a.showFolder).toHaveBeenCalledWith(t);
    expect(a.exportMarkdown).toHaveBeenCalledWith(t);
  });

  it('offers to share a thread where its computer can make links, and says when it is shared already', () => {
    const a = actions();
    const t = thread();
    const menu = threadMenu({ thread: t, isOpen: true, actions: a, open: noop, rename: noop });
    choose(menu, 'Share…');
    expect(a.share).toHaveBeenCalledWith(t);

    const shared = threadMenu({ thread: thread({ shares: 2 }), isOpen: true, actions: actions(), open: noop, rename: noop });
    expect(menuLabels(shared)).toContain('Share… (it is shared)');

    // A daemon from before share links: nothing to offer.
    const old = actions();
    (old.canShare as ReturnType<typeof vi.fn>).mockReturnValue(false);
    const without = menuLabels(threadMenu({ thread: t, isOpen: true, actions: old, open: noop, rename: noop }));
    expect(without.some((l) => l.startsWith('Share'))).toBe(false);
  });
});

describe('the sidebar', () => {
  it('a project', () => {
    const remove = vi.fn();
    const base = { name: 'app', path: '/srv/app', newThread: noop, toggleFilter: noop, showInFiles: noop, openTerminal: noop, remove };
    const menu = projectMenu({ ...base, filtered: false });
    expect(menuLabels(menu)).toEqual([
      'New thread in app',
      'Show only its threads',
      '---',
      'Show folder in Files',
      'Open a terminal here',
      '---',
      'Copy folder path',
      '---',
      'Remove project…',
    ]);
    expect(menuLabels(projectMenu({ ...base, filtered: true }))[1]).toBe('Show all threads');
    choose(menu, 'Remove project…');
    expect(remove).toHaveBeenCalledTimes(1);
  });

  it('a computer that is connected', () => {
    const base = { name: 'dev-box', url: 'https://dev.example', newThread: noop, toggleFilter: noop, reconnect: noop, openHealth: noop, manage: noop };
    expect(menuLabels(hostMenu({ ...base, connected: true, filtered: false, several: true }))).toEqual([
      'New thread on dev-box',
      'Show only its threads',
      '---',
      'Reconnect',
      'Health and processes…',
      '---',
      'Copy address',
      'Rename, unpair…',
    ]);
  });

  it('a computer whose daemon shows desktops offers its desktop', () => {
    const base = { name: 'dev-box', url: 'https://dev.example', newThread: noop, toggleFilter: noop, reconnect: noop, openHealth: noop, manage: noop };
    const labels = menuLabels(hostMenu({ ...base, connected: true, filtered: false, several: false, openDesktop: noop }));
    expect(labels.slice(0, 3)).toEqual(['New thread on dev-box', 'Its desktop', '---']);
    // Not connected: there, and greyed out.
    expect(menuLabels(hostMenu({ ...base, connected: false, filtered: false, several: false, openDesktop: noop }))).toContain('Its desktop (off)');
    // A computer whose daemon does not show desktops is not asked for one.
    expect(menuLabels(hostMenu({ ...base, connected: true, filtered: false, several: false }))).not.toContain('Its desktop');
  });

  it('a computer that is not: what needs it is greyed out, reconnecting comes to the fore', () => {
    const labels = menuLabels(
      hostMenu({
        name: 'pi',
        connected: false,
        filtered: true,
        several: false,
        newThread: noop,
        toggleFilter: noop,
        reconnect: noop,
        openHealth: noop,
        manage: noop,
      }),
    );
    expect(labels).toEqual(['New thread on pi (off)', '---', 'Reconnect now', 'Health and processes… (off)', '---', 'Rename, unpair…']);
  });

  it('an empty stretch of it', () => {
    const toggleGroupByProject = vi.fn();
    const menu = sidebarMenu({
      groupByProject: true,
      showWorkingShelf: false,
      newThread: noop,
      addProject: noop,
      pairComputer: noop,
      toggleGroupByProject,
      toggleWorkingShelf: noop,
      openArchive: noop,
      openRecentlyDeleted: noop,
    });
    expect(menuLabels(menu)).toEqual([
      'New thread',
      'Add a project…',
      'Pair a computer…',
      '---',
      'Group threads by project ✓',
      'Keep working threads in their own section',
      '---',
      'Archived threads…',
      'Recently deleted…',
    ]);
    choose(menu, 'Group threads by project');
    expect(toggleGroupByProject).toHaveBeenCalledTimes(1);
  });
});

describe('a message', () => {
  const base = (): MessageMenuInput => ({
    role: 'agent',
    text: 'Run `npm test` and **read** the output.',
    plainText: 'Run npm test and read the output.',
    selection: '',
    busy: false,
    copied: noop,
    quote: noop,
    openLink: noop,
    pasteIntoTerminal: noop,
    fork: noop,
    saveAsFile: noop,
  });

  it('an agent reply, clicked somewhere in its text', () => {
    expect(menuLabels(messageMenu(base()))).toEqual([
      'Copy reply',
      'Copy reply as plain text',
      'Quote reply in my message',
      'Save reply as a file…',
      '---',
      'Fork the thread from here',
    ]);
  });

  it('puts what is under the pointer first: a link, code, a picture, the selection', () => {
    const labels = menuLabels(
      messageMenu({
        ...base(),
        link: 'https://example.com/docs',
        code: 'npm test',
        image: { open: noop, copy: noop, save: noop },
        selection: 'read the output',
      }),
    );
    expect(labels).toEqual([
      'Open link in browser',
      'Copy link address',
      '---',
      'Copy code',
      'Paste code into the terminal',
      'Quote code in my message',
      '---',
      'Open picture',
      'Copy picture',
      'Save picture as…',
      '---',
      'Copy selection',
      'Quote selection in my message',
      '---',
      'Copy reply',
      'Copy reply as plain text',
      'Quote reply in my message',
      'Save reply as a file…',
      '---',
      'Fork the thread from here',
    ]);
  });

  it('a message of mine can be rewound to, but not while the agent is answering it', () => {
    const mine = { ...base(), role: 'user' as const, text: 'please fix it', plainText: '', saveAsFile: undefined, rewind: noop };
    expect(menuLabels(messageMenu(mine))).toEqual(['Copy message', '---', 'Fork the thread from here', 'Rewind to here…']);
    expect(menuLabels(messageMenu({ ...mine, busy: true }))).toContain('Rewind to here… (off)');
  });

  it('the message a thread starts with has nothing before it to fork from', () => {
    const first = { ...base(), role: 'user' as const, text: 'please fix it', plainText: '', saveAsFile: undefined, rewind: noop, fork: undefined };
    expect(menuLabels(messageMenu(first))).toEqual(['Copy message', '---', 'Rewind to here…']);
  });

  it('quotes as a quote, and code as code', () => {
    const quote = vi.fn();
    const paste = vi.fn();
    const menu = messageMenu({ ...base(), quote, pasteIntoTerminal: paste, code: 'git status\ngit diff', selection: 'two\nlines' });
    choose(menu, 'Quote selection in my message');
    choose(menu, 'Quote code in my message');
    choose(menu, 'Paste code into the terminal');
    expect(quote).toHaveBeenNthCalledWith(1, '> two\n> lines', 'two\nlines');
    expect(quote).toHaveBeenNthCalledWith(2, '```\ngit status\ngit diff\n```', 'git status');
    expect(paste).toHaveBeenCalledWith('git status\ngit diff');
  });

  it('a step of the work: a command with output', () => {
    const labels = menuLabels(
      toolMenu({
        command: 'npm test',
        hasOutput: true,
        filePath: null,
        open: false,
        canShowMore: true,
        selection: '',
        copied: noop,
        toggle: noop,
        copyOutput: noop,
        quoteOutput: noop,
        showAll: noop,
        pasteIntoTerminal: noop,
        openFile: noop,
      }),
    );
    expect(labels).toEqual([
      'Copy command',
      'Paste command into the terminal',
      'Copy output',
      'Quote output in my message',
      '---',
      'Expand',
      'Show the whole output',
    ]);
  });

  it('a step of the work: a file that was changed', () => {
    const openFile = vi.fn();
    const menu = toolMenu({
      command: null,
      hasOutput: false,
      filePath: 'src/parser.ts',
      open: true,
      canShowMore: false,
      selection: 'const x',
      copied: noop,
      toggle: noop,
      copyOutput: noop,
      quoteOutput: noop,
      showAll: noop,
      pasteIntoTerminal: noop,
      openFile,
    });
    expect(menuLabels(menu)).toEqual(['Copy selection', '---', 'Open file in Files', 'Copy file path', '---', 'Collapse']);
    choose(menu, 'Open file in Files');
    expect(openFile).toHaveBeenCalledWith('src/parser.ts');
  });

  it('what a turn changed: putting it back asks first, and waits for the agent to finish', () => {
    expect(menuLabels(checkpointMenu({ turn: 4, busy: false, openDiff: noop, revert: noop }))).toEqual([
      'Show what turn 4 changed',
      '---',
      'Put the folder back to before turn 4…',
    ]);
    expect(menuLabels(checkpointMenu({ turn: 4, busy: true, openDiff: noop, revert: noop }))[2]).toBe(
      'Put the folder back to before turn 4… (off)',
    );
  });

  it('between the messages', () => {
    const base2 = { find: noop, scrollToLatest: noop, expandAll: noop, collapseAll: noop, exportMarkdown: noop, copied: noop };
    expect(menuLabels(threadBackgroundMenu({ ...base2, hasWork: true, selection: '' }))).toEqual([
      'Find in this thread…',
      'Go to the latest message',
      '---',
      'Show all steps',
      'Hide all steps',
      '---',
      'Export as Markdown…',
    ]);
    expect(menuLabels(threadBackgroundMenu({ ...base2, hasWork: false, selection: 'x y' }))).toEqual([
      'Copy selection',
      '---',
      'Find in this thread…',
      'Go to the latest message',
      '---',
      'Export as Markdown…',
    ]);
  });
});

describe('a terminal', () => {
  const base = {
    name: 'shell · app',
    cwd: '/srv/app',
    copied: noop,
    paste: noop,
    selectAll: noop,
    quote: noop,
    newShell: noop,
    rename: noop,
    kill: noop,
  };

  it('with nothing selected', () => {
    expect(menuLabels(terminalMenu({ ...base, selection: '', lastCopied: '', dead: false, mac: false }))).toEqual([
      'Paste',
      'Select everything on screen',
      '---',
      'Copy folder path',
      '---',
      'New terminal',
      'Rename terminal…',
      'End terminal…',
    ]);
  });

  it('offers the last mouse selection again, since selecting already copied it', () => {
    const quote = vi.fn();
    const menu = terminalMenu({ ...base, quote, selection: '', lastCopied: 'error: nope', dead: false, mac: false });
    expect(menuLabels(menu).slice(0, 5)).toEqual([
      'Copy the last selection again',
      'Paste',
      'Select everything on screen',
      '---',
      'Quote selection in my message',
    ]);
    choose(menu, 'Quote selection in my message');
    expect(quote).toHaveBeenCalledWith('error: nope');
  });

  it('a selection made in the view itself is what "Copy" means', () => {
    const labels = menuLabels(terminalMenu({ ...base, selection: 'abc', lastCopied: 'older', dead: false, mac: false }));
    expect(labels[0]).toBe('Copy');
    expect(labels).not.toContain('Copy the last selection again');
  });

  it('names the shortcut of the system it runs on', () => {
    const paste = (mac: boolean) =>
      serializeMenu(terminalMenu({ ...base, selection: '', lastCopied: '', dead: false, mac })).items.find((i) => i.label === 'Paste');
    expect(paste(false)?.accelerator).toBe('Ctrl+Shift+V');
    expect(paste(true)?.accelerator).toBe('Cmd+V');
  });

  it('whose program has ended cannot be pasted into, and is closed rather than ended', () => {
    const labels = menuLabels(terminalMenu({ ...base, selection: '', lastCopied: '', dead: true, mac: false }));
    expect(labels).toContain('Paste (off)');
    expect(labels[labels.length - 1]).toBe('Close terminal');
  });

  it('its tab', () => {
    const tab = { name: 'claude · app', cwd: '/srv/app', copied: noop, select: noop, rename: noop, kill: noop, newShell: noop };
    expect(menuLabels(terminalTabMenu({ ...tab, dead: false, selected: false, openConversation: noop }))).toEqual([
      'Show',
      'Rename…',
      'Open its conversation as a thread',
      '---',
      'Copy name',
      'Copy folder path',
      '---',
      'New terminal',
      'End terminal…',
    ]);
    expect(menuLabels(terminalTabMenu({ ...tab, cwd: undefined, dead: true, selected: true }))).toEqual([
      'Rename…',
      '---',
      'Copy name',
      '---',
      'New terminal',
      'Close terminal',
    ]);
  });
});

describe('files', () => {
  const entry = {
    copied: noop,
    open: noop,
    mention: noop,
    newThreadHere: noop,
    openTerminalHere: noop,
    rename: noop,
    remove: noop,
  };

  it('a path inside the folder the thread works in is also offered from there', () => {
    expect(relativeTo('/srv/app', '/srv/app/src/a.ts')).toBe('src/a.ts');
    expect(relativeTo('/srv/app/', '/srv/app/src/a.ts')).toBe('src/a.ts');
    expect(relativeTo('/srv/app', '/srv/app')).toBe('');
    expect(relativeTo('/srv/app', '/srv/application/a.ts')).toBe('');
    expect(relativeTo('', '/srv/app/a.ts')).toBe('');
  });

  it('a file', () => {
    expect(
      menuLabels(fileEntryMenu({ ...entry, name: 'a.ts', path: '/srv/app/src/a.ts', isDir: false, threadDir: '/srv/app', isProtected: false })),
    ).toEqual([
      'Open',
      'Mention in my message',
      '---',
      'Copy path',
      "Copy path from the thread's folder",
      'Copy name',
      '---',
      'Rename…',
      'Delete…',
    ]);
  });

  it('a folder, and one the panel will not rename or delete', () => {
    expect(
      menuLabels(fileEntryMenu({ ...entry, name: 'src', path: '/srv/app/src', isDir: true, threadDir: '/elsewhere', isProtected: true })),
    ).toEqual([
      'Open folder',
      'Mention in my message',
      '---',
      'Copy path',
      'Copy name',
      '---',
      'New thread in this folder',
      'Open a terminal here',
    ]);
  });

  it('beside the files', () => {
    const toggleHidden = vi.fn();
    const menu = fileListMenu({
      dir: '/srv/app',
      showHidden: true,
      copied: noop,
      newFile: noop,
      newFolder: noop,
      upload: noop,
      refresh: noop,
      toggleHidden,
      newThreadHere: noop,
      openTerminalHere: noop,
    });
    expect(menuLabels(menu)).toEqual([
      'New file…',
      'New folder…',
      'Upload a file…',
      '---',
      'New thread in this folder',
      'Open a terminal here',
      'Copy folder path',
      '---',
      'Show hidden files ✓',
      'Refresh',
    ]);
    choose(menu, 'Show hidden files');
    expect(toggleHidden).toHaveBeenCalledTimes(1);
  });

  it('a line of a file being read', () => {
    expect(
      menuLabels(fileLineMenu({ path: '/srv/app/a.ts', line: 12, text: 'const a = 1;', selection: '', copied: noop, quote: noop })),
    ).toEqual(['Copy line', 'Copy path and line number', '---', 'Quote line in my message']);
    // An empty line has nothing to copy, but still has a place.
    expect(menuLabels(fileLineMenu({ path: '/srv/app/a.ts', line: 13, text: '', selection: 'a = 1', copied: noop, quote: noop }))).toEqual([
      'Copy selection',
      'Copy path and line number',
      '---',
      'Quote line in my message',
    ]);
  });

  it('a tab of the side panel', () => {
    const tab = { title: 'Files', close: noop, closeOthers: noop, closeAll: noop, reopen: noop, toggleMaximized: noop };
    expect(menuLabels(panelTabMenu({ ...tab, count: 1, canReopen: false, maximized: false, mac: false }))).toEqual([
      'Close tab',
      'Close other tabs (off)',
      'Close all tabs',
      '---',
      'Reopen closed tab (off)',
      'Use the whole window',
    ]);
    const several = panelTabMenu({ ...tab, count: 3, canReopen: true, maximized: true, mac: true });
    expect(menuLabels(several)).toEqual([
      'Close tab',
      'Close other tabs',
      'Close all tabs',
      '---',
      'Reopen closed tab',
      'Back to side by side',
    ]);
    expect(serializeMenu(several).items[0]?.accelerator).toBe('Cmd+W');
  });
});

describe('the smaller things', () => {
  it('a folder named in a thread header', () => {
    expect(menuLabels(folderMenu({ path: '/srv/app', copied: noop, showInFiles: noop, openTerminal: noop, newThread: noop }))).toEqual([
      'Show in Files',
      'Open a terminal here',
      'New thread in this folder',
      '---',
      'Copy path',
    ]);
  });

  it('rendered text that is not a message: nothing at all when nothing is under the pointer', () => {
    const base = { copied: noop, openLink: noop, quote: noop, pasteIntoTerminal: noop };
    expect(menuLabels(renderedTextMenu({ ...base, selection: '' }))).toEqual([]);
    expect(menuLabels(renderedTextMenu({ ...base, selection: 'a few words', link: 'https://example.com', code: 'ls -la' }))).toEqual([
      'Open link in browser',
      'Copy link address',
      '---',
      'Copy code',
      'Paste code into the terminal',
      '---',
      'Copy selection',
      'Quote selection in my message',
    ]);
    // Where there is no message being written (a note, a plan), there is nothing to quote into.
    expect(menuLabels(renderedTextMenu({ copied: noop, openLink: noop, selection: 'a few words' }))).toEqual(['Copy selection']);
  });

  it('a command left running in the background', () => {
    const base = { command: 'npm run dev', copied: noop, toggleOutput: noop, stop: noop, pasteIntoTerminal: noop };
    expect(menuLabels(taskMenu({ ...base, running: true, outputOpen: false }))).toEqual([
      'Show output',
      'Copy command',
      'Paste command into the terminal',
      '---',
      'Stop this command',
    ]);
    expect(menuLabels(taskMenu({ ...base, running: false, outputOpen: true, output: 'ready on :3000' }))).toEqual([
      'Hide output',
      'Copy command',
      'Copy output',
      'Paste command into the terminal',
    ]);
  });

  it('a scheduled task', () => {
    const base = { name: 'Morning check', prompt: 'check the build', cron: '0 9 * * *', copied: noop, runNow: noop, edit: noop, toggleEnabled: noop, remove: noop };
    expect(menuLabels(scheduleMenu({ ...base, enabled: true }))).toEqual([
      'Run now',
      'Edit…',
      'Pause',
      '---',
      'Copy prompt',
      'Copy schedule',
      '---',
      'Delete…',
    ]);
    expect(menuLabels(scheduleMenu({ ...base, enabled: false, cron: '' }))).toEqual(['Run now', 'Edit…', 'Resume', '---', 'Copy prompt', '---', 'Delete…']);
  });

  it('something attached to the message being written', () => {
    expect(menuLabels(chipMenu({ label: 'two lines', content: '> two\n> lines', copied: noop, remove: noop, insertAsText: noop }))).toEqual([
      'Turn into text of the message',
      'Copy quoted text',
      '---',
      'Remove',
    ]);
    expect(menuLabels(chipMenu({ label: 'photo.png', copied: noop, remove: noop }))).toEqual(['Copy name', '---', 'Remove']);
  });

  it('the line that says the connection is down', () => {
    const base = { text: 'Lost the connection to dev-box. Reconnecting…', copied: noop, retry: noop, manage: noop };
    expect(menuLabels(connectionMenu({ ...base, canRetry: true }))).toEqual(['Try again now', 'Computers and pairing…', '---', 'Copy what it says']);
    expect(menuLabels(connectionMenu({ ...base, canRetry: false }))[0]).toBe('Computers and pairing…');
  });
});

describe('every menu', () => {
  const t = thread();
  const all: Record<string, MenuEntry[]> = {
    thread: threadMenu({ thread: t, isOpen: false, actions: actions(), open: noop, rename: noop }),
    project: projectMenu({ name: 'app', path: '/srv/app', filtered: false, newThread: noop, toggleFilter: noop, showInFiles: noop, openTerminal: noop, remove: noop }),
    host: hostMenu({ name: 'dev-box', connected: true, filtered: false, several: true, url: 'https://x', newThread: noop, toggleFilter: noop, reconnect: noop, openHealth: noop, manage: noop }),
    file: fileEntryMenu({ name: 'a.ts', path: '/srv/app/a.ts', isDir: false, threadDir: '/srv/app', isProtected: false, copied: noop, open: noop, mention: noop, newThreadHere: noop, openTerminalHere: noop, rename: noop, remove: noop }),
    schedule: scheduleMenu({ name: 'n', prompt: 'p', cron: '0 9 * * *', enabled: true, copied: noop, runNow: noop, edit: noop, toggleEnabled: noop, remove: noop }),
    terminal: terminalMenu({ name: 'sh', cwd: '/srv', selection: 'x', lastCopied: '', dead: false, mac: false, copied: noop, paste: noop, selectAll: noop, quote: noop, newShell: noop, rename: noop, kill: noop }),
    terminalTab: terminalTabMenu({ name: 'sh', cwd: '/srv', dead: false, selected: false, copied: noop, select: noop, rename: noop, kill: noop, newShell: noop }),
    chip: chipMenu({ label: 'x', content: 'y', copied: noop, remove: noop }),
  };

  it('keeps what cannot be taken back at the very end', () => {
    const last = (name: string) => menuLabels(all[name]!).slice(-1)[0];
    expect(last('thread')).toBe('Delete…');
    expect(last('file')).toBe('Delete…');
    expect(last('schedule')).toBe('Delete…');
    expect(last('terminal')).toBe('End terminal…');
    expect(last('terminalTab')).toBe('End terminal…');
    expect(last('chip')).toBe('Remove');
    expect(last('project')).toBe('Remove project…');
  });

  it('never says the same thing twice', () => {
    for (const [name, menu] of Object.entries(all)) {
      const labels = menuLabels(menu).filter((l) => l !== '---');
      expect(new Set(labels).size, `${name}: ${labels.join(' | ')}`).toBe(labels.length);
    }
  });

  it('fits in what the main process accepts (labels, ids, shortcuts)', () => {
    for (const [name, menu] of Object.entries(all)) {
      const walk = (items: ReturnType<typeof serializeMenu>['items']) => {
        for (const it of items) {
          if (it.type === 'separator') continue;
          expect(it.label && it.label.length <= 160, `${name}: ${it.label}`).toBeTruthy();
          expect(it.id, name).toMatch(/^[0-9.]{1,24}$/);
          if (it.accelerator) expect(it.accelerator, name).toMatch(/^[A-Za-z0-9+]{1,40}$/);
          if (it.submenu) walk(it.submenu);
        }
      };
      walk(serializeMenu(menu).items);
    }
  });
});
