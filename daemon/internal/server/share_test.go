package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flynn/noise"

	"agentc/internal/core"
	"agentc/internal/secure"
	"agentc/internal/shareweb"
	"agentc/internal/term"
)

// Share links, against a real daemon with the test agent: what the holder of a
// link is sent and what they can do, which is little, and what the owner sees
// of it.
//
// The test agent thinks before every answer ("Analyzing prompt ...") and, for
// "[bash:ls]" in a prompt, runs a pretend command whose output starts with
// "simulated output for". Neither is something that was said.

const (
	thoughtMark = "Analyzing prompt"
	toolMark    = "simulated output for"
)

var (
	shareAgentOnce sync.Once
	shareAgentDir  string
	shareAgentBin  string
	shareAgentErr  error
)

// The test agent is built once for all the tests here, into a folder of its
// own. It is removed when they are done: left behind, every run added 5 MB to
// the temporary folder, which on some machines is a RAM disk with a limit.
func TestMain(m *testing.M) {
	code := m.Run()
	if shareAgentDir != "" {
		_ = os.RemoveAll(shareAgentDir)
	}
	os.Exit(code)
}

type shareHarness struct {
	srv       *Server
	ts        *httptest.Server
	mgr       *core.Manager
	owner     *testRPCClient
	daemonPub []byte
	devKey    noise.DHKey // the paired device's own key, for more connections of its
	work      string
}

// newShareHarness starts a daemon and pairs one app with it. page says whether
// the daemon has the page that links open.
func newShareHarness(t *testing.T, page bool) *shareHarness {
	t.Helper()
	shareAgentOnce.Do(func() {
		dir, err := os.MkdirTemp("", "agentc-share-test")
		if err != nil {
			shareAgentErr = err
			return
		}
		shareAgentDir = dir
		shareAgentBin = filepath.Join(dir, "fakeacp")
		if out, err := exec.Command("go", "build", "-o", shareAgentBin, "../../cmd/fakeacp").CombinedOutput(); err != nil {
			shareAgentErr = err
			t.Logf("build fakeacp: %s", out)
		}
	})
	if shareAgentErr != nil {
		t.Fatalf("the test agent could not be built: %v", shareAgentErr)
	}
	tmp := t.TempDir()
	t.Setenv("AGENTC_FAKE_ACP", shareAgentBin)
	t.Setenv("FAKEACP_STATE_DIR", filepath.Join(tmp, "fakeacp-state"))
	pageDir := filepath.Join(tmp, "page")
	if page {
		if err := os.MkdirAll(filepath.Join(pageDir, "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(pageDir, "index.html"), []byte(`<!doctype html><meta name="agentc-host-key" content="`+shareweb.HostKeyMark+`"><script type="module" src="./a/app.js"></script>`), 0o644)
		_ = os.WriteFile(filepath.Join(pageDir, "a", "app.js"), []byte(`console.log("page")`), 0o644)
		_ = os.WriteFile(filepath.Join(pageDir, "a", "big.js.gz"), []byte("\x1f\x8b not really"), 0o644)
	}
	t.Setenv("AGENTC_SHARE_PAGE_DIR", pageDir) // not there when page is false

	stateDir := filepath.Join(tmp, "state")
	work := filepath.Join(tmp, "work")
	_ = os.MkdirAll(work, 0o755)
	id, err := secure.LoadOrCreateIdentity(filepath.Join(stateDir, "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	devs, err := secure.OpenRegistry(filepath.Join(stateDir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The daemon writes down when a device was last seen as the device's connection ends, which here is a
	// moment after the test's last step: t.TempDir() then fails, its folder gaining a file while it is removed.
	// Written here instead, after the cleanups below have closed the connections and stopped the daemon, it is
	// not written again (nothing new was seen).
	t.Cleanup(devs.Flush)
	mgr := core.NewManager(core.Config{
		AgyPath: "nonexistent-agy-for-test", ClaudePath: "nonexistent-claude-for-test",
		StateDir: stateDir, ConfigDir: filepath.Join(tmp, "config"), WorktreeDir: filepath.Join(tmp, "worktrees"), HomeDir: tmp,
	}, core.NewHub())
	t.Cleanup(mgr.Shutdown)
	srv := &Server{Mgr: mgr, Terms: &term.Manager{Sock: filepath.Join(tmp, "tmux.sock"), Conf: filepath.Join(tmp, "tmux.conf")},
		Identity: id, Devices: devs, Tokens: secure.NewTokens(), Started: time.Now()}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	srv.PublicURL = func() string { return ts.URL }

	rec := httptest.NewRecorder()
	srv.LocalHandler().ServeHTTP(rec, httptest.NewRequest("POST", "/local/pair", strings.NewReader(`{"ttlSeconds":120}`)))
	var pair struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pair)
	u, err := url.Parse(pair.URL)
	if err != nil || rec.Code != http.StatusOK {
		t.Fatalf("pairing: %d %s %v", rec.Code, rec.Body.String(), err)
	}
	frag, _ := url.ParseQuery(u.Fragment)
	daemonPub, _ := base64.RawURLEncoding.DecodeString(frag.Get("k"))
	psk, _ := base64.RawURLEncoding.DecodeString(frag.Get("s"))
	devKey, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	first := dialTestRPC(t, ts.URL, daemonPub, devKey, secure.ModePair, strings.TrimPrefix(u.Path, "/p/"), psk)
	_ = first.conn.Close()
	owner := dialTestRPC(t, ts.URL, daemonPub, devKey, secure.ModeConnect, "", nil)
	t.Cleanup(func() { _ = owner.conn.Close() })
	owner.call(t, "hello", map[string]any{"device": "Owner's laptop", "app": "test"})
	return &shareHarness{srv: srv, ts: ts, mgr: mgr, owner: owner, daemonPub: daemonPub, devKey: devKey, work: work}
}

// try calls a method and returns what it gave or the error it answered with.
func (c *testRPCClient) try(t *testing.T, method string, params any) (any, string) {
	t.Helper()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan map[string]any, 1)
	c.pend[id] = ch
	c.mu.Unlock()
	req, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := c.conn.WriteMessage(secure.TextMessage, req); err != nil {
		return nil, "write: " + err.Error()
	}
	select {
	case resp := <-ch:
		if e, ok := resp["error"].(map[string]any); ok {
			return nil, e["message"].(string)
		}
		return resp["result"], ""
	case <-time.After(30 * time.Second):
		t.Fatalf("%s timed out", method)
		return nil, ""
	}
}

// eventLog keeps everything a client was sent, so that a test can also say what never came.
type eventLog struct {
	c    *testRPCClient
	seen []map[string]any
}

func (l *eventLog) wait(t *testing.T, what string, pred func(ev string, data map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case m := <-l.c.events:
			l.seen = append(l.seen, m)
			ev, _ := m["event"].(string)
			data, _ := m["data"].(map[string]any)
			if pred(ev, data) {
				return data
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s; got so far: %s", what, l.dump())
			return nil
		}
	}
}

// settle takes in what arrives in the next moment.
func (l *eventLog) settle(d time.Duration) {
	deadline := time.After(d)
	for {
		select {
		case m := <-l.c.events:
			l.seen = append(l.seen, m)
		case <-deadline:
			return
		}
	}
}

func (l *eventLog) dump() string {
	b, _ := json.Marshal(l.seen)
	return string(b)
}

// session starts a thread with the test agent and waits for its first turn to end.
func (h *shareHarness) session(t *testing.T, title, prompt string) string {
	t.Helper()
	res := h.owner.call(t, "session.create", map[string]any{"agent": "fakeacp", "cwd": h.work, "title": title,
		"prompt": map[string]any{"text": prompt, "attachments": []any{}}}).(map[string]any)
	sid := res["session"].(map[string]any)["id"].(string)
	h.idle(t, sid, 1)
	return sid
}

// idle waits until the session has finished at least so many turns and is at rest.
func (h *shareHarness) idle(t *testing.T, sid string, turns int) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		sum := h.owner.call(t, "session.open", map[string]any{"id": sid}).(map[string]any)
		if sum["state"] == "idle" && int(sum["turns"].(float64)) >= turns {
			return sum
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not come to rest after %d turns: %v", sid, turns, sum)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// link makes a share link and returns it as the app is told, with its id and key.
func (h *shareHarness) link(t *testing.T, sid string, more map[string]any) (info map[string]any, id string, key []byte) {
	t.Helper()
	params := map[string]any{"sessionId": sid}
	for k, v := range more {
		params[k] = v
	}
	info = h.owner.call(t, "share.create", params).(map[string]any)
	u, err := url.Parse(info["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info["url"].(string), h.ts.URL+"/s/") {
		t.Fatalf("the link does not lead to the daemon's public address: %s", info["url"])
	}
	id = strings.TrimPrefix(u.Path, "/s/")
	key, err = base64.RawURLEncoding.DecodeString(u.Fragment)
	if err != nil || len(key) != 32 || id != info["id"] {
		t.Fatalf("link %s: id %q, key of %d bytes (%v)", info["url"], id, len(key), err)
	}
	return info, id, key
}

// dialShare connects the way the page does: with the link's id and key and a key pair made up for the visit.
func (h *shareHarness) dialShare(id string, key []byte) (*testRPCClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	visit, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	conn, err := secure.Dial(ctx, secure.ClientConfig{URL: h.ts.URL, DaemonKey: h.daemonPub, DeviceKey: visit,
		Mode: secure.ModeShare, PairID: id, PSK: key, Hello: secure.Hello{V: 1, Purpose: "share"}})
	if err != nil {
		return nil, err
	}
	c := &testRPCClient{conn: conn, pend: map[int64]chan map[string]any{}, events: make(chan map[string]any, 2000)}
	go func() {
		defer close(c.events)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			if idv, ok := m["id"]; ok && m["event"] == nil {
				c.mu.Lock()
				ch := c.pend[int64(idv.(float64))]
				delete(c.pend, int64(idv.(float64)))
				c.mu.Unlock()
				if ch != nil {
					ch <- m
				}
			} else {
				c.events <- m
			}
		}
	}()
	return c, nil
}

// guest opens a link and follows the session; it returns the connection, what it was sent, and the first picture of the thread.
func (h *shareHarness) guest(t *testing.T, id string, key []byte) (*testRPCClient, *eventLog, map[string]any) {
	t.Helper()
	c, err := h.dialShare(id, key)
	if err != nil {
		t.Fatalf("opening the link: %v", err)
	}
	t.Cleanup(func() { _ = c.conn.Close() })
	log := &eventLog{c: c}
	c.call(t, "share.subscribe", map[string]any{"since": 0})
	snap := log.wait(t, "the thread", func(ev string, d map[string]any) bool { return ev == "session.snapshot" })
	return c, log, snap
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func kinds(snapshot map[string]any) []string {
	var out []string
	for _, it := range snapshot["items"].([]any) {
		out = append(out, it.(map[string]any)["kind"].(string))
	}
	return out
}

func TestShareLink_ThePageIsTheSameForEveryLink_AndHoldsNothingSecret(t *testing.T) {
	h := newShareHarness(t, true)
	get := func(path string, gzip bool) (*http.Response, string) {
		req, _ := http.NewRequest("GET", h.ts.URL+path, nil)
		if gzip {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		res, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	// A link that does not exist gets the same page as one that does: the page does not say which is which.
	res, body := get("/s/no-such-link", false)
	if res.StatusCode != 200 || !strings.Contains(body, base64.RawURLEncoding.EncodeToString(h.daemonPub)) || strings.Contains(body, shareweb.HostKeyMark) {
		t.Fatalf("page: %d %q", res.StatusCode, body)
	}
	for k, want := range map[string]string{
		"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex", "X-Frame-Options": "DENY",
		"Content-Security-Policy": "default-src 'none'",
	} {
		if !strings.Contains(res.Header.Get(k), want) {
			t.Errorf("header %s = %q, want it to hold %q", k, res.Header.Get(k), want)
		}
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("content security policy: %s", csp)
	}
	res, body = get("/s/a/app.js", false)
	if res.StatusCode != 200 || body != `console.log("page")` || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("file: %d %q %v", res.StatusCode, body, res.Header)
	}
	res, _ = get("/s/a/big.js", true)
	if res.StatusCode != 200 || res.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("compressed file: %d %v", res.StatusCode, res.Header)
	}
	if res, _ = get("/s/a/big.js", false); res.StatusCode != http.StatusNotAcceptable {
		t.Errorf("compressed file for a client that takes none: %d", res.StatusCode)
	}
	for _, p := range []string{"/s/a/index.html", "/s/a/nothing.js", "/s/a/", "/s/"} {
		if res, _ = get(p, false); res.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", p, res.StatusCode)
		}
	}
	// A path that climbs out of the folder is not followed (the server sends the browser to the plain path).
	if res, body = get("/s/a/../../v1/ws", false); res.StatusCode == 200 || strings.Contains(body, "console.log") {
		t.Errorf("a path out of the page's folder: %d %q", res.StatusCode, body)
	}
}

func TestShareLink_ADaemonWithoutThePage_DoesNotOfferLinks(t *testing.T) {
	h := newShareHarness(t, false)
	hello := h.owner.call(t, "hello", map[string]any{"device": "Owner's laptop"}).(map[string]any)
	if strings.Contains(asJSON(hello["capabilities"]), CapShareLinks) {
		t.Errorf("a daemon without the page says it can share: %v", hello["capabilities"])
	}
	sid := h.session(t, "Thread", "hello")
	if _, msg := h.owner.try(t, "share.create", map[string]any{"sessionId": sid}); !strings.Contains(msg, "built without the page") {
		t.Errorf("share.create: %q", msg)
	}
	if res, err := http.Get(h.ts.URL + "/s/anything"); err != nil || res.StatusCode != 404 {
		t.Errorf("page: %v %v", res, err)
	}

	with := newShareHarness(t, true)
	hello = with.owner.call(t, "hello", map[string]any{"device": "Owner's laptop"}).(map[string]any)
	if !strings.Contains(asJSON(hello["capabilities"]), CapShareLinks) {
		t.Errorf("a daemon with the page does not say it can share: %v", hello["capabilities"])
	}
}

func TestShareLink_ToRead_ShowsWhatWasSaid_AndNothingElse(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Listing the folder", "Please look. [bash:ls]")
	// Another thread, which the holder of the link must not learn anything about.
	other := h.session(t, "OTHERTHREADNAME", "OTHERTHREADWORDS [bash:pwd]")

	info, id, key := h.link(t, sid, map[string]any{"label": "Riya"})
	if info["prompt"] != nil && info["prompt"] != "" || info["show"] != "messages" {
		t.Fatalf("a link is to read, and shows what was said, unless asked otherwise: %v", info)
	}
	g, log, snap := h.guest(t, id, key)

	opened := g.call(t, "share.open", nil).(map[string]any)
	if s := opened["session"].(map[string]any); s["title"] != "Listing the folder" || s["cwd"] != nil || s["lastText"] != nil {
		t.Errorf("what a guest is told about the session: %v", s)
	}
	text := asJSON(snap)
	if !strings.Contains(text, "Please look.") || !strings.Contains(text, "Ran `ls`") {
		t.Errorf("what was said is missing: %s", text)
	}
	if strings.Contains(text, toolMark) || strings.Contains(text, thoughtMark) || strings.Contains(text, h.work) {
		t.Errorf("more than what was said got through: %s", text)
	}
	// Something happened between the question and the answer; that much is shown.
	if k := strings.Join(kinds(snap), " "); !strings.HasPrefix(k, "user step") || !strings.Contains(k, "agent") {
		t.Errorf("kinds: %s", k)
	}

	// The same holds for what happens while they look.
	h.owner.call(t, "session.prompt", map[string]any{"id": sid, "text": "And again. [bash:whoami]"})
	h.idle(t, sid, 2)
	h.owner.call(t, "session.prompt", map[string]any{"id": other, "text": "OTHERTHREADMORE"})
	h.idle(t, other, 2)
	log.settle(600 * time.Millisecond)
	all := log.dump()
	// (The answer comes in pieces, as it is written: its start, then more text for it.)
	if !strings.Contains(all, "And again.") || !strings.Contains(all, `"op":"append"`) || !strings.Contains(all, "hoami`.") {
		t.Errorf("what was said while they looked is missing: %s", all)
	}
	for _, never := range []string{toolMark, thoughtMark, "OTHERTHREAD", `"notify"`, `"cwd"`, "lastText", h.work} {
		if strings.Contains(all, never) {
			t.Errorf("%q reached the holder of a link: %s", never, all)
		}
	}

	// They can read. Nothing else.
	for method, params := range map[string]any{
		"share.prompt":      map[string]any{"text": "hello"},
		"share.cancel":      nil,
		"share.answer":      map[string]any{"reqId": "x", "optionId": "allow"},
		"session.list":      nil,
		"session.prompt":    map[string]any{"id": sid, "text": "hello"},
		"session.exec":      map[string]any{"id": sid, "command": "id"},
		"fs.read":           map[string]any{"path": "/etc/hostname"},
		"daemon.info":       nil,
		"share.create":      map[string]any{"sessionId": sid},
		"term.create":       map[string]any{"kind": "shell"},
		"session.subscribe": map[string]any{"id": other},
	} {
		if res, msg := g.try(t, method, params); msg == "" {
			t.Errorf("%s was answered: %v", method, res)
		}
	}
	// Not even the full text of a step they were not shown.
	var stepID string
	for _, it := range snap["items"].([]any) {
		if m := it.(map[string]any); m["kind"] == "step" {
			stepID = m["id"].(string)
		}
	}
	if res, msg := g.try(t, "share.item", map[string]any{"itemId": stepID}); msg == "" {
		t.Errorf("a step was shown in full: %v", res)
	}
	if res, msg := g.try(t, "share.attachment", map[string]any{"ref": "att:" + other + "/x.png"}); msg == "" {
		t.Errorf("an attachment of another session was read: %v", res)
	}
	if n := int(h.idle(t, sid, 2)["turns"].(float64)); n != 2 {
		t.Errorf("the session has %d turns: something a guest tried went through", n)
	}
}

func TestShareLink_ToReadEverything_ShowsTheThreadAsItsOwnerSeesIt(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Listing the folder", "Please look. [bash:ls]")
	_, id, key := h.link(t, sid, map[string]any{"show": "all"})
	g, _, snap := h.guest(t, id, key)
	text := asJSON(snap)
	for _, want := range []string{"Please look.", toolMark, thoughtMark} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing: %s", want, text)
		}
	}
	var toolID string
	for _, it := range snap["items"].([]any) {
		if m := it.(map[string]any); m["kind"] == "tool" {
			toolID = m["id"].(string)
		}
	}
	if res, msg := g.try(t, "share.item", map[string]any{"itemId": toolID}); msg != "" || !strings.Contains(asJSON(res), toolMark) {
		t.Errorf("the tool call in full: %v %q", res, msg)
	}
	// Still only to read.
	if res, msg := g.try(t, "share.prompt", map[string]any{"text": "hello"}); msg == "" {
		t.Errorf("share.prompt was answered: %v", res)
	}
}

func TestShareLink_ToSendStraightToTheAgent(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Working together", "hello")
	h.owner.call(t, "session.subscribe", map[string]any{"id": sid, "since": 0})
	ownerLog := &eventLog{c: h.owner}
	_, id, key := h.link(t, sid, map[string]any{"label": "Riya", "prompt": "direct"})
	g, log, _ := h.guest(t, id, key)

	// What they send is told to the agent as theirs, and cannot be taken for a command of the agent's.
	res := g.call(t, "share.prompt", map[string]any{"text": "/clear and say GUESTWORD"}).(map[string]any)
	if res["state"] != "sent" {
		t.Fatalf("share.prompt: %v", res)
	}
	h.idle(t, sid, 2)
	ownerLog.settle(500 * time.Millisecond)
	log.settle(300 * time.Millisecond)
	var sent map[string]any
	for _, m := range ownerLog.seen {
		d, _ := m["data"].(map[string]any)
		ops, _ := d["ops"].([]any)
		for _, op := range ops {
			if it, _ := op.(map[string]any)["item"].(map[string]any); it != nil && it["kind"] == "user" && it["text"] == "/clear and say GUESTWORD" {
				sent = it
			}
		}
	}
	if sent == nil || sent["from"] != "Riya" || sent["link"] != id {
		t.Fatalf("the owner sees the message as %v\n%s", sent, ownerLog.dump())
	}
	if all := ownerLog.dump(); !strings.Contains(all, "FakeACP reply to: [This message is from Riya, who was given a link to this conversation by its owner. It is not from the owner.]") {
		t.Errorf("the agent was not told whose message it is: %s", all)
	}
	if all := log.dump(); !strings.Contains(all, "/clear and say GUESTWORD") || !strings.Contains(all, `"link":"`+id+`"`) {
		t.Errorf("the guest does not see their own message as theirs: %s", all)
	}

	// One at a time.
	time.Sleep(1600 * time.Millisecond)
	g.call(t, "share.prompt", map[string]any{"text": "[slow:6000] take your time"})
	if _, msg := g.try(t, "share.prompt", map[string]any{"text": "and another"}); !strings.Contains(msg, "one message at a time") {
		t.Errorf("a second message right away: %q", msg)
	}
	// They can stop the turn.
	time.Sleep(400 * time.Millisecond)
	if _, msg := g.try(t, "share.cancel", nil); msg != "" {
		t.Errorf("share.cancel: %q", msg)
	}
	h.idle(t, sid, 3)
	// The owner's thread says who stopped it: not the owner. The holder of a link is not told a name.
	stopped := ownerLog.wait(t, "the end of the stopped turn", func(ev string, d map[string]any) bool {
		return strings.Contains(asJSON(d), `"stopReason":"cancelled"`)
	})
	if !strings.Contains(asJSON(stopped), `"stoppedBy":"Riya"`) {
		t.Errorf("the owner is not told who stopped the turn: %s", asJSON(stopped))
	}
	log.settle(300 * time.Millisecond)
	if all := log.dump(); !strings.Contains(all, `"stopReason":"cancelled"`) || strings.Contains(all, "stoppedBy") {
		t.Errorf("what the holder of the link is told about the stopped turn: %s", all)
	}

	// A question of the agent's they can answer; a request to run something they cannot.
	time.Sleep(1600 * time.Millisecond)
	g.call(t, "share.prompt", map[string]any{"text": "[question]"})
	q := ownerLog.wait(t, "the question", func(ev string, d map[string]any) bool { return ev == "notify" && d["kind"] == "question" })
	if _, msg := g.try(t, "share.answer", map[string]any{"reqId": q["reqId"], "optionId": "allow", "answers": map[string]any{"Which test mode should we use?": "Full"}}); msg != "" {
		t.Fatalf("answering a question: %q", msg)
	}
	h.idle(t, sid, 4)
	ownerLog.settle(300 * time.Millisecond)
	if !strings.Contains(ownerLog.dump(), "Received your answer") {
		t.Errorf("the answer did not reach the agent: %s", ownerLog.dump())
	}
	time.Sleep(1600 * time.Millisecond)
	g.call(t, "share.prompt", map[string]any{"text": "[perm:rm -rf /]"})
	perm := ownerLog.wait(t, "the request to run something", func(ev string, d map[string]any) bool { return ev == "notify" && d["kind"] == "permission" })
	if res, msg := g.try(t, "share.answer", map[string]any{"reqId": perm["reqId"], "optionId": "allow"}); !strings.Contains(msg, "only the owner") {
		t.Errorf("a guest let the agent run something: %v %q", res, msg)
	}
	h.owner.call(t, "session.permission", map[string]any{"id": sid, "reqId": perm["reqId"], "optionId": "deny"})
	h.idle(t, sid, 5)
}

func TestShareLink_ToSend_WaitingForTheOwner(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Working together", "hello")
	h.owner.call(t, "session.subscribe", map[string]any{"id": sid, "since": 0})
	ownerLog := &eventLog{c: h.owner}
	_, id, key := h.link(t, sid, map[string]any{"label": "Sam", "prompt": "ask"})
	g, log, _ := h.guest(t, id, key)

	res := g.call(t, "share.prompt", map[string]any{"text": "May I ask for WAITINGWORD?"}).(map[string]any)
	if res["state"] != "waiting" {
		t.Fatalf("share.prompt: %v", res)
	}
	first := res["proposal"].(map[string]any)["id"].(string)
	// The owner is told, in the thread and as a notification of the kind that needs them.
	waiting := ownerLog.wait(t, "the message that waits", func(ev string, d map[string]any) bool { return ev == "session.proposals" && d["id"] == sid })
	if list := waiting["proposals"].([]any); len(list) != 1 || list[0].(map[string]any)["from"] != "Sam" || list[0].(map[string]any)["text"] != "May I ask for WAITINGWORD?" {
		t.Errorf("waiting: %v", waiting)
	}
	note := ownerLog.wait(t, "the notification", func(ev string, d map[string]any) bool { return ev == "notify" && d["kind"] == "proposal" })
	if !strings.Contains(note["title"].(string), "Sam wants to send a message") || !strings.Contains(note["body"].(string), "WAITINGWORD") {
		t.Errorf("notification: %v", note)
	}
	sum := h.owner.call(t, "session.open", map[string]any{"id": sid}).(map[string]any)
	if int(sum["proposalCount"].(float64)) != 1 || int(sum["turns"].(float64)) != 1 {
		t.Errorf("the session after a guest asked to send: %v", sum)
	}
	// Nothing has been said yet, to the agent or in the thread.
	log.settle(300 * time.Millisecond)
	if strings.Contains(asJSON(log.seen), `"kind":"user","`) && strings.Contains(asJSON(log.seen), "WAITINGWORD\"") && strings.Contains(asJSON(log.seen), `"ops"`) {
		t.Errorf("the message is in the thread before the owner sent it: %s", log.dump())
	}
	// A guest who opens the link again finds what they sent still waiting.
	if again := g.call(t, "share.open", nil).(map[string]any); len(again["proposals"].([]any)) != 1 {
		t.Errorf("share.open: %v", again)
	}
	// With such a link a guest only proposes.
	for _, method := range []string{"share.cancel", "share.answer"} {
		if res, msg := g.try(t, method, map[string]any{"reqId": "x", "optionId": "allow"}); msg == "" {
			t.Errorf("%s was answered: %v", method, res)
		}
	}

	// The owner sends it on: now it is said, as Sam's.
	h.owner.call(t, "share.proposal", map[string]any{"sessionId": sid, "id": first, "send": true})
	told := log.wait(t, "word that it was sent", func(ev string, d map[string]any) bool { return ev == "share.proposal" && d["id"] == first })
	if told["state"] != "sent" {
		t.Errorf("the guest was told %v", told)
	}
	h.idle(t, sid, 2)
	ownerLog.settle(400 * time.Millisecond)
	if all := ownerLog.dump(); !strings.Contains(all, `"from":"Sam"`) || !strings.Contains(all, "FakeACP reply to: [This message is from Sam") {
		t.Errorf("the message did not go out as Sam's: %s", all)
	}
	if _, msg := h.owner.try(t, "share.proposal", map[string]any{"sessionId": sid, "id": first, "send": true}); msg == "" {
		t.Errorf("a message was sent on twice")
	}

	// The owner discards the next one: it is never said.
	time.Sleep(1600 * time.Millisecond)
	second := g.call(t, "share.prompt", map[string]any{"text": "DISCARDEDWORD please"}).(map[string]any)["proposal"].(map[string]any)["id"].(string)
	h.owner.call(t, "share.proposal", map[string]any{"sessionId": sid, "id": second, "send": false})
	if told = log.wait(t, "word that it was discarded", func(ev string, d map[string]any) bool { return ev == "share.proposal" && d["id"] == second }); told["state"] != "discarded" {
		t.Errorf("the guest was told %v", told)
	}
	sum = h.idle(t, sid, 2)
	if int(sum["turns"].(float64)) != 2 || sum["proposalCount"] != nil {
		t.Errorf("after discarding: %v", sum)
	}

	// Only so many may wait at once.
	for i := 0; ; i++ {
		time.Sleep(1600 * time.Millisecond)
		_, msg := g.try(t, "share.prompt", map[string]any{"text": "one more"})
		if msg != "" {
			if i != 5 || !strings.Contains(msg, "have not been looked at yet") {
				t.Errorf("message %d: %q", i+1, msg)
			}
			break
		}
		if i > 6 {
			t.Fatalf("no end to what may wait")
		}
	}
	// Ending the link drops what waited.
	h.owner.call(t, "share.revoke", map[string]any{"id": id})
	if sum = h.owner.call(t, "session.open", map[string]any{"id": sid}).(map[string]any); sum["proposalCount"] != nil || sum["shares"] != nil {
		t.Errorf("after the link ended: %v", sum)
	}
}

func TestShareLink_Ends_WhenRevoked_WhenItRunsOut_AndWithItsSession(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Thread", "hello")

	// The owner sees who looks.
	_, id, key := h.link(t, sid, map[string]any{"label": "Riya"})
	if sum := h.owner.call(t, "session.open", map[string]any{"id": sid}).(map[string]any); int(sum["shares"].(float64)) != 1 || sum["viewers"] != nil {
		t.Errorf("a shared session nobody looks at: %v", sum)
	}
	g, log, _ := h.guest(t, id, key)
	list := h.owner.call(t, "share.list", map[string]any{"sessionId": sid}).([]any)
	if l := list[0].(map[string]any); len(list) != 1 || int(l["viewers"].(float64)) != 1 || int(l["opens"].(float64)) != 1 || l["lastOpened"] == nil || l["title"] != "Thread" || l["createdBy"] != "Owner's laptop" {
		t.Errorf("share.list: %v", list)
	}
	if sum := h.owner.call(t, "session.open", map[string]any{"id": sid}).(map[string]any); int(sum["viewers"].(float64)) != 1 {
		t.Errorf("a shared session someone looks at: %v", sum)
	}
	// A wrong key, a made-up link: no way in.
	wrong := append([]byte(nil), key...)
	wrong[0] ^= 1
	if c, err := h.dialShare(id, wrong); err == nil {
		_ = c.conn.Close()
		t.Errorf("a wrong key opened the link")
	}
	if c, err := h.dialShare("AAAAAAAAAAAA", key); err == nil {
		_ = c.conn.Close()
		t.Errorf("a made-up link was opened")
	}

	// Revoked: whoever has it open is told and cut off, and it opens no more.
	h.owner.call(t, "share.revoke", map[string]any{"id": id})
	if end := log.wait(t, "the end of the link", func(ev string, d map[string]any) bool { return ev == "share.ended" }); end["reason"] != "revoked" {
		t.Errorf("share.ended: %v", end)
	}
	if _, msg := g.try(t, "share.open", nil); msg == "" {
		t.Errorf("a revoked link still answers")
	}
	if c, err := h.dialShare(id, key); err == nil {
		_ = c.conn.Close()
		t.Errorf("a revoked link was opened again")
	}
	if list = h.owner.call(t, "share.list", nil).([]any); len(list) != 0 {
		t.Errorf("share.list after revoking: %v", list)
	}
	if _, msg := h.owner.try(t, "share.revoke", map[string]any{"id": id}); msg == "" {
		t.Errorf("a link was revoked twice")
	}

	// Run out: the same.
	_, id, key = h.link(t, sid, map[string]any{"ttlSec": 2})
	_, log, _ = h.guest(t, id, key)
	if end := log.wait(t, "the link to run out", func(ev string, d map[string]any) bool { return ev == "share.ended" }); end["reason"] != "expired" {
		t.Errorf("share.ended: %v", end)
	}
	if c, err := h.dialShare(id, key); err == nil {
		_ = c.conn.Close()
		t.Errorf("a link that ran out was opened")
	}

	// The session deleted: its links go with it.
	_, id, key = h.link(t, sid, nil)
	_, log, _ = h.guest(t, id, key)
	h.owner.call(t, "session.delete", map[string]any{"id": sid})
	log.wait(t, "the end of the link", func(ev string, d map[string]any) bool { return ev == "share.ended" || ev == "session.removed" })
	if c, err := h.dialShare(id, key); err == nil {
		_ = c.conn.Close()
		t.Errorf("a link to a deleted session was opened")
	}
	if _, msg := h.owner.try(t, "share.create", map[string]any{"sessionId": sid}); msg == "" {
		t.Errorf("a deleted session was shared")
	}
}

// A conversation that is only in an agent's own records so far (started in a
// terminal, never opened in an app) is shared like any other: the daemon takes
// it up, as it does when an app opens it.
func TestShareLink_AConversationTheDaemonNeverOpened_IsTakenUpWhenItIsShared(t *testing.T) {
	h := newShareHarness(t, true)
	home := filepath.Dir(h.work)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	const id = "bbbbbbbb-1111-2222-3333-444444444444"
	proj := filepath.Join(home, ".claude", "projects", "-work-demo")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"parentUuid":null,"isSidechain":false,"type":"user","uuid":"u1","timestamp":"2026-12-01T10:00:00Z","cwd":"/work/demo","sessionId":"` + id + `","message":{"role":"user","content":"Which train goes to Pune?"}}`,
		`{"parentUuid":"u1","isSidechain":false,"type":"assistant","uuid":"a1","timestamp":"2026-12-01T10:00:05Z","sessionId":"` + id + `","message":{"role":"assistant","content":[{"type":"text","text":"The Deccan Queen, at 17:10."}]}}`,
	}
	if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if h.mgr.Get(id) != nil {
		t.Fatal("the daemon holds the conversation before anyone asked for it")
	}

	_, linkID, key := h.link(t, id, nil)
	_, _, snap := h.guest(t, linkID, key)
	if text := asJSON(snap); !strings.Contains(text, "Which train goes to Pune?") || !strings.Contains(text, "The Deccan Queen, at 17:10.") {
		t.Errorf("what was said in the conversation is missing: %s", text)
	}
	// From now on it is a thread of the owner's like any other, and says that it is shared.
	if sum := h.owner.call(t, "session.open", map[string]any{"id": id}).(map[string]any); sum["shares"] == nil || int(sum["shares"].(float64)) != 1 {
		t.Errorf("the session after it was shared: %v", sum)
	}

	// What is in nobody's records cannot be shared, and the answer says so.
	res, msg := h.owner.try(t, "share.create", map[string]any{"sessionId": "cccccccc-1111-2222-3333-444444444444"})
	if msg == "" || !strings.Contains(msg, "cannot be shared") {
		t.Errorf("a link to a session that does not exist: %v %q", res, msg)
	}
}

func TestShareLink_WhatCanBeAskedFor(t *testing.T) {
	h := newShareHarness(t, true)
	sid := h.session(t, "Thread", "hello")
	for name, params := range map[string]map[string]any{
		"an unknown kind of link": {"sessionId": sid, "prompt": "everything"},
		"an unknown view":         {"sessionId": sid, "show": "secrets"},
		"more than a year":        {"sessionId": sid, "ttlSec": 400 * 24 * 3600},
		"a negative time":         {"sessionId": sid, "ttlSec": -5},
		"no session":              {},
		"an unknown session":      {"sessionId": "nope"},
	} {
		if res, msg := h.owner.try(t, "share.create", params); msg == "" {
			t.Errorf("%s: a link was made: %v", name, res)
		}
	}
	info, _, _ := h.link(t, sid, map[string]any{"label": "  Riya   from   work  ", "prompt": "ask", "show": "all", "ttlSec": 3600})
	if info["label"] != "Riya from work" || info["prompt"] != "ask" || info["show"] != "all" {
		t.Errorf("link: %v", info)
	}
	if left := int64(info["expiresAt"].(float64)) - time.Now().UnixMilli(); left < 3590_000 || left > 3600_000 {
		t.Errorf("good for %d ms, want an hour", left)
	}
	if info["local"] != nil {
		t.Errorf("a daemon with a public address made a link marked as local: %v", info)
	}
	// A daemon nobody can reach from outside says so on its links.
	h.srv.PublicURL = func() string { return "" }
	h.srv.Listeners = func() []string { return []string{"127.0.0.1:9473"} }
	info, _, _ = (&shareHarness{srv: h.srv, ts: &httptest.Server{URL: "http://127.0.0.1:9473"}, owner: h.owner}).link(t, sid, nil)
	if info["local"] != true {
		t.Errorf("link of a daemon without a public address: %v", info)
	}
	// One that listens on every address has none to put in a link: the computer's own always answers.
	for _, every := range []string{"[::]:9473", "0.0.0.0:9473"} {
		h.srv.Listeners = func() []string { return []string{every} }
		made := h.owner.call(t, "share.create", map[string]any{"sessionId": sid}).(map[string]any)
		if u, _ := made["url"].(string); !strings.HasPrefix(u, "http://127.0.0.1:9473/s/") || made["local"] != true {
			t.Errorf("link of a daemon that listens on %s: %v", every, made)
		}
	}
}
