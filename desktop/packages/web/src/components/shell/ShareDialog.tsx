import React, { useCallback, useEffect, useState } from 'react';
import { Copy, Link2, Loader2, ShieldAlert, Trash2, X } from 'lucide-react';
import type { ShareInfo } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { writeClipboardText } from '../../utils/clipboard.js';
import { useEscapeToClose } from '../../utils/escapeStack.js';
import { plainInlineTitle } from '../../utils/sessionHelpers.js';
import {
  accessLabel,
  CAP_SHARE,
  DEFAULT_SHARE_TTL,
  lifeLabel,
  openedLabel,
  SHARE_TTLS,
  type ShareSend,
  type ShareShow,
  viewersLabel,
} from '../../utils/shareLinks.js';

/**
 * Sharing a thread: a link that shows it in a browser to someone who is not paired.
 *
 * The dialog makes a link (who it is for, whether they may write and how, what they see, how long it is good
 * for), and lists the links the thread already has, with what became of each and a way to end it. Settings →
 * Hosts & Devices lists the links of every thread the same way.
 */

/** One link, with what became of it and what can be done with it. */
export const ShareLinkRow: React.FC<{
  link: ShareInfo;
  /** Name the thread too: for the list of all links. */
  showThread?: boolean;
  onCopy: (link: ShareInfo) => void;
  onRevoke: (link: ShareInfo) => void;
  busy?: boolean;
}> = ({ link, showThread, onCopy, onRevoke, busy }) => {
  const viewers = viewersLabel(link.viewers);
  return (
    <div
      data-testid={`share-link-row-${link.id}`}
      className="flex items-start gap-3 rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-3 py-2"
    >
      <div className="min-w-0 flex-1 text-xs">
        <div className="flex flex-wrap items-center gap-x-2 text-[var(--text-primary)]">
          <span className="font-medium">{link.label || 'No name'}</span>
          {showThread && <span className="truncate text-[var(--text-muted)]">{plainInlineTitle(link.title) || 'Untitled session'}</span>}
          {viewers && <span className="rounded-full bg-[var(--accent-soft)] px-1.5 py-0.5 text-[10.5px] text-[var(--accent)]">{viewers}</span>}
        </div>
        <div className={`mt-0.5 ${link.prompt === 'direct' ? 'text-[var(--warning)]' : 'text-[var(--text-secondary)]'}`}>{accessLabel(link)}</div>
        <div className="mt-0.5 text-[var(--text-muted)]">
          {lifeLabel(link)} · {openedLabel(link)}
          {link.local ? ' · no public address: opens only on that computer or its own network' : ''}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <button
          type="button"
          data-testid={`share-copy-${link.id}`}
          title="Copy the link"
          onClick={() => onCopy(link)}
          className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
        >
          <Copy className="h-3 w-3" />
          Copy
        </button>
        <button
          type="button"
          data-testid={`share-revoke-${link.id}`}
          title="End the link: whoever has it open is disconnected"
          disabled={busy}
          onClick={() => onRevoke(link)}
          className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--danger)] hover:bg-[var(--danger)]/10 disabled:opacity-50"
        >
          <Trash2 className="h-3 w-3" />
          Revoke
        </button>
      </div>
    </div>
  );
};

/** The links of one computer (of one thread on it, when sessionId is given), kept up to date while shown. */
function useShareLinks(hostId: string | undefined, sessionId: string | undefined, tick: unknown) {
  const { callHost, pushToast } = useApp();
  const [links, setLinks] = useState<ShareInfo[] | null>(null);
  // The computer could not be asked. Not known is not the same as none: nothing here may then say that
  // nobody can see the thread.
  const [failed, setFailed] = useState(false);
  const [busyId, setBusyId] = useState('');

  // Another thread, another list: the one before is not shown in its place while the new one is fetched.
  useEffect(() => {
    setLinks(null);
    setFailed(false);
  }, [hostId, sessionId]);

  const refresh = useCallback(async () => {
    if (!hostId) return;
    try {
      const got = await callHost<ShareInfo[]>(hostId, 'share.list', sessionId ? { sessionId } : {});
      setLinks(Array.isArray(got) ? got : []);
      setFailed(false);
    } catch {
      setFailed(true);
    }
  }, [callHost, hostId, sessionId]);

  // Now, whenever the thread's own counts change (a link opened or closed somewhere), and now and then.
  useEffect(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), 10_000);
    return () => clearInterval(timer);
  }, [refresh, tick]);

  const copy = useCallback(
    async (link: ShareInfo) => {
      const ok = await writeClipboardText(link.url);
      pushToast({ text: ok ? 'Link copied' : 'Could not copy the link', level: ok ? 'info' : 'error' });
    },
    [pushToast],
  );

  const revoke = useCallback(
    async (link: ShareInfo) => {
      if (!hostId) return;
      setBusyId(link.id);
      try {
        await callHost(hostId, 'share.revoke', { id: link.id });
        setLinks((prev) => (prev ?? []).filter((l) => l.id !== link.id));
        pushToast({ text: 'Link revoked. Whoever had it open has been disconnected.', level: 'info' });
      } catch (err) {
        pushToast({ text: `Could not revoke the link: ${(err as Error).message}`, level: 'error' });
      } finally {
        setBusyId('');
      }
    },
    [callHost, hostId, pushToast],
  );

  return { links, failed, busyId, refresh, copy, revoke, setLinks };
}

export const ShareDialog: React.FC = () => {
  const { shareFor, setShareFor, hostList, allSessions, callHost, pushToast } = useApp();
  const session = shareFor ? allSessions.find((s) => s.hostId === shareFor.hostId && s.id === shareFor.sessionId) : undefined;
  const host = shareFor ? hostList.find((h) => h.creds.id === shareFor.hostId) : undefined;
  const close = useCallback(() => setShareFor(null), [setShareFor]);
  useEscapeToClose(Boolean(shareFor), close);

  const [label, setLabel] = useState('');
  const [write, setWrite] = useState(false);
  const [send, setSend] = useState<Exclude<ShareSend, ''>>('ask');
  const [show, setShow] = useState<ShareShow>('messages');
  const [ttl, setTtl] = useState(DEFAULT_SHARE_TTL);
  const [creating, setCreating] = useState(false);
  const [made, setMade] = useState<ShareInfo | null>(null);
  const [error, setError] = useState('');

  // A dialog opened for another thread starts from the defaults: a link to read what was said, for a week.
  const openKey = shareFor ? `${shareFor.hostId}:${shareFor.sessionId}` : '';
  useEffect(() => {
    setLabel('');
    setWrite(false);
    setSend('ask');
    setShow('messages');
    setTtl(DEFAULT_SHARE_TTL);
    setMade(null);
    setError('');
  }, [openKey]);

  const { links, failed, busyId, copy, revoke, setLinks } = useShareLinks(
    shareFor?.hostId,
    shareFor?.sessionId,
    `${session?.shares ?? 0}:${session?.viewers ?? 0}`,
  );

  if (!shareFor) return null;
  const hostName = host?.creds.name || 'this computer';

  const create = async () => {
    setCreating(true);
    setError('');
    try {
      const link = await callHost<ShareInfo>(shareFor.hostId, 'share.create', {
        sessionId: shareFor.sessionId,
        label: label.trim(),
        prompt: write ? send : '',
        show,
        ttlSec: ttl,
      });
      setMade(link);
      setLinks((prev) => [...(prev ?? []).filter((l) => l.id !== link.id), link]);
      const ok = await writeClipboardText(link.url);
      pushToast({ text: ok ? 'Link made and copied' : 'Link made', level: 'success' });
      setLabel('');
    } catch (err) {
      setError((err as Error).message || 'Could not make the link.');
    } finally {
      setCreating(false);
    }
  };

  const radio = (active: boolean) =>
    `flex cursor-pointer items-start gap-2 rounded-lg border px-2.5 py-2 text-left text-xs transition ${
      active
        ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--text-primary)]'
        : 'border-[var(--border)] bg-[var(--bg-base)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
    }`;
  const dot = (active: boolean) => (
    <span className={`mt-0.5 h-3 w-3 shrink-0 rounded-full border ${active ? 'border-[var(--accent)] bg-[var(--accent)]' : 'border-[var(--border-strong)]'}`} />
  );

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-xs" onClick={close}>
      <div
        data-testid="share-dialog"
        className="flex max-h-[88vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-[var(--border-strong)] bg-[var(--bg-surface)] shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-[var(--border)] px-4 py-3">
          <Link2 className="h-4 w-4 text-[var(--accent)]" />
          <div className="min-w-0 flex-1">
            <div className="truncate text-sm font-semibold text-[var(--text-primary)]">
              Share “{plainInlineTitle(session?.title) || 'Untitled session'}”
            </div>
            <div className="text-[11px] text-[var(--text-muted)]">
              A link opens this thread in a browser, for someone who has not paired with {hostName}.
            </div>
          </div>
          <button type="button" aria-label="Close" onClick={close} className="cursor-pointer rounded p-1 text-[var(--text-muted)] hover:text-[var(--text-primary)]">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-4 overflow-y-auto px-4 py-3">
          <div className="space-y-3">
            <label className="block text-xs">
              <span className="mb-1 block font-medium text-[var(--text-primary)]">Who is it for?</span>
              <input
                type="text"
                data-testid="share-label-input"
                value={label}
                maxLength={60}
                onChange={(e) => setLabel(e.target.value)}
                placeholder="A name. It stands on what they send, and in this list."
                className="w-full rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
              />
            </label>

            <div className="text-xs">
              <div className="mb-1 font-medium text-[var(--text-primary)]">They can</div>
              <div className="grid grid-cols-2 gap-2">
                <button type="button" data-testid="share-access-read" className={radio(!write)} onClick={() => setWrite(false)}>
                  {dot(!write)}
                  <span>
                    <span className="font-medium">Read</span>
                    <span className="block text-[11px] text-[var(--text-muted)]">The thread, as it goes on.</span>
                  </span>
                </button>
                <button type="button" data-testid="share-access-write" className={radio(write)} onClick={() => setWrite(true)}>
                  {dot(write)}
                  <span>
                    <span className="font-medium">Read and write</span>
                    <span className="block text-[11px] text-[var(--text-muted)]">They can send messages to it.</span>
                  </span>
                </button>
              </div>
              {write && (
                <div className="mt-2 space-y-2 border-l-2 border-[var(--border)] pl-3">
                  <button type="button" data-testid="share-send-ask" className={`w-full ${radio(send === 'ask')}`} onClick={() => setSend('ask')}>
                    {dot(send === 'ask')}
                    <span>
                      <span className="font-medium">I look at each message first</span>
                      <span className="block text-[11px] text-[var(--text-muted)]">
                        What they write waits here until you send it on to the assistant, or discard it.
                      </span>
                    </span>
                  </button>
                  <button type="button" data-testid="share-send-direct" className={`w-full ${radio(send === 'direct')}`} onClick={() => setSend('direct')}>
                    {dot(send === 'direct')}
                    <span>
                      <span className="font-medium">Their messages go straight to the assistant</span>
                      <span className="block text-[11px] text-[var(--text-muted)]">They can also stop it and answer its questions.</span>
                    </span>
                  </button>
                  {send === 'direct' && (
                    <div data-testid="share-direct-warning" className="flex items-start gap-2 rounded-lg border border-[var(--warning)]/50 bg-[var(--warning)]/10 px-2.5 py-2 text-[11.5px] text-[var(--warning)]">
                      <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        The assistant can run commands and read files on {hostName}
                        {session?.skipPermissions ? ', and this thread lets it do so without asking' : ''}. Whoever has this link can tell it
                        to. Give it only to someone you would trust with that computer.
                      </span>
                    </div>
                  )}
                </div>
              )}
            </div>

            <div className="text-xs">
              <div className="mb-1 font-medium text-[var(--text-primary)]">They see</div>
              <div className="grid grid-cols-2 gap-2">
                <button type="button" data-testid="share-show-messages" className={radio(show === 'messages')} onClick={() => setShow('messages')}>
                  {dot(show === 'messages')}
                  <span>
                    <span className="font-medium">What was said</span>
                    <span className="block text-[11px] text-[var(--text-muted)]">Your messages and the assistant's answers. The rest is only counted.</span>
                  </span>
                </button>
                <button type="button" data-testid="share-show-all" className={radio(show === 'all')} onClick={() => setShow('all')}>
                  {dot(show === 'all')}
                  <span>
                    <span className="font-medium">The whole thread</span>
                    <span className="block text-[11px] text-[var(--text-muted)]">Also thinking, commands, their output and file contents.</span>
                  </span>
                </button>
              </div>
            </div>

            <div className="flex items-end gap-3">
              <label className="block flex-1 text-xs">
                <span className="mb-1 block font-medium text-[var(--text-primary)]">Good for</span>
                <select
                  data-testid="share-ttl-select"
                  value={ttl}
                  onChange={(e) => setTtl(Number(e.target.value))}
                  className="w-full rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2 py-1.5 text-xs text-[var(--text-primary)] outline-none"
                >
                  {SHARE_TTLS.map((t) => (
                    <option key={t.secs} value={t.secs}>
                      {t.label}
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                data-testid="share-create-btn"
                disabled={creating}
                onClick={() => void create()}
                className="inline-flex h-[30px] cursor-pointer items-center gap-1.5 rounded-lg bg-[var(--accent)] px-3 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-60"
              >
                {creating ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Link2 className="h-3.5 w-3.5" />}
                Make link
              </button>
            </div>
            {error && (
              <div data-testid="share-error" className="text-xs text-[var(--danger)]">
                {error}
              </div>
            )}
            {made && (
              <div data-testid="share-new-link" className="rounded-lg border border-[var(--success)]/50 bg-[var(--success)]/10 px-3 py-2 text-xs">
                <div className="mb-1 text-[var(--success)]">The link is on the clipboard. Anyone who has it can open the thread.</div>
                <div className="flex items-center gap-2">
                  <code data-testid="share-new-link-url" className="min-w-0 flex-1 truncate rounded bg-[var(--bg-base)] px-2 py-1 font-mono text-[11px] text-[var(--text-primary)]">
                    {made.url}
                  </code>
                  <button
                    type="button"
                    onClick={() => void copy(made)}
                    className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                  >
                    <Copy className="h-3 w-3" />
                    Copy
                  </button>
                </div>
                {made.local && (
                  <div className="mt-1 text-[var(--warning)]">
                    {hostName} has no public address right now: this link opens only on {hostName} itself or on its own network, not from anywhere else.
                  </div>
                )}
              </div>
            )}
          </div>

          <div>
            <div className="mb-1.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              Links to this thread{links ? ` (${links.length})` : ''}
            </div>
            <div data-testid="share-links-list" className="space-y-1.5">
              {links === null ? (
                <div data-testid="share-links-unknown" className="text-xs text-[var(--text-muted)]">
                  {failed ? `Could not ask ${hostName} for this thread's links. Trying again…` : 'Loading…'}
                </div>
              ) : links.length === 0 ? (
                <div className="text-xs text-[var(--text-muted)]">None yet. Nobody but your paired devices can see this thread.</div>
              ) : (
                links.map((l) => <ShareLinkRow key={l.id} link={l} onCopy={(x) => void copy(x)} onRevoke={(x) => void revoke(x)} busy={busyId === l.id} />)
              )}
              {links !== null && failed && (
                <div data-testid="share-links-stale" className="text-[11px] text-[var(--text-muted)]">
                  {hostName} cannot be asked right now: this list may be out of date.
                </div>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};

/** Every share link of every connected computer: Settings → Hosts & Devices. */
export const SharedLinksSection: React.FC = () => {
  const { hostList } = useApp();
  const hosts = hostList.filter((h) => h.state === 'connected' && (h.info?.capabilities ?? []).includes(CAP_SHARE));
  if (hosts.length === 0) return null;
  return (
    <div data-testid="shared-links-section" className="space-y-3 border-t border-[var(--border)] pt-4">
      <div>
        <div className="font-medium">Shared links</div>
        <div className="text-xs text-[var(--text-muted)]">
          Threads that someone who is not paired can open in a browser. Make one from a thread's menu (Share…).
        </div>
      </div>
      {hosts.map((h) => (
        <HostLinks key={h.creds.id} hostId={h.creds.id} hostName={h.creds.name} several={hosts.length > 1} tick={h.sessions.reduce((n, s) => n + (s.shares ?? 0) + (s.viewers ?? 0), 0)} />
      ))}
    </div>
  );
};

const HostLinks: React.FC<{ hostId: string; hostName: string; several: boolean; tick: number }> = ({ hostId, hostName, several, tick }) => {
  const { links, failed, busyId, copy, revoke } = useShareLinks(hostId, undefined, tick);
  return (
    <div data-testid={`shared-links-${hostId}`} className="space-y-1.5">
      {several && <div className="text-[11px] font-medium text-[var(--text-secondary)]">{hostName}</div>}
      {links === null ? (
        <div className="text-xs text-[var(--text-muted)]">{failed ? `Could not ask ${hostName} for its links. Trying again…` : 'Loading…'}</div>
      ) : links.length === 0 ? (
        <div className="text-xs text-[var(--text-muted)]">No thread on {hostName} is shared.</div>
      ) : (
        links.map((l) => <ShareLinkRow key={l.id} link={l} showThread onCopy={(x) => void copy(x)} onRevoke={(x) => void revoke(x)} busy={busyId === l.id} />)
      )}
    </div>
  );
};
