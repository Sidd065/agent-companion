import { describe, expect, it } from 'vitest';
import {
  buildContextMenuModel,
  isAppDocument,
  isExternalUrl,
  isSafeBlobId,
  applicationMenuModel,
  editorLaunch,
  editorsFor,
  pickDefaultSpellLanguage,
  sanitizeAppMenu,
  sanitizeFileName,
  spellLanguageChoices,
} from './shell-policy.js';

const AVAILABLE = ['en', 'en-AU', 'en-CA', 'en-GB', 'en-GB-oxendict', 'en-US', 'fr', 'fr-FR', 'de', 'hi'];

describe('external links', () => {
  it('only web and mail addresses leave the app', () => {
    expect(isExternalUrl('https://example.com')).toBe(true);
    expect(isExternalUrl('http://127.0.0.1:3000/x')).toBe(true);
    expect(isExternalUrl('mailto:a@b.c')).toBe(true);
    expect(isExternalUrl('file:///etc/passwd')).toBe(false);
    expect(isExternalUrl('javascript:alert(1)')).toBe(false);
    expect(isExternalUrl('agentc://pair?x=1')).toBe(false);
    expect(isExternalUrl('docs/guide.md')).toBe(false);
    expect(isExternalUrl('')).toBe(false);
    expect(isExternalUrl(undefined)).toBe(false);
  });
});

describe('main-window navigation', () => {
  const app = 'file:///opt/Agent%20Companion/resources/web/index.html';
  it('allows the app to reload itself', () => {
    expect(isAppDocument(app, app)).toBe(true);
    expect(isAppDocument(app, `${app}#section`)).toBe(true);
    expect(isAppDocument(app, `${app}?x=1`)).toBe(true);
  });
  it('refuses to turn the app window into anything else', () => {
    // A relative link in an agent reply resolves next to index.html.
    expect(isAppDocument(app, 'file:///opt/Agent%20Companion/resources/web/docs/guide.md')).toBe(false);
    expect(isAppDocument(app, 'https://example.com/')).toBe(false);
    expect(isAppDocument(app, 'file:///home/user/dropped-image.png')).toBe(false);
    expect(isAppDocument(app, 'not a url')).toBe(false);
  });
  it('keeps working against the dev server', () => {
    expect(isAppDocument('http://localhost:5173/', 'http://localhost:5173/#x')).toBe(true);
    expect(isAppDocument('http://localhost:5173/', 'http://localhost:5174/')).toBe(false);
  });
});

describe('right-click menu', () => {
  const kinds = (m: ReturnType<typeof buildContextMenuModel>) =>
    m.map((e) => (e.kind === 'role' ? `role:${e.role}` : e.kind === 'suggestion' ? `fix:${e.word}` : e.kind));

  it('offers spelling fixes first on a misspelled word in a text box', () => {
    const m = buildContextMenuModel({
      isEditable: true,
      spellcheckEnabled: true,
      misspelledWord: 'Thiss',
      dictionarySuggestions: ['Hiss', 'This', 'Thins', 'a', 'b', 'c', 'd', 'e'],
      selectionText: 'Thiss',
      editFlags: { canUndo: true, canCut: true, canCopy: true, canPaste: true, canSelectAll: true },
    });
    expect(kinds(m)).toEqual([
      'fix:Hiss',
      'fix:This',
      'fix:Thins',
      'fix:a',
      'fix:b',
      'fix:c', // capped at six
      'addToDictionary',
      'separator',
      'role:undo',
      'role:redo',
      'separator',
      'role:cut',
      'role:copy',
      'role:paste',
      'role:selectAll',
      'separator',
      'spellingOptions',
    ]);
  });

  it('says so when the dictionary has no suggestion, and still lets the word be added', () => {
    const m = buildContextMenuModel({ isEditable: true, misspelledWord: 'agentc', dictionarySuggestions: [] });
    expect(kinds(m).slice(0, 2)).toEqual(['noSuggestions', 'addToDictionary']);
  });

  it('gives a text box the usual editing commands, greyed out when they do not apply', () => {
    const m = buildContextMenuModel({ isEditable: true, editFlags: { canPaste: true } });
    const copy = m.find((e) => e.kind === 'role' && e.role === 'copy');
    const paste = m.find((e) => e.kind === 'role' && e.role === 'paste');
    expect(copy).toMatchObject({ enabled: false });
    expect(paste).toMatchObject({ enabled: true });
    expect(kinds(m)).not.toContain('spellingOptions'); // a terminal's input has spell-check off
  });

  it('offers Copy for selected text on the page, and nothing on empty space', () => {
    expect(kinds(buildContextMenuModel({ selectionText: 'some output' }))).toEqual(['role:copy']);
    expect(buildContextMenuModel({ selectionText: '   ' })).toEqual([]);
    expect(buildContextMenuModel({})).toEqual([]);
  });

  it('offers to open and copy web links, but not app-internal ones', () => {
    expect(kinds(buildContextMenuModel({ linkURL: 'https://example.com/x' }))).toEqual(['openLink', 'copyLink']);
    expect(buildContextMenuModel({ linkURL: 'file:///opt/app/web/docs/guide.md' })).toEqual([]);
  });

  it('offers to copy an image', () => {
    expect(kinds(buildContextMenuModel({ mediaType: 'image', hasImageContents: true }))).toEqual(['copyImage']);
  });
});

describe('spelling language', () => {
  it('uses the locale’s own dictionary when there is one', () => {
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-US')).toBe('en-US');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-GB')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'fr-FR')).toBe('fr-FR');
  });
  it('falls back sensibly for locales without a dictionary, such as Indian English', () => {
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-IN')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en_IN')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-PH')).toBe('en-US');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'fr-CA')).toBe('fr');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'mr-IN')).toBe('en-US');
    expect(pickDefaultSpellLanguage([], 'en-US')).toBeNull();
  });
  it('lists the active language first and only languages that exist', () => {
    const choices = spellLanguageChoices(AVAILABLE, ['hi'], 'en-IN');
    expect(choices[0]).toBe('hi');
    expect(choices).toContain('en-GB');
    expect(choices).toContain('en-US');
    expect(choices.every((c) => AVAILABLE.includes(c))).toBe(true);
    expect(new Set(choices).size).toBe(choices.length);
  });
});

describe('files written on the user’s behalf', () => {
  it('accepts only plain ids for stored attachments', () => {
    expect(isSafeBlobId('att-1733140000000-ab12')).toBe(true);
    expect(isSafeBlobId('../../etc/passwd')).toBe(false);
    expect(isSafeBlobId('a/b')).toBe(false);
    expect(isSafeBlobId('')).toBe(false);
    expect(isSafeBlobId(undefined)).toBe(false);
    expect(isSafeBlobId('x'.repeat(200))).toBe(false);
  });
  it('turns a thread title into a safe file name', () => {
    expect(sanitizeFileName('Fix: login/logout "flow"?.md')).toBe('Fix login logout flow .md');
    expect(sanitizeFileName('../../.ssh/authorized_keys')).toBe('ssh authorized_keys');
    expect(sanitizeFileName('', 'conversation.md')).toBe('conversation.md');
    expect(sanitizeFileName('a'.repeat(300)).length).toBeLessThanOrEqual(120);
  });
});

describe('a right-click menu the page asks for', () => {
  it('keeps labels, ids, ticks, shortcuts and submenus', () => {
    const menu = [
      { id: '0', label: 'Rename', accelerator: 'F2' },
      { type: 'separator' },
      { id: '2', label: 'Copy', submenu: [{ id: '2.0', label: 'Title' }, { id: '2.1', label: 'Folder path', enabled: false }] },
      { id: '3', label: 'Show hidden files', type: 'checkbox', checked: true },
      { id: '4', label: 'Close tab', accelerator: 'CmdOrCtrl+W' },
    ];
    expect(sanitizeAppMenu(menu)).toEqual([
      { id: '0', label: 'Rename', accelerator: 'F2' },
      { type: 'separator' },
      { label: 'Copy', submenu: [{ id: '2.0', label: 'Title' }, { id: '2.1', label: 'Folder path', enabled: false }] },
      { id: '3', label: 'Show hidden files', type: 'checkbox', checked: true },
      { id: '4', label: 'Close tab', accelerator: 'CmdOrCtrl+W' },
    ]);
  });

  it('passes on nothing but that: no roles, no click handlers, no icons', () => {
    const out = sanitizeAppMenu([{ id: '0', label: 'Quit', role: 'quit', click: 'x', icon: '/etc/passwd', sublabel: 'x', visible: false }]);
    expect(out).toEqual([{ id: '0', label: 'Quit' }]);
  });

  it('drops entries it could not report back: no id, or an id that is not one of the page\'s positions', () => {
    expect(
      sanitizeAppMenu([
        { label: 'No id' },
        { id: 'constructor', label: 'Odd id' },
        { id: '0; rm -rf', label: 'Odder id' },
        { id: 7, label: 'A number' },
        { id: '1', label: 'Fine' },
      ]),
    ).toEqual([{ id: '1', label: 'Fine' }]);
  });

  it('makes a label one line of reasonable length', () => {
    const [item] = sanitizeAppMenu([{ id: '0', label: `  Delete\n\t"${'x'.repeat(400)}"\u0007  ` }]);
    expect(item!.label!.length).toBeLessThanOrEqual(160);
    expect(item!.label).not.toMatch(/[\u0000-\u001f]/);
    expect(item!.label!.startsWith('Delete "xxx')).toBe(true);
    expect(sanitizeAppMenu([{ id: '0', label: '   ' }, { id: '1', label: '\n' }, { id: '2' }])).toEqual([]);
  });

  it('ignores a shortcut that is not one', () => {
    expect(sanitizeAppMenu([{ id: '0', label: 'A', accelerator: 'Ctrl+Shift+V' }])[0]!.accelerator).toBe('Ctrl+Shift+V');
    expect(sanitizeAppMenu([{ id: '0', label: 'A', accelerator: 'x'.repeat(60) }])[0]!.accelerator).toBeUndefined();
    expect(sanitizeAppMenu([{ id: '0', label: 'A', accelerator: '<script>' }])[0]!.accelerator).toBeUndefined();
    expect(sanitizeAppMenu([{ id: '0', label: 'A', accelerator: 5 }])[0]!.accelerator).toBeUndefined();
  });

  it('tidies separators and empty submenus', () => {
    expect(
      sanitizeAppMenu([
        { type: 'separator' },
        { id: '0', label: 'A' },
        { type: 'separator' },
        { type: 'separator' },
        { label: 'Empty', submenu: [] },
        { label: 'Only a line', submenu: [{ type: 'separator' }] },
        { id: '4', label: 'B' },
        { type: 'separator' },
      ]),
    ).toEqual([{ id: '0', label: 'A' }, { type: 'separator' }, { id: '4', label: 'B' }]);
  });

  it('is bounded: in length, and in how deep menus may nest', () => {
    const long = Array.from({ length: 500 }, (_, i) => ({ id: String(i), label: `Entry ${i}` }));
    expect(sanitizeAppMenu(long)).toHaveLength(120);
    const nest = (depth: number): unknown => (depth === 0 ? [{ id: '0', label: 'Leaf' }] : [{ label: `Level ${depth}`, submenu: nest(depth - 1) }]);
    // Three levels are shown; a fourth is cut off, and what held only that goes with it.
    expect(JSON.stringify(sanitizeAppMenu(nest(2)))).toContain('Leaf');
    expect(sanitizeAppMenu(nest(3))).toEqual([]);
  });

  it('makes nothing of what is not a menu', () => {
    for (const bad of [null, undefined, 'menu', 42, {}, [null, 'x', 3, []]]) {
      expect(sanitizeAppMenu(bad)).toEqual([]);
    }
  });
});

describe('the application menu', () => {
  type Entry = ReturnType<typeof applicationMenuModel>[number];
  const titles = (m: Entry[]) => m.map((e) => e.label);
  const all = (m: Entry[]): Entry[] => m.flatMap((e) => [e, ...(e.submenu ? all(e.submenu) : [])]);
  const find = (m: Entry[], pred: (e: Entry) => boolean) => all(m).find(pred);

  it('on Linux is the one it always was', () => {
    const m = applicationMenuModel('linux', 'Agent Companion');
    expect(titles(m)).toEqual(['File', 'Edit', 'View', 'Window']);
    expect(find(m, (e) => e.command === 'quit')).toMatchObject({ label: 'Quit', accelerator: 'CmdOrCtrl+Q' });
    expect(find(m, (e) => e.command === 'settings')).toBeUndefined();
    expect(all(m).some((e) => e.role === 'about' || e.role === 'hide' || e.role === 'services')).toBe(false);
  });

  it('on macOS starts with a menu named after the program, as every Mac program does', () => {
    const m = applicationMenuModel('darwin', 'Agent Companion');
    expect(titles(m)).toEqual(['Agent Companion', 'File', 'Edit', 'View', 'Window']);
    const first = m[0]!.submenu!;
    expect(first.filter((e) => e.type !== 'separator').map((e) => e.role ?? e.label)).toEqual([
      'about',
      'Settings…',
      'services',
      'hide',
      'hideOthers',
      'unhide',
      'Quit Agent Companion',
    ]);
    expect(find(m, (e) => e.command === 'settings')?.accelerator).toBe('Cmd+,');
    expect(find(m, (e) => e.command === 'quit')?.accelerator).toBe('Cmd+Q');
    expect(find(m, (e) => e.command === 'new-thread')?.accelerator).toBe('Cmd+N');
    expect(m[4]!.submenu!.filter((e) => e.role).map((e) => e.role)).toEqual(['minimize', 'zoom', 'front']);
  });

  it('has the Edit menu on both: without it copy and paste do not work in text fields on a Mac', () => {
    for (const platform of ['linux', 'darwin']) {
      const edit = applicationMenuModel(platform, 'X').find((e) => e.label === 'Edit')!;
      const roles = edit.submenu!.map((e) => e.role).filter(Boolean);
      for (const role of ['undo', 'redo', 'cut', 'copy', 'paste', 'selectAll']) expect(roles, platform).toContain(role);
    }
  });

  it('never closes the window or reloads on the plain shortcut', () => {
    for (const platform of ['linux', 'darwin']) {
      const m = applicationMenuModel(platform, 'X');
      const close = find(m, (e) => e.role === 'close')!;
      // Ctrl+W deletes a word in a terminal; ⌘W closes a tab of the side panel.
      expect(close.accelerator).toMatch(/Shift\+W$/);
      expect(find(m, (e) => e.role === 'reload')!.accelerator).toBe('CmdOrCtrl+Shift+R');
      const shortcuts = all(m).map((e) => e.accelerator).filter(Boolean);
      expect(shortcuts).not.toContain('CmdOrCtrl+W');
      expect(shortcuts).not.toContain('Cmd+W');
      expect(shortcuts).not.toContain('CmdOrCtrl+R');
    }
  });
});

describe('opening a folder in an editor', () => {
  it('on Linux runs the editor\'s command, and offers the file manager last', () => {
    const editors = editorsFor('linux');
    expect(editors.map((e) => e.id)).toEqual(['code', 'cursor', 'zed', 'windsurf', 'codium', 'subl', 'files']);
    expect(editors.every((e) => e.macApp === undefined)).toBe(true);
    expect(editorLaunch('linux', editors[0]!, '/srv/app')).toEqual({ command: 'code', args: ['/srv/app'] });
    expect(editorLaunch('linux', editors[6]!, '/srv/app')).toEqual({ command: 'xdg-open', args: ['/srv/app'] });
  });

  it('on macOS asks for the program by name: a program started from the Dock has no `code` on its PATH', () => {
    const editors = editorsFor('darwin');
    expect(editors.map((e) => e.id)).toEqual(['code', 'cursor', 'zed', 'windsurf', 'codium', 'subl', 'files']);
    expect(editorLaunch('darwin', editors[0]!, '/Users/ana/my app')).toEqual({
      command: 'open',
      args: ['-a', 'Visual Studio Code', '/Users/ana/my app'],
    });
    expect(editors[6]).toEqual({ id: 'files', name: 'Finder', command: 'open' });
    expect(editorLaunch('darwin', editors[6]!, '/Users/ana/app')).toEqual({ command: 'open', args: ['/Users/ana/app'] });
  });
});
