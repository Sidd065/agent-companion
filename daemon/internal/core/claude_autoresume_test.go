package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeClaudeAutoResumeBin(t *testing.T, dir string, stateFile string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude.py")
	code := `#!/usr/bin/env python3
import json, os, sys, time

if "--version" in sys.argv:
    print("2.1.332 (Claude Code)")
    sys.exit(0)

state_file = os.environ["FAKE_CLAUDE_STATE"]
mode = os.environ.get("FAKE_CLAUDE_MODE", "block_first_zero_output")
reset_offset = float(os.environ.get("FAKE_CLAUDE_RESET_OFFSET", "0.25"))

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def load_state():
    if os.path.exists(state_file):
        with open(state_file) as f:
            return json.load(f)
    return {"calls": 0, "prompts": []}

def save_state(st):
    with open(state_file, "w") as f:
        json.dump(st, f)

sid = "11111111-1111-4111-8111-111111111111"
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
        if sub == "initialize":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "models": [{"value": "default", "displayName": "Sonnet", "description": "Sonnet"}],
                        "commands": [],
                    },
                },
            })
        else:
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
    elif t == "user":
        content = msg.get("message", {}).get("content", [])
        text = ""
        for b in content:
            if b.get("type") == "text":
                text += b.get("text", "")
        st = load_state()
        st["calls"] += 1
        st["prompts"].append(text)
        save_state(st)
        call_n = st["calls"]

        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-sonnet-4-6", "permissionMode": "default"})
        if call_n == 1 and mode in ("block_first_zero_output", "block_first_partial_output", "block_weekly"):
            if mode == "block_first_partial_output":
                emit({
                    "type": "assistant",
                    "uuid": "a-partial",
                    "message": {
                        "id": "m-partial",
                        "model": "claude-sonnet-4-6",
                        "content": [{"type": "text", "text": "Step 1 complete before limit."}],
                    },
                })
            rl_type = "seven_day" if mode == "block_weekly" else "five_hour"
            resets_at = int(time.time() + (86400 if mode == "block_weekly" else reset_offset))
            emit({
                "type": "rate_limit_event",
                "rate_limit_info": {
                    "status": "rejected",
                    "rateLimitType": rl_type,
                    "resetsAt": resets_at,
                    "isUsingOverage": False,
                    "lowPriorityOffer": "treatment",
                },
            })
            emit({
                "type": "assistant",
                "uuid": "a-err",
                "error": "rate_limit",
                "message": {
                    "id": "m-err",
                    "model": "<synthetic>",
                    "content": [{"type": "text", "text": "You've hit your limit · resets soon"}],
                },
            })
            emit({
                "type": "result",
                "subtype": "success",
                "is_error": True,
                "result": "You've hit your limit · resets soon",
                "num_turns": 1,
                "total_cost_usd": 0,
            })
        else:
            emit({
                "type": "rate_limit_event",
                "rate_limit_info": {"status": "allowed", "rateLimitType": "five_hour"},
            })
            emit({
                "type": "assistant",
                "uuid": f"a-ok-{call_n}",
                "message": {
                    "id": f"m-ok-{call_n}",
                    "model": "claude-sonnet-4-6",
                    "content": [{"type": "text", "text": f"RESUMED_OK:{text}"}],
                },
            })
            emit({
                "type": "result",
                "subtype": "success",
                "is_error": False,
                "result": f"RESUMED_OK:{text}",
                "num_turns": 1,
                "total_cost_usd": 0,
            })
`
	if err := os.WriteFile(script, []byte(code), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestClaudeAutoResumeResendsBlockedPromptOnZeroOutput(t *testing.T) {
	oldBuf, oldMin, oldGrace := ClaudeAutoResumeBuffer, ClaudeMinRetryDelay, ClaudeRestartGraceDelay
	ClaudeAutoResumeBuffer = 30 * time.Millisecond
	ClaudeMinRetryDelay = 20 * time.Millisecond
	ClaudeRestartGraceDelay = 30 * time.Millisecond
	defer func() {
		ClaudeAutoResumeBuffer, ClaudeMinRetryDelay, ClaudeRestartGraceDelay = oldBuf, oldMin, oldGrace
	}()

	dir := t.TempDir()
	stateFile := filepath.Join(dir, "fake-state.json")
	fakeBin := writeFakeClaudeAutoResumeBin(t, dir, stateFile)
	t.Setenv("FAKE_CLAUDE_STATE", stateFile)
	t.Setenv("FAKE_CLAUDE_MODE", "block_first_zero_output")
	t.Setenv("FAKE_CLAUDE_RESET_OFFSET", "1")

	mgr := NewManager(Config{
		ClaudePath:       fakeBin,
		ClaudeAutoResume: true,
		StateDir:         filepath.Join(dir, "state"),
		ConfigDir:        filepath.Join(dir, "config"),
		HomeDir:          dir,
	}, NewHub())
	defer mgr.Shutdown()

	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "Limit Test"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !s.Summary().AutoResumeEnabled {
		t.Fatal("expected AutoResumeEnabled inherited from Config.ClaudeAutoResume")
	}

	if _, err := s.Prompt(PromptInput{Text: "Refactor billing parser"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	// Wait for turn 1 to hit the 5h limit and arm auto-resume with the exact blocked prompt.
	waitUntil(t, 4*time.Second, func() bool {
		sum := s.Summary()
		return sum.AutoResumeAt > 0 && sum.LowPriorityOffer && sum.AutoResumePending == "Refactor billing parser"
	}, "auto-resume armed with blocked prompt")

	// Wait for timer to fire and fake Claude to complete the auto-resumed turn.
	waitUntil(t, 5*time.Second, func() bool {
		sum := s.Summary()
		return sum.AutoResumeAt == 0 && strings.Contains(sum.LastText, "RESUMED_OK:Refactor billing parser")
	}, "auto-resume fired and completed")
}

func TestClaudeAutoResumeSendsContinueAfterPartialOutputAndSupportsCustomPrompt(t *testing.T) {
	oldBuf := ClaudeAutoResumeBuffer
	ClaudeAutoResumeBuffer = 30 * time.Second
	defer func() { ClaudeAutoResumeBuffer = oldBuf }()

	dir := t.TempDir()
	stateFile := filepath.Join(dir, "fake-state.json")
	fakeBin := writeFakeClaudeAutoResumeBin(t, dir, stateFile)
	t.Setenv("FAKE_CLAUDE_STATE", stateFile)
	t.Setenv("FAKE_CLAUDE_MODE", "block_first_partial_output")
	t.Setenv("FAKE_CLAUDE_RESET_OFFSET", "60")

	mgr := NewManager(Config{
		ClaudePath:       fakeBin,
		ClaudeAutoResume: true,
		StateDir:         filepath.Join(dir, "state"),
		ConfigDir:        filepath.Join(dir, "config"),
		HomeDir:          dir,
	}, NewHub())
	defer mgr.Shutdown()

	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prompt(PromptInput{Text: "Run full migration"}); err != nil {
		t.Fatal(err)
	}

	// Partial output was produced before rate limit -> pending resume prompt must be "Continue".
	waitUntil(t, 4*time.Second, func() bool {
		sum := s.Summary()
		return sum.AutoResumeAt > 0 && sum.AutoResumePending == "Continue"
	}, "auto-resume armed with Continue after partial output")

	// Custom prompt updates AutoResumePending live.
	custom := "Finish step 2 and run tests"
	sum, err := s.ConfigureAutoResume(AutoResumeOptions{Prompt: &custom})
	if err != nil {
		t.Fatal(err)
	}
	if sum.AutoResumePrompt != custom || sum.AutoResumePending != custom {
		t.Fatalf("expected custom prompt reflected in summary, got %+v", sum)
	}

	// CancelPending clears timer while keeping sticky toggle enabled.
	sum, err = s.ConfigureAutoResume(AutoResumeOptions{CancelPending: true})
	if err != nil {
		t.Fatal(err)
	}
	if sum.AutoResumeAt != 0 || !sum.AutoResumeEnabled {
		t.Fatalf("expected AutoResumeAt=0 and AutoResumeEnabled=true, got %+v", sum)
	}

	// ResumeNow fires immediately using custom prompt.
	if _, err := s.ConfigureAutoResume(AutoResumeOptions{ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 4*time.Second, func() bool {
		return strings.Contains(s.Summary().LastText, "RESUMED_OK:Finish step 2 and run tests")
	}, "ResumeNow fired custom prompt")
}

func TestClaudeAutoResumePersistsAcrossDaemonRestart(t *testing.T) {
	oldGrace := ClaudeRestartGraceDelay
	ClaudeRestartGraceDelay = 50 * time.Millisecond
	defer func() { ClaudeRestartGraceDelay = oldGrace }()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	cfgDir := filepath.Join(dir, "config")
	stateFile := filepath.Join(dir, "fake-state.json")
	fakeBin := writeFakeClaudeAutoResumeBin(t, dir, stateFile)
	t.Setenv("FAKE_CLAUDE_STATE", stateFile)
	t.Setenv("FAKE_CLAUDE_MODE", "normal")

	mgr1 := NewManager(Config{ClaudePath: fakeBin, StateDir: stateDir, ConfigDir: cfgDir, HomeDir: dir}, NewHub())
	s1, err := mgr1.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "Persist Test"})
	if err != nil {
		t.Fatal(err)
	}
	sid := s1.ID()
	prompt := "Continue after restart"
	_, err = s1.ConfigureAutoResume(AutoResumeOptions{
		Schedule:     true,
		DelaySeconds: 1,
		Prompt:       &prompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Shut down Manager 1 before timer fires.
	mgr1.Shutdown()

	// Wait past the scheduled timestamp, then start Manager 2.
	time.Sleep(1100 * time.Millisecond)
	mgr2 := NewManager(Config{ClaudePath: fakeBin, StateDir: stateDir, ConfigDir: cfgDir, HomeDir: dir}, NewHub())
	defer mgr2.Shutdown()

	s2 := mgr2.Get(sid)
	if s2 == nil {
		t.Fatalf("session %s missing after restart", sid)
	}
	waitUntil(t, 5*time.Second, func() bool {
		sum := s2.Summary()
		return sum.AutoResumeAt == 0 && strings.Contains(sum.LastText, "RESUMED_OK:Continue after restart")
	}, "persisted auto-resume fired after daemon restart")
}

func TestClaudeAutoResumeWeeklyLimitDoesNotAutoArm(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "fake-state.json")
	fakeBin := writeFakeClaudeAutoResumeBin(t, dir, stateFile)
	t.Setenv("FAKE_CLAUDE_STATE", stateFile)
	t.Setenv("FAKE_CLAUDE_MODE", "block_weekly")

	mgr := NewManager(Config{
		ClaudePath:       fakeBin,
		ClaudeAutoResume: true,
		StateDir:         filepath.Join(dir, "state"),
		ConfigDir:        filepath.Join(dir, "config"),
		HomeDir:          dir,
	}, NewHub())
	defer mgr.Shutdown()

	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prompt(PromptInput{Text: "Build feature"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 4*time.Second, func() bool {
		sum := s.Summary()
		return sum.State == "idle" && sum.RateLimitType == "seven_day" && sum.RateLimitedUntil > 0
	}, "weekly limit recorded")
	if got := s.Summary().AutoResumeAt; got != 0 {
		t.Fatalf("expected seven_day limit NOT to auto-arm, got AutoResumeAt=%d", got)
	}
	_ = fmt.Sprintf("verified weekly limit")
}
