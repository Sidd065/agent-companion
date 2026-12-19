import React, { useEffect, useRef, useState } from 'react';
import { ChevronDown, ChevronUp, Loader2, Search, X } from 'lucide-react';
import { useApp } from '../../state/appStore.js';
import { ActivityStrip } from './ActivityStrip.js';
import { ClaudeLimitBanner } from './ClaudeLimitBanner.js';
import { Composer } from './Composer.js';
import { ProposalCards } from './ProposalCards.js';
import { ThreadInfoCard } from './ThreadInfoCard.js';
import { Timeline } from './Timeline.js';

interface Props {
  findSignal?: number;
  openModelPickerSignal?: number;
}

export const ThreadView: React.FC<Props> = ({ findSignal = 0, openModelPickerSignal = 0 }) => {
  const {
    activeHost,
    activeSession,
    activeDetail,
    activeTranscript,
    activeTranscriptLoaded,
    activeTranscriptError,
    subscribeSession,
    infoCardOpen,
    reconnectHost,
    openDraft,
  } = useApp();
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [matchCount, setMatchCount] = useState(0);
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);
  const findInputRef = useRef<HTMLInputElement | null>(null);

  // "Find in this thread…" from the thread's right-click menu.
  useEffect(() => {
    const onFind = () => {
      setFindOpen(true);
      setTimeout(() => findInputRef.current?.focus(), 20);
    };
    window.addEventListener('agentc:find-in-thread', onFind);
    return () => window.removeEventListener('agentc:find-in-thread', onFind);
  }, []);

  useEffect(() => {
    if (findSignal > 0) {
      setFindOpen(true);
      setTimeout(() => findInputRef.current?.focus(), 20);
    }
  }, [findSignal]);

  useEffect(() => {
    setActiveMatchIdx(0);
  }, [findQuery, activeSession?.id]);

  if (!activeHost) {
    return (
      <div className="flex-1 flex items-center justify-center text-sm text-[var(--text-muted)]">
        Select a thread or start a new one.
      </div>
    );
  }

  if (!activeSession) {
    // A thread is selected but its host has not delivered it yet: the app was just
    // started and is reopening the last thread, or the connection is being re-established.
    const connected = activeHost.state === 'connected';
    const failing = activeHost.state === 'error' || activeHost.state === 'reconnecting';
    return (
      <div
        data-testid="thread-loading"
        className="flex-1 flex flex-col items-center justify-center gap-3 p-8 text-center text-sm text-[var(--text-secondary)]"
      >
        <Loader2 className="w-5 h-5 animate-spin text-[var(--accent)]" />
        <div className="font-medium text-[var(--text-primary)]">
          {connected ? 'Opening thread…' : `Connecting to ${activeHost.creds.name}…`}
        </div>
        {!connected && (
          <p className="max-w-sm text-xs text-[var(--text-muted)]">
            The thread you had open will appear as soon as the connection is up.
            {failing && activeHost.error ? ` Last attempt: ${activeHost.error}` : ''}
          </p>
        )}
        <div className="flex items-center gap-2">
          {!connected && (
            <button
              type="button"
              onClick={() => reconnectHost(activeHost.creds.id)}
              className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
            >
              Retry now
            </button>
          )}
          <button
            type="button"
            onClick={() => openDraft()}
            className="rounded-lg border border-[var(--border)] px-3 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          >
            New thread instead
          </button>
        </div>
      </div>
    );
  }

  // Each thread gets its own timeline instance, so scroll position and
  // expanded sections belong to the thread and are not inherited by the next one.
  // The info card and the limit banner are per thread too: nothing of the previous thread shows in them.
  // (Siblings, so each has a key of its own: with one key shared, React kept the old ones beside the new.)
  const timelineKey = `${activeHost.creds.id}:${activeSession.id}`;

  // Until the host has sent the messages, an empty timeline says what it is waiting for, not "No messages yet".
  const hostId = activeHost.creds.id;
  const sessionId = activeSession.id;
  const connected = activeHost.state === 'connected';
  const notLoaded = activeTranscriptLoaded
    ? undefined
    : {
        error: connected ? activeTranscriptError : '',
        waitingFor: connected ? '' : activeHost.creds.name,
        onRetry: () => void subscribeSession(hostId, sessionId),
      };

  return (
    <div data-testid="thread-view" className="flex-1 flex flex-col min-h-0 min-w-0">
      {infoCardOpen && (
        <ThreadInfoCard key={`info:${timelineKey}`} hostId={hostId} session={activeSession} detail={activeDetail} />
      )}

      {/* In-Thread Find Bar (Ctrl+F) */}
      {findOpen && (
        <div className="flex items-center justify-end gap-2 border-b border-[var(--border)] bg-[var(--bg-surface)] px-4 py-1.5 text-xs">
          <Search className="w-3.5 h-3.5 text-[var(--text-muted)]" />
          <input
            ref={findInputRef}
            type="text"
            value={findQuery}
            onChange={(e) => setFindQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                setFindOpen(false);
                setFindQuery('');
              } else if (e.key === 'Enter' && matchCount > 0) {
                setActiveMatchIdx((i) => (e.shiftKey ? (i - 1 + matchCount) % matchCount : (i + 1) % matchCount));
              }
            }}
            placeholder="Find in thread..."
            className="w-60 rounded-md border border-[var(--border)] bg-[var(--bg-base)] px-2 py-1 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <span className="font-mono text-[11px] text-[var(--text-muted)] min-w-[46px] text-center">
            {matchCount > 0 ? `${(activeMatchIdx % matchCount) + 1}/${matchCount}` : '0/0'}
          </span>
          <button
            type="button"
            disabled={matchCount === 0}
            onClick={() => setActiveMatchIdx((i) => (i - 1 + matchCount) % matchCount)}
            className="rounded p-1 hover:bg-[var(--bg-hover)] disabled:opacity-30 cursor-pointer"
          >
            <ChevronUp className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            disabled={matchCount === 0}
            onClick={() => setActiveMatchIdx((i) => (i + 1) % matchCount)}
            className="rounded p-1 hover:bg-[var(--bg-hover)] disabled:opacity-30 cursor-pointer"
          >
            <ChevronDown className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={() => {
              setFindOpen(false);
              setFindQuery('');
            }}
            className="rounded p-1 text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      <ClaudeLimitBanner key={`limit:${timelineKey}`} hostId={hostId} session={activeSession} />

      <Timeline
        key={timelineKey}
        hostId={hostId}
        session={activeSession}
        detail={activeDetail}
        items={activeTranscript.items}
        findQuery={findOpen ? findQuery : ''}
        activeMatchIdx={activeMatchIdx}
        onMatchCountChange={setMatchCount}
        notLoaded={notLoaded}
      />

      <ActivityStrip hostId={activeHost.creds.id} session={activeSession} />

      <ProposalCards hostId={activeHost.creds.id} sessionId={activeSession.id} proposals={activeDetail?.proposals ?? []} />

      <Composer
        mode="thread"
        hostId={activeHost.creds.id}
        cwd={activeSession.worktreePath || activeSession.cwd}
        session={activeSession}
        detail={activeDetail}
        transcriptItems={activeTranscript.items}
        openModelPickerSignal={openModelPickerSignal}
      />
    </div>
  );
};
