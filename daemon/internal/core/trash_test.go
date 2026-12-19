package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func trashTestManager(t *testing.T, root string, extra func(*Config)) *Manager {
	t.Helper()
	cfg := Config{
		StateDir:   filepath.Join(root, "state"),
		ConfigDir:  filepath.Join(root, "config"),
		HomeDir:    root,
		AgyDataDir: filepath.Join(root, "agy"),
		AgyPath:    "nonexistent-agy",
		ClaudePath: "nonexistent-claude",
		CodexPath:  "nonexistent-codex",
	}
	if extra != nil {
		extra(&cfg)
	}
	mgr := NewManager(cfg, NewHub())
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustNotExist(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is still there (%v)", p, err)
		}
	}
}

func mustExist(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

func historyHas(mgr *Manager, id string) bool {
	for _, h := range mgr.History(context.Background(), true) {
		if h.ID == id {
			return true
		}
	}
	return false
}

func listHas(mgr *Manager, id string) bool {
	for _, s := range mgr.List(context.Background(), true) {
		if s.ID == id {
			return true
		}
	}
	return false
}

// A deleted Claude thread waits in the trash with its notes, the transcript
// it had in the app (even what wasn't saved yet), its attachments and
// Claude's own files, through a restart of the daemon, and comes back whole.
func TestTrashClaudeThreadComesBackWhole(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	root := t.TempDir()
	id := "0d1e2f30-4152-4637-8899-aabbccddeeff"
	proj := filepath.Join(root, ".claude", "projects", "-work-octave")
	transcript := filepath.Join(proj, id+".jsonl")
	writeTestFile(t, transcript, `{"type":"user","timestamp":"2026-12-01T03:00:00Z","cwd":"/work/octave","sessionId":"`+id+`","message":{"role":"user","content":"Plan the connectors"}}`+"\n")
	writeTestFile(t, transcript+".rewound-1", "{}\n")
	writeTestFile(t, filepath.Join(proj, id, "subagents", "agent-1.jsonl"), "{}\n")
	old := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	if err := os.Chtimes(transcript, old, old); err != nil {
		t.Fatal(err)
	}

	mgr := trashTestManager(t, root, nil)
	s := newSession(mgr, SessionMeta{ID: id, Agent: "claude", Cwd: "/work/octave", Title: "OCTAVE Development", UpdatedAt: old.UnixMilli()})
	s.tr.LoadItems([]*Item{{ID: "1", Kind: "user", Text: "Plan the connectors"}, {ID: "2", Kind: "agent", Text: "Here is a plan."}}, 2)
	mgr.mu.Lock()
	mgr.sessions[id] = s
	mgr.mu.Unlock()
	if _, err := mgr.SetNote(id, "check all cases where octave failed", "laptop"); err != nil {
		t.Fatal(err)
	}
	// Not saved yet when the thread is deleted (saves wait a moment).
	s.mu.Lock()
	s.tr.add(&Item{ID: "3", Kind: "agent", Text: "One more thing."})
	s.mu.Unlock()
	writeTestFile(t, filepath.Join(mgr.attachmentDir(id), "shot.png"), "png")
	if err := mgr.setClaudePinned(id, true); err != nil {
		t.Fatal(err)
	}
	if !historyHas(mgr, id) {
		t.Fatal("the Claude conversation isn't in the history to begin with")
	}

	ctx := context.Background()
	if err := mgr.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, transcript, transcript+".rewound-1", filepath.Join(proj, id), mgr.attachmentDir(id), mgr.sessionFile(id))
	if mgr.Get(id) != nil || historyHas(mgr, id) || listHas(mgr, id) {
		t.Fatal("the deleted thread is still listed")
	}
	if mgr.claudeAnnotations()[id].Pinned {
		t.Fatal("the deleted thread is still pinned")
	}
	items := mgr.ListTrash()
	if len(items) != 1 {
		t.Fatalf("trash = %+v", items)
	}
	it := items[0]
	if it.ID != id || it.Agent != "claude" || it.Title != "OCTAVE Development" || it.Note != "check all cases where octave failed" ||
		it.Cwd != "/work/octave" || it.Size <= 0 || time.Since(time.UnixMilli(it.DeletedAt)) > time.Minute ||
		it.ExpiresAt != it.DeletedAt+(30*24*time.Hour).Milliseconds() {
		t.Fatalf("trash item = %+v", it)
	}
	// Deleting it again changes nothing.
	if err := mgr.Delete(ctx, id); err != nil || len(mgr.ListTrash()) != 1 {
		t.Fatalf("second delete: %v, trash %+v", err, mgr.ListTrash())
	}

	// After a restart it is still there to restore, and not back in the list.
	mgr.Shutdown()
	mgr = trashTestManager(t, root, nil)
	if mgr.Get(id) != nil || listHas(mgr, id) {
		t.Fatal("the deleted thread is back in the list after a restart")
	}
	if items := mgr.ListTrash(); len(items) != 1 || items[0].ID != id {
		t.Fatalf("trash after a restart = %+v", items)
	}

	sum, err := mgr.RestoreTrash(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if sum == nil || sum.ID != id || sum.Note != "check all cases where octave failed" || sum.Title != "OCTAVE Development" {
		t.Fatalf("restored = %+v", sum)
	}
	mustExist(t, transcript, transcript+".rewound-1", filepath.Join(proj, id, "subagents", "agent-1.jsonl"),
		filepath.Join(mgr.attachmentDir(id), "shot.png"), mgr.sessionFile(id))
	if info, _ := os.Stat(transcript); !info.ModTime().Equal(old) {
		t.Fatalf("the transcript's time changed: %v", info.ModTime())
	}
	rs := mgr.Get(id)
	if rs == nil {
		t.Fatal("the restored thread isn't loaded")
	}
	rs.mu.Lock()
	n := len(rs.tr.Items)
	rs.mu.Unlock()
	if n != 3 {
		t.Fatalf("the restored transcript has %d items, want 3", n)
	}
	if !historyHas(mgr, id) || !listHas(mgr, id) || !mgr.claudeAnnotations()[id].Pinned {
		t.Fatal("the restored thread isn't listed and pinned as it was")
	}
	if len(mgr.ListTrash()) != 0 {
		t.Fatalf("trash after restoring = %+v", mgr.ListTrash())
	}
	mustNotExist(t, mgr.trashPath(id))
}

// A Codex thread the app only knew from Codex's history: its rollouts go to
// the trash and back, and so does what agentc noted about it.
func TestTrashCodexThreadComesBack(t *testing.T) {
	root := nonTmpTestDir(t, "trash-codex")
	tid := "019b1111-2222-7333-8444-555566667777"
	rollout := filepath.Join(root, ".codex", "sessions", "2026", "12", "01", "rollout-2026-12-01T02-00-00-"+tid+".jsonl")
	writeTestFile(t, rollout, `{"type":"session_meta","timestamp":"2026-12-01T02:00:00Z","payload":{"id":"`+tid+`","cwd":"/work/octave","timestamp":"2026-12-01T02:00:00Z"}}`+"\n"+
		`{"type":"event_msg","timestamp":"2026-12-01T02:01:00Z","payload":{"type":"user_message","message":"Give Octave a file system"}}`+"\n")
	lock := filepath.Join(root, ".codex", "thread-writer-locks", tid+".lock")
	writeTestFile(t, lock, "")

	mgr := trashTestManager(t, root, nil)
	pinned := true
	if err := mgr.saveCodexAnnotations(map[string]codexLocalAnnotation{tid: {Title: "OCTAVE Development", Pinned: &pinned}}); err != nil {
		t.Fatal(err)
	}
	if !historyHas(mgr, tid) {
		t.Fatal("the Codex thread isn't in the history to begin with")
	}
	ctx := context.Background()
	if err := mgr.Delete(ctx, tid); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, rollout, lock)
	if historyHas(mgr, tid) {
		t.Fatal("the deleted Codex thread is still in the history")
	}
	if _, ok := mgr.loadCodexAnnotations()[tid]; ok {
		t.Fatal("the deleted thread's title and pin are still noted")
	}
	if items := mgr.ListTrash(); len(items) != 1 || items[0].ID != tid || items[0].Agent != "codex" || items[0].Title != "OCTAVE Development" {
		t.Fatalf("trash = %+v", items)
	}

	sum, err := mgr.RestoreTrash(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if sum != nil {
		t.Fatalf("a thread only Codex had came back as agentc's: %+v", sum)
	}
	mustExist(t, rollout)
	ann, ok := mgr.loadCodexAnnotations()[tid]
	if !ok || ann.Title != "OCTAVE Development" || ann.Pinned == nil || !*ann.Pinned {
		t.Fatalf("annotation after restoring = %+v", ann)
	}
	if !historyHas(mgr, tid) {
		t.Fatal("the restored Codex thread isn't in the history")
	}
}

// An agy thread is hidden while it is in the trash; Antigravity keeps its
// conversation until the trash is emptied of it, and it isn't dropped from
// the trash while Antigravity can't be asked to delete it.
func TestTrashAgyThreadIsHiddenUntilPurged(t *testing.T) {
	root := t.TempDir()
	agy := filepath.Join(root, "agy")
	writeTestFile(t, filepath.Join(agy, "cache", "conversation_metadata.json"),
		`{"conversations":{"agy-1":{"summary":{"Title":"Agy one","NumSteps":2,"UpdatedAt":"2026-12-01T04:00:00Z"}},"agy-2":{"summary":{"Title":"Agy two","NumSteps":2,"UpdatedAt":"2026-12-01T05:00:00Z"}}}}`)
	for _, id := range []string{"agy-1", "agy-2"} {
		writeTestFile(t, filepath.Join(agy, "conversations", id+".db"), "db")
	}
	mgr := trashTestManager(t, root, nil)
	s := newSession(mgr, SessionMeta{ID: "agy-1", Agent: "agy", Title: "Agy one", Note: "keep this"})
	mgr.mu.Lock()
	mgr.sessions["agy-1"] = s
	mgr.mu.Unlock()
	ctx := context.Background()
	if !historyHas(mgr, "agy-2") {
		t.Fatal("the agy conversation isn't in the history to begin with")
	}

	for _, id := range []string{"agy-1", "agy-2"} {
		if err := mgr.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
		mustExist(t, filepath.Join(agy, "conversations", id+".db"))
		if historyHas(mgr, id) || listHas(mgr, id) {
			t.Fatalf("%s is still listed after deleting it", id)
		}
	}
	if items := mgr.ListTrash(); len(items) != 2 {
		t.Fatalf("trash = %+v", items)
	}

	// Restored: listed again, with its note.
	sum, err := mgr.RestoreTrash(ctx, "agy-1")
	if err != nil {
		t.Fatal(err)
	}
	if sum == nil || sum.Note != "keep this" || !listHas(mgr, "agy-1") {
		t.Fatalf("restored = %+v", sum)
	}

	// Antigravity isn't there to delete its conversation: it stays in the trash.
	if err := mgr.PurgeTrash(ctx, "agy-2"); err == nil {
		t.Fatal("purged an agy thread Antigravity didn't delete")
	}
	if len(mgr.ListTrash()) != 1 {
		t.Fatalf("trash = %+v", mgr.ListTrash())
	}
	// Deleted in Antigravity meanwhile: nothing left to ask it.
	if err := os.Remove(filepath.Join(agy, "conversations", "agy-2.db")); err != nil {
		t.Fatal(err)
	}
	if err := mgr.PurgeTrash(ctx, "agy-2"); err != nil {
		t.Fatal(err)
	}
	if len(mgr.ListTrash()) != 0 {
		t.Fatalf("trash = %+v", mgr.ListTrash())
	}
	mustNotExist(t, mgr.trashPath("agy-2"))
}

// What has been in the trash for 30 days is deleted for good, and so are
// folders left by deletes that didn't finish, once they are as old.
func TestTrashExpires(t *testing.T) {
	root := t.TempDir()
	mgr := trashTestManager(t, root, nil)
	ctx := context.Background()
	for _, id := range []string{"old-thread", "new-thread"} {
		s := newSession(mgr, SessionMeta{ID: id, Agent: "acp-test", Title: id})
		mgr.mu.Lock()
		mgr.sessions[id] = s
		mgr.mu.Unlock()
		if err := mgr.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	mgr.trashMu.Lock()
	mgr.trash["old-thread"].DeletedAt = time.Now().Add(-31 * 24 * time.Hour).UnixMilli()
	mgr.trashMu.Unlock()
	stale := filepath.Join(mgr.trashRoot(), "gone.unfinished-1")
	fresh := filepath.Join(mgr.trashRoot(), "gone.unfinished-2")
	writeTestFile(t, filepath.Join(stale, "files", "x"), "x")
	writeTestFile(t, filepath.Join(fresh, "files", "x"), "x")
	long := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(stale, long, long); err != nil {
		t.Fatal(err)
	}

	mgr.expireTrash(ctx)
	items := mgr.ListTrash()
	if len(items) != 1 || items[0].ID != "new-thread" {
		t.Fatalf("trash after expiring = %+v", items)
	}
	mustNotExist(t, mgr.trashPath("old-thread"), stale)
	mustExist(t, mgr.trashPath("new-thread"), fresh)

	n, err := mgr.EmptyTrash(ctx)
	if err != nil || n != 1 || len(mgr.ListTrash()) != 0 {
		t.Fatalf("emptying the trash: %d, %v, %+v", n, err, mgr.ListTrash())
	}
}

// Restoring never writes over what is where the thread's files go back.
func TestTrashRestoreDoesNotOverwrite(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	root := t.TempDir()
	id := "1d1e2f30-4152-4637-8899-aabbccddeeff"
	transcript := filepath.Join(root, ".claude", "projects", "-work", id+".jsonl")
	writeTestFile(t, transcript, `{"type":"user","timestamp":"2026-12-01T03:00:00Z","cwd":"/work","sessionId":"`+id+`","message":{"role":"user","content":"hi"}}`+"\n")
	mgr := trashTestManager(t, root, nil)
	ctx := context.Background()
	if err := mgr.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, transcript)
	writeTestFile(t, transcript, "new\n")
	if _, err := mgr.RestoreTrash(ctx, id); err == nil || !strings.Contains(err.Error(), "there again") {
		t.Fatalf("restoring over a file: %v", err)
	}
	if b, _ := os.ReadFile(transcript); string(b) != "new\n" {
		t.Fatalf("the file there was changed: %q", b)
	}
	if len(mgr.ListTrash()) != 1 {
		t.Fatal("the thread left the trash")
	}
	if _, err := mgr.RestoreTrash(ctx, "not-deleted"); err == nil {
		t.Fatal("restored a thread that isn't in the trash")
	}
}

// Moving across file systems copies: contents, modes, times and links.
func TestTrashCopyKeepsFiles(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	writeTestFile(t, filepath.Join(src, "a.jsonl"), "aaa")
	writeTestFile(t, filepath.Join(src, "sub", "b.txt"), "bbb")
	if err := os.Chmod(filepath.Join(src, "sub", "b.txt"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.jsonl", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2026, 11, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(src, "a.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "dst")
	if err := copyAll(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "sub", "b.txt")); string(b) != "bbb" {
		t.Fatalf("b.txt = %q", b)
	}
	if info, _ := os.Stat(filepath.Join(dst, "sub", "b.txt")); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v", info.Mode())
	}
	if info, _ := os.Stat(filepath.Join(dst, "a.jsonl")); !info.ModTime().Equal(old) {
		t.Fatalf("time = %v", info.ModTime())
	}
	if target, err := os.Readlink(filepath.Join(dst, "link")); err != nil || target != "a.jsonl" {
		t.Fatalf("link = %q, %v", target, err)
	}
}
