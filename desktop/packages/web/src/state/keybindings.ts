import { isMacPlatform } from '../utils/platform.js';

/**
 * "mod" is the key shortcuts are on: Ctrl on Linux, ⌘ on a Mac.
 *
 * On a Mac, Control is not a second way to press them. It belongs to every text field there (Ctrl+A and Ctrl+E
 * go to the ends of the line, Ctrl+K deletes the rest of it, Ctrl+N and Ctrl+P move between lines) and to the
 * shell. Taking "mod" for either key made Ctrl+K open the command palette in the middle of editing a message.
 * In a chord, Control is written "ctrl" there, and can be bound by itself.
 */
const MAC = isMacPlatform();

export interface KeybindingDef {
  id: string;
  label: string;
  group: 'Navigation' | 'Threads' | 'Composer' | 'Panels' | 'Search & Views';
  defaultChord: string;
}

export const DEFAULT_KEYBINDINGS: KeybindingDef[] = [
  { id: 'commandPalette', label: 'Open Command Palette', group: 'Search & Views', defaultChord: 'mod+k' },
  { id: 'fileFinder', label: 'Quick Open File', group: 'Search & Views', defaultChord: 'mod+p' },
  { id: 'globalSearch', label: 'Search Threads & Messages', group: 'Search & Views', defaultChord: 'mod+shift+f' },
  { id: 'findInThread', label: 'Find in Thread', group: 'Search & Views', defaultChord: 'mod+f' },
  { id: 'openUsage', label: 'Open Usage Dashboard', group: 'Search & Views', defaultChord: 'mod+u' },
  { id: 'openSettings', label: 'Open Settings', group: 'Search & Views', defaultChord: 'mod+,' },
  { id: 'toggleSidebar', label: 'Toggle Sidebar', group: 'Navigation', defaultChord: 'mod+b' },
  { id: 'toggleRightPanel', label: 'Toggle Right Panel', group: 'Panels', defaultChord: 'mod+alt+b' },
  { id: 'toggleTerminal', label: 'Toggle Terminal Drawer', group: 'Panels', defaultChord: 'mod+j' },
  { id: 'toggleDiff', label: 'Open / Toggle Diff Panel', group: 'Panels', defaultChord: 'mod+d' },
  { id: 'reopenClosedTab', label: 'Reopen Closed Right-Panel Tab', group: 'Panels', defaultChord: 'mod+shift+t' },
  { id: 'closeTab', label: 'Close Right-Panel Tab or Terminal Drawer', group: 'Panels', defaultChord: 'mod+w' },
  { id: 'newThread', label: 'New Thread', group: 'Threads', defaultChord: 'mod+n' },
  { id: 'renameThread', label: 'Rename Thread', group: 'Threads', defaultChord: 'f2' },
  { id: 'settleThread', label: 'Settle / Unsettle Thread', group: 'Threads', defaultChord: 'mod+shift+s' },
  { id: 'pinThread', label: 'Pin / Unpin Thread', group: 'Threads', defaultChord: 'mod+shift+p' },
  { id: 'undoThreadAction', label: 'Undo Last Sidebar Action', group: 'Threads', defaultChord: 'mod+z' },
  { id: 'openModelPicker', label: 'Open Model Picker', group: 'Composer', defaultChord: 'mod+shift+m' },
  { id: 'openSideChat', label: 'Open Side Chat (/btw)', group: 'Panels', defaultChord: 'mod+shift+b' },
  { id: 'openSessionNotes', label: 'Open Session Notes', group: 'Panels', defaultChord: 'mod+shift+n' },
  { id: 'cycleTerminalPrev', label: 'Previous Terminal Tab', group: 'Panels', defaultChord: 'mod+shift+[' },
  { id: 'cycleTerminalNext', label: 'Next Terminal Tab', group: 'Panels', defaultChord: 'mod+shift+]' },
  // ⌘Tab switches between programs and never reaches this one.
  { id: 'switchRecentThread', label: 'Switch to Previous Thread (MRU)', group: 'Navigation', defaultChord: MAC ? 'ctrl+tab' : 'mod+tab' },
  { id: 'jumpLastNotified', label: 'Jump to Last Notified Thread', group: 'Navigation', defaultChord: 'mod+shift+u' },
];

export function formatEventChord(e: KeyboardEvent, mac = isMacPlatform()): string {
  const parts: string[] = [];
  if (mac ? e.metaKey : e.ctrlKey || e.metaKey) parts.push('mod');
  if (mac && e.ctrlKey) parts.push('ctrl');
  if (e.altKey) parts.push('alt');
  if (e.shiftKey) parts.push('shift');
  let k = e.key.toLowerCase();
  // On a Mac, Option turns a letter into another character (⌥B types "∫"), so the character says nothing
  // about which key it was. The key itself does.
  if (mac && e.altKey && typeof e.code === 'string') {
    const m = /^(?:Key([A-Z])|Digit(\d))$/.exec(e.code);
    if (m) k = (m[1] ?? m[2] ?? k).toLowerCase();
  }
  if (!['control', 'meta', 'alt', 'shift'].includes(k)) {
    const norm = k === '{' ? '[' : k === '}' ? ']' : k === ' ' ? 'space' : k;
    parts.push(norm);
  }
  return parts.join('+');
}

export function matchChord(e: KeyboardEvent, chord: string, mac = isMacPlatform()): boolean {
  if (!chord) return false;
  return formatEventChord(e, mac) === chord.toLowerCase().trim();
}

const KEY_NAMES: Record<string, string> = { tab: 'Tab', enter: 'Enter', space: 'Space', escape: 'Esc', backspace: 'Backspace', delete: 'Delete' };

/** A chord as it is written for the user: "Ctrl+Shift+P", or "⇧⌘P" on a Mac. */
export function displayChord(chord: string, mac = isMacPlatform()): string {
  const parts = chord.toLowerCase().trim().split('+').filter(Boolean);
  const has = (m: string) => parts.includes(m);
  const keys = parts
    .filter((p) => !['mod', 'ctrl', 'alt', 'shift'].includes(p))
    .map((p) => KEY_NAMES[p] ?? (/^f\d{1,2}$/.test(p) ? p.toUpperCase() : p.length === 1 ? p.toUpperCase() : p));
  if (mac) {
    // The order every Mac menu writes them in.
    const mods = `${has('ctrl') ? '⌃' : ''}${has('alt') ? '⌥' : ''}${has('shift') ? '⇧' : ''}${has('mod') ? '⌘' : ''}`;
    return `${mods}${keys.join('')}`;
  }
  return [has('mod') || has('ctrl') ? 'Ctrl' : '', has('alt') ? 'Alt' : '', has('shift') ? 'Shift' : '', ...keys].filter(Boolean).join('+');
}

/** The chord an action is on: the user's own when they changed it, the default otherwise. */
export function bindingOf(custom: Record<string, string> | undefined, id: string): string {
  return custom?.[id] || DEFAULT_KEYBINDINGS.find((k) => k.id === id)?.defaultChord || '';
}

/** The shortcut of an action as it is written for the user, for tooltips and hints. */
export function shortcutLabel(custom: Record<string, string> | undefined, id: string, mac = isMacPlatform()): string {
  return displayChord(bindingOf(custom, id), mac);
}

/**
 * Whether holding Ctrl in the message box sends a follow-up the other way (steer instead of queue, or back).
 * Not when Ctrl is part of the send shortcut itself (Ctrl+Enter, off a Mac): every message would go out flipped.
 */
export function ctrlFlipsFollowUp(sendShortcut: string, mac = isMacPlatform()): boolean {
  return mac || sendShortcut !== 'mod-enter';
}
