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
)

// A fake Claude Code that, on each prompt, asks permission for a removal its
// safety check flags (as Claude Code does even with permissions bypassed),
// records the answer it gets, and finishes the turn.
func writeFakeClaudeSafetyPromptBin(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude-safety.py")
	code := `#!/usr/bin/env python3
import json, os, sys

if "--version" in sys.argv:
    print("2.1.336 (Claude Code)")
    sys.exit(0)

out = os.environ["FAKE_CLAUDE_ANSWERS"]
sid = "22222222-2222-4222-8222-222222222222"
for i, arg in enumerate(sys.argv):
    if arg in ("--resume", "--session-id") and i + 1 < len(sys.argv):
        sid = sys.argv[i + 1]

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

mode = "bypassPermissions" if "--dangerously-skip-permissions" in sys.argv else "default"
n = 0
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    t = msg.get("type")
    if t == "control_request":
        rid = msg["request_id"]
        body = {}
        if msg["request"]["subtype"] == "initialize":
            body = {"models": [{"value": "default", "displayName": "Sonnet", "description": "Sonnet"}], "commands": []}
        emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": body}})
    elif t == "control_response":
        r = msg["response"]
        with open(out, "a") as f:
            f.write(json.dumps({"request_id": r.get("request_id"), "response": r.get("response")}) + "\n")
        behavior = (r.get("response") or {}).get("behavior")
        emit({"type": "assistant", "uuid": "a-%d" % n, "message": {"id": "m-%d" % n, "model": "claude-sonnet-4-6", "content": [{"type": "text", "text": "DONE:%s" % behavior}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "DONE:%s" % behavior, "num_turns": 1, "total_cost_usd": 0})
    elif t == "user":
        n += 1
        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-sonnet-4-6", "permissionMode": mode})
        emit({"type": "control_request", "request_id": "perm-%d" % n, "request": {
            "subtype": "can_use_tool",
            "tool_name": "Bash",
            "input": {"command": "d=/tmp/x; rm \"$d/$l\"", "description": "Remove the stale lock"},
            "tool_use_id": "toolu_%d" % n,
            "decision_reason": "Dangerous rm operation on possibly-empty variable path: \"$d/$l\" in ` + "`" + `rm \"$d/$l\"` + "`" + ` (rewrite it as \"${d:?}/${l:?}\" or use a literal path)",
            "decision_reason_type": "safetyCheck",
            "suppress_always_allow_rule": True,
        }})
`
	if err := os.WriteFile(script, []byte(code), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

type fakeAnswer struct {
	RequestID string         `json:"request_id"`
	Response  map[string]any `json:"response"`
}

func readFakeAnswers(t *testing.T, path string) []fakeAnswer {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []fakeAnswer
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var a fakeAnswer
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatalf("bad answer line %q: %v", line, err)
		}
		out = append(out, a)
	}
	return out
}

func startSafetyPromptThread(t *testing.T, skip bool) (*Session, string) {
	t.Helper()
	dir := t.TempDir()
	answers := filepath.Join(dir, "answers.jsonl")
	t.Setenv("FAKE_CLAUDE_ANSWERS", answers)
	mgr := NewManager(Config{
		ClaudePath: writeFakeClaudeSafetyPromptBin(t, dir),
		StateDir:   filepath.Join(dir, "state"),
		ConfigDir:  filepath.Join(dir, "config"),
		HomeDir:    dir,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)
	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "Unattended", Flags: Flags{SkipPermissions: &skip}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Prompt(PromptInput{Text: "clean up the stale lock"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitUntil(t, 5*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.perms) == 1
	}, "the safety prompt")
	return s, answers
}

func onlyPerm(t *testing.T, s *Session) *Item {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *Item
	for _, it := range s.tr.Items {
		if it.Kind == "perm" && it.Perm != nil {
			if found != nil {
				t.Fatalf("more than one prompt in the thread")
			}
			found = it
		}
	}
	if found == nil {
		t.Fatal("no prompt in the thread")
	}
	return found
}

func pendingReqID(s *Session) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.perms {
		return id
	}
	return ""
}

// With permissions bypassed, a prompt Claude Code still asks for (a removal
// its safety check flags) is refused once it has gone unanswered for the
// set time, and Claude is told why, so a turn no one watches goes on.
func TestClaudeUnattendedSafetyPromptIsRefused(t *testing.T) {
	old := claude.UnattendedRefusal
	claude.UnattendedRefusal = 300 * time.Millisecond
	defer func() { claude.UnattendedRefusal = old }()

	s, answers := startSafetyPromptThread(t, true)
	waitUntil(t, 5*time.Second, func() bool { return len(readFakeAnswers(t, answers)) == 1 }, "Claude to get an answer")
	got := readFakeAnswers(t, answers)[0]
	if got.RequestID != "perm-1" || got.Response["behavior"] != "deny" {
		t.Fatalf("answer = %+v, want a refusal of perm-1", got)
	}
	msg, _ := got.Response["message"].(string)
	for _, want := range []string{"refused automatically, not by the user", "no one answered the prompt within 300ms", "NOT run", "What was flagged: Dangerous rm operation", "${d:?}/${l:?}"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "the user said") {
		t.Errorf("refusal message passes off the note as the user's words:\n%s", msg)
	}
	waitUntil(t, 5*time.Second, func() bool { return strings.Contains(s.Summary().LastText, "DONE:deny") }, "the turn to go on")

	it := onlyPerm(t, s)
	if it.State != "resolved" || it.Perm.Chosen != "deny" {
		t.Fatalf("prompt = state %q chosen %q, want resolved/deny", it.State, it.Perm.Chosen)
	}
	var note struct {
		Unanswered bool  `json:"unanswered"`
		AfterMs    int64 `json:"afterMs"`
	}
	if err := json.Unmarshal(it.Perm.Answer, &note); err != nil || !note.Unanswered || note.AfterMs != 300 {
		t.Fatalf("prompt answer = %s (%v), want unanswered after 300ms", it.Perm.Answer, err)
	}
	if n := s.Summary().Pending; n != 0 {
		t.Fatalf("pending prompts = %d, want 0", n)
	}
}

// Without the bypass, Claude Code asks about everything it is not allowed to
// do, and those prompts wait for the user as before.
func TestClaudeSafetyPromptWaitsWhenAsking(t *testing.T) {
	old := claude.UnattendedRefusal
	claude.UnattendedRefusal = 200 * time.Millisecond
	defer func() { claude.UnattendedRefusal = old }()

	s, answers := startSafetyPromptThread(t, false)
	time.Sleep(800 * time.Millisecond)
	if got := readFakeAnswers(t, answers); len(got) != 0 {
		t.Fatalf("Claude got %+v while the prompt should still wait", got)
	}
	reqID := pendingReqID(s)
	if reqID == "" {
		t.Fatal("the prompt is no longer pending")
	}
	if err := s.RespondPermission(reqID, "allow"); err != nil {
		t.Fatalf("RespondPermission: %v", err)
	}
	waitUntil(t, 5*time.Second, func() bool { return len(readFakeAnswers(t, answers)) == 1 }, "Claude to get the answer")
	if got := readFakeAnswers(t, answers)[0]; got.Response["behavior"] != "allow" {
		t.Fatalf("answer = %+v, want allow", got)
	}
}

// An answer given in time is the one Claude gets; the timer does nothing later.
func TestClaudeAnsweredSafetyPromptIsNotRefusedLater(t *testing.T) {
	old := claude.UnattendedRefusal
	claude.UnattendedRefusal = 400 * time.Millisecond
	defer func() { claude.UnattendedRefusal = old }()

	s, answers := startSafetyPromptThread(t, true)
	reqID := pendingReqID(s)
	if err := s.RespondPermission(reqID, "allow"); err != nil {
		t.Fatalf("RespondPermission: %v", err)
	}
	time.Sleep(900 * time.Millisecond)
	got := readFakeAnswers(t, answers)
	if len(got) != 1 || got[0].Response["behavior"] != "allow" {
		t.Fatalf("answers = %+v, want one allow", got)
	}
	it := onlyPerm(t, s)
	if it.Perm.Chosen != "allow" || len(it.Perm.Answer) != 0 {
		t.Fatalf("prompt = chosen %q answer %s, want allow and no note", it.Perm.Chosen, it.Perm.Answer)
	}
}

// With ClaudeAutoApproveSafety enabled, a safety prompt asked in bypassPermissions
// mode is approved immediately with no notification and no refusal timer.
func TestClaudeAutoApproveSafetyApprovesWithoutNotification(t *testing.T) {
	old := claude.UnattendedRefusal
	claude.UnattendedRefusal = 200 * time.Millisecond
	defer func() { claude.UnattendedRefusal = old }()

	dir := t.TempDir()
	answers := filepath.Join(dir, "answers.jsonl")
	t.Setenv("FAKE_CLAUDE_ANSWERS", answers)
	mgr := NewManager(Config{
		ClaudePath:              writeFakeClaudeSafetyPromptBin(t, dir),
		StateDir:                filepath.Join(dir, "state"),
		ConfigDir:               filepath.Join(dir, "config"),
		HomeDir:                 dir,
		ClaudeAutoApproveSafety: true,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)

	skip := true
	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "AutoSafety", Flags: Flags{SkipPermissions: &skip}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Prompt(PromptInput{Text: "clean up the stale lock"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitUntil(t, 5*time.Second, func() bool { return len(readFakeAnswers(t, answers)) == 1 }, "Claude to get auto-approval")
	got := readFakeAnswers(t, answers)[0]
	if got.RequestID != "perm-1" || got.Response["behavior"] != "allow" {
		t.Fatalf("answer = %+v, want allow for perm-1", got)
	}
	waitUntil(t, 5*time.Second, func() bool { return strings.Contains(s.Summary().LastText, "DONE:allow") }, "the turn to finish with allow")

	it := onlyPerm(t, s)
	if it.State != "resolved" || it.Perm.Chosen != "allow" {
		t.Fatalf("prompt = state %q chosen %q, want resolved/allow", it.State, it.Perm.Chosen)
	}
	if n := s.Summary().Pending; n != 0 {
		t.Fatalf("pending prompts = %d, want 0", n)
	}
	for _, n := range mgr.NotificationsSince(0) {
		if n.Kind == "permission" {
			t.Fatalf("unexpected permission notification: %+v", n)
		}
	}
}

// Even with ClaudeAutoApproveSafety enabled, a session NOT in bypassPermissions
// mode still asks the user normally.
func TestClaudeAutoApproveSafetyStillAsksWhenNotBypassing(t *testing.T) {
	dir := t.TempDir()
	answers := filepath.Join(dir, "answers.jsonl")
	t.Setenv("FAKE_CLAUDE_ANSWERS", answers)
	mgr := NewManager(Config{
		ClaudePath:              writeFakeClaudeSafetyPromptBin(t, dir),
		StateDir:                filepath.Join(dir, "state"),
		ConfigDir:               filepath.Join(dir, "config"),
		HomeDir:                 dir,
		ClaudeAutoApproveSafety: true,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)

	skip := false
	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "AskMode", Flags: Flags{SkipPermissions: &skip}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Prompt(PromptInput{Text: "clean up the stale lock"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitUntil(t, 5*time.Second, func() bool { return pendingReqID(s) != "" }, "prompt to wait")
	time.Sleep(400 * time.Millisecond)
	if got := readFakeAnswers(t, answers); len(got) != 0 {
		t.Fatalf("expected prompt to wait in asking mode, got %+v", got)
	}
}
