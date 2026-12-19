import { useMemo } from 'react';
import type { SessionSummary, TerminalInfo } from '@agentc/protocol';
import { confirmAction } from '../components/shell/ConfirmDialog.js';
import { plainInlineTitle } from '../utils/sessionHelpers.js';
import { CAP_SHARE } from '../utils/shareLinks.js';
import { CAP_TRASH, deleteQuestion } from '../utils/trash.js';
import { threadKey, useApp } from './appStore.js';

/** A thread and the computer it lives on: what every thread action needs. */
export type ThreadTarget = SessionSummary & { hostId: string };

/**
 * What can be done with a thread, in one place. The sidebar's buttons, the right-click menus and the thread's
 * own header all do the same thing the same way: same wording, same "Undo", same question before deleting.
 */
export function useThreadActions() {
  const {
    callHost,
    pushToast,
    selectSession,
    openDraft,
    exportSession,
    openRightTab,
    upsertHostTerminal,
    refreshHostTerminals,
    setInfoCardOpen,
    setShareFor,
    hostCan,
    hostList,
    sessionNotes,
    settleThreadText,
  } = useApp();

  return useMemo(() => {
    const name = (s: ThreadTarget) => plainInlineTitle(s.title) || 'Untitled session';
    const fail = (what: string) => (err: unknown) => pushToast({ text: `${what}: ${(err as Error).message}`, level: 'error' });

    /** A switch on the thread that can be taken back from the toast. */
    const toggle = async (s: ThreadTarget, method: string, field: string, next: boolean, said: string) => {
      try {
        await callHost(s.hostId, method, { id: s.id, [field]: next });
        pushToast({
          text: said,
          level: 'info',
          undoLabel: 'Undo',
          onUndo: () => {
            void callHost(s.hostId, method, { id: s.id, [field]: !next });
          },
        });
      } catch (err) {
        pushToast({ text: (err as Error).message, level: 'error' });
      }
    };

    return {
      pin: (s: ThreadTarget, next: boolean) => toggle(s, 'session.pin', 'pinned', next, next ? 'Pinned thread' : 'Unpinned thread'),
      settle: (s: ThreadTarget, next: boolean) =>
        toggle(s, 'session.settle', 'settled', next, next ? `Settled "${name(s)}"` : `Moved "${name(s)}" to Active`),
      archive: (s: ThreadTarget, next: boolean) =>
        toggle(s, 'session.archive', 'archived', next, next ? `Archived "${name(s)}"` : `Restored "${name(s)}"`),

      /**
       * Asks first, saying what goes with the thread: the links to it, and its notes. Where the thread's computer
       * keeps deleted threads, the toast can take it back.
       */
      remove: async (s: ThreadTarget) => {
        const trash = hostCan(s.hostId, CAP_TRASH);
        // The notes as this app shows them: kept by the computer, or by this app for an older daemon.
        const note = sessionNotes[threadKey(s.hostId, s.id)]?.text ?? s.note ?? '';
        const host = hostList.length > 1 ? hostList.find((h) => h.creds.id === s.hostId)?.creds.name : undefined;
        const q = deleteQuestion({ title: name(s), note, shares: s.shares, viewers: s.viewers }, { trash, host });
        const ok = await confirmAction({ title: 'Delete Thread', message: q.message, warnings: q.warnings, confirmLabel: 'Delete' });
        if (!ok) return;
        try {
          // What was just typed in it goes with it to the trash. (Not for long, if the computer doesn't answer.)
          if (trash) await Promise.race([settleThreadText(s.hostId, s.id), new Promise((r) => setTimeout(r, 3000))]);
          await callHost(s.hostId, 'session.delete', { id: s.id });
          if (!trash) {
            pushToast({ text: 'Thread deleted', level: 'info' });
            return;
          }
          pushToast({
            text: `Deleted "${name(s)}"`,
            level: 'info',
            undoLabel: 'Undo',
            onUndo: () => {
              callHost(s.hostId, 'trash.restore', { id: s.id }).then(
                () => pushToast({ text: `Restored "${name(s)}"`, level: 'success' }),
                fail('Could not restore the thread'),
              );
            },
          });
        } catch (err) {
          pushToast({ text: (err as Error).message, level: 'error' });
        }
      },

      /** Out of the way until then; it comes back by itself, or sooner when it needs you. */
      snooze: async (s: ThreadTarget, ms: number, said: string) => {
        try {
          await callHost(s.hostId, 'session.snooze', { id: s.id, until: Date.now() + ms });
          pushToast({ text: said, level: 'info' });
        } catch (err) {
          fail('Could not snooze the thread')(err);
        }
      },

      /** A new thread that starts as a copy of this one, up to `itemId` when given. */
      fork: async (s: ThreadTarget, itemId?: string) => {
        try {
          const res = await callHost<{ session?: SessionSummary }>(s.hostId, 'session.fork', itemId ? { id: s.id, itemId } : { id: s.id });
          if (res?.session) {
            selectSession(s.hostId, res.session.id);
            pushToast({ text: `Forked "${name(s)}"`, level: 'success' });
          }
        } catch (err) {
          fail('Fork failed')(err);
        }
      },

      compact: async (s: ThreadTarget) => {
        try {
          await callHost(s.hostId, 'session.compact', { id: s.id });
          pushToast({ text: 'Asked the agent to compact its context', level: 'info' });
        } catch (err) {
          fail('Could not compact')(err);
        }
      },

      /** The same conversation in the agent's own program, in a terminal tab. */
      continueInTerminal: async (s: ThreadTarget) => {
        try {
          const term = await callHost<TerminalInfo>(s.hostId, 'session.openInTerminal', { id: s.id, cols: 100, rows: 28 });
          if (!term?.id) return;
          upsertHostTerminal(s.hostId, term);
          void refreshHostTerminals(s.hostId);
          openRightTab({ id: `term-${term.id}`, kind: 'terminal', title: term.name || `CLI: ${s.agent}`, termId: term.id, hostId: s.hostId });
        } catch (err) {
          fail('Could not open the terminal')(err);
        }
      },

      exportMarkdown: (s: ThreadTarget) => exportSession(s.hostId, s.id, s.title || ''),

      /** The hand-off dialog belongs to the thread's header: open the thread, the header, then the dialog. */
      handOff: (s: ThreadTarget) => {
        selectSession(s.hostId, s.id);
        setInfoCardOpen(true);
        setTimeout(() => window.dispatchEvent(new CustomEvent('agentc:handoff-thread', { detail: { hostId: s.hostId, id: s.id } })), 60);
      },

      /** Whether the thread's computer can make share links (a daemon from before them cannot). */
      canShare: (s: ThreadTarget) => hostCan(s.hostId, CAP_SHARE),
      /** The dialog that makes and lists the links which show the thread to someone who is not paired. */
      share: (s: ThreadTarget) => setShareFor({ hostId: s.hostId, sessionId: s.id }),

      newThreadInFolder: (s: ThreadTarget) => openDraft({ hostId: s.hostId, projectId: s.projectId, cwd: s.cwd }),

      showFolder: (s: ThreadTarget) => {
        if (!s.cwd) return;
        openRightTab({ id: 'files', kind: 'files', title: 'Files', filePath: s.cwd, hostId: s.hostId });
      },
    };
  }, [callHost, pushToast, selectSession, openDraft, exportSession, openRightTab, upsertHostTerminal, refreshHostTerminals, setInfoCardOpen, setShareFor, hostCan, hostList, sessionNotes, settleThreadText]);
}

export type ThreadActions = ReturnType<typeof useThreadActions>;

/** Opening a shell in a folder on one of the computers, as a tab of the side panel. */
export function useOpenTerminalAt() {
  const { callHost, pushToast, upsertHostTerminal, openRightTab } = useApp();
  return useMemo(
    () => async (hostId: string, cwd: string) => {
      if (!hostId || !cwd) return;
      try {
        const base = cwd.split('/').filter(Boolean).pop() || 'home';
        const term = await callHost<TerminalInfo>(hostId, 'term.create', {
          kind: 'shell',
          cwd,
          name: `shell · ${base}`,
          cols: 100,
          rows: 26,
          sessionId: '',
          remainOnExit: true,
        });
        if (!term?.id) return;
        upsertHostTerminal(hostId, term);
        openRightTab({ id: `term-${term.id}`, kind: 'terminal', title: term.name || `shell · ${base}`, termId: term.id, hostId });
      } catch (err) {
        pushToast({ text: `Could not open a terminal: ${(err as Error).message}`, level: 'error' });
      }
    },
    [callHost, pushToast, upsertHostTerminal, openRightTab],
  );
}

/** A project as the lists show it: which computer it is on, its id there, its name and folder. */
export interface ProjectTarget {
  hostId: string;
  id: string;
  name: string;
  path: string;
}

/**
 * Takes a project off its computer's list, after asking. Only the entry goes: the folder, its files, its
 * worktrees and its threads stay where they are, and it can be added again. Resolves true when it was removed.
 */
export function useRemoveProject() {
  const { callHost, pushToast } = useApp();
  return useMemo(
    () =>
      async (p: ProjectTarget): Promise<boolean> => {
        const ok = await confirmAction({
          title: `Remove ${p.name} from projects?`,
          message: `Only the entry in the list goes: the folder ${p.path}, its files and its threads stay where they are, and you can add it again at any time.`,
          confirmLabel: 'Remove',
          danger: true,
        });
        if (!ok) return false;
        try {
          await callHost(p.hostId, 'projects.remove', { id: p.id });
          pushToast({ text: `${p.name} removed from projects`, level: 'info' });
          return true;
        } catch (err) {
          pushToast({ text: `Could not remove ${p.name}: ${(err as Error).message}`, level: 'error' });
          return false;
        }
      },
    [callHost, pushToast],
  );
}
