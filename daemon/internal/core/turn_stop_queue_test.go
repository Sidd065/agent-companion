package core

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentc/internal/acp"
)

// pipeAgent is an agent at the other end of an in-memory connection: it
// writes down what the daemon asks of it and answers a prompt only when the
// test says so (release).
type pipeAgent struct {
	mu      sync.Mutex
	prompts []string
	cancels int
	release chan string
}

func (a *pipeAgent) HandleNotification(method string, _ json.RawMessage) {
	if method == "session/cancel" {
		a.mu.Lock()
		a.cancels++
		a.mu.Unlock()
	}
}

func (a *pipeAgent) HandleRequest(c *acp.Conn, id json.RawMessage, method string, params json.RawMessage) {
	if method != "session/prompt" {
		_ = c.ReplyError(id, -32601, "not in this test")
		return
	}
	var p struct {
		Prompt []acp.ContentBlock `json:"prompt"`
	}
	_ = json.Unmarshal(params, &p)
	var text strings.Builder
	for _, b := range p.Prompt {
		text.WriteString(b.Text)
	}
	a.mu.Lock()
	a.prompts = append(a.prompts, text.String())
	a.mu.Unlock()
	go func() {
		reason, ok := <-a.release
		if ok {
			_ = c.Reply(id, map[string]any{"stopReason": reason})
		}
	}()
}

func (a *pipeAgent) got() ([]string, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.prompts...), a.cancels
}

// pipeProc is the agent process of a test session: its connection is the
// daemon's end of the pipe; closing it ends the connection like a process
// that exits.
type pipeProc struct {
	conn   *acp.Conn
	c1, c2 net.Conn
	exited chan struct{}
	once   sync.Once
}

func (p *pipeProc) ACP() *acp.Conn { return p.conn }
func (p *pipeProc) Pid() int       { return 4343 }
func (p *pipeProc) Alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}
func (p *pipeProc) Exited() <-chan struct{} { return p.exited }
func (p *pipeProc) ExitErr() error          { return nil }
func (p *pipeProc) Close(time.Duration) {
	p.once.Do(func() {
		_ = p.c1.Close()
		_ = p.c2.Close()
		close(p.exited)
	})
}
func (p *pipeProc) RSSKiB() int64 { return 0 }

func newPipeSession(t *testing.T) (*Session, *pipeAgent, *[]Notification) {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "sessions"), 0o700)
	m := &Manager{cfg: Config{StateDir: dir, IdleHibernate: time.Minute}, hub: NewHub(), sessions: map[string]*Session{},
		stopCh: make(chan struct{}), liveWatches: map[string]*liveWatch{}}
	var notes []Notification
	var nmu sync.Mutex
	m.Sink = func(n Notification) {
		nmu.Lock()
		notes = append(notes, n)
		nmu.Unlock()
	}
	t.Cleanup(m.Shutdown)
	s := newSession(m, SessionMeta{ID: "q1", Agent: "agy", Title: "Queue"})
	agent := &pipeAgent{release: make(chan string, 8)}
	c1, c2 := net.Pipe()
	acp.NewConn(c1, c1, agent)
	p := &pipeProc{c1: c1, c2: c2, exited: make(chan struct{})}
	p.conn = acp.NewConn(c2, c2, procHandler{s: s})
	t.Cleanup(func() { p.Close(0) })
	s.proc = p
	m.sessions["q1"] = s
	return s, agent, &notes
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (s *Session) inflightNow() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight
}

func (s *Session) itemTexts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, it := range s.tr.Items {
		switch it.Kind {
		case "user":
			out = append(out, "user:"+it.Text+":"+it.State)
		case "turn":
			out = append(out, "turn:"+it.Turn.StopReason)
		default:
			out = append(out, it.Kind)
		}
	}
	return out
}

// Stop pressed while a message is still on its way (the agent starting, the
// checkpoint being taken): the agent never gets it, and the turn ends.
func TestStop_BeforeTheMessageReachesTheAgent_SendsNothing(t *testing.T) {
	s, agent, _ := newPipeSession(t)
	s.mu.Lock()
	it, _ := s.tr.AddUser("delete everything", nil, "sent")
	s.beginTurnLocked()
	gen := s.stopGen
	s.mu.Unlock()

	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	s.runPrompt(it.ID, "", []acp.ContentBlock{{Type: "text", Text: "delete everything"}}, gen)

	prompts, _ := agent.got()
	if len(prompts) != 0 {
		t.Fatalf("the agent got %q after Stop", prompts)
	}
	if n := s.inflightNow(); n != 0 {
		t.Fatalf("still %d turns in flight", n)
	}
	if st := s.Summary().State; st == "running" {
		t.Fatalf("state %s after Stop", st)
	}
	items := s.itemTexts()
	if last := items[len(items)-1]; last != "turn:cancelled" {
		t.Fatalf("items %v: want a stopped turn last", items)
	}

	// A message sent after the Stop goes as usual.
	if _, err := s.Prompt(PromptInput{Text: "only this", Delivery: "queue"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the next message to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 1 })
	if p, _ := agent.got(); p[0] != "only this" {
		t.Fatalf("agent got %q", p)
	}
	agent.release <- "end_turn"
	waitFor(t, "the turn to end", func() bool { return s.inflightNow() == 0 })
}

// A message queued while nothing ran (the agent was starting) is sent once
// the agent is up, instead of waiting for a turn that never comes.
func TestQueue_AMessageQueuedWhileTheAgentStarted_IsSentWhenItIsUp(t *testing.T) {
	s, agent, _ := newPipeSession(t)
	s.mu.Lock()
	s.startWait = make(chan struct{}) // "Loading conversation…"
	s.mu.Unlock()
	res, err := s.Prompt(PromptInput{Text: "hello", Delivery: "queue"})
	if err != nil {
		t.Fatal(err)
	}
	if res["queued"] != true {
		t.Fatalf("not queued while starting: %v", res)
	}
	s.mu.Lock()
	close(s.startWait)
	s.startWait = nil
	s.mu.Unlock()

	if err := s.ensureLive(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	s.sendQueuedIfIdle() // what ensureLive does after a start
	waitFor(t, "the queued message to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 1 })
	agent.release <- "end_turn"
	waitFor(t, "the turn to end", func() bool { return s.inflightNow() == 0 })
	s.mu.Lock()
	q := len(s.meta.Queue)
	s.mu.Unlock()
	if q != 0 {
		t.Fatalf("%d still queued", q)
	}
}

// Messages left queued after a Stop go first, in the order shown, when the
// next message is sent; and a message sent from the queue is shown where it
// went to the agent: after the turn before it.
func TestQueue_LeftAfterStop_GoesFirstInOrder_AndMovesBelowTheTurn(t *testing.T) {
	s, agent, _ := newPipeSession(t)
	if _, err := s.Prompt(PromptInput{Text: "first", Delivery: "queue"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 1 })
	if _, err := s.Prompt(PromptInput{Text: "second", Delivery: "queue"}); err != nil {
		t.Fatal(err)
	}
	s.onUpdate(json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working on first"}}`))
	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	agent.release <- "cancelled"
	waitFor(t, "the stopped turn to end", func() bool { return s.inflightNow() == 0 })
	if p, _ := agent.got(); len(p) != 1 {
		t.Fatalf("after Stop the agent got %q", p)
	}

	// The user writes again: "second" (still queued) goes first.
	if _, err := s.Prompt(PromptInput{Text: "third", Delivery: "queue"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 2 })
	if p, _ := agent.got(); p[1] != "second" {
		t.Fatalf("agent got %q, want second before third", p)
	}
	agent.release <- "end_turn"
	waitFor(t, "third to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 3 })
	if p, _ := agent.got(); p[2] != "third" {
		t.Fatalf("agent got %q", p)
	}
	agent.release <- "end_turn"
	waitFor(t, "the last turn to end", func() bool { return s.inflightNow() == 0 })

	want := []string{"user:first:", "agent", "turn:cancelled", "user:second:", "turn:end_turn", "user:third:", "turn:end_turn"}
	if got := s.itemTexts(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("transcript\n got %v\nwant %v", got, want)
	}
}

// "Stop process" (session.stop), archiving… while the agent works on a turn
// it started itself: the thread does not stay "working" for good.
func TestHibernate_DuringATurnTheAgentStartedItself_EndsTheTurn(t *testing.T) {
	s := newAgyTestSession(t)
	s.onAgyState(agyUpdate("IDLE"))
	s.onAgyState(agyUpdate("RUNNING"))
	if st, _, _, _ := s.testState(); st != "running" {
		t.Fatalf("agent's own turn: state %s", st)
	}
	s.Hibernate()
	if n := s.inflightNow(); n != 0 {
		t.Fatalf("%d turns still in flight after the process was stopped", n)
	}
	if st := s.Summary().State; st == "running" || st == "waiting" {
		t.Fatalf("state %s after the process was stopped", st)
	}
	items := s.itemTexts()
	if last := items[len(items)-1]; last != "turn:cancelled" {
		t.Fatalf("items %v: want a stopped turn last", items)
	}
}

// The same during a turn the user started: it reads as stopped, not as a crash
// (no error notice, no "error" notification).
func TestHibernate_DuringTheUsersTurn_IsAStopNotACrash(t *testing.T) {
	s, agent, notes := newPipeSession(t)
	if _, err := s.Prompt(PromptInput{Text: "long job", Delivery: "queue"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message to reach the agent", func() bool { p, _ := agent.got(); return len(p) == 1 })
	s.Hibernate()
	waitFor(t, "the turn to end", func() bool { return s.inflightNow() == 0 })
	s.mu.Lock()
	lastErr := s.meta.LastError
	s.mu.Unlock()
	if lastErr != "" {
		t.Fatalf("LastError %q after a deliberate stop", lastErr)
	}
	for _, it := range s.itemTexts() {
		if it == "notice" {
			t.Fatalf("a notice after a deliberate stop: %v", s.itemTexts())
		}
	}
	for _, n := range *notes {
		if n.Kind == "error" {
			t.Fatalf("an error notification after a deliberate stop: %+v", n)
		}
	}
}
