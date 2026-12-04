package core

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Share links: one session, shown in a browser to someone who is not paired.
//
// A paired app can do everything on this computer. The holder of a link can do
// very little: read one session as it goes and, when the link says so, send it
// messages. What they are sent of the session passes through a GuestView; what
// they send comes in through the few methods of the server's share endpoint,
// never through the apps' methods.

// What the holder of a link may send (ShareLink.Prompt).
const (
	SharePromptNone   = ""       // nothing: they read
	SharePromptAsk    = "ask"    // messages, each of which waits for the owner to send it on
	SharePromptDirect = "direct" // messages, which go to the agent as the owner's do
)

// What the holder of a link sees (ShareLink.Show).
const (
	ShareShowMessages = "messages" // what the user and the assistant said
	ShareShowAll      = "all"      // the thread as the owner sees it
)

const (
	maxShareLinks      = 200
	maxLinksPerSession = 20
	maxShareLabel      = 60
	maxShareTTL        = 366 * 24 * time.Hour
	// MaxGuestMessage bounds what the holder of a link can send at once.
	MaxGuestMessage = 16000
	// maxProposalsPerLink bounds the messages of one link waiting for the owner.
	maxProposalsPerLink = 5
)

// ShareLink is one link.
type ShareLink struct {
	ID string `json:"id"`
	// Key is what the link carries after its "#": 32 bytes, base64url. Whoever
	// has it can open the link. An app gets it only as part of the link's URL.
	Key       string `json:"key"`
	SessionID string `json:"sessionId"`
	// Label says who the link is for. It stands on what they send.
	Label string `json:"label,omitempty"`
	// Prompt says what its holder may send (SharePromptNone, Ask or Direct).
	Prompt string `json:"prompt,omitempty"`
	// Show says what its holder sees (ShareShowMessages or ShareShowAll).
	Show       string `json:"show"`
	CreatedAt  int64  `json:"createdAt"`
	ExpiresAt  int64  `json:"expiresAt,omitempty"` // 0: until it is revoked
	LastOpened int64  `json:"lastOpened,omitempty"`
	Opens      int    `json:"opens,omitempty"`
	CreatedBy  string `json:"createdBy,omitempty"` // the device it was made on
}

// Good reports whether the link can still be opened.
func (l ShareLink) Good() bool {
	return l.ExpiresAt == 0 || now() < l.ExpiresAt
}

// KeyBytes is the link's key.
func (l ShareLink) KeyBytes() []byte {
	b, err := base64.RawURLEncoding.DecodeString(l.Key)
	if err != nil || len(b) != 32 {
		return nil
	}
	return b
}

// Shares is the persistent list of share links.
type Shares struct {
	mu    sync.Mutex
	path  string
	links map[string]*ShareLink
}

// OpenShares loads (or starts) the list at path. An unreadable file is left
// alone and the list starts empty: no link works rather than links nobody
// can revoke.
func OpenShares(path string) *Shares {
	r := &Shares{path: path, links: map[string]*ShareLink{}}
	if path == "" {
		return r
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return r
	}
	var list []*ShareLink
	if err := json.Unmarshal(b, &list); err != nil {
		log.Printf("share links: %s is unreadable (%v); starting without links", path, err)
		return r
	}
	for _, l := range list {
		if l != nil && l.ID != "" && l.KeyBytes() != nil {
			r.links[l.ID] = l
		}
	}
	return r
}

func (r *Shares) saveLocked() {
	if r.path == "" {
		return
	}
	list := make([]*ShareLink, 0, len(r.links))
	for _, l := range r.links {
		list = append(list, l)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	b, err := json.MarshalIndent(list, "", " ")
	if err == nil {
		err = writeFileAtomic(r.path, b)
	}
	if err != nil {
		log.Printf("share links: saving %s: %v", r.path, err)
	}
}

// gcLocked forgets the links that have ended. It reports whether any did.
func (r *Shares) gcLocked() bool {
	gone := false
	for id, l := range r.links {
		if !l.Good() {
			delete(r.links, id)
			gone = true
		}
	}
	return gone
}

// Create makes a link from what is asked for: the session, who it is for, what
// they may send and see, and how long it is good for (0: until it is revoked).
func (r *Shares) Create(sessionID, label, prompt, show string, ttl time.Duration, by string) (ShareLink, error) {
	if sessionID == "" {
		return ShareLink{}, errors.New("no session to share")
	}
	switch prompt {
	case SharePromptNone, SharePromptAsk, SharePromptDirect:
	default:
		return ShareLink{}, fmt.Errorf("unknown kind of link %q", prompt)
	}
	switch show {
	case "":
		show = ShareShowMessages
	case ShareShowMessages, ShareShowAll:
	default:
		return ShareLink{}, fmt.Errorf("unknown view %q", show)
	}
	if ttl < 0 || ttl > maxShareTTL {
		return ShareLink{}, errors.New("a link can be good for a year at most, or until it is revoked")
	}
	label = strings.Join(strings.Fields(label), " ")
	if len([]rune(label)) > maxShareLabel {
		label = string([]rune(label)[:maxShareLabel])
	}
	raw := make([]byte, 9+32)
	if _, err := rand.Read(raw); err != nil {
		return ShareLink{}, err
	}
	l := &ShareLink{
		ID:        base64.RawURLEncoding.EncodeToString(raw[:9]),
		Key:       base64.RawURLEncoding.EncodeToString(raw[9:]),
		SessionID: sessionID, Label: label, Prompt: prompt, Show: show, CreatedAt: now(), CreatedBy: by,
	}
	if ttl > 0 {
		l.ExpiresAt = l.CreatedAt + ttl.Milliseconds()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gcLocked()
	if len(r.links) >= maxShareLinks {
		return ShareLink{}, errors.New("too many share links; revoke some first")
	}
	n := 0
	for _, o := range r.links {
		if o.SessionID == sessionID {
			n++
		}
	}
	if n >= maxLinksPerSession {
		return ShareLink{}, errors.New("this session has too many share links; revoke some first")
	}
	r.links[l.ID] = l
	r.saveLocked()
	return *l, nil
}

// Get returns a link that can still be opened.
func (r *Shares) Get(id string) (ShareLink, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.links[id]
	if !ok || !l.Good() {
		return ShareLink{}, false
	}
	return *l, true
}

// List returns the links that can still be opened, oldest first: those of one
// session, or all of them when sessionID is empty.
func (r *Shares) List(sessionID string) []ShareLink {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gcLocked() {
		r.saveLocked()
	}
	out := []ShareLink{}
	for _, l := range r.links {
		if sessionID == "" || l.SessionID == sessionID {
			out = append(out, *l)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Count is the number of links to a session that can still be opened.
func (r *Shares) Count(sessionID string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, l := range r.links {
		if l.SessionID == sessionID && l.Good() {
			n++
		}
	}
	return n
}

// Revoke ends a link.
func (r *Shares) Revoke(id string) (ShareLink, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.links[id]
	if !ok {
		return ShareLink{}, false
	}
	delete(r.links, id)
	r.saveLocked()
	return *l, true
}

// RevokeSession ends every link to a session.
func (r *Shares) RevokeSession(sessionID string) []ShareLink {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ShareLink
	for id, l := range r.links {
		if l.SessionID == sessionID {
			out = append(out, *l)
			delete(r.links, id)
		}
	}
	if len(out) > 0 {
		r.saveLocked()
	}
	return out
}

// Opened notes that a link was opened.
func (r *Shares) Opened(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok := r.links[id]; ok {
		l.LastOpened = now()
		l.Opens++
		r.saveLocked()
	}
}

// ---- what the holder of a link sees ----

// GuestSession is what the holder of a link is told about the session itself.
type GuestSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	State     string `json:"state"`
	Attention string `json:"attention,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
	TurnStart int64  `json:"turnStart,omitempty"`
	Queued    int    `json:"queued,omitempty"`
}

func guestSession(s Summary) GuestSession {
	return GuestSession{ID: s.ID, Title: s.Title, Agent: s.Agent, State: s.State, Attention: s.Attention,
		UpdatedAt: s.UpdatedAt, TurnStart: s.TurnStart, Queued: s.Queued}
}

// GuestSessionOf is what the holder of a link is told about a session.
func GuestSessionOf(s Summary) GuestSession { return guestSession(s) }

// GuestStep is the kind of the item that stands in for one the holder of a
// link is not shown: something happened there (a thought, a tool call), and
// that is all they learn.
const GuestStep = "step"

// GuestView is the sieve between a session and the holder of a link to it.
// Everything the daemon would send an app goes through Filter first, and what
// Filter does not know it drops: a new kind of event reaches no guest until
// someone decides here what a guest gets of it.
type GuestView struct {
	SessionID string
	LinkID    string
	// All shows the thread as the owner sees it. Otherwise only what was said
	// is passed on, and the rest as steps.
	All bool

	mu sync.Mutex
	// shown holds the items that were passed on as they are: text added to
	// them later is passed on too.
	shown map[string]bool
}

// Filter returns what the guest gets of an event, or false for nothing.
func (v *GuestView) Filter(event string, data any) (any, bool) {
	switch event {
	case "session.snapshot", "session.delta", "session.ops":
		m, ok := data.(map[string]any)
		if !ok || m["id"] != v.SessionID {
			return nil, false
		}
		out := map[string]any{"id": v.SessionID}
		if seq, ok := m["seq"]; ok {
			out["seq"] = seq
		}
		if d, ok := m["session"].(Detail); ok {
			out["session"] = guestSession(d.Summary)
		}
		if items, ok := m["items"].([]*Item); ok {
			out["items"] = v.Items(items)
		}
		if ops, ok := m["ops"].([]Op); ok {
			out["ops"] = v.ops(ops)
		}
		return out, true
	case "session.changed":
		sum, ok := data.(Summary)
		if !ok || sum.ID != v.SessionID {
			return nil, false
		}
		return guestSession(sum), true
	case "session.removed":
		m, ok := data.(map[string]any)
		if !ok || m["id"] != v.SessionID {
			return nil, false
		}
		return map[string]any{"id": v.SessionID}, true
	}
	// What the share endpoint itself tells its guest.
	if strings.HasPrefix(event, "share.") {
		return data, true
	}
	return nil, false
}

// Items returns what the guest gets of a list of items.
func (v *GuestView) Items(items []*Item) []*Item {
	out := make([]*Item, 0, len(items))
	for _, it := range items {
		if g := v.Item(it); g != nil {
			out = append(out, g)
		}
	}
	return out
}

func (v *GuestView) ops(ops []Op) []Op {
	out := make([]Op, 0, len(ops))
	for _, op := range ops {
		switch op.Op {
		case "add", "set":
			if op.Item == nil {
				continue
			}
			op.Item = v.Item(op.Item)
		case "append":
			// More text for an item: only for one that was passed on as it is.
			v.mu.Lock()
			ok := v.shown[op.ID]
			v.mu.Unlock()
			if !ok {
				continue
			}
		case "reset":
			op.Items = v.Items(op.Items)
		case "remove":
		default:
			continue
		}
		out = append(out, op)
	}
	return out
}

// Item returns what the guest gets of one item: the item, a cut-down copy of
// it, or a step that stands in for it.
func (v *GuestView) Item(it *Item) *Item {
	if it == nil {
		return nil
	}
	g, whole := v.guestItem(it)
	v.mu.Lock()
	if v.shown == nil {
		v.shown = map[string]bool{}
	}
	if whole {
		v.shown[it.ID] = true
	} else {
		delete(v.shown, it.ID)
	}
	v.mu.Unlock()
	return g
}

// guestItem does the choosing for Item. whole says the item's text is passed
// on as it is, so that what is added to it later may be too.
func (v *GuestView) guestItem(it *Item) (g *Item, whole bool) {
	if v.All {
		c := cloneItem(it)
		c.Ref = ""
		if c.Link != v.LinkID {
			c.Link = ""
		}
		return c, true
	}
	step := &Item{ID: it.ID, Kind: GuestStep, Seq: it.Seq, Ts: it.Ts}
	switch it.Kind {
	case "user":
		c := &Item{ID: it.ID, Kind: it.Kind, Seq: it.Seq, Ts: it.Ts, Text: it.Text, State: it.State, Trunc: it.Trunc, From: it.From}
		if it.Link == v.LinkID {
			c.Link = it.Link
		}
		// The pictures of a message are part of what was said; attached files are named.
		for _, b := range it.Blocks {
			switch b.Type {
			case "image":
				c.Blocks = append(c.Blocks, b)
			default:
				c.Blocks = append(c.Blocks, Block{Type: b.Type, Name: b.Name, Mime: b.Mime})
			}
		}
		return c, true
	case "agent":
		return &Item{ID: it.ID, Kind: it.Kind, Seq: it.Seq, Ts: it.Ts, Text: it.Text, Trunc: it.Trunc}, true
	case "perm":
		// A question put to the user and a plan put to them were said to them. A
		// request to run something was not: it shows what the tool was given.
		if it.Perm == nil || (it.Perm.Kind != "question" && it.Perm.Kind != "plan") {
			return step, false
		}
		p := it.Perm
		g := &Perm{ReqID: p.ReqID, Title: p.Title, Kind: p.Kind, Input: p.Input, Answer: p.Answer, Chosen: p.Chosen}
		if p.Kind == "question" {
			// The ways to answer it ("submit", "skip"): needed by a guest who may answer.
			g.Options = append(g.Options, p.Options...)
		}
		return &Item{ID: it.ID, Kind: it.Kind, Seq: it.Seq, Ts: it.Ts, State: it.State, Perm: g}, false
	case "turn":
		if it.Turn == nil {
			return step, false
		}
		// That a turn ended, how, and how long it took. Not what it cost or what it changed.
		return &Item{ID: it.ID, Kind: it.Kind, Seq: it.Seq, Ts: it.Ts,
			Turn: &Turn{TurnIndex: it.Turn.TurnIndex, StopReason: it.Turn.StopReason, DurationMs: it.Turn.DurationMs, Error: it.Turn.Error}}, false
	}
	return step, false
}

// ---- messages waiting for the owner ----

// Proposal is a message that the holder of a link wants to send, waiting for
// the owner of the session to send it on or to discard it.
type Proposal struct {
	ID   string `json:"id"`
	Link string `json:"link"`
	From string `json:"from,omitempty"`
	Text string `json:"text"`
	Ts   int64  `json:"ts"`
}

// guestPreface is put in front of what the holder of a link sends, in what the
// agent gets: the agent is to know that these are not the owner's words. It
// also keeps the message from being taken for a command of the agent's CLI
// ("/clear"), which is told by its first character.
func guestPreface(from string) string {
	who := strings.TrimSpace(from)
	if who == "" {
		who = "a guest"
	}
	return "[This message is from " + who + ", who was given a link to this conversation by its owner. It is not from the owner.]\n\n"
}

// Propose adds a message of a link's holder to the ones waiting for the owner.
func (s *Session) Propose(link ShareLink, text string) (Proposal, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Proposal{}, errors.New("nothing to send")
	}
	if len(text) > MaxGuestMessage {
		return Proposal{}, errors.New("the message is too long")
	}
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return Proposal{}, err
	}
	p := Proposal{ID: "pr" + base64.RawURLEncoding.EncodeToString(raw), Link: link.ID, From: link.Label, Text: text, Ts: now()}
	s.mu.Lock()
	n := 0
	for _, o := range s.meta.Proposals {
		if o.Link == link.ID {
			n++
		}
	}
	if n >= maxProposalsPerLink {
		s.mu.Unlock()
		return Proposal{}, errors.New("your earlier messages have not been looked at yet; wait for them first")
	}
	s.meta.Proposals = append(s.meta.Proposals, p)
	id, title := s.meta.ID, s.meta.Title
	s.scheduleSaveLocked()
	s.mu.Unlock()
	s.proposalsChanged()
	who := firstNonEmpty(strings.TrimSpace(link.Label), "A guest")
	s.m.notify(Notification{SessionID: id, Kind: "proposal", Title: who + " wants to send a message · " + firstNonEmpty(title, "session"), Body: clip(text, 300)})
	return p, nil
}

// Proposals returns the messages waiting for the owner, oldest first.
func (s *Session) Proposals() []Proposal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Proposal{}, s.meta.Proposals...)
}

// TakeProposal removes a waiting message and returns it.
func (s *Session) TakeProposal(id string) (Proposal, bool) {
	s.mu.Lock()
	for i, p := range s.meta.Proposals {
		if p.ID == id {
			s.meta.Proposals = append(s.meta.Proposals[:i:i], s.meta.Proposals[i+1:]...)
			s.scheduleSaveLocked()
			s.mu.Unlock()
			s.proposalsChanged()
			return p, true
		}
	}
	s.mu.Unlock()
	return Proposal{}, false
}

// RestoreProposal puts back a message that was taken to be sent and could not be.
func (s *Session) RestoreProposal(p Proposal) {
	s.mu.Lock()
	s.meta.Proposals = append(s.meta.Proposals, p)
	sort.SliceStable(s.meta.Proposals, func(i, j int) bool { return s.meta.Proposals[i].Ts < s.meta.Proposals[j].Ts })
	s.scheduleSaveLocked()
	s.mu.Unlock()
	s.proposalsChanged()
}

// PendingQuestion reports whether a request that waits in the session is a
// question put to the user, as opposed to a request to run something or to
// approve a plan.
func (s *Session) PendingQuestion(reqID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.perms[reqID]
	return p != nil && p.kind == "question"
}

// dropProposalsOf removes the waiting messages of a link that has ended.
func (s *Session) dropProposalsOf(linkID string) {
	s.mu.Lock()
	keep := s.meta.Proposals[:0:0]
	for _, p := range s.meta.Proposals {
		if p.Link != linkID {
			keep = append(keep, p)
		}
	}
	changed := len(keep) != len(s.meta.Proposals)
	if changed {
		s.meta.Proposals = keep
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	if changed {
		s.proposalsChanged()
	}
}

// proposalsChanged tells the owner's apps which messages are waiting now.
func (s *Session) proposalsChanged() {
	s.mu.Lock()
	id := s.meta.ID
	list := append([]Proposal{}, s.meta.Proposals...)
	removed := s.removed
	s.mu.Unlock()
	if removed || s.m == nil || s.m.hub == nil {
		return
	}
	s.m.hub.ToSubscribers(id, "session.proposals", map[string]any{"id": id, "proposals": list})
	s.m.emitSummary(s)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---- the manager's part ----

// announceRemoved tells everyone that a session is gone, and ends the links
// that led to it.
func (m *Manager) announceRemoved(id string) {
	m.hub.Broadcast("session.removed", map[string]any{"id": id})
	if m.Shares == nil {
		return
	}
	for _, l := range m.Shares.RevokeSession(id) {
		m.EndShare(l)
	}
}

// ShareChanged tells the owner's apps that the links to a session, or the
// number of people looking at it through them, changed.
func (m *Manager) ShareChanged(sessionID string) {
	if s := m.Get(sessionID); s != nil {
		m.emitSummary(s)
	}
	m.hub.Broadcast("shares.changed", map[string]any{"sessionId": sessionID})
}

// EndShare ends a link: whoever has it open is told and disconnected, and what
// they wanted to send and was still waiting is dropped.
func (m *Manager) EndShare(l ShareLink) {
	for _, g := range m.hub.Guests("") {
		if v := g.Guest(); v != nil && v.LinkID == l.ID {
			g.Event("share.ended", map[string]any{"reason": "revoked"})
			g.Close() // what is queued for them (the line above) still goes out
		}
	}
	if s := m.Get(l.SessionID); s != nil {
		s.dropProposalsOf(l.ID)
	}
	m.ShareChanged(l.SessionID)
}
