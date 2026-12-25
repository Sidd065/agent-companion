package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentc/internal/acp"
	"agentc/internal/acpproc"
	"agentc/internal/agyproc"
	"agentc/internal/checkpoints"
	"agentc/internal/claude"
	"agentc/internal/codex"
	"agentc/internal/providers"
)

// SessionMeta is the persisted, client-visible state of a session.
type SessionMeta struct {
	ID             string             `json:"id"`
	Agent          string             `json:"agent,omitempty"` // agy (claude, codex planned)
	Cwd            string             `json:"cwd"`
	AddDirs        []string           `json:"addDirs,omitempty"`
	SkipPerms      bool               `json:"skipPermissions"`
	AutoAllowReads bool               `json:"autoAllowReads,omitempty"`
	Sandbox        bool               `json:"sandbox,omitempty"`
	SandboxMode    string             `json:"sandboxMode,omitempty"`
	ApprovalPolicy string             `json:"approvalPolicy,omitempty"`
	Provider       string             `json:"provider,omitempty"`
	AgentName      string             `json:"agentName,omitempty"`
	NoTelemetry    bool               `json:"disableTelemetry,omitempty"`
	ExtraArgs      []string           `json:"extraArgs,omitempty"`
	Title          string             `json:"title"`
	TitleLocked    bool               `json:"titleLocked,omitempty"`
	TitleAuto      bool               `json:"titleAuto,omitempty"` // the title is the first message cut short, until the agent's own title replaces it
	CreatedAt      int64              `json:"createdAt"`
	UpdatedAt      int64              `json:"updatedAt"`
	Models         *acp.Models        `json:"models,omitempty"`
	Modes          *acp.Modes         `json:"modes,omitempty"`
	ConfigOptions  []acp.ConfigOption `json:"configOptions,omitempty"`
	Commands       []acp.Command      `json:"commands,omitempty"`
	WantModel      string             `json:"wantModel,omitempty"`
	WantMode       string             `json:"wantMode,omitempty"`
	WantThought    string             `json:"wantThought,omitempty"`
	ContextUsed    int64              `json:"contextUsed"`
	ContextSize    int64              `json:"contextSize"`
	Usage          acp.Usage          `json:"usage"`
	Turns          int                `json:"turns"`
	ForkedFrom     string             `json:"forkedFrom,omitempty"`
	Origin         string             `json:"origin,omitempty"`
	Attention      string             `json:"attention,omitempty"`
	LastText       string             `json:"lastText,omitempty"`
	LastError      string             `json:"lastError,omitempty"`
	Queue          []QueuedPrompt     `json:"queue,omitempty"`
	Archived       bool               `json:"archived,omitempty"`
	Pinned         bool               `json:"pinned,omitempty"`
	NeedsReload    bool               `json:"needsReload,omitempty"`
	// Claude Code: resume at this entry next time (set by a rewind) and the
	// parent of a fork whose transcript Claude hasn't written yet.
	ResumeAt string `json:"resumeAt,omitempty"`
	ForkOf   string `json:"forkOf,omitempty"`
	// Claude 5-hour session limit tracking and persistent auto-resume state.
	AutoResumeEnabled bool   `json:"autoResumeEnabled,omitempty"`
	AutoResumeAt      int64  `json:"autoResumeAt,omitempty"`
	AutoResumePrompt  string `json:"autoResumePrompt,omitempty"`
	AutoResumePending string `json:"autoResumePending,omitempty"`
	AutoResumeReason  string `json:"autoResumeReason,omitempty"`
	RateLimitedUntil  int64  `json:"rateLimitedUntil,omitempty"`
	RateLimitType     string `json:"rateLimitType,omitempty"`
	LowPriorityOffer  bool   `json:"lowPriorityOffer,omitempty"`
	LastBlockedPrompt string `json:"lastBlockedPrompt,omitempty"`
	// Codex app-server backing rollout UUID ("-" when unmaterialized; "" defaults to ID)
	// and portable context handoff seed for unmaterialized synthetic forks.
	CodexThreadID string         `json:"codexThreadId,omitempty"`
	SeedHandoff   string         `json:"seedHandoff,omitempty"`
	Info          map[string]any `json:"info,omitempty"` // agent details (Claude: plan, version, output style)
	// Asides are side questions (/btw) asked about the conversation; kept
	// here, not in the transcript, because they aren't part of it.
	Asides []Aside `json:"asides,omitempty"`
	// Proposals are messages that holders of share links want to send and that
	// wait for the owner to send them on (see share.go).
	Proposals []Proposal `json:"proposals,omitempty"`
	// LastPrompt is when the user last sent the agent a message from here
	// (ms). It settles review requests made before it.
	LastPrompt int64 `json:"lastPrompt,omitempty"`
	// What ends with the agent's process (see Interruption). Held is what the
	// running agent holds now, kept in the saved file so that a crash or a
	// power cut can be reported; Interrupted is what an orderly stop of the
	// daemon cut off, for the next start to report; AgentNote is what the agent
	// is told about it, ahead of the user's next message.
	Held        *Interruption `json:"held,omitempty"`
	Interrupted *Interruption `json:"interrupted,omitempty"`
	AgentNote   string        `json:"agentNote,omitempty"`
	// T3 parity fields: projects, worktrees, inbox lifecycle, per-turn checkpoints, drafts.
	ProjectID    string                       `json:"projectId,omitempty"`
	WorktreePath string                       `json:"worktreePath,omitempty"`
	Branch       string                       `json:"branch,omitempty"`
	Settled      bool                         `json:"settled,omitempty"`
	GroupedUnder string                       `json:"groupedUnder,omitempty"`
	// Draft is the message the user is writing in this thread and has not
	// sent; Note is what they have written down about it for themselves. Both
	// are kept here so that every one of their devices shows the same (see
	// synced.go): the time of the last change (ms), and which app made it.
	Draft       string                       `json:"draft,omitempty"`
	DraftAt     int64                        `json:"draftAt,omitempty"`
	DraftBy     string                       `json:"draftBy,omitempty"`
	Note        string                       `json:"note,omitempty"`
	NoteAt      int64                        `json:"noteAt,omitempty"`
	NoteBy      string                       `json:"noteBy,omitempty"`
	Checkpoints []checkpoints.TurnCheckpoint `json:"checkpoints,omitempty"`
}

// QueuedPrompt is a message waiting for the current turn to end.
type QueuedPrompt struct {
	ItemID string             `json:"itemId"`
	Ref    string             `json:"ref,omitempty"`
	Blocks []acp.ContentBlock `json:"blocks"`
}

// Summary is the list-row view of a session.
type Summary struct {
	ID             string                      `json:"id"`
	Agent          string                      `json:"agent"`
	Title          string                      `json:"title"`
	Cwd            string                      `json:"cwd"`
	State          string                      `json:"state"`
	Live           bool                        `json:"live"`
	Known          bool                        `json:"known"`
	Attention      string                      `json:"attention,omitempty"`
	// Interrupted: work in this thread was cut off (by a restart, say) and its
	// agent has not been told yet. The user's next message tells it and clears this.
	Interrupted    bool                        `json:"interrupted,omitempty"`
	Pending        int                         `json:"pendingPermissions"`
	Queued         int                         `json:"queued"`
	Model          string                      `json:"model,omitempty"`
	ModelName      string                      `json:"modelName,omitempty"`
	Mode           string                      `json:"mode,omitempty"`
	Thought        string                      `json:"thought,omitempty"`
	SkipPerms      bool                        `json:"skipPermissions"`
	AutoAllowReads bool                        `json:"autoAllowReads,omitempty"`
	CreatedAt      int64                       `json:"createdAt"`
	UpdatedAt      int64                       `json:"updatedAt"`
	LastText       string                      `json:"lastText,omitempty"`
	ContextUsed    int64                       `json:"contextUsed"`
	ContextSize    int64                       `json:"contextSize"`
	Usage          acp.Usage                   `json:"usage"`
	Turns          int                         `json:"turns"`
	Archived       bool                        `json:"archived"`
	Pinned         bool                        `json:"pinned"`
	ForkedFrom     string                      `json:"forkedFrom,omitempty"`
	Origin         string                      `json:"origin,omitempty"`
	Error          string                      `json:"error,omitempty"`
	Pid            int                         `json:"pid,omitempty"`
	RSSKiB         int64                       `json:"rssKiB,omitempty"`
	Status         string                      `json:"status,omitempty"`     // transient agent status (e.g. compacting)
	Suggestion     string                      `json:"suggestion,omitempty"` // predicted next prompt (Claude)
	LiveElse       string                      `json:"liveElsewhere,omitempty"`
	TurnStart      int64                       `json:"turnStart,omitempty"` // when the running turn began (ms)
	ProjectID      string                      `json:"projectId,omitempty"`
	WorktreePath   string                      `json:"worktreePath,omitempty"`
	Branch         string                      `json:"branch,omitempty"`
	Settled        bool                        `json:"settled,omitempty"`
	GroupedUnder   string                      `json:"groupedUnder,omitempty"`
	Draft             string                      `json:"draft,omitempty"`
	DraftAt           int64                       `json:"draftAt,omitempty"`
	DraftBy           string                      `json:"draftBy,omitempty"`
	Note              string                      `json:"note,omitempty"`
	NoteAt            int64                       `json:"noteAt,omitempty"`
	NoteBy            string                      `json:"noteBy,omitempty"`
	LastCheckpoint    *checkpoints.TurnCheckpoint `json:"lastCheckpoint,omitempty"`
	AutoResumeEnabled bool                        `json:"autoResumeEnabled,omitempty"`
	AutoResumeAt      int64                       `json:"autoResumeAt,omitempty"`
	AutoResumePrompt  string                      `json:"autoResumePrompt,omitempty"`
	AutoResumePending string                      `json:"autoResumePending,omitempty"`
	AutoResumeReason  string                      `json:"autoResumeReason,omitempty"`
	RateLimitedUntil  int64                       `json:"rateLimitedUntil,omitempty"`
	RateLimitType     string                      `json:"rateLimitType,omitempty"`
	LowPriorityOffer  bool                        `json:"lowPriorityOffer,omitempty"`
	// Share links: how many lead to this session, how many connections are
	// open through them now, and how many messages of their holders wait for
	// the owner.
	Shares        int `json:"shares,omitempty"`
	Viewers       int `json:"viewers,omitempty"`
	ProposalCount int `json:"proposalCount,omitempty"`
	// Driver is the kind of agent the thread runs: "claude" for each Claude account (claude_accounts.go),
	// "agy", "codex", or "acp".
	Driver string `json:"driver,omitempty"`
	// Account is, for a thread of another Claude account than the default one, that account's name.
	Account string `json:"account,omitempty"`
}

// Detail is the full view sent when a client opens a session.
type Detail struct {
	Summary
	AddDirs       []string                     `json:"addDirs,omitempty"`
	Sandbox       bool                         `json:"sandbox,omitempty"`
	AgentName     string                       `json:"agentName,omitempty"`
	ExtraArgs     []string                     `json:"extraArgs,omitempty"`
	Models        *acp.Models                  `json:"models,omitempty"`
	Modes         *acp.Modes                   `json:"modes,omitempty"`
	ConfigOptions []acp.ConfigOption           `json:"configOptions,omitempty"`
	Commands      []acp.Command                `json:"commands,omitempty"`
	Info          map[string]any               `json:"info,omitempty"`
	ResumeAt      string                       `json:"resumeAt,omitempty"`
	Checkpoints   []checkpoints.TurnCheckpoint `json:"checkpoints,omitempty"`
	// Proposals are the messages of share links' holders that wait for the owner.
	Proposals []Proposal `json:"proposals,omitempty"`
}

type pendingPerm struct {
	rpcID    json.RawMessage
	conn     *acp.Conn
	itemID   string
	callID   string
	key      string // agent-side request key (Claude), for withdrawals
	kind     string // tool|question|plan
	toolKind string
	tool     string
	options      []acp.PermissionOption
	subagent     bool // asked by one of Claude's subagents, not by the turn itself
	bypassSafety bool // Claude tool safety prompt asked in bypassPermissions mode
}

// agentProc is a running agent backend: `agy acp` or the Claude Code adapter.
type agentProc interface {
	ACP() *acp.Conn
	Pid() int
	Alive() bool
	Exited() <-chan struct{}
	ExitErr() error
	Close(grace time.Duration)
	RSSKiB() int64
}

// Session is one agy conversation managed by the daemon.
type Session struct {
	m            *Manager
	emitMu       sync.Mutex // serializes flush/emit/Subscribe; lock order: emitMu -> mu -> h.mu -> c.mu
	mu           sync.Mutex
	meta         SessionMeta
	tr           *Transcript
	proc         agentProc
	procSince    int64 // when proc started (ms): what it holds is younger than this
	startWait    chan struct{}
	startErr     error
	closing      bool
	removed      bool
	inflight     int
	turnStart    time.Time
	perms        map[string]*pendingPerm
	permSeq      int
	pendingOps   []Op
	flushTimer   *time.Timer
	saveTimer    *time.Timer
	saveRunning  bool // a debounced save is in flight; scheduleSaveLocked coalesces into savePending
	savePending  bool // another change arrived while saveRunning was true
	lastActivity time.Time
	sentInFlight []string
	// Claude Code: background tasks/subagents, transient status, suggestion, auto-resume.
	tasks                 []claude.Task
	status                string
	suggestion            string
	autoResumeTimer       *time.Timer
	turnHitRateLimit      bool
	turnSawSyntheticError bool
	turnHadRealOutput     bool
	turnUserText          string
	replaying  bool        // replaying stored history: not new activity
	autoTurn   bool        // the agent is working on a turn it started itself
	agy        agyRunState // agy's run state from its agent state stream
	autoFrom   int         // transcript length when the agent started its own turn
	autoCancel          bool // the user stopped the agent's own turn
	stopGen             uint64 // counts Stop presses: a message whose send began before one is not sent
	liveElse            string // Claude Code's state in a process outside agentc, as last told to the apps
	stoppedBy           string // the name on the share link whose holder asked for the turn in progress to stop
	awaitAck            bool // a prompt went to agy, which hasn't produced output since
	deferredDone        bool // a turn ended with background tasks/subagents active; emit "done" once fully idle
	pendingTurnProgress bool // waiting for agy state stream IDLE update to classify turn as "done" vs "progress"
	saveMu     sync.Mutex  // serializes saves of this session
	// What the last stop of the daemon cut off here, for the announcement after a start.
	interruptedWhat string
	// Following a Claude transcript that another process (a terminal) writes:
	// the replayer, the last entry shown and the file's last seen stamp.
	follow      *claude.Replayer
	followLeaf  string
	followStamp int64
}

func newSession(m *Manager, meta SessionMeta) *Session {
	return &Session{m: m, meta: meta, tr: NewTranscript(), perms: map[string]*pendingPerm{}, lastActivity: time.Now()}
}

// ID returns the conversation id.
func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.ID
}

func (s *Session) stateLocked() string {
	switch {
	case s.startWait != nil:
		return "starting"
	case s.proc == nil:
		if s.meta.LastError != "" && s.meta.Turns == 0 && len(s.tr.Items) == 0 {
			return "error"
		}
		return "sleeping"
	case len(s.perms) > 0:
		return "waiting"
	case s.inflight > 0:
		return "running"
	default:
		return "idle"
	}
}

func (s *Session) summaryLocked() Summary {
	m := s.meta
	sum := Summary{
		ID: m.ID, Agent: firstNonEmpty(m.Agent, "agy"), Title: m.Title, Cwd: m.Cwd, State: s.stateLocked(), Live: s.proc != nil, Known: true,
		Attention: m.Attention, Pending: len(s.perms), Queued: len(m.Queue), SkipPerms: m.SkipPerms, AutoAllowReads: m.AutoAllowReads,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, LastText: m.LastText, ContextUsed: m.ContextUsed,
		ContextSize: m.ContextSize, Usage: m.Usage, Turns: m.Turns, Archived: m.Archived, Pinned: m.Pinned,
		ForkedFrom: m.ForkedFrom, Origin: m.Origin, Error: m.LastError, Status: s.status, Suggestion: s.suggestion,
		ProjectID: m.ProjectID, WorktreePath: m.WorktreePath, Branch: m.Branch, Settled: m.Settled,
		GroupedUnder: m.GroupedUnder,
		Draft: m.Draft, DraftAt: m.DraftAt, DraftBy: m.DraftBy, Note: m.Note, NoteAt: m.NoteAt, NoteBy: m.NoteBy,
		AutoResumeEnabled: m.AutoResumeEnabled, AutoResumeAt: m.AutoResumeAt,
		AutoResumePrompt: m.AutoResumePrompt, AutoResumePending: m.AutoResumePending,
		AutoResumeReason: m.AutoResumeReason, RateLimitedUntil: m.RateLimitedUntil,
		RateLimitType: m.RateLimitType, LowPriorityOffer: m.LowPriorityOffer,
		Interrupted: m.AgentNote != "",
	}
	sum.Driver = s.m.driverOf(sum.Agent)
	if sum.Driver == "claude" && sum.Agent != "claude" {
		sum.Account = s.m.claudeAccount(sum.Agent).Name
	}
	if len(m.Checkpoints) > 0 {
		cp := m.Checkpoints[len(m.Checkpoints)-1]
		// Per-file checkpoint lists can be hundreds of KB on busy repos; summaries
		// (hello, sessions.list, session.changed) only need totals, while Detail
		// keeps the full file list for the opened thread.
		cp.Files = nil
		sum.LastCheckpoint = &cp
	}
	if s.inflight > 0 && !s.turnStart.IsZero() {
		sum.TurnStart = s.turnStart.UnixMilli()
	}
	if len(s.perms) > 0 {
		sum.Attention = "permission"
		for _, p := range s.perms {
			if p.kind == "question" || p.kind == "plan" {
				sum.Attention = p.kind
			}
		}
	}
	if m.Models != nil {
		sum.Model = m.Models.CurrentModelID
		for _, md := range m.Models.AvailableModels {
			if md.ModelID == m.Models.CurrentModelID {
				sum.ModelName = md.Name
			}
		}
	}
	if sum.Model == "" && m.WantModel != "" {
		sum.Model = m.WantModel
	}
	if m.Modes != nil {
		sum.Mode = m.Modes.CurrentModeID
	}
	for _, o := range m.ConfigOptions {
		if o.ID == "thought_level" {
			sum.Thought = o.CurrentValue
		}
	}
	if s.proc != nil {
		sum.Pid = s.proc.Pid()
	} else if s.m.isClaudeAgent(m.Agent) {
		if ls, ok := s.m.claudeLiveCached()[m.ID]; ok {
			sum.LiveElse = firstNonEmpty(ls.Status, "running")
		}
	}
	sum.ProposalCount = len(m.Proposals)
	if s.m != nil {
		sum.Shares = s.m.Shares.Count(m.ID)
		if s.m.hub != nil {
			sum.Viewers = s.m.hub.GuestCount(m.ID, "")
		}
	}
	return sum
}

// Summary returns the list view.
func (s *Session) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summaryLocked()
}

func (s *Session) detailLocked() Detail {
	return Detail{Summary: s.summaryLocked(), AddDirs: s.meta.AddDirs, Sandbox: s.meta.Sandbox, AgentName: s.meta.AgentName, ExtraArgs: s.meta.ExtraArgs,
		Models: s.meta.Models, Modes: s.meta.Modes,
		ConfigOptions: s.meta.ConfigOptions, Commands: s.meta.Commands, Info: s.meta.Info, ResumeAt: s.meta.ResumeAt, Checkpoints: append([]checkpoints.TurnCheckpoint(nil), s.meta.Checkpoints...),
		Proposals: append([]Proposal(nil), s.meta.Proposals...)}
}

// ---- op streaming ----

func (s *Session) stopTimers() {
	s.mu.Lock()
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	s.savePending = false
	if s.autoResumeTimer != nil {
		s.autoResumeTimer.Stop()
		s.autoResumeTimer = nil
	}
	s.mu.Unlock()
}

func (s *Session) queueOpsLocked(ops ...Op) {
	for _, op := range ops {
		if op.Op == "" {
			continue
		}
		s.pendingOps = append(s.pendingOps, op)
	}
	if len(s.pendingOps) > 0 && s.flushTimer == nil && !s.removed && s.m != nil && !s.m.isStopped() {
		s.flushTimer = time.AfterFunc(60*time.Millisecond, s.flush)
	}
	s.scheduleSaveLocked()
}

func (s *Session) flush() {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	s.flushLockedEmit()
}

// flushLockedEmit requires s.emitMu held and s.mu NOT held.
func (s *Session) flushLockedEmit() {
	s.mu.Lock()
	ops := s.pendingOps
	s.pendingOps = nil
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	id := s.meta.ID
	removed := s.removed
	s.mu.Unlock()
	if len(ops) == 0 || removed || s.m == nil || s.m.isStopped() || s.m.hub == nil {
		return
	}
	s.sendOps(id, ops)
}

// sendOps sends ops to the session's subscribers; one that follows only the latest part of the thread gets a
// reset with the latest items only.
func (s *Session) sendOps(id string, ops []Op) {
	full := TransportOps(coalesce(ops))
	var windowed func(int) any
	if hasReset(full) {
		windowed = func(n int) any { return map[string]any{"id": id, "ops": WindowOps(full, n)} }
	}
	s.m.hub.ToSubscribersWindowed(id, "session.ops", map[string]any{"id": id, "ops": full}, windowed)
}

func coalesce(ops []Op) []Op {
	out := make([]Op, 0, len(ops))
	for _, op := range ops {
		if n := len(out); n > 0 && op.Op == "append" && out[n-1].Op == "append" && out[n-1].ID == op.ID {
			out[n-1].Text += op.Text
			out[n-1].Seq = op.Seq
			continue
		}
		out = append(out, op)
	}
	return out
}

// Subscribe attaches a client and sends it a snapshot or a delta since seq.
func (s *Session) Subscribe(c *Client, since int64) { s.SubscribeWindow(c, since, 0) }

// SubscribeWindow is Subscribe for a client that follows only the latest tail items of the thread (tail > 0;
// see WindowBytes): its snapshot holds those and says how many come before them ("older"), which it fetches
// with ItemsBefore when it wants them.
func (s *Session) SubscribeWindow(c *Client, since int64, tail int) {
	s.mu.Lock()
	claudeIdle := s.isClaude() && s.proc == nil && s.startWait == nil
	s.mu.Unlock()
	if claudeIdle && s.claudeStale() {
		// The conversation went on in a Claude Code terminal: show it.
		if err := s.replayClaude(); err != nil {
			log.Printf("session %s: refresh: %v", s.ID(), err)
		}
	}
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	s.mu.Lock()
	// Deliver anything already pending to existing subscribers first.
	pending := s.pendingOps
	s.pendingOps = nil
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	id := s.meta.ID
	if len(pending) > 0 && !s.removed && s.m != nil && !s.m.isStopped() && s.m.hub != nil {
		s.sendOps(id, pending)
	}
	c.Subscribe(id, true)
	c.SetWindow(id, tail)
	detail := s.detailLocked()
	if since > 0 {
		if ops, ok := s.tr.OpsSince(since); ok {
			out := TransportOps(coalesce(ops))
			if tail > 0 {
				out = WindowOps(out, tail)
			}
			c.Event("session.delta", map[string]any{"id": id, "session": detail, "seq": s.tr.Seq, "ops": out})
			s.mu.Unlock()
			return
		}
	}
	if tail > 0 {
		items, older := TailWindow(s.tr.Items, tail)
		c.Event("session.snapshot", map[string]any{"id": id, "session": detail, "seq": s.tr.Seq, "items": items, "older": older})
	} else {
		c.Event("session.snapshot", map[string]any{"id": id, "session": detail, "seq": s.tr.Seq, "items": s.tr.TransportItems()})
	}
	s.mu.Unlock()
}

// ItemsBefore returns, ready to send, up to limit items (and no more than fit in about WindowBytes) that come
// just before the item with id before, and how many items come before those.
func (s *Session) ItemsBefore(before string, limit int) ([]*Item, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	end, ok := s.tr.index[before]
	if !ok || end >= len(s.tr.Items) || s.tr.Items[end].ID != before {
		return nil, 0, errors.New("that message is no longer in the thread: open the thread again")
	}
	items, older := windowBefore(s.tr.Items, end, limit)
	return items, older, nil
}

// FullItem returns an untruncated item.
func (s *Session) FullItem(id string) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it := s.tr.Get(id); it != nil {
		return cloneItem(it)
	}
	return nil
}

// saveDebounce is how long debounced session saves wait before writing. A variable for tests.
var saveDebounce = 1500 * time.Millisecond

func (s *Session) scheduleSaveLocked() {
	if s.removed || s.m == nil || s.m.isStopped() {
		return
	}
	if s.saveRunning {
		s.savePending = true
		return
	}
	if s.saveTimer != nil {
		return
	}
	s.saveTimer = time.AfterFunc(saveDebounce, func() {
		s.mu.Lock()
		s.saveTimer = nil
		if s.removed || s.m == nil || s.m.isStopped() {
			s.mu.Unlock()
			return
		}
		if s.saveRunning {
			s.savePending = true
			s.mu.Unlock()
			return
		}
		s.saveRunning = true
		s.savePending = false
		s.mu.Unlock()

		s.m.saveSession(s)

		s.mu.Lock()
		s.saveRunning = false
		again := s.savePending
		s.savePending = false
		if again {
			s.scheduleSaveLocked()
		}
		s.mu.Unlock()
	})
}

// emit flushes pending transcript ops, then broadcasts the summary, so clients
// always see the transcript before the state change it explains.
func (s *Session) emit() {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	s.flushLockedEmit()
	s.m.emitSummary(s)
}

// ---- ACP handler ----

type procHandler struct{ s *Session }

func (h procHandler) HandleNotification(method string, params json.RawMessage) {
	if method != "session/update" {
		h.s.onExtension(method, params)
		return
	}
	var n acp.SessionNotification
	if err := json.Unmarshal(params, &n); err != nil {
		return
	}
	h.s.onUpdate(n.Update)
}

func (h procHandler) HandleRequest(c *acp.Conn, id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "session/request_permission":
		h.s.onPermission(c, id, params)
	default:
		_ = c.ReplyError(id, -32601, "method not supported by agentc: "+method)
	}
}

func textOf(raw json.RawMessage) (acp.ContentBlock, bool) {
	var u struct {
		Content acp.ContentBlock `json:"content"`
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return acp.ContentBlock{}, false
	}
	return u.Content, true
}

func (s *Session) onUpdate(raw json.RawMessage) {
	var h acp.UpdateHeader
	if err := json.Unmarshal(raw, &h); err != nil {
		return
	}
	emit := false
	s.mu.Lock()
	content := true
	switch h.SessionUpdate {
	case "user_message_chunk":
		if b, ok := textOf(raw); ok {
			ref, ts := updateMeta(raw)
			s.queueOpsLocked(s.tr.UserChunkRef(b, s.blockForLocked, ref, ts)...)
		}
	case "agent_message_chunk", "agent_thought_chunk":
		s.ackSentLocked()
		kind := "agent"
		if h.SessionUpdate == "agent_thought_chunk" {
			kind = "thought"
		}
		if b, ok := textOf(raw); ok {
			if !s.replaying && !s.turnSawSyntheticError && (strings.TrimSpace(b.Text) != "" || b.Type != "text") {
				s.turnHadRealOutput = true
			}
			if b.Type == "text" || b.Type == "" {
				s.queueOpsLocked(s.tr.TextChunk(kind, b.Text)...)
			} else if blk := s.blockForLocked(b); blk != nil {
				s.tr.closeText()
				it := &Item{ID: s.tr.newID("a"), Kind: kind, Ts: now(), Blocks: []Block{*blk}}
				s.queueOpsLocked(s.tr.add(it))
			}
		}
	case "tool_call", "tool_call_update":
		s.ackSentLocked()
		if !s.replaying {
			s.turnHadRealOutput = true
		}
		ops, _ := s.tr.ToolCall(raw, h.SessionUpdate == "tool_call")
		s.queueOpsLocked(ops...)
	case "plan":
		s.ackSentLocked()
		var p struct {
			Entries json.RawMessage `json:"entries"`
		}
		if json.Unmarshal(raw, &p) == nil {
			s.queueOpsLocked(s.tr.PlanUpdate(p.Entries)...)
		}
	case "available_commands_update":
		var u struct {
			AvailableCommands []acp.Command `json:"availableCommands"`
		}
		if json.Unmarshal(raw, &u) == nil {
			s.meta.Commands = u.AvailableCommands
			s.configChangedLocked()
		}
		content = false
	case "current_mode_update":
		var u struct {
			CurrentModeID string `json:"currentModeId"`
		}
		if json.Unmarshal(raw, &u) == nil {
			if s.meta.Modes == nil {
				s.meta.Modes = &acp.Modes{}
			}
			s.meta.Modes.CurrentModeID = u.CurrentModeID
			// Keep the mode a restarted process gets in step with changes the
			// agent made itself (e.g. leaving plan mode after approval).
			if s.meta.WantMode != "" || s.isClaude() || s.isCodex() {
				s.meta.WantMode = u.CurrentModeID
			}
			s.configChangedLocked()
			emit = true
		}
		content = false
	case "config_option_update":
		var u struct {
			ConfigOptions []acp.ConfigOption `json:"configOptions"`
		}
		if json.Unmarshal(raw, &u) == nil {
			s.meta.ConfigOptions = u.ConfigOptions
			s.syncFromConfigLocked()
			s.configChangedLocked()
			emit = true
		}
		content = false
	case "usage_update":
		var u struct {
			Used int64 `json:"used"`
			Size int64 `json:"size"`
		}
		if json.Unmarshal(raw, &u) == nil {
			s.meta.ContextUsed = u.Used
			if u.Size > 0 || !s.isClaude() {
				s.meta.ContextSize = u.Size
			} else if s.meta.ContextSize == 0 {
				// Claude says its model's window with its first result; until
				// then the window known from before, else its usual one.
				s.meta.ContextSize = 200000
			}
			s.m.hub.ToSubscribers(s.meta.ID, "session.usage", map[string]any{"id": s.meta.ID, "used": u.Used, "size": s.meta.ContextSize})
		}
		content = false
	case "session_info_update":
		var u struct {
			Title *string `json:"title"`
		}
		if json.Unmarshal(raw, &u) == nil && u.Title != nil && *u.Title != "" && !s.meta.TitleLocked {
			s.meta.Title, s.meta.TitleAuto = *u.Title, false
			emit = true
		}
		content = false
	default:
		content = false
	}
	if content && !s.replaying {
		s.meta.UpdatedAt = now()
		s.lastActivity = time.Now()
	}
	s.mu.Unlock()
	if emit {
		s.emit()
	}
}

// syncFromConfigLocked keeps Models.CurrentModelID aligned with config options.
func (s *Session) syncFromConfigLocked() {
	var base, thought string
	for _, o := range s.meta.ConfigOptions {
		switch o.ID {
		case "model":
			base = o.CurrentValue
		case "thought_level":
			thought = o.CurrentValue
		}
	}
	if s.meta.Models == nil || base == "" {
		return
	}
	cand := base
	if thought != "" {
		cand = base + "-" + thought
	}
	for _, md := range s.meta.Models.AvailableModels {
		if md.ModelID == cand {
			s.meta.Models.CurrentModelID = cand
			return
		}
	}
	for _, md := range s.meta.Models.AvailableModels {
		if md.ModelID == base {
			s.meta.Models.CurrentModelID = base
			return
		}
	}
	s.ensureAvailableModelLocked(base)
}

func (s *Session) configChangedLocked() {
	id := s.meta.ID
	d := s.detailLocked()
	s.m.hub.ToSubscribers(id, "session.config", map[string]any{"id": id, "session": d})
	s.scheduleSaveLocked()
}

// blockForLocked converts an ACP content block to a transcript block, storing
// inline media as attachments.
func (s *Session) blockForLocked(b acp.ContentBlock) *Block {
	switch b.Type {
	case "image", "audio":
		blk := &Block{Type: b.Type, Mime: b.MimeType, URI: b.URI}
		if b.Data != "" {
			if name, err := s.m.saveAttachment(s.meta.ID, b.MimeType, b.Data); err == nil {
				blk.URI = "att:" + s.meta.ID + "/" + name
				blk.Name = name
			}
		}
		return blk
	case "resource_link":
		name := b.Name
		if name == "" {
			name = filepath.Base(strings.TrimPrefix(b.URI, "file://"))
		}
		return &Block{Type: "link", URI: b.URI, Name: name, Mime: b.MimeType}
	case "resource":
		var r struct {
			URI      string `json:"uri"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
		}
		_ = json.Unmarshal(b.Resource, &r)
		txt := r.Text
		if len(txt) > 4000 {
			txt = txt[:4000] + "…"
		}
		return &Block{Type: "resource", URI: r.URI, Text: txt, Mime: r.MimeType, Name: filepath.Base(strings.TrimPrefix(r.URI, "file://"))}
	}
	return nil
}

// ---- permissions ----

func (s *Session) onPermission(c *acp.Conn, id json.RawMessage, params json.RawMessage) {
	var req acp.PermissionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		_ = c.ReplyError(id, -32602, "bad params")
		return
	}
	var tc struct {
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Kind       string          `json:"kind"`
		RawInput   json.RawMessage `json:"rawInput"`
	}
	_ = json.Unmarshal(req.ToolCall, &tc)
	var pm struct {
		Meta struct {
			Agentc struct {
				Key         string `json:"key"`
				Kind        string `json:"kind"`
				Tool        string `json:"tool"`
				Reason      string `json:"reason"`
				BlockedPath  string `json:"blockedPath"`
				Subagent     bool   `json:"subagent"`
				BypassSafety bool   `json:"bypassSafety"`
				// Refuse it when no one answers in this time (Claude in bypassPermissions mode).
				AutoDenyAfterMs int64 `json:"autoDenyAfterMs"`
			} `json:"agentc"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(params, &pm)
	am := pm.Meta.Agentc
	s.mu.Lock()
	if len(req.ToolCall) > 0 {
		ops, _ := s.tr.ToolCall(req.ToolCall, false)
		s.queueOpsLocked(ops...)
	}
	s.permSeq++
	reqID := fmt.Sprintf("r%d", s.permSeq)
	p := &Perm{ReqID: reqID, CallID: tc.ToolCallID, Title: tc.Title, ToolKind: tc.Kind, Options: req.Options,
		Tool: am.Tool, Kind: am.Kind, Reason: am.Reason, BlockedPath: am.BlockedPath, Subagent: am.Subagent}
	if am.Kind == "question" || am.Kind == "plan" {
		p.Input = tc.RawInput
	}
	autoApprove := (isAgyReadPermission(s.meta.Agent, tc.Kind, am.Tool, am.Kind) && (s.meta.AutoAllowReads || (s.m != nil && s.m.AgyAutoAllowReads()))) ||
		(am.BypassSafety && am.Kind == "tool" && s.m != nil && s.m.ClaudeAutoApproveSafety())
	if autoApprove {
		if optID := firstAllowOptionID(req.Options); optID != "" {
			_, addOp := s.tr.AddPerm(p)
			s.queueOpsLocked(addOp)
			if resOp, ok := s.tr.ResolvePerm(reqID, "resolved", optID); ok {
				s.queueOpsLocked(resOp)
			}
			s.mu.Unlock()
			_ = c.Reply(id, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optID}})
			s.emit()
			return
		}
	}
	it, op := s.tr.AddPerm(p)
	s.queueOpsLocked(op)
	s.perms[reqID] = &pendingPerm{
		rpcID: id, conn: c, itemID: it.ID, callID: tc.ToolCallID,
		key: am.Key, kind: firstNonEmpty(am.Kind, "tool"),
		toolKind: tc.Kind, tool: am.Tool, options: req.Options, subagent: am.Subagent, bypassSafety: am.BypassSafety,
	}
	if am.AutoDenyAfterMs > 0 && firstRejectOptionID(req.Options) != "" {
		wait := time.Duration(am.AutoDenyAfterMs) * time.Millisecond
		time.AfterFunc(wait, func() { s.refuseUnanswered(reqID, wait) })
	}
	title := s.meta.Title
	sid := s.meta.ID
	label := s.agentLabelLocked()
	s.mu.Unlock()
	s.emit()
	what := firstNonEmpty(tc.Title, "Tool call")
	if tc.Kind == "execute" {
		// The title is only the command's first line; a notification can be
		// answered without opening the chat, so it carries the whole command.
		if cmd := commandText(tc.RawInput); cmd != "" {
			what = clipRunes(cmd, 1500)
		}
	}
	n := Notification{SessionID: sid, Kind: "permission", Title: label + " needs your permission", Body: what + " — " + title,
		ReqID: reqID, Options: req.Options}
	switch am.Kind {
	case "question":
		n.Kind, n.Title, n.Body, n.Options = "question", label+" has a question", firstNonEmpty(questionText(tc.RawInput), tc.Title)+" — "+title, nil
	case "plan":
		n.Kind, n.Title, n.Body = "plan", "Plan ready for review", title
	}
	s.m.notify(n)
}

// commandText returns the command line of a shell tool's input: Claude's Bash
// uses "command", agy's run_command "CommandLine".
func commandText(raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, k := range []string{"command", "CommandLine", "cmd"} {
		if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// clipRunes shortens s to at most n runes, marking the cut with "…".
func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// questionText returns the first question of an AskUserQuestion input.
func questionText(raw json.RawMessage) string {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &in) == nil && len(in.Questions) > 0 {
		return in.Questions[0].Question
	}
	return ""
}

// updateMeta reads agentc's _meta on a session update (message uuid, time).
func updateMeta(raw json.RawMessage) (string, int64) {
	var u struct {
		Meta struct {
			Agentc struct {
				UUID string `json:"uuid"`
				Ts   int64  `json:"ts"`
			} `json:"agentc"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(raw, &u)
	return u.Meta.Agentc.UUID, u.Meta.Agentc.Ts
}

// isClaude: the thread runs Claude Code, with the default account or another one (claude_accounts.go).
func (s *Session) isClaude() bool { return s.m.isClaudeAgent(s.meta.Agent) }

func (s *Session) agentLabelLocked() string {
	switch s.meta.Agent {
	case "claude":
		return "Claude"
	case "", "agy":
		return "agy"
	case "codex":
		return "Codex"
	default:
		if s.m.isClaudeAgent(s.meta.Agent) { // another Claude account
			return "Claude (" + s.m.claudeAccount(s.meta.Agent).Name + ")"
		}
		if pc, ok := s.m.providerConfig(s.meta.Agent); ok && pc.Name != "" {
			return pc.Name
		}
		return s.meta.Agent
	}
}

// PermAnswer carries what a choice can't: answers to questions and the
// comment given with a denial or plan feedback (Claude Code).
type PermAnswer struct {
	Answers map[string]any `json:"answers,omitempty"`
	Message string         `json:"message,omitempty"`
}

func isAgyReadPermission(agent, toolKind, toolName, agentcKind string) bool {
	if agent != "" && agent != "agy" {
		return false
	}
	if agentcKind == "question" || agentcKind == "plan" {
		return false
	}
	k := strings.ToLower(strings.TrimSpace(toolKind))
	if k == "read" || k == "search" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read_file", "view_file", "list_dir", "grep_search", "find_by_name":
		return true
	}
	return false
}

func firstAllowOptionID(opts []acp.PermissionOption) string {
	for _, o := range opts {
		if o.Kind == "allow_always" && o.OptionID != "" {
			return o.OptionID
		}
	}
	for _, o := range opts {
		if strings.HasPrefix(o.Kind, "allow") && o.OptionID != "" {
			return o.OptionID
		}
	}
	return ""
}

// firstRejectOptionID is the one-time refusal among opts, if there is one.
func firstRejectOptionID(opts []acp.PermissionOption) string {
	for _, o := range opts {
		if o.Kind == "reject_once" && o.OptionID != "" {
			return o.OptionID
		}
	}
	return ""
}

// refuseUnanswered refuses a prompt that is still waiting after the time its
// agent gave for it, so a turn no one is watching goes on: Claude is told the
// call was refused because no one answered, and the thread shows it.
func (s *Session) refuseUnanswered(reqID string, waited time.Duration) {
	s.mu.Lock()
	p := s.perms[reqID]
	optID := ""
	if p != nil {
		optID = firstRejectOptionID(p.options)
	}
	if optID == "" {
		s.mu.Unlock()
		return
	}
	delete(s.perms, reqID)
	note := map[string]any{"unanswered": true, "afterMs": waited.Milliseconds()}
	if op, ok := s.tr.ResolvePerm(reqID, "resolved", optID); ok {
		if it := s.tr.Get(p.itemID); it != nil && it.Perm != nil {
			if b, err := json.Marshal(note); err == nil {
				it.Perm.Answer = b
				op = s.tr.set(it)
			}
		}
		s.queueOpsLocked(op)
	}
	sid := s.meta.ID
	s.mu.Unlock()
	log.Printf("session %s: refused %s (%s): no answer in %s", sid, firstNonEmpty(p.tool, p.toolKind, "a tool"), reqID, waited)
	_ = p.conn.Reply(p.rpcID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optID, "_meta": note}})
	s.emit()
}

// SetAutoAllowReads updates per-session read auto-approval for agy and resolves any waiting read prompts when enabled.
func (s *Session) SetAutoAllowReads(v bool) {
	s.mu.Lock()
	s.meta.AutoAllowReads = v
	s.scheduleSaveLocked()
	s.mu.Unlock()
	if v {
		s.AutoResolvePendingReads()
	}
	s.emit()
}

// AutoResolvePendingReads immediately approves any pending agy read/search permission requests on this session.
func (s *Session) AutoResolvePendingReads() int {
	type toReply struct {
		p     *pendingPerm
		optID string
	}
	var replies []toReply
	s.mu.Lock()
	for reqID, p := range s.perms {
		if !isAgyReadPermission(s.meta.Agent, p.toolKind, p.tool, p.kind) {
			continue
		}
		optID := firstAllowOptionID(p.options)
		if optID == "" {
			continue
		}
		delete(s.perms, reqID)
		if op, ok := s.tr.ResolvePerm(reqID, "resolved", optID); ok {
			s.queueOpsLocked(op)
		}
		replies = append(replies, toReply{p: p, optID: optID})
	}
	s.mu.Unlock()
	for _, r := range replies {
		if r.p.conn != nil {
			_ = r.p.conn.Reply(r.p.rpcID, map[string]any{
				"outcome": map[string]any{"outcome": "selected", "optionId": r.optID},
			})
		}
	}
	if len(replies) > 0 {
		s.emit()
	}
	return len(replies)
}

// AutoResolvePendingSafety immediately approves any pending Claude bypass-mode safety prompts on this session.
func (s *Session) AutoResolvePendingSafety() int {
	type toReply struct {
		p     *pendingPerm
		optID string
	}
	var replies []toReply
	s.mu.Lock()
	for reqID, p := range s.perms {
		if !p.bypassSafety || p.kind != "tool" {
			continue
		}
		optID := firstAllowOptionID(p.options)
		if optID == "" {
			continue
		}
		delete(s.perms, reqID)
		if op, ok := s.tr.ResolvePerm(reqID, "resolved", optID); ok {
			s.queueOpsLocked(op)
		}
		replies = append(replies, toReply{p: p, optID: optID})
	}
	s.mu.Unlock()
	for _, r := range replies {
		if r.p.conn != nil {
			_ = r.p.conn.Reply(r.p.rpcID, map[string]any{
				"outcome": map[string]any{"outcome": "selected", "optionId": r.optID},
			})
		}
	}
	if len(replies) > 0 {
		s.emit()
	}
	return len(replies)
}

// RespondPermission answers a pending permission request.
func (s *Session) RespondPermission(reqID, optionID string) error {
	return s.RespondPermissionWith(reqID, optionID, nil)
}

// RespondPermissionWith answers a permission request with extra data.
func (s *Session) RespondPermissionWith(reqID, optionID string, ans *PermAnswer) error {
	s.mu.Lock()
	p := s.perms[reqID]
	if p == nil {
		s.mu.Unlock()
		return errors.New("permission request is no longer pending")
	}
	delete(s.perms, reqID)
	state, chosen := "resolved", optionID
	var result any
	if optionID == "" || optionID == "__cancel" {
		state, chosen = "cancelled", ""
		result = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	} else {
		out := map[string]any{"outcome": "selected", "optionId": optionID}
		if ans != nil && (len(ans.Answers) > 0 || ans.Message != "") {
			out["_meta"] = ans
		}
		result = map[string]any{"outcome": out}
	}
	if op, ok := s.tr.ResolvePerm(reqID, state, chosen); ok {
		if it := s.tr.Get(p.itemID); it != nil && it.Perm != nil && ans != nil {
			if b, err := json.Marshal(ans); err == nil && string(b) != "{}" {
				it.Perm.Answer = b
				op = s.tr.set(it)
			}
		}
		s.queueOpsLocked(op)
	}
	s.mu.Unlock()
	err := p.conn.Reply(p.rpcID, result)
	s.emit()
	return err
}

func (s *Session) cancelPermsLocked() []*pendingPerm {
	var out []*pendingPerm
	for id, p := range s.perms {
		if op, ok := s.tr.ResolvePerm(id, "cancelled", ""); ok {
			s.queueOpsLocked(op)
		}
		out = append(out, p)
		delete(s.perms, id)
	}
	return out
}

// cancelTurnPermsLocked cancels what the turn that ended asked, at its end. A
// question from one of Claude's background subagents stays: the subagent goes
// on after the turn and still waits for the answer (Claude withdraws a
// request it no longer needs itself).
func (s *Session) cancelTurnPermsLocked() []*pendingPerm {
	if !s.isClaude() {
		return s.cancelPermsLocked()
	}
	var out []*pendingPerm
	for id, p := range s.perms {
		if p.subagent {
			continue
		}
		if op, ok := s.tr.ResolvePerm(id, "cancelled", ""); ok {
			s.queueOpsLocked(op)
		}
		out = append(out, p)
		delete(s.perms, id)
	}
	return out
}

func replyCancelled(ps []*pendingPerm) {
	for _, p := range ps {
		_ = p.conn.Reply(p.rpcID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
	}
}

// ---- process lifecycle ----

func (s *Session) ensureLive(ctx context.Context, mode string) error {
	s.mu.Lock()
	if s.proc != nil && s.proc.Alive() {
		s.mu.Unlock()
		return nil
	}
	if s.startWait != nil {
		ch := s.startWait
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.mu.Lock()
		err := s.startErr
		s.mu.Unlock()
		return err
	}
	if mode == "" {
		mode = "resume"
		// A Claude thread that has its items resumes: start() replays it
		// from Claude's transcript only if that has prompts this copy lacks
		// (claudeStale). NeedsReload alone also follows Claude's own writes
		// to the file (a rename), and a replay drops what only agentc keeps
		// (turn markers, answered cards, notices).
		if len(s.tr.Items) == 0 || (s.meta.NeedsReload && !s.isClaude()) {
			mode = "load"
		}
	}
	s.startWait = make(chan struct{})
	s.closing = false
	s.mu.Unlock()
	s.emit()
	err := s.start(ctx, mode)
	s.mu.Lock()
	close(s.startWait)
	s.startWait = nil
	s.startErr = err
	if err != nil {
		s.meta.LastError = err.Error()
	} else {
		s.meta.LastError = ""
	}
	s.mu.Unlock()
	s.emit()
	s.m.saveSession(s)
	if err == nil {
		s.sendQueuedIfIdle()
	}
	return err
}

func (s *Session) start(ctx context.Context, mode string) error {
	s.mu.Lock()
	cwd, addDirs, skip, id := s.meta.Cwd, s.meta.AddDirs, s.meta.SkipPerms, s.meta.ID
	sandbox, agentName, noTel, extra := s.meta.Sandbox, s.meta.AgentName, s.meta.NoTelemetry, s.meta.ExtraArgs
	isClaude := s.isClaude()
	isAgy := s.isAgy()
	isCodex := s.isCodex()
	isGenericACP := !isClaude && !isAgy && !isCodex
	agentID := firstNonEmpty(s.meta.Agent, "agy")
	wantModel, wantMode, wantThought := s.meta.WantModel, s.meta.WantMode, s.meta.WantThought
	resumeAt, forkOf := s.meta.ResumeAt, s.meta.ForkOf
	codexTID := ""
	if isCodex || isGenericACP {
		codexTID = s.codexThreadIDLocked()
		if codexTID == "" {
			mode = "new"
			s.meta.NeedsReload = false
		}
	}
	s.mu.Unlock()
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return fmt.Errorf("working directory %q is not available", cwd)
	}
	var p agentProc
	switch {
	case isClaude:
		if mode == "load" || (mode == "resume" && s.claudeStale()) {
			if err := s.replayClaude(); err != nil {
				log.Printf("session %s: replay: %v", id, err)
			}
			mode = "resume"
		}
		if mode == "resume" && forkOf == "" && !s.m.claudeTranscriptExists(id, cwd) {
			mode = "new"
		}
		if forkOf != "" && s.m.claudeTranscriptExists(id, cwd) {
			forkOf = ""
		}
		if live := s.m.claudeLiveElsewhere(id); live != nil {
			return fmt.Errorf("this conversation is open in another Claude Code process (pid %d, %s); close it there or fork it to continue here", live.Pid, firstNonEmpty(live.Status, "running"))
		}
		if resumeAt != "" && s.m.claudeResumePointGone(id, forkOf, cwd, resumeAt) {
			// Rewound to a message Claude has since compacted away: it would end at once on every start
			// ("No message found with message.uuid"). It continues from its latest message instead.
			resumeAt = ""
			s.mu.Lock()
			s.meta.ResumeAt = ""
			s.queueOpsLocked(s.tr.AddNotice("info", "Claude had compacted this conversation after the message it was rewound to, so it can't go back there; it continues from its latest message."))
			s.scheduleSaveLocked()
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.follow = nil
		s.mu.Unlock()
		// The thread's account: its executable, its folder and its own login (claude_accounts.go).
		bin := s.m.claudeBinOf(agentID)
		env := s.m.claudeEnvOf(agentID)
		p = claude.Start(claude.Options{Bin: bin, Env: env, HomeDir: s.m.cfg.HomeDir,
			LogDir: filepath.Join(s.m.cfg.StateDir, "logs"), SkipPermissions: skip, AddDirs: addDirs,
			Model: wantModel, Effort: wantThought, Mode: wantMode, AgentName: agentName, ExtraArgs: extra,
			ResumeAt: resumeAt, ForkFrom: forkOf, Handler: procHandler{s: s}})
	case isAgy:
		ap, err := agyproc.Start(ctx, agyproc.Options{
			AgyPath: s.m.agyBin(), Cwd: cwd, SkipPermissions: skip, AddDirs: addDirs,
			Sandbox: sandbox, AgentName: agentName, NoTelemetry: noTel, ExtraArgs: extra,
			LogDir: filepath.Join(s.m.cfg.StateDir, "logs"), Env: s.m.AgyProcessEnv(), Handler: procHandler{s: s},
		})
		if err != nil {
			return err
		}
		p = ap
	case isCodex:
		cp, err := s.m.startCodexAgent(s)
		if err != nil {
			return err
		}
		p = cp
	default:
		pc, ok := s.m.providerConfig(agentID)
		if !ok || pc.Command == "" {
			return fmt.Errorf("provider %q is not configured", agentID)
		}
		args := append([]string(nil), pc.Args...)
		args = append(args, extra...)
		gp, err := acpproc.Start(ctx, acpproc.Options{
			Command: pc.Command, Args: args, Cwd: cwd,
			LogDir: filepath.Join(s.m.cfg.StateDir, "logs"), LogPrefix: "acp-" + agentID,
			Env: providers.MergeEnv(s.m.agyEnv(), pc.Env), Handler: procHandler{s: s},
		})
		if err != nil {
			return err
		}
		p = gp
	}
	conn := p.ACP()
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var setup acp.SessionSetup
	var err error
	remoteID := id
	if isCodex || isGenericACP {
		remoteID = codexTID
	}
	switch mode {
	case "new":
		params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
		if isClaude && id != "" {
			params["sessionId"] = id
		}
		err = conn.Call(cctx, "session/new", params, &setup)
	case "resume":
		err = conn.Call(cctx, "session/resume", map[string]any{"sessionId": remoteID, "cwd": cwd, "mcpServers": []any{}}, &setup)
		if err != nil && !isClaude {
			log.Printf("session %s: resume failed (%v); loading with replay", id, err)
			mode = "load"
		}
	}
	if mode == "load" {
		s.mu.Lock()
		var keep []*Item
		for _, it := range s.tr.Items {
			if it.Kind == "user" && (it.State == "queued" || it.State == "sent" || it.State == "delivered") {
				keep = append(keep, it)
			}
		}
		s.queueOpsLocked(s.tr.Reset())
		// The agent replays the conversation as updates: history, not new
		// activity (it would put a month-old thread at the top of the list).
		s.replaying = true
		s.mu.Unlock()
		setup = acp.SessionSetup{}
		err = conn.Call(cctx, "session/load", map[string]any{"sessionId": remoteID, "cwd": cwd, "mcpServers": []any{}}, &setup)
		s.mu.Lock()
		s.replaying = false
		for _, it := range keep {
			s.queueOpsLocked(s.tr.add(it))
		}
		s.meta.NeedsReload = false
		s.mu.Unlock()
	}
	if err != nil {
		p.Close(5 * time.Second)
		return fmt.Errorf("%s session/%s: %w", agentID, mode, err)
	}
	if setup.SessionID == "" {
		if (isCodex || isGenericACP) && codexTID != "" {
			setup.SessionID = codexTID
		} else {
			setup.SessionID = id
		}
	}
	codexThreadChanged := false
	s.mu.Lock()
	if s.meta.ID == "" {
		s.meta.ID = setup.SessionID
	}
	if (isCodex || isGenericACP) && setup.SessionID != "" && s.meta.CodexThreadID != setup.SessionID {
		s.meta.CodexThreadID = setup.SessionID
		codexThreadChanged = true
	}
	if setup.Models != nil {
		s.meta.Models = setup.Models
		if s.m != nil {
			s.m.RecordObservedModels(agentID, setup.Models)
		}
	}
	if setup.Modes != nil {
		s.meta.Modes = setup.Modes
	}
	if len(setup.ConfigOptions) > 0 || isClaude || isCodex {
		s.meta.ConfigOptions = setup.ConfigOptions
	}
	s.proc = p
	s.procSince = now()
	s.lastActivity = time.Now()
	savedID := s.meta.ID
	s.mu.Unlock()
	if codexThreadChanged && s.m != nil {
		s.m.invalidateHistory()
		if savedID != "" {
			s.m.saveSession(s)
		}
	}
	go s.watchProc(p)
	if ap, ok := p.(*agyproc.Proc); ok {
		go s.watchAgyState(ap)
	}
	if !isClaude {
		// Apply desired configuration (model, thinking level, mode). Claude
		// got them as command-line flags.
		s.applyConfig(cctx, wantModel, wantThought, wantMode)
	}
	return nil
}

func (s *Session) needsReload() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.NeedsReload
}

func (s *Session) applyConfig(ctx context.Context, model, thought, mode string) {
	if model != "" {
		if err := s.setModel(ctx, model); err != nil {
			log.Printf("session %s: set model %q: %v", s.ID(), model, err)
		}
	}
	// The phone's saved flags use the CLI's vocabulary (--effort low…max,
	// --mode accept-edits|auto|plan); fit them to what this ACP session offers.
	s.mu.Lock()
	if s.isCodex() && mode != "" {
		mode = codex.NormalizeModeID(mode, s.meta.SkipPerms)
	}
	thought = fitThought(s.meta.ConfigOptions, thought)
	if mode != "" && s.meta.Modes != nil && len(s.meta.Modes.AvailableModes) > 0 {
		ok := false
		for _, m := range s.meta.Modes.AvailableModes {
			ok = ok || m.ID == mode
		}
		if !ok {
			log.Printf("session %s: mode %q not offered over ACP; keeping %q", s.meta.ID, mode, s.meta.Modes.CurrentModeID)
			if s.meta.WantMode == mode {
				s.meta.WantMode = ""
			}
			mode = ""
		}
	}
	s.mu.Unlock()
	if thought != "" {
		if err := s.setConfig(ctx, "thought_level", thought); err != nil {
			log.Printf("session %s: set thought %q: %v", s.ID(), thought, err)
		}
	}
	if mode != "" {
		if err := s.setMode(ctx, mode); err != nil {
			log.Printf("session %s: set mode %q: %v", s.ID(), mode, err)
		}
	}
}

var thoughtRank = map[string]int{"minimal": 0, "low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5}

// fitThought maps a requested reasoning effort onto the thought levels the
// session's model offers: an exact match, else the closest lower level, else
// the lowest one. Unknown or unconstrained values pass through unchanged.
func fitThought(opts []acp.ConfigOption, want string) string {
	if want == "" {
		return ""
	}
	for _, o := range opts {
		if o.ID != "thought_level" || len(o.Options) == 0 {
			continue
		}
		wr, known := thoughtRank[want]
		best, bestRank, lowest, lowRank := "", -1, "", 99
		for _, v := range o.Options {
			if v.Value == want {
				return want
			}
			r, ok := thoughtRank[v.Value]
			if !ok {
				continue
			}
			if known && r <= wr && r > bestRank {
				best, bestRank = v.Value, r
			}
			if r < lowRank {
				lowest, lowRank = v.Value, r
			}
		}
		if !known {
			return want
		}
		if best != "" {
			return best
		}
		return lowest
	}
	return want
}

func (s *Session) watchProc(p agentProc) {
	<-p.Exited()
	s.mu.Lock()
	if s.proc != p {
		s.mu.Unlock()
		return
	}
	lost := s.holdingLocked(now())
	s.proc = nil
	wasAutoTurn := s.autoTurn
	wasInflight := s.inflight
	wasBusy := s.agyBusyLocked() || s.deferredDone || s.pendingTurnProgress || s.hasClaudeBackgroundWorkLocked()
	perms := s.cancelPermsLocked()
	s.agy = agyRunState{}
	s.deferredDone, s.pendingTurnProgress = false, false
	s.endClaudeTasksLocked()
	if s.autoTurn {
		// No prompt call will return for a turn Claude/agy started itself.
		s.autoTurn = false
		if s.inflight > 0 {
			s.inflight--
		}
	}
	sid, title, label := s.meta.ID, s.meta.Title, s.agentLabelLocked()
	notifyMsg := ""
	if !s.closing {
		exitErr := p.ExitErr()
		msg := label + " process exited"
		if exitErr != nil {
			msg += ": " + exitErr.Error()
		}
		s.meta.LastError = msg
		// Background work and schedules went with the process, silently: say so,
		// to the user here and to the agent with the next message.
		gone := ""
		if lost != nil && len(lost.Tasks)+len(lost.Schedules) > 0 {
			held := Interruption{At: lost.At, Tasks: lost.Tasks, Schedules: lost.Schedules}
			gone = " With it went " + held.Describe() + ": none of it is running any more, and " + label + " will be told with your next message."
			s.meta.AgentNote = agentNoteFor(lost, "this session's process ended unexpectedly at "+clock(lost.At))
		}
		s.queueOpsLocked(s.tr.AddNotice("error", msg+". Send a message to restart it."+gone))
		// If a foreground runPrompt is in flight (!wasAutoTurn && wasInflight > 0),
		// finishPrompt will report the error; otherwise emit the halted alert here.
		if wasAutoTurn || (wasInflight == 0 && (wasBusy || len(perms) > 0 || exitErr != nil)) {
			notifyMsg = msg
		}
	}
	s.mu.Unlock()
	_ = perms // connection is gone; nothing to reply to
	s.emit()
	s.m.saveSession(s)
	s.pushClaudeLive()
	if notifyMsg != "" {
		s.m.notify(Notification{SessionID: sid, Kind: "error", Title: firstNonEmpty(title, label+" session"), Body: notifyMsg})
	}
}

// Hibernate stops the agy process; the session resumes on the next prompt.
func (s *Session) Hibernate() {
	s.mu.Lock()
	p := s.proc
	if p == nil {
		s.mu.Unlock()
		return
	}
	// What ends with the process. When the daemon itself is stopping, nobody
	// is there to tell: it is written down for the next start, and saved
	// before the close, which may take longer than the daemon is given.
	lost := s.holdingLocked(now())
	stopping := s.m != nil && s.m.stopping.Load()
	if stopping && lost != nil && !s.removed {
		s.meta.Interrupted = lost
	}
	s.closing = true
	s.proc = nil
	s.agy = agyRunState{}
	s.deferredDone, s.pendingTurnProgress = false, false
	// A turn the agent started itself has no prompt call to end it, and
	// watchProc leaves a process it no longer owns alone: it ends here, as
	// stopped, or the thread would show as working for good.
	endAutoTurn := s.autoTurn
	s.autoTurn, s.autoCancel = false, false
	s.endClaudeTasksLocked()
	perms := s.cancelPermsLocked()
	s.mu.Unlock()
	if stopping && lost != nil {
		s.m.saveSession(s)
	}
	replyCancelled(perms)
	if ac := p.ACP(); ac != nil {
		_ = ac.Notify("session/cancel", map[string]any{"sessionId": s.ID()})
	}
	p.Close(20 * time.Second)
	if !stopping {
		s.noteLost(lost)
	}
	if endAutoTurn && !stopping {
		s.finishPrompt("", &acp.PromptResult{StopReason: "cancelled"}, nil)
	}
	s.emit()
	s.m.saveSession(s)
	s.pushClaudeLive()
}

// ---- prompting ----

// PromptInput is what the app sends.
type PromptInput struct {
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Delivery    string       `json:"delivery,omitempty"` // queue|steer|"" (agy setting)
	// From and Link are set by the daemon, never by an app, for a message of
	// the holder of a share link: who the link is for, and which link.
	From string `json:"-"`
	Link string `json:"-"`
}

// Attachment is an image/file attached from the phone or the host.
type Attachment struct {
	Type string `json:"type"` // image|file|path
	Name string `json:"name,omitempty"`
	Mime string `json:"mime,omitempty"`
	Data string `json:"data,omitempty"` // base64 for image/file
	Path string `json:"path,omitempty"` // host path for "path"
}

func (s *Session) buildBlocks(in PromptInput) ([]acp.ContentBlock, []Block, error) {
	var blocks []acp.ContentBlock
	var shown []Block
	if strings.TrimSpace(in.Text) != "" {
		text := in.Text
		if in.Link != "" {
			// The agent is told whose words these are; the thread shows them as typed.
			text = guestPreface(in.From) + text
		}
		blocks = append(blocks, acp.ContentBlock{Type: "text", Text: text})
	}
	id := s.ID()
	for _, a := range in.Attachments {
		switch a.Type {
		case "image":
			mt := a.Mime
			if mt == "" {
				mt = "image/png"
			}
			blocks = append(blocks, acp.ContentBlock{Type: "image", MimeType: mt, Data: a.Data})
			if name, err := s.m.saveAttachment(id, mt, a.Data); err == nil {
				shown = append(shown, Block{Type: "image", Mime: mt, URI: "att:" + id + "/" + name, Name: firstNonEmpty(a.Name, name)})
			}
		case "file":
			name, err := s.m.saveAttachmentNamed(id, a.Name, a.Data)
			if err != nil {
				return nil, nil, err
			}
			path := filepath.Join(s.m.attachmentDir(id), name)
			mt := a.Mime
			if mt == "" {
				mt = mime.TypeByExtension(filepath.Ext(name))
			}
			blocks = append(blocks, acp.ContentBlock{Type: "resource_link", URI: "file://" + path, Name: firstNonEmpty(a.Name, name), MimeType: mt})
			shown = append(shown, Block{Type: "link", URI: "file://" + path, Name: firstNonEmpty(a.Name, name), Mime: mt})
		case "path":
			p := a.Path
			if !filepath.IsAbs(p) {
				p = filepath.Join(s.meta.Cwd, p)
			}
			name := firstNonEmpty(a.Name, filepath.Base(p))
			blocks = append(blocks, acp.ContentBlock{Type: "resource_link", URI: "file://" + p, Name: name})
			shown = append(shown, Block{Type: "link", URI: "file://" + p, Name: name})
		}
	}
	if len(blocks) == 0 {
		return nil, nil, errors.New("empty message")
	}
	return blocks, shown, nil
}

// Prompt sends (or queues) a user message.
func (s *Session) Prompt(in PromptInput) (map[string]any, error) {
	blocks, shown, err := s.buildBlocks(in)
	if err != nil {
		return nil, err
	}
	delivery := in.Delivery
	if delivery == "" {
		delivery = s.m.defaultDelivery(s.meta.Agent)
	}
	s.mu.Lock()
	if s.isClaude() && s.proc == nil {
		if live := s.m.claudeLiveElsewhere(s.meta.ID); live != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("this conversation is open in another Claude Code process (pid %d); close it there or fork it to continue here", live.Pid)
		}
	}
	// What the user was writing here is on its way now: no device of theirs goes on showing it as unsent.
	// (Not for what the holder of a share link sends: that was never the owner's to have written.)
	if in.From == "" {
		s.draftSentLocked(in.Text)
	}
	busy := s.inflight > 0 || s.startWait != nil
	ref := ""
	if s.isClaude() {
		ref = claude.NewUUID()
	}
	// Messages still queued while nothing runs (the turn before them was
	// stopped, or failed) go first: the agent gets them in the order shown.
	if (busy && delivery == "queue") || (!busy && len(s.meta.Queue) > 0) {
		var next *QueuedPrompt
		var gen uint64
		if !busy {
			s.cancelPendingAutoResumeLocked()
			next, gen = s.takeQueuedLocked()
		}
		it, op := s.tr.AddUser(in.Text, shown, "queued")
		it.Ref, it.From, it.Link = ref, in.From, in.Link
		s.queueOpsLocked(op)
		s.meta.Queue = append(s.meta.Queue, QueuedPrompt{ItemID: it.ID, Ref: ref, Blocks: blocks})
		s.mu.Unlock()
		s.emit()
		if next != nil {
			go s.runPrompt(next.ItemID, next.Ref, next.Blocks, gen)
		}
		return map[string]any{"queued": true, "itemId": it.ID}, nil
	}
	it, op := s.tr.AddUser(in.Text, shown, "sent")
	it.Ref, it.From, it.Link = ref, in.From, in.Link
	s.queueOpsLocked(op)
	s.cancelPendingAutoResumeLocked()
	if s.inflight == 0 {
		s.turnUserText = in.Text
		s.turnHitRateLimit = false
		s.turnSawSyntheticError = false
		s.turnHadRealOutput = false
	}
	s.promptSentLocked()
	s.beginTurnLocked()
	s.suggestion = ""
	gen := s.stopGen
	s.mu.Unlock()
	s.emit()
	go s.runPrompt(it.ID, ref, blocks, gen)
	return map[string]any{"queued": false, "itemId": it.ID}, nil
}

// takeQueuedLocked takes the oldest queued message off the queue to be sent
// now: the caller runs it (runPrompt) with the stop generation returned.
func (s *Session) takeQueuedLocked() (*QueuedPrompt, uint64) {
	q := s.meta.Queue[0]
	s.meta.Queue = s.meta.Queue[1:]
	s.queueOpsLocked(s.tr.MoveToEnd(q.ItemID)...)
	if op, ok := s.tr.SetUserState(q.ItemID, "sent"); ok {
		s.queueOpsLocked(op)
	}
	if s.inflight == 0 {
		s.turnUserText = ""
		if it := s.tr.Get(q.ItemID); it != nil {
			s.turnUserText = it.Text
		}
		s.turnHitRateLimit, s.turnSawSyntheticError, s.turnHadRealOutput = false, false, false
	}
	s.promptSentLocked()
	s.beginTurnLocked()
	return &q, s.stopGen
}

// sendQueuedIfIdle sends the oldest queued message when nothing runs: a
// message queued while the agent was starting (or loading a conversation)
// has no turn whose end would send it.
func (s *Session) sendQueuedIfIdle() {
	s.mu.Lock()
	if s.inflight > 0 || s.startWait != nil || s.proc == nil || len(s.meta.Queue) == 0 {
		s.mu.Unlock()
		return
	}
	next, gen := s.takeQueuedLocked()
	s.mu.Unlock()
	s.emit()
	go s.runPrompt(next.ItemID, next.Ref, next.Blocks, gen)
}

// promptSentLocked notes a prompt on its way to the agent.
func (s *Session) promptSentLocked() {
	s.awaitAck = true
	s.meta.LastPrompt = now()
}

// ackSentLocked marks prompts agy has started on as delivered. agy doesn't echo
// a prompt while it runs, so its first output is the receipt. Claude Code
// confirms each prompt itself (ExtUserMessage).
func (s *Session) ackSentLocked() {
	if !s.awaitAck || s.isClaude() {
		return
	}
	s.awaitAck = false
	for i := len(s.tr.Items) - 1; i >= 0 && i >= len(s.tr.Items)-200; i-- {
		if it := s.tr.Items[i]; it.Kind == "user" && it.State == "sent" {
			if op, ok := s.tr.SetUserState(it.ID, "delivered"); ok {
				s.queueOpsLocked(op)
			}
		}
	}
}

func (s *Session) beginTurnLocked() {
	if !s.autoTurn {
		s.deferredDone, s.pendingTurnProgress = false, false
	}
	if s.inflight == 0 {
		s.turnStart = time.Now()
	}
	s.inflight++
	s.meta.Attention = ""
	s.meta.LastError = ""
	s.lastActivity = time.Now()
	s.stoppedBy = ""
}

func (s *Session) runPrompt(itemID, ref string, blocks []acp.ContentBlock, gen uint64) {
	ctx := context.Background()
	// Stop pressed since this message was sent: until it reaches the agent
	// there is no turn there to stop, so it is not sent at all.
	stopped := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stopGen != gen
	}
	err := s.ensureLive(ctx, "")
	var preRef, preSHA string
	if err == nil && !stopped() {
		preRef, preSHA = s.capturePreCheckpoint(ctx)
	}
	var res acp.PromptResult
	agentNote := ""
	if err == nil && stopped() {
		res.StopReason = "cancelled"
	} else if err == nil {
		s.mu.Lock()
		p := s.proc
		id := s.meta.ID
		label := s.agentLabelLocked()
		sendBlocks := blocks
		if s.meta.SeedHandoff != "" && s.inflight <= 1 {
			sendBlocks = make([]acp.ContentBlock, 0, len(blocks)+1)
			sendBlocks = append(sendBlocks, acp.ContentBlock{
				Type: "text",
				Text: s.meta.SeedHandoff + "\n---\n\n",
			})
			sendBlocks = append(sendBlocks, blocks...)
		}
		userText := ""
		if it := s.tr.Get(itemID); it != nil {
			userText = it.Text
		}
		// What a restart cut off, told to the agent ahead of this message.
		agentNote = s.takeAgentNoteLocked(userText)
		if agentNote != "" {
			sendBlocks = append([]acp.ContentBlock{{Type: "text", Text: agentNote}}, sendBlocks...)
		}
		titleBefore := s.meta.Title
		if userText != "" {
			s.maybeHeuristicTitleLocked(userText)
		}
		named := s.meta.Title != titleBefore
		s.mu.Unlock()
		if named {
			// Show the thread under its name now, not when the agent first says something.
			s.emit()
		}
		if p == nil {
			err = errors.New(label + " is not running")
		} else {
			params := map[string]any{"sessionId": id, "prompt": sendBlocks}
			if ref != "" {
				params["_meta"] = map[string]any{"agentc": map[string]any{"itemId": itemID, "uuid": ref}}
			}
			err = p.ACP().Call(ctx, "session/prompt", params, &res)
		}
	}
	if err != nil {
		s.returnAgentNote(agentNote) // it did not get there: keep it for the next message
	}
	s.finishPromptWithCheckpoint(itemID, &res, err, preRef, preSHA)
}

func (s *Session) finishPrompt(itemID string, res *acp.PromptResult, err error) {
	s.finishPromptWithCheckpoint(itemID, res, err, "", "")
}

func (s *Session) finishPromptWithCheckpoint(itemID string, res *acp.PromptResult, err error, preRef, preSHA string) {
	s.mu.Lock()
	exited := err != nil && (errors.Is(err, acp.ErrClosed) || errors.Is(err, claude.ErrExited))
	// The daemon is stopping and closed the agent itself. That this turn was cut
	// off is written down (meta.Interrupted) and said at the next start.
	cutByStop := exited && s.m != nil && s.m.stopping.Load()
	if exited && !cutByStop && s.closing {
		// The process was stopped on purpose (Stop, archive, low priority…)
		// while it worked on this message: the turn was stopped, the agent
		// did not crash.
		err, res = nil, &acp.PromptResult{StopReason: "cancelled"}
	}
	if it := s.tr.Get(itemID); it != nil && (it.State == "sent" || it.State == "delivered") {
		st := ""
		// A message the agent had started on does not become "not delivered"
		// because the daemon then stopped.
		if err != nil && !(cutByStop && it.State == "delivered") {
			st = "failed"
		}
		if op, ok := s.tr.SetUserState(itemID, st); ok {
			s.queueOpsLocked(op)
		}
	}
	dur := time.Since(s.turnStart).Milliseconds()
	notifyKind, notifyBody := "", ""
	if err != nil {
		s.deferredDone, s.pendingTurnProgress = false, false
		msg := err.Error()
		if exited {
			msg = s.agentLabelLocked() + " process exited during the turn"
		}
		if cutByStop {
			// An error here would only read like a crash of the agent.
		} else {
			s.queueOpsLocked(s.tr.AddNotice("error", msg))
			s.meta.LastError = msg
			notifyKind, notifyBody = "error", msg
		}
	} else if res != nil && res.StopReason == "steered" {
		// Mid-turn steer was injected into the active turn; primary turn owns Turns++ and checkpoints.
	} else {
		s.meta.Turns++
		if res.Usage != nil {
			s.meta.Usage.InputTokens += res.Usage.InputTokens
			s.meta.Usage.OutputTokens += res.Usage.OutputTokens
			s.meta.Usage.CachedReadTokens += res.Usage.CachedReadTokens
			s.meta.Usage.CachedWriteTokens += res.Usage.CachedWriteTokens
			s.meta.Usage.ThoughtTokens += res.Usage.ThoughtTokens
			s.meta.Usage.TotalTokens += res.Usage.TotalTokens
			s.meta.Usage.CostUSD += res.Usage.CostUSD
		}
		if s.isClaude() && res.StopReason != "cancelled" {
			// The conversation now continues from the new messages.
			s.meta.ResumeAt, s.meta.ForkOf = "", ""
			if s.meta.Turns == 1 && !s.meta.TitleLocked && (s.meta.Title == "" || s.meta.Title == "New session" || s.meta.TitleAuto) {
				go s.autoTitle(s.firstUserTextLocked())
			}
		}
		if s.meta.SeedHandoff != "" && res != nil && res.StopReason != "cancelled" {
			s.meta.SeedHandoff = ""
		}
		turnNum := s.meta.Turns
		if s.inflight <= 1 {
			var cp *checkpoints.TurnCheckpoint
			if preRef != "" {
				s.mu.Unlock()
				cp = s.capturePostCheckpoint(context.Background(), turnNum, preRef, preSHA)
				s.mu.Lock()
				if cp != nil {
					s.meta.Checkpoints = append(s.meta.Checkpoints, *cp)
				}
			}
			by := ""
			if res.StopReason == "cancelled" {
				by = s.stoppedBy
			}
			s.stoppedBy = ""
			s.queueOpsLocked(s.tr.AddTurn(&Turn{TurnIndex: turnNum, StopReason: res.StopReason, Usage: res.Usage, DurationMs: dur, Checkpoint: cp, StoppedBy: by}))
		}
	}
	s.inflight--
	if s.inflight < 0 {
		s.inflight = 0
	}
	var next *QueuedPrompt
	var nextGen uint64
	if s.inflight == 0 {
		perms := s.cancelTurnPermsLocked()
		go replyCancelled(perms)
		s.meta.Attention = s.computeAttentionLocked()
		s.meta.LastText = s.lastAgentTextLocked()
		s.lastActivity = time.Now()
		cancelled := err == nil && res.StopReason == "cancelled"
		if s.isClaude() {
			if armedBody := s.handleClaudeTurnAutoResumeLocked(err, cancelled); armedBody != "" {
				notifyKind, notifyBody = "error", armedBody
			}
		}
		if err == nil && !cancelled {
			switch s.meta.Attention {
			case "question":
				notifyKind, notifyBody = "question", s.agentLabelLocked()+" has a question for you"
			case "plan":
				notifyKind, notifyBody = "plan", "Plan ready for review"
			default:
				if isHaltedAgentErrorText(s.meta.LastText) {
					s.deferredDone, s.pendingTurnProgress = false, false
					notifyKind, notifyBody = "error", s.meta.LastText
				} else if s.isAgy() && s.agyBusyLocked() {
					s.deferredDone = true
					if itemID != "" && s.agy.running {
						// Wait milliseconds for StreamAgentStateUpdates IDLE to report whether fullyIdle is true.
						s.pendingTurnProgress = true
					} else {
						s.pendingTurnProgress = false
						notifyKind, notifyBody = "progress", firstNonEmpty(s.meta.LastText, "Progress update")
					}
				} else if s.isClaude() && s.hasClaudeBackgroundWorkLocked() {
					s.deferredDone = true
					notifyKind, notifyBody = "progress", firstNonEmpty(s.meta.LastText, "Progress update")
				} else {
					s.deferredDone, s.pendingTurnProgress = false, false
					notifyKind, notifyBody = "done", firstNonEmpty(s.meta.LastText, "Turn finished")
				}
			}
		} else if cancelled {
			s.deferredDone, s.pendingTurnProgress = false, false
		}
		if len(s.meta.Queue) > 0 && !cancelled && s.proc != nil {
			next, nextGen = s.takeQueuedLocked()
			notifyKind = "" // the agent continues with the queued message
			s.deferredDone, s.pendingTurnProgress = false, false
		}
	}
	sid, title, label, cwd := s.meta.ID, s.meta.Title, s.agentLabelLocked(), s.meta.Cwd
	agyPrompt := s.isAgy() && itemID != "" && s.inflight == 0
	s.mu.Unlock()
	if s.m.Git != nil && cwd != "" {
		s.m.Git.Invalidate(cwd)
	}
	if err == nil && res != nil && res.Usage != nil {
		s.m.recordTurnUsage(s, res.Usage, dur)
	}
	s.emit()
	s.m.saveSession(s)
	if notifyKind != "" {
		s.m.notify(Notification{SessionID: sid, Kind: notifyKind, Title: firstNonEmpty(title, label+" session"), Body: notifyBody})
	}
	if next != nil {
		go s.runPrompt(next.ItemID, next.Ref, next.Blocks, nextGen)
	} else if agyPrompt {
		s.agyStillRunning()
	}
}

func (s *Session) lastAgentTextLocked() string {
	for i := len(s.tr.Items) - 1; i >= 0; i-- {
		it := s.tr.Items[i]
		if it.Kind == "agent" && strings.TrimSpace(it.Text) != "" {
			t := strings.TrimSpace(it.Text)
			if len(t) > 400 {
				t = t[:400]
			}
			return t
		}
		if it.Kind == "user" {
			break
		}
	}
	return s.meta.LastText
}

func (s *Session) computeAttentionLocked() string {
	for i := len(s.tr.Items) - 1; i >= 0; i-- {
		it := s.tr.Items[i]
		if it.Kind == "user" {
			break
		}
		if it.Kind != "tool" || it.Tool == nil {
			continue
		}
		if it.Tool.Name == "ask_question" && (it.Tool.Status == "pending" || it.Tool.Status == "in_progress") {
			return "question"
		}
		if IsPlanArtifact(it.Tool) {
			return "plan"
		}
	}
	return ""
}

// IsPlanArtifact reports whether a tool call wrote a review-requesting artifact.
func IsPlanArtifact(t *Tool) bool {
	if t == nil || len(t.Input) == 0 || !strings.Contains(string(t.Input), "RequestFeedback") {
		return false
	}
	var in struct {
		ArtifactMetadata struct {
			RequestFeedback bool `json:"RequestFeedback"`
		} `json:"ArtifactMetadata"`
	}
	_ = json.Unmarshal(t.Input, &in)
	return in.ArtifactMetadata.RequestFeedback
}

// Cancel interrupts the running turn.
func (s *Session) Cancel() error { return s.cancel("") }

// CancelBy stops the turn in progress for the holder of a share link. The
// record of the turn then says that it was them, under the name on the link:
// its owner did not stop it, and is not to read that they did.
func (s *Session) CancelBy(name string) error {
	if strings.TrimSpace(name) == "" {
		name = "Someone with a link"
	}
	return s.cancel(name)
}

func (s *Session) cancel(by string) error {
	s.mu.Lock()
	s.stoppedBy = by
	s.stopGen++ // messages on their way that the agent hasn't got yet stay unsent
	p := s.proc
	id := s.meta.ID
	if s.autoTurn {
		s.autoCancel = true
	}
	perms := s.cancelPermsLocked()
	s.mu.Unlock()
	replyCancelled(perms)
	if p == nil {
		return nil
	}
	s.emit()
	return p.ACP().Notify("session/cancel", map[string]any{"sessionId": id})
}

// QueueAction manipulates a queued message: send (steer now), remove, edit.
func (s *Session) QueueAction(itemID, action, text string) error {
	s.mu.Lock()
	idx := -1
	for i, q := range s.meta.Queue {
		if q.ItemID == itemID {
			idx = i
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return errors.New("message is no longer queued")
	}
	q := s.meta.Queue[idx]
	switch action {
	case "remove":
		s.meta.Queue = append(s.meta.Queue[:idx], s.meta.Queue[idx+1:]...)
		if op, ok := s.tr.Remove(itemID); ok {
			s.queueOpsLocked(op)
		}
		s.mu.Unlock()
		s.emit()
		return nil
	case "edit":
		for i := range q.Blocks {
			if q.Blocks[i].Type == "text" {
				q.Blocks[i].Text = text
			}
		}
		s.meta.Queue[idx] = q
		if op, ok := s.tr.UpdateUserText(itemID, text); ok {
			s.queueOpsLocked(op)
		}
		s.mu.Unlock()
		return nil
	case "send":
		s.meta.Queue = append(s.meta.Queue[:idx], s.meta.Queue[idx+1:]...)
		s.queueOpsLocked(s.tr.MoveToEnd(itemID)...)
		if op, ok := s.tr.SetUserState(itemID, "sent"); ok {
			s.queueOpsLocked(op)
		}
		s.promptSentLocked()
		s.beginTurnLocked()
		gen := s.stopGen
		s.mu.Unlock()
		s.emit()
		go s.runPrompt(q.ItemID, q.Ref, q.Blocks, gen)
		return nil
	}
	s.mu.Unlock()
	return fmt.Errorf("unknown queue action %q", action)
}

// ---- configuration ----

func (s *Session) liveConn() (*acp.Conn, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil {
		return nil, s.meta.ID
	}
	return s.proc.ACP(), s.meta.ID
}

// resolveModel maps a model id, base model or display name to a concrete modelId.
func resolveModel(models *acp.Models, want string) (string, bool) {
	if models == nil || want == "" {
		return "", false
	}
	lw := strings.ToLower(strings.TrimSpace(want))
	for _, m := range models.AvailableModels {
		if strings.ToLower(m.ModelID) == lw {
			return m.ModelID, true
		}
	}
	for _, m := range models.AvailableModels {
		if strings.ToLower(m.Name) == lw {
			return m.ModelID, true
		}
	}
	return "", false
}

func hasConfigOption(opts []acp.ConfigOption, id string) bool {
	for _, o := range opts {
		if o.ID == id {
			return true
		}
	}
	return false
}

func hasConfigOptionValue(opts []acp.ConfigOption, id, val string) bool {
	for _, o := range opts {
		if o.ID == id {
			for _, v := range o.Options {
				if v.Value == val {
					return true
				}
			}
		}
	}
	return false
}

func (s *Session) ensureAvailableModelLocked(modelID string) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return
	}
	if s.meta.Models == nil {
		s.meta.Models = &acp.Models{}
	}
	s.meta.Models.CurrentModelID = modelID
	for _, m := range s.meta.Models.AvailableModels {
		if m.ModelID == modelID {
			return
		}
	}
	s.meta.Models.AvailableModels = append(s.meta.Models.AvailableModels, acp.Model{
		ModelID: modelID,
		Name:    modelID,
	})
}

func (s *Session) setModel(ctx context.Context, want string) error {
	want = strings.TrimSpace(want)
	if want == "" {
		return nil
	}
	conn, id := s.liveConn()
	s.mu.Lock()
	models := s.meta.Models
	mid, matched := resolveModel(models, want)
	isBaseOpt := !matched && hasConfigOptionValue(s.meta.ConfigOptions, "model", want)
	hasModelCfgOpt := hasConfigOption(s.meta.ConfigOptions, "model")
	if !isBaseOpt {
		if !matched {
			mid = want
		}
		if conn == nil {
			s.meta.WantModel = mid
			s.ensureAvailableModelLocked(mid)
			if hasModelCfgOpt {
				for i, o := range s.meta.ConfigOptions {
					if o.ID == "thought_level" {
						for _, v := range o.Options {
							if strings.HasSuffix(mid, "-"+v.Value) {
								s.meta.ConfigOptions[i].CurrentValue = v.Value
								s.meta.WantThought = v.Value
							}
						}
					}
				}
			}
			s.configChangedLocked()
			s.mu.Unlock()
			s.emit()
			return nil
		}
		s.mu.Unlock()
		var setRes struct {
			SessionID string `json:"sessionId"`
		}
		if err := conn.Call(ctx, "session/set_model", map[string]any{"sessionId": id, "modelId": mid}, &setRes); err != nil {
			return err
		}
		codexThreadChanged := false
		s.mu.Lock()
		if s.isCodex() && setRes.SessionID != "" && s.meta.CodexThreadID != setRes.SessionID {
			s.meta.CodexThreadID = setRes.SessionID
			codexThreadChanged = true
		}
		s.meta.WantModel = mid
		s.ensureAvailableModelLocked(mid)
		level := ""
		if hasConfigOption(s.meta.ConfigOptions, "model") {
			for _, o := range s.meta.ConfigOptions {
				if o.ID != "thought_level" {
					continue
				}
				for _, v := range o.Options {
					if strings.HasSuffix(mid, "-"+v.Value) {
						level = v.Value
					}
				}
				if o.CurrentValue == level {
					level = ""
				}
			}
		}
		s.configChangedLocked()
		s.mu.Unlock()
		if codexThreadChanged && s.m != nil {
			s.m.invalidateHistory()
			if id != "" {
				s.m.saveSession(s)
			}
		}
		if level != "" {
			if err := s.setConfig(ctx, "thought_level", level); err != nil {
				log.Printf("session %s: sync thought level %s: %v", id, level, err)
			}
		}
		s.mu.Lock()
		s.ensureAvailableModelLocked(mid)
		s.meta.WantModel = mid
		s.configChangedLocked()
		s.mu.Unlock()
		s.emit()
		return nil
	}
	s.mu.Unlock()
	// Base model value of agy's "model" config option.
	return s.setConfig(ctx, "model", want)
}

// Provider returns the configured provider override ("openrouter" | "openai" | "") for this session.
func (s *Session) Provider() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.meta.Provider)
}

func (s *Session) setConfig(ctx context.Context, configID, value string) error {
	if configID == "thought" || configID == "effort" {
		configID = "thought_level"
	}
	s.mu.Lock()
	if configID == "model" && !hasConfigOption(s.meta.ConfigOptions, "model") {
		s.mu.Unlock()
		return s.setModel(ctx, value)
	}
	s.mu.Unlock()
	conn, id := s.liveConn()
	s.mu.Lock()
	if configID == "mode" && s.isCodex() {
		value = codex.NormalizeModeID(value, s.meta.SkipPerms)
	}
	if configID == "thought_level" {
		s.meta.WantThought = value
	}
	if conn == nil {
		for i, o := range s.meta.ConfigOptions {
			if o.ID == configID {
				s.meta.ConfigOptions[i].CurrentValue = value
			}
		}
		switch configID {
		case "mode":
			s.meta.WantMode = value
			if s.meta.Modes != nil {
				s.meta.Modes.CurrentModeID = value
			}
		case "model":
			s.syncFromConfigLocked()
			if s.meta.Models != nil && s.meta.Models.CurrentModelID != "" {
				s.meta.WantModel = s.meta.Models.CurrentModelID
			}
		case "thought_level":
			if hasConfigOption(s.meta.ConfigOptions, "model") {
				s.syncFromConfigLocked()
				if s.meta.Models != nil && s.meta.Models.CurrentModelID != "" {
					s.meta.WantModel = s.meta.Models.CurrentModelID
				}
			}
		}
		s.configChangedLocked()
		s.mu.Unlock()
		s.emit()
		return nil
	}
	s.mu.Unlock()
	var res struct {
		ConfigOptions []acp.ConfigOption `json:"configOptions"`
	}
	if err := conn.Call(ctx, "session/set_config_option", map[string]any{"sessionId": id, "configId": configID, "value": value}, &res); err != nil {
		return err
	}
	s.mu.Lock()
	if len(res.ConfigOptions) > 0 {
		s.meta.ConfigOptions = res.ConfigOptions
		s.syncFromConfigLocked()
	}
	if configID == "model" {
		if s.meta.Models != nil && s.meta.Models.CurrentModelID != "" {
			s.meta.WantModel = s.meta.Models.CurrentModelID
		}
	}
	if configID == "mode" {
		if s.isCodex() {
			value = codex.NormalizeModeID(value, s.meta.SkipPerms)
		}
		s.meta.WantMode = value
		if s.meta.Modes != nil {
			s.meta.Modes.CurrentModeID = value
		}
		for i, o := range s.meta.ConfigOptions {
			if o.ID == "mode" {
				s.meta.ConfigOptions[i].CurrentValue = value
			}
		}
	}
	s.configChangedLocked()
	s.mu.Unlock()
	s.emit()
	return nil
}

func (s *Session) setMode(ctx context.Context, mode string) error {
	conn, id := s.liveConn()
	s.mu.Lock()
	if s.isCodex() {
		mode = codex.NormalizeModeID(mode, s.meta.SkipPerms)
	}
	s.meta.WantMode = mode
	if conn == nil {
		if s.meta.Modes == nil {
			s.meta.Modes = &acp.Modes{}
		}
		s.meta.Modes.CurrentModeID = mode
		for i, o := range s.meta.ConfigOptions {
			if o.ID == "mode" {
				s.meta.ConfigOptions[i].CurrentValue = mode
			}
		}
		s.configChangedLocked()
		s.mu.Unlock()
		s.emit()
		return nil
	}
	s.mu.Unlock()
	if err := conn.Call(ctx, "session/set_mode", map[string]any{"sessionId": id, "modeId": mode}, nil); err != nil {
		return err
	}
	s.mu.Lock()
	if s.isCodex() {
		mode = codex.NormalizeModeID(mode, s.meta.SkipPerms)
	}
	s.meta.WantMode = mode
	if s.meta.Modes == nil {
		s.meta.Modes = &acp.Modes{}
	}
	s.meta.Modes.CurrentModeID = mode
	for i, o := range s.meta.ConfigOptions {
		if o.ID == "mode" {
			s.meta.ConfigOptions[i].CurrentValue = mode
		}
	}
	s.configChangedLocked()
	s.mu.Unlock()
	s.emit()
	return nil
}

// SetModel, SetMode and SetConfig are the public setters.
func (s *Session) SetModel(ctx context.Context, model string) error { return s.setModel(ctx, model) }

// SetMode sets the agent mode.
func (s *Session) SetMode(ctx context.Context, mode string) error { return s.setMode(ctx, mode) }

// SetConfig sets a config option.
func (s *Session) SetConfig(ctx context.Context, id, value string) error {
	return s.setConfig(ctx, id, value)
}

// ---- helpers ----

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func decodeB64(data string) ([]byte, error) {
	if i := strings.Index(data, ","); i >= 0 && strings.HasPrefix(data, "data:") {
		data = data[i+1:]
	}
	return base64.StdEncoding.DecodeString(data)
}

// endClaudeTasksLocked marks Claude's background tasks and subagents stopped
// when its process ends: no event of the dead process will say so, and a task
// still "running" would turn every later "done" into "Progress update", keep
// the thread from sleeping and list work in the Live panel that isn't running.
// The status (e.g. "compacting") went with the process too.
func (s *Session) endClaudeTasksLocked() {
	end := now()
	changed := false
	for i := range s.tasks {
		if strings.EqualFold(s.tasks[i].Status, "running") {
			s.tasks[i].Status = "stopped"
			if s.tasks[i].End == 0 {
				s.tasks[i].End = end
			}
			changed = true
		}
	}
	if changed {
		s.scheduleSaveLocked()
	}
	s.status = ""
}

// pushClaudeLive sends a Claude thread's Live panel to the apps watching it.
func (s *Session) pushClaudeLive() {
	if s.m == nil || !s.isClaudeSafe() {
		return
	}
	id := s.ID()
	if id == "" || !s.m.hub.HasSubscribers(id) {
		return
	}
	s.m.hub.ToSubscribers(id, "session.live", map[string]any{"id": id, "live": s.m.claudeLive(s)})
}

func (s *Session) hasClaudeBackgroundWorkLocked() bool {
	for _, t := range s.tasks {
		if strings.EqualFold(t.Status, "running") {
			return true
		}
	}
	return false
}

func isHaltedAgentErrorText(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "⚠") || strings.HasPrefix(t, "Error:") || strings.HasPrefix(t, "Fatal:")
}
