import React, { useEffect } from 'react';
import { Bot, Clock, Mail, Terminal } from 'lucide-react';
import type { SessionSummary } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { activityCounts, hasActivity, liveKey, liveStore, normalizeLive, useLive } from '../../state/liveStore.js';

/**
 * What the thread is doing besides the conversation, in one line above the message box: commands the agent
 * left running in the background, prompts it scheduled for itself, subagents, and what those reported. Each
 * opens the Activity panel.
 * Nothing is shown when there is nothing.
 */
export const ActivityStrip: React.FC<{ hostId: string; session: SessionSummary }> = ({ hostId, session }) => {
  const { callHost, openRightTab, settings, hosts } = useApp();
  const live = useLive(hostId, session.id);
  const working = session.state === 'running';
  const connected = hosts[hostId]?.state === 'connected';

  // Asked when the thread is opened and whenever a turn starts or ends: background work begins and ends there.
  // In between the host pushes changes for the open thread. Asked again when the connection comes back: after
  // a restart of the daemon none of it is running any more, and with no turn in between the strip kept saying
  // "1 command running in the background" under the notice that it had been cut off.
  useEffect(() => {
    if (!connected) return;
    let gone = false;
    callHost<unknown>(hostId, 'session.live', { id: session.id })
      .then((raw) => {
        if (!gone) liveStore.set(liveKey(hostId, session.id), normalizeLive(raw));
      })
      .catch(() => {});
    return () => {
      gone = true;
    };
  }, [hostId, session.id, session.turns, working, connected, session.interrupted, callHost]);

  if (!live || !hasActivity(live)) return null;
  const c = activityCounts(live);
  const open = () => openRightTab({ id: 'activity', kind: 'activity', title: 'Activity', hostId });
  const chip =
    'inline-flex items-center gap-1.5 rounded-full border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-0.5 text-[11.5px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer';

  return (
    <div
      data-testid="activity-strip"
      className="w-full mx-auto flex flex-wrap items-center gap-1.5 px-4 pb-1"
      style={{ maxWidth: settings.chatMaxWidth + 48 }}
    >
      {c.tasks > 0 && (
        <button type="button" data-testid="activity-chip-tasks" onClick={open} className={chip} title="Commands the agent left running in the background">
          <span className="relative flex h-2 w-2">
            <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--accent)] opacity-60" />
            <span className="relative inline-flex h-2 w-2 rounded-full bg-[var(--accent)]" />
          </span>
          <Terminal className="h-3 w-3" />
          {c.tasks === 1 ? '1 command running in the background' : `${c.tasks} commands running in the background`}
        </button>
      )}
      {c.schedules > 0 && (
        <button
          type="button"
          data-testid="activity-chip-schedules"
          onClick={open}
          className={chip}
          title="Prompts the agent scheduled for itself. They live in its process and end with it."
        >
          <Clock className="h-3 w-3" />
          {c.schedules === 1 ? '1 scheduled prompt' : `${c.schedules} scheduled prompts`}
        </button>
      )}
      {c.subagents > 0 && (
        <button type="button" data-testid="activity-chip-agents" onClick={open} className={chip}>
          <Bot className={`h-3 w-3 ${c.working > 0 ? 'text-[var(--accent)]' : ''}`} />
          {c.working > 0
            ? `${c.working} subagent${c.working === 1 ? '' : 's'} working`
            : `${c.subagents} subagent${c.subagents === 1 ? '' : 's'}`}
        </button>
      )}
      {c.messages > 0 && (
        <button type="button" data-testid="activity-chip-messages" onClick={open} className={chip} title="Results of finished background commands and reports from subagents">
          <Mail className="h-3 w-3" />
          {c.messages === 1 ? '1 result' : `${c.messages} results`}
        </button>
      )}
    </div>
  );
};
