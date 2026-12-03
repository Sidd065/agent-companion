/**
 * Which kind of computer the app runs on. macOS has its own habits (⌘ instead of Ctrl, window buttons on the
 * left, no "select to copy"); everything that differs between the two asks here.
 */
export function isMacPlatform(): boolean {
  if (typeof window !== 'undefined' && window.agentcDesktop?.platform) return window.agentcDesktop.platform === 'darwin';
  return typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform || '');
}

/**
 * The room the title bar keeps free for the window's own buttons, which the system draws on top of it:
 * minimise, maximise and close on the right on Linux; the three coloured buttons on the left on a Mac, where
 * they are gone while the window is in full screen. In a browser there are none.
 */
export function windowButtonsRoom(desktop: boolean, mac: boolean, fullScreen: boolean): { paddingLeft?: string; paddingRight: string } {
  if (!desktop) return { paddingRight: '12px' };
  if (!mac) return { paddingRight: '138px' };
  return fullScreen ? { paddingRight: '12px' } : { paddingLeft: '82px', paddingRight: '12px' };
}

/** What this app calls itself when it connects to a computer: shown there in the list of paired devices. */
export function clientPlatform(): string {
  if (typeof window === 'undefined' || !window.agentcDesktop) return 'web';
  return isMacPlatform() ? 'macos-desktop' : 'linux-desktop';
}
