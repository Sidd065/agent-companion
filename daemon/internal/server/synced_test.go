package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentc/internal/core"
	"agentc/internal/secure"
)

// What a user writes for themselves in a thread (the message they have not
// sent yet, their notes) is on every one of their devices, as it is written.

func TestSynced_AnUnsentMessageAndNotes_AreOnEveryDeviceOfTheUsers_AndOnNobodyElses(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Planning the week", "Hello. [bash:ls]")
	before := h.idle(t, sid, 1)

	// A second app of the same user (their phone), and somebody who was sent a link to the thread.
	phone := dialTestRPC(t, h.ts.URL, h.daemonPub, h.devKey, secure.ModeConnect, "", nil)
	t.Cleanup(func() { _ = phone.conn.Close() })
	hello := phone.call(t, "hello", map[string]any{"device": "Owner's phone", "app": "test"}).(map[string]any)
	if caps := asJSON(hello["capabilities"]); !strings.Contains(caps, `"drafts.sync"`) || !strings.Contains(caps, `"notes.sync"`) {
		t.Fatalf("the daemon does not say that it keeps drafts and notes: %s", caps)
	}
	laptop, onPhone := &eventLog{c: h.owner}, &eventLog{c: phone}
	_, linkID, key := h.link(t, sid, map[string]any{"show": "all"})
	guest, atGuest, _ := h.guest(t, linkID, key)

	changed := func(field string, want any) func(string, map[string]any) bool {
		return func(ev string, d map[string]any) bool {
			return ev == "session.changed" && d["id"] == sid && d[field] == want
		}
	}

	// Written on the laptop: there on the phone, with when and by whom. The thread itself has not changed.
	set := h.owner.call(t, "session.draft.set", map[string]any{"id": sid, "draft": "Half a thought, to be finis", "origin": "laptop-1"}).(map[string]any)
	at, _ := set["at"].(float64)
	if set["ok"] != true || at <= 0 {
		t.Fatalf("draft.set: %v", set)
	}
	got := onPhone.wait(t, "the unsent message on the phone", changed("draft", "Half a thought, to be finis"))
	if got["draftBy"] != "laptop-1" || got["draftAt"] != at || got["updatedAt"] != before["updatedAt"] {
		t.Errorf("what the phone was told: by %v at %v (set at %v), thread updated %v (was %v)", got["draftBy"], got["draftAt"], at, got["updatedAt"], before["updatedAt"])
	}
	// The app that wrote it hears of it too, and knows its own name on it.
	laptop.wait(t, "the laptop's own change coming back", changed("draftBy", "laptop-1"))

	// Finished on the phone: back on the laptop.
	phone.call(t, "session.draft.set", map[string]any{"id": sid, "draft": "Half a thought, to be finished on the phone", "origin": "phone-1"})
	back := laptop.wait(t, "the phone's text on the laptop", changed("draft", "Half a thought, to be finished on the phone"))
	if back["draftBy"] != "phone-1" || back["draftAt"].(float64) < at {
		t.Errorf("what the laptop was told: %v at %v", back["draftBy"], back["draftAt"])
	}
	// Saying the same again changes nothing: not the time, not whose it is, and nobody is told.
	onPhone.settle(200 * time.Millisecond)
	seen := len(onPhone.seen)
	again := h.owner.call(t, "session.draft.set", map[string]any{"id": sid, "draft": "Half a thought, to be finished on the phone", "origin": "laptop-1"}).(map[string]any)
	if again["at"] != back["draftAt"] {
		t.Errorf("the same text again moved its time from %v to %v", back["draftAt"], again["at"])
	}
	onPhone.settle(300 * time.Millisecond)
	for _, m := range onPhone.seen[seen:] {
		if m["event"] == "session.changed" {
			t.Errorf("the same text again was announced: %v", m)
		}
	}

	// Notes, the same way.
	note := "- [ ] ask about the tests\n- [x] read the plan — ✓"
	h.owner.call(t, "session.note.set", map[string]any{"id": sid, "note": note, "origin": "laptop-1"})
	n := onPhone.wait(t, "the notes on the phone", changed("note", note))
	if n["noteBy"] != "laptop-1" || n["noteAt"] == nil || n["draft"] != "Half a thought, to be finished on the phone" {
		t.Errorf("what the phone was told about the notes: %v", n)
	}

	// An app that starts later is told both with the list of threads.
	var mine map[string]any
	for _, s := range phone.call(t, "sessions.list", nil).([]any) {
		if s.(map[string]any)["id"] == sid {
			mine = s.(map[string]any)
		}
	}
	if mine == nil || mine["draft"] != "Half a thought, to be finished on the phone" || mine["note"] != note {
		t.Errorf("the list of threads: %v", mine)
	}
	// And the daemon has them after a restart: they are in the thread's own file.
	var kept []string
	_ = filepath.Walk(filepath.Dir(h.work), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".json") {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "to be finished on the phone") && strings.Contains(string(b), "ask about the tests") {
				kept = append(kept, path)
			}
		}
		return nil
	})
	if len(kept) != 1 {
		t.Errorf("the draft and the notes are in %d files of the daemon's, not in the thread's one: %v", len(kept), kept)
	}

	// Something too long to keep is refused, and what was there stays.
	if _, msg := h.owner.try(t, "session.draft.set", map[string]any{"id": sid, "draft": strings.Repeat("x", core.MaxSyncedText+1), "origin": "laptop-1"}); !strings.Contains(msg, "too long") {
		t.Errorf("a draft of %d letters: %q", core.MaxSyncedText+1, msg)
	}
	if _, msg := h.owner.try(t, "session.note.set", map[string]any{"id": "no-such-thread", "note": "x"}); msg == "" {
		t.Error("notes for a thread that is not there were taken")
	}

	// The holder of a link to the thread, even one that shows everything, learns none of it,
	// and cannot write either.
	atGuest.settle(500 * time.Millisecond)
	opened := guest.call(t, "share.open", nil)
	for _, told := range []string{atGuest.dump(), asJSON(opened)} {
		for _, secret := range []string{"Half a thought", "ask about the tests", `"draft`, `"note`} {
			if strings.Contains(told, secret) {
				t.Errorf("a guest was told %q: %s", secret, told)
			}
		}
	}
	for _, method := range []string{"session.draft.set", "session.note.set"} {
		if _, msg := guest.try(t, method, map[string]any{"id": sid, "draft": "from a guest", "note": "from a guest"}); msg == "" {
			t.Errorf("a guest may call %s", method)
		}
	}

	// Sent, from whichever device: it is no longer an unsent message anywhere. The notes stay.
	phone.call(t, "session.prompt", map[string]any{"id": sid, "text": "Half a thought, to be finished on the phone"})
	gone := laptop.wait(t, "the sent message to stop being a draft", func(ev string, d map[string]any) bool {
		return ev == "session.changed" && d["id"] == sid && d["draft"] == nil && d["draftAt"] != nil && d["draftAt"].(float64) >= back["draftAt"].(float64)
	})
	if gone["note"] != note {
		t.Errorf("the notes after sending: %v", gone["note"])
	}
	h.idle(t, sid, 2)

	// A draft that is not what was sent stays one.
	h.owner.call(t, "session.draft.set", map[string]any{"id": sid, "draft": "Something for later", "origin": "laptop-1"})
	phone.call(t, "session.prompt", map[string]any{"id": sid, "text": "Something for now"})
	if sum := h.idle(t, sid, 3); sum["draft"] != "Something for later" {
		t.Errorf("the draft after another message was sent: %v", sum["draft"])
	}
	// Emptied by the user: gone on every device, and said to be theirs to have emptied.
	h.owner.call(t, "session.draft.set", map[string]any{"id": sid, "draft": "", "origin": "laptop-1"})
	onPhone.wait(t, "the emptied draft", func(ev string, d map[string]any) bool {
		return ev == "session.changed" && d["id"] == sid && d["draft"] == nil && d["draftBy"] == "laptop-1"
	})
}
