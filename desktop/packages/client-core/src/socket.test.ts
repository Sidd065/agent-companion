import { describe, expect, it } from 'vitest';
import { generateKeyPair } from './noise.js';
import { closeReason, SecureSocket } from './socket.js';

const utf8Length = (s: string) => new TextEncoder().encode(s).length;

/** Closes the way a browser's WebSocket does: it throws for a code it keeps for itself, or a reason too long. */
class BrowserLikeSocket {
  static last: BrowserLikeSocket | null = null;
  binaryType = 'arraybuffer';
  readyState = 0;
  closedWith: { code: number; reason: string } | null = null;

  constructor(public readonly url: string) {
    BrowserLikeSocket.last = this;
  }

  addEventListener(): void {}

  send(): void {}

  close(code?: number, reason = ''): void {
    if (code !== undefined && code !== 1000 && (code < 3000 || code > 4999)) throw new Error('InvalidAccessError');
    if (utf8Length(reason) > 123) throw new Error('SyntaxError');
    this.closedWith = { code: code ?? 1005, reason };
    this.readyState = 3;
  }
}

describe('closeReason', () => {
  it('leaves a short reason as it is', () => {
    expect(closeReason('handshake timeout')).toBe('handshake timeout');
    expect(closeReason('')).toBe('');
  });

  it('cuts a long reason to 123 bytes, between characters', () => {
    expect(closeReason('a'.repeat(300))).toBe('a'.repeat(123));
    const accented = closeReason('é'.repeat(100)); // 2 bytes each
    expect(accented).toBe('é'.repeat(61));
    const emoji = closeReason('😀'.repeat(40)); // 4 bytes each, two UTF-16 units
    expect(emoji).toBe('😀'.repeat(30));
    expect(utf8Length(emoji)).toBeLessThanOrEqual(123);
  });
});

describe('SecureSocket', () => {
  it('closes a socket whose handshake does not finish, with a code a browser accepts', async () => {
    const closed: Array<{ reason: string; code: number }> = [];
    const sock = new SecureSocket(
      {
        baseUrl: 'http://127.0.0.1:1',
        daemonKey: generateKeyPair().publicKey,
        deviceKeys: generateKeyPair(),
        hello: { v: 1, purpose: 'rpc' },
        handshakeTimeoutMs: 5,
        WebSocketImpl: BrowserLikeSocket as unknown as typeof WebSocket,
      },
      { onOpen: () => {}, onText: () => {}, onClose: (reason, code) => closed.push({ reason, code }) },
    );
    sock.connect();
    await new Promise((r) => setTimeout(r, 30));
    expect(closed).toEqual([{ reason: 'handshake timeout', code: 4000 }]);
    // Before: close(1008, ...) threw in a browser, and the socket stayed open.
    expect(BrowserLikeSocket.last?.closedWith).toEqual({ code: 4000, reason: 'handshake timeout' });
  });
});
