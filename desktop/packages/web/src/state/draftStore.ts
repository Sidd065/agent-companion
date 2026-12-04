import { useSyncExternalStore } from 'react';

/**
 * Unsent messages, kept per thread on this device.
 *
 * The composer used to hold its text in component state and mirror it to the
 * daemon, then read it back from a session summary the daemon never refreshed.
 * Switching threads therefore emptied the box. Here the device holds what is
 * being written: every thread (and the "new thread" screen) has its own draft
 * with text, attachments and quoted context, it survives any navigation, and
 * it is written to disk so it also survives a restart.
 *
 * The text of a thread's draft is also on the user's other devices: the
 * computer the thread runs on keeps it and says when it changes (textSync.ts
 * decides what goes where; this store tells it of every change through
 * `onTextChange`, and remembers per thread the text both sides last agreed
 * on). Attachments and quoted context stay on the device they were added on.
 */

export interface DraftAttachment {
  id: string;
  type: 'image' | 'file' | 'path';
  name: string;
  mime: string;
  data?: string;
  path?: string;
  previewUrl?: string;
  sizeBytes?: number;
}

export interface DraftChip {
  id: string;
  kind: 'citation' | 'diff-comment' | 'file-comment' | 'terminal' | 'side-chat';
  label: string;
  content: string;
}

export interface ThreadDraft {
  text: string;
  attachments: DraftAttachment[];
  chips: DraftChip[];
  updatedAt: number;
}

/** The draft of the "new thread" screen. One prompt, whichever host or folder is picked. */
export const NEW_THREAD_DRAFT_KEY = 'new';

export function threadDraftKey(hostId: string, sessionId: string): string {
  return `${hostId}:${sessionId}`;
}

export function draftKeyFor(mode: 'thread' | 'draft', hostId: string, sessionId?: string | null): string {
  return mode === 'thread' && hostId && sessionId ? threadDraftKey(hostId, sessionId) : NEW_THREAD_DRAFT_KEY;
}

const EMPTY: ThreadDraft = Object.freeze({
  text: '',
  attachments: Object.freeze([]) as unknown as DraftAttachment[],
  chips: Object.freeze([]) as unknown as DraftChip[],
  updatedAt: 0,
});

/** Where drafts are kept between runs. The desktop app uses files; tests use memory. */
export interface DraftBackend {
  load(): Promise<Record<string, unknown>>;
  save(doc: Record<string, unknown>): void;
  saveSync(doc: Record<string, unknown>): void;
  putBlob(id: string, base64: string): Promise<boolean>;
  getBlob(id: string): Promise<string | null>;
  deleteBlob(id: string): void;
  pruneBlobs(keepIds: string[]): void;
}

const MAX_DRAFTS = 200;
const PERSIST_DELAY_MS = 350;
const BLOB_ID_RE = /^[A-Za-z0-9_-]{1,96}$/;

function isEmptyDraft(d: ThreadDraft): boolean {
  return !d.text && d.attachments.length === 0 && d.chips.length === 0;
}

function previewFor(a: { type: string; mime: string }, data: string | undefined): string | undefined {
  return a.type === 'image' && data ? `data:${a.mime || 'image/png'};base64,${data}` : undefined;
}

export class DraftStore {
  private drafts = new Map<string, ThreadDraft>();
  private listeners = new Set<() => void>();
  private version = 0;
  /** Changes only when a thread gains or loses an unsent message (not on every keystroke). */
  private contentVersion = 0;
  private timer: ReturnType<typeof setTimeout> | null = null;
  /** Attachment ids whose data is already on disk. */
  private storedBlobs = new Set<string>();
  private loaded = false;
  /** Per thread: the text this device and the thread's computer last had in common (textSync.ts). */
  private synced = new Map<string, string>();
  /** Told the key of every draft whose text has changed, whoever changed it. */
  onTextChange: ((key: string) => void) | null = null;

  constructor(private backend: DraftBackend) {}

  /** Swaps the storage backend (used by tests and by non-desktop builds). */
  useBackend(backend: DraftBackend): void {
    this.backend = backend;
  }

  /** Reads saved drafts. Safe to call more than once; later calls do nothing. */
  async load(): Promise<void> {
    if (this.loaded) return;
    this.loaded = true;
    let doc: Record<string, unknown> = {};
    try {
      doc = (await this.backend.load()) ?? {};
    } catch {
      doc = {};
    }
    const saved = (doc.drafts && typeof doc.drafts === 'object' ? doc.drafts : {}) as Record<string, unknown>;
    const agreed = (doc.synced && typeof doc.synced === 'object' ? doc.synced : {}) as Record<string, unknown>;
    for (const [key, text] of Object.entries(agreed)) {
      if (typeof text === 'string' && !this.synced.has(key)) this.synced.set(key, text);
    }
    const keep: string[] = [];
    for (const [key, raw] of Object.entries(saved)) {
      if (!raw || typeof raw !== 'object') continue;
      const r = raw as Partial<ThreadDraft>;
      const attachments: DraftAttachment[] = [];
      for (const a of Array.isArray(r.attachments) ? r.attachments : []) {
        if (!a || typeof a !== 'object' || typeof a.id !== 'string') continue;
        if (a.type === 'path') {
          attachments.push({ ...a, data: undefined, previewUrl: undefined });
          continue;
        }
        let data: string | null = null;
        try {
          data = await this.backend.getBlob(a.id);
        } catch {
          data = null;
        }
        if (!data) continue; // the file is gone; a name without content is of no use
        this.storedBlobs.add(a.id);
        keep.push(a.id);
        attachments.push({ ...a, data, previewUrl: previewFor(a, data) });
      }
      const chips = (Array.isArray(r.chips) ? r.chips : []).filter(
        (c): c is DraftChip => Boolean(c) && typeof c.id === 'string' && typeof c.content === 'string',
      );
      const draft: ThreadDraft = {
        text: typeof r.text === 'string' ? r.text : '',
        attachments,
        chips,
        updatedAt: Number(r.updatedAt) || 0,
      };
      // A draft typed while saved ones were still loading wins over the saved copy.
      if (!isEmptyDraft(draft) && !this.drafts.has(key)) this.drafts.set(key, draft);
    }
    try {
      this.backend.pruneBlobs(keep);
    } catch {
      // ignore
    }
    this.contentVersion++;
    this.bump();
  }

  get(key: string): ThreadDraft {
    return this.drafts.get(key) ?? EMPTY;
  }

  /** The text this device and the thread's computer last had in common, if they ever compared. */
  getSynced(key: string): string | undefined {
    return this.synced.get(key);
  }

  setSynced(key: string, text: string): void {
    if (this.synced.get(key) === text) return;
    this.synced.set(key, text);
    this.changed(false);
  }

  hasContent(key: string): boolean {
    const d = this.drafts.get(key);
    return Boolean(d) && !isEmptyDraft(d!);
  }

  /**
   * A thread's unsent message for the list of threads: its text (empty when only files or quoted context wait
   * there) and when it was last changed here; null when nothing waits.
   */
  unsentText(key: string): { text: string; at: number } | null {
    const d = this.drafts.get(key);
    return d && !isEmptyDraft(d) ? { text: d.text.trim() ? d.text : '', at: d.updatedAt } : null;
  }

  /** Keys of threads that hold an unsent message, for the sidebar marker. */
  keysWithContent(): string[] {
    const out: string[] = [];
    for (const [k, d] of this.drafts) if (!isEmptyDraft(d)) out.push(k);
    return out;
  }

  setText(key: string, text: string): void {
    const cur = this.get(key);
    if (cur.text === text) return;
    this.put(key, { ...cur, text });
  }

  setAttachments(key: string, attachments: DraftAttachment[]): void {
    const cur = this.get(key);
    const nextIds = new Set(attachments.map((a) => a.id));
    for (const a of cur.attachments) {
      if (!nextIds.has(a.id)) this.forgetBlob(a.id);
    }
    for (const a of attachments) {
      if (a.data && a.type !== 'path' && !this.storedBlobs.has(a.id) && BLOB_ID_RE.test(a.id)) {
        this.storedBlobs.add(a.id);
        void this.backend
          .putBlob(a.id, a.data)
          .then((ok) => {
            if (!ok) this.storedBlobs.delete(a.id);
          })
          .catch(() => this.storedBlobs.delete(a.id));
      }
    }
    this.put(key, { ...cur, attachments });
  }

  addChip(key: string, chip: Omit<DraftChip, 'id'>): void {
    const cur = this.get(key);
    const id = `chip-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    this.put(key, { ...cur, chips: [...cur.chips, { ...chip, id }] });
  }

  removeChip(key: string, chipId: string): void {
    const cur = this.get(key);
    if (!cur.chips.some((c) => c.id === chipId)) return;
    this.put(key, { ...cur, chips: cur.chips.filter((c) => c.id !== chipId) });
  }

  /**
   * Removes what was just sent from a draft and keeps anything added since.
   * Sending takes a moment; text typed during it is the start of the next
   * message and must not be wiped along with the one that went out.
   */
  consume(key: string, sent: { text: string; attachmentIds: string[]; chipIds: string[] }): void {
    const cur = this.drafts.get(key);
    if (!cur) return;
    let text = cur.text;
    if (text === sent.text) {
      text = '';
    } else if (sent.text && text.startsWith(sent.text)) {
      text = text.slice(sent.text.length).replace(/^\s+/, '');
    }
    const attachments = cur.attachments.filter((a) => !sent.attachmentIds.includes(a.id));
    for (const a of cur.attachments) {
      if (sent.attachmentIds.includes(a.id)) this.forgetBlob(a.id);
    }
    const chips = cur.chips.filter((c) => !sent.chipIds.includes(c.id));
    this.put(key, { ...cur, text, attachments, chips });
  }

  /** Empties a draft, typically right after its message was sent. */
  clear(key: string): void {
    const cur = this.drafts.get(key);
    if (!cur) return;
    for (const a of cur.attachments) this.forgetBlob(a.id);
    this.drafts.delete(key);
    this.contentVersion++;
    this.changed();
    if (cur.text) this.onTextChange?.(key);
  }

  /** Forgets a thread that is gone: its draft, and what was agreed about it. Nothing is said to its computer. */
  forget(key: string): void {
    this.synced.delete(key);
    const cur = this.drafts.get(key);
    if (!cur) return;
    for (const a of cur.attachments) this.forgetBlob(a.id);
    this.drafts.delete(key);
    this.contentVersion++;
    this.changed();
  }

  /** Forgets every draft of a host that was unpaired. */
  dropHost(hostId: string): void {
    const prefix = `${hostId}:`;
    for (const key of Array.from(this.synced.keys())) if (key.startsWith(prefix)) this.synced.delete(key);
    let any = false;
    for (const key of Array.from(this.drafts.keys())) {
      if (key.startsWith(prefix)) {
        for (const a of this.drafts.get(key)!.attachments) this.forgetBlob(a.id);
        this.drafts.delete(key);
        any = true;
      }
    }
    if (any) {
      this.contentVersion++;
      this.changed();
    }
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getVersion = (): number => this.version;

  getContentVersion = (): number => this.contentVersion;

  /** Writes pending changes now. Called when the window is closing. */
  flushSync(): void {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    try {
      this.backend.saveSync(this.serialize());
    } catch {
      // closing anyway
    }
  }

  /** What is written to disk: text, context and attachment names, never attachment data. */
  serialize(): Record<string, unknown> {
    const entries = Array.from(this.drafts.entries())
      .filter(([, d]) => !isEmptyDraft(d))
      .sort((a, b) => b[1].updatedAt - a[1].updatedAt)
      .slice(0, MAX_DRAFTS);
    const drafts: Record<string, unknown> = {};
    for (const [key, d] of entries) {
      drafts[key] = {
        text: d.text,
        chips: d.chips,
        updatedAt: d.updatedAt,
        attachments: d.attachments
          .filter((a) => a.type === 'path' || this.storedBlobs.has(a.id))
          .map((a) => ({
            id: a.id,
            type: a.type,
            name: a.name,
            mime: a.mime,
            path: a.path,
            sizeBytes: a.sizeBytes,
          })),
      };
    }
    // What was agreed with the computers, for the drafts that are kept (an emptied one has nothing to lose).
    const synced: Record<string, string> = {};
    for (const key of Object.keys(drafts)) {
      const t = this.synced.get(key);
      if (t !== undefined) synced[key] = t;
    }
    return { v: 1, drafts, synced };
  }

  private put(key: string, draft: ThreadDraft): void {
    const before = this.drafts.get(key);
    const had = Boolean(before);
    if (isEmptyDraft(draft)) {
      this.drafts.delete(key);
    } else {
      this.drafts.set(key, { ...draft, updatedAt: Date.now() });
    }
    // A thread gains or loses an unsent message; and, for the list of threads, its text begins or ends.
    if (had !== this.drafts.has(key) || Boolean(before?.text.trim()) !== Boolean(draft.text.trim())) this.contentVersion++;
    this.changed();
    if ((before?.text ?? '') !== draft.text) this.onTextChange?.(key);
  }

  private forgetBlob(id: string): void {
    if (!this.storedBlobs.delete(id)) return;
    try {
      this.backend.deleteBlob(id);
    } catch {
      // ignore
    }
  }

  private changed(visible = true): void {
    if (visible) this.bump();
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.timer = null;
      try {
        this.backend.save(this.serialize());
      } catch {
        // a failed save is retried on the next change or on close
      }
    }, PERSIST_DELAY_MS);
  }

  private bump(): void {
    this.version++;
    for (const l of this.listeners) l();
  }
}

const LS_DRAFTS = 'agentc.desktop.drafts.v1';

function defaultBackend(): DraftBackend {
  const bridge = typeof window !== 'undefined' ? window.agentcDesktop : undefined;
  if (bridge) {
    return {
      load: () => bridge.loadDrafts(),
      save: (doc) => void bridge.saveDrafts(doc),
      saveSync: (doc) => bridge.saveDraftsSync(doc),
      putBlob: (id, base64) => bridge.putDraftAttachment(id, base64),
      getBlob: (id) => bridge.getDraftAttachment(id),
      deleteBlob: (id) => void bridge.deleteDraftAttachment(id),
      pruneBlobs: (keep) => void bridge.pruneDraftAttachments(keep),
    };
  }
  // Plain browser (development): text survives a reload, attachments last for the session.
  const memory = new Map<string, string>();
  const ls = typeof localStorage !== 'undefined' ? localStorage : undefined;
  const write = (doc: Record<string, unknown>) => {
    try {
      ls?.setItem(LS_DRAFTS, JSON.stringify(doc));
    } catch {
      // storage full or unavailable
    }
  };
  return {
    load: async () => {
      try {
        return JSON.parse(ls?.getItem(LS_DRAFTS) || '{}') as Record<string, unknown>;
      } catch {
        return {};
      }
    },
    save: write,
    saveSync: write,
    putBlob: async (id, base64) => {
      memory.set(id, base64);
      return true;
    },
    getBlob: async (id) => memory.get(id) ?? null,
    deleteBlob: (id) => void memory.delete(id),
    pruneBlobs: () => {},
  };
}

export const draftStore = new DraftStore(defaultBackend());

/** The draft for one thread, re-rendering only when that draft changes. */
export function useThreadDraft(key: string): ThreadDraft {
  return useSyncExternalStore(draftStore.subscribe, () => draftStore.get(key));
}

/**
 * Changes when some thread gains or loses an unsent message. Pair it with
 * `draftStore.hasContent` to mark such threads without re-rendering on every keystroke.
 */
export function useDraftMarkers(): number {
  return useSyncExternalStore(draftStore.subscribe, draftStore.getContentVersion);
}
