import { describe, expect, it } from 'vitest';
import {
  bindingOf,
  ctrlFlipsFollowUp,
  DEFAULT_KEYBINDINGS,
  displayChord,
  formatEventChord,
  matchChord,
  shortcutLabel,
} from './keybindings.js';

const press = (key: string, mods: Partial<{ ctrl: boolean; meta: boolean; alt: boolean; shift: boolean }> = {}) =>
  ({ key, ctrlKey: Boolean(mods.ctrl), metaKey: Boolean(mods.meta), altKey: Boolean(mods.alt), shiftKey: Boolean(mods.shift) }) as KeyboardEvent;

describe('keybindings', () => {
  it('formats and matches keyboard chords accurately', () => {
    const fakeEvent = {
      ctrlKey: true,
      metaKey: false,
      altKey: false,
      shiftKey: true,
      key: 'M',
    } as KeyboardEvent;

    // The system is named throughout: which key shortcuts are on depends on it, and these tests run on both.
    expect(formatEventChord(fakeEvent, false)).toBe('mod+shift+m');
    expect(matchChord(fakeEvent, 'mod+shift+m', false)).toBe(true);
    expect(matchChord(fakeEvent, 'mod+m', false)).toBe(false);
    expect(displayChord('mod+shift+m', false)).toContain('Shift+M');
  });

  it('has unique default keybinding ids and chords', () => {
    const ids = new Set(DEFAULT_KEYBINDINGS.map((k) => k.id));
    const chords = new Set(DEFAULT_KEYBINDINGS.map((k) => k.defaultChord));
    expect(ids.size).toBe(DEFAULT_KEYBINDINGS.length);
    expect(chords.size).toBe(DEFAULT_KEYBINDINGS.length);
  });

  it('on Linux, shortcuts are on Ctrl', () => {
    expect(matchChord(press('k', { ctrl: true }), 'mod+k', false)).toBe(true);
    expect(formatEventChord(press('P', { ctrl: true, shift: true }), false)).toBe('mod+shift+p');
    expect(displayChord('mod+shift+p', false)).toBe('Ctrl+Shift+P');
    expect(displayChord('mod+alt+b', false)).toBe('Ctrl+Alt+B');
    expect(displayChord('mod+,', false)).toBe('Ctrl+,');
    expect(displayChord('f2', false)).toBe('F2');
    expect(displayChord('mod+enter', false)).toBe('Ctrl+Enter');
    expect(displayChord('mod+tab', false)).toBe('Ctrl+Tab');
  });

  it('on a Mac, shortcuts are on ⌘, and Control is left to text fields and the shell', () => {
    expect(matchChord(press('k', { meta: true }), 'mod+k', true)).toBe(true);
    // Ctrl+K deletes the rest of the line in every Mac text field: it must not open the command palette.
    expect(matchChord(press('k', { ctrl: true }), 'mod+k', true)).toBe(false);
    for (const key of ['a', 'e', 'k', 'n', 'p', 'b', 'f', 'd', 'w', 'u', 'j']) {
      const chord = formatEventChord(press(key, { ctrl: true }), true);
      expect(chord).toBe(`ctrl+${key}`);
      expect(DEFAULT_KEYBINDINGS.some((b) => b.defaultChord === chord), `Ctrl+${key} is a shortcut on a Mac`).toBe(false);
    }
    // Option changes the character a key types (⌥B is "∫"); the shortcut is still the key.
    const optionB = { key: '∫', code: 'KeyB', ctrlKey: false, metaKey: true, altKey: true, shiftKey: false } as KeyboardEvent;
    expect(formatEventChord(optionB, true)).toBe('mod+alt+b');
    expect(matchChord(optionB, 'mod+alt+b', true)).toBe(true);
    // Control can still be bound by itself there.
    expect(matchChord(press('Tab', { ctrl: true }), 'ctrl+tab', true)).toBe(true);
    expect(formatEventChord(press('K', { ctrl: true, meta: true, shift: true }), true)).toBe('mod+ctrl+shift+k');
  });

  it('on a Mac, shortcuts are written the way Mac menus write them', () => {
    expect(displayChord('mod+k', true)).toBe('⌘K');
    expect(displayChord('mod+shift+p', true)).toBe('⇧⌘P');
    expect(displayChord('mod+alt+b', true)).toBe('⌥⌘B');
    expect(displayChord('ctrl+tab', true)).toBe('⌃Tab');
    expect(displayChord('mod+,', true)).toBe('⌘,');
    expect(displayChord('mod+shift+[', true)).toBe('⇧⌘[');
    expect(displayChord('f2', true)).toBe('F2');
    expect(displayChord('mod+enter', true)).toBe('⌘Enter');
  });

  it('labels follow what the user has bound', () => {
    expect(bindingOf(undefined, 'commandPalette')).toBe('mod+k');
    expect(bindingOf({ commandPalette: 'mod+shift+k' }, 'commandPalette')).toBe('mod+shift+k');
    expect(bindingOf({}, 'no-such-action')).toBe('');
    expect(shortcutLabel({ commandPalette: 'mod+shift+k' }, 'commandPalette', false)).toBe('Ctrl+Shift+K');
    expect(shortcutLabel(undefined, 'toggleTerminal', true)).toBe('⌘J');
  });

  it('Ctrl flips queue/steer only when it is not part of the send shortcut', () => {
    // Linux: Ctrl+Enter sends, so holding Ctrl must not turn every message into the other kind.
    expect(ctrlFlipsFollowUp('mod-enter', false)).toBe(false);
    expect(ctrlFlipsFollowUp('enter', false)).toBe(true);
    // Mac: the send shortcut is on ⌘, Ctrl is free.
    expect(ctrlFlipsFollowUp('mod-enter', true)).toBe(true);
    expect(ctrlFlipsFollowUp('enter', true)).toBe(true);
  });
});
