import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Eye, Loader2, Lock, Send, Square, Unplug } from 'lucide-react';
import type { GuestSession, Proposal, SessionSummary, TranscriptItem, TranscriptOp } from '@agentc/protocol';
import {
  applyOps,
  applySnapshot,
  base64ToBytes,
  emptyTranscript,
  parseShareLink,
  SHARE_INVALID,
  ShareClient,
  type TranscriptState,
} from '@agentc/client-core';
import { Timeline } from '../components/chat/Timeline.js';
import { AppContext, DEFAULT_SETTINGS } from '../state/appStore.js';
import { applyTheme } from '../state/themes.js';
import { PendingRequests } from './PendingRequests.js';

/**
 * The page a share link opens: one session, shown to someone who is not paired with the computer it runs on.
 *
 * The thread is drawn by the app's own Timeline, in its guest mode, so that messages, code and pictures look
 * as they do for the owner. Everything else here is the little a guest has: the connection (ShareClient), what
 * the link allows, and for a link that allows it a box to write in.
 *
 * What a guest may see and do is decided by the daemon, not here: it sends this page only what the link shows,
 * and answers only the few methods a link has. Hiding a button here is for the reader's sake.
 */

type Phase =
  | 'opening' // first connection under way
  | 'live'
  | 'retrying' // the connection dropped; trying again
  | 'ended' // the link was revoked or ran out while the page was open
  | 'invalid' // the link is not good: revoked, run out, or not copied whole
  | 'gone'; // the session it led to was deleted

interface LinkInfo {
  label?: string;
  /** '' to read, 'ask' to send through the owner, 'direct' to send to the agent. */
  prompt?: string;
  show?: string;
  expiresAt?: number;
}

/** A message this guest wrote that waits for the owner, or that the owner did not send on. */
interface Waiting {
  id: string;
  text: string;
  state: 'waiting' | 'discarded';
}

type GuestStore = NonNullable<React.ContextType<typeof AppContext>>;

const noop = () => {};

function prefersLight(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia('(prefers-color-scheme: light)').matches;
}

function untilLabel(ms: number): string {
  return new Date(ms).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}

export const SharePage: React.FC = () => {
  const [phase, setPhase] = useState<Phase>('opening');
  const [endReason, setEndReason] = useState('');
  const [info, setInfo] = useState<LinkInfo>({});
  const [session, setSession] = useState<GuestSession | null>(null);
  const [transcript, setTranscript] = useState<TranscriptState>(emptyTranscript);
  const [waiting, setWaiting] = useState<Waiting[]>([]);
  const [toast, setToast] = useState('');
  const clientRef = useRef<ShareClient | null>(null);
  const seqRef = useRef(0);
  seqRef.current = transcript.seq;

  const themeId = useMemo(() => (prefersLight() ? 'daylight' : DEFAULT_SETTINGS.themeId), []);
  useEffect(() => {
    applyTheme(themeId, DEFAULT_SETTINGS.diffPalette);
  }, [themeId]);

  useEffect(() => {
    if (session?.title) document.title = `${session.title} · shared session`;
  }, [session?.title]);

  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(''), 2200);
    return () => clearTimeout(t);
  }, [toast]);

  // The connection: opened once, opened again whenever it drops, until the link itself is over.
  useEffect(() => {
    const link = parseShareLink(window.location.href);
    const hostKey = document.querySelector('meta[name="agentc-host-key"]')?.getAttribute('content') ?? '';
    if (!link || !hostKey || hostKey.startsWith('__')) {
      setPhase('invalid');
      return;
    }
    let stopped = false; // the page is going away
    let over = false; // the link ended, or was never good: no more tries
    let wasLive = false;
    let attempt = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const onEvent = (event: string, data: unknown) => {
      const d = (data ?? {}) as Record<string, unknown>;
      switch (event) {
        case 'session.snapshot':
          setTranscript(applySnapshot((d.items as TranscriptItem[]) ?? [], Number(d.seq) || 0));
          if (d.session) setSession(d.session as GuestSession);
          break;
        case 'session.delta':
          setTranscript((prev) => applyOps(prev, (d.ops as TranscriptOp[]) ?? [], Number(d.seq) || undefined));
          if (d.session) setSession(d.session as GuestSession);
          break;
        case 'session.ops':
          setTranscript((prev) => applyOps(prev, (d.ops as TranscriptOp[]) ?? []));
          break;
        case 'session.changed':
          setSession(d as unknown as GuestSession);
          break;
        case 'session.removed':
          over = true;
          setPhase('gone');
          break;
        case 'share.ended':
          over = true;
          setEndReason(String(d.reason ?? ''));
          setPhase('ended');
          break;
        case 'share.proposal':
          // The owner sent a waiting message on (it is in the thread now) or did not.
          setWaiting((prev) =>
            d.state === 'sent'
              ? prev.filter((w) => w.id !== d.id)
              : prev.map((w) => (w.id === d.id ? { ...w, state: 'discarded' } : w)),
          );
          break;
      }
    };

    const again = () => {
      if (stopped || over) return;
      attempt++;
      setPhase(wasLive ? 'retrying' : attempt > 1 ? 'retrying' : 'opening');
      timer = setTimeout(open, Math.min(15_000, 500 * 2 ** Math.min(attempt, 5)));
    };

    const open = async () => {
      if (stopped || over) return;
      const client = new ShareClient({
        link,
        daemonKey: base64ToBytes(hostKey),
        onEvent,
        onClose: (reason) => {
          if (clientRef.current === client) clientRef.current = null;
          if (stopped || over) return;
          if (reason === SHARE_INVALID) {
            // The daemon does not know the link (any more).
            over = true;
            setPhase(wasLive ? 'ended' : 'invalid');
            return;
          }
          again();
        },
      });
      try {
        await client.connect();
      } catch {
        return; // onClose has seen to it
      }
      try {
        const opened = await client.call<{ link: LinkInfo; session: GuestSession; proposals?: Proposal[] }>('share.open');
        if (stopped) return;
        clientRef.current = client;
        setInfo(opened.link ?? {});
        setSession(opened.session);
        setWaiting((prev) => [
          ...(opened.proposals ?? []).map((p): Waiting => ({ id: p.id, text: p.text, state: 'waiting' })),
          ...prev.filter((w) => w.state === 'discarded'),
        ]);
        await client.call('share.subscribe', { since: seqRef.current });
        wasLive = true;
        attempt = 0;
        setPhase('live');
      } catch (err) {
        const msg = (err as Error).message || '';
        if (/gone/.test(msg)) {
          over = true;
          setPhase('gone');
        } else if (/ended/.test(msg)) {
          over = true;
          setPhase(wasLive ? 'ended' : 'invalid');
        }
        client.close();
      }
    };

    void open();
    return () => {
      stopped = true;
      if (timer) clearTimeout(timer);
      clientRef.current?.close();
      clientRef.current = null;
    };
  }, []);

  const call = useCallback(<T,>(method: string, params?: unknown): Promise<T> => {
    const client = clientRef.current;
    if (!client) return Promise.reject(new Error('Not connected right now.'));
    return client.call<T>(method, params);
  }, []);

  // What the thread's components may ask of the app around them: here, next to nothing.
  const store = useMemo(
    () =>
      ({
        settings: { ...DEFAULT_SETTINGS, themeId, toolVerbosity: 'showAll' },
        activeHostId: 'share',
        activeSessionId: session?.id ?? '',
        callHost: (_hostId: string, method: string, params?: Record<string, unknown>) => {
          switch (method) {
            case 'session.item':
              return call('share.item', { itemId: params?.itemId });
            case 'attachment.read':
              return call('share.attachment', params);
            default:
              return Promise.reject(new Error('Not available on a shared page.'));
          }
        },
        openRightTab: noop,
        addComposerChip: noop,
        setComposerPrefill: noop,
        selectSession: noop,
        setTerminalDrawerOpen: noop,
        exportSession: async () => {},
        pushToast: (t: { text: string }) => setToast(t.text),
      }) as unknown as GuestStore,
    [call, session?.id, themeId],
  );

  const canSend = info.prompt === 'ask' || info.prompt === 'direct';
  const live = phase === 'live';
  const running = session?.state === 'running' || session?.state === 'waiting';

  if (phase === 'invalid' || phase === 'gone' || (phase === 'opening' && !session)) {
    return (
      <div className="flex h-[100dvh] items-center justify-center p-6">
        <div data-testid="share-message" className="max-w-sm text-center">
          {phase === 'opening' ? (
            <>
              <Loader2 className="mx-auto mb-3 h-6 w-6 animate-spin text-[var(--accent)]" />
              <div className="text-sm text-[var(--text-secondary)]">Opening the shared session…</div>
            </>
          ) : (
            <>
              <Unplug className="mx-auto mb-3 h-7 w-7 text-[var(--text-muted)]" />
              <div className="mb-1.5 text-base font-semibold text-[var(--text-primary)]">
                {phase === 'gone' ? 'This session is no longer there' : 'This link does not work'}
              </div>
              <p className="text-sm leading-relaxed text-[var(--text-secondary)]">
                {phase === 'gone'
                  ? 'The session this link led to was deleted.'
                  : 'It was revoked, it has run out, or it was not copied whole. Ask the person who sent it for a new one.'}
              </p>
            </>
          )}
        </div>
      </div>
    );
  }

  return (
    <AppContext.Provider value={store}>
      <div data-testid="share-page" data-phase={phase} className="flex h-[100dvh] flex-col bg-[var(--bg-base)]">
        <header className="flex items-center gap-3 border-b border-[var(--border)] bg-[var(--bg-sidebar)] px-4 py-2.5">
          <div className="min-w-0 flex-1">
            <div data-testid="share-title" className="truncate text-sm font-semibold text-[var(--text-primary)]">
              {session?.title || 'Shared session'}
            </div>
            <div data-testid="share-status" className="flex items-center gap-1.5 text-[11px] text-[var(--text-muted)]">
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  phase === 'ended'
                    ? 'bg-[var(--text-muted)]'
                    : !live
                      ? 'bg-[var(--warning)]'
                      : running
                        ? 'bg-[var(--accent)]'
                        : 'bg-[var(--success)]'
                }`}
              />
              {phase === 'ended'
                ? 'This link has ended'
                : !live
                  ? 'Connection lost. Trying again…'
                  : running
                    ? 'The assistant is working'
                    : 'Live'}
              {info.expiresAt ? <span className="hidden sm:inline"> · link good until {untilLabel(info.expiresAt)}</span> : null}
            </div>
          </div>
          <span
            data-testid="share-access"
            className="inline-flex shrink-0 items-center gap-1 rounded-full border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1 text-[11px] text-[var(--text-secondary)]"
          >
            {canSend ? <Send className="h-3 w-3" /> : <Eye className="h-3 w-3" />}
            {canSend ? 'You can send messages' : 'Read only'}
          </span>
        </header>

        {phase === 'ended' && (
          <div data-testid="share-ended" className="border-b border-[var(--border)] bg-[var(--bg-surface)] px-4 py-2 text-xs text-[var(--text-secondary)]">
            {endReason === 'expired' ? 'This link has run out.' : 'This link was revoked.'} What you see is the session as it
            was then; it does not update any more.
          </div>
        )}

        <div className="flex min-h-0 flex-1 flex-col">
          {session && (
            <Timeline
              guest
              hostId="share"
              session={session as unknown as SessionSummary}
              detail={null}
              items={transcript.items}
              findQuery=""
              activeMatchIdx={0}
            />
          )}
        </div>

        <footer className="border-t border-[var(--border)] bg-[var(--bg-sidebar)] px-3 pb-[max(0.6rem,env(safe-area-inset-bottom))] pt-2.5 sm:px-4">
          <div className="mx-auto space-y-2" style={{ maxWidth: DEFAULT_SETTINGS.chatMaxWidth }}>
            <PendingRequests items={transcript.items} mayAnswer={info.prompt === 'direct' && live} call={call} />
            {waiting.map((w) => (
              <div
                key={w.id}
                data-testid="share-waiting"
                data-state={w.state}
                className="flex items-start gap-2 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-2 text-xs"
              >
                <div className="min-w-0 flex-1">
                  <div className={w.state === 'discarded' ? 'text-[var(--warning)]' : 'text-[var(--text-muted)]'}>
                    {w.state === 'discarded' ? 'Not sent on by the owner' : 'Waiting for the owner to send it on'}
                  </div>
                  <div className="mt-0.5 whitespace-pre-wrap break-words text-[var(--text-primary)]">{w.text}</div>
                </div>
                {w.state === 'discarded' && (
                  <button
                    type="button"
                    onClick={() => setWaiting((prev) => prev.filter((x) => x.id !== w.id))}
                    className="shrink-0 cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
                  >
                    Dismiss
                  </button>
                )}
              </div>
            ))}
            {canSend ? (
              <GuestComposer
                info={info}
                live={live}
                running={Boolean(running)}
                onSend={async (text) => {
                  const res = await call<{ state: string; proposal?: Proposal }>('share.prompt', { text });
                  if (res.state === 'waiting' && res.proposal) {
                    const p = res.proposal;
                    setWaiting((prev) => [...prev.filter((w) => w.id !== p.id), { id: p.id, text: p.text, state: 'waiting' }]);
                  }
                }}
                onStop={() => call('share.cancel')}
              />
            ) : (
              <div data-testid="share-readonly" className="flex items-center justify-center gap-1.5 py-1 text-[11.5px] text-[var(--text-muted)]">
                <Lock className="h-3 w-3" />
                You are reading a shared session. It updates as it goes on.
              </div>
            )}
          </div>
        </footer>

        {toast && (
          <div className="pointer-events-none fixed inset-x-0 bottom-24 z-50 flex justify-center">
            <div className="rounded-full border border-[var(--border-strong)] bg-[var(--bg-elevated)] px-3 py-1.5 text-xs text-[var(--text-primary)] shadow-lg">
              {toast}
            </div>
          </div>
        )}
      </div>
    </AppContext.Provider>
  );
};

/** The box a guest writes in. */
const GuestComposer: React.FC<{
  info: LinkInfo;
  live: boolean;
  running: boolean;
  onSend: (text: string) => Promise<void>;
  onStop: () => Promise<unknown>;
}> = ({ info, live, running, onSend, onStop }) => {
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const boxRef = useRef<HTMLTextAreaElement | null>(null);
  const direct = info.prompt === 'direct';

  // As tall as what is written, up to a few lines.
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 168)}px`;
  }, [text]);

  const send = async () => {
    const t = text.trim();
    if (!t || busy || !live) return;
    setBusy(true);
    setError('');
    try {
      await onSend(t);
      setText('');
    } catch (err) {
      setError((err as Error).message || 'Could not send.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div>
      <div className="flex items-end gap-2">
        <textarea
          ref={boxRef}
          data-testid="share-composer"
          rows={1}
          value={text}
          disabled={!live}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            // Enter sends where there is a keyboard; on a phone it starts a new line and the button sends.
            const touch = typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches;
            if (e.key === 'Enter' && !e.shiftKey && !touch && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void send();
            }
          }}
          placeholder={live ? (direct ? 'Message the assistant…' : 'Write a message for the owner to send on…') : 'Not connected'}
          className="min-h-[40px] flex-1 resize-none rounded-xl border border-[var(--border-strong)] bg-[var(--bg-surface)] px-3 py-2 text-[16px] leading-snug text-[var(--text-primary)] outline-none placeholder:text-[var(--text-muted)] focus:border-[var(--accent)] disabled:opacity-60 sm:text-[13.5px]"
        />
        {direct && running && (
          <button
            type="button"
            data-testid="share-stop"
            title="Stop the assistant"
            onClick={() => void onStop().catch((err) => setError((err as Error).message))}
            className="inline-flex h-10 shrink-0 cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--danger)]/50 px-3 text-xs font-medium text-[var(--danger)] hover:bg-[var(--danger)]/10"
          >
            <Square className="h-3.5 w-3.5" />
            Stop
          </button>
        )}
        <button
          type="button"
          data-testid="share-send"
          disabled={!live || busy || !text.trim()}
          onClick={() => void send()}
          className="inline-flex h-10 shrink-0 cursor-pointer items-center gap-1.5 rounded-xl bg-[var(--accent)] px-3.5 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:cursor-default disabled:opacity-50"
        >
          {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
          Send
        </button>
      </div>
      <div data-testid="share-composer-note" className={`mt-1.5 px-1 text-[11px] ${error ? 'text-[var(--danger)]' : 'text-[var(--text-muted)]'}`}>
        {error ||
          (direct
            ? `Your messages go to the assistant${info.label ? `, as ${info.label}` : ''}.`
            : `The owner of this session reads each message${info.label ? ` from ${info.label}` : ''} before it is sent to the assistant.`)}
      </div>
    </div>
  );
};
