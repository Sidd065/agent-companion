package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"agentc/internal/core"
	"agentc/internal/term"
)

// Claude accounts (core/claude_accounts.go): Claude Code with more than one login on this computer, each
// in a folder of its own, and threads that run as one of them. An account is signed in with claude.login:
// Claude's own login in a terminal (kind "claude-login"), the page it asks to open and the code it asks for
// passed through.

type claudeAccountView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Dir is the folder it keeps its login and conversations in.
	Dir     string `json:"dir"`
	Default bool   `json:"default"`
	Enabled bool   `json:"enabled"`
	// Threads is how many threads run as it.
	Threads int                  `json:"threads"`
	Auth    *core.ClaudeAuthInfo `json:"auth,omitempty"`
}

func (s *Server) claudeAccountViews(ctx context.Context, withAuth bool) []claudeAccountView {
	accounts := s.Mgr.ClaudeAccounts()
	out := make([]claudeAccountView, len(accounts))
	var wg sync.WaitGroup
	for i, a := range accounts {
		out[i] = claudeAccountView{ID: a.ID, Name: a.Name, Dir: a.Dir, Default: a.Default,
			Enabled: s.Mgr.ClaudeAccountEnabled(a.ID), Threads: s.Mgr.ClaudeAccountThreads(a.ID)}
		if withAuth {
			wg.Add(1)
			go func(i int, id string) {
				defer wg.Done()
				auth := s.Mgr.ClaudeAuthStatusOf(ctx, id)
				out[i].Auth = &auth
			}(i, a.ID)
		}
	}
	wg.Wait()
	return out
}

func (s *Server) registerClaudeAccountMethods() {
	m := s.methods
	// claude.accounts lists the accounts, the default one first, with who each is signed in as unless
	// {auth: false}.
	m["claude.accounts"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, _ := bind[struct {
			Auth *bool `json:"auth"`
		}](p)
		return map[string]any{"accounts": s.claudeAccountViews(ctx, in.Auth == nil || *in.Auth)}, nil
	}
	// claude.addAccount {name, dir?}: dir defaults to ~/.claude-<id>.
	m["claude.addAccount"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, err := bind[struct {
			Name string `json:"name"`
			Dir  string `json:"dir"`
		}](p)
		if err != nil {
			return nil, err
		}
		a, err := s.Mgr.AddClaudeAccount(in.Name, in.Dir)
		if err != nil {
			return nil, err
		}
		s.claudeAccountsChanged()
		return claudeAccountView{ID: a.ID, Name: a.Name, Dir: a.Dir, Enabled: true}, nil
	}
	m["claude.renameAccount"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, err := bind[struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}](p)
		if err != nil {
			return nil, err
		}
		if err := s.Mgr.RenameClaudeAccount(in.ID, in.Name); err != nil {
			return nil, err
		}
		s.claudeAccountsChanged()
		return map[string]any{"ok": true}, nil
	}
	s.registerClaudeLogin()
	// claude.removeAccount forgets an account no thread runs as; its folder stays on disk.
	m["claude.removeAccount"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, _ := bind[idParam](p)
		if err := s.Mgr.RemoveClaudeAccount(in.ID); err != nil {
			return nil, err
		}
		s.claudeAccountsChanged()
		return map[string]any{"ok": true}, nil
	}
}

// loginURLRe finds the page Claude's login asks to open (claude.ai, or the Console's).
var loginURLRe = regexp.MustCompile(`https://\S*/oauth/authorize\?\S+`)

// claudeLoginTerm is the account's sign-in terminal that is still running, if there is one.
func (s *Server) claudeLoginTerm(ctx context.Context, account string) *term.Term {
	list, err := s.Terms.List(ctx)
	if err != nil {
		return nil
	}
	for _, t := range list {
		if t.Kind == "claude-login" && firstNonEmpty(t.Account, "claude") == account && !t.Dead {
			t := t
			return &t
		}
	}
	return nil
}

// claudeLoginScreen is what the sign-in terminal shows, wrapped lines joined.
func (s *Server) claudeLoginScreen(ctx context.Context, id string) string {
	out, _ := s.Terms.CaptureJoined(ctx, id, 60)
	return strings.TrimRight(out, "\n ")
}

// lastLines is the end of a terminal's text, for telling the user what it said.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n "), "\n")
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			keep = append([]string{l}, keep...)
		}
	}
	return strings.Join(keep, "\n")
}

func (s *Server) registerClaudeLogin() {
	// claude.login signs a Claude account in with Claude Code's own login, run in a terminal in the account's
	// folder (term kind "claude-login"):
	//   {account, action: "start", method?: "claudeai"|"console"|"sso"} → {term, url}: the page to open
	//   {account, action: "code", code} → the code that page gives, typed in; {status, auth, message}
	//   {account, action: "cancel"} → the terminal closed
	// The terminal can be watched and typed into as any other.
	s.methods["claude.login"] = func(ctx context.Context, c *core.Client, p json.RawMessage) (any, error) {
		in, err := bind[struct {
			Account string `json:"account"`
			Action  string `json:"action"`
			Code    string `json:"code"`
			Method  string `json:"method"`
		}](p)
		if err != nil {
			return nil, err
		}
		if s.Terms == nil {
			return nil, errors.New("terminal manager is not available")
		}
		account := firstNonEmpty(strings.TrimSpace(in.Account), "claude")
		if !s.Mgr.IsClaudeAgent(account) {
			return nil, fmt.Errorf("%q is not a Claude account", account)
		}
		name := ""
		for _, a := range s.Mgr.ClaudeAccounts() {
			if a.ID == account {
				name = a.Name
			}
		}
		switch in.Action {
		case "", "start":
			t := s.claudeLoginTerm(ctx, account)
			if t == nil {
				var args []string
				switch in.Method {
				case "", "claudeai":
				case "console":
					args = []string{"--console"}
				case "sso":
					args = []string{"--sso"}
				default:
					return nil, fmt.Errorf("unknown sign-in method %q", in.Method)
				}
				opts := term.CreateOpts{Kind: "claude-login", Account: account, Args: args, Cols: 120, Rows: 24, Name: "Sign in · " + name}
				if account == "claude" {
					opts.Account = ""
				}
				if t, err = s.Terms.Create(ctx, opts); err != nil {
					return nil, err
				}
				if terms, err := s.Terms.List(ctx); err == nil {
					s.Mgr.Hub().Broadcast("terms.changed", terms)
				}
			}
			out := map[string]any{"term": t, "status": "waiting"}
			for deadline := time.Now().Add(15 * time.Second); ; {
				screen := s.claudeLoginScreen(ctx, t.ID)
				if u := loginURLRe.FindString(screen); u != "" {
					out["url"] = u
					break
				}
				if cur, err := s.Terms.Get(ctx, t.ID); err != nil || cur.Dead || time.Now().After(deadline) || ctx.Err() != nil {
					// Ended, or never showed a page to open (signed in some other way?): say what it said.
					out["message"] = lastLines(screen, 6)
					if cur != nil && cur.Dead {
						out["status"] = "ended"
						out["auth"] = s.Mgr.ClaudeAuthStatusOf(ctx, account)
					}
					break
				}
				time.Sleep(300 * time.Millisecond)
			}
			return out, nil
		case "code":
			code := strings.TrimSpace(in.Code)
			if code == "" || strings.ContainsAny(code, "\r\n") {
				return nil, errors.New("paste the code the sign-in page shows")
			}
			t := s.claudeLoginTerm(ctx, account)
			if t == nil {
				return nil, errors.New("no sign-in is waiting for a code; start it again")
			}
			before := s.claudeLoginScreen(ctx, t.ID)
			if err := s.Terms.SendKeys(ctx, t.ID, code, true); err != nil {
				return nil, err
			}
			// Claude checks the code and ends (the terminal stays, showing what it said).
			out := map[string]any{"term": t, "status": "waiting"}
			for deadline := time.Now().Add(20 * time.Second); ; {
				time.Sleep(400 * time.Millisecond)
				cur, err := s.Terms.Get(ctx, t.ID)
				screen := s.claudeLoginScreen(ctx, t.ID)
				if err != nil || cur.Dead {
					auth := s.Mgr.ClaudeAuthStatusOf(ctx, account)
					out["auth"], out["message"] = auth, lastLines(screen, 4)
					if auth.LoggedIn && (cur == nil || cur.DeadStatus == 0) {
						out["status"] = "signedIn"
						// Done with: not left in the list of terminals. (One that failed stays, to be read.)
						if err := s.Terms.Kill(ctx, t.ID); err == nil {
							if terms, err := s.Terms.List(ctx); err == nil {
								s.Mgr.Hub().Broadcast("terms.changed", terms)
							}
						}
					} else {
						out["status"] = "failed"
					}
					break
				}
				if strings.Count(strings.ToLower(screen), "paste code") > strings.Count(strings.ToLower(before), "paste code") {
					// Asked again: the code was not taken.
					out["status"], out["message"] = "failed", lastLines(screen, 4)
					break
				}
				if time.Now().After(deadline) || ctx.Err() != nil {
					out["message"] = lastLines(screen, 4)
					break
				}
			}
			s.claudeAccountsChanged()
			return out, nil
		case "cancel":
			if t := s.claudeLoginTerm(ctx, account); t != nil {
				if err := s.Terms.Kill(ctx, t.ID); err != nil {
					return nil, err
				}
				if terms, err := s.Terms.List(ctx); err == nil {
					s.Mgr.Hub().Broadcast("terms.changed", terms)
				}
			}
			return map[string]any{"ok": true}, nil
		}
		return nil, fmt.Errorf("unknown action %q", in.Action)
	}
}

// claudeAccountsChanged tells the apps: the agents they can start a thread with changed.
func (s *Server) claudeAccountsChanged() {
	s.Mgr.Hub().Broadcast("claude.accounts", map[string]any{"accounts": s.claudeAccountViews(context.Background(), false)})
}
