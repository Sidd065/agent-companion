package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentc/internal/providers"
)

func TestExtractAndNormalizeClaudeSetupToken(t *testing.T) {
	// 1. Full pasted terminal output with ANSI escapes and wrapped lines.
	sample := "\x1b[32m✔ Long-lived authentication token created\x1b[0m\n\n" +
		" Your OAuth token (valid for 1 year):\n\n" +
		" sk-ant-oat01-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-\n" +
		" qrstuvwxyzABCDEF0123456789\n\n" +
		" Store this token securely. You won't be able to see it again.\n" +
		" Use this token by setting: export CLAUDE_CODE_OAUTH_TOKEN=<token>\n"
	want := "sk-ant-oat01-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-qrstuvwxyzABCDEF0123456789"
	if got := ExtractClaudeSetupToken(sample); got != want {
		t.Fatalf("ExtractClaudeSetupToken(wrapped) = %q, want %q", got, want)
	}
	if got, err := NormalizeClaudeSetupTokenInput(sample); err != nil || got != want {
		t.Fatalf("NormalizeClaudeSetupTokenInput(full output) = (%q, %v), want %q", got, err, want)
	}

	// 2. Pasted export line.
	exp := `export CLAUDE_CODE_OAUTH_TOKEN="sk-ant-oat01-RealTokenValue1234567890abcdef"`
	if got, err := NormalizeClaudeSetupTokenInput(exp); err != nil || got != "sk-ant-oat01-RealTokenValue1234567890abcdef" {
		t.Fatalf("NormalizeClaudeSetupTokenInput(export) = (%q, %v)", got, err)
	}

	// 3. Reject placeholder token and redacted secret.
	if got := ExtractClaudeSetupToken("sk-ant-oat01-xyz..."); got != "" {
		t.Fatalf("expected placeholder token rejected, got %q", got)
	}
	if _, err := NormalizeClaudeSetupTokenInput("***"); err == nil {
		t.Fatal("expected error when passing redacted placeholder '***'")
	}
	if got, err := NormalizeClaudeSetupTokenInput(""); err != nil || got != "" {
		t.Fatalf("expected empty string to clear cleanly, got (%q, %v)", got, err)
	}
}

func TestClaudeOAuthTokenPrecedenceSaveHealthAndTermEnv(t *testing.T) {
	dir := t.TempDir()
	fakeClaude := filepath.Join(dir, "fake-claude")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "2.1.332 (Claude Code)"; exit 0; fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  if [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ]; then
    echo '{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty","loginExpiresAt":null}'
    exit 0
  fi
  echo '{"loggedIn":false,"authMethod":"none","consoleProfileSignInOffered":true}'
  exit 1
fi
exit 0
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN_FILE", "")

	mgr := NewManager(Config{
		ClaudePath: fakeClaude,
		StateDir:   filepath.Join(dir, "state"),
		ConfigDir:  filepath.Join(dir, "config"),
		HomeDir:    dir,
	}, NewHub())
	defer mgr.Shutdown()

	ctx := context.Background()

	// 1. Initially unauthenticated (even though JSON contains `"consoleProfileSignInOffered":true`!).
	auth0 := mgr.ClaudeAuthStatus(ctx)
	if auth0.LoggedIn || auth0.OAuthTokenConfigured {
		t.Fatalf("expected unauthenticated initially, got %+v", auth0)
	}
	hr0 := providers.CheckHealth(ctx, "claude", "claude", fakeClaude, mgr.ProviderHealthEnv("claude"))
	if hr0.AuthStatus != "unauthenticated" {
		t.Fatalf("expected unauthenticated health check, got %+v", hr0)
	}

	// 2. Save setup-token via Manager.SaveClaudeOAuthToken.
	tok := "sk-ant-oat01-LongLivedOneYearToken1234567890_abcdef"
	configured, err := mgr.SaveClaudeOAuthToken("export CLAUDE_CODE_OAUTH_TOKEN=" + tok)
	if err != nil || !configured {
		t.Fatalf("SaveClaudeOAuthToken: configured=%v err=%v", configured, err)
	}
	gotTok, src := mgr.ClaudeOAuthTokenWithSource()
	if gotTok != tok || src != "providers" {
		t.Fatalf("expected token from providers, got src=%q len=%d", src, len(gotTok))
	}

	// 3. Stored providers.json must be redacted in ListRedacted().
	for _, pc := range mgr.Providers.ListRedacted() {
		if pc.ID == "claude" && pc.Env["CLAUDE_CODE_OAUTH_TOKEN"] != providers.RedactedSecret {
			t.Fatalf("expected redacted CLAUDE_CODE_OAUTH_TOKEN, got %+v", pc.Env)
		}
	}

	// 4. Health check, ClaudeAuthStatus, and ClaudeTermEnv now see CLAUDE_CODE_OAUTH_TOKEN!
	auth1 := mgr.ClaudeAuthStatus(ctx)
	if !auth1.LoggedIn || auth1.AuthMethod != "oauth_token" || !auth1.OAuthTokenConfigured {
		t.Fatalf("expected oauth_token loggedIn, got %+v", auth1)
	}
	hr1 := providers.CheckHealth(ctx, "claude", "claude", fakeClaude, mgr.ProviderHealthEnv("claude"))
	if hr1.AuthStatus != "ok" || !strings.Contains(hr1.Message, "CLAUDE_CODE_OAUTH_TOKEN") {
		t.Fatalf("expected ok health with CLAUDE_CODE_OAUTH_TOKEN message, got %+v", hr1)
	}
	if strings.Contains(hr1.Message, tok) {
		t.Fatalf("health message leaked raw token!")
	}
	termEnv := mgr.ClaudeTermEnv()
	if termEnv["CLAUDE_CODE_OAUTH_TOKEN"] != tok {
		t.Fatalf("expected ClaudeTermEnv to inject CLAUDE_CODE_OAUTH_TOKEN")
	}

	// 5. Clear stored token reverts cleanly.
	configured, err = mgr.SaveClaudeOAuthToken("")
	if err != nil || configured {
		t.Fatalf("clear token: configured=%v err=%v", configured, err)
	}
	auth2 := mgr.ClaudeAuthStatus(ctx)
	if auth2.LoggedIn || auth2.OAuthTokenConfigured {
		t.Fatalf("expected unauthenticated after clear, got %+v", auth2)
	}
}
