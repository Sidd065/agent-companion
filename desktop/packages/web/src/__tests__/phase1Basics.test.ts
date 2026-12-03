import { describe, expect, it } from 'vitest';
import { DEFAULT_KEYBINDINGS, matchChord } from '../state/keybindings.js';
import { sanitizeUiState } from '../state/uiState.js';
import { parseOsc52, terminalClipboardAction } from '../utils/clipboard.js';

const key = (k: string, mods: Partial<{ ctrl: boolean; shift: boolean; alt: boolean; meta: boolean }> = {}, type = 'keydown') => ({
  type,
  key: k,
  ctrlKey: Boolean(mods.ctrl),
  shiftKey: Boolean(mods.shift),
  altKey: Boolean(mods.alt),
  metaKey: Boolean(mods.meta),
});

describe('terminal copy and paste keys', () => {
  it('uses the Linux terminal conventions', () => {
    expect(terminalClipboardAction(key('C', { ctrl: true, shift: true }))).toBe('copy');
    expect(terminalClipboardAction(key('V', { ctrl: true, shift: true }))).toBe('paste');
    expect(terminalClipboardAction(key('Insert', { ctrl: true }))).toBe('copy');
    expect(terminalClipboardAction(key('Insert', { shift: true }))).toBe('paste');
  });

  it('leaves everything the shell needs alone', () => {
    // Ctrl+C interrupts, Ctrl+V is "insert next character literally", Ctrl+W deletes a word.
    expect(terminalClipboardAction(key('c', { ctrl: true }))).toBeNull();
    expect(terminalClipboardAction(key('v', { ctrl: true }))).toBeNull();
    expect(terminalClipboardAction(key('w', { ctrl: true }))).toBeNull();
    expect(terminalClipboardAction(key('c'))).toBeNull();
    expect(terminalClipboardAction(key('Insert'))).toBeNull();
    expect(terminalClipboardAction(key('C', { ctrl: true, shift: true, alt: true }))).toBeNull();
    expect(terminalClipboardAction(key('C', { ctrl: true, shift: true }, 'keyup'))).toBeNull();
  });

  it('on a Mac copy and paste are ⌘C and ⌘V, as everywhere else there', () => {
    expect(terminalClipboardAction(key('c', { meta: true }), true)).toBe('copy');
    expect(terminalClipboardAction(key('v', { meta: true }), true)).toBe('paste');
    // Control still goes to the shell: Ctrl+C interrupts on a Mac too.
    expect(terminalClipboardAction(key('c', { ctrl: true }), true)).toBeNull();
    expect(terminalClipboardAction(key('v', { ctrl: true }), true)).toBeNull();
    expect(terminalClipboardAction(key('w', { ctrl: true }), true)).toBeNull();
    // Other ⌘ keys are the app's shortcuts, not the terminal's.
    expect(terminalClipboardAction(key('k', { meta: true }), true)).toBeNull();
    expect(terminalClipboardAction(key('c', { meta: true }, 'keyup'), true)).toBeNull();
  });

  it('on Linux the same keys with the Super key held do nothing here', () => {
    expect(terminalClipboardAction(key('c', { meta: true }))).toBeNull();
    expect(terminalClipboardAction(key('v', { meta: true }))).toBeNull();
  });
});

describe('text copied inside the host terminal (OSC 52)', () => {
  const b64 = (s: string) => Buffer.from(s, 'utf8').toString('base64');

  it('decodes what tmux sends when a selection is released', () => {
    expect(parseOsc52(`;${b64('https://example.com/a?b=1&c=2')}`)).toEqual({
      targets: '',
      text: 'https://example.com/a?b=1&c=2',
    });
    expect(parseOsc52(`c;${b64('naïve café ✓')}`)).toEqual({ targets: 'c', text: 'naïve café ✓' });
  });

  it('never answers a request to read the clipboard, and ignores junk', () => {
    expect(parseOsc52('c;?')).toBeNull();
    expect(parseOsc52('c;')).toBeNull();
    expect(parseOsc52('no-separator')).toBeNull();
    expect(parseOsc52('c;***not base64***')).toBeNull();
  });
});

describe('shortcuts', () => {
  const chord = (id: string) => DEFAULT_KEYBINDINGS.find((k) => k.id === id)?.defaultChord ?? '';
  const ev = (k: string, mods: Partial<{ ctrl: boolean; shift: boolean; alt: boolean }> = {}) =>
    ({ key: k, ctrlKey: Boolean(mods.ctrl), shiftKey: Boolean(mods.shift), altKey: Boolean(mods.alt), metaKey: false }) as KeyboardEvent;

  // The system is named: which key shortcuts are on depends on it, and these tests run on both.
  it('closes the active tab with Ctrl+W and renames with F2', () => {
    expect(matchChord(ev('w', { ctrl: true }), chord('closeTab'), false)).toBe(true);
    expect(matchChord(ev('F2'), chord('renameThread'), false)).toBe(true);
    expect(matchChord(ev('w', { ctrl: true, shift: true }), chord('closeTab'), false)).toBe(false);
  });

  it('on a Mac the tab closes with ⌘W, and Ctrl+W stays with the shell', () => {
    const cmdW = { key: 'w', ctrlKey: false, shiftKey: false, altKey: false, metaKey: true } as KeyboardEvent;
    expect(matchChord(cmdW, chord('closeTab'), true)).toBe(true);
    expect(matchChord(ev('w', { ctrl: true }), chord('closeTab'), true)).toBe(false);
    expect(matchChord(ev('F2'), chord('renameThread'), true)).toBe(true);
  });

  it('has no two actions on the same default keys', () => {
    const seen = new Map<string, string>();
    for (const k of DEFAULT_KEYBINDINGS) {
      expect(seen.get(k.defaultChord), `${k.id} clashes with ${seen.get(k.defaultChord)}`).toBeUndefined();
      seen.set(k.defaultChord, k.id);
    }
  });
});

describe('restoring where the user was', () => {
  const saved = {
    v: 1,
    activeHostId: 'hostA',
    activeSessionId: 'sess-1',
    viewMode: 'thread',
    sidebarOpen: false,
    infoCardOpen: true,
    terminalDrawerOpen: true,
    rightPanelOpen: true,
    rightPanelMaximized: false,
    rightTabs: [
      { id: 'diff', kind: 'diff', title: 'Diff', hostId: 'hostA', diffScope: 'uncommitted' },
      { id: 'files', kind: 'files', title: 'Files', hostId: 'hostA', filePath: '/work/repo' },
    ],
    activeRightTabId: 'files',
    rightWidth: 640,
    termHeight: 300,
    draft: {
      hostId: 'hostA',
      cwd: '/work/repo',
      agent: 'claude',
      model: 'opus',
      mode: 'default',
      thought: 'high',
      skipPermissions: true,
      useWorktree: false,
      baseBranch: 'main',
      branchName: 'left-over-branch',
    },
  };

  it('brings back the thread, the panels and their sizes', () => {
    const ui = sanitizeUiState(saved)!;
    expect(ui.activeHostId).toBe('hostA');
    expect(ui.activeSessionId).toBe('sess-1');
    expect(ui.viewMode).toBe('thread');
    expect(ui.sidebarOpen).toBe(false);
    expect(ui.terminalDrawerOpen).toBe(true);
    expect(ui.rightTabs.map((t) => t.id)).toEqual(['diff', 'files']);
    expect(ui.activeRightTabId).toBe('files');
    expect(ui.rightWidth).toBe(640);
    expect(ui.termHeight).toBe(300);
  });

  it('remembers the choices for a new thread, but not a branch name meant for one thread', () => {
    const ui = sanitizeUiState(saved)!;
    expect(ui.draft).toMatchObject({ hostId: 'hostA', cwd: '/work/repo', agent: 'claude', model: 'opus', skipPermissions: true });
    expect(ui.draft?.branchName).toBe('');
  });

  it('falls back to defaults for anything missing or damaged instead of failing to start', () => {
    expect(sanitizeUiState(null)).toBeNull();
    expect(sanitizeUiState('garbage')).toBeNull();
    expect(sanitizeUiState({ v: 2 })).toBeNull();
    const ui = sanitizeUiState({
      v: 1,
      viewMode: 'thread', // but no thread id
      rightPanelOpen: true, // but no tabs
      rightTabs: [{ id: 'x', kind: 'not-a-panel' }, 'junk', { kind: 'diff' }],
      activeRightTabId: 'gone',
      rightWidth: 99999,
      termHeight: -5,
      draft: { cwd: '/no/host' },
    })!;
    expect(ui.viewMode).toBe('draft');
    expect(ui.rightTabs).toEqual([]);
    expect(ui.rightPanelOpen).toBe(false);
    expect(ui.activeRightTabId).toBeNull();
    expect(ui.rightWidth).toBe(2400);
    expect(ui.termHeight).toBe(140);
    expect(ui.sidebarOpen).toBe(true);
    expect(ui.draft).toBeNull();
  });
});
