import React, { useCallback, useEffect, useState } from 'react';
import { RotateCcw, Trash2 } from 'lucide-react';
import type { TrashItem } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { confirmAction } from '../shell/ConfirmDialog.js';
import { agentShortName } from '../../utils/agents.js';
import { plainInlineTitle } from '../../utils/sessionHelpers.js';
import { CAP_TRASH, TRASH_DAYS, deletedAgo, goneIn, notePreview, trashSize } from '../../utils/trash.js';

interface HostTrash {
  items: TrashItem[] | null;
  days: number;
  error?: string;
}

/**
 * The threads deleted on each connected computer that keeps them (capability "trash"): restore one, or delete it
 * for good. They go by themselves after the computer's retention time (30 days).
 */
export const RecentlyDeleted: React.FC = () => {
  const { hostList, hostCan, callHost, pushToast } = useApp();
  const connected = hostList.filter((h) => h.state === 'connected');
  const keeping = connected.filter((h) => hostCan(h.creds.id, CAP_TRASH));
  const older = connected.filter((h) => !hostCan(h.creds.id, CAP_TRASH));
  const [byHost, setByHost] = useState<Record<string, HostTrash>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const hostIds = keeping.map((h) => h.creds.id).join(',');

  const load = useCallback(
    async (hostId: string) => {
      try {
        const res = await callHost<{ items?: TrashItem[]; days?: number }>(hostId, 'trash.list', {});
        setByHost((prev) => ({ ...prev, [hostId]: { items: res?.items ?? [], days: res?.days ?? TRASH_DAYS } }));
      } catch (e) {
        setByHost((prev) => ({
          ...prev,
          [hostId]: { items: prev[hostId]?.items ?? null, days: prev[hostId]?.days ?? TRASH_DAYS, error: (e as Error).message },
        }));
      }
    },
    [callHost],
  );

  useEffect(() => {
    for (const id of hostIds.split(',').filter(Boolean)) void load(id);
  }, [hostIds, load]);

  // Deleted, restored or deleted for good from any device: show it.
  useEffect(() => {
    const onChanged = (e: Event) => {
      const hostId = (e as CustomEvent<{ hostId: string }>).detail?.hostId;
      if (hostId && hostIds.split(',').includes(hostId)) void load(hostId);
    };
    window.addEventListener('agentc:trash-changed', onChanged);
    return () => window.removeEventListener('agentc:trash-changed', onChanged);
  }, [hostIds, load]);

  const run = async (key: string, hostId: string, work: () => Promise<unknown>, done: string, failed: string) => {
    setBusy(key);
    try {
      await work();
      pushToast({ text: done, level: 'success' });
    } catch (e) {
      pushToast({ text: `${failed}: ${(e as Error).message}`, level: 'error' });
    } finally {
      setBusy(null);
      void load(hostId);
    }
  };

  const title = (it: TrashItem) => plainInlineTitle(it.title) || 'Untitled thread';

  const restore = (hostId: string, it: TrashItem) =>
    run(`${hostId}:${it.id}`, hostId, () => callHost(hostId, 'trash.restore', { id: it.id }), `Restored "${title(it)}"`, 'Could not restore it');

  const purge = async (hostId: string, it: TrashItem) => {
    const ok = await confirmAction({
      title: 'Delete for Good',
      message: `Delete "${title(it)}" for good? This can't be undone.`,
      warnings: it.note?.trim() ? [{ text: 'Its notes go with it:', quote: notePreview(it.note) }] : undefined,
      confirmLabel: 'Delete for good',
    });
    if (!ok) return;
    await run(`${hostId}:${it.id}`, hostId, () => callHost(hostId, 'trash.purge', { id: it.id }), `Deleted "${title(it)}" for good`, 'Could not delete it');
  };

  const empty = async (hostId: string, count: number, hostName: string) => {
    const ok = await confirmAction({
      title: 'Empty Recently Deleted',
      message: `Delete ${count === 1 ? 'the thread' : `all ${count} threads`} in Recently deleted on ${hostName} for good? This can't be undone.`,
      confirmLabel: 'Delete for good',
    });
    if (!ok) return;
    await run(`${hostId}:*`, hostId, () => callHost(hostId, 'trash.purge', { all: true }), 'Recently deleted is empty', 'Could not empty it');
  };

  return (
    <div data-testid="recently-deleted" className="space-y-4">
      <p className="text-xs leading-relaxed text-[var(--text-secondary)]">
        A deleted thread stays here for {TRASH_DAYS} days, then it is deleted for good. Restoring it puts it back with its
        transcript and notes; its share links don't come back.
      </p>
      {connected.length === 0 && (
        <div className="py-10 text-center text-[var(--text-muted)]">Connect to a computer to see what was deleted on it.</div>
      )}
      {keeping.map((h) => {
        const hostId = h.creds.id;
        const t = byHost[hostId];
        const items = t?.items ?? null;
        return (
          <section key={hostId} data-testid={`trash-host-${hostId}`} className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <div className="text-[11px] font-semibold uppercase tracking-wide text-[var(--text-muted)]">{h.creds.name}</div>
              {items && items.length > 0 && (
                <button
                  type="button"
                  data-testid="trash-empty-btn"
                  disabled={busy !== null}
                  onClick={() => void empty(hostId, items.length, h.creds.name)}
                  className="rounded border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)] hover:text-[var(--danger)] hover:bg-[var(--bg-hover)] disabled:opacity-50 cursor-pointer"
                >
                  Empty
                </button>
              )}
            </div>
            {t?.error && <div className="text-[11px] text-[var(--danger)]">Could not list them: {t.error}</div>}
            {items === null && !t?.error && <div className="py-4 text-center text-[var(--text-muted)]">Loading…</div>}
            {items && items.length === 0 && (
              <div data-testid="trash-empty" className="py-6 text-center text-[var(--text-muted)]">
                Nothing deleted in the last {t?.days ?? TRASH_DAYS} days.
              </div>
            )}
            {items?.map((it) => {
              const key = `${hostId}:${it.id}`;
              return (
                <div
                  key={it.id}
                  data-testid="trash-row"
                  data-id={it.id}
                  className="flex items-start justify-between gap-3 rounded-xl border border-[var(--border)] bg-[var(--bg-base)] px-3 py-2"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="font-medium truncate text-[var(--text-primary)]">{title(it)}</div>
                    <div className="text-[10.5px] text-[var(--text-muted)] truncate">
                      {agentShortName(h.agents, it.agent)}
                      {it.cwd ? <span className="font-mono"> · {it.cwd}</span> : null}
                    </div>
                    <div className="text-[10.5px] text-[var(--text-muted)]">
                      Deleted {deletedAgo(it.deletedAt)} · gone for good {goneIn(it.expiresAt)}
                      {it.size > 0 ? ` · ${trashSize(it.size)}` : ''}
                    </div>
                    {it.note?.trim() && (
                      <div
                        data-testid="trash-note"
                        className="mt-1 line-clamp-2 whitespace-pre-wrap break-words border-l-2 border-[var(--border-strong)] pl-2 text-[11px] text-[var(--text-secondary)]"
                      >
                        {notePreview(it.note, 200, 3)}
                      </div>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <button
                      type="button"
                      data-testid="trash-restore-btn"
                      disabled={busy !== null}
                      onClick={() => void restore(hostId, it)}
                      className="inline-flex items-center gap-1 rounded border border-[var(--border)] px-2 py-0.5 text-[11px] hover:bg-[var(--bg-hover)] disabled:opacity-50 cursor-pointer"
                    >
                      <RotateCcw className="w-3 h-3" />
                      {busy === key ? 'Working…' : 'Restore'}
                    </button>
                    <button
                      type="button"
                      data-testid="trash-purge-btn"
                      title="Delete for good"
                      aria-label="Delete for good"
                      disabled={busy !== null}
                      onClick={() => void purge(hostId, it)}
                      className="rounded p-1 text-[var(--text-muted)] hover:text-[var(--danger)] disabled:opacity-50 cursor-pointer"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                </div>
              );
            })}
          </section>
        );
      })}
      {older.map((h) => (
        <div key={h.creds.id} data-testid="trash-unsupported" className="text-[11px] text-[var(--text-muted)]">
          {h.creds.name}: its agentc doesn't keep deleted threads. Update agentc there to be able to restore them.
        </div>
      ))}
    </div>
  );
};
