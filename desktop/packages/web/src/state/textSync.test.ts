import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { type LocalText, TextSync, type TextSyncPort } from './textSync.js';

/** A device: its texts, and a computer that can be reached or not. */
function device(opts: { can?: boolean } = {}) {
  const texts = new Map<string, LocalText>();
  const pushed: Array<{ sessionId: string; text: string }> = [];
  const state = { online: true, clock: 1000 };
  const key = (h: string, s: string) => `${h}:${s}`;
  const get = (h: string, s: string): LocalText => texts.get(key(h, s)) ?? { text: '', editedAt: 0 };
  let sync: TextSync;
  const port: TextSyncPort = {
    canSync: () => opts.can !== false,
    push: async (_h, sessionId, text) => {
      if (!state.online) throw new Error('out of reach');
      pushed.push({ sessionId, text });
    },
    read: get,
    replace: (h, s, text) => {
      texts.set(key(h, s), { ...get(h, s), text, editedAt: state.clock });
      sync.edited(h, s); // as the store does for every change, whoever made it
    },
    agreed: (h, s, text) => texts.set(key(h, s), { ...get(h, s), synced: text }),
  };
  sync = new TextSync(port, 600);
  return {
    sync,
    pushed,
    state,
    text: (s: string) => get('h', s).text,
    /** The user types. */
    type: (s: string, text: string) => {
      state.clock += 10;
      texts.set(key('h', s), { ...get('h', s), text, editedAt: state.clock });
      sync.edited('h', s);
    },
    /** The message is sent, and the box emptied: as in draftStore, an empty draft is dropped, its time with it. */
    sent: (s: string) => {
      texts.set(key('h', s), { ...get('h', s), text: '', editedAt: 0 });
      sync.edited('h', s);
    },
  };
}

describe('text that is the same on all of a user\'s devices', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('goes to the computer a moment after the last keystroke, once', async () => {
    const d = device();
    d.type('s1', 'H');
    d.type('s1', 'He');
    await vi.advanceTimersByTimeAsync(500);
    d.type('s1', 'Hello');
    expect(d.pushed).toEqual([]);
    await vi.advanceTimersByTimeAsync(600);
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Hello' }]);
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toHaveLength(1);
  });

  it('goes at once when asked: leaving the thread, closing the window', async () => {
    const d = device();
    d.type('s1', 'Leaving now');
    d.type('s2', 'And this one');
    d.sync.flush('h', 's1');
    await vi.advanceTimersByTimeAsync(0);
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Leaving now' }]);
    d.sync.flush();
    await vi.advanceTimersByTimeAsync(0);
    expect(d.pushed.map((p) => p.sessionId)).toEqual(['s1', 's2']);
  });

  it('is sent and handed over before the thread is deleted, when asked to settle', async () => {
    const d = device();
    d.type('s1', 'notes that matter');
    expect(d.pushed).toEqual([]);
    await d.sync.settle('h', 's1');
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'notes that matter' }]);
    // Nothing waits: settling again sends nothing, and the moment after the keystroke passes quietly.
    await d.sync.settle('h', 's1');
    await d.sync.settle('h', 'never-typed');
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toHaveLength(1);
  });

  it('takes what another device wrote, and does not send it back', async () => {
    const d = device();
    d.sync.remote('h', 's1', 'From the phone', 5000);
    expect(d.text('s1')).toBe('From the phone');
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toEqual([]);
    // More of it, and then emptied there (sent from the phone): followed here each time.
    d.sync.remote('h', 's1', 'From the phone, and more', 6000);
    expect(d.text('s1')).toBe('From the phone, and more');
    d.sync.remote('h', 's1', '', 7000);
    expect(d.text('s1')).toBe('');
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toEqual([]);
  });

  it('keeps what is being typed here when the computer says something older', async () => {
    const d = device();
    d.type('s1', 'Typing he');
    // The computer's word of an earlier state arrives while the newer text waits to be sent, and while it is sent.
    d.sync.remote('h', 's1', 'Typing', 5000);
    expect(d.text('s1')).toBe('Typing he');
    await vi.advanceTimersByTimeAsync(600);
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Typing he' }]);
    // Its own change coming back changes nothing.
    d.sync.remote('h', 's1', 'Typing he', 6000);
    expect(d.text('s1')).toBe('Typing he');
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toHaveLength(1);
  });

  it('sends what was typed on while the last was being sent', async () => {
    const d = device();
    d.type('s1', 'One');
    d.sync.flush();
    d.type('s1', 'One two'); // before the first has arrived
    await vi.advanceTimersByTimeAsync(700);
    expect(d.pushed.map((p) => p.text)).toEqual(['One', 'One two']);
  });

  it('after being out of touch, keeps whichever was written last', async () => {
    const d = device();
    d.state.online = false;
    d.type('s1', 'Written on the train');
    await vi.advanceTimersByTimeAsync(700);
    expect(d.pushed).toEqual([]);
    // Back in reach. The computer has something older: ours stays and goes there.
    d.state.online = true;
    d.sync.remote('h', 's1', 'Written at home, earlier', d.state.clock - 500);
    await vi.advanceTimersByTimeAsync(0);
    expect(d.text('s1')).toBe('Written on the train');
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Written on the train' }]);

    // The other way round: the computer has something newer than what was written here out of touch.
    const e = device();
    e.state.online = false;
    e.type('s1', 'Written on the train');
    await vi.advanceTimersByTimeAsync(700);
    e.state.online = true;
    e.sync.remote('h', 's1', 'Written at home, later', e.state.clock + 500);
    expect(e.text('s1')).toBe('Written at home, later');
    await vi.advanceTimersByTimeAsync(5000);
    expect(e.pushed).toEqual([]);
  });

  it('an app that starts with text of its own and a computer that has none hands its text over', async () => {
    const d = device();
    d.state.online = false;
    d.type('s1', 'Kept on this device by an older version');
    await vi.advanceTimersByTimeAsync(700);
    d.state.online = true;
    d.sync.remote('h', 's1', '', 0);
    await vi.advanceTimersByTimeAsync(0);
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Kept on this device by an older version' }]);
    expect(d.text('s1')).toBe('Kept on this device by an older version');
  });

  it('a message sent while the computer was out of reach does not come back as unsent', async () => {
    const d = device();
    d.type('s1', 'Hello');
    await vi.advanceTimersByTimeAsync(600);
    expect(d.pushed).toEqual([{ sessionId: 's1', text: 'Hello' }]);
    // Sent; emptying the box does not reach the computer.
    d.state.online = false;
    d.sent('s1');
    await vi.advanceTimersByTimeAsync(700);
    expect(d.pushed).toHaveLength(1);
    // Back in reach, the computer still has the text from before: the empty box stays, and goes there.
    d.state.online = true;
    d.sync.remote('h', 's1', 'Hello', 5000);
    await vi.advanceTimersByTimeAsync(0);
    expect(d.text('s1')).toBe('');
    expect(d.pushed).toEqual([
      { sessionId: 's1', text: 'Hello' },
      { sessionId: 's1', text: '' },
    ]);
    // Something new from another device after that is taken as before.
    d.sync.remote('h', 's1', 'From the phone', 6000);
    expect(d.text('s1')).toBe('From the phone');
  });

  it('leaves a computer with an older daemon alone', async () => {
    const d = device({ can: false });
    d.type('s1', 'Stays here');
    d.sync.remote('h', 's1', 'A leftover on the computer', 9000);
    await vi.advanceTimersByTimeAsync(5000);
    expect(d.pushed).toEqual([]);
    expect(d.text('s1')).toBe('Stays here');
  });
});
