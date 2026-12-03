/**
 * Clipboard access that does not depend on browser paste shortcuts or
 * permission prompts. In the desktop app it goes through the main process;
 * in a plain browser it falls back to the async clipboard API.
 *
 * `selection` addresses the X11 primary selection: what a middle click pastes.
 */
export async function readClipboardText(selection = false): Promise<string> {
  try {
    if (window.agentcDesktop) return (await window.agentcDesktop.readClipboardText(selection)) ?? '';
    if (selection) return '';
    return await navigator.clipboard.readText();
  } catch {
    return '';
  }
}

export async function writeClipboardText(text: string, selection = false): Promise<boolean> {
  try {
    if (window.agentcDesktop) {
      await window.agentcDesktop.writeClipboardText(text, selection);
      return true;
    }
    if (selection) return false;
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

/**
 * Decodes an OSC 52 clipboard message ("<targets>;<base64 text>").
 * Programs in a terminal, tmux included, use it to hand copied text to the
 * terminal. Returns null for a read request ("?"), which is never honoured,
 * and for malformed data.
 */
export function parseOsc52(data: string): { targets: string; text: string } | null {
  const sep = data.indexOf(';');
  if (sep < 0) return null;
  const targets = data.slice(0, sep);
  const payload = data.slice(sep + 1);
  if (payload === '?' || payload === '') return null;
  try {
    const bin = atob(payload);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    return { targets, text: new TextDecoder('utf-8', { fatal: false }).decode(bytes) };
  } catch {
    return null;
  }
}

/**
 * Which terminal key presses the app handles itself instead of sending to the shell.
 * On Linux these are the conventions of its terminal emulators: Ctrl+C must stay "interrupt",
 * so copy and paste take Shift. On a Mac copy and paste are on ⌘, which the shell never sees,
 * so they are simply ⌘C and ⌘V as everywhere else there.
 */
export function terminalClipboardAction(
  ev: {
    type: string;
    key: string;
    ctrlKey: boolean;
    metaKey: boolean;
    shiftKey: boolean;
    altKey: boolean;
  },
  mac = false,
): 'copy' | 'paste' | null {
  if (ev.type !== 'keydown' || ev.altKey) return null;
  const key = ev.key.toLowerCase();
  if (mac && ev.metaKey && !ev.ctrlKey && !ev.shiftKey) {
    if (key === 'c') return 'copy';
    if (key === 'v') return 'paste';
  }
  const mod = ev.ctrlKey || ev.metaKey;
  if (mod && ev.shiftKey && key === 'c') return 'copy';
  if (mod && ev.shiftKey && key === 'v') return 'paste';
  if (key === 'insert' && ev.ctrlKey && !ev.shiftKey) return 'copy';
  if (key === 'insert' && ev.shiftKey && !ev.ctrlKey) return 'paste';
  return null;
}
