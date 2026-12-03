import { describe, expect, it } from 'vitest';
import { heldSends, HOLD_SEND_MS } from './heldSends.js';

describe('messages held while the connection is down', () => {
  it('are kept per thread and announced to whoever shows them', () => {
    let notified = 0;
    const off = heldSends.subscribe(() => notified++);
    const cancelled: string[] = [];
    heldSends.set('host1:threadA', { hostName: 'dev-box', since: 1, cancel: () => cancelled.push('A') });
    heldSends.set('host1:threadB', { hostName: 'dev-box', since: 2, cancel: () => cancelled.push('B') });
    expect(notified).toBe(2);
    expect(heldSends.get('host1:threadA')?.hostName).toBe('dev-box');
    expect(heldSends.get('host1:other')).toBeUndefined();
    expect(heldSends.keys().sort()).toEqual(['host1:threadA', 'host1:threadB']);

    heldSends.get('host1:threadB')!.cancel();
    expect(cancelled).toEqual(['B']);

    heldSends.clear('host1:threadA');
    heldSends.clear('host1:threadA'); // clearing twice announces once
    heldSends.clear('host1:threadB');
    expect(notified).toBe(4);
    expect(heldSends.keys()).toEqual([]);
    off();
  });

  it('are not held forever', () => {
    expect(HOLD_SEND_MS).toBeGreaterThanOrEqual(60_000);
    expect(HOLD_SEND_MS).toBeLessThanOrEqual(5 * 60_000);
  });
});
