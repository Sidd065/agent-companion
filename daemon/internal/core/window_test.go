package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A phone follows only the latest part of a long thread (session.window): its snapshot, the resets it is sent
// and the pages of earlier items it asks for stay small, while the laptop goes on getting the whole thread.

func windowTestSession(t *testing.T, n int, textLen int) (*Manager, *Hub, *Session) {
	t.Helper()
	dir := t.TempDir()
	hub := NewHub()
	mgr := NewManager(Config{
		AgyPath: "nonexistent-agy", ClaudePath: "nonexistent-claude", CodexPath: "nonexistent-codex",
		StateDir: filepath.Join(dir, "st"), ConfigDir: filepath.Join(dir, "cfg"), HomeDir: dir,
	}, hub)
	t.Cleanup(mgr.Shutdown)
	s := newSession(mgr, SessionMeta{ID: "long", Agent: "codex", Cwd: dir, Title: "Long"})
	items := make([]*Item, n)
	for i := range items {
		items[i] = &Item{ID: fmt.Sprintf("i%05d", i), Kind: "agent", Seq: int64(i + 1), Text: fmt.Sprintf("%05d ", i) + strings.Repeat("x", textLen)}
	}
	s.tr.LoadItems(items, int64(n))
	mgr.mu.Lock()
	mgr.sessions[s.meta.ID] = s
	mgr.mu.Unlock()
	return mgr, hub, s
}

type windowFrame struct {
	Event string `json:"event"`
	Data  struct {
		Items []*Item `json:"items"`
		Older int     `json:"older"`
		Ops   []Op    `json:"ops"`
	} `json:"data"`
}

func frames(t *testing.T, c *Client) []windowFrame {
	t.Helper()
	var out []windowFrame
	for {
		select {
		case b := <-c.Outbox():
			var f windowFrame
			if err := json.Unmarshal(b, &f); err != nil {
				t.Fatal(err)
			}
			out = append(out, f)
		default:
			return out
		}
	}
}

func ids(items []*Item) string {
	if len(items) == 0 {
		return "none"
	}
	return items[0].ID + ".." + items[len(items)-1].ID
}

func TestWindowedSnapshot_holdsTheLatestItemsAndSaysHowManyCameBefore(t *testing.T) {
	_, hub, s := windowTestSession(t, 1000, 50)
	phone, laptop := NewClient("phone"), NewClient("laptop")
	hub.Add(phone)
	hub.Add(laptop)

	s.SubscribeWindow(phone, 0, 300)
	s.Subscribe(laptop, 0)
	p := frames(t, phone)
	if len(p) != 1 || p[0].Event != "session.snapshot" {
		t.Fatalf("phone got %+v", p)
	}
	if got := ids(p[0].Data.Items); got != "i00700..i00999" || p[0].Data.Older != 700 {
		t.Fatalf("phone's snapshot: %s, older %d; want the last 300 and 700 before them", got, p[0].Data.Older)
	}
	l := frames(t, laptop)
	if got := ids(l[0].Data.Items); got != "i00000..i00999" || l[0].Data.Older != 0 {
		t.Fatalf("laptop's snapshot: %s, older %d; want the whole thread", got, l[0].Data.Older)
	}
}

func TestWindowedSnapshot_staysWithinTheByteBudget(t *testing.T) {
	// 64 KB items: 4 MB holds 63 of them, whatever the client asked for. A single item bigger than the budget
	// is still sent (at least one).
	_, hub, s := windowTestSession(t, 200, 64*1024)
	phone := NewClient("phone")
	hub.Add(phone)
	s.SubscribeWindow(phone, 0, 2000)
	f := frames(t, phone)[0]
	n := len(f.Data.Items)
	if n == 0 || n > 64 || f.Data.Older != 200-n {
		t.Fatalf("got %d items, older %d", n, f.Data.Older)
	}
	b, _ := json.Marshal(f.Data.Items)
	if len(b) > WindowBytes+64*1024 {
		t.Fatalf("snapshot of %d bytes", len(b))
	}
	if f.Data.Items[n-1].ID != "i00199" {
		t.Fatalf("the newest item is missing: %s", ids(f.Data.Items))
	}
}

func TestItemsBefore_pagesBackToTheStartInOrder(t *testing.T) {
	_, _, s := windowTestSession(t, 1000, 50)
	got := []*Item{}
	before := "i00700"
	for page := 0; page < 10; page++ {
		items, older, err := s.ItemsBefore(before, 300)
		if err != nil {
			t.Fatal(err)
		}
		got = append(append([]*Item{}, items...), got...)
		if older != 700-len(got) {
			t.Fatalf("page %d: older %d with %d fetched", page, older, len(got))
		}
		if older == 0 {
			break
		}
		before = items[0].ID
	}
	if len(got) != 700 || ids(got) != "i00000..i00699" {
		t.Fatalf("fetched %d: %s", len(got), ids(got))
	}
	for i, it := range got {
		if it.ID != fmt.Sprintf("i%05d", i) {
			t.Fatalf("out of order at %d: %s", i, it.ID)
		}
	}
	if _, _, err := s.ItemsBefore("no-such-item", 10); err == nil {
		t.Fatal("an unknown item should be an error")
	}
	// The items handed out are copies: they are sent after the session's lock is let go.
	items, _, _ := s.ItemsBefore("i00001", 1)
	items[0].Text = "changed by the caller"
	if s.tr.Items[0].Text == "changed by the caller" {
		t.Fatal("ItemsBefore handed out the session's own item")
	}
}

func TestReset_isWindowedForAWindowedClientOnly(t *testing.T) {
	_, hub, s := windowTestSession(t, 10, 20)
	phone, laptop := NewClient("phone"), NewClient("laptop")
	hub.Add(phone)
	hub.Add(laptop)
	s.SubscribeWindow(phone, 0, 300)
	s.Subscribe(laptop, 0)
	frames(t, phone)
	frames(t, laptop)

	// The thread is replaced by 1000 items (as after a replay of Claude's history).
	items := make([]*Item, 1000)
	for i := range items {
		items[i] = &Item{ID: fmt.Sprintf("r%05d", i), Kind: "agent", Text: "replayed"}
	}
	s.mu.Lock()
	seqBefore := s.tr.Seq
	s.queueOpsLocked(s.tr.ResetWith(items))
	s.mu.Unlock()
	s.flush()

	reset := func(fs []windowFrame) Op {
		for _, f := range fs {
			for _, op := range f.Data.Ops {
				if op.Op == "reset" {
					return op
				}
			}
		}
		t.Fatalf("no reset in %+v", fs)
		return Op{}
	}
	if op := reset(frames(t, phone)); ids(op.Items) != "r00700..r00999" || op.Older != 700 {
		t.Fatalf("phone's reset: %s, older %d", ids(op.Items), op.Older)
	}
	if op := reset(frames(t, laptop)); len(op.Items) != 1000 || op.Older != 0 {
		t.Fatalf("laptop's reset: %d items, older %d", len(op.Items), op.Older)
	}

	// Coming back after a drop (since a seq before the reset), the phone's delta is windowed too.
	phone2 := NewClient("phone2")
	hub.Add(phone2)
	s.SubscribeWindow(phone2, seqBefore, 100)
	fs := frames(t, phone2)
	if len(fs) != 1 || fs[0].Event != "session.delta" {
		t.Fatalf("phone2 got %+v", fs)
	}
	if op := reset(fs); ids(op.Items) != "r00900..r00999" || op.Older != 900 {
		t.Fatalf("phone2's reset: %s, older %d", ids(op.Items), op.Older)
	}

	// Unsubscribing forgets the window: subscribed again without one, the client gets the whole thread.
	phone.Subscribe("long", false)
	s.Subscribe(phone, 0)
	if f := frames(t, phone)[0]; len(f.Data.Items) != 1000 {
		t.Fatalf("got %d items", len(f.Data.Items))
	}
}
