import React, { useEffect, useRef, useState } from 'react';
import { AlertTriangle } from 'lucide-react';
import { useEscapeToClose } from '../../utils/escapeStack.js';

export interface ConfirmDialogOptions {
  title: string;
  message: string;
  /** What to know before answering (what else goes with it), each with what it is about as written. */
  warnings?: { text: string; quote?: string }[];
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
}

export interface PromptDialogOptions {
  title: string;
  /** What is being asked for, above the field. */
  message?: string;
  initial?: string;
  placeholder?: string;
  confirmLabel?: string;
  maxLength?: number;
}

interface PendingConfirm extends ConfirmDialogOptions {
  resolve: (ok: boolean) => void;
  /** Present when the dialog asks for a line of text instead of a yes or no. */
  prompt?: { initial: string; placeholder?: string; maxLength: number; answer: (text: string | null) => void };
}

type Listener = (next: PendingConfirm | null) => void;
let currentPending: PendingConfirm | null = null;
const listeners = new Set<Listener>();

function notify(next: PendingConfirm | null): void {
  currentPending = next;
  for (const fn of listeners) fn(next);
}

/**
 * Opens an accessible, themed confirmation modal instead of blocking native `window.confirm()`.
 */
export function confirmAction(opts: ConfirmDialogOptions): Promise<boolean> {
  if (currentPending) {
    currentPending.resolve(false);
  }
  return new Promise<boolean>((resolve) => {
    notify({ ...opts, resolve });
  });
}

/**
 * Asks for one line of text (a new name, for instance). Resolves with the trimmed text, or null when the
 * dialog was cancelled or left empty.
 */
export function promptText(opts: PromptDialogOptions): Promise<string | null> {
  if (currentPending) {
    currentPending.resolve(false);
  }
  return new Promise<string | null>((resolve) => {
    let answered = false;
    const answer = (text: string | null) => {
      if (answered) return;
      answered = true;
      const clean = text?.trim() ?? '';
      resolve(clean ? clean : null);
    };
    notify({
      title: opts.title,
      message: opts.message ?? '',
      confirmLabel: opts.confirmLabel ?? 'OK',
      danger: false,
      // Dismissed in any way other than through the field: no answer.
      resolve: (ok) => {
        if (!ok) answer(null);
      },
      prompt: { initial: opts.initial ?? '', placeholder: opts.placeholder, maxLength: opts.maxLength ?? 200, answer },
    });
  });
}

export const ConfirmDialog: React.FC = () => {
  const [pending, setPending] = useState<PendingConfirm | null>(currentPending);
  const [typed, setTyped] = useState('');
  const promptRef = useRef<HTMLInputElement | null>(null);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!pending?.prompt) return;
    setTyped(pending.prompt.initial);
    // After the field has its text: put the cursor in it with everything selected, ready to be replaced.
    const t = setTimeout(() => {
      promptRef.current?.focus();
      promptRef.current?.select();
    }, 0);
    return () => clearTimeout(t);
  }, [pending]);

  useEffect(() => {
    const fn: Listener = (next) => setPending(next);
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  }, []);

  // Escape answers "no" to the question in front, and to nothing behind it.
  useEscapeToClose(Boolean(pending), () => {
    const cur = pending;
    if (!cur) return;
    notify(null);
    cur.resolve(false);
  });

  useEffect(() => {
    if (!pending) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Enter') return;
      // Enter that confirms a word in an input method (Japanese, Hindi, ...) is not an answer.
      if (e.isComposing || e.keyCode === 229) return;
      // A button of the dialog that has the keyboard answers for itself: Enter on "Cancel" cancels.
      const target = e.target instanceof Element ? e.target : null;
      if (target?.closest('button') && dialogRef.current?.contains(target)) return;
      e.preventDefault();
      const cur = pending;
      notify(null);
      cur.prompt?.answer(promptRef.current?.value ?? '');
      cur.resolve(true);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [pending]);

  if (!pending) return null;

  const close = (result: boolean) => {
    const cur = pending;
    notify(null);
    if (result) cur.prompt?.answer(typed);
    cur.resolve(result);
  };

  return (
    <div
      data-testid="confirm-dialog"
      onClick={() => close(false)}
      className="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 backdrop-blur-xs p-4"
    >
      <div
        ref={dialogRef}
        role="alertdialog"
        aria-modal="true"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-md rounded-2xl border border-[var(--border-strong)] bg-[var(--bg-surface)] p-5 shadow-2xl space-y-4 text-xs"
      >
        <div className="flex items-start gap-3">
          <div
            className={`mt-0.5 rounded-xl p-2 shrink-0 ${
              pending.danger !== false
                ? 'bg-[var(--danger)]/15 text-[var(--danger)]'
                : 'bg-[var(--accent-soft)] text-[var(--accent)]'
            }`}
          >
            <AlertTriangle className="w-4 h-4" />
          </div>
          <div className="space-y-1 min-w-0">
            <h3 className="text-sm font-semibold text-[var(--text-primary)]">{pending.title}</h3>
            {pending.message && (
              <p className="text-xs leading-relaxed text-[var(--text-secondary)] break-words">{pending.message}</p>
            )}
          </div>
        </div>
        {pending.warnings && pending.warnings.length > 0 && (
          <div className="space-y-2">
            {pending.warnings.map((w, i) => (
              <div
                key={i}
                data-testid="confirm-dialog-warning"
                className="rounded-lg border border-[var(--warning)]/40 bg-[var(--warning)]/10 px-3 py-2 space-y-1.5"
              >
                <p className="text-xs leading-relaxed text-[var(--text-primary)] break-words">{w.text}</p>
                {w.quote && (
                  <p
                    data-testid="confirm-dialog-quote"
                    className="max-h-28 overflow-y-auto whitespace-pre-wrap break-words border-l-2 border-[var(--border-strong)] pl-2 text-[11.5px] leading-relaxed text-[var(--text-secondary)]"
                  >
                    {w.quote}
                  </p>
                )}
              </div>
            ))}
          </div>
        )}
        {pending.prompt && (
          <input
            ref={promptRef}
            data-testid="prompt-dialog-input"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={pending.prompt.placeholder}
            maxLength={pending.prompt.maxLength}
            className="w-full rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1.5 text-[13px] text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
        )}
        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            data-testid="confirm-dialog-cancel"
            onClick={() => close(false)}
            className="rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-3 py-1.5 text-xs font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            {pending.cancelLabel || 'Cancel'}
          </button>
          <button
            type="button"
            autoFocus={!pending.prompt}
            data-testid="confirm-dialog-accept"
            onClick={() => close(true)}
            className={`rounded-lg px-3.5 py-1.5 text-xs font-semibold cursor-pointer ${
              pending.danger !== false
                ? 'bg-[var(--danger)] text-white hover:opacity-90'
                : 'bg-[var(--accent)] text-[var(--accent-fg)] hover:opacity-90'
            }`}
          >
            {pending.confirmLabel || 'Confirm'}
          </button>
        </div>
      </div>
    </div>
  );
};
