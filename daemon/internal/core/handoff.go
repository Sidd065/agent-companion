package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentc/internal/checkpoints"
	"agentc/internal/codex"
)

// A handoff is the context a new session receives when a conversation moves to
// another agent, is forked without native history, or is summarised for a side
// question. The reader is a fresh agent that knows nothing else, so the summary
// favours what it needs to carry on: the latest turns in detail, the user's own
// messages in full, the state of the workspace, and where the full record is.
//
// Budgets are in characters. They are per section rather than one global cap so
// that a long early history can never crowd out the most recent work.
const (
	handoffDetailTurns   = 12     // at most this many recent turns are shown in detail
	handoffDetailBudget  = 30_000 // total size of the detailed section
	handoffOutlineBudget = 20_000 // total size of the outline of earlier turns
	handoffUserCap       = 6_000  // one user message in the detailed section
	handoffOutlineUser   = 3_000  // one user message in the outline
	handoffLastReplyCap  = 8_000  // the final reply of the latest turn
	handoffReplyCap      = 2_500  // the final reply of other detailed turns
	handoffInterimReply  = 600    // earlier replies within a detailed turn
	handoffStepLines     = 24     // commands and edits listed per detailed turn
	handoffFileLines     = 40     // files listed under "files changed"
)

// HandoffSource describes where a handoff comes from, beyond the transcript.
type HandoffSource struct {
	Title     string
	Agent     string // source agent id (agy, claude, codex, ...)
	SessionID string
	Cwd       string
	Branch    string
	// RecordPath is the source agent's own full record of the conversation on
	// this machine, when one exists. The new agent can read it for details the
	// summary leaves out.
	RecordPath string
	// GitState is a short, preformatted description of the working tree.
	GitState string
	// TotalTurns is how many turns the conversation has had according to its
	// session record. The transcript at hand can hold fewer (a conversation that
	// was continued elsewhere, or reloaded after a failed resume); the summary
	// then says so instead of presenting a fragment as the whole.
	TotalTurns int
	// ContextOnly omits the instruction to continue the work. Side questions use
	// it: they need the conversation as background, not as a task.
	ContextOnly bool
}

type handoffTurn struct {
	index   int
	user    string
	attach  []string
	replies []string
	steps   []string
	other   int
	errText string
	stopped bool
}

// BuildPortableHandoff summarises a transcript for a session that continues it.
func BuildPortableHandoff(title string, items []*Item, cps []checkpoints.TurnCheckpoint) string {
	return BuildHandoff(HandoffSource{Title: title}, items, cps)
}

// BuildConversationContext summarises a transcript as background for a side
// question, without asking the reader to continue the work.
func BuildConversationContext(title string, items []*Item, cps []checkpoints.TurnCheckpoint) string {
	return BuildHandoff(HandoffSource{Title: title, ContextOnly: true}, items, cps)
}

// handoffHeader starts every handoff text. Search knows a handoff by it too.
const handoffHeader = "# Handoff context from previous thread"

// BuildHandoff compiles the handoff text. It is deterministic for a given input.
func BuildHandoff(src HandoffSource, items []*Item, cps []checkpoints.TurnCheckpoint) string {
	turns, queued, turnEnds := splitHandoffTurns(items)

	var sb strings.Builder
	// The first line is matched by tests and by agents that special-case handoffs; keep it stable.
	sb.WriteString(handoffHeader)
	if t := strings.TrimSpace(src.Title); t != "" {
		sb.WriteString(": " + t)
	}
	sb.WriteString("\n\n")
	if src.ContextOnly {
		sb.WriteString("This is a system-written summary of a conversation. The user's own messages are quoted, in full where space allowed.\n")
	} else {
		from := "another session"
		if a := strings.TrimSpace(src.Agent); a != "" {
			from = handoffAgentName(a)
		}
		sb.WriteString("You are taking over a conversation that was running in " + from + ". This summary was written by the system, not by the user. The user's own messages are quoted, in full where space allowed.\n")
	}

	// Decide which turns are shown in detail: the most recent ones that fit.
	detailFrom := len(turns)
	detailed := make([]string, 0, handoffDetailTurns)
	used := 0
	for i := len(turns) - 1; i >= 0 && len(turns)-i <= handoffDetailTurns; i-- {
		block := renderHandoffTurn(turns[i], i == len(turns)-1)
		if len(detailed) > 0 && used+len(block) > handoffDetailBudget {
			break
		}
		detailed = append(detailed, block)
		used += len(block)
		detailFrom = i
	}

	// Where things are.
	var facts []string
	if src.Cwd != "" {
		facts = append(facts, "Working directory: "+src.Cwd)
	}
	if src.Branch != "" && src.GitState == "" {
		facts = append(facts, "Git branch: "+src.Branch)
	}
	if src.RecordPath != "" {
		facts = append(facts, "Full record of the previous conversation: "+src.RecordPath+" (read it if this summary lacks a detail you need)")
	}
	if src.SessionID != "" {
		facts = append(facts, "Previous session id: "+src.SessionID)
	}
	if n := len(turns); n > 0 {
		shown := n - detailFrom
		if shown >= n {
			facts = append(facts, fmt.Sprintf("Turns available to this summary: %d, all shown below.", n))
		} else {
			facts = append(facts, fmt.Sprintf("Turns available to this summary: %d. The last %d are shown in detail; earlier ones are outlined.", n, shown))
		}
	}
	// Turns the agent started on its own have no user message, so count turn ends as
	// well, and only speak up when a real share of the conversation is absent.
	have := len(turns)
	if turnEnds > have {
		have = turnEnds
	}
	if missing := src.TotalTurns - have; missing >= 3 && missing*5 >= src.TotalTurns {
		note := fmt.Sprintf("Incomplete: the conversation has had about %s, and %d of them are not in this summary.", plural(src.TotalTurns, "turn"), missing)
		if src.RecordPath != "" {
			note += " Read the full record above before relying on this summary."
		} else {
			note += " Ask the user for anything that seems to be missing."
		}
		facts = append(facts, note)
	}
	if len(facts) > 0 {
		sb.WriteString("\n## Where things are\n")
		for _, f := range facts {
			sb.WriteString("- " + f + "\n")
		}
	}
	if g := strings.TrimSpace(src.GitState); g != "" {
		sb.WriteString("\n## Workspace state (git)\n" + g + "\n")
	}
	if fl := renderHandoffFiles(cps); fl != "" {
		sb.WriteString("\n## Files changed during the conversation\n" + fl)
	}

	// Earlier turns: the original request in full, then an outline, newest first
	// when choosing what fits, oldest first when printed.
	if detailFrom > 0 {
		first := turns[0]
		if first.user != "" {
			sb.WriteString("\n## The original request\n" + clipMiddle(first.user, handoffUserCap) + "\n")
			if len(first.attach) > 0 {
				sb.WriteString("(attached: " + strings.Join(first.attach, ", ") + ")\n")
			}
			if r := lastOf(first.replies); r != "" {
				sb.WriteString("Assistant: " + compactLine(r, 400) + "\n")
			}
		}
		if outline, omitted := renderHandoffOutline(turns[1:detailFrom]); outline != "" || omitted > 0 {
			sb.WriteString("\n## Earlier turns (outline)\n")
			if omitted > 0 {
				sb.WriteString(fmt.Sprintf("(%s before these are left out; they are in the full record.)\n", plural(omitted, "older turn")))
			}
			sb.WriteString(outline)
		}
	}

	if len(detailed) > 0 {
		sb.WriteString("\n## Most recent turns (in detail)\n")
		for i := len(detailed) - 1; i >= 0; i-- {
			sb.WriteString(detailed[i])
		}
	}

	if len(queued) > 0 {
		sb.WriteString("\n## Messages the user queued that were never delivered\n")
		for _, q := range queued {
			sb.WriteString("- " + clipMiddle(q, handoffOutlineUser) + "\n")
		}
	}

	if !src.ContextOnly {
		sb.WriteString("\n## Now\nContinue this work from the state described above. Do not redo steps that are already done.")
		if src.RecordPath != "" {
			sb.WriteString(" If you need a detail that is not in this summary, read the full record before asking the user.")
		}
		sb.WriteString(" The user's next message follows.\n")
	}
	return sb.String()
}

// splitHandoffTurns groups transcript items into turns, each starting at a
// delivered user message. Messages still queued are returned separately, along
// with the number of completed turns the transcript records.
func splitHandoffTurns(items []*Item) (turns []handoffTurn, queued []string, turnEnds int) {
	cur := -1
	start := func() {
		turns = append(turns, handoffTurn{})
		cur = len(turns) - 1
	}
	for _, it := range items {
		if it == nil {
			continue
		}
		switch it.Kind {
		case "user":
			if it.State == "queued" {
				if t := strings.TrimSpace(it.Text); t != "" {
					queued = append(queued, t)
				}
				continue
			}
			start()
			turns[cur].user = strings.TrimSpace(it.Text)
			for _, b := range it.Blocks {
				name := firstNonEmpty(b.Name, filepath.Base(b.URI))
				if name == "" || name == "." {
					name = b.Type
				} else if b.Type != "" {
					name = b.Type + " " + name
				}
				turns[cur].attach = append(turns[cur].attach, name)
			}
		case "agent":
			if t := strings.TrimSpace(it.Text); t != "" {
				if cur < 0 {
					start()
				}
				turns[cur].replies = append(turns[cur].replies, t)
			}
		case "tool":
			if it.Tool == nil {
				continue
			}
			if cur < 0 {
				start()
			}
			if line := handoffToolLine(it.Tool); line != "" {
				turns[cur].steps = append(turns[cur].steps, line)
			} else {
				turns[cur].other++
			}
		case "notice":
			if cur >= 0 && it.Level == "error" {
				if t := strings.TrimSpace(it.Text); t != "" {
					turns[cur].errText = t
				}
			}
		case "turn":
			turnEnds++
			if cur >= 0 && it.Turn != nil {
				if e := strings.TrimSpace(it.Turn.Error); e != "" {
					turns[cur].errText = e
				}
				if it.Turn.StopReason == "cancelled" {
					turns[cur].stopped = true
				}
			}
		}
	}
	for i := range turns {
		turns[i].index = i + 1
	}
	return turns, queued, turnEnds
}

// handoffToolLine describes a tool call that changed something or ran a
// command. Reads and searches return "" and are only counted.
func handoffToolLine(t *Tool) string {
	title := compactLine(t.Title, 220)
	failed := t.Status == "failed" || t.Status == "error"
	suffix := ""
	if failed {
		suffix = " (failed)"
	}
	switch t.Kind {
	case "execute":
		cmd := strings.TrimPrefix(title, "$ ")
		if cmd == "" {
			return ""
		}
		return "ran `" + cmd + "`" + suffix
	case "edit":
		if title == "" {
			return ""
		}
		return "edited " + title + suffix
	case "delete":
		if title == "" {
			return ""
		}
		return "deleted " + title + suffix
	case "move":
		if title == "" {
			return ""
		}
		return "moved " + title + suffix
	}
	return ""
}

func renderHandoffTurn(t handoffTurn, latest bool) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\n### Turn %d\n", t.index))
	if t.user != "" {
		sb.WriteString("**User:**\n" + clipMiddle(t.user, handoffUserCap) + "\n")
	}
	if len(t.attach) > 0 {
		sb.WriteString("(attached: " + strings.Join(t.attach, ", ") + ")\n")
	}
	if len(t.steps) > 0 || t.other > 0 {
		sb.WriteString("**What the agent did:**\n")
		steps := t.steps
		if len(steps) > handoffStepLines {
			head := handoffStepLines / 4
			tail := handoffStepLines - head
			for _, s := range steps[:head] {
				sb.WriteString("- " + s + "\n")
			}
			sb.WriteString(fmt.Sprintf("- (%s not listed)\n", plural(len(steps)-head-tail, "more step")))
			steps = steps[len(steps)-tail:]
		}
		for _, s := range steps {
			sb.WriteString("- " + s + "\n")
		}
		if t.other > 0 {
			sb.WriteString(fmt.Sprintf("- plus %s (reads, searches and similar)\n", plural(t.other, "other tool call")))
		}
	}
	if n := len(t.replies); n > 0 {
		interim := t.replies[:n-1]
		if len(interim) > 6 {
			interim = interim[len(interim)-6:]
		}
		if len(interim) > 0 {
			sb.WriteString("**Assistant, along the way:**\n")
			for _, r := range interim {
				sb.WriteString("- " + compactLine(r, handoffInterimReply) + "\n")
			}
		}
		limit := handoffReplyCap
		if latest {
			limit = handoffLastReplyCap
		}
		sb.WriteString("**Assistant's reply:**\n" + clipMiddle(t.replies[n-1], limit) + "\n")
	}
	switch {
	case t.errText != "":
		sb.WriteString("**This turn ended with an error:** " + compactLine(t.errText, 400) + "\n")
	case t.stopped:
		sb.WriteString("**The user stopped this turn before it finished.**\n")
	case len(t.replies) == 0 && latest:
		sb.WriteString("**The agent had not replied yet when the conversation was handed off.**\n")
	}
	return sb.String()
}

// renderHandoffOutline lists earlier turns oldest first. It fills the budget
// from the most recent turn backwards, so what is dropped is the oldest.
func renderHandoffOutline(turns []handoffTurn) (text string, omitted int) {
	entries := make([]string, 0, len(turns))
	left := handoffOutlineBudget
	for i := len(turns) - 1; i >= 0; i-- {
		t := turns[i]
		full := fmt.Sprintf("%d. User: %s\n", t.index, firstNonEmpty(clipMiddle(t.user, handoffOutlineUser), "(no message)"))
		if r := lastOf(t.replies); r != "" {
			full += "   Assistant: " + compactLine(r, 300) + "\n"
		} else if t.errText != "" {
			full += "   (ended with an error: " + compactLine(t.errText, 200) + ")\n"
		}
		short := fmt.Sprintf("%d. User: %s\n", t.index, firstNonEmpty(compactLine(t.user, 200), "(no message)"))
		switch {
		case len(full) <= left:
			entries = append(entries, full)
			left -= len(full)
		case len(short) <= left:
			entries = append(entries, short)
			left -= len(short)
		default:
			omitted = i + 1
		}
		if omitted > 0 {
			break
		}
	}
	var sb strings.Builder
	for i := len(entries) - 1; i >= 0; i-- {
		sb.WriteString(entries[i])
	}
	return sb.String(), omitted
}

func renderHandoffFiles(cps []checkpoints.TurnCheckpoint) string {
	type agg struct {
		add, del int
		status   string
	}
	seen := map[string]*agg{}
	var order []string
	for _, cp := range cps {
		for _, f := range cp.Files {
			a := seen[f.Path]
			if a == nil {
				a = &agg{}
				seen[f.Path] = a
				order = append(order, f.Path)
			}
			a.add += f.Additions
			a.del += f.Deletions
			a.status = f.Status
		}
	}
	if len(order) == 0 {
		return ""
	}
	var sb strings.Builder
	shown := order
	if len(shown) > handoffFileLines {
		shown = shown[len(shown)-handoffFileLines:]
		sb.WriteString(fmt.Sprintf("(%s touched earlier are not listed.)\n", plural(len(order)-len(shown), "file")))
	}
	for _, p := range shown {
		a := seen[p]
		line := "- " + p + fmt.Sprintf(" (+%d -%d)", a.add, a.del)
		if a.status == "deleted" || a.status == "added" {
			line += ", " + a.status
		}
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func handoffAgentName(agent string) string {
	switch agent {
	case "agy":
		return "Antigravity (agy)"
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	}
	return agent
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func lastOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

// compactLine collapses whitespace and cuts s to at most max characters.
func compactLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if max > 1 && len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// clipMiddle keeps the start and the end of s when it is longer than max
// characters, since the opening states the task and the end states the result.
func clipMiddle(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	head := max * 2 / 3
	tail := max - head
	return string(r[:head]) + fmt.Sprintf("\n[… %d characters left out …]\n", len(r)-head-tail) + string(r[len(r)-tail:])
}

// agentRecordPath returns the path of the agent's own record of a conversation
// on this machine, or "" when there is none.
func (m *Manager) agentRecordPath(agent, id, codexThreadID, cwd string) string {
	if id == "" {
		return ""
	}
	switch m.driverOf(firstNonEmpty(agent, "agy")) {
	case "claude":
		if p, err := m.claudeTranscript(id, cwd); err == nil { // in whichever account's folder it is
			return p
		}
	case "codex":
		tid := firstNonEmpty(codexThreadID, id)
		if tid == codexFreshThread {
			return ""
		}
		if p, _, ok := codex.FindRolloutPath(tid, m.CodexHomes()...); ok {
			return p
		}
	case "agy":
		if m.cfg.AgyDataDir == "" {
			return ""
		}
		p := filepath.Join(m.cfg.AgyDataDir, "brain", id, ".system_generated", "logs", "transcript.jsonl")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// handoffGitState describes the working tree in dir in a few lines, or returns
// "" when dir is not a git repository.
func (m *Manager) handoffGitState(ctx context.Context, dir string) string {
	if dir == "" || m.Git == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	st, err := m.Git.Status(cctx, dir, false)
	if err != nil || !st.IsRepo {
		return ""
	}
	var sb strings.Builder
	branch := firstNonEmpty(st.Branch, "(detached HEAD)")
	sb.WriteString("- Branch: " + branch)
	if st.Upstream != "" {
		sb.WriteString(fmt.Sprintf(" (tracking %s, %d ahead, %d behind)", st.Upstream, st.Ahead, st.Behind))
	}
	sb.WriteString("\n")
	if st.MergeInProgress {
		sb.WriteString("- A merge is in progress.\n")
	}
	if st.RebaseInProgress {
		sb.WriteString("- A rebase is in progress.\n")
	}
	if len(st.Files) == 0 {
		sb.WriteString("- Working tree: clean, nothing uncommitted.\n")
	} else {
		sb.WriteString(fmt.Sprintf("- Uncommitted changes: %s (+%d -%d):\n", plural(len(st.Files), "file"), st.TotalAdd, st.TotalDel))
		files := st.Files
		const maxFiles = 30
		extra := 0
		if len(files) > maxFiles {
			extra = len(files) - maxFiles
			files = files[:maxFiles]
		}
		for _, f := range files {
			code := strings.TrimSpace(f.Staged + f.Unstaged)
			switch {
			case f.Conflicted:
				code = "conflict"
			case f.Untracked:
				code = "new"
			case code == "":
				code = "M"
			}
			sb.WriteString("  - " + code + " " + f.Path + "\n")
		}
		if extra > 0 {
			sb.WriteString(fmt.Sprintf("  - and %s\n", plural(extra, "more file")))
		}
	}
	cmd := exec.CommandContext(cctx, "git", "log", "--oneline", "-n", "5")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if out, err := cmd.Output(); err == nil {
		if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); len(lines) > 0 && lines[0] != "" {
			sb.WriteString("- Most recent commits:\n")
			for _, l := range lines {
				sb.WriteString("  - " + compactLine(l, 160) + "\n")
			}
		}
	}
	return sb.String()
}
