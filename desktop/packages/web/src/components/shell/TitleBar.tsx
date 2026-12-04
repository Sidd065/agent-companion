import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  Clock,
  Command,
  GitBranch,
  Info,
  PanelLeft,
  PanelRight,
  Pencil,
  Plus,
  Server,
  Settings,
  StickyNote,
  TerminalSquare,
  Monitor,
} from 'lucide-react';
import { threadMenu } from '../../menus/sidebarMenus.js';
import { CAP_DESKTOP } from '../../utils/remoteDesktop.js';
import { useApp } from '../../state/appStore.js';
import { shortcutLabel } from '../../state/keybindings.js';
import { isMacPlatform, windowButtonsRoom } from '../../utils/platform.js';
import { useThreadActions } from '../../state/threadActions.js';
import { copyEntry, openContextMenu } from '../../utils/contextMenu.js';
import { UpdatePill } from './UpdateControl.js';
import { formatHostDisplayName } from '../../utils/multiHost.js';
import { plainInlineTitle } from '../../utils/sessionHelpers.js';

/**
 * The open thread's title. Double-click it, press F2, or use the pencil to rename it in place:
 * Enter saves, Escape cancels.
 */
const ThreadTitle: React.FC<{ hostId: string; sessionId: string; title: string }> = ({
  hostId,
  sessionId,
  title,
}) => {
  const { renameSession, activeSession, pushToast } = useApp();
  const threadActions = useThreadActions();
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState('');
  const settledRef = useRef(false);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const shown = plainInlineTitle(title) || 'Untitled session';

  const begin = useCallback(() => {
    settledRef.current = false;
    setValue(plainInlineTitle(title));
    setEditing(true);
  }, [title]);

  useEffect(() => {
    window.addEventListener('agentc:rename-thread', begin);
    return () => window.removeEventListener('agentc:rename-thread', begin);
  }, [begin]);

  useEffect(() => {
    if (editing) {
      inputRef.current?.focus();
      inputRef.current?.select();
    }
  }, [editing]);

  // Switching to another thread abandons a rename in progress.
  useEffect(() => {
    settledRef.current = true;
    setEditing(false);
  }, [hostId, sessionId]);

  const finish = (save: boolean) => {
    if (settledRef.current) return;
    settledRef.current = true;
    setEditing(false);
    const next = value.trim();
    if (save && next && next !== plainInlineTitle(title)) void renameSession(hostId, sessionId, next);
  };

  if (editing) {
    return (
      <input
        ref={inputRef}
        data-testid="titlebar-rename-input"
        value={value}
        maxLength={200}
        onChange={(e) => setValue(e.target.value)}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === 'Enter') finish(true);
          else if (e.key === 'Escape') finish(false);
        }}
        onBlur={() => finish(true)}
        className="w-[340px] max-w-[40vw] rounded border border-[var(--accent)] bg-[var(--bg-base)] px-1.5 py-0.5 text-xs font-medium text-[var(--text-primary)] outline-none"
      />
    );
  }

  return (
    <span className="group/title inline-flex items-center gap-1 min-w-0">
      <span
        data-testid="titlebar-thread-title"
        onDoubleClick={begin}
        onContextMenu={(e) => {
          if (!activeSession || activeSession.id !== sessionId) return;
          openContextMenu(
            e,
            threadMenu({
              thread: { ...activeSession, hostId },
              isOpen: true,
              actions: threadActions,
              open: () => {},
              rename: begin,
              copied: (what) => pushToast({ text: `${what} copied`, level: 'info' }),
            }),
          );
        }}
        title="Double-click to rename (F2)"
        className="font-medium text-[var(--text-primary)] truncate max-w-[340px]"
      >
        / {shown}
      </span>
      <button
        type="button"
        data-testid="titlebar-rename-btn"
        onClick={begin}
        title="Rename thread (F2)"
        className="opacity-0 group-hover/title:opacity-100 focus:opacity-100 p-0.5 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
      >
        <Pencil className="w-3 h-3" />
      </button>
    </span>
  );
};

export const TitleBar: React.FC = () => {
  const {
    hostList,
    activeHost,
    setActiveHostId,
    activeSession,
    activeDetail,
    viewMode,
    setViewMode,
    hostCan,
    openDesktop,
    closeDesktop,
    sidebarOpen,
    setSidebarOpen,
    infoCardOpen,
    setInfoCardOpen,
    terminalDrawerOpen,
    setTerminalDrawerOpen,
    rightPanelOpen,
    setRightPanelOpen,
    rightTabs,
    openRightTab,
    setCommandPaletteOpen,
    setPairModalOpen,
    openSettingsTab,
    pushToast,
    settings,
  } = useApp();
  // The shortcuts as they are on this computer, and as the user has set them.
  const keys = (id: string) => shortcutLabel(settings.keybindings, id);

  const [fullScreen, setFullScreen] = useState(false);
  useEffect(() => window.agentcDesktop?.onFullScreenChange?.(setFullScreen), []);

  const projectName = activeHost?.projects.find((p) => p.id === activeSession?.projectId)?.name;

  return (
    <header
      className="app-drag h-[38px] shrink-0 flex items-center justify-between px-3 border-b border-[var(--border)] bg-[var(--bg-sidebar)] select-none"
      // Room for the window's own buttons, which sit on top of this bar: three on the right on Linux, the
      // three coloured ones on the left on a Mac (gone in full screen).
      style={windowButtonsRoom(Boolean(window.agentcDesktop), isMacPlatform(), fullScreen)}
    >
      <div className="app-no-drag flex items-center gap-1.5 min-w-0 flex-1 mr-2 overflow-hidden">
        <button
          type="button"
          data-testid="toggle-sidebar-btn"
          title={`Toggle Sidebar (${keys('toggleSidebar')})`}
          onClick={() => setSidebarOpen((v) => !v)}
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${sidebarOpen ? 'text-[var(--text-primary)]' : 'text-[var(--text-muted)]'}`}
        >
          <PanelLeft className="w-4 h-4" />
        </button>

        <div className="flex items-center gap-1.5 text-xs text-[var(--text-secondary)] truncate ml-1">
          {activeHost &&
            (hostList.length > 1 ? (
              <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--bg-surface)] border border-[var(--border)] text-[11px]">
                <span
                  className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                    activeHost.state === 'connected'
                      ? 'bg-[var(--success)]'
                      : activeHost.state === 'reconnecting' || activeHost.state === 'connecting'
                        ? 'bg-[var(--warning)]'
                        : 'bg-[var(--danger)]'
                  }`}
                />
                <select
                  data-testid="titlebar-host-select"
                  value={activeHost.creds.id}
                  onChange={(e) => setActiveHostId(e.target.value)}
                  className="bg-transparent text-[11px] text-[var(--text-primary)] outline-none cursor-pointer"
                >
                  {hostList.map((h) => (
                    <option key={h.creds.id} value={h.creds.id}>
                      {formatHostDisplayName(h, hostList)}
                    </option>
                  ))}
                </select>
              </span>
            ) : (
              <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--bg-surface)] border border-[var(--border)] text-[11px]">
                <span
                  className={`w-1.5 h-1.5 rounded-full ${
                    activeHost.state === 'connected'
                      ? 'bg-[var(--success)]'
                      : activeHost.state === 'reconnecting' || activeHost.state === 'connecting'
                        ? 'bg-[var(--warning)]'
                        : 'bg-[var(--danger)]'
                  }`}
                />
                {activeHost.creds.name}
              </span>
            ))}
          {viewMode === 'thread' && activeSession && (
            <>
              {projectName && <span className="text-[var(--text-muted)]">/ {projectName}</span>}
              <ThreadTitle
                hostId={activeHost?.creds.id ?? ''}
                sessionId={activeSession.id}
                title={activeSession.title || ''}
              />
              {(activeSession.branch || activeDetail?.branch) && (
                <span
                  onContextMenu={(e) =>
                    openContextMenu(e, [
                      copyEntry('Copy branch name', activeSession.branch || activeDetail?.branch, () =>
                        pushToast({ text: 'Branch name copied', level: 'info' }),
                      ),
                    ])
                  }
                  className="inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)] bg-[var(--bg-surface)] px-1.5 py-0.5 rounded border border-[var(--border)]"
                >
                  <GitBranch className="w-3 h-3" />
                  {activeSession.branch || activeDetail?.branch}
                </span>
              )}
            </>
          )}
          {viewMode === 'draft' && <span className="text-[var(--text-muted)]">/ New thread</span>}
          {viewMode === 'usage' && <span className="font-medium text-[var(--text-primary)]">/ Usage & Cost</span>}
          {viewMode === 'schedules' && <span className="font-medium text-[var(--text-primary)]">/ Scheduled Tasks</span>}
          {viewMode === 'desktop' && <span className="font-medium text-[var(--text-primary)]">/ Desktop</span>}
        </div>
      </div>

      <div className="app-no-drag flex items-center gap-1 shrink-0">
        <UpdatePill />
        <button
          type="button"
          data-testid="command-palette-btn"
          onClick={() => setCommandPaletteOpen(true)}
          className="flex items-center gap-1.5 px-2.5 py-1 rounded-md border border-[var(--border)] bg-[var(--bg-surface)] text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer mr-1"
          title={`Command Palette (${keys('commandPalette')})`}
        >
          <Command className="w-3.5 h-3.5" />
          <span className="hidden sm:inline">Search</span>
          <kbd className="text-[10px] text-[var(--text-muted)] bg-[var(--bg-elevated)] px-1 rounded">{keys('commandPalette')}</kbd>
        </button>

        <button
          type="button"
          data-testid="pair-host-btn"
          onClick={() => setPairModalOpen(true)}
          title="Hosts & Pairing"
          className="p-1.5 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] cursor-pointer flex items-center gap-1 text-xs"
        >
          <Server className="w-3.5 h-3.5" />
          <Plus className="w-3 h-3 -ml-0.5" />
        </button>

        <button
          type="button"
          data-testid="usage-view-btn"
          onClick={() => setViewMode(viewMode === 'usage' ? (activeSession ? 'thread' : 'draft') : 'usage')}
          title={`Usage & Cost Dashboard (${keys('openUsage')})`}
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${viewMode === 'usage' ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
        >
          <Activity className="w-4 h-4" />
        </button>

        <button
          type="button"
          data-testid="schedules-view-btn"
          onClick={() => setViewMode(viewMode === 'schedules' ? (activeSession ? 'thread' : 'draft') : 'schedules')}
          title="Scheduled Tasks"
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${viewMode === 'schedules' ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
        >
          <Clock className="w-4 h-4" />
        </button>

        {activeHost && hostCan(activeHost.creds.id, CAP_DESKTOP) && (
          <button
            type="button"
            data-testid="desktop-view-btn"
            onClick={() => (viewMode === 'desktop' ? closeDesktop() : openDesktop(activeHost.creds.id))}
            title={`The desktop of ${activeHost.creds.name}: look at its screen and use it`}
            className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${viewMode === 'desktop' ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
          >
            <Monitor className="w-4 h-4" />
          </button>
        )}

        <div className="w-px h-4 bg-[var(--border)] mx-1" />

        {activeSession && (
          <button
            type="button"
            data-testid="open-notes-btn"
            title={`Session Notes (${keys('openSessionNotes')})`}
            onClick={() => openRightTab({ id: 'notes', kind: 'notes', title: 'Notes' })}
            className="p-1.5 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] hover:text-[var(--accent)] cursor-pointer"
          >
            <StickyNote className="w-4 h-4" />
          </button>
        )}

        <button
          type="button"
          data-testid="toggle-info-card-btn"
          title="Toggle Thread Info Card"
          onClick={() => setInfoCardOpen((v) => !v)}
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${infoCardOpen ? 'text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
        >
          <Info className="w-4 h-4" />
        </button>

        <button
          type="button"
          data-testid="toggle-terminal-btn"
          title={`Toggle Terminal Drawer (${keys('toggleTerminal')})`}
          onClick={() => setTerminalDrawerOpen((v) => !v)}
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${terminalDrawerOpen ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
        >
          <TerminalSquare className="w-4 h-4" />
        </button>

        <button
          type="button"
          data-testid="toggle-right-panel-btn"
          title={`Toggle Right Panel (${keys('toggleRightPanel')})`}
          onClick={() => {
            if (!rightPanelOpen && rightTabs.length === 0) {
              openRightTab({ id: 'diff', kind: 'diff', title: 'Diff', diffScope: 'uncommitted' });
            } else {
              setRightPanelOpen((v) => !v);
            }
          }}
          className={`p-1.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${rightPanelOpen ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
        >
          <PanelRight className="w-4 h-4" />
        </button>

        <button
          type="button"
          data-testid="open-settings-btn"
          title={`Settings (${keys('openSettings')})`}
          onClick={() => openSettingsTab('general')}
          className="p-1.5 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] cursor-pointer"
        >
          <Settings className="w-4 h-4" />
        </button>
      </div>
    </header>
  );
};
