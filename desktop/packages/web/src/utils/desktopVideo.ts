import RFB from '@novnc/novnc';

/**
 * VP8 video for the remote desktop.
 *
 * noVNC shows H.264 by itself. A computer without an H.264 encoder (a GNOME desktop as it is installed has
 * none) sends VP8 instead, in rectangles of an encoding of the daemon's own that look like the H.264 ones:
 * a length, flags, one encoded picture. This adds the decoder for those, and puts the encoding on the list
 * noVNC sends to the server.
 */

/** "VP8 " as a number: the daemon's encoding for VP8 rectangles (daemon/internal/desktop/server.go). */
export const ENCODING_VP8 = 0x56503820;
const ENCODING_H264 = 50;
const ENCODING_TIGHT = 7;
const RESET_CONTEXT = 1;
const RESET_ALL = 2;

/** What noVNC's display expects of a video picture that may not be decoded yet. */
interface PendingFrame {
  timestamp: number;
  promise: Promise<void>;
  resolve: () => void;
  frame: VideoFrame | null;
  ready: boolean;
  keep: boolean;
}

interface RfbSock {
  rQwait(what: string, bytes: number, goback?: number): boolean;
  rQshift32(): number;
  rQshiftBytes(n: number, copy?: boolean): Uint8Array;
}

interface RfbDisplay {
  videoFrame(x: number, y: number, width: number, height: number, frame: PendingFrame): void;
}

class Vp8Context {
  private decoder: VideoDecoder | null = null;
  private pending: PendingFrame[] = [];
  private stamp = 0;

  constructor(
    private readonly width: number,
    private readonly height: number,
  ) {}

  decode(data: Uint8Array): PendingFrame | null {
    // The first bit of a VP8 picture says whether it stands by itself.
    const key = (data[0] & 1) === 0;
    if (!this.decoder || this.decoder.state !== 'configured') {
      if (!key) return null; // nothing to build on yet
      this.decoder = new VideoDecoder({
        output: (frame) => {
          const p = this.pending.shift();
          if (!p) {
            frame.close();
            return;
          }
          p.frame = frame;
          p.ready = true;
          p.resolve();
        },
        error: () => {
          // The next key picture starts a new decoder.
          this.close();
        },
      });
      this.decoder.configure({ codec: 'vp8', codedWidth: this.width, codedHeight: this.height, optimizeForLatency: true });
    }
    // Strictly rising, also for two pictures in the same microsecond.
    this.stamp = Math.max(this.stamp + 1, Math.round(performance.now() * 1e3));
    let resolve!: () => void;
    const promise = new Promise<void>((r) => {
      resolve = r;
    });
    const p: PendingFrame = { timestamp: this.stamp, promise, resolve, frame: null, ready: false, keep: true };
    this.pending.push(p);
    try {
      this.decoder.decode(new EncodedVideoChunk({ timestamp: this.stamp, type: key ? 'key' : 'delta', data }));
    } catch {
      this.pending.pop();
      return null;
    }
    return p;
  }

  close(): void {
    try {
      if (this.decoder && this.decoder.state !== 'closed') this.decoder.close();
    } catch {
      // already closed
    }
    this.decoder = null;
    // The display waits for every picture it was promised, in order. One that will not come is given as a
    // picture of nothing: drawn, it changes nothing, and the pictures behind it are not held up.
    for (const p of this.pending) {
      try {
        const blank = new OffscreenCanvas(this.width, this.height);
        blank.getContext('2d');
        p.frame = new VideoFrame(blank, { timestamp: p.timestamp });
        p.ready = true;
      } catch {
        // No way to make one: the display keeps waiting, and the next size change or reconnect clears it.
      }
      p.resolve();
    }
    this.pending = [];
  }
}

/** A decoder in the shape noVNC's own ones have. */
export class Vp8Decoder {
  private contexts = new Map<string, Vp8Context>();

  decodeRect(x: number, y: number, width: number, height: number, sock: RfbSock, display: RfbDisplay): boolean {
    if (sock.rQwait('vp8 header', 8)) return false;
    const length = sock.rQshift32();
    const flags = sock.rQshift32();
    if (sock.rQwait('vp8 payload', length, 8)) return false;
    const id = `${x},${y},${width},${height}`;
    if (flags & RESET_ALL) {
      for (const c of this.contexts.values()) c.close();
      this.contexts.clear();
    } else if (flags & RESET_CONTEXT) {
      this.contexts.get(id)?.close();
      this.contexts.delete(id);
    }
    let ctx = this.contexts.get(id);
    if (!ctx) {
      ctx = new Vp8Context(width, height);
      this.contexts.set(id, ctx);
    }
    if (length > 0) {
      const frame = ctx.decode(sock.rQshiftBytes(length, true));
      if (frame) display.videoFrame(x, y, width, height, frame);
    }
    return true;
  }
}

/** Whether this browser can decode VP8 the way the decoder above needs it. */
export async function canDecodeVp8(): Promise<boolean> {
  if (typeof VideoDecoder === 'undefined') return false;
  try {
    const s = await VideoDecoder.isConfigSupported({ codec: 'vp8', codedWidth: 1920, codedHeight: 1080, optimizeForLatency: true });
    return Boolean(s.supported);
  } catch {
    return false;
  }
}

let listPatched = false;
let offerVp8 = false;

/**
 * Makes an RFB client able to show VP8. Call it once the client exists and before it has connected: the list
 * of encodings goes out right after the connection opens.
 */
export function addVp8(rfb: RFB, supported: boolean): void {
  offerVp8 = supported;
  if (!supported) return;
  rfb._decoders[ENCODING_VP8] = new Vp8Decoder();
  if (listPatched) return;
  listPatched = true;
  const send = RFB.messages.clientEncodings;
  RFB.messages.clientEncodings = (sock, encodings) => {
    if (!offerVp8 || encodings.includes(ENCODING_VP8)) return send(sock, encodings);
    // After H.264 where that is offered, else in front of the tiles: video before pictures.
    const list = [...encodings];
    const h264 = list.indexOf(ENCODING_H264);
    const tight = list.indexOf(ENCODING_TIGHT);
    list.splice(h264 >= 0 ? h264 + 1 : Math.max(0, tight), 0, ENCODING_VP8);
    return send(sock, list);
  };
}
