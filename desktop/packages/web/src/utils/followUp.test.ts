import { describe, expect, it } from 'vitest';
import type { AgentProfile } from '@agentc/protocol';
import { agentFollowUp, followUpFor, savedFollowUp, toggledFollowUp } from './followUp.js';

const profile = (id: string, driver: string, features: string[] = []): AgentProfile => ({
  id,
  name: id,
  driver,
  command: id,
  available: true,
  features,
});

const agents: AgentProfile[] = [
  profile('agy', 'agy', ['fork', 'rewind']),
  profile('claude', 'claude', ['steer']),
  profile('claude-work', 'claude', ['steer']),
  profile('codex', 'codex', ['steer']),
  profile('gemini-cli', 'acp', ['rename']),
  profile('steerable-acp', 'acp', ['steer']),
];

describe('follow-ups while the agent works', () => {
  it('each agent has the default the computer and the phone give it', () => {
    expect(agentFollowUp(agents, 'claude')).toBe('steer');
    expect(agentFollowUp(agents, 'claude-work')).toBe('steer');
    expect(agentFollowUp(agents, 'codex')).toBe('steer');
    expect(agentFollowUp(agents, 'agy')).toBe('queue');
    expect(agentFollowUp(agents, '')).toBe('queue');
    expect(agentFollowUp(agents, 'gemini-cli')).toBe('queue');
    expect(agentFollowUp(agents, 'steerable-acp')).toBe('steer');
    // Before the computer's agents are known.
    expect(agentFollowUp(undefined, 'claude')).toBe('steer');
    expect(agentFollowUp(undefined, 'claude-personal')).toBe('steer');
    expect(agentFollowUp(undefined, 'agy')).toBe('queue');
  });

  it('a setting of queue or steer holds for every agent; "each agent\'s default" follows the agent', () => {
    expect(followUpFor('queue', agents, 'claude')).toBe('queue');
    expect(followUpFor('steer', agents, 'agy')).toBe('steer');
    expect(followUpFor('agent', agents, 'claude')).toBe('steer');
    expect(followUpFor('agent', agents, 'agy')).toBe('queue');
  });

  it('the composer button switches the way, and pressed twice in a thread does there what it did before', () => {
    for (const setting of ['agent', 'queue', 'steer'] as const) {
      for (const agent of ['claude', 'agy', 'codex', 'gemini-cli']) {
        const once = toggledFollowUp(setting, agents, agent);
        expect(followUpFor(once, agents, agent)).not.toBe(followUpFor(setting, agents, agent));
        const twice = toggledFollowUp(once, agents, agent);
        expect(followUpFor(twice, agents, agent)).toBe(followUpFor(setting, agents, agent));
      }
    }
    // From each agent's default, twice is exactly where it began.
    expect(toggledFollowUp(toggledFollowUp('agent', agents, 'claude'), agents, 'claude')).toBe('agent');
    expect(toggledFollowUp(toggledFollowUp('agent', agents, 'agy'), agents, 'agy')).toBe('agent');
    // Queue in a Claude thread is a choice; steer there is Claude's default again.
    expect(toggledFollowUp('agent', agents, 'claude')).toBe('queue');
    expect(toggledFollowUp('queue', agents, 'claude')).toBe('agent');
    expect(toggledFollowUp('agent', agents, 'agy')).toBe('steer');
  });

  it('saved settings from before keep a chosen steer; the old default queue becomes each agent\'s default', () => {
    expect(savedFollowUp({ followUpBehavior: 'queue' })).toBe('agent');
    expect(savedFollowUp({ followUpBehavior: 'steer' })).toBe('steer');
    expect(savedFollowUp({})).toBe('agent');
    expect(savedFollowUp({ followUp: 'queue', followUpBehavior: 'steer' })).toBe('queue');
    expect(savedFollowUp({ followUp: 'agent' })).toBe('agent');
    expect(savedFollowUp({ followUp: 'nonsense', followUpBehavior: 'steer' })).toBe('steer');
  });
});
