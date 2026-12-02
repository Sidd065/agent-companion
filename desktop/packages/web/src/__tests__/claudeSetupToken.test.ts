import { describe, expect, it } from 'vitest';
import {
  extractClaudeTokenFromPaste,
  formatClaudeAuthBadge,
  formatClaudeAuthSubtitle,
  looksLikeRedactedClaudeToken,
} from '../utils/claudeSetupToken.js';

describe('claudeSetupToken helpers', () => {
  it('extracts a wrapped sk-ant-oat01 token from full claude setup-token output with ANSI codes', () => {
    const raw = [
      '\x1b[32m✔ Long-lived authentication token created\x1b[0m',
      '',
      ' Your OAuth token (valid for 1 year):',
      '',
      ' sk-ant-oat01-ABCDEF1234567890_partOneOfToken',
      ' partTwoOfToken_9876543210-endXYZ',
      '',
      ' Store this token securely. You won\'t be able to see it again.',
      ' Use this token by setting: export CLAUDE_CODE_OAUTH_TOKEN=<token>',
    ].join('\n');

    expect(extractClaudeTokenFromPaste(raw)).toBe(
      'sk-ant-oat01-ABCDEF1234567890_partOneOfTokenpartTwoOfToken_9876543210-endXYZ',
    );
  });

  it('extracts a token from an export line and rejects short placeholders', () => {
    const tok = 'sk-ant-oat01-RealTokenValue_1234567890abcdef';
    expect(extractClaudeTokenFromPaste(`export CLAUDE_CODE_OAUTH_TOKEN="${tok}"`)).toBe(tok);
    expect(extractClaudeTokenFromPaste('sk-ant-oat01-xyz...')).toBe('');
    expect(looksLikeRedactedClaudeToken(' *** ')).toBe(true);
    expect(looksLikeRedactedClaudeToken(tok)).toBe(false);
  });

  it('formats auth badges and subtitles across auth states', () => {
    expect(formatClaudeAuthBadge(null, false)).toEqual({
      label: 'Not Signed In',
      tone: 'warning',
    });

    expect(
      formatClaudeAuthBadge(
        {
          loggedIn: true,
          authMethod: 'claude.ai',
          email: 'dev@example.com',
          planTier: 'max_5x',
          oauthTokenConfigured: false,
        },
        false,
      ),
    ).toEqual({
      label: 'Claude.ai Login Active',
      tone: 'accent',
    });

    const oauthAuth = {
      loggedIn: true,
      authMethod: 'oauth_token',
      oauthTokenConfigured: true,
      oauthTokenSource: 'provider',
    };
    expect(formatClaudeAuthBadge(oauthAuth, true)).toEqual({
      label: 'OAuth Setup Token Ready',
      tone: 'success',
    });
    expect(formatClaudeAuthSubtitle(oauthAuth)).toContain('CLAUDE_CODE_OAUTH_TOKEN (provider)');
    expect(formatClaudeAuthSubtitle(oauthAuth)).toContain('Long-lived 1-year setup token');
  });
});
