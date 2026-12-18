import type { AgentProfile } from '@agentc/protocol';

/**
 * The kind of agent behind an id: "claude", "codex", "agy", or "acp" for any other. A computer can have more
 * than one Claude account (Settings → Providers → Claude accounts); a thread of another account than the
 * default one has that account's id as its agent ("claude-work") and is a Claude Code thread all the same.
 */
export function agentDriver(agents: readonly AgentProfile[] | null | undefined, id: string | null | undefined): string {
  const a = (id ?? '').trim() || 'agy';
  if (a === 'claude' || a === 'codex' || a === 'agy') return a;
  const prof = agents?.find((p) => p.id === a);
  if (prof?.driver) return prof.driver;
  // Before the computer's agents are known: the daemon names a Claude account "claude-<name>".
  if (!prof && a.startsWith('claude-')) return 'claude';
  return 'acp';
}

/** Whether threads of this agent run Claude Code (with any of its accounts). */
export function isClaudeAgent(agents: readonly AgentProfile[] | null | undefined, id: string | null | undefined): boolean {
  return agentDriver(agents, id) === 'claude';
}

/** The Claude accounts among a computer's agents, the default one first. */
export function claudeAccountAgents(agents: readonly AgentProfile[] | null | undefined): AgentProfile[] {
  const list = (agents ?? []).filter((a) => a.id === 'claude' || a.driver === 'claude');
  return [...list.filter((a) => a.id === 'claude'), ...list.filter((a) => a.id !== 'claude')];
}

/**
 * A short name for a thread's agent: "Claude", "Codex", "agy", "Claude · Work" for another Claude account,
 * the provider's name for any other.
 */
export function agentShortName(agents: readonly AgentProfile[] | null | undefined, id: string | null | undefined): string {
  const a = (id ?? '').trim() || 'agy';
  const prof = agents?.find((p) => p.id === a);
  switch (agentDriver(agents, a)) {
    case 'claude':
      return prof?.account ? `Claude · ${prof.account}` : 'Claude';
    case 'codex':
      return 'Codex';
    case 'agy':
      return 'agy';
  }
  return prof?.name || a;
}
