import { describe, expect, it } from 'vitest';
import type { Notification } from '@agentc/protocol';
import { MISSED_MAX_AGE_MS, pickMissed, sanitizeNotifSeqs } from './missedNotifications.js';

const now = 1_800_000_000_000;
const n = (seq: number, ageMs = 60_000, extra: Partial<Notification> = {}): Notification => ({
  id: `n${seq}`,
  seq,
  kind: 'done',
  title: `Thread ${seq}`,
  body: 'Finished',
  ts: now - ageMs,
  ...extra,
});

describe('notifications missed while disconnected', () => {
  it('shows what was raised after the last one seen', () => {
    const pick = pickMissed([n(5), n(6), n(7)], 5, now);
    expect(pick.show.map((x) => x.seq)).toEqual([6, 7]);
    expect(pick.maxSeq).toBe(7);
  });

  it('shows nothing the first time it meets a host, but remembers where the host is', () => {
    const pick = pickMissed([n(5), n(6)], undefined, now);
    expect(pick.show).toEqual([]);
    expect(pick.maxSeq).toBe(6);
  });

  it('leaves out what is too old to interrupt for', () => {
    const pick = pickMissed([n(6, MISSED_MAX_AGE_MS + 1000), n(7, 5 * 60_000)], 5, now);
    expect(pick.show.map((x) => x.seq)).toEqual([7]);
    expect(pick.maxSeq).toBe(7);
  });

  it('shows only the latest few after a long absence', () => {
    const pick = pickMissed([n(1), n(2), n(3), n(4), n(5), n(6)], 0, now);
    expect(pick.show.map((x) => x.seq)).toEqual([3, 4, 5, 6]);
  });

  it('a host that restarted keeps counting upwards, so its news is seen', () => {
    // Before the restart this app had seen number 57 of that run; the host now numbers from the clock.
    const restartNews = n(now - 20_000, 20_000, { kind: 'halted', title: 'Interrupted by a restart · Deploy watch' });
    const pick = pickMissed([restartNews], 57, now);
    expect(pick.show).toEqual([restartNews]);
    expect(pick.maxSeq).toBe(now - 20_000);
  });

  it('never goes backwards when the host lists nothing newer', () => {
    expect(pickMissed([n(3)], 9, now)).toEqual({ show: [], maxSeq: 9 });
    expect(pickMissed([], 9, now)).toEqual({ show: [], maxSeq: 9 });
  });
});

describe('remembered notification numbers', () => {
  it('keeps well-formed entries and drops the rest', () => {
    expect(sanitizeNotifSeqs({ a: 5, b: 'x', c: -1, d: Number.NaN, e: 1_800_000_000_000 })).toEqual({ a: 5, e: 1_800_000_000_000 });
    expect(sanitizeNotifSeqs(null)).toEqual({});
    expect(sanitizeNotifSeqs([1, 2])).toEqual({});
    expect(sanitizeNotifSeqs('nope')).toEqual({});
  });
});
