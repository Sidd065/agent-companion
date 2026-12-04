import { describe, expect, it } from 'vitest';
import { accessLabel, DEFAULT_SHARE_TTL, lifeLabel, openedLabel, SHARE_TTLS, sharedMarker, viewersLabel } from './shareLinks.js';

describe('what the owner is told about a share link', () => {
  it('says what its holder may do and sees', () => {
    expect(accessLabel({ show: 'messages' })).toBe('To read · what was said');
    expect(accessLabel({ prompt: '', show: 'all' })).toBe('To read · the whole thread');
    expect(accessLabel({ prompt: 'ask', show: 'messages' })).toBe('To write, each message through you · what was said');
    expect(accessLabel({ prompt: 'direct', show: 'all' })).toBe('To write, straight to the assistant · the whole thread');
  });

  it('says how long it is good for', () => {
    const now = new Date(2026, 11, 4, 9, 0);
    expect(lifeLabel({}, now)).toBe('Good until you revoke it');
    expect(lifeLabel({ expiresAt: new Date(2026, 11, 11, 8, 40).getTime() }, now)).toMatch(/^Good until .*11/);
    expect(lifeLabel({ expiresAt: new Date(2026, 11, 11, 8, 40).getTime() }, now)).not.toMatch(/2026/);
    expect(lifeLabel({ expiresAt: new Date(2027, 0, 3, 8, 40).getTime() }, now)).toMatch(/2027/);
  });

  it('says whether it was opened, and whether it is open now', () => {
    const now = new Date(2026, 11, 4, 9, 0);
    const at = new Date(2026, 11, 3, 21, 4).getTime();
    expect(openedLabel({}, now)).toBe('Never opened');
    expect(openedLabel({ opens: 0, lastOpened: at }, now)).toBe('Never opened');
    expect(openedLabel({ opens: 1, lastOpened: at }, now)).toMatch(/^Opened once, .*3/);
    expect(openedLabel({ opens: 4, lastOpened: at }, now)).toMatch(/^Opened 4 times, last .*3/);
    expect(viewersLabel(undefined)).toBe('');
    expect(viewersLabel(0)).toBe('');
    expect(viewersLabel(1)).toBe('Open in 1 browser now');
    expect(viewersLabel(3)).toBe('Open in 3 browsers now');
  });

  it('marks a thread that is shared', () => {
    expect(sharedMarker(undefined, undefined)).toBe('');
    expect(sharedMarker(0, 2)).toBe('');
    expect(sharedMarker(1, 0)).toBe('Shared');
    expect(sharedMarker(2, 1)).toBe('Shared · open in 1 browser');
    expect(sharedMarker(1, 3)).toBe('Shared · open in 3 browsers');
  });

  it('offers a week by default, and a link without an end', () => {
    expect(SHARE_TTLS.map((t) => t.secs)).toEqual([3600, 86_400, 604_800, 2_592_000, 0]);
    expect(DEFAULT_SHARE_TTL).toBe(604_800);
  });
});
