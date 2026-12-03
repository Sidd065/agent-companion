import { useSyncExternalStore } from 'react';

/**
 * A message the user sent while the connection to its host was down. It is held and goes out when the host is
 * back, instead of being refused. Kept outside the composer because the composer shows one thread at a time,
 * while a held message belongs to the thread it was written in.
 */
export interface HeldSend {
  hostName: string;
  /** When the user pressed Send (epoch ms). */
  since: number;
  /** Gives up: the text stays in the box, nothing is sent. */
  cancel: () => void;
}

/** How long a message is held before the app gives up and says so. */
export const HOLD_SEND_MS = 120_000;

const held = new Map<string, HeldSend>();
const listeners = new Set<() => void>();
let version = 0;

function changed(): void {
  version++;
  for (const l of [...listeners]) l();
}

export const heldSends = {
  get: (draftKey: string): HeldSend | undefined => held.get(draftKey),
  set(draftKey: string, value: HeldSend): void {
    held.set(draftKey, value);
    changed();
  },
  clear(draftKey: string): void {
    if (held.delete(draftKey)) changed();
  },
  keys: (): string[] => [...held.keys()],
  subscribe(listener: () => void): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
  getVersion: (): number => version,
};

/** The held message of one thread, if any. */
export function useHeldSend(draftKey: string): HeldSend | undefined {
  useSyncExternalStore(heldSends.subscribe, heldSends.getVersion, heldSends.getVersion);
  return held.get(draftKey);
}
