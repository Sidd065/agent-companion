import fs from 'node:fs';
import path from 'node:path';
import type { PairedHostCredentials } from '@agentc/protocol';
import { isSafeBlobId } from './shell-policy.js';

export interface WindowBounds {
  x?: number;
  y?: number;
  width: number;
  height: number;
  maximized?: boolean;
}

function writeFileAtomic(filePath: string, body: string): void {
  const dir = path.dirname(filePath);
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const tmp = `${filePath}.${process.pid}.${Date.now()}.tmp`;
  fs.writeFileSync(tmp, body, { mode: 0o600 });
  fs.renameSync(tmp, filePath);
}

export class AtomicJsonStore<T> {
  constructor(
    private readonly filePath: string,
    private readonly fallback: T,
  ) {}

  read(): T {
    try {
      const raw = fs.readFileSync(this.filePath, 'utf8');
      return JSON.parse(raw) as T;
    } catch {
      return structuredClone(this.fallback);
    }
  }

  write(data: T): void {
    writeFileAtomic(this.filePath, JSON.stringify(data, null, 2) + '\n');
  }
}

/** Largest attachment kept on disk for an unsent message (base64 characters, about 48 MiB of data). */
export const MAX_DRAFT_BLOB_CHARS = 64 * 1024 * 1024;

/**
 * Files attached to messages that have not been sent yet. They live outside
 * drafts.json so typing never rewrites megabytes of image data.
 */
export class DraftBlobStore {
  constructor(private readonly dir: string) {}

  private fileFor(id: string): string {
    return path.join(this.dir, `${id}.b64`);
  }

  put(id: string, base64: string): boolean {
    if (!isSafeBlobId(id) || typeof base64 !== 'string' || base64.length > MAX_DRAFT_BLOB_CHARS) return false;
    try {
      writeFileAtomic(this.fileFor(id), base64);
      return true;
    } catch {
      return false;
    }
  }

  get(id: string): string | null {
    if (!isSafeBlobId(id)) return null;
    try {
      return fs.readFileSync(this.fileFor(id), 'utf8');
    } catch {
      return null;
    }
  }

  delete(id: string): void {
    if (!isSafeBlobId(id)) return;
    try {
      fs.unlinkSync(this.fileFor(id));
    } catch {
      // already gone
    }
  }

  /** Removes every stored attachment whose id is not in `keepIds`. Returns how many were removed. */
  prune(keepIds: string[]): number {
    const keep = new Set(keepIds.filter(isSafeBlobId));
    let removed = 0;
    let names: string[] = [];
    try {
      names = fs.readdirSync(this.dir);
    } catch {
      return 0;
    }
    for (const name of names) {
      const id = name.endsWith('.b64') ? name.slice(0, -4) : '';
      const leftover = name.endsWith('.tmp');
      if ((id && !keep.has(id)) || leftover) {
        try {
          fs.unlinkSync(path.join(this.dir, name));
          removed++;
        } catch {
          // ignore
        }
      }
    }
    return removed;
  }
}

export interface DesktopStores {
  hosts: AtomicJsonStore<PairedHostCredentials[]>;
  settings: AtomicJsonStore<Record<string, unknown>>;
  notes: AtomicJsonStore<Record<string, unknown>>;
  bounds: AtomicJsonStore<WindowBounds>;
  /** Unsent message text per thread. */
  drafts: AtomicJsonStore<Record<string, unknown>>;
  /** Where the user was: open thread, panels, sizes. */
  ui: AtomicJsonStore<Record<string, unknown>>;
  draftBlobs: DraftBlobStore;
}

export function openDesktopStores(baseDir: string): DesktopStores {
  fs.mkdirSync(baseDir, { recursive: true, mode: 0o700 });
  return {
    hosts: new AtomicJsonStore<PairedHostCredentials[]>(path.join(baseDir, 'hosts.json'), []),
    settings: new AtomicJsonStore<Record<string, unknown>>(path.join(baseDir, 'settings.json'), {}),
    notes: new AtomicJsonStore<Record<string, unknown>>(path.join(baseDir, 'notes.json'), {}),
    bounds: new AtomicJsonStore<WindowBounds>(path.join(baseDir, 'window-bounds.json'), {
      width: 1380,
      height: 860,
    }),
    drafts: new AtomicJsonStore<Record<string, unknown>>(path.join(baseDir, 'drafts.json'), {}),
    ui: new AtomicJsonStore<Record<string, unknown>>(path.join(baseDir, 'ui-state.json'), {}),
    draftBlobs: new DraftBlobStore(path.join(baseDir, 'draft-attachments')),
  };
}
