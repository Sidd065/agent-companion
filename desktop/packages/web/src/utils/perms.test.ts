import { describe, expect, it } from 'vitest';
import type { TranscriptItem } from '@agentc/protocol';
import { isPendingPerm, unansweredRefusal } from './perms.js';

const perm = (state: string, chosen: string | undefined, answer?: unknown): TranscriptItem =>
  ({
    id: 'p1',
    kind: 'perm',
    seq: 1,
    ts: 0,
    state,
    perm: { reqId: 'r1', options: [], tool: 'Bash', chosen, answer },
  }) as unknown as TranscriptItem;

describe('isPendingPerm', () => {
  it('follows the state the host keeps', () => {
    expect(isPendingPerm(perm('pending', undefined))).toBe(true);
    expect(isPendingPerm(perm('resolved', 'deny'))).toBe(false);
    expect(isPendingPerm(perm('cancelled', undefined))).toBe(false);
  });
});

describe('unansweredRefusal', () => {
  it('says how long the host waited before it refused', () => {
    expect(unansweredRefusal(perm('resolved', 'deny', { unanswered: true, afterMs: 120000 }))).toBe('no answer in 2 min');
    expect(unansweredRefusal(perm('resolved', 'deny', { unanswered: true, afterMs: 30000 }))).toBe('no answer in 30 s');
    expect(unansweredRefusal(perm('resolved', 'deny', { unanswered: true }))).toBe('no answer');
  });

  it('is null when someone answered', () => {
    expect(unansweredRefusal(perm('resolved', 'deny'))).toBeNull();
    expect(unansweredRefusal(perm('resolved', 'deny', { message: 'not now' }))).toBeNull();
    expect(unansweredRefusal(perm('resolved', 'allow'))).toBeNull();
    expect(unansweredRefusal(perm('pending', undefined, { unanswered: true, afterMs: 120000 }))).toBeNull();
  });
});
