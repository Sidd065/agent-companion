package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"agentc/internal/core"
	"agentc/internal/term"
)

type claudeLowPriorityReq struct {
	ID              string   `json:"id"`
	Cols            int      `json:"cols"`
	Rows            int      `json:"rows"`
	SkipPermissions *bool    `json:"skipPermissions"`
	Args            []string `json:"args"`
	SendContinue    *bool    `json:"sendContinue"`
	ContinuePrompt  string   `json:"continuePrompt"`
}

func (s *Server) handleClaudeLowPriority(ctx context.Context, in claudeLowPriorityReq) (any, error) {
	if s.Terms == nil {
		return nil, errors.New("terminal manager is not available")
	}
	ss, err := s.session(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	sum := ss.Summary()
	if !s.Mgr.IsClaudeAgent(sum.Agent) {
		return nil, errors.New("/low-priority is only supported for Claude Code sessions")
	}
	if sum.State == "running" || sum.State == "waiting" {
		return nil, errors.New("the session is busy; stop it first")
	}

	// If a managed agentc Claude terminal is already open for this conversation, reuse it
	// so running /low-priority again toggles lower-priority mode in that terminal.
	if existing, err := s.Terms.List(ctx); err == nil {
		for _, tm := range existing {
			if tm.Kind == "claude" && tm.ConvID == sum.ID && !tm.Dead {
				if err := s.Terms.SendKeys(ctx, tm.ID, "/low-priority", true); err != nil {
					return nil, err
				}
				ss.AddNotice("info", "Sent /low-priority to the active Claude terminal.")
				tCopy := tm
				return map[string]any{
					"term":    &tCopy,
					"reused":  true,
					"message": "Sent /low-priority to the active Claude terminal",
				}, nil
			}
		}
	}

	if s.Mgr.ClaudeOpenElsewhere(sum.ID) {
		return nil, errors.New("this conversation is open in another Claude Code process outside agentc; run /low-priority there or close it first")
	}

	wasLimited := ss.WasRecentlyRateLimited()
	sendContinue := in.SendContinue == nil || *in.SendContinue
	continueText := strings.TrimSpace(in.ContinuePrompt)
	if continueText == "" {
		continueText = ss.ResolveLowPriorityContinuePrompt()
	}

	ss.ClearPendingAutoResume()
	ss.Hibernate() // release headless claude -p before opening interactive TUI

	skip := sum.SkipPerms
	if in.SkipPermissions != nil {
		skip = *in.SkipPermissions
	}
	title := strings.TrimSpace(sum.Title)
	if title == "" {
		title = "session"
	}
	t, err := s.Terms.Create(ctx, term.CreateOpts{
		Kind:    "claude",
		Account: sum.Agent,
		Cwd:     sum.Cwd,
		ConvID:  sum.ID,
		Name:    "claude (low-priority) · " + title,
		Cols:    in.Cols,
		Rows:    in.Rows,
		Skip:    &skip,
		Args:    in.Args,
	})
	if err != nil {
		return nil, err
	}
	terms, _ := s.Terms.List(ctx)
	s.Mgr.Hub().Broadcast("terms.changed", terms)
	ss.AddNotice("info", "Handed off to interactive Claude terminal to run /low-priority (chat will live-follow the transcript).")

	go s.driveClaudeLowPriorityTerm(ss, t.ID, sendContinue, continueText, wasLimited)

	return map[string]any{
		"term":    t,
		"reused":  false,
		"message": "Opened Claude in interactive terminal and sending /low-priority",
	}, nil
}

// claudeTUIPromptState inspects captured tmux pane text for interactive Claude Code readiness.
func claudeTUIPromptState(pane string) (ready bool, trustPrompt bool) {
	low := strings.ToLower(pane)
	if strings.Contains(low, "trust this folder") || strings.Contains(low, "quick safety check") {
		return false, true
	}
	if strings.Contains(low, "shift+tab") ||
		strings.Contains(low, "? for shortcuts") ||
		strings.Contains(low, "bypass permissions") ||
		strings.Contains(low, "accept edits") ||
		strings.Contains(low, "plan mode") ||
		strings.Contains(low, "continue now at lower priority") ||
		strings.Contains(low, "you've hit your limit") {
		return true, false
	}
	return false, false
}

// classifyLowPriorityPane interprets the Claude Code interactive TUI output after sending /low-priority.
func classifyLowPriorityPane(pane string) string {
	low := strings.ToLower(pane)
	switch {
	case strings.Contains(low, "continuing now at lower priority") ||
		strings.Contains(low, "lower-priority mode is back on") ||
		strings.Contains(low, "lower priority until"):
		return "activated"
	case strings.Contains(low, "used this week's lower-priority allowance") ||
		strings.Contains(low, "lower-priority mode is taking a break"):
		return "exhausted"
	case strings.Contains(low, "lower-priority mode is off.") ||
		strings.Contains(low, "lower-priority mode is off ") ||
		strings.HasSuffix(strings.TrimSpace(low), "lower-priority mode is off"):
		return "off"
	case strings.Contains(low, "lower-priority mode isn't available right now"):
		return "unavailable"
	case strings.Contains(low, "unknown command: /low-priority"):
		return "unknown"
	default:
		return ""
	}
}

func paneHasUnsubmittedLowPriority(pane string) bool {
	for _, line := range strings.Split(pane, "\n") {
		trimmed := strings.TrimSpace(line)
		if (strings.HasPrefix(trimmed, "❯") || strings.HasPrefix(trimmed, ">")) &&
			strings.Contains(trimmed, "/low-priority") {
			return true
		}
	}
	return false
}

func (s *Server) driveClaudeLowPriorityTerm(ss *core.Session, termID string, sendContinue bool, continueText string, wasLimited bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Wait until Claude Code's interactive TUI finishes starting up.
	ready := false
	for i := 0; i < 60; i++ {
		if ctx.Err() != nil {
			return
		}
		pane, err := s.Terms.Capture(ctx, termID, 40)
		if err != nil {
			return // terminal exited or killed
		}
		isReady, isTrust := claudeTUIPromptState(pane)
		if isTrust {
			ss.AddNotice("warn", "Claude terminal is waiting for workspace trust confirmation — confirm it in the terminal tab, then run /low-priority.")
			return
		}
		if isReady {
			ready = true
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	if !ready {
		ss.AddNotice("warn", "Claude terminal took too long to initialize — run /low-priority directly in the terminal tab once ready.")
		return
	}

	// Small settle pause before typing into Ink composer.
	time.Sleep(350 * time.Millisecond)

	// 2. Send /low-priority + Enter.
	if err := s.Terms.SendKeys(ctx, termID, "/low-priority", true); err != nil {
		ss.AddNotice("error", "Failed to send /low-priority to Claude terminal: "+err.Error())
		return
	}
	time.Sleep(600 * time.Millisecond)
	if pane, err := s.Terms.Capture(ctx, termID, 30); err == nil && paneHasUnsubmittedLowPriority(pane) {
		_ = s.Terms.SendKeys(ctx, termID, "", true)
	}

	// 3. Observe outcome.
	outcome := ""
	for i := 0; i < 6; i++ {
		time.Sleep(500 * time.Millisecond)
		pane, err := s.Terms.Capture(ctx, termID, 40)
		if err != nil {
			return
		}
		outcome = classifyLowPriorityPane(pane)
		if outcome != "" {
			break
		}
	}

	switch outcome {
	case "activated":
		ss.AddNotice("info", "Lower-priority mode activated in Claude terminal (uses weekly limit).")
		if sendContinue && continueText != "" {
			time.Sleep(600 * time.Millisecond)
			_ = s.Terms.SendKeys(ctx, termID, continueText, true)
		}
	case "off":
		ss.AddNotice("info", "Lower-priority mode turned off in Claude terminal.")
	case "exhausted":
		ss.AddNotice("warn", "Claude lower-priority allowance is exhausted or cooling off — see the terminal tab for details.")
	case "unknown":
		ss.AddNotice("warn", "Claude CLI reported '/low-priority' is not enabled on this account/build (see terminal tab). Auto-resume at 5h reset remains available.")
	case "unavailable":
		// A fresh interactive `claude --resume` process has not observed the 5h wall in memory yet.
		// Sending the continue prompt triggers a live quota check (either succeeds immediately or
		// receives Anthropic's 5h wall + lowPriorityOffer so /low-priority can activate).
		if wasLimited && sendContinue && continueText != "" {
			ss.AddNotice("info", "Probing live 5h limit in Claude terminal so /low-priority can activate...")
			_ = s.Terms.SendKeys(ctx, termID, continueText, true)
			for i := 0; i < 20; i++ {
				time.Sleep(500 * time.Millisecond)
				pane, err := s.Terms.Capture(ctx, termID, 40)
				if err != nil {
					return
				}
				low := strings.ToLower(pane)
				if strings.Contains(low, "/low-priority") && (strings.Contains(low, "lower priority") || strings.Contains(low, "hit your limit")) {
					time.Sleep(400 * time.Millisecond)
					_ = s.Terms.SendKeys(ctx, termID, "/low-priority", true)
					time.Sleep(1500 * time.Millisecond)
					if p2, err := s.Terms.Capture(ctx, termID, 40); err == nil && classifyLowPriorityPane(p2) == "activated" {
						ss.AddNotice("info", "Lower-priority mode activated in Claude terminal; continuing...")
						time.Sleep(500 * time.Millisecond)
						_ = s.Terms.SendKeys(ctx, termID, continueText, true)
					}
					return
				}
			}
		} else {
			ss.AddNotice("info", "Claude reported lower-priority mode isn't available right now (only offered after hitting a 5-hour limit). Terminal remains open.")
		}
	}
}
