package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentc/internal/core"
	"agentc/internal/term"
)

func TestClaudeSetupTokenAutoCaptureInTmux(t *testing.T) {
	// Not t.TempDir(): the tmux socket below has to fit in a Unix socket address (104 bytes on macOS), and
	// there the temporary directory with this test's name in it is already longer than that.
	dir := nonTmpServerTestDir(t, "tok")
	fakeClaude := filepath.Join(dir, "fake-claude")
	expectedTok := "sk-ant-oat01-CapturedLiveFromTmux1234567890_ABCDEFGH"
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "2.1.332 (Claude Code)"; exit 0; fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  if [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ]; then
    echo '{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}'
    exit 0
  fi
  echo '{"loggedIn":false,"authMethod":"none"}'
  exit 1
fi
if [ "$1" = "setup-token" ]; then
  echo "Welcome to Claude Code v2.1.332"
  sleep 0.3
  echo "✔ Long-lived authentication token created"
  echo ""
  echo " Your OAuth token (valid for 1 year):"
  echo ""
  echo " ` + expectedTok + `"
  echo ""
  echo " Store this token securely. You won't be able to see it again."
  echo " Use this token by setting: export CLAUDE_CODE_OAUTH_TOKEN=<token>"
  exit 0
fi
exit 0
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN_FILE", "")

	hub := core.NewHub()
	mgr := core.NewManager(core.Config{
		ClaudePath: fakeClaude,
		StateDir:   filepath.Join(dir, "state"),
		ConfigDir:  filepath.Join(dir, "config"),
		HomeDir:    dir,
	}, hub)
	defer mgr.Shutdown()

	tm := &term.Manager{
		Sock:       filepath.Join(dir, "tmux.sock"),
		Conf:       filepath.Join(dir, "tmux.conf"),
		ClaudePath: fakeClaude,
		ClaudeEnv:  mgr.ClaudeTermEnv,
	}
	if err := tm.Init(); err != nil {
		t.Skipf("tmux not available: %v", err)
	}
	defer func() {
		if list, err := tm.List(context.Background()); err == nil {
			for _, x := range list {
				_ = tm.Kill(context.Background(), x.ID)
			}
		}
	}()

	srv := &Server{Mgr: mgr, Terms: tm}
	res, err := srv.handleClaudeSetupToken(context.Background(), claudeSetupTokenReq{Action: "start", Cols: 100, Rows: 28})
	if err != nil {
		t.Fatalf("handleClaudeSetupToken(start): %v", err)
	}
	rm := res.(map[string]any)
	if rm["term"] == nil {
		t.Fatalf("expected term in response, got %+v", rm)
	}

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.ClaudeOAuthToken() == expectedTok {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := mgr.ClaudeOAuthToken(); got != expectedTok {
		t.Fatalf("expected auto-captured token %q, got %q", expectedTok, got)
	}
	auth := mgr.ClaudeAuthStatus(context.Background())
	if !auth.LoggedIn || auth.AuthMethod != "oauth_token" {
		t.Fatalf("expected loggedIn oauth_token after auto-capture, got %+v", auth)
	}
}
