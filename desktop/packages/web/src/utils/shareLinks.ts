import type { ShareInfo } from '@agentc/protocol';

/**
 * Share links, as the owner sees them: the words for what a link allows, how long it is good for and what
 * became of it. (What a link is, and what its holder can do, is decided by the daemon: see its share.go.)
 */

/** What the daemon is asked for: a link's holder may read ('') or also write, through the owner or directly. */
export type ShareSend = '' | 'ask' | 'direct';
export type ShareShow = 'messages' | 'all';

/** The capability a daemon names when it can make share links. */
export const CAP_SHARE = 'share.links';

export const SHARE_TTLS: Array<{ secs: number; label: string }> = [
  { secs: 3600, label: '1 hour' },
  { secs: 86_400, label: '1 day' },
  { secs: 7 * 86_400, label: '7 days' },
  { secs: 30 * 86_400, label: '30 days' },
  { secs: 0, label: 'Until I revoke it' },
];
export const DEFAULT_SHARE_TTL = 7 * 86_400;

/** "To read · what was said", "To write, each message through you · the whole thread". */
export function accessLabel(link: Pick<ShareInfo, 'prompt' | 'show'>): string {
  const may =
    link.prompt === 'direct'
      ? 'To write, straight to the assistant'
      : link.prompt === 'ask'
        ? 'To write, each message through you'
        : 'To read';
  return `${may} · ${link.show === 'all' ? 'the whole thread' : 'what was said'}`;
}

function day(ms: number, now: Date): string {
  const d = new Date(ms);
  const sameYear = d.getFullYear() === now.getFullYear();
  return d.toLocaleString(undefined, {
    day: 'numeric',
    month: 'short',
    ...(sameYear ? {} : { year: 'numeric' }),
    hour: '2-digit',
    minute: '2-digit',
  });
}

/** "Good until 11 Dec, 08:40", "Good until you revoke it". */
export function lifeLabel(link: Pick<ShareInfo, 'expiresAt'>, now = new Date()): string {
  return link.expiresAt ? `Good until ${day(link.expiresAt, now)}` : 'Good until you revoke it';
}

/** "Never opened", "Opened once, 3 Dec, 21:04", "Opened 4 times, last 3 Dec, 21:04". */
export function openedLabel(link: Pick<ShareInfo, 'opens' | 'lastOpened'>, now = new Date()): string {
  const n = link.opens ?? 0;
  if (n === 0 || !link.lastOpened) return 'Never opened';
  return n === 1 ? `Opened once, ${day(link.lastOpened, now)}` : `Opened ${n} times, last ${day(link.lastOpened, now)}`;
}

/** "", "Open in 1 browser now", "Open in 3 browsers now": connections, which is what the daemon can count. */
export function viewersLabel(viewers: number | undefined): string {
  const n = viewers ?? 0;
  if (n <= 0) return '';
  return `Open in ${n} ${n === 1 ? 'browser' : 'browsers'} now`;
}

/** The short marker on a thread that is shared: "Shared", "Shared · open in 2 browsers". */
export function sharedMarker(shares: number | undefined, viewers: number | undefined): string {
  if (!shares) return '';
  const v = viewers ?? 0;
  return v > 0 ? `Shared · open in ${v} ${v === 1 ? 'browser' : 'browsers'}` : 'Shared';
}
