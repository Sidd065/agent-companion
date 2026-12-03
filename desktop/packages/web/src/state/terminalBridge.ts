/**
 * "Paste into the terminal" from somewhere else on screen (a code block in a reply, a command the agent ran).
 *
 * The text waits here for a terminal to take it: the one that is open, or the one that opens a moment later
 * because the request also opened the terminal drawer. It is pasted, never run: the user presses Enter.
 */
let pending: { text: string; at: number } | null = null;

const FRESH_MS = 10_000;
export const TERMINAL_PASTE_EVENT = 'agentc:terminal-paste';

export function queueTerminalPaste(text: string): void {
  if (!text) return;
  pending = { text, at: Date.now() };
  if (typeof window !== 'undefined') window.dispatchEvent(new Event(TERMINAL_PASTE_EVENT));
}

/** The waiting text, handed out once; nothing when it has waited too long to still be meant. */
export function takeTerminalPaste(now = Date.now()): string | null {
  if (!pending) return null;
  const { text, at } = pending;
  pending = null;
  return now - at <= FRESH_MS ? text : null;
}

/** Whether text is waiting (it stays waiting). */
export function hasTerminalPaste(now = Date.now()): boolean {
  return Boolean(pending && now - pending.at <= FRESH_MS);
}
