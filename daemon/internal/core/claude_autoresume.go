package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// Tunable timing constants (exported vars so unit tests can use fast clocks).
var (
	ClaudeAutoResumeBuffer   = 30 * time.Second
	ClaudeDefaultLimitWindow = 5 * time.Hour
	ClaudeMinRetryDelay      = 15 * time.Second
	ClaudeRestartGraceDelay  = 5 * time.Second
)

// ClaudeRateLimitInfo mirrors the rate_limit_info payload emitted by Claude Code
// on rate_limit_event and api_error_params.rate_limit_info frames.
type ClaudeRateLimitInfo struct {
	Status           string  `json:"status"`
	RateLimitType    string  `json:"rateLimitType"`
	ResetsAt         int64   `json:"resetsAt"`
	Utilization      float64 `json:"utilization"`
	IsUsingOverage   bool    `json:"isUsingOverage"`
	LowPriorityOffer string  `json:"lowPriorityOffer"`
}

// AutoResumeOptions configures or controls Claude 5-hour limit auto-resume on a session.
type AutoResumeOptions struct {
	Enabled       *bool   `json:"enabled,omitempty"`
	Schedule      bool    `json:"schedule,omitempty"`
	CancelPending bool    `json:"cancelPending,omitempty"`
	ResumeNow     bool    `json:"resumeNow,omitempty"`
	RunAt         int64   `json:"runAt,omitempty"`
	DelaySeconds  int     `json:"delaySeconds,omitempty"`
	Prompt        *string `json:"prompt,omitempty"`
}

func normalizeUnixMs(ts int64) int64 {
	if ts <= 0 {
		return 0
	}
	if ts < 1_000_000_000_000 {
		return ts * 1000
	}
	return ts
}

func looksLikeClaudeUsageLimit(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return false
	}
	if strings.Contains(low, "hit your limit") ||
		strings.Contains(low, "usage limit reached") ||
		strings.Contains(low, "5-hour limit") ||
		strings.Contains(low, "5 hour limit") ||
		strings.Contains(low, "session limit reached") ||
		strings.Contains(low, "claude ai usage limit") {
		return true
	}
	return strings.Contains(low, "rate limit") && strings.Contains(low, "reset")
}

func truncatePromptPreview(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

func formatResumeClock(atMs int64) string {
	t := time.UnixMilli(atMs).Local()
	return t.Format("3:04 PM")
}

func (s *Session) onClaudeRateLimit(params json.RawMessage) {
	s.mu.Lock()
	agent := s.meta.Agent
	s.mu.Unlock()
	s.m.setClaudeRateLimit(agent, params)

	var info ClaudeRateLimitInfo
	if json.Unmarshal(params, &info) != nil {
		return
	}

	var emit bool
	var save bool
	s.mu.Lock()
	if !s.isClaude() {
		s.mu.Unlock()
		return
	}
	offer := strings.EqualFold(strings.TrimSpace(info.LowPriorityOffer), "treatment")
	if offer != s.meta.LowPriorityOffer {
		s.meta.LowPriorityOffer = offer
		emit, save = true, true
	}
	status := strings.ToLower(strings.TrimSpace(info.Status))
	switch status {
	case "rejected":
		if !info.IsUsingOverage {
			resetMs := normalizeUnixMs(info.ResetsAt)
			limitType := strings.TrimSpace(info.RateLimitType)
			if limitType == "" {
				limitType = "five_hour"
			}
			if resetMs != s.meta.RateLimitedUntil || limitType != s.meta.RateLimitType {
				s.meta.RateLimitedUntil = resetMs
				s.meta.RateLimitType = limitType
				emit, save = true, true
			}
			s.turnHitRateLimit = true
			// If the turn already ended with an error right before this event arrived,
			// arm auto-resume now with the exact reset timestamp.
			if s.inflight == 0 && s.meta.AutoResumeEnabled && s.meta.AutoResumeAt == 0 &&
				(limitType == "" || limitType == "five_hour") &&
				s.meta.LastError != "" && looksLikeClaudeUsageLimit(s.meta.LastError) {
				atMs := s.computeAutoResumeTimeLocked(0, 0)
				prompt := s.resolveAutoResumePromptLocked()
				s.armAutoResumeLocked(atMs, prompt, limitType)
				emit, save = true, true
			}
		}
	case "allowed":
		if s.meta.RateLimitedUntil != 0 || s.meta.RateLimitType != "" || s.meta.LowPriorityOffer {
			s.meta.RateLimitedUntil = 0
			s.meta.RateLimitType = ""
			s.meta.LowPriorityOffer = false
			emit, save = true, true
		}
	}
	s.mu.Unlock()
	if emit {
		s.emit()
	}
	if save {
		s.m.saveSession(s)
	}
}

func (s *Session) onClaudeAPIError(params json.RawMessage) {
	var e struct {
		Error     string `json:"error"`
		Text      string `json:"text"`
		Synthetic bool   `json:"synthetic"`
	}
	if json.Unmarshal(params, &e) != nil {
		return
	}
	s.mu.Lock()
	if e.Synthetic {
		s.turnSawSyntheticError = true
	}
	if strings.EqualFold(e.Error, "rate_limit") || looksLikeClaudeUsageLimit(e.Text) {
		s.turnHitRateLimit = true
	}
	s.mu.Unlock()
}

func (s *Session) resolveAutoResumePromptLocked() string {
	if custom := strings.TrimSpace(s.meta.AutoResumePrompt); custom != "" {
		return custom
	}
	if blocked := strings.TrimSpace(s.meta.LastBlockedPrompt); blocked != "" {
		return blocked
	}
	return "Continue"
}

// ResolveLowPriorityContinuePrompt returns the best follow-up prompt to send after
// /low-priority activates in an interactive terminal (custom > blocked prompt > "Continue").
func (s *Session) ResolveLowPriorityContinuePrompt() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveAutoResumePromptLocked()
}

func (s *Session) computeAutoResumeTimeLocked(explicitRunAt int64, delaySeconds int) int64 {
	nowMs := now()
	if explicitRunAt > 0 {
		minAt := nowMs + ClaudeMinRetryDelay.Milliseconds()
		if explicitRunAt < minAt {
			return minAt
		}
		return explicitRunAt
	}
	if delaySeconds > 0 {
		return nowMs + int64(delaySeconds)*1000
	}
	if s.meta.RateLimitedUntil > nowMs {
		return s.meta.RateLimitedUntil + ClaudeAutoResumeBuffer.Milliseconds()
	}
	return nowMs + ClaudeDefaultLimitWindow.Milliseconds()
}

// handleClaudeTurnAutoResumeLocked runs under s.mu at the end of a Claude turn (when inflight == 0).
// Returns an enriched notification body when auto-resume was armed.
func (s *Session) handleClaudeTurnAutoResumeLocked(turnErr error, cancelled bool) string {
	hitRateLimit := s.turnHitRateLimit || (turnErr != nil && looksLikeClaudeUsageLimit(turnErr.Error()))
	hadRealOut := s.turnHadRealOutput
	userText := strings.TrimSpace(s.turnUserText)
	s.turnHitRateLimit = false
	s.turnHadRealOutput = false
	s.turnSawSyntheticError = false
	s.turnUserText = ""

	if cancelled {
		return ""
	}
	if !hitRateLimit {
		if turnErr == nil {
			s.meta.RateLimitedUntil = 0
			s.meta.RateLimitType = ""
			s.meta.LowPriorityOffer = false
			s.meta.LastBlockedPrompt = ""
		}
		return ""
	}

	if !hadRealOut && userText != "" && !strings.HasPrefix(userText, "/") {
		s.meta.LastBlockedPrompt = userText
	} else {
		s.meta.LastBlockedPrompt = ""
	}
	if s.meta.RateLimitType == "" {
		s.meta.RateLimitType = "five_hour"
	}
	if s.meta.RateLimitedUntil <= now() && s.meta.RateLimitType == "five_hour" {
		s.meta.RateLimitedUntil = now() + ClaudeDefaultLimitWindow.Milliseconds()
	}

	// Only auto-arm automatically on 5-hour session limits (weekly multi-day walls still show in UI for manual scheduling).
	if !s.meta.AutoResumeEnabled || (s.meta.RateLimitType != "" && s.meta.RateLimitType != "five_hour") {
		return ""
	}
	atMs := s.computeAutoResumeTimeLocked(0, 0)
	prompt := s.resolveAutoResumePromptLocked()
	s.armAutoResumeLocked(atMs, prompt, s.meta.RateLimitType)
	return fmt.Sprintf("5-hour limit reached · auto-resume scheduled for %s (will send %q)", formatResumeClock(atMs), truncatePromptPreview(prompt, 60))
}

func (s *Session) armAutoResumeLocked(atMs int64, promptText, reason string) {
	if s.autoResumeTimer != nil {
		s.autoResumeTimer.Stop()
		s.autoResumeTimer = nil
	}
	if strings.TrimSpace(promptText) == "" {
		promptText = "Continue"
	}
	s.meta.AutoResumeAt = atMs
	s.meta.AutoResumePending = promptText
	s.meta.AutoResumeReason = firstNonEmpty(reason, "five_hour")
	s.scheduleAutoResumeTimerLocked(false)
	s.queueOpsLocked(s.tr.AddNotice("info", fmt.Sprintf(
		"Auto-resume scheduled for %s · will send %q",
		formatResumeClock(atMs), truncatePromptPreview(promptText, 80),
	)))
	s.scheduleSaveLocked()
}

func (s *Session) cancelPendingAutoResumeLocked() bool {
	had := s.meta.AutoResumeAt > 0 || s.autoResumeTimer != nil
	if s.autoResumeTimer != nil {
		s.autoResumeTimer.Stop()
		s.autoResumeTimer = nil
	}
	if s.meta.AutoResumeAt > 0 || s.meta.AutoResumePending != "" || s.meta.AutoResumeReason != "" {
		s.meta.AutoResumeAt = 0
		s.meta.AutoResumePending = ""
		s.meta.AutoResumeReason = ""
		s.scheduleSaveLocked()
	}
	return had
}

func (s *Session) scheduleAutoResumeTimerLocked(fromRestart bool) {
	if s.autoResumeTimer != nil {
		s.autoResumeTimer.Stop()
		s.autoResumeTimer = nil
	}
	if s.meta.AutoResumeAt <= 0 || s.removed || s.m == nil || s.m.isStopped() {
		return
	}
	delay := time.Until(time.UnixMilli(s.meta.AutoResumeAt))
	if delay < 0 {
		if fromRestart {
			delay = ClaudeRestartGraceDelay
		} else {
			delay = 0
		}
	}
	s.autoResumeTimer = time.AfterFunc(delay, s.fireAutoResume)
}

func (s *Session) restoreAutoResumeTimer() {
	s.mu.Lock()
	if s.isClaude() && s.meta.AutoResumeAt > 0 {
		s.scheduleAutoResumeTimerLocked(true)
	}
	s.mu.Unlock()
}

func (s *Session) fireAutoResume() {
	s.mu.Lock()
	if s.removed || s.m == nil || s.m.isStopped() || s.meta.AutoResumeAt == 0 {
		s.autoResumeTimer = nil
		s.mu.Unlock()
		return
	}
	s.autoResumeTimer = nil
	// If the session is already busy (e.g. user resumed manually), skip cleanly.
	if s.inflight > 0 || s.startWait != nil {
		s.meta.AutoResumeAt = 0
		s.meta.AutoResumePending = ""
		s.meta.AutoResumeReason = ""
		s.mu.Unlock()
		s.emit()
		s.m.saveSession(s)
		return
	}
	id := s.meta.ID
	title := firstNonEmpty(s.meta.Title, "Claude session")
	promptText := strings.TrimSpace(s.meta.AutoResumePending)
	if promptText == "" {
		promptText = s.resolveAutoResumePromptLocked()
	}
	s.meta.AutoResumeAt = 0
	s.meta.AutoResumePending = ""
	s.meta.AutoResumeReason = ""
	s.meta.RateLimitedUntil = 0
	s.meta.RateLimitType = ""
	s.meta.LowPriorityOffer = false
	s.mu.Unlock()

	// Do not fight an interactive Claude Code terminal running the same conversation.
	if s.m.claudeLiveElsewhere(id) != nil {
		s.mu.Lock()
		s.queueOpsLocked(s.tr.AddNotice("info", "Auto-resume skipped: this Claude conversation is currently open in a terminal."))
		s.mu.Unlock()
		s.emit()
		s.m.saveSession(s)
		return
	}

	s.mu.Lock()
	s.queueOpsLocked(s.tr.AddNotice("info", fmt.Sprintf("5-hour limit reset · auto-resuming with %q", truncatePromptPreview(promptText, 80))))
	s.mu.Unlock()
	s.emit()
	s.m.saveSession(s)
	s.m.notify(Notification{
		SessionID: id,
		Kind:      "progress",
		Title:     title,
		Body:      fmt.Sprintf("Auto-resuming Claude after 5-hour limit reset (%q)", truncatePromptPreview(promptText, 60)),
	})

	if _, err := s.Prompt(PromptInput{Text: promptText}); err != nil {
		log.Printf("session %s: auto-resume prompt failed: %v", id, err)
		s.mu.Lock()
		s.queueOpsLocked(s.tr.AddNotice("error", "Auto-resume failed: "+err.Error()))
		s.meta.LastError = "Auto-resume failed: " + err.Error()
		s.mu.Unlock()
		s.emit()
		s.m.saveSession(s)
	}
}

// ConfigureAutoResume updates per-session auto-resume settings or arms/cancels/triggers a resume.
func (s *Session) ConfigureAutoResume(opts AutoResumeOptions) (Summary, error) {
	s.mu.Lock()
	if !s.isClaude() {
		s.mu.Unlock()
		return Summary{}, errors.New("auto-resume is only supported for Claude Code sessions")
	}
	if opts.Prompt != nil {
		s.meta.AutoResumePrompt = strings.TrimSpace(*opts.Prompt)
		if s.meta.AutoResumeAt > 0 {
			s.meta.AutoResumePending = s.resolveAutoResumePromptLocked()
		}
		s.scheduleSaveLocked()
	}
	if opts.Enabled != nil {
		s.meta.AutoResumeEnabled = *opts.Enabled
		if !*opts.Enabled {
			if s.cancelPendingAutoResumeLocked() {
				s.queueOpsLocked(s.tr.AddNotice("info", "Auto-resume disabled and pending timer cancelled."))
			}
		} else if s.meta.RateLimitedUntil > now() && s.meta.AutoResumeAt == 0 && s.inflight == 0 {
			atMs := s.computeAutoResumeTimeLocked(opts.RunAt, opts.DelaySeconds)
			prompt := s.resolveAutoResumePromptLocked()
			s.armAutoResumeLocked(atMs, prompt, firstNonEmpty(s.meta.RateLimitType, "five_hour"))
		}
		s.scheduleSaveLocked()
	}
	if opts.CancelPending {
		if s.cancelPendingAutoResumeLocked() {
			s.queueOpsLocked(s.tr.AddNotice("info", "Pending auto-resume cancelled."))
		}
	}
	if opts.Schedule && !opts.ResumeNow {
		s.meta.AutoResumeEnabled = true
		atMs := s.computeAutoResumeTimeLocked(opts.RunAt, opts.DelaySeconds)
		prompt := s.resolveAutoResumePromptLocked()
		s.armAutoResumeLocked(atMs, prompt, firstNonEmpty(s.meta.RateLimitType, "manual"))
	}
	var resumePrompt string
	triggerNow := false
	if opts.ResumeNow {
		if s.inflight > 0 || s.startWait != nil {
			s.mu.Unlock()
			return Summary{}, errors.New("session is already running")
		}
		resumePrompt = strings.TrimSpace(s.meta.AutoResumePending)
		if resumePrompt == "" {
			resumePrompt = s.resolveAutoResumePromptLocked()
		}
		s.cancelPendingAutoResumeLocked()
		s.meta.RateLimitedUntil = 0
		s.meta.RateLimitType = ""
		s.meta.LowPriorityOffer = false
		triggerNow = true
	}
	sum := s.summaryLocked()
	s.mu.Unlock()

	s.emit()
	s.m.saveSession(s)

	if triggerNow {
		if _, err := s.Prompt(PromptInput{Text: resumePrompt}); err != nil {
			return s.Summary(), err
		}
		return s.Summary(), nil
	}
	return sum, nil
}

// AddNotice appends an informational/warning/error notice into the session transcript.
func (s *Session) AddNotice(level, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	s.mu.Lock()
	s.queueOpsLocked(s.tr.AddNotice(firstNonEmpty(level, "info"), text))
	s.mu.Unlock()
	s.emit()
}

// ClearPendingAutoResume cancels any armed auto-resume timer (used when handing off to a terminal).
func (s *Session) ClearPendingAutoResume() bool {
	s.mu.Lock()
	had := s.cancelPendingAutoResumeLocked()
	s.mu.Unlock()
	if had {
		s.emit()
		s.m.saveSession(s)
	}
	return had
}

// WasRecentlyRateLimited reports whether this session currently has an active or recent rate-limit wall.
func (s *Session) WasRecentlyRateLimited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.RateLimitedUntil > now() || looksLikeClaudeUsageLimit(s.meta.LastError)
}
