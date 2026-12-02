import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  DraftStore,
  NEW_THREAD_DRAFT_KEY,
  draftKeyFor,
  threadDraftKey,
  type DraftAttachment,
  type DraftBackend,
} from './draftStore.js';

/** A stand-in for the desktop app's files: one saved document plus attachment blobs. */
function memoryBackend(initial: Record<string, unknown> = {}, blobs: Record<string, string> = {}) {
  const state = {
    doc: initial as Record<string, unknown>,
    blobs: new Map(Object.entries(blobs)),
    saves: 0,
    syncSaves: 0,
  };
  const backend: DraftBackend = {
    load: async () => state.doc,
    save: (doc) => {
      state.doc = JSON.parse(JSON.stringify(doc));
      state.saves++;
    },
    saveSync: (doc) => {
      state.doc = JSON.parse(JSON.stringify(doc));
      state.syncSaves++;
    },
    putBlob: async (id, base64) => {
      state.blobs.set(id, base64);
      return true;
    },
    getBlob: async (id) => state.blobs.get(id) ?? null,
    deleteBlob: (id) => void state.blobs.delete(id),
    pruneBlobs: (keep) => {
      for (const id of Array.from(state.blobs.keys())) if (!keep.includes(id)) state.blobs.delete(id);
    },
  };
  return { backend, state };
}

const image = (id: string): DraftAttachment => ({
  id,
  type: 'image',
  name: `${id}.png`,
  mime: 'image/png',
  data: 'QUJD',
  previewUrl: 'data:image/png;base64,QUJD',
  sizeBytes: 3,
});

describe('draft keys', () => {
  it('gives every thread its own key and the new-thread screen one shared key', () => {
    expect(draftKeyFor('thread', 'hostA', 's1')).toBe('hostA:s1');
    expect(draftKeyFor('thread', 'hostA', 's2')).not.toBe(draftKeyFor('thread', 'hostA', 's1'));
    expect(draftKeyFor('thread', 'hostB', 's1')).not.toBe(draftKeyFor('thread', 'hostA', 's1'));
    // Changing the host or folder on the new-thread screen must not lose the prompt being written.
    expect(draftKeyFor('draft', 'hostA')).toBe(NEW_THREAD_DRAFT_KEY);
    expect(draftKeyFor('draft', 'hostB')).toBe(NEW_THREAD_DRAFT_KEY);
  });
});

describe('DraftStore', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('keeps each thread’s unsent text when the user moves between threads', () => {
    const { backend } = memoryBackend();
    const store = new DraftStore(backend);
    const a = threadDraftKey('h', 'a');
    const b = threadDraftKey('h', 'b');

    store.setText(a, 'half written thought in A');
    expect(store.get(b).text).toBe(''); // opening B shows B's (empty) draft
    store.setText(b, 'note for B');
    expect(store.get(a).text).toBe('half written thought in A'); // and A is still there on return
    store.setText(NEW_THREAD_DRAFT_KEY, 'prompt for a brand new thread');
    expect(store.get(a).text).toBe('half written thought in A');
    expect(store.get(NEW_THREAD_DRAFT_KEY).text).toBe('prompt for a brand new thread');
  });

  it('returns the same object until that draft changes, so only its composer re-renders', () => {
    const store = new DraftStore(memoryBackend().backend);
    store.setText('h:a', 'x');
    const before = store.get('h:a');
    store.setText('h:b', 'y');
    expect(store.get('h:a')).toBe(before);
    expect(store.get('h:missing')).toBe(store.get('h:other-missing'));
  });

  it('saves shortly after typing and restores text, context and attachments after a restart', async () => {
    const { backend, state } = memoryBackend();
    const store = new DraftStore(backend);
    store.setText('h:a', 'survive a restart');
    store.setAttachments('h:a', [image('att-1')]);
    store.addChip('h:a', { kind: 'citation', label: 'quote', content: '> quoted' });
    expect(state.saves).toBe(0);
    await vi.advanceTimersByTimeAsync(400);
    expect(state.saves).toBe(1);
    // Attachment bytes live outside the document that is rewritten while typing.
    expect(JSON.stringify(state.doc)).not.toContain('QUJD');
    expect(state.blobs.get('att-1')).toBe('QUJD');

    const reopened = new DraftStore(backend);
    await reopened.load();
    const d = reopened.get('h:a');
    expect(d.text).toBe('survive a restart');
    expect(d.chips.map((c) => c.content)).toEqual(['> quoted']);
    expect(d.attachments).toHaveLength(1);
    expect(d.attachments[0]!.data).toBe('QUJD');
    expect(d.attachments[0]!.previewUrl).toBe('data:image/png;base64,QUJD');
  });

  it('writes immediately when the window is closing', () => {
    const { backend, state } = memoryBackend();
    const store = new DraftStore(backend);
    store.setText('h:a', 'typed just before quitting');
    store.flushSync();
    expect(state.syncSaves).toBe(1);
    expect(JSON.stringify(state.doc)).toContain('typed just before quitting');
  });

  it('after a send, removes only what was sent and keeps text typed while sending', () => {
    const { backend, state } = memoryBackend();
    const store = new DraftStore(backend);
    store.setText('h:a', 'first message');
    store.setAttachments('h:a', [image('att-1')]);
    store.addChip('h:a', { kind: 'terminal', label: 'out', content: 'x' });
    const sent = {
      text: store.get('h:a').text,
      attachmentIds: store.get('h:a').attachments.map((x) => x.id),
      chipIds: store.get('h:a').chips.map((x) => x.id),
    };
    // The user keeps typing and attaches another file while the send is in flight.
    store.setText('h:a', 'first message\nand already the next one');
    store.setAttachments('h:a', [...store.get('h:a').attachments, image('att-2')]);

    store.consume('h:a', sent);

    const d = store.get('h:a');
    expect(d.text).toBe('and already the next one');
    expect(d.attachments.map((x) => x.id)).toEqual(['att-2']);
    expect(d.chips).toEqual([]);
    expect(state.blobs.has('att-1')).toBe(false);
  });

  it('empties the draft completely when nothing was typed during the send', () => {
    const store = new DraftStore(memoryBackend().backend);
    store.setText('h:a', 'only message');
    store.consume('h:a', { text: 'only message', attachmentIds: [], chipIds: [] });
    expect(store.hasContent('h:a')).toBe(false);
  });

  it('marks which threads hold an unsent message without changing on every keystroke', () => {
    const store = new DraftStore(memoryBackend().backend);
    const v0 = store.getContentVersion();
    store.setText('h:a', 'h');
    const v1 = store.getContentVersion();
    expect(v1).not.toBe(v0);
    store.setText('h:a', 'he');
    store.setText('h:a', 'hello');
    expect(store.getContentVersion()).toBe(v1); // still "has a draft": no change
    expect(store.keysWithContent()).toEqual(['h:a']);
    store.setText('h:a', '');
    expect(store.getContentVersion()).not.toBe(v1);
    expect(store.keysWithContent()).toEqual([]);
  });

  it('forgets drafts of a deleted thread and of an unpaired host, including their files', async () => {
    const { backend, state } = memoryBackend();
    const store = new DraftStore(backend);
    store.setText('h1:a', 'one');
    store.setAttachments('h1:a', [image('att-1')]);
    store.setText('h1:b', 'two');
    store.setText('h2:a', 'other host');
    await vi.advanceTimersByTimeAsync(10);

    store.clear('h1:b');
    expect(store.hasContent('h1:b')).toBe(false);
    store.dropHost('h1');
    expect(store.keysWithContent()).toEqual(['h2:a']);
    expect(state.blobs.size).toBe(0);
  });

  it('drops an attachment whose file is gone and removes files no draft refers to', async () => {
    const { backend, state } = memoryBackend(
      {
        v: 1,
        drafts: {
          'h:a': {
            text: 'has a missing image',
            chips: [],
            updatedAt: 5,
            attachments: [
              { id: 'att-gone', type: 'image', name: 'gone.png', mime: 'image/png' },
              { id: 'att-kept', type: 'image', name: 'kept.png', mime: 'image/png' },
            ],
          },
        },
      },
      { 'att-kept': 'S0VQVA==', 'att-orphan': 'T1JQSA==' },
    );
    const store = new DraftStore(backend);
    await store.load();
    expect(store.get('h:a').attachments.map((x) => x.id)).toEqual(['att-kept']);
    expect(Array.from(state.blobs.keys())).toEqual(['att-kept']);
  });

  it('survives an unreadable or foreign saved file', async () => {
    const broken = memoryBackend({ drafts: 'not an object' } as unknown as Record<string, unknown>);
    const store = new DraftStore(broken.backend);
    await store.load();
    expect(store.keysWithContent()).toEqual([]);

    const throwing: DraftBackend = { ...memoryBackend().backend, load: async () => Promise.reject(new Error('disk')) };
    const store2 = new DraftStore(throwing);
    await store2.load();
    store2.setText('h:a', 'still usable');
    expect(store2.get('h:a').text).toBe('still usable');
  });

  it('does not let saved drafts overwrite text typed while they were loading', async () => {
    const { backend } = memoryBackend({ v: 1, drafts: { 'h:a': { text: 'old saved text', chips: [], attachments: [] } } });
    const store = new DraftStore(backend);
    const loading = store.load();
    store.setText('h:a', 'typed during startup');
    await loading;
    expect(store.get('h:a').text).toBe('typed during startup');
  });
});
