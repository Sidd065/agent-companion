import React, { useEffect, useState } from 'react';
import { Clock, Edit3, Play, TerminalSquare, X } from 'lucide-react';
import type { SessionSummary, TerminalInfo } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { isClaudeAgent } from '../../utils/agents.js';

export function formatCountdown(ms: number): string {
  const clamped = Math.max(0, Math.floor(ms / 1000));
  const hrs = Math.floor(clamped / 3600);
  const mins = Math.floor((clamped % 3600) / 60);
  const secs = clamped % 60;
  if (hrs > 0) return `${hrs}h ${mins}m`;
  if (mins > 0) return `${mins}m ${secs}s`;
  return `${secs}s`;
}

export interface AutoResumeRpcPayload {
  enabled?: boolean;
  schedule?: boolean;
  cancelPending?: boolean;
  resumeNow?: boolean;
  prompt?: string;
}

export function parseAutoResumeSlashArgs(
  rawArg: string,
  currentlyEnabled: boolean,
): { payload: AutoResumeRpcPayload; toast: string } {
  const arg = rawArg.trim();
  const low = arg.toLowerCase();
  if (!arg) {
    const next = !currentlyEnabled;
    return {
      payload: { enabled: next },
      toast: next ? 'Claude 5h auto-resume enabled for this session' : 'Claude 5h auto-resume disabled',
    };
  }
  if (low === 'on' || low === 'enable' || low === 'true') {
    return { payload: { enabled: true }, toast: 'Claude 5h auto-resume enabled for this session' };
  }
  if (low === 'off' || low === 'disable' || low === 'false') {
    return { payload: { enabled: false }, toast: 'Claude 5h auto-resume disabled' };
  }
  if (low === 'cancel' || low === 'stop') {
    return { payload: { cancelPending: true }, toast: 'Cancelled pending auto-resume timer' };
  }
  if (low === 'now' || low === 'resume') {
    return { payload: { resumeNow: true }, toast: 'Resuming Claude session now' };
  }
  if (low === 'schedule' || low === 'arm') {
    return { payload: { schedule: true }, toast: 'Scheduled auto-resume at limit reset' };
  }
  if (low === 'reset' || low === 'default') {
    return { payload: { prompt: '' }, toast: 'Auto-resume prompt reset to smart default' };
  }
  return {
    payload: { enabled: true, prompt: arg },
    toast: `Claude auto-resume enabled · prompt set to "${arg.slice(0, 60)}"`,
  };
}

interface Props {
  hostId: string;
  session: SessionSummary;
}

export const ClaudeLimitBanner: React.FC<Props> = ({ hostId, session }) => {
  const { hosts, callHost, pushToast, upsertHostTerminal, refreshHostTerminals, openRightTab, setTerminalDrawerOpen } = useApp();
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [busy, setBusy] = useState<'resume' | 'lowpri' | null>(null);
  const [editingPrompt, setEditingPrompt] = useState(false);
  const [promptDraft, setPromptDraft] = useState(session.autoResumePrompt ?? '');

  const rateLimitedUntil = session.rateLimitedUntil ?? 0;
  const autoResumeAt = session.autoResumeAt ?? 0;
  const isRateLimited = rateLimitedUntil > nowMs;
  const isScheduled = autoResumeAt > nowMs;
  const visible = isClaudeAgent(hosts[hostId]?.agents, session.agent) && (isRateLimited || isScheduled);

  useEffect(() => {
    setPromptDraft(session.autoResumePrompt ?? '');
  }, [session.id, session.autoResumePrompt]);

  useEffect(() => {
    if (!visible) return;
    const t = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(t);
  }, [visible]);

  if (!visible) return null;

  const targetMs = isScheduled ? autoResumeAt : rateLimitedUntil;
  const clockLabel = new Date(targetMs).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  const pendingPrompt = session.autoResumePending || session.autoResumePrompt || 'Continue';
  const limitLabel = session.rateLimitType === 'seven_day' ? 'Weekly limit reached' : '5-hour limit reached';

  const runAutoResume = async (payload: AutoResumeRpcPayload, okMsg: string) => {
    setBusy('resume');
    try {
      await callHost(hostId, 'session.autoResume', { id: session.id, ...payload });
      pushToast({ text: okMsg, level: 'info' });
    } catch (e) {
      pushToast({ text: `Auto-resume failed: ${(e as Error).message}`, level: 'error' });
    } finally {
      setBusy(null);
    }
  };

  const runLowPriority = async () => {
    setBusy('lowpri');
    try {
      const res = await callHost<{ term?: TerminalInfo; message?: string }>(hostId, 'session.claudeLowPriority', {
        id: session.id,
        cols: 100,
        rows: 28,
        sendContinue: true,
      });
      if (res?.term?.id) {
        upsertHostTerminal(hostId, res.term);
        void refreshHostTerminals(hostId);
        openRightTab({
          id: `term-${res.term.id}`,
          kind: 'terminal',
          title: res.term.name || 'claude (low-priority)',
          termId: res.term.id,
          hostId,
        });
      } else {
        void refreshHostTerminals(hostId);
        setTerminalDrawerOpen(true);
      }
      pushToast({ text: res?.message || 'Opened Claude terminal for /low-priority', level: 'info' });
    } catch (e) {
      pushToast({ text: `/low-priority failed: ${(e as Error).message}`, level: 'error' });
    } finally {
      setBusy(null);
    }
  };

  const saveCustomPrompt = async () => {
    await runAutoResume(
      { prompt: promptDraft.trim() },
      promptDraft.trim() ? 'Updated auto-resume prompt' : 'Reset auto-resume prompt to smart default',
    );
    setEditingPrompt(false);
  };

  return (
    <div
      data-testid="claude-limit-banner"
      className="border-b border-amber-500/30 bg-amber-500/10 px-4 py-2 text-xs text-[var(--text-primary)]"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <Clock className="w-3.5 h-3.5 shrink-0 text-amber-400" />
          <div className="min-w-0">
            {isScheduled ? (
              <span>
                <strong className="font-semibold text-amber-300">Auto-resuming in {formatCountdown(autoResumeAt - nowMs)}</strong>
                <span className="text-[var(--text-secondary)]"> (at {clockLabel}) · will send </span>
                <span className="font-mono text-[11px] text-[var(--text-primary)]">
                  &ldquo;{pendingPrompt.length > 48 ? `${pendingPrompt.slice(0, 47)}…` : pendingPrompt}&rdquo;
                </span>
              </span>
            ) : (
              <span>
                <strong className="font-semibold text-amber-300">{limitLabel}</strong>
                <span className="text-[var(--text-secondary)]">
                  {' '}· resets in {formatCountdown(rateLimitedUntil - nowMs)} (at {clockLabel})
                </span>
              </span>
            )}
          </div>
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {isScheduled ? (
            <>
              <button
                type="button"
                data-testid="claude-banner-edit-prompt-btn"
                disabled={busy !== null}
                onClick={() => setEditingPrompt((v) => !v)}
                className="inline-flex items-center gap-1 rounded-md border border-[var(--border)] bg-[var(--bg-surface)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer disabled:opacity-50"
              >
                <Edit3 className="w-3 h-3" />
                <span>Prompt</span>
              </button>
              <button
                type="button"
                data-testid="claude-banner-resume-now-btn"
                disabled={busy !== null}
                onClick={() => void runAutoResume({ resumeNow: true }, 'Resuming Claude session now')}
                className="inline-flex items-center gap-1 rounded-md border border-emerald-500/40 bg-emerald-500/15 px-2 py-0.5 text-[11px] font-medium text-emerald-300 hover:bg-emerald-500/25 cursor-pointer disabled:opacity-50"
              >
                <Play className="w-3 h-3" />
                <span>Resume now</span>
              </button>
              <button
                type="button"
                data-testid="claude-banner-cancel-autoresume-btn"
                disabled={busy !== null}
                onClick={() => void runAutoResume({ cancelPending: true }, 'Cancelled pending auto-resume')}
                className="inline-flex items-center gap-1 rounded-md border border-[var(--border)] bg-[var(--bg-surface)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer disabled:opacity-50"
              >
                <X className="w-3 h-3" />
                <span>Cancel</span>
              </button>
            </>
          ) : (
            <button
              type="button"
              data-testid="claude-banner-arm-autoresume-btn"
              disabled={busy !== null}
              onClick={() => void runAutoResume({ schedule: true }, 'Auto-resume scheduled at limit reset')}
              className="inline-flex items-center gap-1 rounded-md border border-amber-500/40 bg-amber-500/20 px-2.5 py-0.5 text-[11px] font-medium text-amber-200 hover:bg-amber-500/30 cursor-pointer disabled:opacity-50"
            >
              <Clock className="w-3 h-3" />
              <span>Auto-resume at {clockLabel}</span>
            </button>
          )}

          <button
            type="button"
            data-testid="claude-banner-lowpriority-btn"
            disabled={busy !== null}
            onClick={() => void runLowPriority()}
            title="Hand off to interactive Claude terminal and send /low-priority (uses weekly limit)"
            className="inline-flex items-center gap-1 rounded-md border border-[var(--accent)]/40 bg-[var(--accent)]/15 px-2.5 py-0.5 text-[11px] font-medium text-[var(--accent)] hover:bg-[var(--accent)]/25 cursor-pointer disabled:opacity-50"
          >
            <TerminalSquare className="w-3 h-3" />
            <span>/low-priority</span>
          </button>
        </div>
      </div>

      {editingPrompt && (
        <div className="mt-2 flex items-center gap-2">
          <input
            type="text"
            data-testid="claude-banner-prompt-input"
            value={promptDraft}
            onChange={(e) => setPromptDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void saveCustomPrompt();
              if (e.key === 'Escape') setEditingPrompt(false);
            }}
            placeholder='Leave blank for smart default (blocked prompt or "Continue")'
            className="flex-1 rounded-md border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
          />
          <button
            type="button"
            data-testid="claude-banner-prompt-save-btn"
            onClick={() => void saveCustomPrompt()}
            className="rounded-md bg-[var(--accent)] px-2.5 py-1 text-[11px] font-medium text-white cursor-pointer"
          >
            Save
          </button>
          <button
            type="button"
            onClick={() => setEditingPrompt(false)}
            className="rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-secondary)] cursor-pointer"
          >
            Cancel
          </button>
        </div>
      )}
    </div>
  );
};
