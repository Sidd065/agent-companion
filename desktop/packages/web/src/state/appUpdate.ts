import { useSyncExternalStore } from 'react';
import type { AppUpdateState } from '../types/desktop.js';

/**
 * Where an update of the app stands, as the main process reports it. One shared copy: the title bar, the
 * dialog and Settings all show the same thing.
 */
let current: AppUpdateState | null = null;
let started = false;
const listeners = new Set<() => void>();

function publish(next: AppUpdateState | null): void {
  current = next;
  for (const l of [...listeners]) l();
}

function start(): void {
  if (started) return;
  started = true;
  const bridge = typeof window !== 'undefined' ? window.agentcDesktop : undefined;
  if (!bridge?.getUpdateState) return; // an older shell, or the page opened in a browser
  bridge.onUpdateState((s) => publish(s));
  void bridge.getUpdateState().then((s) => {
    if (s && !current) publish(s);
  });
}

export function useAppUpdate(): AppUpdateState | null {
  start();
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
    () => current,
  );
}

/** Whether there is something about an update worth a place in the title bar. */
export function updateNeedsAttention(s: AppUpdateState | null): boolean {
  return Boolean(s && ['available', 'downloading', 'installing', 'installed', 'manual'].includes(s.status));
}

/** The few words for the title bar. */
export function updateLabel(s: AppUpdateState): string {
  switch (s.status) {
    case 'available':
      return `Update to ${s.latest}`;
    case 'downloading':
      return `Downloading ${Math.round((s.progress ?? 0) * 100)}%`;
    case 'installing':
      return 'Installing…';
    case 'installed':
      return 'Restart to update';
    case 'manual':
      return 'Finish the update';
    default:
      return '';
  }
}

/** For tests. */
export function __setAppUpdateForTest(s: AppUpdateState | null): void {
  started = true;
  publish(s);
}
