package server

import (
	"strings"
	"testing"
)

// A deleted thread is in Recently deleted with its notes, and the user's apps
// can bring it back; the links to it end when it is deleted, and their holders
// can't see the trash or restore anything.
func TestTrash_ADeletedThread_ComesBackFromRecentlyDeleted(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Planning the week", "Hello. [bash:ls]")
	h.owner.call(t, "session.note.set", map[string]any{"id": sid, "note": "the notes that matter", "origin": "laptop-1"})
	_, linkID, key := h.link(t, sid, map[string]any{"show": "all"})
	guest, atGuest, _ := h.guest(t, linkID, key)
	if _, msg := guest.try(t, "trash.list", nil); msg == "" {
		t.Fatal("the holder of a link could list the trash")
	}
	owner := &eventLog{c: h.owner}

	h.owner.call(t, "session.delete", map[string]any{"id": sid})
	// Both, in either order.
	removed, trashed := false, false
	owner.wait(t, "the thread leaving the list, and the trash changing", func(ev string, d map[string]any) bool {
		removed = removed || ev == "session.removed" && d["id"] == sid
		trashed = trashed || ev == "trash.changed" && d["id"] == sid
		return removed && trashed
	})
	atGuest.wait(t, "the link ending", func(ev string, d map[string]any) bool { return ev == "share.ended" })

	list := h.owner.call(t, "trash.list", nil).(map[string]any)
	items, _ := list["items"].([]any)
	if len(items) != 1 || list["days"] != float64(30) {
		t.Fatalf("trash.list = %s", asJSON(list))
	}
	it := items[0].(map[string]any)
	if it["id"] != sid || it["title"] != "Planning the week" || it["note"] != "the notes that matter" || it["expiresAt"].(float64) <= it["deletedAt"].(float64) {
		t.Fatalf("the deleted thread: %s", asJSON(it))
	}
	for _, s := range h.owner.call(t, "sessions.list", nil).([]any) {
		if s.(map[string]any)["id"] == sid {
			t.Fatal("the deleted thread is still in the list")
		}
	}

	res := h.owner.call(t, "trash.restore", map[string]any{"id": sid}).(map[string]any)
	back, _ := res["session"].(map[string]any)
	if back == nil || back["id"] != sid || back["note"] != "the notes that matter" {
		t.Fatalf("trash.restore = %s", asJSON(res))
	}
	owner.wait(t, "the list being refreshed", func(ev string, d map[string]any) bool { return ev == "sessions.invalidate" && d["id"] == sid })
	found := false
	for _, s := range h.owner.call(t, "sessions.list", nil).([]any) {
		found = found || s.(map[string]any)["id"] == sid
	}
	if !found {
		t.Fatal("the restored thread is not in the list")
	}
	if items, _ := h.owner.call(t, "trash.list", nil).(map[string]any)["items"].([]any); len(items) != 0 {
		t.Fatalf("the trash after restoring: %v", items)
	}
	// It works as before.
	h.owner.call(t, "session.prompt", map[string]any{"id": sid, "text": "And again."})
	h.idle(t, sid, 2)

	// Deleted for good.
	h.owner.call(t, "session.delete", map[string]any{"id": sid})
	if _, msg := h.owner.try(t, "trash.purge", map[string]any{}); !strings.Contains(msg, "which thread") {
		t.Fatalf("trash.purge without a thread: %q", msg)
	}
	h.owner.call(t, "trash.purge", map[string]any{"id": sid})
	if items, _ := h.owner.call(t, "trash.list", nil).(map[string]any)["items"].([]any); len(items) != 0 {
		t.Fatalf("the trash after purging: %v", items)
	}
	if _, msg := h.owner.try(t, "trash.restore", map[string]any{"id": sid}); msg == "" {
		t.Fatal("restored a thread that was deleted for good")
	}
}
