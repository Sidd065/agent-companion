package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// What a search puts first: the sessions that have the words in their name,
// then those where the user or the assistant said them, then those where they
// only turn up in thinking, tool calls and the like. Newest first within each.

func rankTestManager(t *testing.T) *Manager {
	t.Helper()
	root := nonTmpTestDir(t, "search-rank")
	mgr := NewManager(Config{StateDir: root, ConfigDir: root, HomeDir: root}, NewHub())
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func rankTestSession(mgr *Manager, meta SessionMeta, items ...*Item) {
	if meta.Agent == "" {
		meta.Agent = "agy"
	}
	if meta.Cwd == "" {
		meta.Cwd = "/work"
	}
	for i, it := range items {
		if it.ID == "" {
			it.ID = fmt.Sprintf("i%d", i+1)
		}
	}
	s := newSession(mgr, meta)
	s.tr.LoadItems(items, int64(len(items)))
	mgr.mu.Lock()
	mgr.sessions[meta.ID] = s
	mgr.mu.Unlock()
}

func toolOutput(t *testing.T, text string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"output": text})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sessionOrder is the sessions of the hits in the order they come, each once.
func sessionOrder(hits []SearchHit) []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range hits {
		if !seen[h.SessionID] {
			seen[h.SessionID] = true
			out = append(out, h.SessionID)
		}
	}
	return out
}

func hitOf(t *testing.T, hits []SearchHit, id string) SearchHit {
	t.Helper()
	for _, h := range hits {
		if h.SessionID == id {
			return h
		}
	}
	t.Fatalf("no hit for session %s in %+v", id, hits)
	return SearchHit{}
}

func TestSearchOrder_NameThenWhatWasSaidThenTheRest(t *testing.T) {
	mgr := rankTestManager(t)
	// The one with the word in its name is the oldest, the ones with the word in
	// a tool call and in thinking are the newest: time alone would turn the order round.
	rankTestSession(mgr, SessionMeta{ID: "named", Title: "Geocoding results", UpdatedAt: 100},
		&Item{Kind: "user", Text: "hello", Ts: 100})
	rankTestSession(mgr, SessionMeta{ID: "said-by-me", Title: "Monday", UpdatedAt: 2000},
		&Item{Kind: "user", Text: "is the geocoding run finished?", Ts: 2000})
	rankTestSession(mgr, SessionMeta{ID: "said-to-me", Title: "Tuesday", UpdatedAt: 3000},
		&Item{Kind: "agent", Text: "The geocoding is done.", Ts: 3000})
	rankTestSession(mgr, SessionMeta{ID: "thought", Title: "Wednesday", UpdatedAt: 8000},
		&Item{Kind: "thought", Text: "maybe this is about geocoding", Ts: 8000})
	rankTestSession(mgr, SessionMeta{ID: "tool", Title: "Thursday", UpdatedAt: 9000},
		&Item{Kind: "tool", Ts: 9000, Tool: &Tool{CallID: "c", Name: "Bash", Title: "ls", Output: toolOutput(t, "geocoding.csv\nnotes.txt")}})

	hits := mgr.GlobalSearch(context.Background(), "geocoding", "", 20)
	want := []string{"named", "said-to-me", "said-by-me", "tool", "thought"}
	if got := sessionOrder(hits); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v\n%+v", got, want, hits)
	}
	for id, tier := range map[string]int{"named": 1, "said-by-me": 2, "said-to-me": 2, "thought": 3, "tool": 3} {
		if h := hitOf(t, hits, id); h.Tier != tier || h.Weak != 0 {
			t.Errorf("%s: tier %d weak %d, want tier %d weak 0", id, h.Tier, h.Weak, tier)
		}
	}
	if h := hitOf(t, hits, "named"); h.Kind != "session" || h.MatchKind != "title" {
		t.Errorf("the hit in a name: kind %q in %q", h.Kind, h.MatchKind)
	}
	if h := hitOf(t, hits, "said-by-me"); h.Kind != "message" || h.MatchKind != "user" || !strings.Contains(h.Snippet, "geocoding run") {
		t.Errorf("the hit in a message: %+v", h)
	}
}

func TestSearchOrder_TheNewestMatchFirst_NotTheSessionLastWorkedIn(t *testing.T) {
	mgr := rankTestManager(t)
	// Worked in today, but the word was said long ago.
	rankTestSession(mgr, SessionMeta{ID: "long-running", Title: "A", UpdatedAt: 9000},
		&Item{Kind: "user", Text: "a word about geocoding in passing", Ts: 100},
		&Item{Kind: "agent", Text: "something else entirely", Ts: 9000})
	// Not touched since, but the word was said later.
	rankTestSession(mgr, SessionMeta{ID: "about-it", Title: "B", UpdatedAt: 5000},
		&Item{Kind: "user", Text: "geocoding: first try", Ts: 4000},
		&Item{Kind: "agent", Text: "geocoding: the answer", Ts: 5000})

	hits := mgr.GlobalSearch(context.Background(), "geocoding", "", 20)
	if got, want := sessionOrder(hits), []string{"about-it", "long-running"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v\n%+v", got, want, hits)
	}
	// The time of a hit is when the words were said, and of several pieces the newest is shown.
	if h := hitOf(t, hits, "about-it"); h.UpdatedAt != 5000 || !strings.Contains(h.Snippet, "the answer") {
		t.Errorf("about-it: %+v", h)
	}
	if h := hitOf(t, hits, "long-running"); h.UpdatedAt != 100 {
		t.Errorf("long-running: time %d, want 100", h.UpdatedAt)
	}
}

func TestSearchOrder_TheWordItself_ThenTheStartOfALongerWord_ThenAPartOfOne(t *testing.T) {
	mgr := rankTestManager(t)
	// The newest only has the letters inside other words.
	rankTestSession(mgr, SessionMeta{ID: "report", Title: "A", UpdatedAt: 9000},
		&Item{Kind: "user", Text: "please write the report and import the data", Ts: 9000})
	// The next newest has a longer word that starts with them: what is found while the word is being typed.
	rankTestSession(mgr, SessionMeta{ID: "portable", Title: "A2", UpdatedAt: 8000},
		&Item{Kind: "user", Text: "is the build portable? the portrait mode is off", Ts: 8000})
	rankTestSession(mgr, SessionMeta{ID: "port", Title: "B", UpdatedAt: 300},
		&Item{Kind: "user", Text: "which port does it listen on?", Ts: 300})
	rankTestSession(mgr, SessionMeta{ID: "plural", Title: "B2", UpdatedAt: 250},
		&Item{Kind: "user", Text: "which ports are open?", Ts: 250})
	rankTestSession(mgr, SessionMeta{ID: "in-a-name", Title: "C", UpdatedAt: 200},
		&Item{Kind: "agent", Text: "openPort() is called twice", Ts: 200})
	rankTestSession(mgr, SessionMeta{ID: "in-a-setting", Title: "D", UpdatedAt: 100},
		&Item{Kind: "agent", Text: "set listen_port in the config", Ts: 100})
	// A tool call with the word itself still comes after every message.
	rankTestSession(mgr, SessionMeta{ID: "tool", Title: "E", UpdatedAt: 9500},
		&Item{Kind: "tool", Ts: 9500, Tool: &Tool{CallID: "c", Name: "Bash", Title: "ss", Output: toolOutput(t, "port 8080 open")}})

	hits := mgr.GlobalSearch(context.Background(), "port", "", 20)
	want := []string{"port", "plural", "in-a-name", "in-a-setting", "portable", "report", "tool"}
	if got := sessionOrder(hits); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v\n%+v", got, want, hits)
	}
	for id, w := range map[string][2]int{
		"port": {2, 0}, "plural": {2, 0}, "in-a-name": {2, 0}, "in-a-setting": {2, 0}, "portable": {2, 1}, "report": {2, 4}, "tool": {3, 0},
	} {
		if h := hitOf(t, hits, id); h.Tier != w[0] || h.Weak != w[1] {
			t.Errorf("%s: tier %d weak %d, want %v", id, h.Tier, h.Weak, w)
		}
	}
}

func TestSearch_ShowsWhereTheWordStands_NotWhereItIsPartOfAnother(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "s", Title: "A", UpdatedAt: 100},
		&Item{Kind: "agent", Text: "The report is attached. " + strings.Repeat("Nothing to see in this sentence. ", 12) + "The port to use is 8080.", Ts: 100})
	hits := mgr.GlobalSearch(context.Background(), "port", "", 20)
	if h := hitOf(t, hits, "s"); !strings.Contains(h.Snippet, "port to use is 8080") || h.Weak != 0 {
		t.Fatalf("snippet %q (weak %d): expected the place where the word stands on its own", h.Snippet, h.Weak)
	}
}

func TestFindWord(t *testing.T) {
	for _, tc := range []struct {
		text, word string
		want       uint8
	}{
		{"open port 8080", "port", wordExact},
		{"ports and portability", "port", wordExact}, // a plural is the word
		{"boxes", "box", wordExact},
		{"portability", "port", wordStart},
		{"testing", "test", wordStart},
		{"report", "port", wordInside},
		{"REPORT", "port", wordInside},
		{"Report", "port", wordInside},
		{"latest", "test", wordInside},
		{"the report says: the portable port is open", "port", wordExact}, // found as a word further on
		{"openPort", "port", wordExact},
		{"portNumber", "port", wordExact},
		{"HTTPServer", "server", wordExact},
		{"listen_port", "port", wordExact},
		{"listen-port", "port", wordExact},
		{"(port)", "port", wordExact},
		{"port8080", "port", wordExact},
		{"sha256", "256", wordExact},
		{"x86_64", "64", wordExact},
		{"12567", "256", wordInside},
		{"go test -rerun", "-rerun", wordExact},
		{"go test -rerunning", "-rerun", wordStart},
		{"Main.kt", ".kt", wordExact},
		{"nothing here", "port", wordAbsent},
		{"İstanbul airport", "port", wordInside},
		{"ÉcolePort", "port", wordExact},
		{"日本語のテスト", "テスト", wordInside}, // no spaces between words: all such matches count the same
		{"static tunnel setup", "static tunnel", wordExact},
	} {
		folded := foldSearchText(tc.text)
		got, at := findWord(folded, tc.text, len(folded) == len(tc.text), foldSearchText(tc.word))
		if got != tc.want {
			t.Errorf("findWord(%q, %q) = %d, want %d", tc.text, tc.word, got, tc.want)
		}
		if (at >= 0) != (tc.want != wordAbsent) {
			t.Errorf("findWord(%q, %q): place %d", tc.text, tc.word, at)
		}
	}
	// The place is where the word is found best, not where its letters first turn up.
	text := "the report says: the portable port is open"
	if _, at := findWord(text, text, true, "port"); at != strings.Index(text, "port is open") {
		t.Errorf("place %d, want %d", at, strings.Index(text, "port is open"))
	}
}

func TestFindPhrase(t *testing.T) {
	for _, tc := range []struct {
		text string
		want uint8
	}{
		{"run the release check now", wordExact},
		{"scripts/release-check.sh passes", wordExact},
		{"releaseCheck() is called", wordExact},
		{"the release_check flag", wordExact},
		{"release - check", wordExact},
		{"Release Checks", wordExact},
		{"the release checklist", wordStart},
		{"a prerelease check", wordInside},
		{"release the check", wordAbsent},
		{"releasecheck", wordAbsent},
		{"check the release", wordAbsent},
		{"release  --  check", wordAbsent},
	} {
		folded := foldSearchText(tc.text)
		got, at := findPhrase(folded, tc.text, len(folded) == len(tc.text), []string{"release", "check"})
		if got != tc.want {
			t.Errorf("findPhrase(%q) = %d, want %d", tc.text, got, tc.want)
		}
		if (at >= 0) != (tc.want != wordAbsent) {
			t.Errorf("findPhrase(%q): place %d", tc.text, at)
		}
	}
}

func TestSearchOrder_TheWordsNextToEachOther_ThenInOneMessage_ThenApart(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "next-to-each-other", Title: "A", UpdatedAt: 100},
		&Item{Kind: "user", Text: "here is the test plan for Friday", Ts: 100})
	rankTestSession(mgr, SessionMeta{ID: "in-a-file-name", Title: "A1", UpdatedAt: 95},
		&Item{Kind: "agent", Text: "I wrote docs/test-plan.md", Ts: 95})
	rankTestSession(mgr, SessionMeta{ID: "last-word-started", Title: "A2", UpdatedAt: 90},
		&Item{Kind: "user", Text: "the test planning took all day", Ts: 90})
	rankTestSession(mgr, SessionMeta{ID: "in-one-message", Title: "A3", UpdatedAt: 80},
		&Item{Kind: "agent", Text: "The test passed. Now on to the rest of the plan.", Ts: 80})
	rankTestSession(mgr, SessionMeta{ID: "apart", Title: "B", UpdatedAt: 9001},
		&Item{Kind: "user", Text: "run the test again", Ts: 9000},
		&Item{Kind: "agent", Text: "the plan is ready", Ts: 9001})
	rankTestSession(mgr, SessionMeta{ID: "name-and-message", Title: "Test harness", UpdatedAt: 50},
		&Item{Kind: "user", Text: "a plan for tomorrow", Ts: 50})
	rankTestSession(mgr, SessionMeta{ID: "apart-and-partial", Title: "D", UpdatedAt: 9900},
		&Item{Kind: "user", Text: "the latest thing", Ts: 9900},
		&Item{Kind: "agent", Text: "a plan", Ts: 9901})
	rankTestSession(mgr, SessionMeta{ID: "together-in-a-tool", Title: "E", UpdatedAt: 9950},
		&Item{Kind: "tool", Ts: 9950, Tool: &Tool{CallID: "c", Name: "Bash", Title: "ls", Output: toolOutput(t, "test plan.md")}})
	rankTestSession(mgr, SessionMeta{ID: "message-and-tool", Title: "F", UpdatedAt: 9960},
		&Item{Kind: "user", Text: "run the test", Ts: 9960},
		&Item{Kind: "tool", Ts: 9961, Tool: &Tool{CallID: "c", Name: "Bash", Title: "cat", Output: toolOutput(t, "the plan")}})

	hits := mgr.GlobalSearch(context.Background(), "test plan", "", 20)
	want := []string{"next-to-each-other", "in-a-file-name", "last-word-started", "in-one-message", "apart", "name-and-message", "apart-and-partial", "together-in-a-tool", "message-and-tool"}
	if got := sessionOrder(hits); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v\n%+v", got, want, hits)
	}
	for id, w := range map[string][2]int{
		"next-to-each-other": {2, 0}, "in-a-file-name": {2, 0}, "last-word-started": {2, 1}, "in-one-message": {2, 2},
		"apart": {2, 3}, "name-and-message": {2, 3}, "apart-and-partial": {2, 7},
		"together-in-a-tool": {3, 0}, "message-and-tool": {3, 3},
	} {
		if h := hitOf(t, hits, id); h.Tier != w[0] || h.Weak != w[1] {
			t.Errorf("%s: tier %d weak %d, want %v", id, h.Tier, h.Weak, w)
		}
	}
	// What is shown of words found apart is a piece that holds one of them, in the place the session counts for.
	if h := hitOf(t, hits, "message-and-tool"); h.MatchKind != "tool" || !strings.Contains(h.Snippet, "the plan") {
		t.Errorf("message-and-tool: %+v", h)
	}
	if h := hitOf(t, hits, "name-and-message"); h.MatchKind != "user" || !strings.Contains(h.Snippet, "plan for tomorrow") {
		t.Errorf("name-and-message: %+v", h)
	}
}

// Of a long message, what is shown is where the words stand together.
func TestSearch_ShowsThePhrase_NotTheFirstOfItsWords(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "s", Title: "A", UpdatedAt: 100},
		&Item{Kind: "agent", Text: "I will check that first. " + strings.Repeat("Nothing to see in this sentence. ", 12) + "Then scripts/release-check.sh ran clean.", Ts: 100})
	hits := mgr.GlobalSearch(context.Background(), "release check", "", 20)
	if h := hitOf(t, hits, "s"); !strings.Contains(h.Snippet, "release-check.sh ran clean") || h.Weak != 0 {
		t.Fatalf("snippet %q (weak %d)", h.Snippet, h.Weak)
	}
}

func TestSearch_TheLimitKeepsTheBest_NotTheNewest(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "named", Title: "Geocoding", UpdatedAt: 10},
		&Item{Kind: "user", Text: "hello", Ts: 10})
	rankTestSession(mgr, SessionMeta{ID: "said", Title: "B", UpdatedAt: 20},
		&Item{Kind: "user", Text: "geocoding please", Ts: 20})
	for i := 0; i < 5; i++ {
		rankTestSession(mgr, SessionMeta{ID: fmt.Sprintf("tool-%d", i), Title: "T", UpdatedAt: int64(9000 + i)},
			&Item{Kind: "tool", Ts: int64(9000 + i), Tool: &Tool{CallID: "c", Name: "Bash", Title: "ls", Output: toolOutput(t, "geocoding.csv")}})
	}
	hits := mgr.GlobalSearch(context.Background(), "geocoding", "", 3)
	if got, want := sessionOrder(hits), []string{"named", "said", "tool-4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestSearch_ASessionFoundByNameAndByText_IsReportedForBoth_AndCountsOnce(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "both", Title: "Geocoding fix", UpdatedAt: 100, LastText: "All done."},
		&Item{Kind: "agent", Text: "The geocoding fix is in.", Ts: 90})
	rankTestSession(mgr, SessionMeta{ID: "name-only", Title: "Geocoding again", UpdatedAt: 50},
		&Item{Kind: "user", Text: "hello", Ts: 50})
	rankTestSession(mgr, SessionMeta{ID: "text-only", Title: "C", UpdatedAt: 900},
		&Item{Kind: "user", Text: "geocoding", Ts: 900})

	hits := mgr.GlobalSearch(context.Background(), "geocoding", "", 2)
	if len(hits) != 3 {
		t.Fatalf("expected the two hits of the first session and the one of the second, got %+v", hits)
	}
	if hits[0].SessionID != "both" || hits[0].Kind != "session" || hits[0].Tier != 1 {
		t.Errorf("first: %+v", hits[0])
	}
	if hits[1].SessionID != "both" || hits[1].Kind != "message" || hits[1].Tier != 2 || !strings.Contains(hits[1].Snippet, "geocoding fix is in") {
		t.Errorf("second: %+v", hits[1])
	}
	if hits[2].SessionID != "name-only" {
		t.Errorf("third: %+v", hits[2])
	}
}

func TestSearch_WhatCountsAsSaid(t *testing.T) {
	mgr := rankTestManager(t)
	question, _ := json.Marshal(map[string]any{"questions": []map[string]any{{"question": "Which QUESTIONWORD do you want?", "options": []map[string]any{{"label": "OPTIONWORD"}}}}})
	answer, _ := json.Marshal(map[string]any{"answers": map[string]string{"q": "ANSWERWORD"}})
	plan, _ := json.Marshal(map[string]any{"plan": "1. Do the PLANWORD thing"})
	steps, _ := json.Marshal([]map[string]any{{"content": "STEPWORD", "status": "pending"}})
	command, _ := json.Marshal(map[string]any{"command": "rm PERMWORD"})
	handoff := BuildHandoff(HandoffSource{Title: "The thread before"}, []*Item{
		{ID: "h1", Kind: "user", Text: "please look into HANDEDOVER", Ts: 1},
		{ID: "h2", Kind: "agent", Text: "It is done.", Ts: 2},
	}, nil)
	if !strings.Contains(handoff, "HANDEDOVER") {
		t.Fatalf("the handoff does not quote the earlier thread:\n%s", handoff)
	}
	rankTestSession(mgr, SessionMeta{
		ID: "s", Title: "A", UpdatedAt: 1000, Draft: "not sent yet: DRAFTWORD",
		Asides: []Aside{{ID: "q1", Question: "what about ASIDEWORD?", Answer: "ASIDEANSWER it is", State: "done", Ts: 500, DoneTs: 501}},
	},
		&Item{Kind: "user", Text: "USERWORD", Ts: 1, Blocks: []Block{{Type: "resource", Name: "ATTACHEDWORD.csv"}}},
		&Item{Kind: "agent", Text: "AGENTWORD", Ts: 2},
		&Item{Kind: "thought", Text: "THOUGHTWORD", Ts: 3},
		&Item{Kind: "notice", Text: "NOTICEWORD", Ts: 4},
		&Item{Kind: "plan", Plan: steps, Ts: 5},
		&Item{Kind: "perm", Ts: 6, Perm: &Perm{ReqID: "r1", Kind: "question", Title: "Question", Input: question, Answer: answer}},
		&Item{Kind: "perm", Ts: 7, Perm: &Perm{ReqID: "r2", Kind: "plan", Title: "Plan", Input: plan}},
		&Item{Kind: "perm", Ts: 8, Perm: &Perm{ReqID: "r3", Kind: "tool", Title: "Run a command", Tool: "Bash", Input: command}},
		// The first message of a thread that continues another one: the summary of that one, then what was typed.
		&Item{Kind: "user", Ts: 9, Text: handoff + "\n---\n\n" + "And now the TYPEDAFTER part"},
	)
	for _, tc := range []struct {
		word, in string
		tier     int
	}{
		{"USERWORD", "user", 2},
		{"AGENTWORD", "agent", 2},
		{"ASIDEWORD", "aside", 2},
		{"ASIDEANSWER", "aside", 2},
		{"DRAFTWORD", "draft", 2},
		{"QUESTIONWORD", "question", 2},
		{"OPTIONWORD", "question", 2},
		{"ANSWERWORD", "question", 2},
		{"PLANWORD", "plan", 2},
		{"THOUGHTWORD", "thought", 3},
		{"NOTICEWORD", "notice", 3},
		{"STEPWORD", "plan", 3},
		{"PERMWORD", "perm", 3},
		{"ATTACHEDWORD", "attachment", 3},
		{"TYPEDAFTER", "user", 2},
		{"HANDEDOVER", "history", 3},
	} {
		hits := mgr.GlobalSearch(context.Background(), tc.word, "", 20)
		if len(hits) != 1 || hits[0].MatchKind != tc.in || hits[0].Tier != tc.tier {
			t.Errorf("%s: want one hit in %q of tier %d, got %+v", tc.word, tc.in, tc.tier, hits)
		}
	}
}

func TestSearch_TheBranchIsNotTheName(t *testing.T) {
	mgr := rankTestManager(t)
	rankTestSession(mgr, SessionMeta{ID: "s", Title: "Some work", Branch: "feat/needlebranch", UpdatedAt: 100},
		&Item{Kind: "user", Text: "hello", Ts: 100})
	// The apps look at the branch, the folder and the computer themselves, and put such matches last.
	if hits := mgr.GlobalSearch(context.Background(), "needlebranch", "", 20); len(hits) != 0 {
		t.Fatalf("a branch was reported as a match: %+v", hits)
	}
}

func TestSearch_OfTwoEquallyGoodMatches_TheOrderIsAlwaysTheSame(t *testing.T) {
	mgr := rankTestManager(t)
	for _, id := range []string{"c", "a", "b"} {
		rankTestSession(mgr, SessionMeta{ID: id, Title: "T", UpdatedAt: 100}, &Item{Kind: "user", Text: "geocoding", Ts: 100})
	}
	for i := 0; i < 5; i++ {
		hits := mgr.GlobalSearch(context.Background(), "geocoding", "", 20)
		if got, want := sessionOrder(hits), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// The agents' own records hold more than what was said: what their CLI wrote in
// the user's name, the exchange of a subagent, the summary of a compacted
// session. None of that is a message of the user's.
func TestSearch_InTheAgentsOwnRecords_OnlyWhatWasTypedAndAnsweredCountsAsSaid(t *testing.T) {
	root := nonTmpTestDir(t, "search-rank-disk")
	claudeProj := filepath.Join(root, ".claude", "projects", "-work-demo")
	codexDir := filepath.Join(root, ".codex", "sessions", "2026", "12", "01")
	for _, d := range []string{claudeProj, codexDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claudeID := "aaaaaaaa-1111-2222-3333-444444444444"
	line := func(v map[string]any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	user := func(ts, text string, extra map[string]any) string {
		rec := map[string]any{"type": "user", "timestamp": ts, "cwd": "/work/demo", "sessionId": claudeID, "message": map[string]any{"role": "user", "content": text}}
		for k, v := range extra {
			rec[k] = v
		}
		return line(rec)
	}
	assistant := func(ts string, blocks []map[string]any, extra map[string]any) string {
		rec := map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant", "content": blocks}}
		for k, v := range extra {
			rec[k] = v
		}
		return line(rec)
	}
	claudeLines := []string{
		user("2026-12-01T03:00:00Z", "Please look at TYPEDWORD", nil),
		user("2026-12-01T03:00:01Z", "<command-name>/deploy</command-name>\n<command-args>COMMANDWORD now</command-args>", nil),
		user("2026-12-01T03:00:02Z", "<task-notification><summary>TASKWORD finished</summary></task-notification>", nil),
		user("2026-12-01T03:00:03Z", "<local-command-stdout>STDOUTWORD</local-command-stdout>", nil),
		user("2026-12-01T03:00:04Z", "Caveat: the METAWORD below", map[string]any{"isMeta": true}),
		user("2026-12-01T03:00:05Z", "This session is being continued. SUMMARYWORD was discussed.", map[string]any{"isCompactSummary": true}),
		user("2026-12-01T03:00:06Z", "Find the SUBAGENTASK in the code", map[string]any{"isSidechain": true}),
		user("2026-12-01T03:00:06Z", "Typed and marked as such: HUMANWORD", map[string]any{"origin": map[string]any{"kind": "human"}}),
		user("2026-12-01T03:00:06Z", "From another session: PEERWORD", map[string]any{"origin": map[string]any{"kind": "peer"}}),
		assistant("2026-12-01T03:00:07Z", []map[string]any{{"type": "text", "text": "SUBAGENTREPLY found"}}, map[string]any{"isSidechain": true}),
		assistant("2026-12-01T03:00:08Z", []map[string]any{
			{"type": "thinking", "thinking": "THINKWORD"},
			{"type": "text", "text": "Here is REPLYWORD."},
			{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "echo TOOLWORD"}},
			{"type": "tool_use", "name": "AskUserQuestion", "input": map[string]any{"questions": []map[string]any{{"question": "ASKEDWORD or not?"}}}},
			{"type": "tool_use", "name": "ExitPlanMode", "input": map[string]any{"plan": "First PROPOSEDWORD, then the rest"}},
		}, nil),
		assistant("2026-12-01T03:00:09Z", []map[string]any{{"type": "text", "text": "API Error: ERRORWORD"}}, map[string]any{"isApiErrorMessage": true}),
		line(map[string]any{"type": "ai-title", "aiTitle": "OLDNAMEWORD session", "timestamp": "2026-12-01T03:00:10Z"}),
		// A thread that continues another: the summary and what was typed, as the daemon sends them.
		line(map[string]any{"type": "user", "timestamp": "2026-12-01T03:00:11Z", "message": map[string]any{"role": "user", "content": []map[string]any{
			{"type": "text", "text": handoffHeader + ": Before\n\n- **User**: about DISKHANDOVER\n\n## Now\nContinue this work. The user's next message follows.\n\n---\n\n"},
			{"type": "text", "text": "Carry on with DISKTYPEDAFTER"},
		}}}),
		// The record of a request to the API repeats the whole conversation. It is not read.
		`{"type":"api-request-blob","hash":"x","message":{"role":"user","content":"BLOBWORD in a request"}}`,
	}
	if err := os.WriteFile(filepath.Join(claudeProj, claudeID+".jsonl"), []byte(strings.Join(claudeLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	codexID := "019b0000-1111-7222-8333-555555555555"
	codexItem := func(ts string, payload map[string]any) string {
		return line(map[string]any{"type": "response_item", "timestamp": ts, "payload": payload})
	}
	text := func(s string) []map[string]any { return []map[string]any{{"type": "input_text", "text": s}} }
	codexLines := []string{
		line(map[string]any{"type": "session_meta", "timestamp": "2026-12-01T02:00:00Z", "payload": map[string]any{"id": codexID, "cwd": "/work/codex", "timestamp": "2026-12-01T02:00:00Z"}}),
		codexItem("2026-12-01T02:00:01Z", map[string]any{"type": "message", "role": "developer", "content": text("Follow the DEVELOPERWORD rules")}),
		codexItem("2026-12-01T02:00:02Z", map[string]any{"type": "message", "role": "user", "content": text("Fix the CODEXTYPED bug")}),
		codexItem("2026-12-01T02:00:03Z", map[string]any{"type": "message", "role": "user", "content": text("<turn_aborted>ABORTEDWORD</turn_aborted>")}),
		codexItem("2026-12-01T02:00:04Z", map[string]any{"type": "reasoning", "summary": []map[string]any{{"type": "summary_text", "text": "REASONWORD"}}}),
		codexItem("2026-12-01T02:00:05Z", map[string]any{"type": "message", "role": "assistant", "content": []map[string]any{{"type": "output_text", "text": "CODEXREPLY done"}}}),
		codexItem("2026-12-01T02:00:06Z", map[string]any{"type": "function_call", "name": "shell", "arguments": `{"command":"echo CODEXTOOL"}`}),
	}
	if err := os.WriteFile(filepath.Join(codexDir, "rollout-2026-12-01T02-00-00-"+codexID+".jsonl"), []byte(strings.Join(codexLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Config{StateDir: filepath.Join(root, "state"), ConfigDir: filepath.Join(root, "config"), HomeDir: root}, NewHub())
	defer mgr.Shutdown()

	for _, tc := range []struct {
		word, session, in string
		tier              int
		shows             string
	}{
		{"TYPEDWORD", claudeID, "user", 2, "look at TYPEDWORD"},
		{"COMMANDWORD", claudeID, "user", 2, "/deploy COMMANDWORD now"},
		{"HUMANWORD", claudeID, "user", 2, ""},
		{"PEERWORD", claudeID, "notice", 3, ""},
		{"REPLYWORD", claudeID, "agent", 2, ""},
		{"ASKEDWORD", claudeID, "question", 2, ""},
		{"PROPOSEDWORD", claudeID, "plan", 2, ""},
		{"TASKWORD", claudeID, "notice", 3, ""},
		{"STDOUTWORD", claudeID, "notice", 3, ""},
		{"METAWORD", claudeID, "notice", 3, ""},
		{"ERRORWORD", claudeID, "notice", 3, ""},
		{"SUMMARYWORD", claudeID, "history", 3, ""},
		{"OLDNAMEWORD", claudeID, "history", 3, ""},
		{"SUBAGENTASK", claudeID, "tool", 3, ""},
		{"SUBAGENTREPLY", claudeID, "tool", 3, ""},
		{"THINKWORD", claudeID, "thought", 3, ""},
		{"TOOLWORD", claudeID, "tool", 3, ""},
		{"DISKTYPEDAFTER", claudeID, "user", 2, "Carry on with DISKTYPEDAFTER"},
		{"DISKHANDOVER", claudeID, "history", 3, ""},
		{"CODEXTYPED", codexID, "user", 2, ""},
		{"CODEXREPLY", codexID, "agent", 2, ""},
		{"DEVELOPERWORD", codexID, "notice", 3, ""},
		{"ABORTEDWORD", codexID, "notice", 3, ""},
		{"REASONWORD", codexID, "thought", 3, ""},
		{"CODEXTOOL", codexID, "tool", 3, ""},
	} {
		hits := mgr.GlobalSearch(context.Background(), tc.word, "", 20)
		var got []SearchHit
		for _, h := range hits {
			if h.Kind == "message" {
				got = append(got, h)
			}
		}
		if len(got) != 1 || got[0].SessionID != tc.session || got[0].MatchKind != tc.in || got[0].Tier != tc.tier {
			t.Errorf("%s: want one hit in %q of tier %d, got %+v", tc.word, tc.in, tc.tier, hits)
			continue
		}
		if tc.shows != "" && !strings.Contains(got[0].Snippet, tc.shows) {
			t.Errorf("%s: snippet %q does not show %q", tc.word, got[0].Snippet, tc.shows)
		}
	}
	if hits := mgr.GlobalSearch(context.Background(), "BLOBWORD", "", 20); len(hits) != 0 {
		t.Errorf("the record of a request was searched: %+v", hits)
	}
}

func TestClaudeLineNeverSearched(t *testing.T) {
	for line, want := range map[string]bool{
		`{"type":"api-request-blob","hash":"x"}`:                          true,
		`{"type":"api-request","requestId":"r"}`:                          true,
		`{"type":"file-history-snapshot","messageId":"m"}`:                true,
		`{"type":"summary","summary":"What was done"}`:                    false,
		`{"type":"ai-title","aiTitle":"A name"}`:                          false,
		`{"type":"queue-operation","operation":"enqueue","content":"hi"}`: false,
		`{"type":"user","message":{"role":"user","content":"hi"}}`:        false,
		`{"parentUuid":null,"type":"user","message":{"content":"hi"}}`:    false, // what was said does not name its type first
		`{"parentUuid":"p","type":"api-request"}`:                         false, // not known without reading it: left to the reader
		`not json at all`: false,
		`{"type":"`:       false,
	} {
		if got := claudeLineNeverSearched([]byte(line)); got != want {
			t.Errorf("claudeLineNeverSearched(%s) = %v, want %v", line, got, want)
		}
	}
}
