package core

import (
	"fmt"
	"strings"
	"testing"

	"agentc/internal/checkpoints"
)

// conversation builds n turns. Each turn has a user message, one command, one
// edit and an assistant reply, all carrying the turn number so tests can tell
// which turns made it into the summary.
func conversation(n int) []*Item {
	var items []*Item
	for i := 1; i <= n; i++ {
		items = append(items,
			&Item{ID: fmt.Sprintf("u%d", i), Kind: "user", Text: fmt.Sprintf("USER-MSG-%d please do step %d", i, i)},
			&Item{ID: fmt.Sprintf("t%da", i), Kind: "tool", Tool: &Tool{Kind: "execute", Title: fmt.Sprintf("$ make step-%d", i), Status: "completed"}},
			&Item{ID: fmt.Sprintf("t%db", i), Kind: "tool", Tool: &Tool{Kind: "edit", Title: fmt.Sprintf("src/step%d.go", i), Status: "completed"}},
			&Item{ID: fmt.Sprintf("t%dc", i), Kind: "tool", Tool: &Tool{Kind: "read", Title: "README.md", Status: "completed"}},
			&Item{ID: fmt.Sprintf("a%d", i), Kind: "agent", Text: fmt.Sprintf("AGENT-REPLY-%d step %d is done", i, i)},
			&Item{ID: fmt.Sprintf("e%d", i), Kind: "turn", Turn: &Turn{TurnIndex: i, StopReason: "end_turn"}},
		)
	}
	return items
}

func TestHandoffPrefersTheLatestTurns(t *testing.T) {
	out := BuildPortableHandoff("Long job", conversation(200), nil)

	if !strings.HasPrefix(out, "# Handoff context from previous thread: Long job\n") {
		t.Fatalf("first line changed; agents and tests match on it:\n%s", out[:120])
	}
	// The latest turn is there in full detail: message, command, edit and reply.
	for _, want := range []string{"USER-MSG-200 please do step 200", "ran `make step-200`", "edited src/step200.go", "AGENT-REPLY-200 step 200 is done"} {
		if !strings.Contains(out, want) {
			t.Fatalf("latest turn is missing %q", want)
		}
	}
	// The original request survives however long the conversation got.
	if !strings.Contains(out, "USER-MSG-1 please do step 1") {
		t.Fatalf("original request is missing")
	}
	// Recent work is detailed, old work is not.
	if !strings.Contains(out, "ran `make step-195`") {
		t.Fatalf("a turn within the detailed window lost its steps")
	}
	if strings.Contains(out, "ran `make step-50`") {
		t.Fatalf("an old turn was rendered in detail")
	}
	// Every user message of a 200-turn conversation of short messages fits.
	if !strings.Contains(out, "USER-MSG-50 please do step 50") {
		t.Fatalf("an earlier user message was dropped although it fits the outline budget")
	}
	if got, max := len(out), handoffDetailBudget+handoffOutlineBudget+2*handoffUserCap+4_000; got > max {
		t.Fatalf("handoff is %d characters, over the %d ceiling", got, max)
	}
	// Turns appear oldest first.
	if a, b := strings.Index(out, "USER-MSG-199 "), strings.Index(out, "USER-MSG-200 "); a < 0 || b < 0 || a > b {
		t.Fatalf("recent turns are out of order (199 at %d, 200 at %d)", a, b)
	}
}

func TestHandoffDropsTheOldestWhenTheOutlineIsFull(t *testing.T) {
	var items []*Item
	for i := 1; i <= 60; i++ {
		items = append(items,
			&Item{Kind: "user", Text: fmt.Sprintf("USER-MSG-%d %s", i, strings.Repeat("x", 1200))},
			&Item{Kind: "agent", Text: fmt.Sprintf("AGENT-REPLY-%d", i)},
		)
	}
	out := BuildPortableHandoff("Chatty", items, nil)

	if !strings.Contains(out, "USER-MSG-60 ") || !strings.Contains(out, "USER-MSG-1 ") {
		t.Fatalf("latest turn or original request missing")
	}
	if !strings.Contains(out, "older turns before these are left out") {
		t.Fatalf("expected a note that older turns were left out")
	}
	// What is dropped must be old, never recent: turn 40 is kept, turn 3 is not.
	if !strings.Contains(out, "USER-MSG-40 ") {
		t.Fatalf("a fairly recent turn was dropped")
	}
	if strings.Contains(out, "USER-MSG-3 ") {
		t.Fatalf("an old turn was kept while the note says older turns were left out")
	}
}

func TestHandoffKeepsALongUserMessageWhole(t *testing.T) {
	long := "BEGIN-MARK " + strings.Repeat("requirement text ", 250) + " END-MARK" // about 4,250 characters
	items := []*Item{
		{Kind: "user", Text: "first"},
		{Kind: "agent", Text: "ok"},
		{Kind: "user", Text: long},
		{Kind: "agent", Text: "working on it"},
	}
	out := BuildPortableHandoff("t", items, nil)
	if !strings.Contains(out, long) {
		t.Fatalf("a %d-character user message was cut", len(long))
	}
}

func TestHandoffCarriesSourceFactsQueuedMessagesAndFiles(t *testing.T) {
	items := conversation(2)
	items = append(items, &Item{Kind: "user", State: "queued", Text: "QUEUED-FOLLOW-UP also update the docs"})
	cps := []checkpoints.TurnCheckpoint{
		{TurnIndex: 1, Files: []checkpoints.FileStat{{Path: "src/a.go", Status: "modified", Additions: 3, Deletions: 1}}},
		{TurnIndex: 2, Files: []checkpoints.FileStat{{Path: "src/a.go", Status: "modified", Additions: 2}, {Path: "src/new.go", Status: "added", Additions: 10}}},
	}
	out := BuildHandoff(HandoffSource{
		Title:      "Feature",
		Agent:      "agy",
		SessionID:  "sess-123",
		Cwd:        "/work/repo",
		RecordPath: "/home/u/.gemini/antigravity-cli/brain/sess-123/.system_generated/logs/transcript.jsonl",
		GitState:   "- Branch: feature-x\n- Working tree: clean, nothing uncommitted.\n",
	}, items, cps)

	for _, want := range []string{
		"running in Antigravity (agy)",
		"Working directory: /work/repo",
		"Full record of the previous conversation: /home/u/.gemini/antigravity-cli/brain/sess-123/",
		"- Branch: feature-x",
		"- src/a.go (+5 -1)",
		"- src/new.go (+10 -0), added",
		"## Messages the user queued that were never delivered",
		"QUEUED-FOLLOW-UP also update the docs",
		"read the full record before asking the user",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("handoff is missing %q:\n%s", want, out)
		}
	}
	// A queued message is not a turn the agent already answered.
	if strings.Contains(out, "### Turn 3") {
		t.Fatalf("a queued message was counted as a delivered turn")
	}
}

func TestHandoffSaysWhenTheTranscriptIsOnlyAFragment(t *testing.T) {
	// The session record counts 138 turns, but only 2 are in the transcript at hand
	// (the conversation was reloaded after a failed resume, or continued elsewhere).
	withRecord := BuildHandoff(HandoffSource{Title: "Long job", TotalTurns: 138, RecordPath: "/full/record.jsonl"}, conversation(2), nil)
	for _, want := range []string{"Incomplete: the conversation has had about 138 turns, and 136 of them are not in this summary.", "Read the full record above before relying on this summary."} {
		if !strings.Contains(withRecord, want) {
			t.Fatalf("missing %q:\n%s", want, withRecord)
		}
	}
	noRecord := BuildHandoff(HandoffSource{Title: "Long job", TotalTurns: 138}, conversation(2), nil)
	if !strings.Contains(noRecord, "Ask the user for anything that seems to be missing.") {
		t.Fatalf("without a record the reader must be told to ask:\n%s", noRecord)
	}
	// A complete transcript carries no such warning.
	if whole := BuildHandoff(HandoffSource{Title: "Short job", TotalTurns: 2}, conversation(2), nil); strings.Contains(whole, "Incomplete") {
		t.Fatalf("a complete transcript was flagged as incomplete")
	}
}

func TestHandoffMarksFailedAndStoppedTurns(t *testing.T) {
	items := []*Item{
		{Kind: "user", Text: "deploy it"},
		{Kind: "tool", Tool: &Tool{Kind: "execute", Title: "$ ./deploy.sh", Status: "failed"}},
		{Kind: "turn", Turn: &Turn{StopReason: "end_turn", Error: "rate limit reached"}},
		{Kind: "user", Text: "try again"},
		{Kind: "turn", Turn: &Turn{StopReason: "cancelled"}},
	}
	out := BuildPortableHandoff("t", items, nil)
	for _, want := range []string{"ran `./deploy.sh` (failed)", "ended with an error:** rate limit reached", "The user stopped this turn before it finished."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestConversationContextDoesNotAskTheReaderToContinue(t *testing.T) {
	out := BuildConversationContext("t", conversation(3), nil)
	if strings.Contains(out, "## Now") || strings.Contains(out, "taking over") {
		t.Fatalf("context for a side question must not instruct the reader to continue the work:\n%s", out)
	}
	if !strings.Contains(out, "AGENT-REPLY-3 step 3 is done") {
		t.Fatalf("context lost the latest reply")
	}
}

func TestClipMiddleKeepsBothEnds(t *testing.T) {
	s := "START" + strings.Repeat("é", 500) + "FINISH"
	got := clipMiddle(s, 100)
	if !strings.HasPrefix(got, "START") || !strings.HasSuffix(got, "FINISH") || !strings.Contains(got, "characters left out") {
		t.Fatalf("clipMiddle lost an end: %q", got)
	}
	if clipMiddle("short", 100) != "short" {
		t.Fatalf("clipMiddle changed a short string")
	}
}
