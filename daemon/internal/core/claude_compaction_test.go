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

// A stand-in claude that writes down the arguments it was started with and answers a turn with "OK".
func writeFakeClaudeArgsBin(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude.py")
	code := `#!/usr/bin/env python3
import json, os, sys
if "--version" in sys.argv:
    print("2.1.336 (Claude Code)")
    sys.exit(0)
with open(os.environ["FAKE_CLAUDE_ARGS_OUT"], "a") as f:
    f.write(json.dumps(sys.argv[1:]) + "\n")
def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
sid = "unknown"
for i, a in enumerate(sys.argv):
    if a in ("--resume", "--session-id") and i + 1 < len(sys.argv):
        sid = sys.argv[i + 1]
for line in sys.stdin:
    if not line.strip():
        continue
    msg = json.loads(line)
    if msg.get("type") == "control_request":
        resp = {"models": [], "commands": []} if msg["request"]["subtype"] == "initialize" else {}
        emit({"type": "control_response", "response": {"subtype": "success", "request_id": msg["request_id"], "response": resp}})
    elif msg.get("type") == "user":
        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-sonnet-4-6", "permissionMode": "default"})
        emit({"type": "assistant", "uuid": "a-ok", "message": {"id": "m-ok", "model": "claude-sonnet-4-6", "content": [{"type": "text", "text": "OK"}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "OK", "num_turns": 1, "total_cost_usd": 0})
`
	if err := os.WriteFile(script, []byte(code), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

const compactedSID = "cccccccc-1111-4222-8333-444444444444"

// A conversation Claude compacted: u1 a1 u2 a2, then the compaction (c1) and its summary, then u3 a3.
func writeCompactedTranscript(t *testing.T, home, cwd string) {
	t.Helper()
	m := func(uuid string, parent any, typ, role, text string, extra map[string]any) map[string]any {
		e := map[string]any{"parentUuid": parent, "isSidechain": false, "type": typ, "uuid": uuid, "cwd": cwd,
			"sessionId": compactedSID, "timestamp": "2026-12-18T10:00:00Z"}
		if role != "" {
			e["message"] = map[string]any{"role": role, "content": text}
		}
		for k, v := range extra {
			e[k] = v
		}
		return e
	}
	entries := []map[string]any{
		m("u1", nil, "user", "user", "first question", nil),
		m("a1", "u1", "assistant", "assistant", "first answer", nil),
		m("u2", "a1", "user", "user", "second question", nil),
		m("a2", "u2", "assistant", "assistant", "second answer", nil),
		m("c1", nil, "system", "", "", map[string]any{"subtype": "compact_boundary", "logicalParentUuid": "a2", "content": "Conversation compacted"}),
		m("sum", "c1", "user", "user", "summary of the first two exchanges", map[string]any{"isCompactSummary": true}),
		m("u3", "sum", "user", "user", "third question", nil),
		m("a3", "u3", "assistant", "assistant", "third answer", nil),
	}
	p := filepath.Join(home, ".claude", "projects", claude.SanitizePath(cwd), compactedSID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		j, _ := json.Marshal(e)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func compactedSession(t *testing.T) (*Manager, *Session, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(dir, "proj")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	argsOut := filepath.Join(dir, "args.jsonl")
	t.Setenv("FAKE_CLAUDE_ARGS_OUT", argsOut)
	writeCompactedTranscript(t, dir, cwd)
	mgr := NewManager(Config{ClaudePath: writeFakeClaudeArgsBin(t, dir), StateDir: filepath.Join(dir, "state"),
		ConfigDir: filepath.Join(dir, "config"), HomeDir: dir}, NewHub())
	t.Cleanup(mgr.Shutdown)
	s, err := mgr.Open(context.Background(), compactedSID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.replayClaude(); err != nil {
		t.Fatal(err)
	}
	return mgr, s, argsOut
}

func itemWithRef(t *testing.T, s *Session, ref string) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.tr.Items {
		if it.Ref == ref {
			return it.ID
		}
	}
	t.Fatalf("no item for %s", ref)
	return ""
}

// Rewinding (or editing) a message from before Claude compacted the conversation is refused: Claude could
// never resume there. A message after the compaction can be rewound to.
func TestClaudeRewindRefusedBeforeCompaction(t *testing.T) {
	mgr, s, _ := compactedSession(t)
	ctx := context.Background()
	_, err := mgr.Rewind(ctx, compactedSID, itemWithRef(t, s, "u2"), true)
	if err == nil || !strings.Contains(err.Error(), "compacted") {
		t.Fatalf("rewinding before the compaction: %v", err)
	}
	s.mu.Lock()
	ra := s.meta.ResumeAt
	s.mu.Unlock()
	if ra != "" {
		t.Fatalf("a refused rewind left a resume point: %q", ra)
	}
	if _, err := mgr.Rewind(ctx, compactedSID, itemWithRef(t, s, "u3"), true); err != nil {
		t.Fatalf("rewinding after the compaction: %v", err)
	}
	s.mu.Lock()
	ra = s.meta.ResumeAt
	s.mu.Unlock()
	if ra != "sum" {
		t.Fatalf("resume point %q, want the summary (sum)", ra)
	}
}

// A thread an older daemon rewound to before a compaction (every start ended at once with "No message found
// with message.uuid") starts again: from Claude's latest message, with a note saying why.
func TestClaudeStartDropsResumePointLostToCompaction(t *testing.T) {
	_, s, argsOut := compactedSession(t)
	s.mu.Lock()
	s.meta.ResumeAt = "a1"
	s.mu.Unlock()
	if _, err := s.Prompt(PromptInput{Text: "the new question"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, func() bool { return s.Summary().LastText == "OK" }, "the turn")
	b, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var args []string
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &args); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "--resume-session-at") || !strings.Contains(joined, "--resume "+compactedSID) {
		t.Fatalf("claude was started with %s", joined)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta.ResumeAt != "" {
		t.Fatalf("resume point still %q", s.meta.ResumeAt)
	}
	noted := false
	for _, it := range s.tr.Items {
		if it.Kind == "notice" && strings.Contains(it.Text, "compacted this conversation") {
			noted = true
		}
	}
	if !noted {
		t.Fatal("no note on the thread")
	}
}

// A resume point Claude still has is kept and passed on.
func TestClaudeStartKeepsResumePointAfterCompaction(t *testing.T) {
	_, s, argsOut := compactedSession(t)
	s.mu.Lock()
	s.meta.ResumeAt = "sum"
	s.mu.Unlock()
	if _, err := s.Prompt(PromptInput{Text: "from the summary"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, func() bool { return s.Summary().LastText == "OK" }, "the turn")
	b, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"--resume-session-at", "sum"`) {
		t.Fatalf("claude was started with %s", b)
	}
}
