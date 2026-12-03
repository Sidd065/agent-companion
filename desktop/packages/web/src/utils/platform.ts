/**
 * Which kind of computer the app runs on. macOS has its own habits (⌘ instead of Ctrl, window buttons on the
 * left, no "select to copy"); everything that differs between the two asks here.
 */
export function isMacPlatform(): boolean {
  if (typeof window !== 'undefined' && window.agentcDesktop?.platform) return window.agentcDesktop.platform === 'darwin';
  return typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform || '');
}
