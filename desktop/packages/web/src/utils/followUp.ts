import type { AgentProfile } from '@agentc/protocol';
import { agentDriver } from './agents.js';

/**
 * What happens to a message written while the agent works: it goes into the running turn ("steer") or waits for
 * the turn to end ("queue"). The setting can also leave it to each agent ("agent").
 */
export type FollowUp = 'agent' | 'queue' | 'steer';

/**
 * What an agent does with such a message by default, as the computer and the phone app decide it: Claude (with
 * any of its accounts) and Codex, and any other agent that says it can be steered, take it into the running turn;
 * agy and the rest queue it.
 */
export function agentFollowUp(agents: readonly AgentProfile[] | null | undefined, agentId: string | null | undefined): 'steer' | 'queue' {
  const driver = agentDriver(agents, agentId);
  if (driver === 'claude' || driver === 'codex') return 'steer';
  const id = (agentId ?? '').trim() || 'agy';
  return agents?.find((a) => a.id === id)?.features?.includes('steer') ? 'steer' : 'queue';
}

/** What a follow-up in a thread of this agent does: what the setting says, or with "each agent's default", the agent's own. */
export function followUpFor(
  setting: FollowUp,
  agents: readonly AgentProfile[] | null | undefined,
  agentId: string | null | undefined,
): 'steer' | 'queue' {
  return setting === 'agent' ? agentFollowUp(agents, agentId) : setting;
}

/**
 * The setting after the composer's Queue/Steer button, pressed in a thread of this agent: the other way, or back
 * to "each agent's default" when the other way is what this agent does by default. (Pressed twice in a thread,
 * follow-ups there go as they did before; from "each agent's default", the setting is that again too.)
 */
export function toggledFollowUp(
  setting: FollowUp,
  agents: readonly AgentProfile[] | null | undefined,
  agentId: string | null | undefined,
): FollowUp {
  const next = followUpFor(setting, agents, agentId) === 'steer' ? 'queue' : 'steer';
  return next === agentFollowUp(agents, agentId) ? 'agent' : next;
}

/**
 * The setting from saved settings. Before "each agent's default" existed, the setting was `followUpBehavior`,
 * 'queue' by default, and saved with all the others whether or not it was ever changed: 'queue' there is taken
 * for that default. 'steer' was always somebody's choice, and stays.
 */
export function savedFollowUp(saved: { followUp?: unknown; followUpBehavior?: unknown }): FollowUp {
  const v = saved.followUp;
  if (v === 'agent' || v === 'queue' || v === 'steer') return v;
  return saved.followUpBehavior === 'steer' ? 'steer' : 'agent';
}
