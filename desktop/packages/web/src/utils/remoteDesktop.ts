/**
 * The remote desktop's small decisions, apart from the view that shows it: what a wheel event is to become,
 * which keys the toolbar can press, what the status line says, how long to wait before trying again.
 */

/** What a daemon that can show a desktop says it can do. */
export const CAP_DESKTOP = 'desktop';

/** X keysyms of the keys the toolbar presses for the user. */
export const KEYSYM = {
  Escape: 0xff1b,
  Tab: 0xff09,
  Delete: 0xffff,
  Print: 0xff61,
  F4: 0xffc1,
  F11: 0xffc8,
  ControlL: 0xffe3,
  AltL: 0xffe9,
  SuperL: 0xffeb,
} as const;

export interface KeyCombo {
  id: string;
  label: string;
  /** What it is for, where the name does not say. */
  hint?: string;
  /** Pressed in this order, released in the opposite one. Each: keysym and the name of the physical key. */
  keys: Array<[keysym: number, code: string]>;
}

/**
 * Keys that this computer keeps for itself, so that they never reach the page: the user presses them here
 * instead.
 */
export const KEY_COMBOS: KeyCombo[] = [
  { id: 'ctrl-alt-del', label: 'Ctrl+Alt+Del', keys: [[KEYSYM.ControlL, 'ControlLeft'], [KEYSYM.AltL, 'AltLeft'], [KEYSYM.Delete, 'Delete']] },
  { id: 'super', label: 'Super', hint: 'The key that opens the overview or the start menu', keys: [[KEYSYM.SuperL, 'MetaLeft']] },
  { id: 'alt-tab', label: 'Alt+Tab', keys: [[KEYSYM.AltL, 'AltLeft'], [KEYSYM.Tab, 'Tab']] },
  { id: 'alt-f4', label: 'Alt+F4', hint: 'Closes the window in front', keys: [[KEYSYM.AltL, 'AltLeft'], [KEYSYM.F4, 'F4']] },
  { id: 'escape', label: 'Esc', keys: [[KEYSYM.Escape, 'Escape']] },
  { id: 'print', label: 'Print Screen', keys: [[KEYSYM.Print, 'PrintScreen']] },
  { id: 'f11', label: 'F11', hint: 'Full screen in most programs', keys: [[KEYSYM.F11, 'F11']] },
];

/**
 * What a turn of the wheel is to the desktop.
 *
 * A touchpad (and a mouse with a free-spinning wheel) reports many small movements in pixels: those go to the
 * desktop as they are, so that it scrolls as smoothly there as it would here. A wheel that clicks reports one
 * large step per click, in pixels too (100 or 120): that is a click of a wheel there as well, which programs
 * turn into three lines or so. Reports in lines or pages are clicks by definition.
 */
export function wheelKind(e: { deltaX: number; deltaY: number; deltaMode: number; ctrlKey?: boolean }): 'smooth' | 'steps' {
  if (e.deltaMode !== 0) return 'steps';
  const big = Math.max(Math.abs(e.deltaX), Math.abs(e.deltaY));
  if (big === 0) return 'steps';
  // A whole number of clicks: 100 (Chromium on Linux and Windows) or 120 per click.
  const clicks = (n: number) => n !== 0 && (Math.abs(n) % 100 === 0 || Math.abs(n) % 120 === 0);
  if ((clicks(e.deltaY) && e.deltaX === 0) || (clicks(e.deltaX) && e.deltaY === 0)) return 'steps';
  return 'smooth';
}

export interface DesktopStats {
  fps: number;
  kbps: number;
  rttMs: number;
}

/** "30 pictures a second · 1.4 Mbit/s · 42 ms" for the status line; empty when nothing is moving. */
export function statsLabel(s: DesktopStats | null): string {
  if (!s) return '';
  const parts: string[] = [];
  if (s.fps >= 0.5) parts.push(`${Math.round(s.fps)} fps`);
  if (s.kbps >= 1000) parts.push(`${(s.kbps / 1000).toFixed(1)} Mbit/s`);
  else if (s.kbps > 0) parts.push(`${s.kbps} kbit/s`);
  if (s.rttMs > 0) parts.push(`${s.rttMs} ms`);
  return parts.join(' · ');
}

/** How the picture is made, in words. */
export function encoderLabel(name: string): string {
  switch (name) {
    case 'h264':
      return 'Video (H.264)';
    case 'vp8':
      return 'Video (VP8)';
    case 'jpeg':
      return 'Pictures (JPEG): slower than video. GStreamer with x264enc or vp8enc on the computer gives video.';
    case 'vnc':
      return "Through the computer's own VNC server";
    default:
      return name;
  }
}

/** The choices of quality, as the daemon names them, with what each means. */
export const DESKTOP_QUALITIES: Array<{ id: string; label: string; hint: string }> = [
  { id: 'high', label: 'Sharp', hint: 'The best picture, up to 60 a second. For a fast line.' },
  { id: 'balanced', label: 'Balanced', hint: 'A good picture at 30 a second.' },
  { id: 'low', label: 'Data saver', hint: 'A rougher picture at 20 a second. For a slow or metered line.' },
];

/**
 * The same choice in the figure a VNC server understands (0 worst to 9 best): what a computer whose desktop
 * comes from a VNC server of its own is asked for. (The daemon's own pictures are set by the name.)
 */
export function vncQualityLevel(id: string): number {
  if (id === 'high') return 9;
  if (id === 'low') return 4;
  return 7;
}

/** How long to wait before the next try to get the desktop back: 1 s, 2 s, 4 s, then 8 s each time. */
export function reconnectDelayMs(attempt: number): number {
  return Math.min(8000, 1000 * 2 ** Math.max(0, attempt));
}

/** Where a point of the view lies on the remote screen, when the screen is scaled to fit the view. */
export function toRemotePoint(
  clientX: number,
  clientY: number,
  canvas: { left: number; top: number; width: number; height: number },
  screen: { width: number; height: number },
): { x: number; y: number } {
  const x = ((clientX - canvas.left) / Math.max(1, canvas.width)) * screen.width;
  const y = ((clientY - canvas.top) / Math.max(1, canvas.height)) * screen.height;
  return { x: Math.max(0, Math.min(screen.width - 1, Math.round(x))), y: Math.max(0, Math.min(screen.height - 1, Math.round(y))) };
}
