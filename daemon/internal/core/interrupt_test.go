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

// ---- what counts as a schedule that is still to come ----

func toolItem(ts int64, name, status string, input, output any, content string) *Item {
	in, _ := json.Marshal(input)
	var out json.RawMessage
	if output != nil {
		out, _ = json.Marshal(output)
	}
	var c json.RawMessage
	if content != "" {
		c, _ = json.Marshal([]map[string]any{{"type": "content", "content": map[string]any{"type": "text", "text": content}}})
	}
	return &Item{ID: "tc:" + name + time.UnixMilli(ts).Format("150405.000"), Kind: "tool", Ts: ts,
		Tool: &Tool{CallID: name + "-call", Name: name, Status: status, Input: in, Output: out, Content: c}}
}

func TestPendingSchedules(t *testing.T) {
	min := int64(60 * 1000)
	hour := 60 * min
	day := 24 * hour
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local).UnixMilli()
	f := false
	recurring := func(ts int64, id string) *Item {
		return toolItem(ts, "CronCreate", "completed", map[string]any{"cron": "*/10 * * * *", "prompt": "Check the deploy and report"},
			map[string]any{"id": id, "recurring": true}, "Scheduled recurring job "+id+" (*/10 * * * *).")
	}

	t.Run("a recurring schedule is pending until it is deleted", func(t *testing.T) {
		items := []*Item{recurring(now-hour, "1a2b3c4d")}
		got := pendingSchedules(items, 0, now)
		if len(got) != 1 || got[0] != "*/10 * * * *: Check the deploy and report" {
			t.Fatalf("got %q", got)
		}
		items = append(items, toolItem(now-min, "CronDelete", "completed", map[string]any{"id": "1a2b3c4d"}, nil, "Cancelled job 1a2b3c4d."))
		if got := pendingSchedules(items, 0, now); len(got) != 0 {
			t.Fatalf("deleted, but still listed: %q", got)
		}
	})

	t.Run("deleting one leaves the other", func(t *testing.T) {
		items := []*Item{recurring(now-2*hour, "aaaaaaaa"), recurring(now-hour, "bbbbbbbb"),
			toolItem(now-min, "CronDelete", "completed", map[string]any{"id": "aaaaaaaa"}, nil, "")}
		if got := pendingSchedules(items, 0, now); len(got) != 1 {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a delete that failed deletes nothing", func(t *testing.T) {
		items := []*Item{recurring(now-hour, "1a2b3c4d"),
			toolItem(now-min, "CronDelete", "failed", map[string]any{"id": "1a2b3c4d"}, nil, "No such job")}
		if got := pendingSchedules(items, 0, now); len(got) != 1 {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("the id is found in the result text when the structured result is missing", func(t *testing.T) {
		create := toolItem(now-hour, "CronCreate", "completed", map[string]any{"cron": "7 * * * *", "prompt": "hourly"}, nil,
			"Scheduled recurring job 9f8e7d6c (7 * * * *). Session-only.")
		items := []*Item{create, toolItem(now-min, "CronDelete", "completed", map[string]any{"id": "9f8e7d6c"}, nil, "")}
		if got := pendingSchedules(items[:1], 0, now); len(got) != 1 {
			t.Fatalf("got %q", got)
		}
		if got := pendingSchedules(items, 0, now); len(got) != 0 {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a schedule that could not be made is not one", func(t *testing.T) {
		items := []*Item{toolItem(now-hour, "CronCreate", "failed", map[string]any{"cron": "* * * * *", "prompt": "x"}, nil, "error")}
		if got := pendingSchedules(items, 0, now); len(got) != 0 {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a recurring schedule ends by itself after seven days", func(t *testing.T) {
		if got := pendingSchedules([]*Item{recurring(now-6*day, "1a2b3c4d")}, 0, now); len(got) != 1 {
			t.Fatalf("six days old: %q", got)
		}
		if got := pendingSchedules([]*Item{recurring(now-8*day, "1a2b3c4d")}, 0, now); len(got) != 0 {
			t.Fatalf("eight days old: %q", got)
		}
	})

	t.Run("a one-off is pending until its time has come", func(t *testing.T) {
		due := now + 2*hour
		once := toolItem(now-hour, "CronCreate", "completed", map[string]any{"cron": "0 14 3 12 *", "prompt": "Check in on the training run", "recurring": f},
			map[string]any{"id": "64ca680b", "recurring": false, "nextFireAt": due}, "")
		got := pendingSchedules([]*Item{once}, 0, now)
		if len(got) != 1 || got[0] != "once at 14:00 on 3 Dec: Check in on the training run" {
			t.Fatalf("got %q", got)
		}
		if got := pendingSchedules([]*Item{once}, 0, due+10*min); len(got) != 0 {
			t.Fatalf("after its time: %q", got)
		}
	})

	t.Run("a one-off without a stated time is worked out from its cron line", func(t *testing.T) {
		// Made at 11:00 for 14:00 the same day.
		once := toolItem(now-hour, "CronCreate", "completed", map[string]any{"cron": "0 14 3 12 *", "prompt": "later", "recurring": f}, nil,
			"Scheduled one-shot task 64ca680b (0 14 3 12 *).")
		if got := pendingSchedules([]*Item{once}, 0, now); len(got) != 1 || !strings.HasPrefix(got[0], "once at 14:00 on 3 Dec") {
			t.Fatalf("got %q", got)
		}
		if got := pendingSchedules([]*Item{once}, 0, now+3*hour); len(got) != 0 {
			t.Fatalf("after its time: %q", got)
		}
	})

	t.Run("schedules of an earlier process are gone already", func(t *testing.T) {
		items := []*Item{recurring(now-2*hour, "1a2b3c4d")}
		if got := pendingSchedules(items, now-hour, now); len(got) != 0 {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("the next wake-up of a self-paced loop", func(t *testing.T) {
		wake := toolItem(now-10*min, "ScheduleWakeup", "completed", map[string]any{"delaySeconds": 1500, "reason": "watching the CI run", "prompt": "/loop check CI"},
			map[string]any{"scheduledFor": now + 15*min}, "")
		got := pendingSchedules([]*Item{wake}, 0, now)
		if len(got) != 1 || got[0] != "wake-up at 12:15: watching the CI run" {
			t.Fatalf("got %q", got)
		}
		if got := pendingSchedules([]*Item{wake}, 0, now+20*min); len(got) != 0 {
			t.Fatalf("after it fired: %q", got)
		}
		stopped := []*Item{wake, toolItem(now-min, "ScheduleWakeup", "completed", map[string]any{"stop": true}, nil, "Loop stopped")}
		if got := pendingSchedules(stopped, 0, now); len(got) != 0 {
			t.Fatalf("stopped loop: %q", got)
		}
		// Without the structured result the time comes from the delay, which is kept within a minute and an hour.
		plain := toolItem(now-10*min, "ScheduleWakeup", "completed", map[string]any{"delaySeconds": 99999, "reason": "long wait"}, nil, "")
		if got := pendingSchedules([]*Item{plain}, 0, now); len(got) != 1 || got[0] != "wake-up at 12:50: long wait" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestInterruptionDescribe(t *testing.T) {
	in := &Interruption{Turn: true, Tasks: []string{"deploy watch"}, Schedules: []string{"a", "b", "c", "d", "e"}}
	want := "the turn in progress; 1 background task (deploy watch); 5 scheduled prompts (a, b, c and 2 more)"
	if got := in.Describe(); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if !(*Interruption)(nil).Empty() || !(&Interruption{At: 5}).Empty() || in.Empty() {
		t.Fatal("Empty is wrong")
	}
}

// ---- a thread that holds something ----

func newHoldingTestManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "sessions"), 0o700)
	m := &Manager{cfg: Config{StateDir: dir, IdleHibernate: time.Minute}, hub: NewHub(), sessions: map[string]*Session{},
		stopCh: make(chan struct{}), liveWatches: map[string]*liveWatch{}}
	t.Cleanup(m.Shutdown)
	return m
}

func addLiveClaude(m *Manager, id, title string) *Session {
	s := newSession(m, SessionMeta{ID: id, Agent: "claude", Title: title})
	s.proc = &fakeProc{exited: make(chan struct{})}
	s.procSince = now() - 60*60*1000
	s.lastActivity = time.Now().Add(-2 * time.Hour)
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return s
}

func cronItem(prompt string) *Item {
	return toolItem(now()-10*60*1000, "CronCreate", "completed", map[string]any{"cron": "*/10 * * * *", "prompt": prompt},
		map[string]any{"id": "1a2b3c4d"}, "")
}

func lastNotice(s *Session) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.tr.Items) - 1; i >= 0; i-- {
		if s.tr.Items[i].Kind == "notice" {
			return s.tr.Items[i]
		}
	}
	return nil
}

func TestIdleCleanUpLeavesThreadsThatHoldASchedule(t *testing.T) {
	m := newHoldingTestManager(t)
	idle := addLiveClaude(m, "idle", "Nothing going on")
	holding := addLiveClaude(m, "holding", "Deploy watch")
	holding.tr.Items = append(holding.tr.Items, cronItem("Check the deploy"))

	if d := m.idleFor(idle); d < time.Hour {
		t.Fatalf("an idle thread should be closable, idleFor = %v", d)
	}
	if d := m.idleFor(holding); d != 0 {
		t.Fatalf("a thread holding a schedule must not be closed by the idle clean-up, idleFor = %v", d)
	}

	// Once the schedule is deleted the thread is ordinary again.
	holding.tr.Items = append(holding.tr.Items, toolItem(now(), "CronDelete", "completed", map[string]any{"id": "1a2b3c4d"}, nil, ""))
	if d := m.idleFor(holding); d < time.Hour {
		t.Fatalf("idleFor after the delete = %v", d)
	}
}

func TestAtRiskListsWhatAStopWouldCutOff(t *testing.T) {
	m := newHoldingTestManager(t)
	addLiveClaude(m, "idle", "Nothing going on")
	busy := addLiveClaude(m, "busy", "Refactor")
	busy.inflight = 1
	watch := addLiveClaude(m, "watch", "Deploy watch")
	watch.tr.Items = append(watch.tr.Items, cronItem("Check the deploy"))
	watch.tasks = []claude.Task{
		{ID: "t1", Status: "running", Background: true, Description: "errors in deploy.log", Start: now()},
		{ID: "t2", Status: "completed", Background: true, Description: "finished build", Start: now()},
		{ID: "t0", Status: "running", Background: true, Description: "left over from an earlier process", Start: watch.procSince - 1000},
	}
	asleep := newSession(m, SessionMeta{ID: "asleep", Agent: "claude", Title: "Not running"})
	asleep.tr.Items = append(asleep.tr.Items, cronItem("gone with its process"))
	m.sessions["asleep"] = asleep

	got := m.AtRisk(context.Background())
	if len(got) != 2 {
		t.Fatalf("want the two threads that hold something, got %+v", got)
	}
	if got[0].ID != "watch" || got[0].Turn || len(got[0].Tasks) != 1 || got[0].Tasks[0] != "errors in deploy.log" ||
		len(got[0].Schedules) != 1 || got[0].Schedules[0] != "*/10 * * * *: Check the deploy" {
		t.Fatalf("watch thread: %+v", got[0])
	}
	if got[1].ID != "busy" || !got[1].Turn || len(got[1].Tasks)+len(got[1].Schedules) != 0 {
		t.Fatalf("busy thread: %+v", got[1])
	}

	// A command running in the foreground is part of the turn, not a background task.
	busy.tasks = []claude.Task{{ID: "fg", Status: "running", Description: "npm test", Start: now()}}
	for _, r := range m.AtRisk(context.Background()) {
		if r.ID == "busy" && len(r.Tasks) != 0 {
			t.Fatalf("foreground command listed as a background task: %+v", r)
		}
	}
}

func TestClosingAProcessInARunningDaemonTellsTheThread(t *testing.T) {
	m := newHoldingTestManager(t)
	s := addLiveClaude(m, "watch", "Deploy watch")
	s.tr.Items = append(s.tr.Items, cronItem("Check the deploy"))
	s.inflight = 1
	s.Hibernate()

	n := lastNotice(s)
	if n == nil || n.Level != "warn" {
		t.Fatalf("no warning in the thread: %+v", n)
	}
	want := "Closing Claude's process cut off its work here: 1 scheduled prompt (*/10 * * * *: Check the deploy). " +
		"None of it has been started again. Claude will be told with your next message."
	if n.Text != want {
		t.Fatalf("got  %q\nwant %q", n.Text, want)
	}
	s.mu.Lock()
	note, interrupted := s.meta.AgentNote, s.meta.Interrupted
	s.mu.Unlock()
	if !strings.HasPrefix(note, "<agentc-note>") || !strings.Contains(note, "- scheduled prompt: */10 * * * *: Check the deploy") ||
		strings.Contains(note, "turn that was in progress") {
		t.Fatalf("note for the agent: %q", note)
	}
	if interrupted != nil {
		t.Fatal("this was not a stop of the daemon")
	}

	// Closing a process that holds nothing says nothing.
	quiet := addLiveClaude(m, "quiet", "Quiet")
	quiet.inflight = 1
	quiet.Hibernate()
	if n := lastNotice(quiet); n != nil {
		t.Fatalf("unexpected notice: %q", n.Text)
	}
}

func TestAgentNoteGoesOutOnceAndNotWithACommand(t *testing.T) {
	m := newHoldingTestManager(t)
	s := addLiveClaude(m, "s", "T")
	s.meta.AgentNote = "<agentc-note>…</agentc-note>"
	s.mu.Lock()
	if got := s.takeAgentNoteLocked("  /compact"); got != "" {
		t.Fatalf("a command must go out alone, got %q", got)
	}
	if got := s.takeAgentNoteLocked("carry on"); got == "" {
		t.Fatal("the note should go with an ordinary message")
	}
	if got := s.takeAgentNoteLocked("and again"); got != "" {
		t.Fatalf("the note went out twice: %q", got)
	}
	s.mu.Unlock()
	s.returnAgentNote("<agentc-note>back</agentc-note>")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta.AgentNote == "" {
		t.Fatal("a note whose message failed must be kept")
	}
}

// ---- the whole way: a stop, the next start, the next message ----

// A stand-in for the Claude Code CLI. A message with SCHEDULE in it makes it
// schedule a prompt and leave a command running in the background, as a real
// agent does when asked to keep watch. Every message it gets is written down,
// block by block.
func writeFakeClaudeScheduler(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude-scheduler.py")
	code := `#!/usr/bin/env python3
import json, os, sys

if "--version" in sys.argv:
    print("2.1.334 (Claude Code)")
    sys.exit(0)

state_file = os.environ["FAKE_CLAUDE_STATE"]

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def load_state():
    if os.path.exists(state_file):
        with open(state_file) as f:
            return json.load(f)
    return {"messages": []}

sid = "22222222-2222-4222-8222-222222222222"
for i, arg in enumerate(sys.argv):
    if arg in ("--resume", "--session-id") and i + 1 < len(sys.argv):
        sid = sys.argv[i + 1]

n = 0
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    t = msg.get("type")
    if t == "control_request":
        rid = msg["request_id"]
        if msg["request"]["subtype"] == "initialize":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {
                "models": [{"value": "default", "displayName": "Sonnet", "description": "Sonnet"}], "commands": []}}})
        else:
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
    elif t == "user":
        blocks = [b.get("text", "") for b in msg.get("message", {}).get("content", []) if b.get("type") == "text"]
        st = load_state()
        st["messages"].append(blocks)
        with open(state_file, "w") as f:
            json.dump(st, f)
        n += 1
        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-sonnet-4-6", "permissionMode": "default"})
        if any("SCHEDULE" in b for b in blocks):
            emit({"type": "assistant", "uuid": "a-cron-%d" % n, "message": {"id": "m-cron-%d" % n, "model": "claude-sonnet-4-6", "content": [
                {"type": "tool_use", "id": "tu-cron-%d" % n, "name": "CronCreate",
                 "input": {"cron": "*/10 * * * *", "prompt": "Check the deploy and report", "recurring": True}}]}})
            emit({"type": "user", "uuid": "u-cron-%d" % n, "parent_tool_use_id": None,
                  "tool_use_result": {"id": "1a2b3c4d", "humanSchedule": "every 10 minutes", "recurring": True, "durable": False},
                  "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu-cron-%d" % n,
                              "content": "Scheduled recurring job 1a2b3c4d (*/10 * * * *). Session-only."}]}})
            emit({"type": "system", "subtype": "task_started", "session_id": sid, "task_id": "bg-%d" % n,
                  "description": "errors in deploy.log", "task_type": "local_bash", "is_backgrounded": True})
        emit({"type": "assistant", "uuid": "a-%d" % n, "message": {"id": "m-%d" % n, "model": "claude-sonnet-4-6",
              "content": [{"type": "text", "text": "DONE %d" % n}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "DONE %d" % n, "num_turns": 1, "total_cost_usd": 0})
`
	if err := os.WriteFile(script, []byte(code), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func fakeClaudeMessages(t *testing.T, stateFile string) [][]string {
	t.Helper()
	b, err := os.ReadFile(stateFile)
	if err != nil {
		return nil
	}
	var st struct {
		Messages [][]string `json:"messages"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	return st.Messages
}

func savedMeta(t *testing.T, stateDir, id string) SessionMeta {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(stateDir, "sessions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var ss savedSession
	if err := json.Unmarshal(b, &ss); err != nil {
		t.Fatal(err)
	}
	return ss.Meta
}

func TestRestartIsReportedToTheThreadTheUserAndTheAgent(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "fake-state.json")
	fakeBin := writeFakeClaudeScheduler(t, dir)
	t.Setenv("FAKE_CLAUDE_STATE", stateFile)
	cfg := Config{ClaudePath: fakeBin, StateDir: filepath.Join(dir, "state"), ConfigDir: filepath.Join(dir, "config"), HomeDir: dir}

	// A thread whose agent keeps watch: a schedule and a background command.
	mgr := NewManager(cfg, NewHub())
	stopped := false
	defer func() {
		if !stopped {
			mgr.Shutdown()
		}
	}()
	s, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "Deploy watch"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := s.ID()
	if _, err := s.Prompt(PromptInput{Text: "SCHEDULE a watch on the deploy"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitUntil(t, 10*time.Second, func() bool { return strings.Contains(s.Summary().LastText, "DONE 1") && s.Summary().State != "running" }, "the first turn")
	// Another thread that is simply idle.
	quiet, err := mgr.Create(context.Background(), CreateParams{Agent: "claude", Cwd: dir, Title: "Quiet"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := quiet.Prompt(PromptInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, func() bool { return strings.Contains(quiet.Summary().LastText, "DONE") && quiet.Summary().State != "running" }, "the quiet thread's turn")

	// Before a restart: the daemon can say what it would cut off.
	var risk []ThreadAtRisk
	waitUntil(t, 5*time.Second, func() bool {
		risk = mgr.AtRisk(context.Background())
		return len(risk) == 1 && len(risk[0].Tasks) == 1
	}, "the watch thread to be listed as at risk")
	if risk[0].ID != id || risk[0].Title != "Deploy watch" || risk[0].Turn || risk[0].Tasks[0] != "errors in deploy.log" ||
		len(risk[0].Schedules) != 1 || risk[0].Schedules[0] != "*/10 * * * *: Check the deploy and report" {
		t.Fatalf("at risk: %+v", risk)
	}
	// The apps can show the schedule in the thread itself.
	if live, err := mgr.LiveState(context.Background(), id); err != nil || len(live.Schedules) != 1 || live.Schedules[0] != "*/10 * * * *: Check the deploy and report" {
		t.Fatalf("live state: %+v, %v", live, err)
	}
	if live, _ := mgr.LiveState(context.Background(), quiet.ID()); live == nil || len(live.Schedules) != 0 {
		t.Fatalf("live state of the quiet thread: %+v", live)
	}
	// What it holds is in the saved file too, in case the daemon dies without a word.
	mgr.saveSession(s)
	if held := savedMeta(t, cfg.StateDir, id).Held; held == nil || len(held.Schedules) != 1 || len(held.Tasks) != 1 {
		t.Fatalf("held in the saved file: %+v", held)
	}

	// The daemon stops (an upgrade, say).
	beforeStop := time.Now()
	mgr.Shutdown()
	stopped = true
	meta := savedMeta(t, cfg.StateDir, id)
	if meta.Interrupted == nil || len(meta.Interrupted.Schedules) != 1 || len(meta.Interrupted.Tasks) != 1 || meta.Interrupted.Turn {
		t.Fatalf("written down at the stop: %+v", meta.Interrupted)
	}
	if meta.Held != nil {
		t.Fatalf("nothing is held once the process is closed: %+v", meta.Held)
	}
	if q := savedMeta(t, cfg.StateDir, quiet.ID()); q.Interrupted != nil || q.Held != nil {
		t.Fatalf("the quiet thread lost nothing: %+v %+v", q.Interrupted, q.Held)
	}

	stoppedAt := time.UnixMilli(meta.Interrupted.At)
	if stoppedAt.Before(beforeStop.Add(-time.Second)) || stoppedAt.After(time.Now()) {
		t.Fatalf("time of the stop: %v", stoppedAt)
	}

	// The next start: the thread says what happened, and the user's devices are told.
	mgr2 := NewManager(cfg, NewHub())
	defer mgr2.Shutdown()
	s2 := mgr2.Get(id)
	if s2 == nil {
		t.Fatal("the thread is gone")
	}
	n := lastNotice(s2)
	wantNotice := "agentc restarted at " + stoppedAt.Format("15:04 on 2 Jan") + ". That cut off Claude's work here: " +
		"1 background task (errors in deploy.log); 1 scheduled prompt (*/10 * * * *: Check the deploy and report). " +
		"None of it has been started again. Claude will be told with your next message."
	if n == nil || n.Level != "warn" || n.Text != wantNotice {
		t.Fatalf("notice in the thread:\ngot  %+v\nwant %q", n, wantNotice)
	}
	if q := lastNotice(mgr2.Get(quiet.ID())); q != nil {
		t.Fatalf("the quiet thread got a notice: %q", q.Text)
	}
	// The thread lists of the apps mark it, for a user who missed the notification.
	if !s2.Summary().Interrupted || mgr2.Get(quiet.ID()).Summary().Interrupted {
		t.Fatalf("marked as interrupted: watch=%v quiet=%v", s2.Summary().Interrupted, mgr2.Get(quiet.ID()).Summary().Interrupted)
	}
	if got := mgr2.NotificationsSince(0); len(got) != 0 {
		t.Fatalf("nothing is announced before the daemon can reach anyone: %+v", got)
	}
	mgr2.AnnounceInterruptions()
	notifs := mgr2.NotificationsSince(0)
	if len(notifs) != 1 || notifs[0].Kind != "halted" || notifs[0].SessionID != id || notifs[0].Title != "Interrupted by a restart · Deploy watch" ||
		!strings.Contains(notifs[0].Body, "1 scheduled prompt (*/10 * * * *: Check the deploy and report)") {
		t.Fatalf("announcement: %+v", notifs)
	}
	if notifs[0].Seq < stoppedAt.UnixMilli() {
		t.Fatalf("notification numbers must keep rising across restarts, got %d", notifs[0].Seq)
	}
	mgr2.AnnounceInterruptions()
	if got := mgr2.NotificationsSince(0); len(got) != 1 {
		t.Fatalf("announced twice: %+v", got)
	}
	// It is told once: the saved file no longer carries it.
	waitUntil(t, 5*time.Second, func() bool { return savedMeta(t, cfg.StateDir, id).Interrupted == nil }, "the record to be cleared in the saved file")

	// After the restart nothing is at risk: the old process and what it held are gone.
	if risk := mgr2.AtRisk(context.Background()); len(risk) != 0 {
		t.Fatalf("at risk after the restart: %+v", risk)
	}

	// The user's next message carries the note to the agent, ahead of their own words.
	before := len(fakeClaudeMessages(t, stateFile))
	if _, err := s2.Prompt(PromptInput{Text: "carry on"}); err != nil {
		t.Fatalf("Prompt after restart: %v", err)
	}
	waitUntil(t, 10*time.Second, func() bool { return len(fakeClaudeMessages(t, stateFile)) == before+1 && s2.Summary().State != "running" }, "the turn after the restart")
	msg := fakeClaudeMessages(t, stateFile)[before]
	if len(msg) != 2 || msg[1] != "carry on" {
		t.Fatalf("what the agent got: %q", msg)
	}
	note := msg[0]
	for _, want := range []string{
		"<agentc-note>", "The user did not write it.",
		"closed at " + stoppedAt.Format("15:04 on 2 Jan") + " because agentc, the app it runs in, restarted",
		"has NOT been started again",
		"- background task: errors in deploy.log",
		"- scheduled prompt: */10 * * * *: Check the deploy and report",
		"</agentc-note>",
	} {
		if !strings.Contains(note, want) {
			t.Fatalf("the note for the agent lacks %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "turn that was in progress") {
		t.Fatalf("no turn was in progress:\n%s", note)
	}
	// The thread shows what the user wrote, not the note.
	s2.mu.Lock()
	var lastUser string
	for _, it := range s2.tr.Items {
		if it.Kind == "user" {
			lastUser = it.Text
		}
	}
	s2.mu.Unlock()
	if lastUser != "carry on" {
		t.Fatalf("the user's message in the thread: %q", lastUser)
	}
	if s2.Summary().Interrupted {
		t.Fatal("still marked as interrupted after the agent was told")
	}

	// Only once.
	if _, err := s2.Prompt(PromptInput{Text: "and then?"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, func() bool { return len(fakeClaudeMessages(t, stateFile)) == before+2 && s2.Summary().State != "running" }, "the second turn after the restart")
	if msg := fakeClaudeMessages(t, stateFile)[before+1]; len(msg) != 1 || msg[0] != "and then?" {
		t.Fatalf("the second message: %q", msg)
	}
}

func TestAStopInTheMiddleOfATurnIsReported(t *testing.T) {
	m := newHoldingTestManager(t)
	s := addLiveClaude(m, "busy", "Refactor")
	s.inflight = 1
	m.Shutdown()
	meta := savedMeta(t, m.cfg.StateDir, "busy")
	if meta.Interrupted == nil || !meta.Interrupted.Turn {
		t.Fatalf("written down at the stop: %+v", meta.Interrupted)
	}

	m2 := NewManager(Config{StateDir: m.cfg.StateDir, HomeDir: t.TempDir()}, NewHub())
	defer m2.Shutdown()
	n := lastNotice(m2.Get("busy"))
	if n == nil || !strings.Contains(n.Text, "That cut off Claude's work here: the turn in progress. None of it has been started again.") {
		t.Fatalf("notice: %+v", n)
	}
	m2.Get("busy").mu.Lock()
	note := m2.Get("busy").meta.AgentNote
	m2.Get("busy").mu.Unlock()
	if !strings.Contains(note, "- the turn that was in progress (it was cut off before it finished)") {
		t.Fatalf("note: %q", note)
	}
}

func TestAStopWithoutAWordIsReportedFromTheSavedFile(t *testing.T) {
	// The daemon was killed, or the machine lost power: no orderly stop wrote
	// anything down, but the saved file says what the thread was holding.
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
	at := time.Date(2026, 12, 2, 17, 58, 0, 0, time.Local).UnixMilli()
	b, _ := json.Marshal(savedSession{Meta: SessionMeta{ID: "c9", Agent: "claude", Title: "Deploy watch", UpdatedAt: at,
		Held: &Interruption{At: at, Turn: true, Schedules: []string{"*/10 * * * *: Check the deploy"}}}})
	if err := os.WriteFile(filepath.Join(stateDir, "sessions", "c9.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewManager(Config{StateDir: stateDir, HomeDir: dir}, NewHub())
	defer m.Shutdown()
	n := lastNotice(m.Get("c9"))
	want := "agentc stopped unexpectedly (a crash, or the machine went down) some time after 17:58 on 2 Dec. " +
		"That cut off Claude's work here: the turn in progress; 1 scheduled prompt (*/10 * * * *: Check the deploy). " +
		"None of it has been started again. Claude will be told with your next message."
	if n == nil || n.Text != want {
		t.Fatalf("notice:\ngot  %+v\nwant %q", n, want)
	}
	m.AnnounceInterruptions()
	if got := m.NotificationsSince(0); len(got) != 1 || got[0].SessionID != "c9" {
		t.Fatalf("announcement: %+v", got)
	}
	waitUntil(t, 5*time.Second, func() bool { return savedMeta(t, stateDir, "c9").Held == nil }, "the record to be cleared in the saved file")
}

func TestManyInterruptedThreadsAreAnnouncedTogether(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		b, _ := json.Marshal(savedSession{Meta: SessionMeta{ID: id, Agent: "claude", Title: "Thread " + id,
			Interrupted: &Interruption{At: now(), Turn: true}}})
		if err := os.WriteFile(filepath.Join(stateDir, "sessions", id+".json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(Config{StateDir: stateDir, HomeDir: dir}, NewHub())
	defer m.Shutdown()
	m.AnnounceInterruptions()
	got := m.NotificationsSince(0)
	if len(got) != 1 || got[0].Title != "5 threads interrupted by a restart" || !strings.Contains(got[0].Body, "and 1 more") {
		t.Fatalf("announcement: %+v", got)
	}
}
