import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Bot, Check, ChevronDown, ChevronRight, Clock, Copy, Loader2, Mail, RefreshCw, Square, Terminal, X } from 'lucide-react';
import { useApp, type RightTab } from '../../state/appStore.js';
import { taskMenu } from '../../menus/miscMenus.js';
import { queueTerminalPaste } from '../../state/terminalBridge.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import {
  agoLabel,
  cleanTerminalText,
  EMPTY_LIVE,
  liveKey,
  liveStore,
  normalizeLive,
  taskTitle,
  useLive,
  type LiveMessage,
  type LiveSubagent,
  type LiveTask,
} from '../../state/liveStore.js';
import { isSubagentWorking } from '../../utils/sessionHelpers.js';

/**
 * Activity: what the open thread is doing besides the conversation.
 *
 * An agent can leave a command running (a dev server, a watch on a log) and carry on, or hand part of the work
 * to subagents. This panel shows those while they run: the live output of each command with a way to stop it,
 * each subagent's steps, and what finished commands and subagents reported back.
 */

/** How much of a task's output is kept on screen. Older output scrolls out; Copy gives what is kept. */
const OUTPUT_KEEP_CHARS = 400_000;

interface TaskOutputChunk {
  data?: string;
  offset?: number;
  next?: number;
  running?: boolean;
}

const TaskOutput: React.FC<{ hostId: string; sessionId: string; task: LiveTask; listed: boolean }> = ({ hostId, sessionId, task, listed }) => {
  const { callHost } = useApp();
  const [text, setText] = useState('');
  const [running, setRunning] = useState(true);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);
  const boxRef = useRef<HTMLPreElement | null>(null);
  const stickRef = useRef(true);

  useEffect(() => {
    let gone = false;
    let offset = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    setText('');
    setRunning(true);
    setError('');
    const read = async () => {
      let stillRunning = true;
      try {
        const r = await callHost<TaskOutputChunk>(hostId, 'session.taskOutput', { id: sessionId, taskId: task.id, offset });
        if (gone) return;
        const data = r?.data ?? '';
        if (data) setText((prev) => (offset === 0 ? data : (prev + data).slice(-OUTPUT_KEEP_CHARS)));
        offset = typeof r?.next === 'number' ? r.next : (r?.offset ?? 0) + data.length;
        stillRunning = r?.running === true;
        setRunning(stillRunning);
        setError('');
      } catch (err) {
        if (gone) return;
        setError((err as Error).message);
      }
      // A finished command is read once more after a pause, for output written while it ended.
      if (!gone) timer = setTimeout(() => void read(), stillRunning ? 1000 : 4000);
    };
    void read();
    return () => {
      gone = true;
      if (timer) clearTimeout(timer);
    };
  }, [hostId, sessionId, task.id, callHost]);

  // Follow new output unless the reader scrolled up to look at something.
  useEffect(() => {
    const el = boxRef.current;
    if (el && stickRef.current) el.scrollTop = el.scrollHeight;
  }, [text]);

  const shown = cleanTerminalText(text);
  const live = running && listed;
  return (
    <div className="mt-2">
      <div className="mb-1 flex items-center justify-between text-[10.5px] text-[var(--text-muted)]">
        <span data-testid="activity-task-state">{live ? 'Live output' : 'Output (finished)'}</span>
        <button
          type="button"
          data-testid="activity-task-copy"
          onClick={() => {
            void navigator.clipboard.writeText(shown).then(() => {
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            });
          }}
          className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[var(--accent)] hover:bg-[var(--accent-soft)] cursor-pointer"
        >
          {copied ? <Check className="h-3 w-3 text-[var(--success)]" /> : <Copy className="h-3 w-3" />}
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      <pre
        ref={boxRef}
        data-testid="activity-task-output"
        onScroll={(e) => {
          const el = e.currentTarget;
          stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
        }}
        className="max-h-[46vh] min-h-[72px] overflow-auto rounded-md border border-[var(--border)] bg-[var(--bg-base)] p-2 font-mono text-[11px] leading-[1.45] text-[var(--text-secondary)] whitespace-pre-wrap break-words"
      >
        {shown || (error ? '' : '(no output yet)')}
      </pre>
      {error && <div className="mt-1 text-[10.5px] text-[var(--danger)]">Could not read the output: {error}</div>}
    </div>
  );
};

interface SubStep {
  i?: number;
  type?: string;
  text?: string;
  thinking?: string;
  tools?: Array<{ name?: string; args?: string }>;
}

const SubagentSteps: React.FC<{ hostId: string; sessionId: string; agent: LiveSubagent; working: boolean }> = ({ hostId, sessionId, agent, working }) => {
  const { callHost } = useApp();
  const [steps, setSteps] = useState<SubStep[] | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    let gone = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const read = async () => {
      try {
        const r = await callHost<SubStep[]>(hostId, 'session.subagent', { id: sessionId, subId: agent.id, max: 200 });
        if (gone) return;
        setSteps(Array.isArray(r) ? r : []);
        setError('');
      } catch (err) {
        if (gone) return;
        setError((err as Error).message);
      }
      if (!gone && working) timer = setTimeout(() => void read(), 3000);
    };
    void read();
    return () => {
      gone = true;
      if (timer) clearTimeout(timer);
    };
  }, [hostId, sessionId, agent.id, working, callHost]);

  if (error) return <div className="mt-2 text-[10.5px] text-[var(--danger)]">Could not read its steps: {error}</div>;
  if (!steps) return <div className="mt-2 text-[10.5px] text-[var(--text-muted)]">Loading…</div>;
  const rows = steps.filter((s) => (s.text && s.text.trim()) || (s.tools && s.tools.length > 0));
  if (rows.length === 0) return <div className="mt-2 text-[10.5px] text-[var(--text-muted)]">Nothing recorded yet.</div>;
  return (
    <div data-testid="activity-subagent-steps" className="mt-2 max-h-[40vh] space-y-1.5 overflow-auto rounded-md border border-[var(--border)] bg-[var(--bg-base)] p-2 text-[11.5px]">
      {rows.map((s, idx) => (
        <div key={s.i ?? idx}>
          {s.tools?.map((t, ti) => (
            <div key={ti} className="truncate font-mono text-[10.5px] text-[var(--text-muted)]">
              {t.name}
              {t.args ? ` ${t.args.slice(0, 160)}` : ''}
            </div>
          ))}
          {s.text && s.text.trim() && <div className="whitespace-pre-wrap text-[var(--text-secondary)]">{s.text.trim()}</div>}
        </div>
      ))}
    </div>
  );
};

const MessageRow: React.FC<{ m: LiveMessage }> = ({ m }) => {
  const [open, setOpen] = useState(false);
  const body = cleanTerminalText(m.content).trim();
  const long = body.length > 500 || body.split('\n').length > 7;
  return (
    <div data-testid="activity-message" className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-2">
      <div className="flex items-baseline justify-between gap-2">
        <span className="min-w-0 truncate text-[12px] font-medium text-[var(--text-primary)]">{m.title || m.sender || 'Message'}</span>
        <span className="shrink-0 text-[10.5px] text-[var(--text-muted)]">{[m.title ? m.sender : '', agoLabel(m.ts)].filter(Boolean).join(' · ')}</span>
      </div>
      {body && (
        <pre className={`mt-1 overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-[var(--text-secondary)] ${open || !long ? 'max-h-[40vh]' : 'max-h-[7.5em] overflow-hidden'}`}>
          {body}
        </pre>
      )}
      {long && (
        <button type="button" onClick={() => setOpen((v) => !v)} className="mt-0.5 text-[10.5px] text-[var(--accent)] hover:underline cursor-pointer">
          {open ? 'Show less' : 'Show all'}
        </button>
      )}
    </div>
  );
};

export const ActivityPanel: React.FC<{ tab?: RightTab }> = ({ tab }) => {
  const { activeHost, activeSession, callHost, pushToast, setTerminalDrawerOpen } = useApp();
  const hostId = tab?.hostId || activeHost?.creds.id || '';
  const sessionId = activeSession?.id ?? '';
  const live = useLive(hostId, sessionId) ?? EMPTY_LIVE;
  // The command whose output is open. Kept after it ends, so that its last output can still be read.
  const [openTask, setOpenTask] = useState<LiveTask | null>(null);
  const [openAgent, setOpenAgent] = useState<string | null>(null);
  const [stopping, setStopping] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const refresh = useCallback(async () => {
    if (!hostId || !sessionId) return;
    setRefreshing(true);
    try {
      liveStore.set(liveKey(hostId, sessionId), normalizeLive(await callHost<unknown>(hostId, 'session.live', { id: sessionId })));
    } catch {
      // the strip and the push events keep what was known
    } finally {
      setRefreshing(false);
    }
  }, [hostId, sessionId, callHost]);

  useEffect(() => {
    setOpenTask(null);
    setOpenAgent(null);
    void refresh();
  }, [refresh]);

  // With one command running there is nothing to choose: show its output straight away.
  useEffect(() => {
    if (!openTask && live.tasks.length === 1) setOpenTask(live.tasks[0]!);
  }, [live.tasks, openTask]);

  const stop = async (t: LiveTask) => {
    setStopping(t.id);
    try {
      await callHost(hostId, 'session.taskStop', { id: sessionId, taskId: t.id, step: t.step });
      void refresh();
    } catch (err) {
      pushToast({ text: `Could not stop it: ${(err as Error).message}`, level: 'error' });
    } finally {
      setStopping(null);
    }
  };

  const stopAgent = async (a: LiveSubagent) => {
    setStopping(a.id);
    try {
      await callHost(hostId, 'session.subagentStop', { id: sessionId, subId: a.id });
      void refresh();
    } catch (err) {
      pushToast({ text: `Could not stop it: ${(err as Error).message}`, level: 'error' });
    } finally {
      setStopping(null);
    }
  };

  if (!sessionId) {
    return <div className="flex h-full items-center justify-center p-6 text-center text-xs text-[var(--text-muted)]">Open a thread to see what it is doing in the background.</div>;
  }

  const ended = openTask && !live.tasks.some((t) => t.id === openTask.id) ? openTask : null;
  const tasks = ended ? [...live.tasks, ended] : live.tasks;
  const nothing = tasks.length === 0 && live.subagents.length === 0 && live.messages.length === 0 && live.schedules.length === 0;

  return (
    <div data-testid="activity-panel" className="flex h-full min-h-0 flex-col text-xs">
      <div className="flex items-center justify-between border-b border-[var(--border)] px-3 py-2">
        <span className="font-semibold text-[var(--text-primary)]">Activity</span>
        <button
          type="button"
          onClick={() => void refresh()}
          title="Ask the host again"
          className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} />
        </button>
      </div>

      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-3">
        {nothing && (
          <div data-testid="activity-empty" className="rounded-lg border border-dashed border-[var(--border)] p-4 text-center text-[var(--text-muted)]">
            Nothing is running in the background. Commands the agent leaves running, prompts it schedules for itself, its subagents and what
            they report show up here.
          </div>
        )}

        {tasks.length > 0 && (
          <section data-testid="activity-tasks">
            <h3 className="mb-1.5 flex items-center gap-1.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              <Terminal className="h-3 w-3" /> Running in the background
            </h3>
            <div className="space-y-2">
              {tasks.map((t) => {
                const isEnded = ended?.id === t.id;
                const isOpen = openTask?.id === t.id;
                return (
                  <div
                    key={t.id}
                    data-testid="activity-task"
                    data-ended={isEnded ? '1' : '0'}
                    onContextMenu={(e) =>
                      openContextMenu(
                        e,
                        taskMenu({
                          command: t.description || taskTitle(t),
                          running: !isEnded,
                          outputOpen: isOpen,
                          output: isOpen ? (e.currentTarget.querySelector('[data-testid="activity-task-output"]') as HTMLElement | null)?.innerText : undefined,
                          copied: (what) => pushToast({ text: `${what} copied`, level: 'info' }),
                          toggleOutput: () => setOpenTask(isOpen && !isEnded ? null : t),
                          stop: () => void stop(t),
                          pasteIntoTerminal: (text) => {
                            setTerminalDrawerOpen(true);
                            queueTerminalPaste(text);
                          },
                        }),
                      )
                    }
                    className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-2"
                  >
                    <div className="flex items-start gap-2">
                      <button
                        type="button"
                        data-testid="activity-task-toggle"
                        onClick={() => setOpenTask(isOpen && !isEnded ? null : t)}
                        className="mt-0.5 shrink-0 text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
                        title={isOpen ? 'Hide the output' : 'Show the output'}
                      >
                        {isOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                      </button>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[12.5px] font-medium text-[var(--text-primary)]">{taskTitle(t)}</div>
                        {t.description && t.description !== taskTitle(t) && (
                          <div className="mt-0.5 line-clamp-2 break-all font-mono text-[10.5px] text-[var(--text-muted)]">{t.description}</div>
                        )}
                        <div className="mt-0.5 text-[10.5px] text-[var(--text-muted)]">
                          {isEnded ? 'ended' : `running${t.start ? ` · started ${agoLabel(t.start)}` : ''}`}
                        </div>
                      </div>
                      {isEnded ? (
                        <button
                          type="button"
                          onClick={() => setOpenTask(null)}
                          title="Put away"
                          className="shrink-0 rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
                        >
                          <X className="h-3.5 w-3.5" />
                        </button>
                      ) : (
                        <button
                          type="button"
                          data-testid="activity-task-stop"
                          disabled={stopping === t.id}
                          onClick={() => void stop(t)}
                          className="inline-flex shrink-0 items-center gap-1 rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-primary)] hover:border-[var(--danger)]/60 hover:text-[var(--danger)] disabled:opacity-50 cursor-pointer"
                        >
                          {stopping === t.id ? <Loader2 className="h-3 w-3 animate-spin" /> : <Square className="h-3 w-3" />}
                          Stop
                        </button>
                      )}
                    </div>
                    {isOpen && <TaskOutput hostId={hostId} sessionId={sessionId} task={t} listed={!isEnded} />}
                  </div>
                );
              })}
            </div>
          </section>
        )}

        {live.schedules.length > 0 && (
          <section data-testid="activity-schedules">
            <h3 className="mb-1.5 flex items-center gap-1.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              <Clock className="h-3 w-3" /> Scheduled by the agent
            </h3>
            <div className="space-y-1.5">
              {live.schedules.map((sch, i) => (
                <div key={`${i}-${sch}`} data-testid="activity-schedule" className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-[12px] text-[var(--text-primary)]">
                  {sch}
                </div>
              ))}
            </div>
            <p className="mt-1.5 text-[10.5px] leading-snug text-[var(--text-muted)]">
              These exist only inside the agent's running process. Restarting the daemon or closing the process ends them; the thread
              then says so, and the agent is told with your next message.
            </p>
          </section>
        )}

        {live.subagents.length > 0 && (
          <section data-testid="activity-subagents">
            <h3 className="mb-1.5 flex items-center gap-1.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              <Bot className="h-3 w-3" /> Subagents
            </h3>
            <div className="space-y-2">
              {live.subagents.map((a) => {
                const working = isSubagentWorking(a.state, live.running, a.updated);
                const isOpen = openAgent === a.id;
                return (
                  <div key={a.id} data-testid="activity-subagent" className="rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-2">
                    <div className="flex items-start gap-2">
                      <button
                        type="button"
                        data-testid="activity-subagent-toggle"
                        onClick={() => setOpenAgent(isOpen ? null : a.id)}
                        className="flex min-w-0 flex-1 items-start gap-2 text-left cursor-pointer"
                      >
                        <span className="mt-0.5 shrink-0 text-[var(--text-muted)]">{isOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}</span>
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-[12.5px] font-medium text-[var(--text-primary)]">{a.role || 'Subagent'}</span>
                          <span className="block text-[10.5px] text-[var(--text-muted)]">
                            {[a.type, working ? 'working' : (a.state || 'done').toLowerCase().replace('completed', 'done').replace('alive', 'done'), a.updated ? agoLabel(a.updated) : ''].filter(Boolean).join(' · ')}
                          </span>
                        </span>
                      </button>
                      {working && (
                        <button
                          type="button"
                          data-testid="activity-subagent-stop"
                          disabled={stopping === a.id}
                          onClick={() => void stopAgent(a)}
                          className="inline-flex shrink-0 items-center gap-1 rounded-md border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-primary)] hover:border-[var(--danger)]/60 hover:text-[var(--danger)] disabled:opacity-50 cursor-pointer"
                        >
                          {stopping === a.id ? <Loader2 className="h-3 w-3 animate-spin" /> : <Square className="h-3 w-3" />}
                          Stop
                        </button>
                      )}
                    </div>
                    {isOpen && <SubagentSteps hostId={hostId} sessionId={sessionId} agent={a} working={working} />}
                  </div>
                );
              })}
            </div>
          </section>
        )}

        {live.messages.length > 0 && (
          <section data-testid="activity-messages">
            <h3 className="mb-1.5 flex items-center gap-1.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              <Mail className="h-3 w-3" /> Reported back
            </h3>
            <div className="space-y-2">
              {[...live.messages].reverse().map((m) => (
                <MessageRow key={m.id} m={m} />
              ))}
            </div>
          </section>
        )}
      </div>
    </div>
  );
};
