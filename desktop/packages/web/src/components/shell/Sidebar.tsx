import React, { useEffect, useMemo, useRef, useState } from 'react';
import { formatHostDisplayName } from '../../utils/multiHost.js';
import {
  Archive,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  FolderGit2,
  FolderPlus,
  GitBranch,
  Link2,
  Loader2,
  Pencil,
  PencilLine,
  Pin,
  Plus,
  RefreshCw,
  Search,
  Server,
  StickyNote,
  Trash2,
  X,
} from 'lucide-react';
import type { AgentProfile, SearchHit, SessionSummary } from '@agentc/protocol';
import { agentDriver, agentShortName } from '../../utils/agents.js';
import { threadKey, useApp } from '../../state/appStore.js';
import { draftStore, threadDraftKey, useDraftMarkers } from '../../state/draftStore.js';
import { useOpenTerminalAt, useRemoveProject, useThreadActions, type ProjectTarget } from '../../state/threadActions.js';
import { hostMenu, projectMenu, sidebarMenu, threadMenu } from '../../menus/sidebarMenus.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import { nextNoteSummary, plainInlineTitle } from '../../utils/sessionHelpers.js';
import { sharedMarker } from '../../utils/shareLinks.js';
import { CAP_DESKTOP } from '../../utils/remoteDesktop.js';
import {
  localMatch,
  matchCaption,
  rankThreads,
  stillAnswers,
  threadFromHit,
  tierSections,
  type RankedThread,
  type TaggedHit,
} from '../../utils/searchRank.js';

type RowSession = SessionSummary & { hostId: string; hostName: string };

function statusBadge(s: SessionSummary): { label: string; tone: string } | null {
  if (s.pendingPermissions > 0 || s.attention === 'permission') {
    return { label: 'Approval', tone: 'bg-amber-500/20 text-amber-300 border-amber-500/40' };
  }
  if (s.attention === 'question') {
    return { label: 'Question', tone: 'bg-sky-500/20 text-sky-300 border-sky-500/40' };
  }
  if (s.attention === 'plan') {
    return { label: 'Plan', tone: 'bg-violet-500/20 text-violet-300 border-violet-500/40' };
  }
  if ((s.proposalCount ?? 0) > 0) {
    // Someone with a share link wrote a message, and it waits for the owner to send it on.
    return { label: 'Message waiting', tone: 'bg-amber-500/20 text-amber-300 border-amber-500/40' };
  }
  if (s.state === 'running' || s.state === 'starting') {
    return { label: 'Working', tone: 'bg-blue-500/20 text-blue-300 border-blue-500/40' };
  }
  if (s.interrupted) {
    // Its work was cut off (a restart of the daemon, say) and nothing has started it again.
    return { label: 'Interrupted', tone: 'bg-amber-500/20 text-amber-300 border-amber-500/40' };
  }
  if (s.state === 'error') {
    return { label: 'Error', tone: 'bg-red-500/20 text-red-300 border-red-500/40' };
  }
  return null;
}

function agentShort(agent: string, agents?: readonly AgentProfile[]): string {
  switch (agentDriver(agents, agent)) {
    case 'claude': {
      // Another Claude account than the default one: its initial too ("CL·W" for Work).
      const account = agents?.find((a) => a.id === agent)?.account?.trim();
      return account ? `CL·${account[0].toUpperCase()}` : 'CL';
    }
    case 'agy':
      return 'AG';
    case 'codex':
      return 'CX';
    default:
      return agent.slice(0, 2).toUpperCase();
  }
}

export const Sidebar: React.FC = () => {
  const {
    hostList,
    allProjects,
    allSessions,
    activeHostId,
    setActiveHostId,
    activeSessionId,
    selectSession,
    openDraft,
    setAddProjectModalOpen,
    setPairModalOpen,
    sessionNotes,
    settings,
    callHost,
    pushToast,
    reconnectHost,
    openSettingsTab,
    openRightTab,
    renameSession,
    updateSettings,
    hostCan,
    openDesktop,
    hosts,
  } = useApp();
  const threadActions = useThreadActions();
  const openTerminalAt = useOpenTerminalAt();
  const copied = (what: string) => pushToast({ text: `${what} copied`, level: 'info' });

  // The row being renamed in place, if any.
  const [renaming, setRenaming] = useState<{ key: string; value: string } | null>(null);
  // Enter commits and the field then loses focus, which would commit again: the ref
  // lets the first commit claim the edit.
  const renamingRef = useRef(renaming);
  renamingRef.current = renaming;
  const renameInputRef = useRef<HTMLInputElement | null>(null);
  useEffect(() => {
    if (renaming) {
      renameInputRef.current?.focus();
      renameInputRef.current?.select();
    }
  }, [renaming?.key]); // eslint-disable-line react-hooks/exhaustive-deps

  const cancelRename = () => {
    renamingRef.current = null;
    setRenaming(null);
  };
  const commitRename = async (s: RowSession) => {
    const cur = renamingRef.current;
    cancelRename();
    if (!cur || cur.key !== threadKey(s.hostId, s.id)) return;
    const next = cur.value.trim();
    if (!next || next === plainInlineTitle(s.title)) return;
    await renameSession(s.hostId, s.id, next);
  };

  const [query, setQuery] = useState('');
  const [selectedHostFilter, setSelectedHostFilter] = useState<string>('all');
  const [selectedProjectFilter, setSelectedProjectFilter] = useState<string>('all');
  const removeProject = useRemoveProject();
  /** Removes a project after asking; when its threads were the ones shown, all are shown again. */
  const removeProjectHere = async (p: ProjectTarget, filtered: boolean) => {
    if ((await removeProject(p)) && filtered) setSelectedProjectFilter('all');
  };
  const [workingShelfOpen, setWorkingShelfOpen] = useState(true);
  const [settledOpen, setSettledOpen] = useState(false);
  const [collapsedProjectGroups, setCollapsedProjectGroups] = useState<Record<string, boolean>>({});
  // What the computers found, and the words they were asked for.
  const [remoteSearch, setRemoteSearch] = useState<{ query: string; hits: TaggedHit[] }>({ query: '', hits: [] });
  const [remoteSearching, setRemoteSearching] = useState(false);
  const remoteSearchSeqRef = useRef(0);

  // Full-text session search across all connected hosts whenever user types >= 2 chars
  useEffect(() => {
    const qTrim = query.trim();
    const targetHosts = hostList.filter(
      (h) => h.state === 'connected' && (selectedHostFilter === 'all' || h.creds.id === selectedHostFilter),
    );
    if (qTrim.length < 2 || targetHosts.length === 0) {
      remoteSearchSeqRef.current++;
      setRemoteSearch({ query: '', hits: [] });
      setRemoteSearching(false);
      return;
    }
    const seq = ++remoteSearchSeqRef.current;
    setRemoteSearching(true);
    const timer = setTimeout(() => {
      void Promise.allSettled(
        targetHosts.map(async (h) => {
          let projectIdParam = '';
          if (selectedProjectFilter !== 'all') {
            if (selectedProjectFilter.startsWith(`${h.creds.id}:`)) {
              projectIdParam = selectedProjectFilter.slice(h.creds.id.length + 1);
            } else if (!selectedProjectFilter.includes(':')) {
              projectIdParam = selectedProjectFilter;
            }
          }
          const hits = await callHost<SearchHit[]>(h.creds.id, 'search.query', {
            query: qTrim,
            ...(projectIdParam ? { projectId: projectIdParam } : {}),
            limit: 40,
          });
          return (Array.isArray(hits) ? hits : []).map((hit) => ({
            ...hit,
            hostId: h.creds.id,
            hostName: formatHostDisplayName(h, hostList),
          }));
        }),
      ).then((results) => {
        if (seq !== remoteSearchSeqRef.current) return;
        const hits: TaggedHit[] = [];
        for (const r of results) {
          if (r.status === 'fulfilled') hits.push(...r.value);
        }
        setRemoteSearch({ query: qTrim, hits });
        setRemoteSearching(false);
      });
    }, 180);
    return () => clearTimeout(timer);
  }, [query, hostList, selectedHostFilter, selectedProjectFilter, callHost]);

  // The threads of the shelves: the ones that are not archived, of the computer and the project picked.
  const filteredSessions = useMemo(() => {
    const out: RowSession[] = [];
    for (const s of allSessions) {
      if (s.archived) continue;
      if (selectedHostFilter !== 'all' && s.hostId !== selectedHostFilter) continue;
      if (selectedProjectFilter !== 'all' && `${s.hostId}:${s.projectId || ''}` !== selectedProjectFilter && s.projectId !== selectedProjectFilter) {
        continue;
      }
      out.push(s);
    }
    return out;
  }, [allSessions, selectedHostFilter, selectedProjectFilter]);

  // What a search found, the best first (utils/searchRank.ts). While something is typed, this list takes the
  // place of the shelves: a thread found by its name is to be at the top whether it is pinned, working or settled.
  const searchQuery = query.trim();
  const searchRows = useMemo(() => {
    if (!searchQuery) return [];
    // What the computers found for the words as they stood a moment ago is still good while more is typed
    // (or taken back); what they found for other words is not.
    const hits = stillAnswers(remoteSearch.query, searchQuery) ? remoteSearch.hits : [];
    return rankThreads<RowSession>({
      query: searchQuery,
      sessions: allSessions.filter((s) => selectedHostFilter === 'all' || s.hostId === selectedHostFilter),
      local: (s, terms) => {
        // An archived thread, and one of another project than the one picked, is shown only when the search on
        // its computer found it.
        if (s.archived) return null;
        if (selectedProjectFilter !== 'all' && `${s.hostId}:${s.projectId || ''}` !== selectedProjectFilter && s.projectId !== selectedProjectFilter) {
          return null;
        }
        return localMatch(terms, {
          title: s.title,
          note: sessionNotes[threadKey(s.hostId, s.id)]?.text,
          lastText: s.lastText,
          cwd: s.cwd,
          branch: s.branch,
          hostName: s.hostName,
          agent: s.agent,
        });
      },
      hits,
      fromHit: threadFromHit,
    });
  }, [allSessions, searchQuery, remoteSearch, selectedHostFilter, selectedProjectFilter, sessionNotes]);

  // Threads with a message that was begun and not sent come first, the one written in last at the top, whatever
  // shelf they would be on otherwise: begun on one device, they are found at once on another. The thread that
  // is open here stays where it is while it is written in (a list that jumps under a typing hand helps nobody);
  // it is listed here as soon as another thread is opened.
  const draftMarkers = useDraftMarkers();
  const { unsent, pinned, working, active, settled } = useMemo(() => {
    const unsentList: Array<{ s: RowSession; at: number }> = [];
    const pinnedList: RowSession[] = [];
    const workingList: RowSession[] = [];
    const activeList: RowSession[] = [];
    const settledList: RowSession[] = [];

    for (const s of filteredSessions) {
      const isOpen = s.hostId === activeHostId && s.id === activeSessionId;
      const draft = isOpen ? null : draftStore.unsentText(threadDraftKey(s.hostId, s.id));
      if (draft) {
        unsentList.push({ s, at: Math.max(draft.at, s.draftAt ?? 0) });
      } else if (s.pinned) {
        pinnedList.push(s);
      } else if (s.settled) {
        settledList.push(s);
      } else if (
        settings.showWorkingShelf &&
        (s.state === 'running' || s.state === 'starting') &&
        s.pendingPermissions === 0 &&
        !s.attention
      ) {
        workingList.push(s);
      } else {
        activeList.push(s);
      }
    }
    unsentList.sort((a, b) => b.at - a.at);
    return { unsent: unsentList.map((u) => u.s), pinned: pinnedList, working: workingList, active: activeList, settled: settledList };
    // (draftMarkers: changes when a thread gains or loses an unsent message.)
  }, [filteredSessions, settings.showWorkingShelf, activeHostId, activeSessionId, draftMarkers]);

  const groupedActive = useMemo(() => {
    if (!settings.groupByProject) return null;
    const groups = new Map<string, { key: string; label: string; rows: RowSession[] }>();
    for (const s of active) {
      const proj = allProjects.find((p) => p.hostId === s.hostId && p.id === s.projectId);
      const baseLabel = proj?.name || s.cwd.split('/').filter(Boolean).pop() || 'Other';
      const label = hostList.length > 1 ? `${baseLabel} · ${s.hostName}` : baseLabel;
      const key = `${s.hostId}:${proj?.id || baseLabel}`;
      const cur = groups.get(key) ?? { key, label, rows: [] };
      cur.rows.push(s);
      groups.set(key, cur);
    }
    return Array.from(groups.values());
  }, [settings.groupByProject, active, allProjects, hostList.length]);

  // The same actions as the right-click menu and the thread's header (state/threadActions.ts).
  const handleSettle = (s: RowSession, next: boolean) => threadActions.settle(s, next);
  const handlePin = (s: RowSession, next: boolean) => threadActions.pin(s, next);
  const handleArchive = (s: RowSession) => threadActions.archive(s, true);
  const handleDelete = (s: RowSession) => threadActions.remove(s);

  // match: what a search found in the thread, when the row is one of its results.
  const renderRow = (s: RowSession, match?: RankedThread<RowSession>) => {
    const isActive = s.hostId === activeHostId && s.id === activeSessionId;
    const badge = statusBadge(s);
    const proj = allProjects.find((p) => p.hostId === s.hostId && p.id === s.projectId);
    const rowKey = threadKey(s.hostId, s.id);
    const isRenaming = renaming?.key === rowKey;
    const hasDraft = !isActive && draftStore.hasContent(threadDraftKey(s.hostId, s.id));
    // The beginning of what was written, as the list of threads shows it.
    const draftText = hasDraft ? (draftStore.unsentText(threadDraftKey(s.hostId, s.id))?.text ?? '').replace(/\s+/g, ' ').trim().slice(0, 140) : '';
    return (
      <div
        key={`${s.hostId}:${s.id}`}
        data-testid={`thread-row-${s.id}`}
        onClick={() => {
          if (!isRenaming) selectSession(s.hostId, s.id);
        }}
        onContextMenu={(e) => {
          if (isRenaming) return; // the field being typed in keeps the editing menu
          openContextMenu(
            e,
            threadMenu({
              thread: s,
              isOpen: isActive,
              actions: threadActions,
              open: () => selectSession(s.hostId, s.id),
              rename: () => setRenaming({ key: rowKey, value: plainInlineTitle(s.title) }),
              copied,
            }),
          );
        }}
        className={`group relative mx-2 mb-1 px-2.5 py-2 rounded-lg cursor-pointer border transition-colors ${
          isActive
            ? 'bg-[var(--bg-elevated)] border-[var(--border-strong)]'
            : 'bg-transparent border-transparent hover:bg-[var(--bg-hover)]/60'
        }`}
      >
        <div className="flex items-center justify-between gap-1.5 mb-0.5">
          <div className="flex items-center gap-1.5 min-w-0">
            <span
              title={agentShortName(hosts[s.hostId]?.agents, s.agent)}
              className="shrink-0 text-[10px] font-mono font-semibold px-1 py-0.2 rounded bg-[var(--bg-surface)] border border-[var(--border)] text-[var(--text-secondary)]"
            >
              {agentShort(s.agent, hosts[s.hostId]?.agents)}
            </span>
            <span className="text-[11px] text-[var(--text-muted)] truncate">
              {proj?.name || s.cwd.split('/').filter(Boolean).pop() || s.hostName}
            </span>
            {hostList.length > 1 && (
              <span className="text-[10px] text-[var(--text-muted)] px-1 rounded bg-[var(--bg-base)]">
                {s.hostName}
              </span>
            )}
          </div>
          {badge && (
            <span
              data-testid="thread-status-badge"
              className={`shrink-0 text-[10px] font-medium px-1.5 py-0.5 rounded border ${badge.tone} flex items-center gap-1`}
            >
              {badge.label === 'Working' && <Loader2 className="w-2.5 h-2.5 animate-spin" />}
              {badge.label}
            </span>
          )}
        </div>

        {isRenaming ? (
          <input
            ref={renameInputRef}
            data-testid={`thread-rename-input-${s.id}`}
            value={renaming.value}
            onChange={(e) => setRenaming({ key: rowKey, value: e.target.value })}
            onClick={(e) => e.stopPropagation()}
            onKeyDown={(e) => {
              e.stopPropagation();
              // Enter or Escape while an input method is composing (Japanese, Hindi, ...) belongs to the composition.
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (e.key === 'Enter') void commitRename(s);
              else if (e.key === 'Escape') cancelRename();
            }}
            onBlur={() => void commitRename(s)}
            maxLength={200}
            className="w-full rounded border border-[var(--accent)] bg-[var(--bg-base)] px-1.5 py-0.5 text-[13px] font-medium text-[var(--text-primary)] outline-none"
          />
        ) : (
          <div
            className="text-[13px] font-medium text-[var(--text-primary)] truncate pr-10"
            onDoubleClick={(e) => {
              e.stopPropagation();
              setRenaming({ key: rowKey, value: plainInlineTitle(s.title) });
            }}
            title="Double-click to rename"
          >
            {plainInlineTitle(s.title) || 'Untitled session'}
          </div>
        )}

        {hasDraft && (
          <div
            data-testid={`thread-draft-marker-${s.id}`}
            className="flex items-center gap-1 mt-0.5 text-[10.5px] text-[var(--warning)]"
            title="This thread has a message you have not sent yet"
          >
            <PencilLine className="w-2.5 h-2.5 shrink-0" />
            <span className="truncate">{draftText ? `Unsent: ${draftText}` : 'Unsent message'}</span>
          </div>
        )}

        {match?.snippet && (
          <div
            data-testid={`sidebar-search-snippet-${s.id}`}
            className="flex items-start gap-1 mt-0.5 text-[11px] text-[var(--text-secondary)] bg-[var(--accent-soft)]/50 border-l-2 border-[var(--accent)] rounded-r px-1.5 py-0.5"
          >
            <Search className="w-2.5 h-2.5 shrink-0 mt-0.5 text-[var(--accent)]" />
            <span className="line-clamp-2 break-words min-w-0">
              {/* Who said it and when (or what else the words were found in), then the piece itself. */}
              {matchCaption(match) && <span className="text-[var(--text-muted)]">{matchCaption(match)}: </span>}
              {match.snippet}
            </span>
          </div>
        )}

        {nextNoteSummary(sessionNotes[threadKey(s.hostId, s.id)]?.text) && (
          <div className="flex items-center gap-1 mt-0.5 text-[10.5px] text-[var(--accent)] truncate">
            <StickyNote className="w-2.5 h-2.5 shrink-0" />
            <span className="truncate">{nextNoteSummary(sessionNotes[threadKey(s.hostId, s.id)]?.text)}</span>
          </div>
        )}

        <div className="flex items-center gap-2 mt-0.5 text-[11px] text-[var(--text-muted)]">
          {sharedMarker(s.shares, s.viewers) && (
            <span
              data-testid={`thread-shared-${s.id}`}
              title="A link shows this thread to someone who is not paired. Share… in its menu lists the links."
              className="inline-flex items-center gap-0.5 shrink-0 text-[var(--accent)]"
            >
              <Link2 className="w-3 h-3 shrink-0" />
              {sharedMarker(s.shares, s.viewers)}
            </span>
          )}
          {s.branch && (
            <span className="inline-flex items-center gap-0.5 truncate max-w-[130px]">
              <GitBranch className="w-3 h-3 shrink-0" />
              {s.branch}
            </span>
          )}
          {s.lastCheckpoint && (s.lastCheckpoint.totalAdd > 0 || s.lastCheckpoint.totalDel > 0) && (
            <span className="font-mono text-[10px]">
              <span className="text-[var(--success)]">+{s.lastCheckpoint.totalAdd}</span>{' '}
              <span className="text-[var(--danger)]">-{s.lastCheckpoint.totalDel}</span>
            </span>
          )}
        </div>

        {/* Hover quick actions */}
        <div
          className="hidden group-hover:flex group-focus-within:flex items-center gap-0.5 absolute right-2 top-1.5 bg-[var(--bg-elevated)] border border-[var(--border)] rounded-md p-0.5 shadow"
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            title="Rename"
            data-testid={`thread-rename-btn-${s.id}`}
            onClick={() => setRenaming({ key: rowKey, value: plainInlineTitle(s.title) })}
            className="p-1 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] cursor-pointer"
          >
            <Pencil className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            title={s.settled ? 'Move to Active' : 'Settle'}
            onClick={() => void handleSettle(s, !s.settled)}
            className="p-1 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] cursor-pointer"
          >
            <CheckCircle2 className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            title={s.pinned ? 'Unpin' : 'Pin'}
            onClick={() => void handlePin(s, !s.pinned)}
            className={`p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer ${s.pinned ? 'text-[var(--accent)]' : 'text-[var(--text-secondary)]'}`}
          >
            <Pin className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            title="Archive"
            onClick={() => void handleArchive(s)}
            className="p-1 rounded hover:bg-[var(--bg-hover)] text-[var(--text-secondary)] cursor-pointer"
          >
            <Archive className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            title="Delete"
            onClick={() => void handleDelete(s)}
            className="p-1 rounded hover:bg-[var(--bg-hover)] text-[var(--danger)] cursor-pointer"
          >
            <Trash2 className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>
    );
  };

  const selectedProjEntry =
    selectedProjectFilter !== 'all'
      ? allProjects.find((p) => `${p.hostId}:${p.id}` === selectedProjectFilter || p.id === selectedProjectFilter)
      : undefined;

  return (
    <aside
      data-testid="sidebar"
      style={{ width: settings.sidebarWidth || 276 }}
      className="shrink-0 h-full flex flex-col bg-[var(--bg-sidebar)] select-none"
      onContextMenu={(e) => {
        // A text field (search, a title being renamed) keeps the editing menu.
        if ((e.target as HTMLElement).closest('input, textarea')) return;
        openContextMenu(
          e,
          sidebarMenu({
            groupByProject: Boolean(settings.groupByProject),
            showWorkingShelf: Boolean(settings.showWorkingShelf),
            newThread: () => openDraft({ hostId: selectedHostFilter !== 'all' ? selectedHostFilter : activeHostId }),
            addProject: () => setAddProjectModalOpen(true),
            pairComputer: () => setPairModalOpen(true),
            toggleGroupByProject: () => updateSettings({ groupByProject: !settings.groupByProject }),
            toggleWorkingShelf: () => updateSettings({ showWorkingShelf: !settings.showWorkingShelf }),
            openArchive: () => openSettingsTab('archive'),
            openRecentlyDeleted: () => openSettingsTab('trash'),
          }),
        );
      }}
    >
      {/* Top actions: New Thread + Add Project */}
      <div className="p-2.5 space-y-2 border-b border-[var(--border)]">
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            data-testid="new-thread-btn"
            onClick={() =>
              openDraft({
                hostId: selectedProjEntry?.hostId || (selectedHostFilter !== 'all' ? selectedHostFilter : activeHostId),
                projectId: selectedProjEntry?.id,
                cwd: selectedProjEntry?.path,
              })
            }
            className="flex-1 flex items-center justify-center gap-1.5 py-1.5 px-2.5 rounded-lg bg-[var(--accent)] text-[var(--accent-fg)] font-medium text-xs hover:opacity-90 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New thread
          </button>
          <button
            type="button"
            data-testid="add-project-btn"
            onClick={() => setAddProjectModalOpen(true)}
            title="Add project"
            className="p-1.5 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          >
            <FolderPlus className="w-4 h-4" />
          </button>
        </div>

        {/* Search threads & all session text */}
        <div className="relative">
          <Search className="w-3.5 h-3.5 absolute left-2.5 top-2 text-[var(--text-muted)]" />
          <input
            type="text"
            data-testid="sidebar-search-input"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search threads & messages…"
            className="w-full pl-8 pr-7 py-1.5 text-xs rounded-md bg-[var(--bg-surface)] border border-[var(--border)] text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none focus:border-[var(--accent)]"
          />
          {remoteSearching ? (
            <Loader2 className="w-3.5 h-3.5 absolute right-2 top-2 animate-spin text-[var(--accent)]" />
          ) : query ? (
            <button
              type="button"
              aria-label="Clear search"
              onClick={() => setQuery('')}
              className="absolute right-1.5 top-1.5 p-0.5 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          ) : null}
        </div>

        {/* Multi-host selector chips */}
        {hostList.length > 0 && (
          <div className="flex items-center gap-1 overflow-x-auto pb-0.5">
            {hostList.length > 1 && (
              <button
                type="button"
                onClick={() => {
                  setSelectedHostFilter('all');
                  setSelectedProjectFilter('all');
                }}
                className={`shrink-0 px-2 py-0.5 rounded text-[11px] cursor-pointer ${
                  selectedHostFilter === 'all'
                    ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                All ({hostList.length})
              </button>
            )}
            {hostList.map((h) => (
              <button
                key={h.creds.id}
                type="button"
                data-testid={`host-chip-${h.creds.id}`}
                data-state={h.state}
                onClick={() => {
                  setSelectedHostFilter(selectedHostFilter === h.creds.id ? 'all' : h.creds.id);
                  setSelectedProjectFilter('all');
                  setActiveHostId(h.creds.id);
                }}
                onContextMenu={(e) =>
                  openContextMenu(
                    e,
                    hostMenu({
                      name: formatHostDisplayName(h, hostList),
                      connected: h.state === 'connected',
                      filtered: selectedHostFilter === h.creds.id,
                      several: hostList.length > 1,
                      url: h.creds.url,
                      newThread: () => openDraft({ hostId: h.creds.id }),
                      toggleFilter: () => {
                        setSelectedHostFilter(selectedHostFilter === h.creds.id ? 'all' : h.creds.id);
                        setSelectedProjectFilter('all');
                      },
                      reconnect: () => reconnectHost(h.creds.id),
                      openHealth: () => {
                        setActiveHostId(h.creds.id);
                        openSettingsTab('health');
                      },
                      openDesktop: hostCan(h.creds.id, CAP_DESKTOP) ? () => openDesktop(h.creds.id) : undefined,
                      manage: () => setPairModalOpen(true),
                      copied,
                    }),
                  )
                }
                className={`shrink-0 flex items-center gap-1 px-2 py-0.5 rounded text-[11px] cursor-pointer ${
                  selectedHostFilter === h.creds.id
                    ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                    : 'bg-[var(--bg-surface)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span
                  className={`w-1.5 h-1.5 rounded-full ${
                    h.state === 'connected'
                      ? 'bg-[var(--success)]'
                      : h.state === 'reconnecting' || h.state === 'connecting'
                        ? 'bg-[var(--warning)]'
                        : 'bg-[var(--danger)]'
                  }`}
                />
                {formatHostDisplayName(h, hostList)}
                {(h.state === 'error' || h.state === 'reconnecting') && (
                  <RefreshCw
                    className="w-2.5 h-2.5 ml-0.5 opacity-80 hover:opacity-100"
                    onClick={(e) => {
                      e.stopPropagation();
                      reconnectHost(h.creds.id);
                    }}
                  />
                )}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Projects rail */}
      {allProjects.length > 0 && (
        <div className="px-2 py-2 border-b border-[var(--border)] max-h-[168px] overflow-y-auto">
          <div className="flex items-center justify-between px-1.5 mb-1">
            <span className="text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              Projects
            </span>
            {selectedProjectFilter !== 'all' && (
              <button
                type="button"
                onClick={() => setSelectedProjectFilter('all')}
                className="text-[10px] text-[var(--accent)] hover:underline cursor-pointer"
              >
                Clear
              </button>
            )}
          </div>
          {allProjects.filter((p) => selectedHostFilter === 'all' || p.hostId === selectedHostFilter).map((p) => {
            const filterKey = `${p.hostId}:${p.id}`;
            const active = selectedProjectFilter === filterKey || selectedProjectFilter === p.id;
            return (
              <div
                key={filterKey}
                data-testid={`project-item-${p.name}`}
                onClick={() => {
                  setSelectedProjectFilter(active ? 'all' : filterKey);
                  if (!active && p.hostId !== activeHostId) {
                    setActiveHostId(p.hostId);
                  }
                }}
                onContextMenu={(e) =>
                  openContextMenu(
                    e,
                    projectMenu({
                      name: p.name,
                      path: p.path,
                      filtered: active,
                      newThread: () => openDraft({ hostId: p.hostId, projectId: p.id, cwd: p.path }),
                      toggleFilter: () => setSelectedProjectFilter(active ? 'all' : filterKey),
                      showInFiles: () => openRightTab({ id: 'files', kind: 'files', title: 'Files', filePath: p.path, hostId: p.hostId }),
                      openTerminal: () => void openTerminalAt(p.hostId, p.path),
                      remove: () => void removeProjectHere(p, active),
                      copied,
                    }),
                  )
                }
                className={`group flex items-center justify-between gap-1 px-2 py-1 rounded-md text-xs cursor-pointer ${
                  active ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <div className="flex items-center gap-1.5 min-w-0 flex-1">
                  <FolderGit2 className="w-3.5 h-3.5 shrink-0 opacity-75" />
                  <span className="truncate">{p.name}</span>
                  {hostList.length > 1 && (
                    <span className="shrink-0 rounded bg-[var(--bg-base)] px-1 py-0.2 text-[9.5px] text-[var(--text-muted)]">
                      {p.hostName}
                    </span>
                  )}
                </div>
                <button
                  type="button"
                  title={`New thread in ${p.name}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    openDraft({ hostId: p.hostId, projectId: p.id, cwd: p.path });
                  }}
                  className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-[var(--bg-elevated)] cursor-pointer shrink-0"
                >
                  <Plus className="w-3 h-3" />
                </button>
                <button
                  type="button"
                  data-testid={`project-remove-${p.name}`}
                  title={`Remove ${p.name} from projects…`}
                  aria-label={`Remove ${p.name} from projects`}
                  onClick={(e) => {
                    e.stopPropagation();
                    void removeProjectHere(p, active);
                  }}
                  className="opacity-0 group-hover:opacity-100 focus:opacity-100 p-0.5 rounded hover:bg-[var(--bg-elevated)] hover:text-[var(--danger)] cursor-pointer shrink-0"
                >
                  <X className="w-3 h-3" />
                </button>
              </div>
            );
          })}
        </div>
      )}

      {/* Threads inbox: Pinned -> Working shelf -> Active -> Settled */}
      <div className="flex-1 overflow-y-auto py-2">
        {hostList.length === 0 ? (
          <div className="px-4 py-8 text-center">
            <Server className="w-8 h-8 mx-auto mb-2 text-[var(--text-muted)]" />
            <div className="text-sm font-medium mb-1">No hosts paired yet</div>
            <p className="text-xs text-[var(--text-muted)] mb-3">
              Connect to your local agentc daemon or paste a link from <code className="font-mono">agentc pair</code>.
            </p>
            <button
              type="button"
              data-testid="sidebar-pair-cta"
              onClick={() => setPairModalOpen(true)}
              className="px-3 py-1.5 rounded-md bg-[var(--accent)] text-[var(--accent-fg)] text-xs font-medium cursor-pointer"
            >
              Pair a host
            </button>
          </div>
        ) : (
          searchQuery ? (
          <div data-testid="search-results">
            {searchRows.length === 0 ? (
              <div className="px-4 py-3 text-xs text-[var(--text-muted)]">
                {remoteSearching ? 'Searching…' : 'Nothing found'}
              </div>
            ) : (
              tierSections(searchRows).map((section) => (
                <div key={section.tier} className="mb-2" data-testid={`search-tier-${section.tier}`}>
                  <div className="px-3 mb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
                    {section.label} ({section.rows.length})
                  </div>
                  {section.rows.map((r) => renderRow(r.session, r))}
                </div>
              ))
            )}
          </div>
          ) : (
          <>
            {unsent.length > 0 && (
              <div className="mb-2" data-testid="unsent-shelf">
                <div className="px-3 mb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--warning)]">
                  Unsent ({unsent.length})
                </div>
                {unsent.map((s) => renderRow(s))}
              </div>
            )}

            {pinned.length > 0 && (
              <div className="mb-2">
                <div className="px-3 mb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
                  Pinned ({pinned.length})
                </div>
                {pinned.map((s) => renderRow(s))}
              </div>
            )}

            {working.length > 0 && (
              <div className="mb-2">
                <button
                  type="button"
                  onClick={() => setWorkingShelfOpen((v) => !v)}
                  className="w-full flex items-center gap-1 px-3 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--accent)] hover:bg-[var(--bg-hover)]/40 cursor-pointer"
                >
                  {workingShelfOpen ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                  Working ({working.length})
                </button>
                {workingShelfOpen && working.map((s) => renderRow(s))}
              </div>
            )}

            <div className="mb-2">
              <div className="px-3 mb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
                Active ({active.length})
              </div>
              {active.length === 0 ? (
                <div className="px-4 py-3 text-xs text-[var(--text-muted)]">No active threads</div>
              ) : groupedActive ? (
                <div className="space-y-1.5">
                  {groupedActive.map((grp) => {
                    const isCollapsed = Boolean(collapsedProjectGroups[grp.key]);
                    return (
                      <div key={grp.key}>
                        <button
                          type="button"
                          onClick={() =>
                            setCollapsedProjectGroups((prev) => ({ ...prev, [grp.key]: !isCollapsed }))
                          }
                          className="w-full flex items-center gap-1 px-3 py-0.5 text-[10.5px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                        >
                          {isCollapsed ? (
                            <ChevronRight className="w-3 h-3 shrink-0" />
                          ) : (
                            <ChevronDown className="w-3 h-3 shrink-0" />
                          )}
                          <FolderGit2 className="w-3 h-3 shrink-0 text-[var(--accent)]" />
                          <span className="truncate">{grp.label}</span>
                          <span className="text-[10px] text-[var(--text-muted)]">({grp.rows.length})</span>
                        </button>
                        {!isCollapsed && grp.rows.map((s) => renderRow(s))}
                      </div>
                    );
                  })}
                </div>
              ) : (
                active.map((s) => renderRow(s))
              )}
            </div>

            {settled.length > 0 && (
              <div className="mt-2 pt-2 border-t border-[var(--border)]">
                <button
                  type="button"
                  data-testid="settled-toggle-btn"
                  onClick={() => setSettledOpen((v) => !v)}
                  className="w-full flex items-center gap-1 px-3 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)] hover:text-[var(--text-secondary)] cursor-pointer"
                >
                  {settledOpen ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                  Settled ({settled.length})
                </button>
                {settledOpen && settled.map((s) => renderRow(s))}
              </div>
            )}
          </>
          )
        )}
      </div>

      {/* Bottom quick-bar matching T3 */}
      <div className="px-2.5 py-2 border-t border-[var(--border)] flex items-center justify-between text-xs text-[var(--text-secondary)]">
        {settings.advancedWorkbench && (
          <button
            type="button"
            data-testid="sidebar-git-btn"
            onClick={() => openRightTab({ id: 'git', kind: 'git', title: 'Source Control' })}
            className="flex items-center gap-1.5 px-2 py-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
            title="Source Control"
          >
            <GitBranch className="w-3.5 h-3.5" />
            <span>Git</span>
          </button>
        )}
        <button
          type="button"
          data-testid="sidebar-health-btn"
          onClick={() => openSettingsTab('health')}
          className="flex items-center gap-1.5 px-2 py-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
          title="Host Health & Diagnostics"
        >
          <Server className="w-3.5 h-3.5" />
          <span>Health</span>
        </button>
        <button
          type="button"
          onClick={() => openSettingsTab('archive')}
          className="flex items-center gap-1.5 px-2 py-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
          title="Archived Threads"
        >
          <Archive className="w-3.5 h-3.5" />
          <span>Archive</span>
        </button>
      </div>
    </aside>
  );
};
