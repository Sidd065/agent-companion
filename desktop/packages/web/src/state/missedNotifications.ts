import type { Notification } from '@agentc/protocol';

/**
 * Notifications raised while this app was not connected to a host: the host restarted, the network dropped,
 * the laptop slept, or the app was closed. The host keeps the recent ones, numbered; on connecting the app asks
 * for those after the highest number it has seen and shows what is still news.
 */

/** Older than this, a missed notification is no longer worth interrupting for. It stays in its thread. */
export const MISSED_MAX_AGE_MS = 30 * 60_000;
/** At most this many are shown after a reconnect. */
export const MISSED_MAX_SHOWN = 4;

export interface MissedPick {
  /** What to show now, oldest first. */
  show: Notification[];
  /** The highest number seen so far, to remember for next time. */
  maxSeq: number;
}

/**
 * `lastSeen` is the highest number this app had seen from the host, or undefined when it has never seen one:
 * then everything the host lists is old news and nothing is shown.
 */
export function pickMissed(list: Notification[], lastSeen: number | undefined, now: number): MissedPick {
  let maxSeq = lastSeen ?? 0;
  for (const n of list) if (Number.isFinite(n.seq) && n.seq > maxSeq) maxSeq = n.seq;
  if (lastSeen === undefined) return { show: [], maxSeq };
  const fresh = list
    .filter((n) => n.seq > lastSeen && n.ts > now - MISSED_MAX_AGE_MS)
    .sort((a, b) => a.seq - b.seq);
  return { show: fresh.slice(-MISSED_MAX_SHOWN), maxSeq };
}

/** Reads the remembered numbers (host id -> number) from saved state, dropping anything malformed. */
export function sanitizeNotifSeqs(raw: unknown): Record<string, number> {
  const out: Record<string, number> = {};
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return out;
  for (const [k, v] of Object.entries(raw as Record<string, unknown>).slice(0, 100)) {
    if (k && k.length <= 200 && typeof v === 'number' && Number.isFinite(v) && v > 0) out[k] = v;
  }
  return out;
}
