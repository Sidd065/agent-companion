import React, { useCallback, useEffect, useState } from 'react';
import { CheckCircle2, Copy, ExternalLink, Pencil, Plus, RefreshCw, TerminalSquare, Trash2, UserRound, X, XCircle } from 'lucide-react';
import type { ClaudeAccount, ClaudeAuthInfo, TerminalInfo } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { confirmAction, promptText } from '../shell/ConfirmDialog.js';
import { writeClipboardText } from '../../utils/clipboard.js';
import { claudeAccountStatus, slugPreview } from '../../utils/claudeAccounts.js';

/** The daemon can keep more than one Claude account (0.6.14 and later). */
export const CAP_CLAUDE_ACCOUNTS = 'claude.accounts';

interface LoginStart {
  term?: TerminalInfo;
  url?: string;
  status?: 'waiting' | 'ended';
  message?: string;
  auth?: ClaudeAuthInfo;
}

interface LoginCode {
  term?: TerminalInfo;
  status?: 'signedIn' | 'failed' | 'waiting';
  message?: string;
  auth?: ClaudeAuthInfo;
}

interface SignIn {
  account: string;
  busy: boolean;
  url?: string;
  term?: TerminalInfo;
  code: string;
  message?: string;
}

function openLink(url: string) {
  if (window.agentcDesktop) void window.agentcDesktop.openExternal(url);
  else window.open(url, '_blank', 'noopener,noreferrer');
}

/**
 * Settings → Providers: the Claude accounts of a computer. Each keeps its own login and its own conversations,
 * in a folder of its own; a thread runs as the account it was started with (pick it as the agent). Signing in
 * runs Claude Code's own login on the computer: the page to open and the code it gives are passed through here.
 */
export const ClaudeAccountsCard: React.FC<{ hostId: string }> = ({ hostId }) => {
  const { callHost, pushToast, refreshHostInfo, upsertHostTerminal, refreshHostTerminals, openRightTab, setSettingsModalOpen } =
    useApp();
  const [accounts, setAccounts] = useState<ClaudeAccount[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [newName, setNewName] = useState('');
  const [newDir, setNewDir] = useState('');
  const [adding, setAdding] = useState(false);
  const [signIn, setSignIn] = useState<SignIn | null>(null);

  const load = useCallback(async () => {
    if (!hostId) return;
    setLoading(true);
    try {
      const res = await callHost<{ accounts?: ClaudeAccount[] }>(hostId, 'claude.accounts', {}, 30000);
      setAccounts(res?.accounts ?? []);
      setLoadError('');
    } catch (e) {
      setLoadError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, [hostId, callHost]);

  useEffect(() => {
    setAccounts(null);
    setSignIn(null);
    void load();
  }, [load]);

  // Changed from another device (or by a sign-in finishing): show it.
  useEffect(() => {
    const onChanged = (e: Event) => {
      if ((e as CustomEvent<{ hostId: string }>).detail?.hostId === hostId) void load();
    };
    window.addEventListener('agentc:claude-accounts', onChanged);
    return () => window.removeEventListener('agentc:claude-accounts', onChanged);
  }, [hostId, load]);

  const changed = async () => {
    await Promise.all([load(), refreshHostInfo(hostId)]);
  };

  const startSignIn = async (account: string) => {
    setSignIn({ account, busy: true, code: '' });
    try {
      const res = await callHost<LoginStart>(hostId, 'claude.login', { account, action: 'start' }, 45000);
      if (res?.term) upsertHostTerminal(hostId, res.term);
      if (res?.status === 'ended') {
        setSignIn(null);
        pushToast({
          text: res.auth?.loggedIn ? `Signed in${res.auth.email ? ` as ${res.auth.email}` : ''}` : res.message || 'The sign-in ended',
          level: res.auth?.loggedIn ? 'success' : 'error',
        });
        await changed();
        return;
      }
      setSignIn({
        account,
        busy: false,
        code: '',
        url: res?.url,
        term: res?.term,
        message: res?.url ? undefined : res?.message || 'Claude did not show a page to open yet. Open the terminal to see what it says.',
      });
    } catch (e) {
      setSignIn(null);
      pushToast({ text: `Sign-in failed: ${(e as Error).message}`, level: 'error' });
    }
  };

  const sendCode = async () => {
    if (!signIn || !signIn.code.trim()) return;
    const { account } = signIn;
    setSignIn({ ...signIn, busy: true, message: undefined });
    try {
      const res = await callHost<LoginCode>(hostId, 'claude.login', { account, action: 'code', code: signIn.code.trim() }, 45000);
      if (res?.status === 'signedIn') {
        setSignIn(null);
        pushToast({ text: `Signed in${res.auth?.email ? ` as ${res.auth.email}` : ''}`, level: 'success' });
        await changed();
        return;
      }
      setSignIn((cur) =>
        cur && cur.account === account
          ? {
              ...cur,
              busy: false,
              code: '',
              // A sign-in that ended has to be started again (a new page, a new code).
              url: res?.status === 'failed' ? undefined : cur.url,
              message:
                res?.status === 'failed'
                  ? `That did not sign in${res.message ? `: ${res.message}` : ''}. Start again for a new page.`
                  : res?.message || 'Still checking. Open the terminal to see what Claude says.',
            }
          : cur,
      );
      if (res?.status === 'failed') await load();
    } catch (e) {
      setSignIn((cur) => (cur ? { ...cur, busy: false, message: (e as Error).message } : cur));
    }
  };

  const cancelSignIn = async () => {
    const cur = signIn;
    setSignIn(null);
    if (!cur) return;
    try {
      await callHost(hostId, 'claude.login', { account: cur.account, action: 'cancel' });
    } catch {
      // the terminal may be gone already
    }
  };

  const showTerminal = () => {
    const t = signIn?.term;
    if (!t?.id) return;
    upsertHostTerminal(hostId, t);
    void refreshHostTerminals(hostId);
    openRightTab({ id: `term-${t.id}`, kind: 'terminal', title: t.name || 'Sign in to Claude', termId: t.id, hostId });
    setSettingsModalOpen(false);
  };

  const add = async () => {
    const name = newName.trim();
    if (!name || adding) return;
    setAdding(true);
    try {
      const a = await callHost<ClaudeAccount>(hostId, 'claude.addAccount', { name, dir: newDir.trim() || undefined });
      setNewName('');
      setNewDir('');
      pushToast({ text: `Added ${a.name}. Sign it in to start threads with it.`, level: 'success' });
      await changed();
      // Signing in is what comes next.
      void startSignIn(a.id);
    } catch (e) {
      pushToast({ text: `Could not add the account: ${(e as Error).message}`, level: 'error' });
    } finally {
      setAdding(false);
    }
  };

  const rename = async (a: ClaudeAccount) => {
    const name = await promptText({ title: 'Rename account', initial: a.name, maxLength: 60, confirmLabel: 'Rename' });
    if (!name || name === a.name) return;
    try {
      await callHost(hostId, 'claude.renameAccount', { id: a.id, name });
      await changed();
    } catch (e) {
      pushToast({ text: `Rename failed: ${(e as Error).message}`, level: 'error' });
    }
  };

  const remove = async (a: ClaudeAccount) => {
    const ok = await confirmAction({
      title: 'Remove account',
      message: `Remove ${a.name}? Its folder (${a.dir}) stays on the computer with its login and conversations: adding an account with that folder again brings them back.`,
      confirmLabel: 'Remove',
      danger: true,
    });
    if (!ok) return;
    try {
      await callHost(hostId, 'claude.removeAccount', { id: a.id });
      if (signIn?.account === a.id) setSignIn(null);
      await changed();
    } catch (e) {
      pushToast({ text: `Remove failed: ${(e as Error).message}`, level: 'error' });
    }
  };

  const btn =
    'inline-flex items-center gap-1 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2 py-1 text-[11px] hover:bg-[var(--bg-hover)] cursor-pointer disabled:opacity-50 shrink-0 whitespace-nowrap';

  return (
    <div data-testid="claude-accounts-card" className="rounded-xl border border-[var(--border-strong)] bg-[var(--bg-base)] p-4 space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 space-y-0.5">
          <div className="flex items-center gap-2 text-xs font-semibold text-[var(--text-primary)]">
            <UserRound className="w-4 h-4 text-[var(--accent)] shrink-0" />
            Claude accounts
          </div>
          <div className="text-[10.5px] text-[var(--text-muted)]">
            Each account has its own login and its own conversations, in a folder of its own. A thread runs as the account you
            start it with: pick it as the agent.
          </div>
        </div>
        <button type="button" data-testid="claude-accounts-refresh" disabled={loading} onClick={() => void load()} className={btn}>
          <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} />
          Refresh
        </button>
      </div>

      {loadError && <div className="text-[11px] text-[var(--danger)]">{loadError}</div>}
      {!accounts && !loadError && <div className="text-[11px] text-[var(--text-muted)]">Loading accounts…</div>}

      <div className="space-y-2">
        {(accounts ?? []).map((a) => {
          const signedIn = Boolean(a.auth?.loggedIn);
          const mine = signIn?.account === a.id ? signIn : null;
          return (
            <div
              key={a.id}
              data-testid={`claude-account-${a.id}`}
              className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] p-3 space-y-2"
            >
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    {signedIn ? (
                      <CheckCircle2 className="w-3.5 h-3.5 text-[var(--success)] shrink-0" />
                    ) : (
                      <XCircle className="w-3.5 h-3.5 text-[var(--warning)] shrink-0" />
                    )}
                    <span className="text-[12px] font-medium text-[var(--text-primary)] break-all">{a.name}</span>
                    {a.default && (
                      <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">default</span>
                    )}
                    {!a.enabled && (
                      <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--warning)]">off</span>
                    )}
                    {a.threads > 0 && (
                      <span className="text-[10.5px] text-[var(--text-muted)]">
                        {a.threads} thread{a.threads === 1 ? '' : 's'}
                      </span>
                    )}
                  </div>
                  <div data-testid={`claude-account-status-${a.id}`} className="text-[10.5px] text-[var(--text-secondary)] break-words">
                    {claudeAccountStatus(a)}
                  </div>
                  <div className="font-mono text-[10px] text-[var(--text-muted)] break-all">{a.dir}</div>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    data-testid={`claude-account-signin-${a.id}`}
                    disabled={Boolean(signIn?.busy)}
                    onClick={() => void startSignIn(a.id)}
                    className={
                      signedIn
                        ? btn
                        : 'inline-flex items-center gap-1 rounded-lg bg-[var(--accent)] px-2.5 py-1 text-[11px] font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-50 cursor-pointer shrink-0 whitespace-nowrap'
                    }
                  >
                    {signedIn ? 'Sign in again' : 'Sign in'}
                  </button>
                  <button type="button" data-testid={`claude-account-rename-${a.id}`} onClick={() => void rename(a)} className={btn} title="Rename">
                    <Pencil className="w-3 h-3" />
                  </button>
                  {!a.default && (
                    <button
                      type="button"
                      data-testid={`claude-account-remove-${a.id}`}
                      disabled={a.threads > 0}
                      onClick={() => void remove(a)}
                      className={btn}
                      title={a.threads > 0 ? 'Threads run as this account: delete them first' : 'Remove'}
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  )}
                </div>
              </div>

              {mine && (
                <div data-testid="claude-signin-panel" className="rounded-lg border border-[var(--accent)]/40 bg-[var(--bg-base)] p-3 space-y-2">
                  {mine.busy && !mine.url && <div className="text-[11px] text-[var(--text-muted)]">Starting Claude's sign-in…</div>}
                  {mine.url && (
                    <>
                      <div className="text-[11px] text-[var(--text-primary)]">1. Open the sign-in page and sign in with this account.</div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          data-testid="claude-signin-open"
                          onClick={() => openLink(mine.url!)}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--accent)] px-2.5 py-1 text-[11px] font-semibold text-[var(--accent-fg)] hover:opacity-90 cursor-pointer"
                        >
                          <ExternalLink className="w-3 h-3" />
                          Open sign-in page
                        </button>
                        <button
                          type="button"
                          onClick={() => void writeClipboardText(mine.url!).then((ok) => ok && pushToast({ text: 'Link copied', level: 'info' }))}
                          className={btn}
                        >
                          <Copy className="w-3 h-3" />
                          Copy link
                        </button>
                        <span data-testid="claude-signin-url" className="min-w-0 truncate font-mono text-[10px] text-[var(--text-muted)]">
                          {mine.url}
                        </span>
                      </div>
                      <div className="text-[11px] text-[var(--text-primary)]">2. Paste the code the page shows.</div>
                      <div className="flex flex-wrap sm:flex-nowrap items-center gap-1.5">
                        <input
                          data-testid="claude-signin-code"
                          value={mine.code}
                          onChange={(e) => setSignIn({ ...mine, code: e.target.value })}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') void sendCode();
                          }}
                          placeholder="Code"
                          autoComplete="off"
                          spellCheck={false}
                          className="flex-1 min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 font-mono text-xs outline-none focus:border-[var(--accent)]"
                        />
                        <button
                          type="button"
                          data-testid="claude-signin-send"
                          disabled={mine.busy || !mine.code.trim()}
                          onClick={() => void sendCode()}
                          className="rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-50 cursor-pointer shrink-0"
                        >
                          {mine.busy ? 'Checking…' : 'Sign in'}
                        </button>
                      </div>
                    </>
                  )}
                  {mine.message && (
                    <div data-testid="claude-signin-message" className="whitespace-pre-wrap text-[10.5px] text-[var(--warning)]">
                      {mine.message}
                    </div>
                  )}
                  <div className="flex flex-wrap items-center gap-1.5">
                    {!mine.url && !mine.busy && (
                      <button type="button" onClick={() => void startSignIn(a.id)} className={btn}>
                        Start again
                      </button>
                    )}
                    {mine.term?.id && (
                      <button type="button" data-testid="claude-signin-terminal" onClick={showTerminal} className={btn}>
                        <TerminalSquare className="w-3 h-3" />
                        Show terminal
                      </button>
                    )}
                    <button type="button" data-testid="claude-signin-cancel" onClick={() => void cancelSignIn()} className={btn}>
                      <X className="w-3 h-3" />
                      Cancel
                    </button>
                  </div>
                </div>
              )}
            </div>
          );
        })}
      </div>

      <div className="space-y-1.5 border-t border-[var(--border)] pt-3">
        <div className="text-[11px] font-medium text-[var(--text-secondary)]">Add an account</div>
        <div className="flex flex-wrap sm:flex-nowrap items-center gap-1.5">
          <input
            data-testid="claude-account-new-name"
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void add();
            }}
            maxLength={60}
            placeholder="Name, e.g. Work"
            className="flex-1 min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-xs outline-none focus:border-[var(--accent)]"
          />
          <input
            data-testid="claude-account-new-dir"
            value={newDir}
            onChange={(e) => setNewDir(e.target.value)}
            placeholder={`Folder (default ~/.claude-${newName.trim() ? slugPreview(newName) : '<name>'})`}
            spellCheck={false}
            className="flex-1 min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 font-mono text-[11px] outline-none focus:border-[var(--accent)]"
          />
          <button
            type="button"
            data-testid="claude-account-add"
            disabled={adding || !newName.trim()}
            onClick={() => void add()}
            className="inline-flex items-center gap-1 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-50 cursor-pointer shrink-0 whitespace-nowrap"
          >
            <Plus className="w-3.5 h-3.5" />
            {adding ? 'Adding…' : 'Add account'}
          </button>
        </div>
      </div>
    </div>
  );
};
