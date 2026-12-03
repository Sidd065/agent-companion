/**
 * Reading a file from a host in pieces, over the app's encrypted connection.
 *
 * Images in a thread live on the host (an attachment the user sent, a picture the agent made). The app cannot
 * point an <img> at them: it asks the host for the bytes, piece by piece, and shows them from memory.
 */

export interface RemoteChunk {
  /** base64 */
  data?: string;
  eof?: boolean;
  mime?: string;
}

export const REMOTE_CHUNK_BYTES = 256 * 1024;
/** Nothing larger than this is loaded into memory to be shown in a thread. */
export const REMOTE_MAX_BYTES = 32 * 1024 * 1024;

export function base64ToBytes(b64: string): Uint8Array<ArrayBuffer> {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/** Reads the whole file by asking `readAt` for one piece after another. */
export async function readRemoteFile(
  readAt: (offset: number, length: number) => Promise<RemoteChunk | null | undefined>,
  opts: { maxBytes?: number; cancelled?: () => boolean } = {},
): Promise<{ bytes: Uint8Array<ArrayBuffer>; mime: string }> {
  const max = opts.maxBytes ?? REMOTE_MAX_BYTES;
  const chunks: Uint8Array[] = [];
  let offset = 0;
  let mime = '';
  for (;;) {
    if (opts.cancelled?.()) throw new Error('cancelled');
    const res = await readAt(offset, REMOTE_CHUNK_BYTES);
    const bytes = res?.data ? base64ToBytes(res.data) : new Uint8Array(0);
    if (bytes.length > 0) chunks.push(bytes);
    offset += bytes.length;
    if (res?.mime) mime = res.mime;
    if (!res || res.eof || bytes.length === 0) break;
    if (offset > max) throw new Error('The file is too large to show here');
  }
  if (offset === 0) throw new Error('The file is empty');
  const merged = new Uint8Array(offset);
  let pos = 0;
  for (const c of chunks) {
    merged.set(c, pos);
    pos += c.length;
  }
  return { bytes: merged, mime };
}

/**
 * Pictures already fetched, by a key the caller chooses, so that a thread scrolled away and back (or opened
 * again) does not fetch them twice. Holds a limited number; the oldest is let go.
 */
export class BlobUrlCache {
  private readonly urls = new Map<string, Promise<string>>();

  constructor(
    private readonly limit = 80,
    private readonly makeUrl: (blob: Blob) => string = (b) => URL.createObjectURL(b),
    private readonly dropUrl: (url: string) => void = (u) => URL.revokeObjectURL(u),
  ) {}

  /** The URL for `key`, loading it with `load` the first time. A failed load is not remembered. */
  get(key: string, load: () => Promise<Blob>): Promise<string> {
    const hit = this.urls.get(key);
    if (hit) {
      // Most recently used goes last.
      this.urls.delete(key);
      this.urls.set(key, hit);
      return hit;
    }
    const p = load().then((blob) => this.makeUrl(blob));
    this.urls.set(key, p);
    p.catch(() => {
      if (this.urls.get(key) === p) this.urls.delete(key);
    });
    while (this.urls.size > this.limit) {
      const [oldKey, oldUrl] = this.urls.entries().next().value as [string, Promise<string>];
      this.urls.delete(oldKey);
      void oldUrl.then((u) => this.dropUrl(u)).catch(() => {});
    }
    return p;
  }

  get size(): number {
    return this.urls.size;
  }
}
