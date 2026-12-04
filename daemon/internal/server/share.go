package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"agentc/internal/core"
	"agentc/internal/secure"
	"agentc/internal/shareweb"
)

// Share links: a session shown in a browser to someone who is not paired.
//
// Three parts live here. The page: /s/<id> and its files, the same for every
// id and holding nothing secret (the link's key is the part after "#", which a
// browser never sends). The guest's connection: the encrypted socket in
// "share" mode, served by serveShare, which knows a handful of methods and
// nothing of the apps' ones. And the owner's side: the apps' methods to make,
// list and end links and to send on what a guest wanted to say.

// CapShareLinks is the capability an app looks for before it offers to share.
const CapShareLinks = "share.links"

// maxGuestsPerLink bounds the connections open through one link.
const maxGuestsPerLink = 24

// capabilities is what this daemon tells an app it can do. Share links are
// left out when the daemon was built without the page they open, the desktop
// when it is switched off.
func (s *Server) capabilities() []string {
	out := make([]string, 0, len(Capabilities))
	for _, c := range Capabilities {
		if c == CapShareLinks && !shareweb.Available() {
			continue
		}
		if c == CapDesktop && s.Desktop == nil {
			continue
		}
		out = append(out, c)
	}
	return out
}

// ---- the page ----

func (s *Server) handleSharePage(w http.ResponseWriter, r *http.Request) {
	page := shareweb.FS()
	if page == nil {
		http.NotFound(w, r)
		return
	}
	doc, err := fs.ReadFile(page, shareweb.Index)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// The daemon's public key: the browser needs it to start the handshake. It
	// is not what lets anyone in; that is the key in the link.
	doc = bytes.ReplaceAll(doc, []byte(shareweb.HostKeyMark), []byte(s.Identity.PublicB64()))
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	// Nothing is loaded from anywhere else, and the page talks to this daemon only.
	ws := "ws://" + r.Host + " wss://" + r.Host
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
		"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' "+ws+"; "+
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, _ = w.Write(doc)
}

func (s *Server) handleShareAsset(w http.ResponseWriter, r *http.Request) {
	page := shareweb.FS()
	name := path.Clean("/" + r.PathValue("file"))[1:]
	if page == nil || name == "" || name == shareweb.Index {
		http.NotFound(w, r)
		return
	}
	file := "a/" + name
	h := w.Header()
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		h.Set("Content-Type", ct)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	// The files are named after their contents: a name never means something else later.
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	b, err := fs.ReadFile(page, file)
	if err != nil {
		// The build keeps the larger files compressed only.
		if b, err = fs.ReadFile(page, file+".gz"); err != nil {
			http.NotFound(w, r)
			return
		}
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			http.Error(w, "this file is served compressed only", http.StatusNotAcceptable)
			return
		}
		h.Set("Content-Encoding", "gzip")
		h.Set("Vary", "Accept-Encoding")
	}
	_, _ = w.Write(b)
}

// ---- the owner's side ----

// ShareInfo is a link as an app is told about it.
type ShareInfo struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	Title      string `json:"title,omitempty"` // the session's name
	Label      string `json:"label,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	Show       string `json:"show"`
	CreatedAt  int64  `json:"createdAt"`
	ExpiresAt  int64  `json:"expiresAt,omitempty"`
	LastOpened int64  `json:"lastOpened,omitempty"`
	Opens      int    `json:"opens,omitempty"`
	CreatedBy  string `json:"createdBy,omitempty"`
	// URL is the link itself. Local is set when the daemon has no public
	// address: the link then opens only on the computer itself, or on its own
	// network if the daemon listens there.
	URL   string `json:"url"`
	Local bool   `json:"local,omitempty"`
	// Viewers is the number of connections open through the link now.
	Viewers int `json:"viewers"`
}

func (s *Server) shareInfo(l core.ShareLink) ShareInfo {
	base, local := s.publicURL(), false
	if base == "" {
		local = true
		if s.Listeners != nil {
			if ls := s.Listeners(); len(ls) > 0 {
				base = ls[0] // an address like 127.0.0.1:9473
			}
		}
		// A daemon that listens on every address has none to name: the computer's own always answers.
		if host, port, err := net.SplitHostPort(base); err == nil {
			if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
				base = net.JoinHostPort("127.0.0.1", port)
			}
		}
		if base != "" && !strings.Contains(base, "://") {
			base = "http://" + base
		}
	}
	info := ShareInfo{ID: l.ID, SessionID: l.SessionID, Label: l.Label, Prompt: l.Prompt, Show: l.Show,
		CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt, LastOpened: l.LastOpened, Opens: l.Opens, CreatedBy: l.CreatedBy,
		URL: strings.TrimRight(base, "/") + "/s/" + l.ID + "#" + l.Key, Local: local,
		Viewers: s.Mgr.Hub().GuestCount(l.SessionID, l.ID)}
	if ss := s.Mgr.Get(l.SessionID); ss != nil {
		info.Title = ss.Summary().Title
	}
	return info
}

// ShareCreate makes a link (for the apps' method and for the CLI).
func (s *Server) ShareCreate(ctx context.Context, sessionID, label, prompt, show string, ttlSec int64, by string) (ShareInfo, error) {
	if !shareweb.Available() {
		return ShareInfo{}, errors.New("this daemon was built without the page that share links open")
	}
	// A link leads to a session the daemon holds. A conversation that is only in
	// an agent's own records so far is taken up first, as opening it in an app does.
	if _, err := s.sessionWith(ctx, sessionID, nil); err != nil {
		return ShareInfo{}, fmt.Errorf("this session cannot be shared: %w", err)
	}
	l, err := s.Mgr.Shares.Create(sessionID, label, prompt, show, time.Duration(ttlSec)*time.Second, by)
	if err != nil {
		return ShareInfo{}, err
	}
	log.Printf("share link %s made for session %s by %q (prompt=%q show=%s)", l.ID, sessionID, by, l.Prompt, l.Show)
	s.Mgr.ShareChanged(sessionID)
	return s.shareInfo(l), nil
}

// ShareList lists the links to a session, or all of them.
func (s *Server) ShareList(sessionID string) []ShareInfo {
	out := []ShareInfo{}
	for _, l := range s.Mgr.Shares.List(sessionID) {
		out = append(out, s.shareInfo(l))
	}
	return out
}

// ShareRevoke ends a link.
func (s *Server) ShareRevoke(id string) error {
	l, ok := s.Mgr.Shares.Revoke(id)
	if !ok {
		return errors.New("no such link")
	}
	log.Printf("share link %s revoked (session %s)", l.ID, l.SessionID)
	s.Mgr.EndShare(l)
	return nil
}

// findSession finds the session someone named on the command line: by its id,
// or by a part of its name that only one session has.
func (s *Server) findSession(ctx context.Context, named string) (string, error) {
	named = strings.TrimSpace(named)
	if named == "" {
		return "", errors.New("which session? give its id or part of its name")
	}
	if s.Mgr.Get(named) != nil {
		return named, nil
	}
	var found []core.Summary
	for _, sum := range s.Mgr.List(ctx, false) {
		if sum.ID == named {
			return named, nil
		}
		if strings.Contains(strings.ToLower(sum.Title), strings.ToLower(named)) {
			found = append(found, sum)
		}
	}
	switch len(found) {
	case 0:
		// Not a name, then: the id of a conversation the list does not show, perhaps.
		if _, err := s.sessionWith(ctx, named, nil); err == nil {
			return named, nil
		}
		return "", fmt.Errorf("no session has %q in its name, or as its id", named)
	case 1:
		return found[0].ID, nil
	}
	names := make([]string, 0, len(found))
	for _, f := range found {
		names = append(names, fmt.Sprintf("%s  %s", f.ID, f.Title))
	}
	return "", fmt.Errorf("%d sessions have %q in their name; give the id of one:\n  %s", len(found), named, strings.Join(names, "\n  "))
}

func (s *Server) registerShareMethods() {
	m := s.methods
	m["share.create"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, err := bind[struct {
			SessionID string `json:"sessionId"`
			Label     string `json:"label"`
			Prompt    string `json:"prompt"`
			Show      string `json:"show"`
			TTLSec    int64  `json:"ttlSec"`
		}](p)
		if err != nil {
			return nil, err
		}
		return s.ShareCreate(ctx, in.SessionID, in.Label, in.Prompt, in.Show, in.TTLSec, c.Device)
	}
	m["share.list"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, _ := bind[struct {
			SessionID string `json:"sessionId"`
		}](p)
		return s.ShareList(in.SessionID), nil
	}
	m["share.revoke"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, _ := bind[idParam](p)
		return map[string]any{"ok": true}, s.ShareRevoke(in.ID)
	}
	// What the holder of a link wanted to say and the owner now sends on, or discards.
	m["share.proposal"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, _ := bind[struct {
			SessionID string `json:"sessionId"`
			ID        string `json:"id"`
			Send      bool   `json:"send"`
		}](p)
		ss, err := s.session(ctx, in.SessionID)
		if err != nil {
			return nil, err
		}
		pr, ok := ss.TakeProposal(in.ID)
		if !ok {
			return nil, errors.New("that message is no longer waiting")
		}
		state := "discarded"
		var res map[string]any
		if in.Send {
			state = "sent"
			if res, err = ss.Prompt(core.PromptInput{Text: pr.Text, From: pr.From, Link: pr.Link, Delivery: "queue"}); err != nil {
				// Not sent after all: it waits again.
				ss.RestoreProposal(pr)
				return nil, err
			}
		}
		for _, g := range s.Mgr.Hub().Guests(in.SessionID) {
			if v := g.Guest(); v != nil && v.LinkID == pr.Link {
				g.Event("share.proposal", map[string]any{"id": pr.ID, "state": state})
			}
		}
		out := map[string]any{"ok": true, "state": state}
		for k, v := range res {
			out[k] = v
		}
		return out, nil
	}
}

// ---- the guest's connection ----

// guest is one connection through a share link.
type guest struct {
	s    *Server
	c    *core.Client
	link core.ShareLink

	mu         sync.Mutex
	lastPrompt time.Time
}

type guestMethod func(g *guest, ctx context.Context, p json.RawMessage) (any, error)

// guestMethods is everything the holder of a link can ask for. None of the
// apps' methods is reachable from here.
var guestMethods = map[string]guestMethod{
	"share.open":       (*guest).open,
	"share.subscribe":  (*guest).subscribe,
	"share.prompt":     (*guest).prompt,
	"share.cancel":     (*guest).cancel,
	"share.answer":     (*guest).answer,
	"share.item":       (*guest).item,
	"share.attachment": (*guest).attachment,
}

func (s *Server) serveShare(conn *secure.Conn, ip string) {
	link, ok := s.Mgr.Shares.Get(conn.Share)
	hub := s.Mgr.Hub()
	if !ok || hub.GuestCount(link.SessionID, link.ID) >= maxGuestsPerLink {
		_ = conn.Close()
		return
	}
	view := &core.GuestView{SessionID: link.SessionID, LinkID: link.ID, All: link.Show == core.ShareShowAll}
	c := core.NewGuestClient(fmt.Sprintf("g%d", s.clientSeq.Add(1)), view)
	c.Device = "share link " + link.ID
	g := &guest{s: s, c: c, link: link}
	hub.AddGuest(c)
	s.Mgr.Shares.Opened(link.ID)
	s.Mgr.ShareChanged(link.SessionID)
	log.Printf("share link %s opened from %s (session %s, client %s)", link.ID, ip, link.SessionID, c.ID)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.OnClose = func() { _ = conn.Close() }
	conn.KeepAlive(25 * time.Second)
	// A link that ends while it is open closes what is open through it.
	var expiry *time.Timer
	if link.ExpiresAt > 0 {
		expiry = time.AfterFunc(time.Until(time.UnixMilli(link.ExpiresAt)), func() { g.end("expired") })
	}
	go func() {
		defer close(done)
		for {
			select {
			case b, ok := <-c.Outbox():
				if !ok {
					_ = conn.Close()
					return
				}
				if err := conn.WriteMessage(secure.TextMessage, b); err != nil {
					_ = conn.Close()
					return
				}
			case <-conn.Done():
				return
			}
		}
	}()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		conn.ExtendRead(75 * time.Second)
		var req rpcReq
		if err := json.Unmarshal(data, &req); err != nil || req.Method == "" {
			continue
		}
		go g.dispatch(ctx, req)
	}
	cancel()
	if expiry != nil {
		expiry.Stop()
	}
	hub.RemoveGuest(c)
	c.Close()
	_ = conn.Close()
	<-done
	s.Mgr.ShareChanged(link.SessionID)
	log.Printf("share link %s closed (client %s)", link.ID, c.ID)
}

func (g *guest) end(reason string) {
	g.c.Event("share.ended", map[string]any{"reason": reason})
	g.c.Close()
}

func (g *guest) dispatch(ctx context.Context, req rpcReq) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in %s (share link %s): %v", req.Method, g.link.ID, r)
			reply(g.c, req.ID, nil, errors.New("internal error"))
		}
	}()
	m, ok := guestMethods[req.Method]
	if !ok {
		reply(g.c, req.ID, nil, fmt.Errorf("unknown method %q", req.Method))
		return
	}
	// The link as it is now: it may have been revoked, or have run out.
	link, ok := g.s.Mgr.Shares.Get(g.link.ID)
	if !ok {
		reply(g.c, req.ID, nil, errors.New("this link has ended"))
		g.end("revoked")
		return
	}
	g.mu.Lock()
	g.link = link
	g.mu.Unlock()
	res, err := m(g, ctx, req.Params)
	reply(g.c, req.ID, res, err)
}

// session is the session the link leads to, as it is in memory: a guest never
// makes the daemon open or start anything just by looking.
func (g *guest) session() (*core.Session, error) {
	ss := g.s.Mgr.Get(g.link.SessionID)
	if ss == nil {
		return nil, errors.New("the session this link leads to is gone")
	}
	return ss, nil
}

func (g *guest) open(ctx context.Context, p json.RawMessage) (any, error) {
	ss, err := g.session()
	if err != nil {
		return nil, err
	}
	mine := []core.Proposal{}
	for _, pr := range ss.Proposals() {
		if pr.Link == g.link.ID {
			mine = append(mine, pr)
		}
	}
	return map[string]any{
		"link":      map[string]any{"label": g.link.Label, "prompt": g.link.Prompt, "show": g.link.Show, "expiresAt": g.link.ExpiresAt},
		"session":   core.GuestSessionOf(ss.Summary()),
		"proposals": mine,
		"version":   Version,
	}, nil
}

func (g *guest) subscribe(ctx context.Context, p json.RawMessage) (any, error) {
	in, _ := bind[struct {
		Since int64 `json:"since"`
	}](p)
	ss, err := g.session()
	if err != nil {
		return nil, err
	}
	ss.Subscribe(g.c, in.Since)
	return map[string]any{"ok": true}, nil
}

func (g *guest) prompt(ctx context.Context, p json.RawMessage) (any, error) {
	in, err := bind[struct {
		Text string `json:"text"`
	}](p)
	if err != nil {
		return nil, err
	}
	if g.link.Prompt == core.SharePromptNone {
		return nil, errors.New("this link is for reading only")
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil, errors.New("nothing to send")
	}
	if len(text) > core.MaxGuestMessage {
		return nil, errors.New("the message is too long")
	}
	g.mu.Lock()
	tooSoon := time.Since(g.lastPrompt) < 1500*time.Millisecond
	if !tooSoon {
		g.lastPrompt = time.Now()
	}
	g.mu.Unlock()
	if tooSoon {
		return nil, errors.New("one message at a time: wait a moment")
	}
	if g.link.Prompt == core.SharePromptAsk {
		ss, err := g.session()
		if err != nil {
			return nil, err
		}
		pr, err := ss.Propose(g.link, text)
		if err != nil {
			return nil, err
		}
		return map[string]any{"state": "waiting", "proposal": pr}, nil
	}
	// Straight to the agent: the session is started if it sleeps, as it is for the owner.
	ss, err := g.s.session(ctx, g.link.SessionID)
	if err != nil {
		return nil, err
	}
	res, err := ss.Prompt(core.PromptInput{Text: text, From: g.link.Label, Link: g.link.ID, Delivery: "queue"})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"state": "sent"}
	for k, v := range res {
		out[k] = v
	}
	return out, nil
}

// direct reports whether the link lets its holder act on the session without
// the owner: stop a turn, answer a question of the agent's.
func (g *guest) direct() error {
	if g.link.Prompt != core.SharePromptDirect {
		return errors.New("this link does not allow that")
	}
	return nil
}

func (g *guest) cancel(ctx context.Context, p json.RawMessage) (any, error) {
	if err := g.direct(); err != nil {
		return nil, err
	}
	ss, err := g.session()
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, ss.CancelBy(g.link.Label)
}

func (g *guest) answer(ctx context.Context, p json.RawMessage) (any, error) {
	in, _ := bind[struct {
		ReqID    string         `json:"reqId"`
		OptionID string         `json:"optionId"`
		Answers  map[string]any `json:"answers"`
		Message  string         `json:"message"`
	}](p)
	if err := g.direct(); err != nil {
		return nil, err
	}
	ss, err := g.session()
	if err != nil {
		return nil, err
	}
	// A question of the agent's is part of talking to it. Letting it run
	// something, or approving its plan, stays with the owner.
	if !ss.PendingQuestion(in.ReqID) {
		return nil, errors.New("only the owner of the session can answer that")
	}
	var ans *core.PermAnswer
	if len(in.Answers) > 0 || strings.TrimSpace(in.Message) != "" {
		ans = &core.PermAnswer{Answers: in.Answers, Message: strings.TrimSpace(in.Message)}
	}
	return map[string]any{"ok": true}, ss.RespondPermissionWith(in.ReqID, in.OptionID, ans)
}

func (g *guest) item(ctx context.Context, p json.RawMessage) (any, error) {
	in, _ := bind[struct {
		ItemID string `json:"itemId"`
	}](p)
	ss, err := g.session()
	if err != nil {
		return nil, err
	}
	it := ss.FullItem(in.ItemID)
	if it == nil {
		return nil, errors.New("item not found")
	}
	shown := g.c.Guest().Item(it)
	if shown == nil || shown.Kind == core.GuestStep {
		return nil, errors.New("item not found")
	}
	return shown, nil
}

func (g *guest) attachment(ctx context.Context, p json.RawMessage) (any, error) {
	in, _ := bind[struct {
		Ref    string `json:"ref"`
		Offset int64  `json:"offset"`
		Length int64  `json:"length"`
	}](p)
	// Only what was attached in this session.
	rel := strings.TrimPrefix(in.Ref, "att:")
	if !strings.HasPrefix(rel, g.link.SessionID+"/") || strings.Contains(rel, "..") {
		return nil, errors.New("not found")
	}
	file, err := g.s.Mgr.AttachmentPath(rel)
	if err != nil {
		return nil, errors.New("not found")
	}
	return readChunk(file, in.Offset, in.Length)
}
