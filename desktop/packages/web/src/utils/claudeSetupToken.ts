import type { ClaudeAuthInfo } from '@agentc/protocol';

const ANSI_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07/g;
const CLAUDE_OAUTH_TOKEN_RE = /sk-ant-oat[0-9]{2}-[A-Za-z0-9_-]+/;
const CONT_LINE_RE = /^[A-Za-z0-9_-]{4,}$/;

function isPlaceholderToken(tok: string): boolean {
  const low = tok.toLowerCase();
  if (tok.length < 24) return true;
  if (low.includes('xyz') && tok.length < 32) return true;
  if (low.includes('example') || low.includes('placeholder') || low.includes('<token>')) return true;
  return false;
}

/**
 * Extracts a `sk-ant-oat01-...` token from raw `claude setup-token` terminal output,
 * `export CLAUDE_CODE_OAUTH_TOKEN=...`, or wrapped clipboard text.
 */
export function extractClaudeTokenFromPaste(raw: string): string {
  const clean = raw.replace(ANSI_RE, '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const lines = clean.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? '';
    const match = CLAUDE_OAUTH_TOKEN_RE.exec(line);
    if (!match) continue;
    let tok = match[0];
    const tail = line.slice(match.index + tok.length).trim();
    if (tail === '' || tail === '"' || tail === "'") {
      for (let j = i + 1; j < lines.length && j <= i + 4; j++) {
        const next = (lines[j] ?? '').trim();
        if (!next) break;
        if (CONT_LINE_RE.test(next) && !next.startsWith('sk-ant-')) {
          tok += next;
        } else {
          break;
        }
      }
    }
    tok = tok.replace(/["'.,;]+$/, '');
    if (!isPlaceholderToken(tok)) return tok;
  }
  return '';
}

export function looksLikeRedactedClaudeToken(input: string): boolean {
  return input.trim() === '***';
}

export interface ClaudeAuthBadge {
  label: string;
  tone: 'success' | 'accent' | 'warning';
}

export function formatClaudeAuthBadge(
  auth: ClaudeAuthInfo | null | undefined,
  hasStoredToken: boolean,
): ClaudeAuthBadge {
  const configured = Boolean(auth?.oauthTokenConfigured || hasStoredToken);
  if (configured) {
    if (auth && !auth.loggedIn && auth.error) {
      return { label: 'Setup Token Stored (Check Auth)', tone: 'warning' };
    }
    return { label: 'OAuth Setup Token Ready', tone: 'success' };
  }
  if (auth?.loggedIn) {
    return {
      label: auth.authMethod === 'claude.ai' ? 'Claude.ai Login Active' : 'Claude Signed In',
      tone: 'accent',
    };
  }
  return { label: 'Not Signed In', tone: 'warning' };
}

export function formatClaudeAuthSubtitle(auth: ClaudeAuthInfo | null | undefined): string {
  if (!auth) return '';
  const parts: string[] = [];
  if (auth.oauthTokenConfigured) {
    parts.push(
      auth.oauthTokenSource
        ? `CLAUDE_CODE_OAUTH_TOKEN (${auth.oauthTokenSource})`
        : 'CLAUDE_CODE_OAUTH_TOKEN active',
    );
  } else if (auth.authMethod && auth.authMethod !== 'none') {
    parts.push(`Method: ${auth.authMethod}`);
  }
  if (auth.email) parts.push(auth.email);
  const plan = auth.planTier || auth.subscriptionType;
  if (plan) parts.push(plan);
  if (auth.oauthTokenConfigured && auth.loggedIn && !auth.loginExpiresAt) {
    parts.push('Long-lived 1-year setup token');
  } else if (auth.loginExpiresAt) {
    parts.push(`Expires ${auth.loginExpiresAt}`);
  }
  if (auth.error) parts.push(auth.error);
  return parts.join(' · ');
}
