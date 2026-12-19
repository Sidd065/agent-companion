package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"agentc/internal/checkpoints"
)

// Deleting a thread puts it in the trash ("Recently deleted" in the apps) for
// TrashRetention. What agentc keeps of it (its transcript as the apps show it,
// its note and draft, its attachments) and the agent's own files (a Claude
// transcript, Codex rollouts) are moved to <StateDir>/trash/<id>, and
// RestoreTrash puts them back where they were. Antigravity keeps a
// conversation in a store of its own that agentc can't take apart and put
// back, so an agy thread is only hidden while it is in the trash; Antigravity
// deletes it when it is purged.

// TrashRetention is how long a deleted thread can be restored.
var TrashRetention = 30 * 24 * time.Hour

// TrashItem is a deleted thread that can still be restored.
type TrashItem struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Title string `json:"title"`
	Cwd   string `json:"cwd,omitempty"`
	// Note is the thread's note when it was deleted.
	Note      string `json:"note,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	DeletedAt int64  `json:"deletedAt"`
	// ExpiresAt is when it is deleted for good.
	ExpiresAt int64 `json:"expiresAt"`
	// Size is the room it takes in the trash, in bytes. An agy thread's
	// conversation stays in Antigravity's store and is not counted.
	Size int64 `json:"size"`
}

// trashRecord is trash/<id>/trash.json: the item, and what goes back where.
type trashRecord struct {
	TrashItem
	CodexThreadID string `json:"codexThreadId,omitempty"`
	// Files are the agent's files and folders, and the thread's attachments.
	Files        []trashFile                     `json:"files,omitempty"`
	ClaudePinned bool                            `json:"claudePinned,omitempty"`
	CodexAnn     map[string]codexLocalAnnotation `json:"codexAnn,omitempty"`
	// Agy: Antigravity has the conversation until it is purged.
	Agy bool `json:"agy,omitempty"`
}

type trashFile struct {
	From string `json:"from"` // where it was, and goes back to
	Name string `json:"name"` // where it is in the thread's trash folder
}

const trashRecordName = "trash.json"

func (m *Manager) trashRoot() string { return filepath.Join(m.cfg.StateDir, "trash") }

// trashPath is the folder of thread id in the trash, "" for an id that can't
// name one.
func (m *Manager) trashPath(id string) string {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") || strings.HasPrefix(id, ".") {
		return ""
	}
	return filepath.Join(m.trashRoot(), id)
}

func readTrashRecord(dir string) (*trashRecord, error) {
	b, err := os.ReadFile(filepath.Join(dir, trashRecordName))
	if err != nil {
		return nil, err
	}
	var r trashRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func writeTrashRecord(dir string, r *trashRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, trashRecordName), b)
}

// loadTrash reads what is in the trash, at start.
func (m *Manager) loadTrash() {
	recs := map[string]*trashRecord{}
	ents, _ := os.ReadDir(m.trashRoot())
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		r, err := readTrashRecord(filepath.Join(m.trashRoot(), e.Name()))
		if err != nil || r.ID != e.Name() {
			// A folder set aside by a delete that didn't finish: not a thread
			// that can be restored. expireTrash clears it out in time.
			continue
		}
		recs[r.ID] = r
	}
	m.trashMu.Lock()
	m.trash = recs
	m.trashMu.Unlock()
	if len(recs) > 0 {
		log.Printf("%d deleted threads can be restored", len(recs))
	}
}

// trashed is the record of thread id if it is in the trash. A Codex thread
// is found by its id in Codex too.
func (m *Manager) trashed(id string) *trashRecord {
	if id == "" {
		return nil
	}
	m.trashMu.Lock()
	defer m.trashMu.Unlock()
	if r := m.trash[id]; r != nil {
		return r
	}
	for _, r := range m.trash {
		if r.CodexThreadID == id {
			return r
		}
	}
	return nil
}

// trashedIDs are the ids of the threads in the trash, the ones in Codex too.
func (m *Manager) trashedIDs() map[string]bool {
	m.trashMu.Lock()
	defer m.trashMu.Unlock()
	if len(m.trash) == 0 {
		return nil
	}
	out := make(map[string]bool, len(m.trash))
	for id, r := range m.trash {
		out[id] = true
		if r.CodexThreadID != "" {
			out[r.CodexThreadID] = true
		}
	}
	return out
}

func (m *Manager) trashRecords() []*trashRecord {
	m.trashMu.Lock()
	defer m.trashMu.Unlock()
	out := make([]*trashRecord, 0, len(m.trash))
	for _, r := range m.trash {
		out = append(out, r)
	}
	return out
}

// ListTrash is what can be restored, the most recently deleted first.
func (m *Manager) ListTrash() []TrashItem {
	recs := m.trashRecords()
	out := make([]TrashItem, 0, len(recs))
	for _, r := range recs {
		it := r.TrashItem
		it.ExpiresAt = it.DeletedAt + TrashRetention.Milliseconds()
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeletedAt > out[j].DeletedAt })
	return out
}

// trashPlan is what deleting a thread keeps of it.
type trashPlan struct {
	id            string
	agent         string   // if the thread doesn't say
	s             *Session // the thread, if it is loaded; stopped already
	codexThreadID string   // its id in Codex, if not id
	files         []string // the agent's files and folders
	claudePinned  bool
	codexAnn      map[string]codexLocalAnnotation
	agy           bool
}

// moveToTrash puts a thread that is being deleted in the trash. When it can't,
// it leaves everything where it was, and says why.
func (m *Manager) moveToTrash(ctx context.Context, p trashPlan) error {
	dir := m.trashPath(p.id)
	if dir == "" {
		return fmt.Errorf("can't keep a thread with the id %q", p.id)
	}
	if _, err := os.Lstat(dir); err == nil {
		// Left by a delete that didn't finish (agentc stopped in the middle
		// of it): set aside, not written over.
		if err := os.Rename(dir, dir+".unfinished-"+strconv.FormatInt(time.Now().UnixNano(), 36)); err != nil {
			return err
		}
	}
	r := &trashRecord{TrashItem: m.trashItemFor(ctx, p), CodexThreadID: p.codexThreadID,
		ClaudePinned: p.claudePinned, CodexAnn: p.codexAnn, Agy: p.agy}
	seen := map[string]bool{}
	for _, f := range append(append([]string(nil), p.files...), m.attachmentDir(p.id)) {
		if f == "" || seen[filepath.Clean(f)] {
			continue
		}
		seen[filepath.Clean(f)] = true
		if _, err := os.Lstat(f); err != nil {
			continue
		}
		name := filepath.Join("files", strconv.Itoa(len(r.Files))+"-"+filepath.Base(f))
		r.Files = append(r.Files, trashFile{From: f, Name: name})
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}
	// The record first: if agentc stops in the middle of this, it still says
	// where what was moved belongs.
	if err := writeTrashRecord(dir, r); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	var moved []trashFile
	undo := func(err error) error {
		for i := len(moved) - 1; i >= 0; i-- {
			if uerr := moveAll(filepath.Join(dir, moved[i].Name), moved[i].From); uerr != nil {
				log.Printf("trash %s: putting %s back: %v", p.id, moved[i].From, uerr)
				m.keepTrashRecord(r) // what is still in the trash can be restored from there
				return fmt.Errorf("%w; and %s couldn't be put back (%v): it is in Recently deleted", err, moved[i].From, uerr)
			}
		}
		_ = os.RemoveAll(dir)
		return err
	}
	for _, f := range r.Files {
		if err := moveAll(f.From, filepath.Join(dir, f.Name)); err != nil {
			return undo(fmt.Errorf("moving %s to the trash: %w", f.From, err))
		}
		moved = append(moved, f)
	}
	if p.s != nil {
		if err := m.trashSaved(p.s, filepath.Join(dir, "session.json")); err != nil {
			return undo(fmt.Errorf("keeping the thread: %w", err))
		}
	} else if b, err := os.ReadFile(m.sessionFile(p.id)); err == nil {
		// Its file, which agentc couldn't read at start.
		if err := writeFileAtomic(filepath.Join(dir, "session.json"), b); err != nil {
			return undo(fmt.Errorf("keeping the thread: %w", err))
		}
		_ = os.Remove(m.sessionFile(p.id))
	}
	r.Size = dirSize(dir)
	if err := writeTrashRecord(dir, r); err != nil {
		log.Printf("trash %s: %v", p.id, err)
	}
	m.keepTrashRecord(r)
	log.Printf("deleted %s (%s): in the trash until %s", p.id, r.Title, time.UnixMilli(r.ExpiresAt).Format(time.DateOnly))
	m.hub.Broadcast("trash.changed", map[string]any{"id": p.id})
	return nil
}

func (m *Manager) keepTrashRecord(r *trashRecord) {
	m.trashMu.Lock()
	defer m.trashMu.Unlock()
	if m.trash == nil {
		m.trash = map[string]*trashRecord{}
	}
	m.trash[r.ID] = r
}

// trashItemFor is what the trash shows of a thread that is being deleted.
func (m *Manager) trashItemFor(ctx context.Context, p trashPlan) TrashItem {
	it := TrashItem{ID: p.id, DeletedAt: time.Now().UnixMilli()}
	if s := p.s; s != nil {
		s.mu.Lock()
		it.Agent, it.Title, it.Cwd, it.Note, it.UpdatedAt = s.meta.Agent, s.meta.Title, s.meta.Cwd, s.meta.Note, s.meta.UpdatedAt
		s.mu.Unlock()
	} else {
		for _, h := range m.History(ctx, false) {
			if h.ID == p.id || (p.codexThreadID != "" && h.ID == p.codexThreadID) {
				it.Agent, it.Title, it.Cwd, it.UpdatedAt = h.Agent, h.Title, h.Cwd, h.UpdatedAt
				break
			}
		}
	}
	it.Agent = firstNonEmpty(it.Agent, p.agent, "agy")
	it.Title = firstNonEmpty(it.Title, "Untitled conversation")
	it.ExpiresAt = it.DeletedAt + TrashRetention.Milliseconds()
	return it
}

// trashSaved writes what agentc keeps of s to path, and takes s out: it is no
// longer saved, listed or run.
func (m *Manager) trashSaved(s *Session, path string) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	meta := s.meta
	id := meta.ID
	// It was stopped, and comes back quiet: nothing to report, nothing that
	// starts by itself.
	meta.Held, meta.Interrupted = nil, nil
	meta.AutoResumeAt, meta.AutoResumePending, meta.AutoResumeReason = 0, "", ""
	b, err := json.Marshal(savedSession{Meta: meta, Seq: s.tr.Seq, Items: s.tr.Items})
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, b); err != nil {
		return err
	}
	s.mu.Lock()
	s.removed = true
	s.mu.Unlock()
	_ = os.Remove(m.sessionFile(id))
	m.mu.Lock()
	if m.sessions[id] == s {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	return nil
}

// RestoreTrash puts a deleted thread back where it was. It returns the
// thread's row when agentc had kept the thread itself (one it only listed
// from the agent's history comes back there).
func (m *Manager) RestoreTrash(ctx context.Context, id string) (*Summary, error) {
	m.trashOp.Lock()
	defer m.trashOp.Unlock()
	r := m.trashed(id)
	if r == nil {
		return nil, errors.New("this thread is not in Recently deleted")
	}
	id = r.ID
	dir := m.trashPath(id)
	if m.Get(id) != nil {
		return nil, errors.New("a thread with this id is in the list already")
	}
	// Nothing goes back over what is there now.
	for _, f := range r.Files {
		if _, err := os.Lstat(filepath.Join(dir, f.Name)); err != nil {
			continue // put back already, or never moved
		}
		if _, err := os.Lstat(f.From); err == nil {
			return nil, fmt.Errorf("can't restore it: %s is there again", f.From)
		}
	}
	for _, f := range r.Files {
		src := filepath.Join(dir, f.Name)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := moveAll(src, f.From); err != nil {
			return nil, fmt.Errorf("putting %s back: %w", f.From, err)
		}
	}
	if r.ClaudePinned {
		_ = m.setClaudePinned(id, true)
	}
	if len(r.CodexAnn) > 0 {
		anns := m.loadCodexAnnotations()
		for k, a := range r.CodexAnn {
			if _, ok := anns[k]; !ok {
				anns[k] = a
			}
		}
		_ = m.saveCodexAnnotations(anns)
	}
	var s *Session
	if b, err := os.ReadFile(filepath.Join(dir, "session.json")); err == nil {
		var ss savedSession
		if err := json.Unmarshal(b, &ss); err != nil || ss.Meta.ID != id {
			return nil, fmt.Errorf("the thread's file in the trash can't be read (%v); its agent's files are back", err)
		}
		if err := writeFileAtomic(m.sessionFile(id), b); err != nil {
			return nil, err
		}
		s, _ = m.sessionFromSaved(&ss)
		m.mu.Lock()
		if cur := m.sessions[id]; cur != nil {
			s = cur // opened from the agent's history while this ran
		} else {
			m.sessions[id] = s
		}
		m.mu.Unlock()
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("trash %s: %v", id, err)
	}
	m.trashMu.Lock()
	delete(m.trash, id)
	m.trashMu.Unlock()
	log.Printf("restored %s (%s)", id, r.Title)
	m.invalidateHistory()
	var sum *Summary
	if s != nil {
		v := s.Summary()
		sum = &v
		m.emitSummary(s)
	}
	m.hub.Broadcast("sessions.invalidate", map[string]any{"id": id})
	m.hub.Broadcast("trash.changed", map[string]any{"id": id})
	return sum, nil
}

// PurgeTrash deletes a thread in the trash for good.
func (m *Manager) PurgeTrash(ctx context.Context, id string) error {
	m.trashOp.Lock()
	defer m.trashOp.Unlock()
	r := m.trashed(id)
	if r == nil {
		return nil
	}
	return m.purgeLocked(ctx, r)
}

// EmptyTrash deletes everything in the trash for good. It says how many
// threads that was, and what it couldn't delete.
func (m *Manager) EmptyTrash(ctx context.Context) (int, error) {
	m.trashOp.Lock()
	defer m.trashOp.Unlock()
	n := 0
	var errs []error
	for _, r := range m.trashRecords() {
		if err := m.purgeLocked(ctx, r); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Title, err))
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

func (m *Manager) purgeLocked(ctx context.Context, r *trashRecord) error {
	if r.Agy {
		if f := m.agyConversationFile(r.ID); f != "" {
			if _, err := os.Stat(f); err == nil {
				ls, err := m.UtilityLS(ctx)
				if err != nil {
					return fmt.Errorf("Antigravity: %w", err)
				}
				if err := ls.Call(ctx, "DeleteCascadeTrajectory", map[string]any{"cascadeId": r.ID}, nil); err != nil {
					return fmt.Errorf("Antigravity: %w", err)
				}
			}
		}
	}
	if r.Cwd != "" {
		checkpoints.Cleanup(ctx, r.Cwd, r.ID)
	}
	if err := os.RemoveAll(m.trashPath(r.ID)); err != nil {
		return err
	}
	m.trashMu.Lock()
	delete(m.trash, r.ID)
	m.trashMu.Unlock()
	log.Printf("deleted %s (%s) for good", r.ID, r.Title)
	m.hub.Broadcast("trash.changed", map[string]any{"id": r.ID})
	return nil
}

// expireTrash deletes for good what has been in the trash for TrashRetention.
func (m *Manager) expireTrash(ctx context.Context) {
	m.trashOp.Lock()
	defer m.trashOp.Unlock()
	cutoff := time.Now().Add(-TrashRetention)
	for _, r := range m.trashRecords() {
		if r.DeletedAt <= cutoff.UnixMilli() {
			if err := m.purgeLocked(ctx, r); err != nil {
				log.Printf("trash: deleting %s for good: %v (tried again later)", r.ID, err)
			}
		}
	}
	// Folders of deletes that didn't finish, once they are as old.
	ents, _ := os.ReadDir(m.trashRoot())
	for _, e := range ents {
		m.trashMu.Lock()
		_, kept := m.trash[e.Name()]
		m.trashMu.Unlock()
		if kept {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(m.trashRoot(), e.Name()))
		}
	}
}

// agyConversationFile is where Antigravity keeps conversation id.
func (m *Manager) agyConversationFile(id string) string {
	dir := m.cfg.AgyDataDir
	if dir == "" && m.cfg.HomeDir != "" {
		dir = filepath.Join(m.cfg.HomeDir, ".gemini", "antigravity")
	}
	if dir == "" || id == "" {
		return ""
	}
	return filepath.Join(dir, "conversations", id+".db")
}

// moveAll moves a file or a folder to to, a path that isn't there yet. Across
// file systems it copies, keeping modes and times, and then removes from.
func moveAll(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	err := os.Rename(from, to)
	if err == nil {
		return nil
	}
	if _, serr := os.Lstat(from); serr != nil {
		return err
	}
	if _, serr := os.Lstat(to); serr == nil {
		return err // not a move across file systems
	}
	if cerr := copyAll(from, to); cerr != nil {
		_ = os.RemoveAll(to)
		return cerr
	}
	return os.RemoveAll(from)
}

func copyAll(from, to string) error {
	type dirTimes struct {
		path string
		mod  time.Time
	}
	var dirs []dirTimes
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := os.MkdirAll(dst, info.Mode().Perm()|0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirTimes{dst, info.ModTime()})
			return nil
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, dst)
		case !info.Mode().IsRegular():
			return nil // sockets and the like are not kept
		}
		return copyFile(p, dst, info)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chtimes(dirs[i].path, dirs[i].mod, dirs[i].mod)
	}
	return nil
}

func copyFile(from, to string, info fs.FileInfo) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

// dirSize is the size of the files under dir.
func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}
