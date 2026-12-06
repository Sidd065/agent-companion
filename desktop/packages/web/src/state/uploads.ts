import { useEffect, useSyncExternalStore } from 'react';
import type { CallOptions } from '@agentc/client-core';

/**
 * Files on their way to a computer. Kept outside the Files panel so that an upload goes on, and can still be
 * followed, when the user switches thread or tab while it runs; the panel shows the last batch of its computer
 * (UploadStrip).
 */

export type UploadStatus = 'queued' | 'running' | 'done' | 'failed' | 'cancelled';

export interface UploadTask {
  readonly id: number;
  /** The files picked together. */
  readonly batch: number;
  readonly hostId: string;
  /** The folder it goes into. */
  readonly dir: string;
  readonly name: string;
  readonly totalBytes: number;
  readonly doneBytes: number;
  readonly status: UploadStatus;
  readonly error?: string;
  /** Epoch ms, 0 until it starts. */
  readonly startedAt: number;
  readonly endedAt: number;
}

export type HostCall = <T = unknown>(
  hostId: string,
  method: string,
  params?: unknown,
  timeoutMs?: number,
  opts?: CallOptions,
) => Promise<T>;

/** What a chunk call carries (as base64, a third more on the wire). */
export const UPLOAD_CHUNK_BYTES = 256 * 1024;
/**
 * How long an upload waits for its computer when the connection drops under it, before it gives up. The
 * computer keeps a started upload for 15 minutes.
 */
export const UPLOAD_RECONNECT_WAIT_MS = 5 * 60_000;
const CHUNK_TIMEOUT_MS = 60_000;
/** Progress is passed on at most this often (a fast network sends hundreds of chunks a second). */
const PROGRESS_EVERY_MS = 100;

let tasks: readonly UploadTask[] = [];
let nextId = 1;
let nextBatch = 1;
const aborts = new Map<number, AbortController>();
/** The files still to send, by task. */
const queuedFiles = new Map<number, File>();
const listeners = new Set<() => void>();
const arrivedListeners = new Set<(hostId: string, dir: string) => void>();
/** Strips on screen, by computer: when there is none, the end of a batch is said in a toast instead. */
const watching = new Map<string, number>();
let progressTimer: ReturnType<typeof setTimeout> | null = null;

function changed(): void {
  if (progressTimer) {
    clearTimeout(progressTimer);
    progressTimer = null;
  }
  for (const l of [...listeners]) l();
}

function patch(id: number, p: Partial<UploadTask>, now = true): void {
  tasks = tasks.map((t) => (t.id === id ? { ...t, ...p } : t));
  if (now) changed();
  else if (!progressTimer) progressTimer = setTimeout(changed, PROGRESS_EVERY_MS);
}

export function isFinished(t: UploadTask): boolean {
  return t.status === 'done' || t.status === 'failed' || t.status === 'cancelled';
}

/** Bytes a second so far, 0 until there is enough to tell. */
export function uploadSpeed(t: UploadTask, now = Date.now()): number {
  if (t.status !== 'running' || !t.startedAt || now - t.startedAt < 300) return 0;
  return (t.doneBytes * 1000) / (now - t.startedAt);
}

/** The same sizes as the phone app shows. */
export function formatBytes(n: number): string {
  if (n < 1024) return `${Math.round(n)} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1048576).toFixed(1)} MB`;
  return `${(n / 1073741824).toFixed(2)} GB`;
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = '';
  const step = 0x8000;
  for (let i = 0; i < bytes.length; i += step) {
    bin += String.fromCharCode(...bytes.subarray(i, i + step));
  }
  return btoa(bin);
}

/** Whether the computer itself gave this error (as opposed to the call getting no answer). */
function fromComputer(e: unknown): boolean {
  return (e as { remote?: unknown } | null)?.remote === true;
}

/** The call's answer, or a rejection as soon as the upload is cancelled (the call itself cannot be taken back). */
function unlessCancelled<T>(signal: AbortSignal, p: Promise<T>): Promise<T> {
  if (signal.aborted) return Promise.reject(new Error('cancelled'));
  return new Promise<T>((resolve, reject) => {
    const stop = () => reject(new Error('cancelled'));
    signal.addEventListener('abort', stop, { once: true });
    p.then(
      (v) => {
        signal.removeEventListener('abort', stop);
        resolve(v);
      },
      (e) => {
        signal.removeEventListener('abort', stop);
        reject(e);
      },
    );
  });
}

/**
 * Makes a call, and makes it again when the connection failed under it (the laptop slept, the network changed),
 * waiting for the computer to be back. `again` is told the error the computer gave to a call made again, and
 * says whether that means it had been done before the connection went.
 */
async function persist<T>(
  signal: AbortSignal,
  attempt: (opts: CallOptions | undefined) => Promise<T>,
  again?: (e: Error) => Promise<T | undefined>,
): Promise<T> {
  let firstFailure = 0;
  for (let tries = 0; ; tries++) {
    try {
      return await unlessCancelled(
        signal,
        attempt(tries ? { waitForConnectionMs: UPLOAD_RECONNECT_WAIT_MS, signal } : undefined),
      );
    } catch (e) {
      if (signal.aborted) throw e;
      if (fromComputer(e)) {
        if (tries && again) {
          const done = await again(e as Error);
          if (done !== undefined) return done;
        }
        throw e;
      }
      firstFailure ||= Date.now();
      if (tries >= 50 || Date.now() - firstFailure > UPLOAD_RECONNECT_WAIT_MS) throw e;
    }
  }
}

async function uploadOne(call: HostCall, t: UploadTask, file: File, signal: AbortSignal): Promise<void> {
  const { hostId } = t;
  const dest = t.dir === '/' ? `/${t.name}` : `${t.dir}/${t.name}`;
  const started = await persist(signal, (o) =>
    call<{ id: string }>(hostId, 'fs.uploadStart', { path: dest, overwrite: true, mkdirs: true }, undefined, o),
  );
  const id = started.id;
  try {
    let offset = 0;
    while (offset < file.size) {
      if (signal.aborted) throw new Error('cancelled');
      // Read a piece at a time: a big file is not held in memory, and the bar moves from the start.
      const piece = new Uint8Array(await file.slice(offset, offset + UPLOAD_CHUNK_BYTES).arrayBuffer());
      const data = bytesToBase64(piece);
      const at = offset;
      await persist(
        signal,
        (o) => call(hostId, 'fs.uploadChunk', { id, offset: at, data }, CHUNK_TIMEOUT_MS, o),
        // The computer takes the bytes in order only: told again a piece it has, it says so. That piece had
        // arrived before the connection went.
        async (e) => (/unexpected offset/.test(e.message) ? true : undefined),
      );
      offset += piece.length;
      patch(t.id, { doneBytes: offset }, false);
    }
    if (signal.aborted) throw new Error('cancelled');
    await persist(
      signal,
      (o) => call(hostId, 'fs.uploadFinish', { id }, undefined, o),
      // Finished just before the connection went, the computer no longer knows the upload: the file tells.
      async (e) => {
        if (!/not found/.test(e.message)) return undefined;
        const st = await call<{ size?: number }>(hostId, 'fs.stat', { path: dest }, 15_000, {
          waitForConnectionMs: 30_000,
        }).catch(() => null);
        return st && st.size === file.size ? true : undefined;
      },
    );
  } catch (e) {
    // Also when cancelled: the computer drops what it has of it.
    void call(hostId, 'fs.uploadAbort', { id }, 10_000, { waitForConnectionMs: 2_000 }).catch(() => {});
    throw e;
  }
}

export interface UploadDeps {
  call: HostCall;
  /** Said when a batch ends and no Files panel of its computer is on screen. */
  notify?: (text: string, level: 'success' | 'error' | 'info') => void;
}

/**
 * Sends the files one after the other into `dir` on the computer; returns their batch. Files picked while a
 * batch for the same computer is still going join it (one queue, one strip).
 */
export function startUploads(deps: UploadDeps, hostId: string, dir: string, files: readonly File[]): number {
  const going = tasks.find((t) => t.hostId === hostId && !isFinished(t) && !aborts.get(t.batch)?.signal.aborted);
  const batch = going ? going.batch : nextBatch++;
  const created: UploadTask[] = files.map((f) => {
    const t: UploadTask = {
      id: nextId++,
      batch,
      hostId,
      dir,
      name: f.name,
      totalBytes: f.size,
      doneBytes: 0,
      status: 'queued',
      startedAt: 0,
      endedAt: 0,
    };
    queuedFiles.set(t.id, f);
    return t;
  });
  if (going) {
    tasks = [...tasks, ...created];
    changed();
    return batch;
  }
  // Batches of this computer that are over make room (what they said has been shown).
  const over = new Set(tasks.filter((t) => t.hostId === hostId).map((t) => t.batch));
  for (const t of tasks) if (!isFinished(t)) over.delete(t.batch);
  tasks = [...tasks.filter((t) => !over.has(t.batch)), ...created];
  const abort = new AbortController();
  aborts.set(batch, abort);
  changed();
  void (async () => {
    for (;;) {
      const t = tasks.find((x) => x.batch === batch && x.status === 'queued');
      if (!t) break;
      const file = queuedFiles.get(t.id);
      queuedFiles.delete(t.id);
      if (abort.signal.aborted || !file) {
        patch(t.id, { status: 'cancelled', endedAt: Date.now() });
        continue;
      }
      patch(t.id, { status: 'running', startedAt: Date.now() });
      try {
        await uploadOne(deps.call, t, file, abort.signal);
        patch(t.id, { status: 'done', doneBytes: t.totalBytes, endedAt: Date.now() });
        for (const l of [...arrivedListeners]) l(hostId, t.dir);
      } catch (e) {
        if (abort.signal.aborted) patch(t.id, { status: 'cancelled', endedAt: Date.now() });
        else patch(t.id, { status: 'failed', error: (e as Error).message || String(e), endedAt: Date.now() });
      }
    }
    aborts.delete(batch);
    if (deps.notify && !(watching.get(hostId) ?? 0)) {
      const mine = tasks.filter((t) => t.batch === batch);
      const failed = mine.filter((t) => t.status === 'failed');
      if (failed.length) deps.notify(`Upload failed: ${failed[0].name}: ${failed[0].error ?? ''}`, 'error');
      else if (mine.length && mine.every((t) => t.status === 'done'))
        deps.notify(mine.length === 1 ? `Uploaded ${mine[0].name}` : `Uploaded ${mine.length} files`, 'success');
    }
  })();
  return batch;
}

/** Stops a batch: the file being sent is dropped on the computer, the ones after it are not sent. */
export function cancelUploads(batch: number): void {
  aborts.get(batch)?.abort();
}

/** Takes a batch that is over off the screen. */
export function dismissUploads(batch: number): void {
  if (!tasks.some((t) => t.batch === batch)) return;
  if (tasks.some((t) => t.batch === batch && !isFinished(t))) return;
  tasks = tasks.filter((t) => t.batch !== batch);
  changed();
}

/** Called for every file that arrived, with its computer and folder. */
export function onUploaded(listener: (hostId: string, dir: string) => void): () => void {
  arrivedListeners.add(listener);
  return () => arrivedListeners.delete(listener);
}

const subscribe = (l: () => void): (() => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
const snapshot = (): readonly UploadTask[] => tasks;

/** Every task known, oldest first. */
export function uploadsSnapshot(): readonly UploadTask[] {
  return tasks;
}

/** The files of the last batch sent to this computer, while it is on screen. */
export function useLatestUploads(hostId: string | null | undefined): readonly UploadTask[] {
  const all = useSyncExternalStore(subscribe, snapshot, snapshot);
  useEffect(() => {
    if (!hostId) return;
    watching.set(hostId, (watching.get(hostId) ?? 0) + 1);
    return () => {
      const n = (watching.get(hostId) ?? 1) - 1;
      if (n > 0) watching.set(hostId, n);
      else watching.delete(hostId);
    };
  }, [hostId]);
  if (!hostId) return [];
  let last = 0;
  for (const t of all) if (t.hostId === hostId && t.batch > last) last = t.batch;
  return last ? all.filter((t) => t.batch === last) : [];
}

/** For tests: forgets everything. */
export function resetUploadsForTests(): void {
  for (const a of aborts.values()) a.abort();
  aborts.clear();
  queuedFiles.clear();
  tasks = [];
  watching.clear();
  changed();
}
