package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"agentc/internal/scheduler"
)

// Interruption is what closing a thread's agent process cuts off.
//
// Agents run as child processes of the daemon. A turn in progress, commands an
// agent left running in the background and prompts it scheduled for itself all
// live inside that process: they end with it, nothing starts them again, and
// the agent is not told. A thread that looks idle can be holding a watch that
// someone relies on. So what a thread holds is kept on record, shown before a
// restart (AtRisk), protected from the idle clean-up, and reported to the user
// and to the agent when it is lost.
type Interruption struct {
	// At is when this was recorded (ms).
	At int64 `json:"at,omitempty"`
	// Turn: the agent was in the middle of a turn.
	Turn bool `json:"turn,omitempty"`
	// Tasks are background commands, monitors and subagents that were running.
	Tasks []string `json:"tasks,omitempty"`
	// Schedules are prompts the agent had scheduled for itself.
	Schedules []string `json:"schedules,omitempty"`
}

// Empty reports that nothing is held.
func (i *Interruption) Empty() bool {
	return i == nil || (!i.Turn && len(i.Tasks) == 0 && len(i.Schedules) == 0)
}

// Describe lists what is held on one line: "the turn in progress; 1 background
// task (deploy watch); 1 scheduled prompt (*/10 * * * *: check the deploy)".
func (i *Interruption) Describe() string {
	if i.Empty() {
		return "nothing"
	}
	var parts []string
	if i.Turn {
		parts = append(parts, "the turn in progress")
	}
	if n := len(i.Tasks); n > 0 {
		parts = append(parts, plural(n, "background task")+" ("+listSome(i.Tasks, 3)+")")
	}
	if n := len(i.Schedules); n > 0 {
		parts = append(parts, plural(n, "scheduled prompt")+" ("+listSome(i.Schedules, 3)+")")
	}
	return strings.Join(parts, "; ")
}

func listSome(v []string, max int) string {
	if len(v) <= max {
		return strings.Join(v, ", ")
	}
	return strings.Join(v[:max], ", ") + fmt.Sprintf(" and %d more", len(v)-max)
}

// ThreadAtRisk is one thread that a stop of the daemon would cut into.
type ThreadAtRisk struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Agent string `json:"agent"`
	Interruption
}

const (
	// Claude Code ends a recurring schedule by itself after seven days.
	cronExpiryMs = 7 * 24 * 60 * 60 * 1000
	// A one-off may run a little late; give it this long before calling it done.
	cronGraceMs = 2 * 60 * 1000
)

var cronIDRe = regexp.MustCompile(`\b[0-9a-f]{8}\b`)

// pendingSchedules returns the prompts an agent has scheduled for itself since
// sinceMs (the start of its process) that are still to come at nowMs: Claude
// Code's CronCreate without a CronDelete, and the next wake-up of a self-paced
// loop (ScheduleWakeup). They exist only inside the running agent process.
func pendingSchedules(items []*Item, sinceMs, nowMs int64) []string {
	type sched struct {
		text  string
		order int
	}
	crons := map[string]sched{}
	var wake *sched
	n := 0
	for _, it := range items {
		if it == nil || it.Kind != "tool" || it.Tool == nil || it.Ts < sinceMs || it.Tool.Status == "failed" {
			continue
		}
		t := it.Tool
		switch t.Name {
		case "CronCreate":
			var in struct {
				Cron      string `json:"cron"`
				Prompt    string `json:"prompt"`
				Recurring *bool  `json:"recurring"`
			}
			if json.Unmarshal(t.Input, &in) != nil || strings.TrimSpace(in.Cron) == "" {
				continue
			}
			var out struct {
				ID         string `json:"id"`
				NextFireAt int64  `json:"nextFireAt"`
			}
			_ = json.Unmarshal(t.Output, &out)
			id := out.ID
			if id == "" {
				// "Scheduled one-shot task 64ca680b (15 17 11 11 *). Next run: …"
				id = cronIDRe.FindString(string(t.Content))
			}
			if id == "" {
				id = t.CallID
			}
			cron := strings.Join(strings.Fields(in.Cron), " ")
			label := cron
			if in.Recurring != nil && !*in.Recurring {
				due := out.NextFireAt
				if due == 0 {
					if at, err := scheduler.NextFire(scheduler.Task{Kind: "cron", Cron: cron}, time.UnixMilli(it.Ts)); err == nil && !at.IsZero() {
						due = at.UnixMilli()
					}
				}
				if due == 0 || due+cronGraceMs < nowMs {
					continue // it has run, or there is no telling when it would
				}
				label = "once at " + time.UnixMilli(due).Format("15:04 on 2 Jan")
			} else if nowMs-it.Ts > cronExpiryMs {
				continue
			}
			n++
			crons[id] = sched{order: n, text: label + ": " + compactLine(in.Prompt, 60)}
		case "CronDelete":
			var in struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(t.Input, &in)
			delete(crons, strings.TrimSpace(in.ID))
		case "ScheduleWakeup":
			var in struct {
				DelaySeconds float64 `json:"delaySeconds"`
				Reason       string  `json:"reason"`
				Prompt       string  `json:"prompt"`
				Stop         bool    `json:"stop"`
			}
			if json.Unmarshal(t.Input, &in) != nil {
				continue
			}
			if in.Stop {
				wake = nil
				continue
			}
			var out struct {
				ScheduledFor int64 `json:"scheduledFor"`
			}
			_ = json.Unmarshal(t.Output, &out)
			due := out.ScheduledFor
			if due == 0 {
				// The delay is kept between one minute and one hour.
				d := in.DelaySeconds
				if d < 60 {
					d = 60
				}
				if d > 3600 {
					d = 3600
				}
				due = it.Ts + int64(d*1000)
			}
			wake = nil
			if due+cronGraceMs >= nowMs {
				n++
				wake = &sched{order: n, text: "wake-up at " + time.UnixMilli(due).Format("15:04") + ": " + compactLine(firstNonEmpty(in.Reason, in.Prompt), 60)}
			}
		}
	}
	out := make([]sched, 0, len(crons)+1)
	for _, s := range crons {
		out = append(out, s)
	}
	if wake != nil {
		out = append(out, *wake)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(a, b int) bool { return out[a].order < out[b].order })
	texts := make([]string, len(out))
	for i, s := range out {
		texts[i] = strings.TrimSuffix(s.text, ": ")
	}
	return texts
}

// holdingLocked reports what this thread's running agent holds that ends with
// its process, or nil when nothing does (or no process is running).
func (s *Session) holdingLocked(nowMs int64) *Interruption {
	if s.proc == nil {
		return nil
	}
	h := &Interruption{At: nowMs, Turn: s.inflight > 0}
	for _, t := range s.tasks {
		// Tasks of an earlier process stay in the list; a task running in the
		// foreground belongs to the turn.
		if t.Status != "running" || t.Start < s.procSince || (!t.Background && s.inflight > 0) {
			continue
		}
		h.Tasks = append(h.Tasks, compactLine(firstNonEmpty(t.Description, t.Summary, t.Type), 60))
	}
	if !s.isClaude() && !s.isCodex() && s.inflight == 0 && s.agyBusyLocked() {
		h.Tasks = append(h.Tasks, "work agy left running in the background")
	}
	if s.isClaude() {
		h.Schedules = pendingSchedules(s.tr.Items, s.procSince, nowMs)
	}
	if h.Empty() {
		return nil
	}
	return h
}

// runningTasksLocked counts the agent's tasks that are running.
func (s *Session) runningTasksLocked() int {
	n := 0
	for _, t := range s.tasks {
		if t.Status == "running" {
			n++
		}
	}
	return n
}

// AtRisk lists the threads a stop of the daemon would cut into right now.
func (m *Manager) AtRisk(ctx context.Context) []ThreadAtRisk {
	out := []ThreadAtRisk{}
	for _, s := range m.all() {
		s.mu.Lock()
		h := s.holdingLocked(now())
		id, title, agent := s.meta.ID, s.meta.Title, firstNonEmpty(s.meta.Agent, "agy")
		removed := s.removed
		s.mu.Unlock()
		if h == nil || removed {
			continue
		}
		if agent == "agy" && len(h.Tasks) > 0 {
			// agy keeps its background commands in its own records: name them.
			cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			if live, err := m.LiveState(cctx, id); err == nil && live != nil && len(live.Tasks) > 0 {
				h.Tasks = h.Tasks[:0]
				for _, t := range live.Tasks {
					h.Tasks = append(h.Tasks, compactLine(firstNonEmpty(t.Summary, t.Description, t.Tool), 60))
				}
			}
			cancel()
		}
		out = append(out, ThreadAtRisk{ID: id, Title: firstNonEmpty(title, "Untitled"), Agent: agent, Interruption: *h})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Title < out[b].Title })
	return out
}

// noteLost tells the thread and the agent what closing the agent's process
// just ended, when that happened in a running daemon (the process was closed
// to apply a change, say). The turn is not mentioned: closing the process
// under a running turn is what the user asked for. A stop of the daemon is
// written down by Hibernate instead and reported at the next start.
func (s *Session) noteLost(lost *Interruption) {
	if lost == nil || len(lost.Tasks)+len(lost.Schedules) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.removed {
		return
	}
	held := &Interruption{At: lost.At, Tasks: lost.Tasks, Schedules: lost.Schedules}
	label := s.agentLabelLocked()
	s.queueOpsLocked(s.tr.AddNotice("warn", "Closing "+label+"'s process cut off its work here: "+held.Describe()+
		". None of it has been started again. "+label+" will be told with your next message."))
	s.meta.AgentNote = agentNoteFor(held, "this session's process was closed at "+clock(held.At))
}

// reportStop tells a thread, at the start of the daemon, what the last stop
// cut off, and says whether there was anything to tell. An orderly stop wrote
// it down (Interrupted); after a crash or a power cut it is what the thread
// held when its file was last saved (Held).
func (s *Session) reportStop() bool {
	in, orderly := s.meta.Interrupted, true
	if in.Empty() {
		in, orderly = s.meta.Held, false
	}
	s.meta.Interrupted, s.meta.Held = nil, nil
	if in.Empty() {
		return false
	}
	label := s.agentLabelLocked()
	what, why := "agentc restarted at "+clock(in.At), "this session's process was closed at "+clock(in.At)+" because agentc, the app it runs in, restarted"
	if !orderly {
		what = "agentc stopped unexpectedly (a crash, or the machine went down) some time after " + clock(in.At)
		why = "this session's process ended some time after " + clock(in.At) + " because agentc, the app it runs in, stopped unexpectedly"
	}
	s.tr.AddNotice("warn", what+". That cut off "+label+"'s work here: "+in.Describe()+
		". None of it has been started again. "+label+" will be told with your next message.")
	s.meta.AgentNote = agentNoteFor(in, why)
	s.interruptedWhat = in.Describe()
	return true
}

// agentNoteTag opens the note; replaying a conversation from the agent's own
// records leaves out text that starts with it.
const agentNoteTag = "<agentc-note>"

// agentNoteFor is what the agent is told, ahead of the user's next message.
func agentNoteFor(in *Interruption, why string) string {
	var b strings.Builder
	b.WriteString(agentNoteTag + "\nA note from agentc, the app this session runs in. The user did not write it.\n")
	b.WriteString(strings.ToUpper(why[:1]) + why[1:] + ". What it was holding ended with it and has NOT been started again:\n")
	if in.Turn {
		b.WriteString("- the turn that was in progress (it was cut off before it finished)\n")
	}
	for _, t := range in.Tasks {
		b.WriteString("- background task: " + t + "\n")
	}
	for _, t := range in.Schedules {
		b.WriteString("- scheduled prompt: " + t + "\n")
	}
	b.WriteString("Anything of this that is still needed has to be set up again. Say in your reply what you set up again and what you left.\n</agentc-note>")
	return b.String()
}

func clock(ms int64) string {
	return time.UnixMilli(ms).Format("15:04 on 2 Jan")
}

// takeAgentNoteLocked hands out the note for the agent, once, to go ahead of a
// prompt. Commands ("/compact") are left alone: they must start the message.
func (s *Session) takeAgentNoteLocked(text string) string {
	note := s.meta.AgentNote
	if note == "" || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return ""
	}
	s.meta.AgentNote = ""
	return note
}

// returnAgentNote puts back a note whose prompt did not reach the agent.
func (s *Session) returnAgentNote(note string) {
	if note == "" {
		return
	}
	s.mu.Lock()
	if s.meta.AgentNote == "" {
		s.meta.AgentNote = note
	}
	s.mu.Unlock()
}

// AnnounceInterruptions tells the user's devices, once after a start, which
// threads the last stop cut into. Call it when notifications can go out.
func (m *Manager) AnnounceInterruptions() {
	m.mu.Lock()
	ids := m.interrupted
	m.interrupted = nil
	m.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	type row struct{ id, title, what string }
	var rows []row
	for _, id := range ids {
		if s := m.Get(id); s != nil {
			s.mu.Lock()
			rows = append(rows, row{id, firstNonEmpty(s.meta.Title, "Untitled"), s.interruptedWhat})
			s.mu.Unlock()
		}
	}
	if len(rows) == 0 {
		return
	}
	if len(rows) <= 3 {
		// One each, so that each opens its thread.
		for _, r := range rows {
			m.notify(Notification{SessionID: r.id, Kind: "halted", Title: "Interrupted by a restart · " + r.title,
				Body: "agentc restarted, which cut off " + r.what + ". Nothing was started again: open the thread to carry on."})
		}
		return
	}
	titles := make([]string, len(rows))
	for i, r := range rows {
		titles[i] = r.title
	}
	m.notify(Notification{SessionID: rows[0].id, Kind: "halted", Title: fmt.Sprintf("%d threads interrupted by a restart", len(rows)),
		Body: "agentc restarted while they were working: " + listSome(titles, 4) + ". Nothing was started again: open them to carry on."})
}
