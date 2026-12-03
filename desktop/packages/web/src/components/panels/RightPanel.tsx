import React, { useEffect, useRef, useState } from 'react';
import {
  Activity,
  FileCode2,
  FileDiff,
  FileText,
  GitBranch,
  GitPullRequest,
  Globe,
  Maximize2,
  MessageSquare,
  Minimize2,
  Plus,
  StickyNote,
  TerminalSquare,
  X,
} from 'lucide-react';
import { panelTabMenu } from '../../menus/fileMenus.js';
import { shortcutLabel } from '../../state/keybindings.js';
import { useApp, type RightTabKind } from '../../state/appStore.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import { isMacPlatform } from '../../utils/platform.js';
import { ActivityPanel } from './ActivityPanel.js';
import { ArtifactsPanel } from './ArtifactsPanel.js';
import { BrowserPanel } from './BrowserPanel.js';
import { DiffPanel } from './DiffPanel.js';
import { FilesPanel } from './FilesPanel.js';
import { NotesPanel } from './NotesPanel.js';
import { PullRequestPanel } from './PullRequestPanel.js';
import { SideChatPanel } from './SideChatPanel.js';
import { SourceControlPanel } from './SourceControlPanel.js';
import { TerminalPanel } from './TerminalPanel.js';

/** Tabs that belong to the developer workbench (Settings → General → Advanced). */
const WORKBENCH_TABS = new Set<RightTabKind>(['git', 'pr', 'browser']);

const TAB_CHOICES: Array<{ kind: RightTabKind; title: string; icon: React.FC<{ className?: string }> }> = [
  { kind: 'diff', title: 'Diff', icon: FileDiff },
  { kind: 'files', title: 'Files', icon: FileCode2 },
  { kind: 'git', title: 'Source Control', icon: GitBranch },
  { kind: 'pr', title: 'Pull Requests', icon: GitPullRequest },
  { kind: 'notes', title: 'Notes', icon: StickyNote },
  { kind: 'side', title: 'Side Chat', icon: MessageSquare },
  { kind: 'artifacts', title: 'Artifacts', icon: FileText },
  { kind: 'activity', title: 'Activity', icon: Activity },
  { kind: 'terminal', title: 'Terminal', icon: TerminalSquare },
  { kind: 'browser', title: 'Preview', icon: Globe },
];

export const RightPanel: React.FC<{ widthPx: number }> = ({ widthPx }) => {
  const {
    rightTabs,
    activeRightTabId,
    setActiveRightTabId,
    openRightTab,
    closeRightTab,
    reopenClosedTab,
    hasClosedTab,
    setRightPanelOpen,
    rightPanelMaximized,
    setRightPanelMaximized,
    settings,
  } = useApp();
  const tabChoices = TAB_CHOICES.filter((ch) => settings.advancedWorkbench || !WORKBENCH_TABS.has(ch.kind));

  const [pickerOpen, setPickerOpen] = useState(false);
  const pickerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!pickerOpen) return;
    const onDocMouseDown = (e: MouseEvent) => {
      if (pickerRef.current && !pickerRef.current.contains(e.target as Node)) {
        setPickerOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPickerOpen(false);
    };
    document.addEventListener('mousedown', onDocMouseDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDocMouseDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [pickerOpen]);

  const activeTab = rightTabs.find((t) => t.id === activeRightTabId) ?? rightTabs[0] ?? null;

  return (
    <div
      data-testid="right-panel"
      style={rightPanelMaximized ? undefined : { width: widthPx }}
      className={`flex flex-col min-h-0 min-w-0 border-l border-[var(--border)] bg-[var(--bg-base)] ${
        rightPanelMaximized ? 'flex-1' : 'shrink-0'
      }`}
    >
      {/* Multi-Tab Bar — keep + picker OUTSIDE overflow-x-auto so top-full popover is never clipped! */}
      <div className="flex items-center justify-between gap-1 border-b border-[var(--border)] bg-[var(--bg-sidebar)] px-2 py-1">
        <div className="flex items-center gap-1 min-w-0 flex-1">
          <div className="flex items-center gap-1 overflow-x-auto min-w-0 py-0.5">
            {rightTabs.map((t) => {
              const active = t.id === activeTab?.id;
              const meta = TAB_CHOICES.find((c) => c.kind === t.kind);
              const Icon = meta?.icon ?? FileDiff;
              return (
                <div
                  key={t.id}
                  data-testid="right-panel-tab"
                  onContextMenu={(e) =>
                    openContextMenu(
                      e,
                      panelTabMenu({
                        title: t.title,
                        count: rightTabs.length,
                        canReopen: hasClosedTab(),
                        maximized: rightPanelMaximized,
                        mac: isMacPlatform(),
                        close: () => closeRightTab(t.id),
                        closeOthers: () => rightTabs.filter((o) => o.id !== t.id).forEach((o) => closeRightTab(o.id)),
                        closeAll: () => rightTabs.forEach((o) => closeRightTab(o.id)),
                        reopen: reopenClosedTab,
                        toggleMaximized: () => setRightPanelMaximized((v) => !v),
                      }),
                    )
                  }
                  className={`group inline-flex items-center gap-1.5 rounded-lg px-2 py-1 text-xs shrink-0 ${
                    active
                      ? 'bg-[var(--bg-surface)] text-[var(--text-primary)] font-medium border border-[var(--border)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => setActiveRightTabId(t.id)}
                    className="inline-flex items-center gap-1.5 cursor-pointer"
                  >
                    <Icon className="w-3.5 h-3.5 text-[var(--accent)]" />
                    <span className="max-w-[116px] truncate">{t.title}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => closeRightTab(t.id)}
                    title={`Close tab (${shortcutLabel(settings.keybindings, 'closeTab')})`}
                    className="opacity-60 group-hover:opacity-100 focus:opacity-100 hover:text-[var(--danger)] cursor-pointer"
                  >
                    <X className="w-3 h-3" />
                  </button>
                </div>
              );
            })}
          </div>

          {/* + Tab Picker positioned outside the scroll container so dropdown renders freely */}
          <div className="relative shrink-0" ref={pickerRef}>
            <button
              type="button"
              data-testid="right-panel-add-tab"
              onClick={() => setPickerOpen((v) => !v)}
              title="Open panel tab"
              className={`rounded-md p-1 transition cursor-pointer ${
                pickerOpen
                  ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <Plus className="w-3.5 h-3.5" />
            </button>
            {pickerOpen && (
              <div
                data-testid="right-panel-tab-menu"
                className="absolute right-0 sm:left-0 sm:right-auto top-full mt-1.5 z-50 w-48 rounded-xl border border-[var(--border-strong)] bg-[var(--bg-surface)] p-1 shadow-2xl"
              >
                {tabChoices.map((ch) => {
                  const Icon = ch.icon;
                  return (
                    <button
                      key={ch.kind}
                      type="button"
                      data-testid="right-panel-tab-choice"
                      onClick={() => {
                        setPickerOpen(false);
                        openRightTab({
                          ...(ch.kind === 'terminal' ? {} : { id: ch.kind }),
                          kind: ch.kind,
                          title: ch.title,
                        });
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      <Icon className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                      <span>{ch.title}</span>
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        </div>

        <div className="flex items-center gap-0.5 shrink-0">
          <button
            type="button"
            onClick={() => setRightPanelMaximized((v) => !v)}
            title={rightPanelMaximized ? 'Restore split' : 'Maximize panel'}
            className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            {rightPanelMaximized ? <Minimize2 className="w-3.5 h-3.5" /> : <Maximize2 className="w-3.5 h-3.5" />}
          </button>
          <button
            type="button"
            onClick={() => {
              setRightPanelMaximized(false);
              setRightPanelOpen(false);
            }}
            title="Close panel"
            className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* Active Tab Content */}
      <div className="flex-1 flex flex-col min-h-0 min-w-0">
        {!activeTab ? (
          <div className="flex-1 flex flex-col items-center justify-center gap-3 p-6 text-xs text-[var(--text-muted)]">
            <div>Choose a workbench panel:</div>
            <div className="flex flex-wrap justify-center gap-1.5 max-w-xs">
              {tabChoices.map((ch) => (
                <button
                  key={ch.kind}
                  type="button"
                  onClick={() =>
                    openRightTab({
                      ...(ch.kind === 'terminal' ? {} : { id: ch.kind }),
                      kind: ch.kind,
                      title: ch.title,
                    })
                  }
                  className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-xs hover:bg-[var(--bg-hover)] cursor-pointer"
                >
                  {ch.title}
                </button>
              ))}
            </div>
          </div>
        ) : activeTab.kind === 'diff' ? (
          <DiffPanel tab={activeTab} />
        ) : activeTab.kind === 'files' ? (
          <FilesPanel tab={activeTab} />
        ) : activeTab.kind === 'notes' ? (
          <NotesPanel />
        ) : activeTab.kind === 'side' ? (
          <SideChatPanel />
        ) : activeTab.kind === 'artifacts' ? (
          <ArtifactsPanel tab={activeTab} />
        ) : activeTab.kind === 'activity' ? (
          <ActivityPanel tab={activeTab} />
        ) : activeTab.kind === 'pr' ? (
          <PullRequestPanel />
        ) : activeTab.kind === 'git' ? (
          <SourceControlPanel />
        ) : activeTab.kind === 'terminal' ? (
          <TerminalPanel tab={activeTab} initialTermId={activeTab.termId} />
        ) : (
          <BrowserPanel tab={activeTab} />
        )}
      </div>
    </div>
  );
};
