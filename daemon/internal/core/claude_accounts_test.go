package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentc/internal/claude"
	"agentc/internal/providers"
)

// A fake claude for accounts: `auth status` says who the folder it runs in is signed in as (the "who" file
// in $CLAUDE_CONFIG_DIR, else ~/.claude); a turn writes down the environment it ran with and reports a
// rate limit that names its folder.
func writeFakeClaudeAccountsBin(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude.py")
	code := `#!/usr/bin/env python3
import json, os, re, sys

if "--version" in sys.argv:
    print("2.1.332 (Claude Code)")
    sys.exit(0)

folder = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.environ["HOME"], ".claude")
if sys.argv[1:3] == ["auth", "status"]:
    who = os.path.join(folder, "who")
    if os.path.exists(who):
        print(json.dumps({"loggedIn": True, "authMethod": "claude.ai", "email": open(who).read().strip()}))
        sys.exit(0)
    print(json.dumps({"loggedIn": False, "authMethod": "none"}))
    sys.exit(1)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

sid = "unknown"
for i, arg in enumerate(sys.argv):
    if arg in ("--resume", "--session-id") and i + 1 < len(sys.argv):
        sid = sys.argv[i + 1]

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    t = msg.get("type")
    if t == "control_request":
        rid = msg["request_id"]
        sub = msg["request"]["subtype"]
        resp = {}
        if sub == "initialize":
            resp = {"models": [{"value": "default", "displayName": "Sonnet", "description": "Sonnet"}], "commands": []}
        emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": resp}})
    elif t == "user":
        env = {k: os.environ.get(k) for k in ("CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ACCOUNT_VAR")}
        with open(os.path.join(os.environ["FAKE_CLAUDE_ENV_OUT"], sid + ".json"), "w") as f:
            json.dump(env, f)
        # The conversation, where Claude Code keeps it: in the folder it runs with.
        proj = os.path.join(folder, "projects", re.sub(r"[^A-Za-z0-9]", "-", os.getcwd()))
        os.makedirs(proj, exist_ok=True)
        with open(os.path.join(proj, sid + ".jsonl"), "a") as f:
            f.write(json.dumps({"type": "user", "uuid": "u-" + sid, "timestamp": "2026-12-18T03:00:00Z", "cwd": os.getcwd(), "sessionId": sid, "message": {"role": "user", "content": "hello"}}) + "\n")
        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-sonnet-4-6", "permissionMode": "default"})
        emit({"type": "rate_limit_event", "rate_limit_info": {"status": "allowed_warning", "rateLimitType": "five_hour", "utilization": 0.9, "folder": folder}})
        emit({"type": "assistant", "uuid": "a-" + sid, "message": {"id": "m-" + sid, "model": "claude-sonnet-4-6", "content": [{"type": "text", "text": "FOLDER:" + folder}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "FOLDER:" + folder, "num_turns": 1, "total_cost_usd": 0})
`
	if err := os.WriteFile(script, []byte(code), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func envMap(env []string) map[string]string {
	out := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

const daemonToken = "sk-ant-oat01-DaemonsOwnTokenForTheDefaultAccount0123456789"

func newAccountsManager(t *testing.T, dir string, cfgEnv map[string]string) *Manager {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", daemonToken)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN_FILE", "")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-api03-daemon-environment")
	mgr := NewManager(Config{
		ClaudePath: writeFakeClaudeAccountsBin(t, dir),
		StateDir:   filepath.Join(dir, "state"),
		ConfigDir:  filepath.Join(dir, "config"),
		HomeDir:    dir,
		Env:        cfgEnv,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)
	return mgr
}

// A second account runs Claude in its own folder and with only the credentials it sets itself: never with
// the daemon's token or keys, which are the default account's.
func TestClaudeAccountKeepsItsOwnLogin(t *testing.T) {
	dir := t.TempDir()
	mgr := newAccountsManager(t, dir, map[string]string{"ANTHROPIC_AUTH_TOKEN": "config-file-token"})

	work, err := mgr.AddClaudeAccount("Work", "")
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(dir, ".claude-work")
	if work.ID != "claude-work" || work.Dir != wantDir || work.Default {
		t.Fatalf("added account = %+v, want id claude-work in %s", work, wantDir)
	}
	if st, err := os.Stat(wantDir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("the account's folder: %v %v", st, err)
	}

	env := envMap(mgr.claudeEnvOf("claude-work"))
	if env["CLAUDE_CONFIG_DIR"] != wantDir {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want %q", env["CLAUDE_CONFIG_DIR"], wantDir)
	}
	for _, k := range credentialVars {
		if v, ok := env[k]; ok {
			t.Fatalf("the second account got %s=%q from the daemon", k, v)
		}
	}
	def := envMap(mgr.claudeEnvOf("claude"))
	if def["CLAUDE_CODE_OAUTH_TOKEN"] != daemonToken || def["ANTHROPIC_AUTH_TOKEN"] != "config-file-token" {
		t.Fatalf("the default account lost its credentials: %v", def)
	}
	if _, ok := def["CLAUDE_CONFIG_DIR"]; ok {
		t.Fatalf("the default account got a folder: %q", def["CLAUDE_CONFIG_DIR"])
	}

	// Its own variables are its own.
	pc, _ := mgr.Providers.Get("claude-work")
	pc.Env = map[string]string{"ANTHROPIC_API_KEY": "sk-ant-api03-work", "ACCOUNT_VAR": "work"}
	if _, err := mgr.Providers.Upsert(pc); err != nil {
		t.Fatal(err)
	}
	env = envMap(mgr.claudeEnvOf("claude-work"))
	if env["ANTHROPIC_API_KEY"] != "sk-ant-api03-work" || env["ACCOUNT_VAR"] != "work" || env["CLAUDE_CODE_OAUTH_TOKEN"] != "" {
		t.Fatalf("account variables: %v", env)
	}

	// A terminal of it: its folder, and the credentials it does not set cleared (a terminal inherits the
	// daemon's environment).
	te := mgr.ClaudeTermEnvOf("claude-work")
	if te["CLAUDE_CONFIG_DIR"] != wantDir || te["ANTHROPIC_API_KEY"] != "sk-ant-api03-work" {
		t.Fatalf("terminal variables: %v", te)
	}
	for _, k := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN"} {
		if v, ok := te[k]; !ok || v != "" {
			t.Fatalf("terminal %s = %q (set: %v), want it cleared", k, v, ok)
		}
	}
	if dte := mgr.ClaudeTermEnv(); dte["CLAUDE_CODE_OAUTH_TOKEN"] != daemonToken || dte["CLAUDE_CONFIG_DIR"] != "" {
		t.Fatalf("default terminal variables: %v", dte)
	}

	// The folder stays the one it was added with, also when an app saves the provider without it.
	pc, _ = mgr.Providers.Get("claude-work")
	pc.ConfigDir = ""
	if saved, err := mgr.Providers.Upsert(pc); err != nil || saved.ConfigDir != "~/.claude-work" {
		t.Fatalf("saving without the folder: %+v %v", saved, err)
	}
	pc.ConfigDir = "~/elsewhere"
	if _, err := mgr.Providers.Upsert(pc); err == nil {
		t.Fatal("an account's folder changed")
	}
	if got := mgr.claudeAccount("claude-work").Dir; got != wantDir {
		t.Fatalf("folder now %q", got)
	}

	// Signed in separately: auth status runs in each folder.
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "who"), []byte("me@home"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if a := mgr.ClaudeAuthStatusOf(ctx, "claude-work"); a.LoggedIn {
		t.Fatalf("the new account is signed in already: %+v", a)
	}
	if err := os.WriteFile(filepath.Join(wantDir, "who"), []byte("me@work"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, d := mgr.ClaudeAuthStatusOf(ctx, "claude-work"), mgr.ClaudeAuthStatusOf(ctx, "claude"); a.Email != "me@work" || d.Email != "me@home" {
		t.Fatalf("signed in as %q and %q", a.Email, d.Email)
	}
}

func TestClaudeAccountsAddRenameRemove(t *testing.T) {
	dir := t.TempDir()
	mgr := newAccountsManager(t, dir, nil)

	if _, err := mgr.AddClaudeAccount("Work", ""); err != nil {
		t.Fatal(err)
	}
	again, err := mgr.AddClaudeAccount("  work  ", "")
	if err != nil || again.ID != "claude-work-2" || again.Dir != filepath.Join(dir, ".claude-work-2") {
		t.Fatalf("a second Work: %+v %v", again, err)
	}
	odd, err := mgr.AddClaudeAccount("Client · Ünïcode & Co.", "")
	if err != nil || odd.ID != "claude-client-n-code-co" || odd.Name != "Client · Ünïcode & Co." {
		t.Fatalf("a name with symbols: %+v %v", odd, err)
	}
	for _, bad := range []struct{ name, dir string }{
		{"", ""},
		{"Home", "~/.claude"},         // the default account's
		{"Copy", "~/.claude-work"},    // Work's
		{"All of it", "~"},            // the home folder itself
		{"Root", "/"},                 // the whole disk
		{"Long", "~/x\ny"},            // not one line
		{strings.Repeat("n", 61), ""}, // too long a name
	} {
		if a, err := mgr.AddClaudeAccount(bad.name, bad.dir); err == nil {
			t.Fatalf("AddClaudeAccount(%q, %q) = %+v, want an error", bad.name, bad.dir, a)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.AddClaudeAccount("File", "~/a-file"); err == nil {
		t.Fatal("a file became an account's folder")
	}

	// The apps see each account as an agent to start threads with.
	if err := mgr.RenameClaudeAccount("claude-work", "Client X"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RenameClaudeAccount("claude", "Personal"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RenameClaudeAccount("codex", "Nope"); err == nil {
		t.Fatal("renamed Codex as a Claude account")
	}
	agents := map[string]AgentProfile{}
	for _, a := range mgr.Agents() {
		agents[a.ID] = a
	}
	if a := agents["claude-work"]; a.Driver != "claude" || a.Name != "Claude Code · Client X" || a.Account != "Client X" || !a.Available ||
		!strings.Contains(strings.Join(a.Features, ","), "history") {
		t.Fatalf("the Work agent: %+v", a)
	}
	if a := agents["claude"]; a.Name != "Claude Code · Personal" || a.Account != "Personal" || !a.Available {
		t.Fatalf("the default agent: %+v", a)
	}
	accs := mgr.ClaudeAccounts()
	if len(accs) != 4 || accs[0].ID != "claude" || !accs[0].Default || accs[0].Name != "Personal" {
		t.Fatalf("accounts: %+v", accs)
	}

	// Off: listed, not available.
	pc, _ := mgr.Providers.Get("claude-work-2")
	pc.Enabled = false
	if _, err := mgr.Providers.Upsert(pc); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateAgentsCache()
	if a := mgr.Agent("claude-work-2"); a == nil || a.Available || mgr.ClaudeAccountEnabled("claude-work-2") {
		t.Fatalf("a switched-off account: %+v", a)
	}
	if !mgr.ClaudeAccountEnabled("claude") || !mgr.ClaudeAccountEnabled("claude-work") {
		t.Fatal("accounts that are on say they are off")
	}

	// Not removed while a thread runs as it; its folder stays when it is.
	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude-work", Cwd: dir, Title: "Work thread"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.RemoveClaudeAccount("claude-work"); err == nil || !strings.Contains(err.Error(), "1 thread") {
		t.Fatalf("removing an account in use: %v", err)
	}
	if err := mgr.Delete(context.Background(), s.Summary().ID); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RemoveClaudeAccount("claude-work"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude-work")); err != nil {
		t.Fatalf("the removed account's folder: %v", err)
	}
	if mgr.isClaudeAgent("claude-work") || mgr.Agent("claude-work") != nil {
		t.Fatal("the removed account is still an agent")
	}
	if err := mgr.RemoveClaudeAccount("claude"); err == nil {
		t.Fatal("removed the default account")
	}
	if err := mgr.RemoveClaudeAccount("codex"); err == nil {
		t.Fatal("removed Codex as a Claude account")
	}
}

// A thread of the second account runs as it from start to end: its folder, no daemon credentials, its own
// rate limits; a thread of the default account is as it always was.
func TestClaudeAccountThreadRunsInItsFolder(t *testing.T) {
	// Its real path: on macOS the temporary folder is behind a symlink (/var → /private/var), and Claude names
	// a conversation's project folder after the working directory it finds itself in, the real one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "env-out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE_ENV_OUT", out)
	mgr := newAccountsManager(t, dir, nil)
	work, err := mgr.AddClaudeAccount("Work", "")
	if err != nil {
		t.Fatal(err)
	}

	run := func(agent string) (Summary, map[string]*string) {
		t.Helper()
		s, err := mgr.Create(context.Background(), CreateParams{Agent: agent, Cwd: dir, Title: agent + " thread"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Prompt(PromptInput{Text: "hello"}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 10*time.Second, func() bool { return strings.HasPrefix(s.Summary().LastText, "FOLDER:") }, agent+" turn")
		sum := s.Summary()
		b, err := os.ReadFile(filepath.Join(out, sum.ID+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var env map[string]*string
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatal(err)
		}
		return sum, env
	}

	sum, env := run("claude-work")
	if sum.Agent != "claude-work" || sum.LastText != "FOLDER:"+work.Dir {
		t.Fatalf("work thread: agent %q, said %q", sum.Agent, sum.LastText)
	}
	if env["CLAUDE_CONFIG_DIR"] == nil || *env["CLAUDE_CONFIG_DIR"] != work.Dir || env["CLAUDE_CODE_OAUTH_TOKEN"] != nil || env["ANTHROPIC_API_KEY"] != nil {
		t.Fatalf("the work thread ran with %v", strEnv(env))
	}
	rl, _ := mgr.ClaudeRateLimitOf("claude-work")
	if !strings.Contains(string(rl), work.Dir) {
		t.Fatalf("work's rate limit: %s", rl)
	}
	if _, err := os.Stat(filepath.Join(work.Dir, "projects", claude.SanitizePath(dir), sum.ID+".jsonl")); err != nil {
		t.Fatalf("the work conversation is not in work's folder: %v", err)
	}

	// A fork runs as the same account (the conversation it continues is in that account's folder).
	fork, _, err := mgr.Fork(context.Background(), sum.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if fs := fork.Summary(); fs.Agent != "claude-work" || fs.Driver != "claude" || fs.Account != "Work" {
		t.Fatalf("the fork: agent %q, driver %q, account %q", fs.Agent, fs.Driver, fs.Account)
	}
	if _, err := fork.Prompt(PromptInput{Text: "and again"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, func() bool { return strings.HasPrefix(fork.Summary().LastText, "FOLDER:") }, "fork turn")
	if got := fork.Summary().LastText; got != "FOLDER:"+work.Dir {
		t.Fatalf("the fork ran in %q", got)
	}

	sum, env = run("claude")
	defDir := filepath.Join(dir, ".claude")
	if sum.LastText != "FOLDER:"+defDir || env["CLAUDE_CONFIG_DIR"] != nil || env["CLAUDE_CODE_OAUTH_TOKEN"] == nil || *env["CLAUDE_CODE_OAUTH_TOKEN"] != daemonToken {
		t.Fatalf("default thread said %q and ran with %v", sum.LastText, strEnv(env))
	}
	rl, _ = mgr.ClaudeRateLimitOf("claude")
	wrl, _ := mgr.ClaudeRateLimitOf("claude-work")
	if !strings.Contains(string(rl), `"`+defDir+`"`) || !strings.Contains(string(wrl), work.Dir) {
		t.Fatalf("rate limits mixed up: default %s, work %s", rl, wrl)
	}
}

func strEnv(env map[string]*string) map[string]string {
	out := map[string]string{}
	for k, v := range env {
		if v != nil {
			out[k] = *v
		} else {
			out[k] = "<unset>"
		}
	}
	return out
}

// Each account's conversations are in its folder: history lists them as that account's, and opening one
// finds it there.
func TestClaudeAccountsHistoryPerFolder(t *testing.T) {
	dir := nonTmpTestDir(t, "claude-accounts-history")
	mgr := newAccountsManager(t, dir, nil)
	if _, err := mgr.AddClaudeAccount("Work", ""); err != nil {
		t.Fatal(err)
	}
	cwd := "/home/demo/proj"
	write := func(folder, id, text string) string {
		t.Helper()
		p := filepath.Join(dir, folder, "projects", claude.SanitizePath(cwd), id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"user","timestamp":"2026-12-18T03:00:00Z","cwd":"` + cwd + `","sessionId":"` + id + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
		if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	homeID, workID := "aaaaaaaa-1111-4111-8111-111111111111", "bbbbbbbb-2222-4222-8222-222222222222"
	write(".claude", homeID, "HOME_NEEDLE_31 at home")
	workPath := write(".claude-work", workID, "WORK_NEEDLE_47 at work")

	agents := map[string]string{}
	for _, h := range mgr.History(context.Background(), true) {
		agents[h.ID] = h.Agent
	}
	if agents[homeID] != "claude" || agents[workID] != "claude-work" {
		t.Fatalf("history agents: %v", agents)
	}
	if p, err := mgr.claudeTranscript(workID, cwd); err != nil || p != workPath {
		t.Fatalf("the work conversation: %q %v", p, err)
	}
	found := false
	for _, h := range mgr.GlobalSearch(context.Background(), "WORK_NEEDLE_47", "", 20) {
		if h.SessionID == workID {
			found = true
			if h.Agent != "claude-work" {
				t.Fatalf("the work hit says agent %q", h.Agent)
			}
		}
	}
	if !found {
		t.Fatal("search did not find the work conversation")
	}
	if got := mgr.claudeAccountOfPath(workPath); got != "claude-work" {
		t.Fatalf("claudeAccountOfPath = %q", got)
	}
}

// Upsert keeps a folder only for Claude.
func TestProviderConfigDirIsForClaude(t *testing.T) {
	st, err := providers.Open(filepath.Join(t.TempDir(), "providers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(providers.ProviderConfig{ID: "x", Driver: "acp", Command: "x", ConfigDir: "~/.x"}); err == nil {
		t.Fatal("an ACP provider got a config folder")
	}
}

// The apps show the folder an account will get before it is added (utils/claudeAccounts.ts slugPreview,
// tested with the same names).
func TestAccountSlug(t *testing.T) {
	for name, want := range map[string]string{
		"Work":                      "work",
		"  work  ":                  "work",
		"Client · Ünïcode & Co.":    "client-n-code-co",
		"":                          "account",
		"···":                       "account",
		"abcdefghijklmnopqrstuvw x": "abcdefghijklmnopqrstuvw",
	} {
		if got := accountSlug(name); got != want {
			t.Errorf("accountSlug(%q) = %q, want %q", name, got, want)
		}
	}
}
