/**
 * Right-click menus for the things on screen: a thread, a message, a file, a terminal.
 *
 * The app used to answer a right-click only with the editing menu (copy, paste, spelling). What can be done
 * with a thread or a file was behind hover buttons and "more" menus that have to be found first. A right-click
 * is where people look for "what can I do with this".
 *
 * The menu itself is the system's own (drawn by the main process), so it looks and behaves like every other
 * menu on the computer, Linux or macOS. This module turns a list of entries into that menu and runs the entry
 * that was chosen.
 *
 * Rules the menus follow:
 *  - the likeliest action comes first, the destructive ones last, behind a separator;
 *  - an entry that opens a dialog ends in "…";
 *  - what cannot be done right now is shown greyed out when it explains itself, and left out when it would
 *    only be noise;
 *  - nothing is only in a right-click menu: each entry is also a button, a shortcut or a command elsewhere.
 */
import { writeClipboardText } from './clipboard.js';

export interface MenuAction {
  label: string;
  /** Greyed out when false. */
  enabled?: boolean;
  /** A tick in front of the entry: for switches. */
  checked?: boolean;
  /** Shown beside the label ("F2", "CmdOrCtrl+W"). It is a reminder of the shortcut, not a second binding. */
  accelerator?: string;
  submenu?: MenuEntry[];
  run?: () => void | Promise<void>;
}

/** An entry, a separator, or nothing (so that a menu can be written with `condition && entry`). */
export type MenuEntry = MenuAction | { separator: true } | null | undefined | false | '' | 0;

export const SEPARATOR: { separator: true } = { separator: true };

/** What is sent to the main process: no functions, and an id to say which entry was chosen. */
export interface SerializedMenuItem {
  id?: string;
  label?: string;
  type?: 'separator' | 'checkbox';
  enabled?: boolean;
  checked?: boolean;
  accelerator?: string;
  submenu?: SerializedMenuItem[];
}

type Clean = MenuAction | { separator: true };

const isSeparator = (e: Clean): e is { separator: true } => 'separator' in e;

/**
 * Drops what is not there, empty submenus, and separators that would stand first, last or next to each other.
 */
export function tidyMenu(entries: MenuEntry[]): Clean[] {
  const out: Clean[] = [];
  for (const e of entries) {
    if (!e) continue;
    if (isSeparator(e)) {
      if (out.length > 0 && !isSeparator(out[out.length - 1]!)) out.push(e);
      continue;
    }
    if (e.submenu) {
      const sub = tidyMenu(e.submenu);
      if (sub.length === 0) continue;
      out.push({ ...e, submenu: sub });
      continue;
    }
    out.push(e);
  }
  while (out.length > 0 && isSeparator(out[out.length - 1]!)) out.pop();
  return out;
}

/** The menu as plain data, and what to run for each id. */
export function serializeMenu(entries: MenuEntry[]): { items: SerializedMenuItem[]; actions: Map<string, () => void | Promise<void>> } {
  const actions = new Map<string, () => void | Promise<void>>();
  const walk = (list: Clean[], prefix: string): SerializedMenuItem[] =>
    list.map((e, i) => {
      if (isSeparator(e)) return { type: 'separator' as const };
      const id = `${prefix}${i}`;
      const item: SerializedMenuItem = { id, label: e.label };
      if (e.enabled === false) item.enabled = false;
      if (e.checked !== undefined) {
        item.type = 'checkbox';
        item.checked = e.checked;
      }
      if (e.accelerator) item.accelerator = e.accelerator;
      if (e.submenu) item.submenu = walk(e.submenu as Clean[], `${id}.`);
      else if (e.run && e.enabled !== false) actions.set(id, e.run);
      return item;
    });
  return { items: walk(tidyMenu(entries), ''), actions };
}

/** The labels of a menu, top to bottom, with "---" for separators and "A > B" for submenu entries. For tests. */
export function menuLabels(entries: MenuEntry[]): string[] {
  const walk = (list: Clean[], prefix: string): string[] =>
    list.flatMap((e) => {
      if (isSeparator(e)) return ['---'];
      const mark = e.enabled === false ? ' (off)' : e.checked ? ' ✓' : '';
      if (e.submenu) return walk(e.submenu as Clean[], `${prefix}${e.label} > `);
      return [`${prefix}${e.label}${mark}`];
    });
  return walk(tidyMenu(entries), '');
}

interface ClickLike {
  preventDefault(): void;
  stopPropagation(): void;
  clientX: number;
  clientY: number;
}

/**
 * Shows the menu where the click was. Without the desktop app around it (the page opened in a browser) the
 * browser's own menu is left alone.
 * Returns true when this menu took the click.
 */
export function openContextMenu(e: ClickLike, entries: MenuEntry[]): boolean {
  const bridge = typeof window !== 'undefined' ? window.agentcDesktop : undefined;
  if (!bridge?.showContextMenu) return false;
  const { items, actions } = serializeMenu(entries);
  // Nothing to offer here: no menu at all is better than an empty one, and the page's own right-click
  // handling (copy for a selection, for instance) stays in charge.
  if (items.length === 0) return false;
  e.preventDefault();
  e.stopPropagation();
  void bridge
    .showContextMenu(items, { x: Math.round(e.clientX), y: Math.round(e.clientY) })
    .then((chosen) => {
      const run = chosen ? actions.get(chosen) : undefined;
      if (run) return run();
    })
    .catch(() => {
      // The window went away while the menu was open.
    });
  return true;
}

/** The text the user has selected, when the selection lies inside `within` (the element that was clicked on). */
export function selectedTextWithin(within: Element | null): string {
  if (typeof window === 'undefined' || !within) return '';
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed || sel.rangeCount === 0) return '';
  const range = sel.getRangeAt(0);
  if (!within.contains(range.commonAncestorContainer) && !range.intersectsNode(within)) return '';
  return sel.toString().trim();
}

/** "Copy" for a piece of text: an entry that is left out when there is nothing to copy. */
export function copyEntry(label: string, text: string | null | undefined, onCopied?: () => void): MenuEntry {
  if (!text) return null;
  return {
    label,
    run: async () => {
      if (await writeClipboardText(text)) onCopied?.();
    },
  };
}
