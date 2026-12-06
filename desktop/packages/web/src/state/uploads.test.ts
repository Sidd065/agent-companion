import { afterEach, describe, expect, it, vi } from 'vitest';
import { RpcError, type CallOptions } from '@agentc/client-core';
import {
  cancelUploads,
  dismissUploads,
  onUploaded,
  resetUploadsForTests,
  startUploads,
  uploadsSnapshot,
  UPLOAD_CHUNK_BYTES,
  type HostCall,
  type UploadTask,
} from './uploads.js';
import { describeUploads } from '../components/panels/UploadStrip.js';

/**
 * The computer's side of an upload, as the daemon does it (server/util.go): pieces must come in order, a
 * piece at the wrong offset is refused with "unexpected offset", finish moves the file into place.
 */
class FakeComputer {
  files = new Map<string, Uint8Array>();
  temps = new Map<string, { dest: string; parts: Uint8Array[]; written: number }>();
  log: string[] = [];
  connected = true;
  private n = 0;
  private reconnected: Array<() => void> = [];
  /**
   * Calls to fail as a dropped connection does: before the computer got them, or after it did them; `down`
   * keeps the connection down that long.
   */
  drops: Array<{ method: string; nth: number; when: 'lost' | 'reply-lost'; down?: number }> = [];
  private seen = new Map<string, number>();
  /** Pieces after the first `after` wait until `open` resolves (to look at the strip mid-way). */
  gate: { after: number; open: Promise<void> } | null = null;

  setConnected(up: boolean): void {
    this.connected = up;
    if (up) for (const r of this.reconnected.splice(0)) r();
  }

  call: HostCall = async <T,>(_host: string, method: string, params?: unknown, _t?: number, opts?: CallOptions) => {
    if (!this.connected) {
      if (!opts?.waitForConnectionMs) throw new RpcError('Host test is not connected');
      await new Promise<void>((resolve, reject) => {
        this.reconnected.push(resolve);
        opts.signal?.addEventListener('abort', () => reject(new Error('aborted')));
      });
    }
    const nth = (this.seen.get(method) ?? 0) + 1;
    if (method === 'fs.uploadChunk' && this.gate && nth > this.gate.after) await this.gate.open;
    this.seen.set(method, nth);
    const drop = this.drops.find((d) => d.method === method && d.nth === nth);
    const cut = () => {
      if (drop?.down) {
        this.connected = false;
        setTimeout(() => this.setConnected(true), drop.down);
      }
      return new RpcError('connection closed');
    };
    if (drop?.when === 'lost') throw cut();
    const out = this.handle(method, params as Record<string, unknown>);
    if (drop?.when === 'reply-lost') throw cut();
    return out as T;
  };

  private handle(method: string, p: Record<string, unknown>): unknown {
    this.log.push(method);
    const fail = (msg: string) => {
      throw new RpcError(msg, true);
    };
    switch (method) {
      case 'fs.uploadStart': {
        const id = `u${++this.n}`;
        this.temps.set(id, { dest: String(p.path), parts: [], written: 0 });
        return { id };
      }
      case 'fs.uploadChunk': {
        const up = this.temps.get(String(p.id));
        if (!up) return fail('upload not found (it may have expired)');
        if (p.offset !== up.written) return fail('unexpected offset');
        const bytes = Uint8Array.from(atob(String(p.data)), (c) => c.charCodeAt(0));
        up.parts.push(bytes);
        up.written += bytes.length;
        return { written: up.written };
      }
      case 'fs.uploadFinish': {
        const up = this.temps.get(String(p.id));
        if (!up) return fail('upload not found (it may have expired)');
        this.temps.delete(String(p.id));
        const all = new Uint8Array(up.written);
        let at = 0;
        for (const part of up.parts) {
          all.set(part, at);
          at += part.length;
        }
        this.files.set(up.dest, all);
        return { bytes: up.written };
      }
      case 'fs.uploadAbort':
        this.temps.delete(String(p.id));
        return { ok: true };
      case 'fs.stat': {
        const f = this.files.get(String(p.path));
        if (!f) return fail('no such file');
        return { size: f.length };
      }
    }
    return fail(`unknown method ${method}`);
  }
}

function fileOf(name: string, size: number): { file: File; bytes: Uint8Array } {
  const bytes = new Uint8Array(size);
  for (let i = 0; i < size; i++) bytes[i] = (i * 31 + 7) & 0xff;
  return { file: new File([bytes], name), bytes };
}

/** Byte for byte (toEqual on a large array compares element by element, slowly). */
const same = (got: Uint8Array | undefined, want: Uint8Array) => !!got && Buffer.from(got).equals(Buffer.from(want));

const mine = (batch: number): UploadTask[] => uploadsSnapshot().filter((t) => t.batch === batch);
const settled = async (batch: number) =>
  vi.waitFor(() => {
    const t = mine(batch);
    expect(t.length).toBeGreaterThan(0);
    expect(t.every((x) => x.status !== 'queued' && x.status !== 'running')).toBe(true);
  });

afterEach(() => resetUploadsForTests());

describe('uploads', () => {
  it('sends the files in pieces, one file after the other, and says each one arrived', async () => {
    const pc = new FakeComputer();
    const a = fileOf('a.bin', UPLOAD_CHUNK_BYTES * 2 + 1000);
    const b = fileOf('b.txt', 10);
    const arrived: string[] = [];
    const off = onUploaded((host, dir) => arrived.push(`${host}:${dir}`));
    const batch = startUploads({ call: pc.call }, 'h1', '/home/me/in', [a.file, b.file]);
    await settled(batch);
    off();
    expect(mine(batch).map((t) => t.status)).toEqual(['done', 'done']);
    expect(same(pc.files.get('/home/me/in/a.bin'), a.bytes)).toBe(true);
    expect(same(pc.files.get('/home/me/in/b.txt'), b.bytes)).toBe(true);
    expect(pc.log.filter((m) => m === 'fs.uploadChunk')).toHaveLength(4);
    expect(arrived).toEqual(['h1:/home/me/in', 'h1:/home/me/in']);
    expect(describeUploads(mine(batch)).title).toBe('Uploaded 2 files');
    expect(describeUploads(mine(batch)).detail).toBe('to /home/me/in');
  });

  it('shows the file, how far it is and which of how many while it goes', async () => {
    const pc = new FakeComputer();
    let open!: () => void;
    pc.gate = { after: 2, open: new Promise((r) => (open = r)) };
    const a = fileOf('big.iso', UPLOAD_CHUNK_BYTES * 4);
    const b = fileOf('small.txt', 5);
    const batch = startUploads({ call: pc.call }, 'h1', '/data', [a.file, b.file]);
    await vi.waitFor(() => expect(mine(batch)[0].doneBytes).toBe(UPLOAD_CHUNK_BYTES * 2));
    const t = mine(batch);
    const said = describeUploads(t, t[0].startedAt + 2000);
    expect(said.title).toBe('Uploading big.iso · 50%');
    expect(said.detail).toBe('512.0 KB of 1.0 MB · 256.0 KB/s · file 1 of 2');
    expect(said.state).toBe('active');
    expect(said.percent).toBe(50);
    open();
    await settled(batch);
    expect(describeUploads(mine(batch)).state).toBe('done');
  });

  it('goes on after the connection dropped, whether or not the computer had the piece', async () => {
    const pc = new FakeComputer();
    const a = fileOf('a.bin', UPLOAD_CHUNK_BYTES * 3);
    // The 2nd piece is lost on the way; the 3rd is written but its answer is lost.
    pc.drops.push({ method: 'fs.uploadChunk', nth: 2, when: 'lost' });
    pc.drops.push({ method: 'fs.uploadChunk', nth: 4, when: 'reply-lost' });
    const batch = startUploads({ call: pc.call }, 'h1', '/d', [a.file]);
    await settled(batch);
    expect(mine(batch)[0].status).toBe('done');
    expect(same(pc.files.get('/d/a.bin'), a.bytes)).toBe(true);
  });

  it('waits for the computer when the connection is down, and goes on when it is back', async () => {
    const pc = new FakeComputer();
    const a = fileOf('a.bin', UPLOAD_CHUNK_BYTES * 2);
    // The first piece is written, then the connection goes for a moment and its answer with it.
    pc.drops.push({ method: 'fs.uploadChunk', nth: 1, when: 'reply-lost', down: 80 });
    const batch = startUploads({ call: pc.call }, 'h1', '/d', [a.file]);
    await vi.waitFor(() => expect(pc.connected).toBe(false));
    expect(mine(batch)[0].status).toBe('running');
    await settled(batch);
    expect(mine(batch)[0].status).toBe('done');
    expect(same(pc.files.get('/d/a.bin'), a.bytes)).toBe(true);
  });

  it('a finish whose answer was lost is checked against the file', async () => {
    const pc = new FakeComputer();
    const a = fileOf('a.bin', 1000);
    pc.drops.push({ method: 'fs.uploadFinish', nth: 1, when: 'reply-lost' });
    const batch = startUploads({ call: pc.call }, 'h1', '/d', [a.file]);
    await settled(batch);
    expect(mine(batch)[0].status).toBe('done');
  });

  it('an error from the computer fails that file, says why, and the next file still goes', async () => {
    const pc = new FakeComputer();
    const a = fileOf('a.bin', 1000);
    const b = fileOf('b.bin', 1000);
    // The computer forgets the first upload (as when it restarted).
    const call: HostCall = async (...args) => {
      if (args[1] === 'fs.uploadChunk' && pc.temps.has('u1')) pc.temps.delete('u1');
      return pc.call(...args);
    };
    const batch = startUploads({ call }, 'h1', '/d', [a.file, b.file]);
    await settled(batch);
    expect(mine(batch).map((t) => t.status)).toEqual(['failed', 'done']);
    const said = describeUploads(mine(batch));
    expect(said.title).toBe('Uploaded 1 of 2 · 1 failed');
    expect(said.detail).toBe('upload not found (it may have expired)');
    expect(said.state).toBe('failed');
  });

  it('Cancel stops the file being sent, drops its part on the computer, and does not send the rest', async () => {
    const pc = new FakeComputer();
    let release!: () => void;
    pc.gate = { after: 0, open: new Promise((r) => (release = r)) };
    const batch = startUploads({ call: pc.call }, 'h1', '/d', [fileOf('a.bin', 5000).file, fileOf('b.bin', 5).file]);
    await vi.waitFor(() => expect(pc.temps.size).toBe(1));
    cancelUploads(batch);
    release();
    await settled(batch);
    expect(mine(batch).map((t) => t.status)).toEqual(['cancelled', 'cancelled']);
    await vi.waitFor(() => expect(pc.log).toContain('fs.uploadAbort'));
    expect(pc.temps.size).toBe(0);
    expect(pc.files.size).toBe(0);
    expect(describeUploads(mine(batch)).title).toBe('Upload stopped');
  });

  it('files picked while others are going join them; a finished batch can be dismissed', async () => {
    const pc = new FakeComputer();
    let release!: () => void;
    pc.gate = { after: 0, open: new Promise((r) => (release = r)) };
    const first = startUploads({ call: pc.call }, 'h1', '/d', [fileOf('a.bin', 100).file]);
    const second = startUploads({ call: pc.call }, 'h1', '/d/sub', [fileOf('b.bin', 100).file]);
    const other = startUploads({ call: pc.call }, 'h2', '/x', [fileOf('c.bin', 100).file]);
    expect(second).toBe(first);
    expect(other).not.toBe(first);
    expect(describeUploads(mine(first), Date.now()).detail).toMatch(/file 1 of 2$/);
    release();
    await settled(first);
    await settled(other);
    expect([...pc.files.keys()].sort()).toEqual(['/d/a.bin', '/d/sub/b.bin', '/x/c.bin']);
    dismissUploads(first);
    expect(mine(first)).toEqual([]);
    expect(mine(other)).toHaveLength(1);
  });

  it('tells in a toast how a batch ended when no Files panel of that computer is on screen', async () => {
    const pc = new FakeComputer();
    const notify = vi.fn();
    const batch = startUploads({ call: pc.call, notify }, 'h1', '/d', [fileOf('a.bin', 10).file]);
    await settled(batch);
    await vi.waitFor(() => expect(notify).toHaveBeenCalledWith('Uploaded a.bin', 'success'));
  });
});
