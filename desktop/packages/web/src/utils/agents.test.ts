import { describe, expect, it } from 'vitest';
import type { AgentProfile, ClaudeAccount } from '@agentc/protocol';
import { agentDriver, agentShortName, claudeAccountAgents, isClaudeAgent } from './agents.js';
import { agentSupportsCustomModels, buildProviderUpsertPayload, mergeAvailableModels, resolveAvailableModes } from './codexModels.js';
import { claudeAccountStatus, slugPreview } from './claudeAccounts.js';

const agent = (p: Partial<AgentProfile> & { id: string }): AgentProfile => ({
  name: p.id,
  command: '',
  available: true,
  features: [],
  ...p,
});

// What a daemon with a second Claude account sends (core/agents.go).
const agents: AgentProfile[] = [
  agent({ id: 'agy', name: 'Antigravity', driver: 'agy', builtin: true }),
  agent({ id: 'claude', name: 'Claude Code', driver: 'claude', builtin: true }),
  agent({ id: 'codex', name: 'Codex', driver: 'codex', builtin: true }),
  agent({ id: 'claude-work', name: 'Claude Code · Work', driver: 'claude', account: 'Work' }),
  agent({ id: 'claude-glm', name: 'GLM via ACP', driver: 'acp' }),
  agent({ id: 'gemini', name: 'Gemini CLI', driver: 'acp' }),
];

describe('Claude accounts among the agents', () => {
  it('knows a thread of another Claude account is a Claude Code thread', () => {
    expect(agentDriver(agents, 'claude-work')).toBe('claude');
    expect(isClaudeAgent(agents, 'claude-work')).toBe(true);
    expect(isClaudeAgent(agents, 'claude')).toBe(true);
    expect(isClaudeAgent(agents, 'codex')).toBe(false);
    expect(isClaudeAgent(agents, '')).toBe(false); // agy
    // An ACP provider that happens to start with "claude-" is what the daemon says it is.
    expect(isClaudeAgent(agents, 'claude-glm')).toBe(false);
    expect(agentDriver(agents, 'gemini')).toBe('acp');
    // Before the computer's agents are known, the account ids the daemon makes are Claude's.
    expect(isClaudeAgent(undefined, 'claude-work')).toBe(true);
    expect(agentDriver([], 'gemini')).toBe('acp');
  });

  it('names agents shortly, with the account', () => {
    expect(agentShortName(agents, 'claude-work')).toBe('Claude · Work');
    expect(agentShortName(agents, 'claude')).toBe('Claude');
    expect(agentShortName([...agents.slice(0, 1), agent({ id: 'claude', driver: 'claude', account: 'Personal' })], 'claude')).toBe(
      'Claude · Personal',
    );
    expect(agentShortName(agents, 'codex')).toBe('Codex');
    expect(agentShortName(agents, 'gemini')).toBe('Gemini CLI');
  });

  it('lists the accounts, the default one first', () => {
    const shuffled = [agents[3], agents[0], agents[1]];
    expect(claudeAccountAgents(shuffled).map((a) => a.id)).toEqual(['claude', 'claude-work']);
  });

  it('gives an account Claude models and modes, never OpenRouter slugs', () => {
    expect(agentSupportsCustomModels('claude-work', 'claude')).toBe(false);
    expect(agentSupportsCustomModels('claude-glm', 'acp')).toBe(true);
    expect(agentSupportsCustomModels('claude-glm')).toBe(true);
    const modes = resolveAvailableModes({ agentId: 'claude-work', driver: 'claude' }).map((m) => m.id);
    expect(modes).toContain('bypassPermissions');
    const models = mergeAvailableModels({ mode: 'draft', agentId: 'claude-work', driver: 'claude' }).map((m) => m.modelId);
    expect(models.length).toBeGreaterThan(0);
    expect(models.some((id) => id.includes('/'))).toBe(false);
  });

  it('keeps an account’s folder when its settings are saved', () => {
    const payload = buildProviderUpsertPayload(
      { id: 'claude-work', name: 'Work', driver: 'claude', enabled: true, configDir: '~/.claude-work' },
      { id: 'claude-work', customModels: [] },
    );
    expect(payload.driver).toBe('claude');
    expect(payload.configDir).toBe('~/.claude-work');
    expect(payload.builtin).toBe(false);
  });
});

describe('Claude accounts card', () => {
  it('shows the folder the daemon will pick (core/claude_accounts.go accountSlug)', () => {
    expect(slugPreview('Work')).toBe('work');
    expect(slugPreview('  work  ')).toBe('work');
    expect(slugPreview('Client · Ünïcode & Co.')).toBe('client-n-code-co');
    expect(slugPreview('')).toBe('account');
    expect(slugPreview('abcdefghijklmnopqrstuvw x')).toBe('abcdefghijklmnopqrstuvw');
  });

  it('says who an account is signed in as', () => {
    const base: ClaudeAccount = { id: 'claude-work', name: 'Work', dir: '/h/.claude-work', default: false, enabled: true, threads: 0 };
    expect(claudeAccountStatus(base)).toBe('Checking…');
    expect(claudeAccountStatus({ ...base, auth: { loggedIn: false, oauthTokenConfigured: false } })).toBe('Not signed in');
    expect(
      claudeAccountStatus({
        ...base,
        auth: { loggedIn: true, authMethod: 'claude.ai', email: 'me@work.example', subscriptionType: 'max', oauthTokenConfigured: false },
      }),
    ).toBe('me@work.example · max');
  });
});
