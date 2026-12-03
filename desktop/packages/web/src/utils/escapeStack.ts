import { useLayoutEffect, useRef, type RefObject } from 'react';

/**
 * Escape closes the window in front, wherever the keyboard focus is.
 *
 * The app's windows (Settings, pairing, the confirm question, ...) each listened for Escape on their own
 * element, or not at all. A key press only reaches an element when the focus is inside it, and it rarely is: a
 * window opened from a sidebar button, the command palette or a right-click menu leaves the focus where it was.
 * Escape then did nothing, or closed two windows at once.
 *
 * Open windows are kept here in the order they were opened; Escape goes to the last one.
 */
interface Entry {
  close: () => void;
  /** The window's element, when keys pressed inside it are its own business (a field there may use Escape). */
  within?: () => HTMLElement | null;
}

const stack: Entry[] = [];
let listening = false;

/** What the key press does; exported for tests. Returns true when a window took it. */
export function handleEscape(e: { key: string; target: unknown; preventDefault(): void; stopPropagation(): void }): boolean {
  if (e.key !== 'Escape') return false;
  const top = stack[stack.length - 1];
  if (!top) return false;
  const el = top.within?.();
  if (el && e.target && typeof (el as { contains?: unknown }).contains === 'function' && el.contains(e.target as Node)) return false;
  e.preventDefault();
  e.stopPropagation();
  top.close();
  return true;
}

/** Registers an open window; the returned function takes it off again. */
export function pushEscape(entry: Entry): () => void {
  stack.push(entry);
  if (!listening && typeof window !== 'undefined') {
    listening = true;
    // Before anything else hears the key: a window further back must not act on the same press.
    window.addEventListener('keydown', handleEscape, true);
  }
  return () => {
    const i = stack.indexOf(entry);
    if (i >= 0) stack.splice(i, 1);
  };
}

/** How many windows are open; for tests. */
export const openEscapeCount = () => stack.length;

/**
 * For a window of the app: while it is open, Escape closes it.
 * Pass `within` when the window handles Escape pressed inside it by itself.
 */
export function useEscapeToClose(open: boolean, close: () => void, within?: RefObject<HTMLElement | null>): void {
  // The latest `close` without registering again on every render: registering again would move the window to
  // the front of the ones opened after it.
  const closeRef = useRef(close);
  closeRef.current = close;
  // Before the window is painted, not a moment after: Escape works from the first frame it is on screen.
  useLayoutEffect(() => {
    if (!open) return;
    return pushEscape({ close: () => closeRef.current(), within: within ? () => within.current : undefined });
  }, [open, within]);
}
