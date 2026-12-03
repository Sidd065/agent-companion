import React, { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Loader2, RefreshCw, WifiOff } from 'lucide-react';
import { useApp } from '../../state/appStore.js';
import { describeConnection } from '../../utils/connectionStatus.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import { connectionMenu } from '../../menus/miscMenus.js';

/**
 * Says so when the connection to the host on screen is down: what is happening, when the next attempt is, and
 * a way to try now. The dots in the title bar and sidebar only changed colour, which is easy to miss; a failed
 * action was often the first sign that anything was wrong.
 */
export const ConnectionBanner: React.FC = () => {
  const { activeHost, reconnectHost, setPairModalOpen, pushToast } = useApp();
  const [now, setNow] = useState(() => Date.now());
  const [backOnline, setBackOnline] = useState(false);
  const wasDown = useRef(false);
  const hostId = activeHost?.creds.id;

  const notice = activeHost
    ? describeConnection(
        {
          name: activeHost.creds.name,
          state: activeHost.state,
          error: activeHost.error,
          attempt: activeHost.attempt,
          retryAt: activeHost.retryAt,
          downSince: activeHost.downSince,
        },
        now,
      )
    : null;

  // Keep the countdown moving, and notice the end of the quiet first moment of connecting.
  const ticking = Boolean(activeHost && activeHost.state !== 'connected' && activeHost.state !== 'unpaired');
  useEffect(() => {
    if (!ticking) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, [ticking, hostId]);

  // A short "back" note, so the banner does not just vanish.
  useEffect(() => {
    wasDown.current = false;
    setBackOnline(false);
  }, [hostId]);
  useEffect(() => {
    if (notice && notice.tone !== 'info') {
      wasDown.current = true;
      setBackOnline(false);
      return;
    }
    if (!notice && wasDown.current && activeHost?.state === 'connected') {
      wasDown.current = false;
      setBackOnline(true);
      const t = setTimeout(() => setBackOnline(false), 2_500);
      return () => clearTimeout(t);
    }
  }, [notice, activeHost?.state]);

  if (!activeHost) return null;

  if (!notice) {
    if (!backOnline) return null;
    return (
      <div
        data-testid="connection-banner"
        data-state="back"
        className="flex items-center gap-2 border-b border-[var(--border)] bg-[var(--bg-surface)] px-4 py-1.5 text-xs text-[var(--success)]"
      >
        <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
        <span>Connected to {activeHost.creds.name} again.</span>
      </div>
    );
  }

  const color = notice.tone === 'error' ? 'var(--danger)' : notice.tone === 'warn' ? 'var(--warning)' : 'var(--text-secondary)';
  return (
    <div
      data-testid="connection-banner"
      data-state={activeHost.state}
      role="status"
      onContextMenu={(e) =>
        openContextMenu(
          e,
          connectionMenu({
            text: [notice.title, notice.detail].filter(Boolean).join(' '),
            canRetry: notice.canRetry,
            copied: (what) => pushToast({ text: `${what} copied`, level: 'info' }),
            retry: () => reconnectHost(activeHost.creds.id),
            manage: () => setPairModalOpen(true),
          }),
        )
      }
      className="flex items-center gap-2 border-b border-[var(--border)] bg-[var(--bg-surface)] px-4 py-1.5 text-xs"
    >
      {notice.tone === 'error' ? (
        <WifiOff className="h-3.5 w-3.5 shrink-0" style={{ color }} />
      ) : (
        <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" style={{ color }} />
      )}
      <span className="font-medium" style={{ color }}>
        {notice.title}
      </span>
      {notice.detail && <span className="min-w-0 truncate text-[var(--text-muted)]" title={notice.detail}>{notice.detail}</span>}
      {notice.canRetry && (
        <button
          type="button"
          data-testid="connection-retry-btn"
          onClick={() => reconnectHost(activeHost.creds.id)}
          className="ml-auto inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          <RefreshCw className="h-3 w-3" />
          Retry now
        </button>
      )}
    </div>
  );
};
