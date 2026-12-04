package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShares_SurviveARestart_EndOnTime_AndAreBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shares.json")
	r := OpenShares(path)
	l, err := r.Create("s1", "  Riya  ", SharePromptAsk, "", time.Hour, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.KeyBytes()) != 32 || len(l.ID) < 10 || l.Show != ShareShowMessages || l.Label != "Riya" || l.ExpiresAt-l.CreatedAt != time.Hour.Milliseconds() {
		t.Fatalf("link: %+v", l)
	}
	forever, _ := r.Create("s2", "", SharePromptNone, ShareShowAll, 0, "phone")
	if forever.ExpiresAt != 0 || forever.ID == l.ID || forever.Key == l.Key {
		t.Fatalf("second link: %+v", forever)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the file with the keys: %v %v", st, err)
	}

	again := OpenShares(path)
	if got, ok := again.Get(l.ID); !ok || got != l {
		t.Fatalf("after a restart: %+v %v", got, ok)
	}
	if n := again.Count("s1"); n != 1 {
		t.Errorf("links to s1: %d", n)
	}
	again.Opened(l.ID)
	if got, _ := OpenShares(path).Get(l.ID); got.Opens != 1 || got.LastOpened == 0 {
		t.Errorf("an opening was not kept: %+v", got)
	}

	// A link whose time is up is not there any more, also for one that reads the file.
	b, _ := os.ReadFile(path)
	var list []map[string]any
	_ = json.Unmarshal(b, &list)
	for _, m := range list {
		if m["id"] == l.ID {
			m["expiresAt"] = time.Now().Add(-time.Minute).UnixMilli()
		}
	}
	b, _ = json.Marshal(list)
	_ = os.WriteFile(path, b, 0o600)
	ended := OpenShares(path)
	if _, ok := ended.Get(l.ID); ok {
		t.Errorf("a link whose time is up was found")
	}
	if got := ended.List(""); len(got) != 1 || got[0].ID != forever.ID {
		t.Errorf("list: %+v", got)
	}

	// Not more than so many to one session.
	for i := 0; i < maxLinksPerSession; i++ {
		if _, err := ended.Create("s3", "", SharePromptNone, "", 0, ""); err != nil {
			t.Fatalf("link %d: %v", i+1, err)
		}
	}
	if _, err := ended.Create("s3", "", SharePromptNone, "", 0, ""); err == nil {
		t.Errorf("one link too many was made")
	}
	if gone := ended.RevokeSession("s3"); len(gone) != maxLinksPerSession || ended.Count("s3") != 0 {
		t.Errorf("revoking a session's links: %d gone, %d left", len(gone), ended.Count("s3"))
	}

	// A file that cannot be read: no links, rather than links nobody can end.
	_ = os.WriteFile(path, []byte("{not json"), 0o600)
	if got := OpenShares(path).List(""); len(got) != 0 {
		t.Errorf("links from an unreadable file: %+v", got)
	}
}

func TestGuestView_PassesOnWhatWasSaid_AndDropsWhatItDoesNotKnow(t *testing.T) {
	v := &GuestView{SessionID: "s1", LinkID: "L1"}
	question, _ := json.Marshal(map[string]any{"questions": []map[string]any{{"question": "Which one?"}}})
	command, _ := json.Marshal(map[string]any{"command": "rm -rf SECRETPATH"})
	items := []*Item{
		{ID: "u1", Kind: "user", Text: "hello", Ref: "claude-uuid", From: "Riya", Link: "L1",
			Blocks: []Block{{Type: "image", URI: "att:s1/a.png", Name: "a.png"}, {Type: "link", URI: "file:///home/me/SECRETPATH/notes.txt", Name: "notes.txt", Text: "SECRETTEXT"}}},
		{ID: "u2", Kind: "user", Text: "from another link", From: "Sam", Link: "L2"},
		{ID: "t1", Kind: "thought", Text: "SECRETTHOUGHT"},
		{ID: "c1", Kind: "tool", Tool: &Tool{CallID: "c1", Name: "Bash", Title: "SECRETCOMMAND", Output: command}},
		{ID: "n1", Kind: "notice", Text: "SECRETNOTICE"},
		{ID: "p1", Kind: "plan", Plan: command},
		{ID: "q1", Kind: "perm", State: "resolved", Perm: &Perm{ReqID: "r1", Kind: "question", Title: "Question", Input: question}},
		{ID: "q2", Kind: "perm", State: "pending", Perm: &Perm{ReqID: "r2", Kind: "tool", Title: "Run", Tool: "Bash", Input: command, BlockedPath: "/SECRETPATH"}},
		{ID: "a1", Kind: "agent", Text: "the answer"},
		{ID: "e1", Kind: "turn", Turn: &Turn{StopReason: "end_turn", DurationMs: 5}},
	}
	got := v.Items(items)
	var kinds []string
	for _, it := range got {
		kinds = append(kinds, it.Kind)
	}
	if k := strings.Join(kinds, " "); k != "user user step step step step perm step agent turn" {
		t.Errorf("kinds: %s", k)
	}
	b, _ := json.Marshal(got)
	text := string(b)
	for _, never := range []string{"SECRET", "claude-uuid", "L2", "file://", "rm -rf"} {
		if strings.Contains(text, never) {
			t.Errorf("%q got through: %s", never, text)
		}
	}
	for _, want := range []string{"hello", "the answer", "Which one?", "att:s1/a.png", "notes.txt", `"from":"Riya"`, `"link":"L1"`, `"from":"Sam"`} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing: %s", want, text)
		}
	}

	// More text is passed on for what was passed on as it is, and for nothing else.
	ops := v.ops([]Op{{Op: "append", ID: "a1", Text: " goes on"}, {Op: "append", ID: "t1", Text: "SECRETMORE"}, {Op: "append", ID: "unknown", Text: "SECRETMORE"},
		{Op: "remove", ID: "u1"}, {Op: "something-new", ID: "a1", Text: "SECRETMORE"}})
	if b, _ = json.Marshal(ops); len(ops) != 2 || strings.Contains(string(b), "SECRET") {
		t.Errorf("ops: %s", b)
	}

	// Events: those of its session, cut down; nothing of anything else, and nothing it does not know.
	if _, ok := v.Filter("session.changed", Summary{ID: "s2", Title: "other"}); ok {
		t.Errorf("another session's change got through")
	}
	out, ok := v.Filter("session.changed", Summary{ID: "s1", Title: "mine", Cwd: "/SECRETPATH", LastText: "SECRETLAST", Branch: "SECRETBRANCH", State: "idle"})
	if b, _ = json.Marshal(out); !ok || strings.Contains(string(b), "SECRET") || !strings.Contains(string(b), "mine") {
		t.Errorf("its session's change: %s %v", b, ok)
	}
	for _, ev := range []string{"notify", "sessions.invalidate", "terms.changed", "devices.changed", "session.live", "session.usage", "session.config", "session.asides", "session.proposals", "shares.changed", "claude.rateLimit"} {
		if _, ok := v.Filter(ev, map[string]any{"id": "s1", "sessionId": "s1"}); ok {
			t.Errorf("%s got through", ev)
		}
	}
	if _, ok := v.Filter("session.ops", map[string]any{"id": "s2", "ops": []Op{{Op: "add", Item: items[0]}}}); ok {
		t.Errorf("another session's ops got through")
	}
	if _, ok := v.Filter("share.ended", map[string]any{"reason": "revoked"}); !ok {
		t.Errorf("the share endpoint's own word did not get through")
	}

	// The whole thread, for a link that shows it: all of it, but not the ids other links' messages carry.
	all := (&GuestView{SessionID: "s1", LinkID: "L1", All: true}).Items(items)
	b, _ = json.Marshal(all)
	if text = string(b); len(all) != len(items) || !strings.Contains(text, "SECRETTHOUGHT") || !strings.Contains(text, "SECRETCOMMAND") || strings.Contains(text, "L2") || strings.Contains(text, "claude-uuid") {
		t.Errorf("the whole thread: %s", text)
	}
}

func TestGuestPreface_KeepsAMessageFromBeingACommand(t *testing.T) {
	for _, from := range []string{"Riya", "", "  "} {
		p := guestPreface(from)
		if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "!") || !strings.HasSuffix(p, "\n\n") || !strings.Contains(p, "not from the owner") {
			t.Errorf("preface for %q: %q", from, p)
		}
	}
	if !strings.Contains(guestPreface(""), "a guest") || !strings.Contains(guestPreface("Riya"), "from Riya,") {
		t.Errorf("who it is from is not said")
	}
}
