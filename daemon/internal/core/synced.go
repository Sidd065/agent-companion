package core

import (
	"errors"
	"strings"
)

// What a user writes for themselves in a thread, kept by the daemon so that
// every one of their devices has it: the message they are writing and have not
// sent (begun on the laptop, finished on the phone), and their notes on the
// thread.
//
// The daemon is the one place all their apps talk to, so it holds the text and
// tells every app when it changes (the session's summary carries it, and
// "session.changed" goes out). Who wrote last wins. An app says who it is with
// each change (`by`, a name it made up for itself), so that it can tell its
// own changes coming back from somebody else's.
//
// None of this is the agent's business: it is never sent a draft or a note.
// Nor is it a guest's: what the holder of a share link is told about a
// session is a list of its own (GuestSession), and these are not on it.

// MaxSyncedText is how long a draft or a note may be (bytes). Longer ones
// stay on the device they were written on.
const MaxSyncedText = 200_000

var errSyncedTooLong = errors.New("that is too long to keep on this computer for your other devices")

// SetDraft keeps the message that is being written in a thread. It returns
// when the daemon has it as changed last (ms).
func (m *Manager) SetDraft(id, draft, by string) (int64, error) {
	if len(draft) > MaxSyncedText {
		return 0, errSyncedTooLong
	}
	s := m.Get(id)
	if s == nil {
		return 0, errors.New("unknown session")
	}
	s.mu.Lock()
	if s.meta.Draft == draft {
		at := s.meta.DraftAt
		s.mu.Unlock()
		return at, nil
	}
	at := now()
	s.meta.Draft, s.meta.DraftAt, s.meta.DraftBy = draft, at, by
	s.mu.Unlock()
	// (Not a change to the thread itself: it does not move in a list by time, and its "updated" stays.)
	s.emit()
	m.saveSession(s)
	return at, nil
}

// SetNote keeps the user's notes on a thread.
func (m *Manager) SetNote(id, note, by string) (int64, error) {
	if len(note) > MaxSyncedText {
		return 0, errSyncedTooLong
	}
	s := m.Get(id)
	if s == nil {
		return 0, errors.New("unknown session")
	}
	s.mu.Lock()
	if s.meta.Note == note {
		at := s.meta.NoteAt
		s.mu.Unlock()
		return at, nil
	}
	at := now()
	s.meta.Note, s.meta.NoteAt, s.meta.NoteBy = note, at, by
	s.mu.Unlock()
	s.emit()
	m.saveSession(s)
	return at, nil
}

// draftSentLocked forgets the draft when it is what was just sent. (The app
// that sent it empties it too; this is for every other way a message gets
// here, and for an app that went away between the two.)
func (s *Session) draftSentLocked(sent string) {
	d := strings.TrimSpace(s.meta.Draft)
	if d == "" || d != strings.TrimSpace(sent) {
		return
	}
	s.meta.Draft, s.meta.DraftAt, s.meta.DraftBy = "", now(), ""
}
