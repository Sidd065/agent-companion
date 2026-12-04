import { generateKeyPair, MODE_SHARE } from './noise.js';
import { base64ToBytes } from './pairing.js';
import { RpcError } from './rpc.js';
import { SecureSocket } from './socket.js';

/**
 * The connection of someone who opened a share link in a browser.
 *
 * A link is `https://<daemon>/s/<id>#<key>`. The id says which link; the key, the part after "#", is what lets
 * its holder in. A browser never sends that part to a server, so the tunnel the page comes through does not
 * see it. The connection is encrypted with it from end to end, the way an app's is with its pairing: the
 * pairing handshake again, with the link's key in the place of the pairing secret, and a key pair made up for
 * the visit in the place of a device's.
 *
 * What can be asked for over it is little: `share.open`, `share.subscribe`, `share.prompt`, `share.cancel`,
 * `share.answer`, `share.item`, `share.attachment`. The daemon knows no other method on such a connection.
 */

export interface ShareLinkParts {
  /** The daemon's address, without the link's own path. */
  base: string;
  id: string;
  key: Uint8Array;
}

/** Takes a share link apart. null when it is not one (no id, or no key of the right length after "#"). */
export function parseShareLink(href: string): ShareLinkParts | null {
  let u: URL;
  try {
    u = new URL(href);
  } catch {
    return null;
  }
  const m = /^(.*)\/s\/([A-Za-z0-9_-]{6,64})\/?$/.exec(u.pathname);
  if (!m) return null;
  let key: Uint8Array;
  try {
    key = base64ToBytes(u.hash.replace(/^#/, ''));
  } catch {
    return null;
  }
  if (key.length !== 32) return null;
  return { base: u.origin + m[1], id: m[2], key };
}

export interface ShareClientOptions {
  link: ShareLinkParts;
  /** The daemon's public key, which the page it serves carries. */
  daemonKey: Uint8Array;
  onEvent?: (event: string, data: unknown) => void;
  onClose?: (reason: string, code: number) => void;
  WebSocketImpl?: typeof WebSocket;
}

/** Why the daemon closes the socket on a link that is not good (any more). */
export const SHARE_INVALID = 'share-invalid';

export class ShareClient {
  private socket: SecureSocket | null = null;
  private nextId = 1;
  private pending = new Map<
    number,
    { resolve: (v: unknown) => void; reject: (e: Error) => void; timer: ReturnType<typeof setTimeout> }
  >();

  constructor(private readonly opts: ShareClientOptions) {}

  /** Opens the connection. Rejects with the reason the daemon closed it for, `share-invalid` for a link that is no good. */
  connect(): Promise<void> {
    return new Promise((resolve, reject) => {
      let settled = false;
      this.socket = new SecureSocket(
        {
          baseUrl: this.opts.link.base,
          daemonKey: this.opts.daemonKey,
          deviceKeys: generateKeyPair(),
          mode: MODE_SHARE,
          pairId: this.opts.link.id,
          psk: this.opts.link.key,
          hello: { v: 1, purpose: 'share' },
          WebSocketImpl: this.opts.WebSocketImpl,
        },
        {
          onOpen: () => {
            if (!settled) {
              settled = true;
              resolve();
            }
          },
          onText: (text) => this.handleMessage(text),
          onClose: (reason, code) => {
            for (const p of this.pending.values()) {
              clearTimeout(p.timer);
              p.reject(new RpcError(reason || 'connection closed'));
            }
            this.pending.clear();
            if (!settled) {
              settled = true;
              reject(new RpcError(reason || `closed (${code})`));
            }
            this.opts.onClose?.(reason, code);
          },
        },
      );
      try {
        this.socket.connect();
      } catch (err) {
        if (!settled) {
          settled = true;
          reject(err as Error);
        }
      }
    });
  }

  private handleMessage(text: string): void {
    let msg: { id?: number; result?: unknown; error?: { message?: string }; event?: string; data?: unknown };
    try {
      msg = JSON.parse(text);
    } catch {
      return;
    }
    if (typeof msg.event === 'string') {
      this.opts.onEvent?.(msg.event, msg.data);
      return;
    }
    if (typeof msg.id !== 'number') return;
    const p = this.pending.get(msg.id);
    if (!p) return;
    this.pending.delete(msg.id);
    clearTimeout(p.timer);
    if (msg.error) p.reject(new RpcError(msg.error.message || 'request failed'));
    else p.resolve(msg.result);
  }

  call<T = unknown>(method: string, params?: unknown, timeoutMs = 30_000): Promise<T> {
    const socket = this.socket;
    if (!socket) return Promise.reject(new RpcError('not connected'));
    const id = this.nextId++;
    return new Promise<T>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new RpcError(`${method} timed out`));
      }, timeoutMs);
      this.pending.set(id, { resolve: resolve as (v: unknown) => void, reject, timer });
      try {
        socket.sendText(JSON.stringify({ id, method, params: params ?? {} }));
      } catch (err) {
        clearTimeout(timer);
        this.pending.delete(id);
        reject(err as Error);
      }
    });
  }

  close(): void {
    this.socket?.close();
    this.socket = null;
  }
}
