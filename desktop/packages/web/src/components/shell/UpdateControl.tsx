import React, { useState } from 'react';
import { ArrowUpCircle, Check, Copy, ExternalLink, FolderOpen, Loader2, RefreshCw, X } from 'lucide-react';
import { updateLabel, updateNeedsAttention, useAppUpdate } from '../../state/appUpdate.js';
import type { AppUpdateState } from '../../types/desktop.js';
import { useEscapeToClose } from '../../utils/escapeStack.js';

/**
 * The app updating itself: a short label in the title bar when a newer version exists, and a dialog that does
 * the whole update on one click: download, check, install (for a Linux package the system asks for the password
 * once; an AppImage and the Mac app are replaced where they are), restart.
 */
export const UpdatePill: React.FC = () => {
  const state = useAppUpdate();
  const [open, setOpen] = useState(false);
  if (!state || !updateNeedsAttention(state)) return open && state ? <UpdateDialog state={state} onClose={() => setOpen(false)} /> : null;
  const working = state.status === 'downloading' || state.status === 'installing';
  return (
    <>
      <button
        type="button"
        data-testid="update-pill"
        data-status={state.status}
        onClick={() => setOpen(true)}
        title={`Agent Companion ${state.latest} is available (you have ${state.current})`}
        className="flex cursor-pointer items-center gap-1.5 rounded-md border border-[var(--accent)]/50 bg-[var(--accent-soft)] px-2 py-1 text-xs font-medium text-[var(--accent)] hover:opacity-90"
      >
        {working ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ArrowUpCircle className="h-3.5 w-3.5" />}
        <span>{updateLabel(state)}</span>
      </button>
      {open && <UpdateDialog state={state} onClose={() => setOpen(false)} />}
    </>
  );
};

export const UpdateDialog: React.FC<{ state: AppUpdateState; onClose: () => void }> = ({ state, onClose }) => {
  useEscapeToClose(true, onClose);
  const [copied, setCopied] = useState(false);
  const bridge = window.agentcDesktop;
  const working = state.status === 'downloading' || state.status === 'installing' || state.status === 'checking';
  const copyCommand = async () => {
    if (!state.command) return;
    await bridge?.writeClipboardText(state.command);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-xs" data-testid="update-dialog">
      <div className="w-full max-w-lg rounded-2xl border border-[var(--border-strong)] bg-[var(--bg-surface)] p-4 shadow-2xl">
        <div className="mb-1 flex items-center justify-between">
          <div className="text-sm font-semibold text-[var(--text-primary)]">
            {state.status === 'installed'
              ? `Agent Companion ${state.latest} is installed`
              : state.status === 'up-to-date'
                ? 'Agent Companion is up to date'
                : `Agent Companion ${state.latest ?? ''} is available`}
          </div>
          <button type="button" onClick={onClose} title="Close" className="cursor-pointer text-[var(--text-muted)] hover:text-[var(--text-primary)]">
            <X className="h-4 w-4" />
          </button>
        </div>
        <p className="mb-3 text-xs text-[var(--text-secondary)]">
          {state.status === 'installed'
            ? 'Restart the app to start using it. Your threads, drafts and open panels are kept.'
            : `You have ${state.current}.`}
        </p>

        {state.notes && state.status !== 'installed' && (
          <div
            data-testid="update-notes"
            className="mb-3 max-h-56 overflow-y-auto whitespace-pre-wrap rounded-xl border border-[var(--border)] bg-[var(--bg-base)] p-3 text-xs leading-relaxed text-[var(--text-secondary)]"
          >
            {state.notes}
          </div>
        )}

        {state.status === 'downloading' && (
          <div className="mb-3" data-testid="update-progress">
            <div className="mb-1 text-xs text-[var(--text-secondary)]">Downloading… {Math.round((state.progress ?? 0) * 100)}%</div>
            <div className="h-1.5 overflow-hidden rounded-full bg-[var(--bg-elevated)]">
              <div className="h-full bg-[var(--accent)] transition-[width]" style={{ width: `${Math.round((state.progress ?? 0) * 100)}%` }} />
            </div>
          </div>
        )}
        {state.status === 'installing' && (
          <p className="mb-3 flex items-center gap-2 text-xs text-[var(--text-secondary)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent)]" />
            {state.kind === 'deb'
              ? 'Downloaded and checked. Your system now asks for your password to install the package.'
              : 'Downloaded and checked. Installing…'}
          </p>
        )}

        {state.status === 'manual' && (
          <div className="mb-3 space-y-2 text-xs" data-testid="update-manual">
            {state.message && <p className="text-[var(--warning)]">{state.message}</p>}
            {state.command && (
              <>
                <p className="text-[var(--text-secondary)]">
                  {state.kind === 'mac'
                    ? 'Run this in a terminal (or open the file from the Finder). It unpacks the new app next to the download: quit this one, drag the new one into Applications over it, and open it.'
                    : 'Run this in a terminal, then restart the app:'}
                </p>
                <div className="flex items-center gap-2 rounded-lg border border-[var(--border)] bg-[var(--bg-base)] p-2 font-mono text-[11px] text-[var(--text-primary)]">
                  <span className="min-w-0 flex-1 break-all" data-testid="update-command">
                    {state.command}
                  </span>
                  <button type="button" onClick={() => void copyCommand()} title="Copy the command" className="shrink-0 cursor-pointer rounded p-1 hover:bg-[var(--bg-hover)]">
                    {copied ? <Check className="h-3.5 w-3.5 text-[var(--success)]" /> : <Copy className="h-3.5 w-3.5" />}
                  </button>
                </div>
              </>
            )}
          </div>
        )}
        {state.status === 'error' && state.message && (
          <p className="mb-3 text-xs text-[var(--danger)]" data-testid="update-error">
            {state.message}
          </p>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            onClick={() => void bridge?.openUpdatePage()}
            className="mr-auto inline-flex cursor-pointer items-center gap-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
          >
            <ExternalLink className="h-3 w-3" />
            Release page
          </button>
          {state.status === 'manual' && state.file && (
            <button
              type="button"
              onClick={() => void bridge?.showUpdateFile()}
              className="inline-flex cursor-pointer items-center gap-1 rounded-lg border border-[var(--border)] px-3 py-1.5 text-xs text-[var(--text-secondary)]"
            >
              <FolderOpen className="h-3.5 w-3.5" />
              Show the file
            </button>
          )}
          {state.status !== 'installed' && (
            <button type="button" onClick={onClose} className="cursor-pointer rounded-lg border border-[var(--border)] px-3 py-1.5 text-xs text-[var(--text-secondary)]">
              {working ? 'Hide' : 'Later'}
            </button>
          )}
          {(state.status === 'available' || state.status === 'error' || state.status === 'manual') && state.latest && state.latest !== state.current && (
            <button
              type="button"
              data-testid="update-now-btn"
              onClick={() => void bridge?.installUpdate()}
              className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-fg)]"
            >
              {state.status === 'available' ? <ArrowUpCircle className="h-3.5 w-3.5" /> : <RefreshCw className="h-3.5 w-3.5" />}
              {state.status === 'available' ? (state.kind === 'unknown' ? 'Open the download page' : 'Update now') : 'Try again'}
            </button>
          )}
          {state.status === 'installed' && (
            <>
              <button type="button" onClick={onClose} className="cursor-pointer rounded-lg border border-[var(--border)] px-3 py-1.5 text-xs text-[var(--text-secondary)]">
                Later
              </button>
              <button
                type="button"
                data-testid="update-restart-btn"
                onClick={() => void bridge?.restartForUpdate()}
                className="cursor-pointer rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-fg)]"
              >
                Restart now
              </button>
            </>
          )}
        </div>
      </div>
    </div>
  );
};

/** The update line of Settings → About: look now, and whether to look automatically. */
export const AboutUpdates: React.FC<{ autoCheck: boolean; onAutoCheck: (v: boolean) => void }> = ({ autoCheck, onAutoCheck }) => {
  const state = useAppUpdate();
  const [open, setOpen] = useState(false);
  const bridge = window.agentcDesktop;
  if (!bridge?.checkForUpdate) return null;
  const checking = state?.status === 'checking';
  const line = !state
    ? ''
    : checking
      ? 'Looking for updates…'
      : state.status === 'up-to-date'
        ? `You have the latest version (${state.current}).`
        : updateNeedsAttention(state)
          ? `Version ${state.latest} is available.`
          : state.status === 'error'
            ? (state.message ?? '')
            : '';
  return (
    <div data-testid="about-updates" className="space-y-2 rounded-xl border border-[var(--border)] bg-[var(--bg-base)] p-3">
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          data-testid="check-updates-btn"
          disabled={checking}
          onClick={() => void bridge.checkForUpdate()}
          className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${checking ? 'animate-spin' : ''}`} />
          Check for updates
        </button>
        {state && updateNeedsAttention(state) && (
          <button
            type="button"
            onClick={() => setOpen(true)}
            className="cursor-pointer rounded-lg bg-[var(--accent)] px-2.5 py-1 text-xs font-semibold text-[var(--accent-fg)]"
          >
            {updateLabel(state)}
          </button>
        )}
        <span data-testid="update-status-line" className="text-xs text-[var(--text-secondary)]">
          {line}
        </span>
      </div>
      <label className="flex cursor-pointer items-center gap-2 text-xs text-[var(--text-secondary)]">
        <input type="checkbox" data-testid="auto-update-toggle" checked={autoCheck} onChange={(e) => onAutoCheck(e.target.checked)} />
        Look for updates automatically
      </label>
      {open && state && <UpdateDialog state={state} onClose={() => setOpen(false)} />}
    </div>
  );
};
