package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentc/internal/core"
	"agentc/internal/term"
)

// A second Claude account from the apps' side: added, signed in from a terminal that runs Claude's own login
// in the account's folder (and without the daemon's token), listed with who it is signed in as.
func TestClaudeAccountSignInFromTerminal(t *testing.T) {
	// Not t.TempDir(): the tmux socket has to fit in a Unix socket address.
	dir := nonTmpServerTestDir(t, "acc")
	fakeClaude := filepath.Join(dir, "fake-claude")
	// `auth login` shows where it signs in and with what token, asks for the code, and keeps who signed
	// in, in its folder; `auth status` reads it back. A thread only gets its control requests answered.
	script := `#!/usr/bin/env python3
import json, os, sys
folder = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.environ["HOME"], ".claude")
who = os.path.join(folder, "who")
if "--version" in sys.argv:
    print("2.1.332 (Claude Code)")
    sys.exit(0)
if sys.argv[1:3] == ["auth", "status"]:
    if os.path.exists(who):
        print(json.dumps({"loggedIn": True, "authMethod": "claude.ai", "email": open(who).read().strip()}))
        sys.exit(0)
    print(json.dumps({"loggedIn": False, "authMethod": "none"}))
    sys.exit(1)
if sys.argv[1:3] == ["auth", "login"]:
    print("LOGIN folder=%s token=[%s]" % (folder, os.environ.get("CLAUDE_CODE_OAUTH_TOKEN", "<unset>")), flush=True)
    print("If the browser didn't open, visit:", flush=True)
    print("https://claude.ai/oauth/authorize?fake-%d" % os.getpid(), flush=True)
    code = input("Paste code here if prompted > ").strip()
    if code.startswith("bad"):
        print("OAuth error: Invalid code", flush=True)
        sys.exit(1)
    open(who, "w").write(code)
    print("Login successful.", flush=True)
    sys.exit(0)
# A thread: answers Claude's control requests (stream-json) and nothing else.
for line in sys.stdin:
    if not line.strip():
        continue
    msg = json.loads(line)
    if msg.get("type") == "control_request":
        resp = {"models": [], "commands": []} if msg["request"]["subtype"] == "initialize" else {}
        sys.stdout.write(json.dumps({"type": "control_response", "response": {"subtype": "success", "request_id": msg["request_id"], "response": resp}}) + "\n")
        sys.stdout.flush()
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "sk-ant-oat01-TheDaemonsTokenNotTheSecondAccounts0123")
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
		ClaudeAccount: func(account string) (string, map[string]string) {
			return mgr.ClaudeBinOf(account), mgr.ClaudeTermEnvOf(account)
		},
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
	srv.registerMethods()
	ctx := context.Background()
	call := func(method string, params any) (any, error) {
		t.Helper()
		raw, _ := json.Marshal(params)
		return srv.methods[method](ctx, nil, raw)
	}

	res, err := call("claude.addAccount", map[string]any{"name": "Work"})
	if err != nil {
		t.Fatal(err)
	}
	added := res.(claudeAccountView)
	workDir := filepath.Join(dir, ".claude-work")
	if added.ID != "claude-work" || added.Dir != workDir {
		t.Fatalf("added %+v", added)
	}
	if _, err := call("claude.addAccount", map[string]any{"name": "Same folder", "dir": "~/.claude-work"}); err == nil {
		t.Fatal("two accounts in one folder")
	}
	if _, err := call("term.create", map[string]any{"kind": "claude-login", "account": "codex"}); err == nil {
		t.Fatal("signed in to Codex as a Claude account")
	}

	res, err = call("term.create", map[string]any{"kind": "claude-login", "account": "claude-work", "cols": 100, "rows": 20})
	if err != nil {
		t.Fatal(err)
	}
	login := res.(*term.Term)
	screen := func() string {
		out, _ := tm.Capture(ctx, login.ID, 50)
		return out
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(screen(), "Paste code here") {
		time.Sleep(100 * time.Millisecond)
	}
	if s := screen(); !strings.Contains(s, "LOGIN folder="+workDir+" token=[]") {
		t.Fatalf("the login terminal shows:\n%s", s)
	}

	// claude.login: the same terminal, the page it asks to open, the code typed in for the user.
	res, err = call("claude.login", map[string]any{"account": "claude-work", "action": "start"})
	if err != nil {
		t.Fatal(err)
	}
	started := res.(map[string]any)
	if started["term"].(*term.Term).ID != login.ID || !strings.HasPrefix(fmt.Sprint(started["url"]), "https://claude.ai/oauth/authorize?fake-") {
		t.Fatalf("claude.login start: %+v", started)
	}
	res, err = call("claude.login", map[string]any{"account": "claude-work", "action": "code", "code": "bad-code"})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.(map[string]any); r["status"] != "failed" || !strings.Contains(fmt.Sprint(r["message"]), "Invalid code") {
		t.Fatalf("a wrong code: %+v", r)
	}
	if _, err := call("claude.login", map[string]any{"account": "claude-work", "action": "code", "code": "me@work"}); err == nil {
		t.Fatal("a code went to a sign-in that had ended")
	}
	res, err = call("claude.login", map[string]any{"account": "claude-work", "action": "start"})
	if err != nil {
		t.Fatal(err)
	}
	again := res.(map[string]any)
	if again["term"].(*term.Term).ID == login.ID || again["url"] == started["url"] || again["url"] == nil {
		t.Fatalf("starting again: %+v", again)
	}
	res, err = call("claude.login", map[string]any{"account": "claude-work", "action": "code", "code": "me@work"})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.(map[string]any); r["status"] != "signedIn" || r["auth"].(core.ClaudeAuthInfo).Email != "me@work" {
		t.Fatalf("the right code: %+v", r)
	}
	// The terminal of a sign-in that worked is closed; the one that failed stays to be read.
	if _, err := tm.Get(ctx, again["term"].(*term.Term).ID); err == nil {
		t.Fatal("the finished sign-in terminal is still there")
	}
	if _, err := tm.Get(ctx, login.ID); err != nil {
		t.Fatalf("the failed sign-in terminal is gone: %v", err)
	}
	if _, err := call("claude.login", map[string]any{"account": "codex", "action": "start"}); err == nil {
		t.Fatal("claude.login for Codex")
	}

	res, err = call("claude.accounts", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	accounts := res.(map[string]any)["accounts"].([]claudeAccountView)
	if len(accounts) != 2 || accounts[0].ID != "claude" || !accounts[0].Default || accounts[1].ID != "claude-work" {
		t.Fatalf("accounts %+v", accounts)
	}
	if a := accounts[1].Auth; a == nil || !a.LoggedIn || a.Email != "me@work" {
		t.Fatalf("the work account is signed in as %+v", a)
	}
	if a := accounts[0].Auth; a == nil || a.Email == "me@work" {
		t.Fatalf("the default account took the work login: %+v", a)
	}
	res, err = call("claude.info", map[string]any{"account": "claude-work"})
	if err != nil {
		t.Fatal(err)
	}
	if info := res.(map[string]any); info["account"] != "claude-work" || info["auth"].(core.ClaudeAuthInfo).Email != "me@work" {
		t.Fatalf("claude.info %+v", info)
	}
	if _, err := call("claude.info", map[string]any{"account": "agy"}); err == nil {
		t.Fatal("claude.info for agy")
	}
	res, err = call("claude.cli", map[string]any{"args": []string{"auth", "status"}, "account": "claude-work"})
	if err != nil || !strings.Contains(res.(map[string]any)["stdout"].(string), "me@work") {
		t.Fatalf("claude.cli as the work account: %+v %v", res, err)
	}

	if _, err := call("claude.renameAccount", map[string]any{"id": "claude-work", "name": "Client"}); err != nil {
		t.Fatal(err)
	}
	if a := mgr.Agent("claude-work"); a == nil || a.Name != "Claude Code · Client" || !a.Available {
		t.Fatalf("renamed agent %+v", a)
	}
	// providers.remove goes through the same rules as claude.removeAccount.
	if _, err := mgr.Create(ctx, core.CreateParams{Agent: "claude-work", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("providers.remove", map[string]any{"id": "claude-work"}); err == nil {
		t.Fatal("removed an account a thread runs as")
	}
	if _, err := call("claude.removeAccount", map[string]any{"id": "claude"}); err == nil {
		t.Fatal("removed the default account")
	}
}
