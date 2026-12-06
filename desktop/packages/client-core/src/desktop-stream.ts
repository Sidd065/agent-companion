import type { PairedHostCredentials } from '@agentc/protocol';
import { keyPairFromPrivate } from './noise.js';
import { base64ToBytes } from './pairing.js';
import { SecureSocket } from './socket.js';

/**
 * The computer's desktop, as the daemon sends it: an encrypted connection of its own (`purpose: "desktop"`) that
 * carries RFB, the protocol of VNC, in its binary messages, and a few JSON messages next to it for what RFB has
 * no word for.
 *
 * The RFB side is handed to an RFB client as a channel (`RfbChannel`), which is to that client what a WebSocket
 * would be. The client never learns that the bytes travel inside the app's own encryption.
 */

/** What the daemon says next to the pictures. */
export type DesktopControl =
  | { type: 'ready'; name?: string; width: number; height: number; smoothScroll?: boolean; quality?: string }
  | { type: 'encoder'; name: string; quality?: string; width?: number; height?: number }
  | { type: 'stats'; fps: number; kbps: number; rttMs: number }
  | { type: 'error'; message: string; hint?: string; locked?: boolean }
  | { type: 'ended'; message: string; locked?: boolean };

export interface DesktopStreamOptions {
  /** The size the viewer would like the screen to have, where a screen can be made to measure. */
  width: number;
  height: number;
  /** "high", "balanced" or "low". */
  quality?: string;
  deviceName?: string;
  /** What kind of client this is, as the daemon lists it ("linux-desktop", "macos-desktop"). */
  platform?: string;
}

export interface DesktopStreamListener {
  onControl(msg: DesktopControl): void;
  /** The connection is gone, with the reason in words. */
  onClose(reason: string): void;
}

/** The four states of a WebSocket, which is what an RFB client expects to be told. */
const CONNECTING = 0;
const OPEN = 1;
const CLOSED = 3;

/** What an RFB client is given in place of a WebSocket: the same properties, methods and events. */
export class RfbChannel {
  binaryType = 'arraybuffer';
  protocol = '';
  readyState = CONNECTING;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null;
  onclose: ((ev: { code: number; reason: string; wasClean: boolean }) => void) | null = null;
  onerror: ((ev: unknown) => void) | null = null;
  // (Fields, not parameter properties: the client checks for the names above on the object and its class.)
  private readonly out: (data: Uint8Array) => void;
  private readonly shut: () => void;

  constructor(out: (data: Uint8Array) => void, shut: () => void) {
    this.out = out;
    this.shut = shut;
  }

  send(data: ArrayBuffer | ArrayBufferView): void {
    if (this.readyState !== OPEN) return;
    // The client reuses the buffer it hands over: what is sent is read out of it before this returns.
    this.out(data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
  }

  close(): void {
    if (this.readyState === CLOSED) return;
    this.shut();
  }

  /** The connection is there: the client may start. */
  opened(): void {
    if (this.readyState !== CONNECTING) return;
    this.readyState = OPEN;
    this.onopen?.();
  }

  received(data: Uint8Array): void {
    if (this.readyState !== OPEN) return;
    const whole = data.byteOffset === 0 && data.byteLength === data.buffer.byteLength;
    this.onmessage?.({ data: (whole ? data.buffer : data.slice().buffer) as ArrayBuffer });
  }

  ended(reason: string, clean: boolean): void {
    if (this.readyState === CLOSED) return;
    this.readyState = CLOSED;
    this.onclose?.({ code: clean ? 1000 : 1006, reason, wasClean: clean });
  }
}

export class DesktopStream {
  /** The RFB side of the connection. */
  readonly channel: RfbChannel;
  private socket: SecureSocket | null = null;
  private closed = false;
  private opened = false;
  private triedFallback = false;

  constructor(
    private readonly creds: PairedHostCredentials,
    private readonly options: DesktopStreamOptions,
    private readonly listener: DesktopStreamListener,
  ) {
    this.channel = new RfbChannel(
      (data) => {
        try {
          this.socket?.sendBinary(data);
        } catch {
          // The connection went away under the client: its close event says so.
        }
      },
      () => this.close(),
    );
  }

  /** Opens the connection: over the local network when the computer is on it, else through its public address. */
  connect(): void {
    this.openSocket(this.creds.localUrl || this.creds.url);
  }

  private openSocket(baseUrl: string): void {
    const sock = new SecureSocket(
      {
        baseUrl,
        daemonKey: base64ToBytes(this.creds.hostKey),
        deviceKeys: keyPairFromPrivate(base64ToBytes(this.creds.devicePriv)),
        hello: {
          v: 1,
          purpose: 'desktop',
          name: this.options.deviceName ?? 'Agent Companion Desktop',
          platform: this.options.platform ?? 'linux-desktop',
          app: '0.6.11',
        },
      },
      {
        onOpen: () => {
          if (this.socket !== sock || this.closed) return;
          this.opened = true;
          // The viewer speaks first: what it would like.
          sock.sendText(
            JSON.stringify({
              type: 'start',
              width: Math.round(this.options.width),
              height: Math.round(this.options.height),
              quality: this.options.quality ?? 'balanced',
            }),
          );
          this.channel.opened();
        },
        onBinary: (data) => {
          if (this.socket !== sock || this.closed) return;
          this.channel.received(data);
        },
        onText: (text) => {
          if (this.socket !== sock || this.closed) return;
          try {
            const msg = JSON.parse(text) as DesktopControl;
            if (msg && typeof msg.type === 'string') this.listener.onControl(msg);
          } catch {
            // Not ours to understand.
          }
        },
        onClose: (reason) => {
          if (this.socket !== sock || this.closed) return;
          if (!this.opened && !this.triedFallback && this.creds.localUrl && this.creds.url && this.creds.localUrl !== this.creds.url) {
            this.triedFallback = true;
            this.openSocket(this.creds.url);
            return;
          }
          this.closed = true;
          this.socket = null;
          this.channel.ended(reason, false);
          this.listener.onClose(reason);
        },
      },
    );
    this.socket = sock;
    sock.connect();
  }

  /** Says something to the daemon that RFB has no message for: `{ type: "scroll", dx, dy }`, `{ type: "quality", quality }`. */
  sendControl(msg: Record<string, unknown>): void {
    if (this.closed || !this.socket?.isOpen) return;
    try {
      this.socket.sendText(JSON.stringify(msg));
    } catch {
      // gone
    }
  }

  get isOpen(): boolean {
    return !this.closed && Boolean(this.socket?.isOpen);
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    const sock = this.socket;
    this.socket = null;
    sock?.close('desktop closed');
    this.channel.ended('closed', true);
  }
}
