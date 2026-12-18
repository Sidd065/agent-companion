import type { ClaudeAccount } from '@agentc/protocol';

/** Who an account is signed in as, in a few words. */
export function claudeAccountStatus(a: ClaudeAccount): string {
  const auth = a.auth;
  if (!auth) return 'Checking…';
  if (!auth.loggedIn) {
    return auth.oauthTokenConfigured ? 'Setup token stored, not working' : 'Not signed in';
  }
  const parts = [auth.email || (auth.authMethod === 'claude.ai' ? 'Claude account' : auth.authMethod || 'Signed in')];
  const plan = auth.planTier || auth.subscriptionType;
  if (plan) parts.push(plan);
  if (auth.oauthTokenConfigured) parts.push('setup token');
  return parts.join(' · ');
}

/** The folder name the daemon picks for a name (core/claude_accounts.go accountSlug), for the hint. */
export function slugPreview(name: string): string {
  const words = name
    .toLowerCase()
    .split(/[^a-z0-9]+/)
    .filter(Boolean);
  const slug = words.join('-').slice(0, 24).replace(/-+$/, '');
  return slug || 'account';
}
