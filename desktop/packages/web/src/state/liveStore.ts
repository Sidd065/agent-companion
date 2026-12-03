import { useSyncExternalStore } from 'react';
import { isSubagentWorking } from '../utils/sessionHelpers.js';

/**
 * What a thread is doing beyond its conversation: commands the agent left running in the background, its
 * subagents, and what those reported back. The host says so when asked (`session.live`) and pushes changes for
 * the thread the app has open.
 */

/** A command running in the background. */
export interface LiveTask {
  id: string;
  tool: string;
  /** What the agent called it. */
  summary: string;
  /** The command, or the task's latest progress line. */
  description: string;
  /** When it started (ms). */
  start: number;
  /** Where it was started in the conversation (agy stops a task by this). */
  step: number;
}

export interface LiveSubagent {
  id: string;
  role: string;
  type: string;
  state: string;
  updated: number;
}

/** Something reported to the agent: a finished command's result, a subagent's report, a notice. */
export interface LiveMessage {
  id: string;
  sender: string;
  title: string;
  content: string;
  ts: number;
  kind: string;
}

export interface LiveState {
  tasks: LiveTask[];
  subagents: LiveSubagent[];
  messages: LiveMessage[];
  /**
   * Prompts the agent has scheduled for itself and that are still to come ("every 10 minutes: check the
   * deploy"). They live in the agent's process and end with it.
   */
  schedules: string[];
  /** The agent's process is up (background work is only known then). */
  running: boolean;
}

export const EMPTY_LIVE: LiveState = { tasks: [], subagents: [], messages: [], schedules: [], running: false };

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
const list = (v: unknown): Array<Record<string, unknown>> =>
  Array.isArray(v) ? v.filter((x): x is Record<string, unknown> => Boolean(x) && typeof x === 'object') : [];

/** Reads what the host sent, tolerating older hosts and missing fields. */
export function normalizeLive(raw: unknown): LiveState {
  if (!raw || typeof raw !== 'object') return EMPTY_LIVE;
  const r = raw as Record<string, unknown>;
  return {
    tasks: list(r.tasks)
      .filter((t) => str(t.id))
      .map((t) => ({ id: str(t.id), tool: str(t.tool), summary: str(t.summary), description: str(t.description), start: num(t.start), step: num(t.step) })),
    subagents: list(r.subagents)
      .filter((a) => str(a.id))
      .map((a) => ({ id: str(a.id), role: str(a.role), type: str(a.type), state: str(a.state), updated: num(a.updated) })),
    messages: list(r.messages)
      .filter((m) => str(m.id))
      .map((m) => ({ id: str(m.id), sender: str(m.sender), title: str(m.title), content: str(m.content), ts: num(m.ts), kind: str(m.kind) })),
    schedules: Array.isArray(r.schedules) ? r.schedules.filter((x): x is string => typeof x === 'string' && x.trim() !== '') : [],
    running: r.running === true,
  };
}

/** A task's name for a list: what the agent called it, else the first line of its command. */
export function taskTitle(t: LiveTask): string {
  return t.summary.trim() || t.description.split('\n')[0]!.trim() || t.id.split('/').pop() || 'Background command';
}

export interface ActivityCounts {
  /** Commands running in the background. */
  tasks: number;
  /** Prompts the agent scheduled for itself. */
  schedules: number;
  /** Subagents at work right now. */
  working: number;
  /** All subagents of the thread. */
  subagents: number;
  messages: number;
}

export function activityCounts(live: LiveState, nowMs = Date.now()): ActivityCounts {
  return {
    tasks: live.tasks.length,
    schedules: live.schedules.length,
    working: live.subagents.filter((a) => isSubagentWorking(a.state, live.running, a.updated, nowMs)).length,
    subagents: live.subagents.length,
    messages: live.messages.length,
  };
}

/** Whether there is anything to show. */
export function hasActivity(live: LiveState | null | undefined): boolean {
  return Boolean(live && (live.tasks.length > 0 || live.subagents.length > 0 || live.messages.length > 0 || live.schedules.length > 0));
}

const ANSI = /\u001B\[[0-9;?]*[ -/]*[@-~]|\u001B[()][AB012]/g;

/** Terminal output as readable text: colour codes dropped, a line redrawn with carriage returns shown once. */
export function cleanTerminalText(raw: string): string {
  return raw
    .replace(ANSI, '')
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((line) => line.slice(line.lastIndexOf('\r') + 1))
    .join('\n');
}

/** "3 min ago", for a list. */
export function agoLabel(ms: number, nowMs = Date.now()): string {
  if (!ms) return '';
  const s = Math.max(0, Math.round((nowMs - ms) / 1000));
  if (s < 10) return 'just now';
  if (s < 60) return `${s} s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h ago`;
  return `${Math.round(h / 24)} days ago`;
}

// ---- the store ----

const states = new Map<string, LiveState>();
const listeners = new Set<() => void>();

export const liveKey = (hostId: string, sessionId: string): string => `${hostId}:${sessionId}`;

export const liveStore = {
  get(key: string): LiveState | undefined {
    return states.get(key);
  },
  set(key: string, live: LiveState): void {
    states.set(key, live);
    // Keep what a long-running app remembers bounded: threads not looked at for longest go first.
    if (states.size > 200) states.delete(states.keys().next().value as string);
    for (const l of listeners) l();
  },
  subscribe(l: () => void): () => void {
    listeners.add(l);
    return () => listeners.delete(l);
  },
};

/** The live state of a thread, as last heard from its host (undefined: not asked yet). */
export function useLive(hostId: string, sessionId: string): LiveState | undefined {
  const key = liveKey(hostId, sessionId);
  return useSyncExternalStore(liveStore.subscribe, () => states.get(key));
}
