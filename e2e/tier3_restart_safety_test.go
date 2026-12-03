package e2e_test

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A restart of the daemon ends whatever its agents are in the middle of. This
// drives a real daemon through one: `agentc status` says beforehand what a
// restart would interrupt, and afterwards the thread, the user's devices and
// the agent are each told what was cut off.
func TestTier3_RS_01_RestartIsAnnouncedBeforeAndReportedAfter(t *testing.T) {
	td := StartIsolatedDaemon(t, DaemonOpts{EnableFakeACP: true})
	ctx := context.Background()

	_, link, err := td.Unix.Pair(ctx, td.HTTPBase, 300)
	if err != nil {
		t.Fatalf("Unix.Pair: %v", err)
	}
	devKey, _ := GenerateDeviceKeypair()
	if _, err := PairDeviceOverNoiseWS(ctx, link, devKey, "RestartClient", "linux", nil); err != nil {
		t.Fatalf("PairDeviceOverNoiseWS: %v", err)
	}
	cli1, err := ConnectNoiseRPCClient(ctx, td.WSBase, link.DaemonPub, devKey, "RestartClient", "linux", nil)
	if err != nil {
		t.Fatalf("ConnectNoiseRPCClient #1: %v", err)
	}

	// Nothing at work: status has nothing to warn about.
	if out, _, code := td.RunCLI("status"); code != 0 || strings.Contains(out, "would interrupt") {
		t.Fatalf("status with nothing at work (exit %d):\n%s", code, out)
	}

	repo := newTempGitRepo(t, nil)
	var created struct {
		Session SessionSummaryWire `json:"session"`
	}
	if err := cli1.Call(ctx, "session.create", map[string]any{"agent": "fakeacp", "cwd": repo, "title": "Deploy watch"}, &created); err != nil {
		t.Fatalf("session.create: %v", err)
	}
	sid := created.Session.ID
	if err := cli1.Call(ctx, "session.subscribe", map[string]any{"id": sid, "since": 0}, nil); err != nil {
		t.Fatalf("session.subscribe: %v", err)
	}
	if err := cli1.Call(ctx, "session.prompt", map[string]any{"id": sid, "text": "Watch the deploy [slow:120000]"}, nil); err != nil {
		t.Fatalf("session.prompt: %v", err)
	}
	// The agent has the message and is working on it.
	sum, _, err := cli1.WaitForSession(sid, 8*time.Second, func(sum SessionSummaryWire, _ *SessionDetailWire, items []TranscriptItemWire) bool {
		if sum.State != "running" {
			return false
		}
		for _, it := range items {
			if it.Kind == "user" && it.State == "delivered" {
				return true
			}
		}
		return false
	})
	if err != nil {
		t.Fatalf("the turn did not start: %v", err)
	}
	title := sum.Title

	// Before: the command line says what a restart would cut into.
	out, _, code := td.RunCLI("status")
	if code != 0 || !strings.Contains(out, "a restart now would interrupt 1 thread:") || !strings.Contains(out, "- a turn is in progress") ||
		!strings.Contains(out, title) {
		t.Fatalf("status with a turn in progress (exit %d):\n%s", code, out)
	}
	_ = cli1.Close()

	// The restart (an upgrade does exactly this).
	stoppedAt := time.Now()
	td.Restart(t, DaemonOpts{EnableFakeACP: true})

	cli2, err := ConnectNoiseRPCClient(ctx, td.WSBase, link.DaemonPub, devKey, "RestartClient", "linux", nil)
	if err != nil {
		t.Fatalf("ConnectNoiseRPCClient after the restart: %v", err)
	}
	defer cli2.Close()

	// After: an app that reconnects asks for what it missed, with the highest
	// notification number it had seen, and gets the interruption.
	var notifs []struct {
		Seq       int64  `json:"seq"`
		SessionID string `json:"sessionId"`
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		Body      string `json:"body"`
	}
	if err := cli2.Call(ctx, "notifications.since", map[string]any{"seq": 1000}, &notifs); err != nil {
		t.Fatalf("notifications.since: %v", err)
	}
	found := false
	for _, n := range notifs {
		if n.SessionID == sid && n.Kind == "halted" {
			found = true
			if n.Title != "Interrupted by a restart · "+title || !strings.Contains(n.Body, "the turn in progress") {
				t.Fatalf("notification: %+v", n)
			}
			if n.Seq < stoppedAt.UnixMilli() {
				t.Fatalf("notification numbers must rise across restarts, got %d", n.Seq)
			}
		}
	}
	if !found {
		t.Fatalf("no notification about the interrupted thread: %+v", notifs)
	}

	// The thread itself says what happened.
	if err := cli2.Call(ctx, "session.subscribe", map[string]any{"id": sid, "since": 0}, nil); err != nil {
		t.Fatalf("session.subscribe after the restart: %v", err)
	}
	sumAfter, items, err := cli2.WaitForSession(sid, 8*time.Second, func(_ SessionSummaryWire, _ *SessionDetailWire, items []TranscriptItemWire) bool {
		for _, it := range items {
			if it.Kind == "notice" && it.Level == "warn" && strings.Contains(it.Text, "agentc restarted at") {
				return true
			}
		}
		return false
	})
	if err != nil {
		t.Fatalf("no notice in the thread after the restart: %v", err)
	}
	// The thread lists of the apps mark it, for a user who missed the notification.
	if !sumAfter.Interrupted {
		t.Fatalf("the thread is not marked as interrupted in its summary: %+v", sumAfter)
	}
	for _, it := range items {
		if it.Kind == "notice" && it.Level == "warn" && strings.Contains(it.Text, "agentc restarted at") {
			if !strings.Contains(it.Text, "work here: the turn in progress. None of it has been started again.") ||
				!strings.Contains(it.Text, "will be told with your next message.") {
				t.Fatalf("notice text: %q", it.Text)
			}
		}
	}

	// The restart is explained once: the stop itself must not also read like a crash of the agent,
	// nor turn the message the agent was working on into one that "was not delivered".
	for _, it := range items {
		if it.Kind == "notice" && strings.Contains(it.Text, "process exited") {
			t.Fatalf("the orderly stop left an error in the thread: %q", it.Text)
		}
		if it.Kind == "user" && it.State != "" {
			t.Fatalf("the message the agent was working on is marked %q after the restart", it.State)
		}
	}

	// Nothing is at work now.
	if out, _, code := td.RunCLI("status"); code != 0 || strings.Contains(out, "would interrupt") {
		t.Fatalf("status after the restart (exit %d):\n%s", code, out)
	}

	// The next message carries the note to the agent (this agent repeats what it was sent).
	if err := cli2.Call(ctx, "session.prompt", map[string]any{"id": sid, "text": "carry on"}, nil); err != nil {
		t.Fatalf("session.prompt after the restart: %v", err)
	}
	sumTold, items, err := cli2.WaitForSession(sid, 15*time.Second, func(sum SessionSummaryWire, _ *SessionDetailWire, items []TranscriptItemWire) bool {
		return sum.State == "idle" && strings.Contains(collectAgentText(items), "carry on")
	})
	if err != nil {
		t.Fatalf("the turn after the restart: %v", err)
	}
	if sumTold.Interrupted {
		t.Fatal("still marked as interrupted after the agent was told")
	}
	agentText := collectAgentText(items)
	for _, want := range []string{"FakeACP reply to: <agentc-note>", "The user did not write it.", "because agentc, the app it runs in, restarted",
		"- the turn that was in progress (it was cut off before it finished)", "</agentc-note>\ncarry on"} {
		if !strings.Contains(agentText, want) {
			t.Fatalf("the agent was not told (%q is missing from what it received):\n%s", want, agentText)
		}
	}
	// The user's own message in the thread is what they typed, without the note.
	lastUser := ""
	for _, it := range items {
		if it.Kind == "user" {
			lastUser = it.Text
		}
	}
	if lastUser != "carry on" {
		t.Fatalf("the user's message in the thread: %q", lastUser)
	}

	// And only once.
	if err := cli2.Call(ctx, "session.prompt", map[string]any{"id": sid, "text": "second message"}, nil); err != nil {
		t.Fatalf("second prompt: %v", err)
	}
	_, items, err = cli2.WaitForSession(sid, 15*time.Second, func(sum SessionSummaryWire, _ *SessionDetailWire, items []TranscriptItemWire) bool {
		return sum.State == "idle" && strings.Contains(collectAgentText(items), "FakeACP reply to: second message")
	})
	if err != nil {
		t.Fatalf("the second turn after the restart (the note must not go out twice): %v\n%s", err, collectAgentText(items))
	}
}
