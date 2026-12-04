import React, { useState } from 'react';
import { HelpCircle, Hourglass } from 'lucide-react';
import type { TranscriptItem } from '@agentc/protocol';
import { MarkdownRenderer } from '../components/markdown/MarkdownRenderer.js';

/**
 * What the assistant is waiting for, on the page a share link opens.
 *
 * A question it put to the user can be answered by a guest whose link lets them talk to the assistant
 * directly. Everything else it waits for (leave to run something, approval of a plan) is the owner's to give:
 * a guest is only told that it is waiting.
 */

interface Question {
  id?: string;
  header?: string;
  question?: string;
  multiSelect?: boolean;
  options?: Array<{ label: string; description?: string }>;
}

interface Props {
  items: TranscriptItem[];
  /** The link lets its holder answer the assistant's questions, and the page is connected. */
  mayAnswer: boolean;
  call: <T>(method: string, params?: unknown) => Promise<T>;
}

function questionsOf(input: unknown): Question[] {
  const qs = (input as { questions?: unknown } | null)?.questions;
  return Array.isArray(qs) ? (qs as Question[]) : [];
}

export const PendingRequests: React.FC<Props> = ({ items, mayAnswer, call }) => {
  const pending = items.filter((it) => it.kind === 'perm' && it.state === 'pending' && it.perm);
  if (pending.length === 0) return null;
  return (
    <>
      {pending.map((it) => {
        const perm = it.perm!;
        if (perm.kind === 'question') {
          return <QuestionCard key={it.id} item={it} mayAnswer={mayAnswer} call={call} />;
        }
        const plan = perm.kind === 'plan' ? String((perm.input as { plan?: unknown } | null)?.plan ?? '') : '';
        return (
          <div
            key={it.id}
            data-testid="share-pending"
            className="rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-2 text-xs text-[var(--text-secondary)]"
          >
            <div className="flex items-center gap-1.5 text-[var(--warning)]">
              <Hourglass className="h-3.5 w-3.5 shrink-0" />
              {perm.kind === 'plan'
                ? 'The assistant is waiting for the owner to approve its plan.'
                : `The assistant is waiting for the owner's permission${perm.title ? `: ${perm.title}` : '.'}`}
            </div>
            {plan && (
              <div className="mt-2 max-h-56 overflow-y-auto rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1.5">
                <MarkdownRenderer text={plan} citable={false} ownMenu={false} />
              </div>
            )}
          </div>
        );
      })}
    </>
  );
};

const QuestionCard: React.FC<{ item: TranscriptItem; mayAnswer: boolean; call: Props['call'] }> = ({ item, mayAnswer, call }) => {
  const perm = item.perm!;
  const questions = questionsOf(perm.input);
  const [chosen, setChosen] = useState<Record<string, string[]>>({});
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const keyOf = (q: Question, i: number) => q.id || q.question || q.header || `q${i}`;

  const respond = async (allow: boolean) => {
    const options = perm.options ?? [];
    const option = allow
      ? (options.find((o) => o.kind.startsWith('allow')) ?? options[0])
      : (options.find((o) => o.kind.startsWith('reject')) ?? options[options.length - 1]);
    if (!option) return;
    // The same shape the apps answer in: each question's text (and id) against what was picked or typed.
    const answers: Record<string, string> = {};
    if (allow) {
      questions.forEach((q, i) => {
        const key = keyOf(q, i);
        const parts = [...(chosen[key] ?? [])];
        if (typed[key]?.trim()) parts.push(typed[key].trim());
        if (parts.length === 0) return;
        const joined = parts.join(', ');
        if (q.id) answers[q.id] = joined;
        if (q.question) answers[q.question] = joined;
        if (!q.id && !q.question) answers[key] = joined;
      });
    }
    setBusy(true);
    setError('');
    try {
      await call('share.answer', { reqId: perm.reqId, optionId: option.optionId, ...(allow ? { answers } : {}) });
    } catch (err) {
      setError((err as Error).message || 'Could not answer.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div data-testid="share-question" className="rounded-xl border border-[var(--accent)]/40 bg-[var(--bg-surface)] px-3 py-2.5">
      <div className="mb-2 flex items-center gap-1.5 text-xs font-medium text-[var(--accent)]">
        <HelpCircle className="h-3.5 w-3.5 shrink-0" />
        {mayAnswer ? 'The assistant has a question' : 'The assistant has asked a question. The owner of the session will answer it.'}
      </div>
      <div className="space-y-3">
        {questions.map((q, i) => {
          const key = keyOf(q, i);
          return (
            <div key={key} className="space-y-1.5">
              <div className="text-xs font-medium text-[var(--text-primary)]">
                {q.header && (
                  <span className="mr-1.5 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--accent)]">{q.header}</span>
                )}
                {q.question}
              </div>
              {q.options && q.options.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {q.options.map((opt) => {
                    const active = (chosen[key] ?? []).includes(opt.label);
                    return (
                      <button
                        key={opt.label}
                        type="button"
                        disabled={!mayAnswer || busy}
                        onClick={() =>
                          setChosen((prev) => {
                            const cur = prev[key] ?? [];
                            const next = q.multiSelect ? (cur.includes(opt.label) ? cur.filter((x) => x !== opt.label) : [...cur, opt.label]) : [opt.label];
                            return { ...prev, [key]: next };
                          })
                        }
                        className={`rounded-lg border px-2.5 py-1.5 text-left text-xs transition ${mayAnswer ? 'cursor-pointer' : 'cursor-default'} ${
                          active
                            ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--text-primary)]'
                            : 'border-[var(--border)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]'
                        }`}
                      >
                        <span className="font-medium">{opt.label}</span>
                        {opt.description && <span className="mt-0.5 block text-[11px] text-[var(--text-muted)]">{opt.description}</span>}
                      </button>
                    );
                  })}
                </div>
              )}
              {mayAnswer && (
                <input
                  type="text"
                  value={typed[key] ?? ''}
                  disabled={busy}
                  onChange={(e) => setTyped((prev) => ({ ...prev, [key]: e.target.value }))}
                  placeholder="Or type an answer…"
                  className="w-full rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1.5 text-[16px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)] sm:text-xs"
                />
              )}
            </div>
          );
        })}
      </div>
      {mayAnswer && (
        <div className="mt-3 flex items-center justify-end gap-2">
          {error && <span className="mr-auto text-[11px] text-[var(--danger)]">{error}</span>}
          <button
            type="button"
            disabled={busy}
            onClick={() => void respond(false)}
            className="cursor-pointer rounded-lg border border-[var(--border)] px-3 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
          >
            Skip
          </button>
          <button
            type="button"
            data-testid="share-answer"
            disabled={busy}
            onClick={() => void respond(true)}
            className="cursor-pointer rounded-lg bg-[var(--accent)] px-3 py-1 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90"
          >
            Send answer
          </button>
        </div>
      )}
    </div>
  );
};
