import { describe, expect, it } from 'vitest';
import { base64ToBytes, BlobUrlCache, readRemoteFile, REMOTE_CHUNK_BYTES, type RemoteChunk } from './remoteBlob.js';

const b64 = (bytes: number[]) => btoa(String.fromCharCode(...bytes));

/** A host holding one file, answering as the daemon does. */
function hostWith(file: Uint8Array, mime = 'image/png') {
  const calls: Array<[number, number]> = [];
  const readAt = async (offset: number, length: number): Promise<RemoteChunk> => {
    calls.push([offset, length]);
    const piece = file.subarray(offset, Math.min(file.length, offset + Math.min(length, 5)));
    return { data: b64(Array.from(piece)), eof: offset + piece.length >= file.length, mime };
  };
  return { readAt, calls };
}

describe('reading a file from a host in pieces', () => {
  it('puts the pieces together in order', async () => {
    const file = Uint8Array.from({ length: 12 }, (_, i) => i + 1);
    const host = hostWith(file);
    const got = await readRemoteFile(host.readAt);
    expect(Array.from(got.bytes)).toEqual(Array.from(file));
    expect(got.mime).toBe('image/png');
    expect(host.calls).toEqual([
      [0, REMOTE_CHUNK_BYTES],
      [5, REMOTE_CHUNK_BYTES],
      [10, REMOTE_CHUNK_BYTES],
    ]);
  });

  it('refuses an empty file and one that is too large', async () => {
    await expect(readRemoteFile(async () => ({ data: '', eof: true }))).rejects.toThrow('empty');
    const endless = async () => ({ data: b64([1, 2, 3, 4]), eof: false });
    await expect(readRemoteFile(endless, { maxBytes: 10 })).rejects.toThrow('too large');
  });

  it('stops when the reader is no longer interested', async () => {
    let asked = 0;
    const endless = async () => {
      asked++;
      return { data: b64([1, 2, 3, 4]), eof: false };
    };
    await expect(readRemoteFile(endless, { cancelled: () => asked >= 2 })).rejects.toThrow('cancelled');
    expect(asked).toBe(2);
  });

  it('decodes base64', () => {
    expect(Array.from(base64ToBytes(b64([0, 255, 16])))).toEqual([0, 255, 16]);
  });
});

describe('pictures already fetched', () => {
  const makeCache = (limit: number) => {
    const dropped: string[] = [];
    let n = 0;
    const cache = new BlobUrlCache(limit, () => `blob:${++n}`, (u) => dropped.push(u));
    return { cache, dropped };
  };
  const blob = () => Promise.resolve(new Blob(['x']));

  it('are fetched once per key', async () => {
    const { cache } = makeCache(5);
    let loads = 0;
    const load = () => {
      loads++;
      return blob();
    };
    const [a, b] = await Promise.all([cache.get('h|att:1', load), cache.get('h|att:1', load)]);
    expect(a).toBe('blob:1');
    expect(b).toBe('blob:1');
    expect(loads).toBe(1);
    expect(await cache.get('h|att:2', load)).toBe('blob:2');
    expect(loads).toBe(2);
  });

  it('are tried again after a failed load', async () => {
    const { cache } = makeCache(5);
    await expect(cache.get('k', () => Promise.reject(new Error('offline')))).rejects.toThrow('offline');
    expect(await cache.get('k', blob)).toBe('blob:1');
  });

  it('let the one unused for longest go when there are too many', async () => {
    const { cache, dropped } = makeCache(2);
    await cache.get('a', blob);
    await cache.get('b', blob);
    await cache.get('a', blob); // "a" was used again, so "b" is the oldest
    await cache.get('c', blob);
    await new Promise((r) => setTimeout(r, 0));
    expect(dropped).toEqual(['blob:2']);
    expect(cache.size).toBe(2);
  });
});
