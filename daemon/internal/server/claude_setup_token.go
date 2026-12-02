package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"agentc/internal/core"
	"agentc/internal/term"
)

type claudeSetupTokenReq struct {
	Action string `json:"action"` // start | save | clear | status
	Token  string `json:"token"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func claudeSetupTokenOutputComplete(pane string) bool {
	low := strings.ToLower(pane)
	return strings.Contains(low, "store this token") ||
		strings.Contains(low, "export claude_code_oauth_token") ||
		strings.Contains(low, "you can revoke it later") ||
		strings.Contains(low, "long-lived authentication token created")
}

func (s *Server) activeSetupTokenTermID(ctx context.Context) string {
	if s.Terms == nil {
		return ""
	}
	terms, err := s.Terms.List(ctx)
	if err != nil {
		return ""
	}
	for _, tm := range terms {
		if tm.Name == "claude setup-token" && !tm.Dead {
			return tm.ID
		}
	}
	return ""
}

func (s *Server) handleClaudeSetupToken(ctx context.Context, in claudeSetupTokenReq) (any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		if strings.TrimSpace(in.Token) != "" {
			action = "save"
		} else {
			action = "start"
		}
	}

	switch action {
	case "status":
		auth := s.Mgr.ClaudeAuthStatus(ctx)
		return map[string]any{
			"auth":         auth,
			"configured":   auth.OAuthTokenConfigured,
			"activeTermId": s.activeSetupTokenTermID(ctx),
		}, nil

	case "save":
		if strings.TrimSpace(in.Token) == "" {
			return nil, errors.New("token is empty")
		}
		configured, err := s.Mgr.SaveClaudeOAuthToken(in.Token)
		if err != nil {
			return nil, err
		}
		auth := s.Mgr.ClaudeAuthStatus(ctx)
		return map[string]any{
			"ok":         true,
			"configured": configured,
			"auth":       auth,
			"message":    "Claude OAuth setup token saved securely",
		}, nil

	case "clear":
		configured, err := s.Mgr.SaveClaudeOAuthToken("")
		if err != nil {
			return nil, err
		}
		auth := s.Mgr.ClaudeAuthStatus(ctx)
		return map[string]any{
			"ok":         true,
			"configured": configured,
			"auth":       auth,
			"message":    "Cleared stored Claude OAuth setup token",
		}, nil

	case "start":
		if s.Terms == nil {
			return nil, errors.New("terminal manager is not available")
		}
		if existing, err := s.Terms.List(ctx); err == nil {
			for _, tm := range existing {
				if tm.Name == "claude setup-token" && !tm.Dead {
					tCopy := tm
					return map[string]any{
						"term":    &tCopy,
						"reused":  true,
						"status":  "running",
						"message": "Resumed active `claude setup-token` terminal",
					}, nil
				}
			}
		}
		bin := s.Mgr.ClaudeBin()
		if strings.TrimSpace(bin) == "" {
			bin = "claude"
		}
		cols := in.Cols
		if cols <= 0 {
			cols = 120
		}
		rows := in.Rows
		if rows <= 0 {
			rows = 32
		}
		// Unset any prior CLAUDE_CODE_OAUTH_TOKEN so `claude setup-token` runs a fresh login cleanly.
		cmd := "env -u CLAUDE_CODE_OAUTH_TOKEN " + shellSingleQuote(bin) + " setup-token"
		t, err := s.Terms.Create(ctx, term.CreateOpts{
			Kind:         "cmd",
			Command:      cmd,
			Name:         "claude setup-token",
			Cols:         cols,
			Rows:         rows,
			RemainOnExit: true,
		})
		if err != nil {
			return nil, err
		}
		terms, _ := s.Terms.List(ctx)
		s.Mgr.Hub().Broadcast("terms.changed", terms)
		go s.watchClaudeSetupTokenTerm(t.ID)
		return map[string]any{
			"term":    t,
			"reused":  false,
			"status":  "running",
			"message": "Started `claude setup-token` — complete login in the terminal and agentc will capture & save the token automatically",
		}, nil

	default:
		return nil, errors.New("unsupported action: expected start, save, clear, or status")
	}
}

func (s *Server) watchClaudeSetupTokenTerm(termID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var firstSeenTok string
	var firstSeenAt time.Time

	tryCapture := func(finalPass bool) bool {
		pane, err := s.Terms.CaptureJoined(ctx, termID, 120)
		if err != nil {
			return false
		}
		tok := core.ExtractClaudeSetupToken(pane)
		if tok == "" {
			return false
		}
		// Wait briefly for the completion footer (or 1.2s stability) so we never capture a half-printed token.
		if !finalPass && !claudeSetupTokenOutputComplete(pane) {
			if firstSeenTok != tok {
				firstSeenTok = tok
				firstSeenAt = time.Now()
				return false
			}
			if time.Since(firstSeenAt) < 1200*time.Millisecond {
				return false
			}
		}
		if _, err := s.Mgr.SaveClaudeOAuthToken(tok); err != nil {
			s.Mgr.Hub().Broadcast("claude.setupToken", map[string]any{
				"status":  "error",
				"termId":  termID,
				"message": "Failed to save captured token: " + err.Error(),
			})
			return true
		}
		auth := s.Mgr.ClaudeAuthStatus(ctx)
		s.Mgr.Hub().Broadcast("claude.setupToken", map[string]any{
			"status":     "saved",
			"termId":     termID,
			"configured": auth.OAuthTokenConfigured,
			"auth":       auth,
			"message":    "Claude OAuth setup token captured and saved securely to agentc",
		})
		return true
	}

	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if tryCapture(false) {
				return
			}
			tm, err := s.Terms.Get(ctx, termID)
			if err != nil {
				return // terminal was killed
			}
			if tm.Dead {
				if !tryCapture(true) {
					s.Mgr.Hub().Broadcast("claude.setupToken", map[string]any{
						"status":  "exited",
						"termId":  termID,
						"message": "`claude setup-token` exited without emitting a token",
					})
				}
				return
			}
		}
	}
}
