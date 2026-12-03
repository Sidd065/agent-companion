import { describe, expect, it } from 'vitest';
import {
  activityCounts,
  agoLabel,
  cleanTerminalText,
  EMPTY_LIVE,
  hasActivity,
  liveKey,
  liveStore,
  normalizeLive,
  taskTitle,
} from './liveStore.js';

const now = 1_800_000_000_000;

describe('what the host says a thread is doing', () => {
  it('is read with its commands, subagents and messages', () => {
    const live = normalizeLive({
      running: true,
      tasks: [{ id: 'bg1', tool: 'Bash', summary: 'errors in deploy.log', description: 'tail -f deploy.log | grep ERROR', start: now - 60_000, step: 0, log: '/x' }],
      subagents: [{ id: 'a1', role: 'Audit tests', type: 'general-purpose', state: 'RUNNING', updated: now - 5000 }],
      messages: [{ id: 'm1', sender: 'Background task', title: 'build', content: 'exit 0', ts: now - 1000, read: true }],
      artifacts: [],
    });
    expect(live.tasks).toEqual([{ id: 'bg1', tool: 'Bash', summary: 'errors in deploy.log', description: 'tail -f deploy.log | grep ERROR', start: now - 60_000, step: 0 }]);
    expect(live.subagents[0]).toMatchObject({ id: 'a1', role: 'Audit tests', state: 'RUNNING' });
    expect(live.messages[0]).toMatchObject({ id: 'm1', title: 'build', content: 'exit 0', kind: '' });
    expect(live.running).toBe(true);
    expect(live.schedules).toEqual([]);
    expect(hasActivity(live)).toBe(true);
  });

  it('includes the prompts the agent scheduled for itself', () => {
    const live = normalizeLive({ running: true, schedules: ['*/10 * * * *: Check the deploy', '', 7, 'once at 14:00 on 3 Dec: Check in'] });
    expect(live.schedules).toEqual(['*/10 * * * *: Check the deploy', 'once at 14:00 on 3 Dec: Check in']);
    expect(hasActivity(live)).toBe(true);
    expect(activityCounts(live, now).schedules).toBe(2);
  });

  it('survives an answer that is not what was expected', () => {
    expect(normalizeLive(null)).toEqual(EMPTY_LIVE);
    expect(normalizeLive('nope')).toEqual(EMPTY_LIVE);
    expect(normalizeLive({ tasks: 'x', subagents: [null, 3, { role: 'no id' }], messages: [{}] })).toEqual(EMPTY_LIVE);
    expect(hasActivity(EMPTY_LIVE)).toBe(false);
    expect(hasActivity(undefined)).toBe(false);
  });

  it('counts what is running now and what there is in all', () => {
    const live = normalizeLive({
      running: true,
      tasks: [{ id: 't1' }, { id: 't2' }],
      subagents: [
        { id: 'a', state: 'RUNNING' },
        { id: 'b', state: 'COMPLETED' },
        { id: 'c', state: 'ALIVE', updated: now - 10_000 },
        { id: 'd', state: 'ALIVE', updated: now - 10 * 60_000 },
      ],
      messages: [{ id: 'm' }],
    });
    expect(activityCounts(live, now)).toEqual({ tasks: 2, schedules: 0, working: 2, subagents: 4, messages: 1 });
  });

  it('names a command by what the agent called it, else by its first line', () => {
    const t = { id: 'conv/task-3', tool: 'Bash', start: 0, step: 0 };
    expect(taskTitle({ ...t, summary: 'deploy watch', description: 'tail -f x' })).toBe('deploy watch');
    expect(taskTitle({ ...t, summary: '', description: 'npm run dev\n--port 3000' })).toBe('npm run dev');
    expect(taskTitle({ ...t, summary: ' ', description: '' })).toBe('task-3');
  });
});

describe('terminal output as text', () => {
  it('drops colour codes and keeps the last drawing of a redrawn line', () => {
    expect(cleanTerminalText('\u001B[32mPASS\u001B[0m tests\r\n')).toBe('PASS tests\n');
    expect(cleanTerminalText('10%\r50%\r100% done\nnext')).toBe('100% done\nnext');
    expect(cleanTerminalText('plain\nlines')).toBe('plain\nlines');
  });
});

describe('how long ago', () => {
  it('is said in the largest unit that fits', () => {
    expect(agoLabel(now - 2000, now)).toBe('just now');
    expect(agoLabel(now - 45_000, now)).toBe('45 s ago');
    expect(agoLabel(now - 3 * 60_000, now)).toBe('3 min ago');
    expect(agoLabel(now - 5 * 3600_000, now)).toBe('5 h ago');
    expect(agoLabel(now - 4 * 86400_000, now)).toBe('4 days ago');
    expect(agoLabel(0, now)).toBe('');
  });
});

describe('the store', () => {
  it('tells its listeners when a thread changes, and keeps threads apart', () => {
    let calls = 0;
    const off = liveStore.subscribe(() => calls++);
    const a = liveKey('host', 'thread-a');
    liveStore.set(a, normalizeLive({ tasks: [{ id: 't1' }] }));
    expect(calls).toBe(1);
    expect(liveStore.get(a)?.tasks).toHaveLength(1);
    expect(liveStore.get(liveKey('host', 'thread-b'))).toBeUndefined();
    off();
    liveStore.set(a, EMPTY_LIVE);
    expect(calls).toBe(1);
  });
});
