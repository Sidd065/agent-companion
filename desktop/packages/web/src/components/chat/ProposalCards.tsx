import React, { useState } from 'react';
import { Send, UserRound, X } from 'lucide-react';
import type { Proposal } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';

/**
 * Messages that the holder of a share link wrote and that wait for the thread's owner: each is sent on to the
 * assistant as it stands, under the name on the link, or discarded. Until then the assistant has not seen it.
 */
export const ProposalCards: React.FC<{ hostId: string; sessionId: string; proposals: Proposal[] }> = ({ hostId, sessionId, proposals }) => {
  const { callHost, pushToast } = useApp();
  const [busy, setBusy] = useState('');
  if (proposals.length === 0) return null;

  const decide = async (p: Proposal, send: boolean) => {
    setBusy(p.id);
    try {
      await callHost(hostId, 'share.proposal', { sessionId, id: p.id, send });
      if (!send) pushToast({ text: `Discarded the message from ${p.from || 'the guest'}`, level: 'info' });
    } catch (err) {
      pushToast({ text: `${send ? 'Could not send it on' : 'Could not discard it'}: ${(err as Error).message}`, level: 'error' });
    } finally {
      setBusy('');
    }
  };

  return (
    <div data-testid="proposal-cards" className="space-y-2 border-t border-[var(--border)] bg-[var(--bg-base)] px-4 py-2">
      {proposals.map((p) => (
        <div
          key={p.id}
          data-testid={`proposal-card-${p.id}`}
          className="mx-auto rounded-xl border border-[var(--warning)]/50 bg-[var(--warning)]/5 px-3 py-2.5"
          style={{ maxWidth: 860 }}
        >
          <div className="mb-1 flex items-center gap-1.5 text-xs font-medium text-[var(--warning)]">
            <UserRound className="h-3.5 w-3.5 shrink-0" />
            <span>{p.from || 'Someone with a link'} wants to send this, through a shared link:</span>
          </div>
          <div className="max-h-40 overflow-y-auto whitespace-pre-wrap break-words rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-[13px] text-[var(--text-primary)]">
            {p.text}
          </div>
          <div className="mt-2 flex items-center justify-end gap-2">
            <span className="mr-auto text-[11px] text-[var(--text-muted)]">The assistant has not seen it.</span>
            <button
              type="button"
              data-testid={`proposal-discard-${p.id}`}
              disabled={busy === p.id}
              onClick={() => void decide(p, false)}
              className="inline-flex cursor-pointer items-center gap-1 rounded-lg border border-[var(--border)] px-2.5 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
            >
              <X className="h-3 w-3" />
              Discard
            </button>
            <button
              type="button"
              data-testid={`proposal-send-${p.id}`}
              disabled={busy === p.id}
              onClick={() => void decide(p, true)}
              className="inline-flex cursor-pointer items-center gap-1 rounded-lg bg-[var(--accent)] px-2.5 py-1 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-50"
            >
              <Send className="h-3 w-3" />
              Send to the assistant
            </button>
          </div>
        </div>
      ))}
    </div>
  );
};
