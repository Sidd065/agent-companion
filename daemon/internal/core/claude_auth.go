package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"agentc/internal/providers"
)

var (
	claudeOAuthTokenPrefixRe = regexp.MustCompile(`sk-ant-oat[0-9]{2}-[A-Za-z0-9_-]+`)
	claudeTokenContLineRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{4,}$`)
)

// ClaudeAuthInfo summarizes Claude Code authentication status without exposing secrets.
type ClaudeAuthInfo struct {
	LoggedIn             bool   `json:"loggedIn"`
	AuthMethod           string `json:"authMethod,omitempty"`
	APIProvider          string `json:"apiProvider,omitempty"`
	Email                string `json:"email,omitempty"`
	OrgName              string `json:"orgName,omitempty"`
	SubscriptionType     string `json:"subscriptionType,omitempty"`
	PlanTier             string `json:"planTier,omitempty"`
	LoginExpiresAt       string `json:"loginExpiresAt,omitempty"`
	OAuthTokenConfigured bool   `json:"oauthTokenConfigured"`
	OAuthTokenSource     string `json:"oauthTokenSource,omitempty"`
	Error                string `json:"error,omitempty"`
}

func isPlaceholderClaudeToken(tok string) bool {
	low := strings.ToLower(tok)
	if len(tok) < 24 {
		return true
	}
	if strings.Contains(low, "xyz") && len(tok) < 32 {
		return true
	}
	if strings.Contains(low, "example") || strings.Contains(low, "placeholder") || strings.Contains(low, "<token>") {
		return true
	}
	return false
}

// ExtractClaudeSetupToken extracts a `sk-ant-oat01-...` token from `claude setup-token`
// terminal output or pasted text, stripping ANSI codes and rejoining soft-wrapped lines.
func ExtractClaudeSetupToken(raw string) string {
	clean := agyANSIRe.ReplaceAllString(raw, "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	lines := strings.Split(clean, "\n")

	for i, line := range lines {
		loc := claudeOAuthTokenPrefixRe.FindStringIndex(line)
		if loc == nil {
			continue
		}
		tok := line[loc[0]:loc[1]]
		// If the token reached the end of this terminal line, join any immediate
		// continuation lines consisting solely of token characters (soft wrap).
		tail := strings.TrimSpace(line[loc[1]:])
		if tail == "" || tail == `"` || tail == `'` {
			for j := i + 1; j < len(lines) && j <= i+4; j++ {
				next := strings.TrimSpace(lines[j])
				if next == "" {
					break
				}
				if claudeTokenContLineRe.MatchString(next) && !strings.HasPrefix(next, "sk-ant-") {
					tok += next
				} else {
					break
				}
			}
		}
		tok = strings.TrimRight(tok, `"'.,;`)
		if !isPlaceholderClaudeToken(tok) {
			return tok
		}
	}
	return ""
}

// NormalizeClaudeSetupTokenInput accepts a raw token, an `export CLAUDE_CODE_OAUTH_TOKEN=...`
// line, or full `claude setup-token` terminal output, returning a clean token string (or "" to clear).
func NormalizeClaudeSetupTokenInput(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == providers.RedactedSecret {
		return "", errors.New("paste a new CLAUDE_CODE_OAUTH_TOKEN rather than the redacted placeholder")
	}
	if extracted := ExtractClaudeSetupToken(trimmed); extracted != "" {
		return extracted, nil
	}
	single := strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
	single = strings.TrimSpace(strings.TrimPrefix(single, "CLAUDE_CODE_OAUTH_TOKEN="))
	single = strings.Trim(single, `"'`)
	single = strings.TrimSpace(single)
	if single == "" {
		return "", nil
	}
	if strings.ContainsAny(single, " \t\r\n") {
		return "", errors.New("could not find a valid Claude setup token (expected sk-ant-oat01-...)")
	}
	if len(single) < 16 {
		return "", errors.New("token looks too short (expected sk-ant-oat01-... from `claude setup-token`)")
	}
	return single, nil
}

// ClaudeOAuthTokenWithSource resolves the active CLAUDE_CODE_OAUTH_TOKEN in memory
// without logging it, along with its source ("providers", "config", "env", "file", or "").
func (m *Manager) ClaudeOAuthTokenWithSource() (string, string) {
	if m.Providers != nil {
		if pc, ok := m.Providers.Get("claude"); ok && pc.Env != nil {
			if v := strings.TrimSpace(pc.Env["CLAUDE_CODE_OAUTH_TOKEN"]); v != "" && v != providers.RedactedSecret {
				return v, "providers"
			}
		}
	}
	if v := strings.TrimSpace(m.cfg.ClaudeOAuthToken); v != "" && v != providers.RedactedSecret {
		return v, "config"
	}
	if m.cfg.Env != nil {
		if v := strings.TrimSpace(m.cfg.Env["CLAUDE_CODE_OAUTH_TOKEN"]); v != "" && v != providers.RedactedSecret {
			return v, "config"
		}
	}
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")); v != "" && v != providers.RedactedSecret {
		return v, "env"
	}
	if f := strings.TrimSpace(m.cfg.ClaudeOAuthTokenFile); f != "" {
		if v := readTrimmedEnvKeyFile(expandHome(f, m.cfg.HomeDir), "CLAUDE_CODE_OAUTH_TOKEN"); v != "" {
			return v, "file"
		}
	}
	if f := strings.TrimSpace(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN_FILE")); f != "" {
		if v := readTrimmedEnvKeyFile(expandHome(f, m.cfg.HomeDir), "CLAUDE_CODE_OAUTH_TOKEN"); v != "" {
			return v, "file"
		}
	}
	return "", ""
}

// ClaudeOAuthToken resolves the active CLAUDE_CODE_OAUTH_TOKEN in memory without logging it.
func (m *Manager) ClaudeOAuthToken() string {
	tok, _ := m.ClaudeOAuthTokenWithSource()
	return tok
}

// ClaudeOAuthTokenConfigured reports whether a CLAUDE_CODE_OAUTH_TOKEN is available to the daemon.
func (m *Manager) ClaudeOAuthTokenConfigured() bool {
	return m.ClaudeOAuthToken() != ""
}

// ClaudeTermEnv builds extra environment variables passed to managed interactive Claude terminals of the
// default account (ClaudeTermEnvOf).
func (m *Manager) ClaudeTermEnv() map[string]string { return m.ClaudeTermEnvOf("claude") }

// ClaudeTermEnvOf is what a Claude terminal of an account gets on top of the terminals' own environment:
// the account's variables and, for another account than the default one, its folder, with the credentials
// it does not set itself cleared (a terminal inherits the daemon's).
func (m *Manager) ClaudeTermEnvOf(account string) map[string]string {
	a := m.claudeAccount(account)
	out := map[string]string{}
	for k, v := range a.Env {
		if strings.TrimSpace(k) != "" && v != "" && v != providers.RedactedSecret {
			out[k] = v
		}
	}
	if a.Default {
		if tok := m.ClaudeOAuthToken(); tok != "" {
			out["CLAUDE_CODE_OAUTH_TOKEN"] = tok
		}
	} else {
		out["CLAUDE_CONFIG_DIR"] = a.Dir
		for _, k := range credentialVars {
			if _, set := out[k]; !set {
				out[k] = ""
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SaveClaudeOAuthToken persists (or clears when raw == "") CLAUDE_CODE_OAUTH_TOKEN
// in providers.json under "claude" (mode 0600, redacted in RPCs) and refreshes provider caches.
func (m *Manager) SaveClaudeOAuthToken(raw string) (bool, error) {
	if m.Providers == nil {
		return false, errors.New("provider store unavailable")
	}
	tok, err := NormalizeClaudeSetupTokenInput(raw)
	if err != nil {
		return false, err
	}
	existing, hasExisting := m.Providers.Get("claude")
	pc := providers.ProviderConfig{
		ID:      "claude",
		Name:    "Claude Code",
		Driver:  "claude",
		Enabled: true,
		Builtin: true,
		Env:     map[string]string{},
	}
	if hasExisting {
		pc = existing.Clone()
		if pc.Env == nil {
			pc.Env = map[string]string{}
		}
	}
	if tok == "" {
		pc.Env["CLAUDE_CODE_OAUTH_TOKEN"] = ""
	} else {
		pc.Env["CLAUDE_CODE_OAUTH_TOKEN"] = tok
	}
	if _, err := m.Providers.Upsert(pc); err != nil {
		return false, err
	}
	m.OnProviderUpdated("claude")
	return m.ClaudeOAuthTokenConfigured(), nil
}

// ClaudeAuthStatus queries `claude auth status` with the daemon's Claude environment
// and returns parsed authentication metadata without exposing any raw token.
func (m *Manager) ClaudeAuthStatus(ctx context.Context) ClaudeAuthInfo {
	return m.ClaudeAuthStatusOf(ctx, "claude")
}

// ClaudeAuthStatusOf is who an account is signed in as (`claude auth status` in its folder).
func (m *Manager) ClaudeAuthStatusOf(ctx context.Context, account string) ClaudeAuthInfo {
	a := m.claudeAccount(account)
	var out ClaudeAuthInfo
	if a.Default {
		tok, src := m.ClaudeOAuthTokenWithSource()
		out.OAuthTokenConfigured, out.OAuthTokenSource = tok != "", src
	} else if strings.TrimSpace(a.Env["CLAUDE_CODE_OAUTH_TOKEN"]) != "" {
		out.OAuthTokenConfigured, out.OAuthTokenSource = true, "providers"
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, m.claudeBinOf(a.ID), "auth", "status")
	cmd.Env = m.claudeEnvOf(a.ID)
	raw, err := cmd.CombinedOutput()
	var parsed struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		APIProvider      string `json:"apiProvider"`
		Email            string `json:"email"`
		OrgName          string `json:"orgName"`
		SubscriptionType string `json:"subscriptionType"`
		PlanTier         string `json:"planTier"`
		LoginExpiresAt   string `json:"loginExpiresAt"`
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(raw), &parsed); jerr == nil {
		out.LoggedIn = parsed.LoggedIn
		out.AuthMethod = parsed.AuthMethod
		out.APIProvider = parsed.APIProvider
		out.Email = parsed.Email
		out.OrgName = parsed.OrgName
		out.SubscriptionType = parsed.SubscriptionType
		out.PlanTier = parsed.PlanTier
		out.LoginExpiresAt = parsed.LoginExpiresAt
		return out
	}
	if err != nil {
		out.Error = strings.TrimSpace(string(raw))
		if out.Error == "" {
			out.Error = err.Error()
		}
	}
	return out
}
