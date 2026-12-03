import { describe, expect, it } from 'vitest';
import { describeConnection } from './connectionStatus.js';

const NOW = 1_800_000_000_000;

describe('what the connection banner says', () => {
  it('says nothing while connected', () => {
    expect(describeConnection({ name: 'dev-box', state: 'connected' }, NOW)).toBeNull();
  });

  it('stays quiet during the ordinary first moment of connecting, then says it is connecting', () => {
    const host = { name: 'dev-box', state: 'connecting' as const, attempt: 0, retryAt: 0, downSince: NOW - 400 };
    expect(describeConnection(host, NOW)).toBeNull();
    const later = describeConnection({ ...host, downSince: NOW - 3_000 }, NOW);
    expect(later).toMatchObject({ tone: 'info', title: 'Connecting to dev-box…', canRetry: false });
  });

  it('names the host, says when the next attempt is, and offers to try now', () => {
    const n = describeConnection(
      { name: 'dev-box', state: 'reconnecting', error: 'connection refused', attempt: 2, retryAt: NOW + 7_600, downSince: NOW - 9_000 },
      NOW,
    )!;
    expect(n.tone).toBe('warn');
    expect(n.title).toBe('Lost the connection to dev-box. Reconnecting…');
    expect(n.detail).toBe('Next try in 8 s. Last attempt: connection refused.');
    expect(n.canRetry).toBe(true);
  });

  it('says "Trying now" while an attempt is running', () => {
    const n = describeConnection({ name: 'rpi', state: 'reconnecting', attempt: 1, retryAt: 0, downSince: NOW - 2_000 }, NOW)!;
    expect(n.detail).toBe('Trying now…');
  });

  it('after a while says how long it has been down and what the likely causes are', () => {
    const n = describeConnection(
      { name: 'rpi', state: 'reconnecting', error: 'closed', attempt: 9, retryAt: NOW + 95_000, downSince: NOW - 11 * 60_000 },
      NOW,
    )!;
    expect(n.detail).toBe(
      'Next try in 2 min. Down for 11 min. The computer may be asleep or offline, or its address may have changed.',
    );
  });

  it('leaves out reasons that say nothing', () => {
    for (const error of ['closed', 'reconnect requested', '', undefined]) {
      const n = describeConnection({ name: 'rpi', state: 'reconnecting', error, attempt: 1, retryAt: NOW + 1_000, downSince: NOW - 1_000 }, NOW)!;
      expect(n.detail).toBe('Next try in 1 s.');
    }
  });

  it('explains what to do when the laptop was unpaired, and offers no retry', () => {
    const n = describeConnection({ name: 'dev-box', state: 'unpaired', error: 'This device was unpaired from the host.' }, NOW)!;
    expect(n.tone).toBe('error');
    expect(n.title).toBe('This laptop is no longer paired with dev-box.');
    expect(n.detail).toContain('agentc pair');
    expect(n.canRetry).toBe(false);
  });

  it('a stopped connection can be retried', () => {
    const n = describeConnection({ name: 'dev-box', state: 'error', error: 'handshake failed' }, NOW)!;
    expect(n).toMatchObject({ tone: 'error', title: 'Not connected to dev-box.', detail: 'Last attempt: handshake failed.', canRetry: true });
  });
});
