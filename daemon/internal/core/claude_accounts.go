package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentc/internal/claude"
	"agentc/internal/providers"
)

// Claude accounts: Claude Code run with a config folder of its own (CLAUDE_CONFIG_DIR), so with its own
// login and its own conversations. The built-in "claude" provider is the default account (~/.claude, or
// the daemon's $CLAUDE_CONFIG_DIR). More accounts are providers with driver "claude" and a config folder
// (Settings → Providers → Add Claude account). A thread's agent is the account's id; everything that runs
// Claude for it or reads Claude's folder for it goes through the account (T3 Code's "provider instances":
// state, history and credentials belong to an account, never shared between two).

// ClaudeAccount is one Claude login on this computer.
type ClaudeAccount struct {
	ID   string
	Name string
	// Dir is its config folder, absolute.
	Dir string
	// Default: the built-in account, whose folder is Claude's own default.
	Default bool
	// Env are the provider's own variables; Command its claude executable, if it names one.
	Env     map[string]string
	Command string
}

// credentialVars are what lets a Claude process in as somebody. An account gets only the ones it sets
// itself: otherwise a second account would run as the first one.
var credentialVars = []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}

// driverOf is the kind of agent behind an id: "claude", "agy" and "codex" for the built-in agents and for
// accounts of theirs (providers with that driver), "acp" for any other.
func (m *Manager) driverOf(agent string) string {
	switch agent {
	case "", "agy":
		return "agy"
	case "claude", "codex":
		return agent
	}
	if m == nil { // a session made by a test without a manager
		return "acp"
	}
	if pc, ok := m.providerConfig(agent); ok && pc.Driver != "" {
		return pc.Driver
	}
	return "acp"
}

// isClaudeAgent reports whether threads of this agent run Claude Code (with any account).
func (m *Manager) isClaudeAgent(agent string) bool { return m.driverOf(agent) == "claude" }

// claudeDefaultDir is the default account's folder.
func (m *Manager) claudeDefaultDir() string { return claude.ConfigDir(m.cfg.HomeDir) }

// claudeAccount is the account an agent id stands for: the default one for "claude" (and anything that is
// not a Claude account).
func (m *Manager) claudeAccount(agent string) ClaudeAccount {
	if agent != "claude" {
		if pc, ok := m.providerConfig(agent); ok && pc.Driver == "claude" {
			dir := m.claudeDefaultDir()
			if d := strings.TrimSpace(pc.ConfigDir); d != "" {
				dir = filepath.Clean(expandHome(d, m.cfg.HomeDir))
			}
			return ClaudeAccount{ID: pc.ID, Name: firstNonEmpty(pc.Name, pc.ID), Dir: dir, Env: pc.Env, Command: pc.Command}
		}
	}
	a := ClaudeAccount{ID: "claude", Name: "Claude Code", Dir: m.claudeDefaultDir(), Default: true}
	if pc, ok := m.providerConfig("claude"); ok {
		a.Env, a.Command = pc.Env, pc.Command
		if n := strings.TrimSpace(pc.Name); n != "" && n != "claude" {
			a.Name = n
		}
	}
	return a
}

// claudeAccounts lists the accounts, the default one first (also when it is switched off: threads of it
// keep their history).
func (m *Manager) claudeAccounts() []ClaudeAccount {
	out := []ClaudeAccount{m.claudeAccount("claude")}
	if m.Providers == nil {
		return out
	}
	for _, pc := range m.Providers.List() {
		if pc.ID != "claude" && pc.Driver == "claude" {
			out = append(out, m.claudeAccount(pc.ID))
		}
	}
	return out
}

// claudeAccountDirs is each folder once, with the first account that uses it: two accounts that share a
// folder (one login, different settings) share its conversations, which belong to the first.
func (m *Manager) claudeAccountDirs() []ClaudeAccount {
	seen := map[string]bool{}
	var out []ClaudeAccount
	for _, a := range m.claudeAccounts() {
		if !seen[a.Dir] {
			seen[a.Dir] = true
			out = append(out, a)
		}
	}
	return out
}

// claudeAccountOfPath is the account whose folder holds a file (a transcript), "claude" if none does.
func (m *Manager) claudeAccountOfPath(path string) string {
	for _, a := range m.claudeAccountDirs() {
		if rel, err := filepath.Rel(a.Dir, path); err == nil && !strings.HasPrefix(rel, "..") {
			return a.ID
		}
	}
	return "claude"
}

// claudeBinOf is the claude executable for an account.
func (m *Manager) claudeBinOf(agent string) string {
	if c := strings.TrimSpace(m.claudeAccount(agent).Command); c != "" {
		return expandHome(c, m.cfg.HomeDir)
	}
	return m.claudeBin()
}

// claudeEnvOf is the environment for Claude Code processes of an account. Variables leaking from a Claude
// Code session that started the daemon are dropped; sessions are tagged so Claude lists them with the
// user's own (not as SDK runs). An account other than the default one has its own folder and only the
// credentials it sets itself.
func (m *Manager) claudeEnvOf(agent string) []string {
	a := m.claudeAccount(agent)
	env := m.agyEnv()
	if a.Default {
		if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
			env = append(env, "CLAUDE_CONFIG_DIR="+v)
		}
	} else {
		env = withoutVars(env, append([]string{"CLAUDE_CONFIG_DIR"}, credentialVars...)...)
		if a.Dir != m.claudeDefaultDir() || os.Getenv("CLAUDE_CONFIG_DIR") != "" {
			env = append(env, "CLAUDE_CONFIG_DIR="+a.Dir)
		}
	}
	extra := map[string]string{
		"CLAUDE_CODE_ENTRYPOINT":                    "agentc",
		"CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING": "1",
	}
	if strings.TrimSpace(m.cfg.HomeDir) != "" {
		extra["HOME"] = m.cfg.HomeDir
	}
	// The setup token (Settings → Providers → Claude) is the default account's.
	if a.Default {
		if tok := m.ClaudeOAuthToken(); tok != "" {
			extra["CLAUDE_CODE_OAUTH_TOKEN"] = tok
		}
	}
	env = providers.MergeEnv(env, extra)
	// The account's own variables last: they win, as the provider's did before there were accounts.
	if len(a.Env) > 0 {
		env = providers.MergeEnv(env, a.Env)
	}
	return env
}

// withoutVars drops these variables from an environment.
func withoutVars(env []string, names ...string) []string {
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, n := range names {
			if k == n {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// IsClaudeAgent reports whether threads of this agent run Claude Code (any account).
func (m *Manager) IsClaudeAgent(agent string) bool { return m.isClaudeAgent(agent) }

// ClaudeBinOf is the claude executable of an account.
func (m *Manager) ClaudeBinOf(agent string) string { return m.claudeBinOf(agent) }

// ClaudeEnvOf is the environment Claude Code processes of an account run with.
func (m *Manager) ClaudeEnvOf(agent string) []string { return m.claudeEnvOf(agent) }

// ClaudeAccounts lists the Claude accounts, the default one first.
func (m *Manager) ClaudeAccounts() []ClaudeAccount { return m.claudeAccounts() }

// ClaudeAccountThreads counts the threads that run as an account (a Claude account in use is not removed).
func (m *Manager) ClaudeAccountThreads(account string) int {
	n := 0
	for _, s := range m.all() {
		s.mu.Lock()
		if s.meta.Agent == account && !s.removed {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

// ClaudeAccountEnabled: the account is not switched off in provider settings.
func (m *Manager) ClaudeAccountEnabled(id string) bool {
	pc, ok := m.providerConfig(id)
	if id == "claude" {
		return !ok || pc.Enabled
	}
	return ok && pc.Enabled
}

// AddClaudeAccount adds a Claude account with a folder of its own, made if it is missing (a folder Claude
// Code used before keeps its login and its conversations). The id comes from the name; dir "" is
// ~/.claude-<id>. It is signed in from a terminal (term.create kind "claude-login").
func (m *Manager) AddClaudeAccount(name, dir string) (ClaudeAccount, error) {
	if m.Providers == nil {
		return ClaudeAccount{}, errors.New("providers are not available")
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return ClaudeAccount{}, errors.New("give the account a name")
	}
	if len([]rune(name)) > 60 {
		return ClaudeAccount{}, errors.New("the name is longer than 60 characters")
	}
	slug := accountSlug(name)
	id := "claude-" + slug
	for i := 2; ; i++ {
		if _, taken := m.Providers.Get(id); !taken {
			break
		}
		id = fmt.Sprintf("claude-%s-%d", slug, i)
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = "~/.claude-" + strings.TrimPrefix(id, "claude-")
	}
	abs := filepath.Clean(expandHome(dir, m.cfg.HomeDir))
	if strings.ContainsAny(abs, "\n\r\x00") {
		return ClaudeAccount{}, errors.New("the folder is not one line")
	}
	if abs == filepath.Clean(m.cfg.HomeDir) || abs == string(filepath.Separator) {
		return ClaudeAccount{}, errors.New("give the account a folder of its own")
	}
	for _, a := range m.claudeAccounts() {
		if a.Dir == abs {
			return ClaudeAccount{}, fmt.Errorf("%s already keeps its login in %s", a.Name, abs)
		}
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		return ClaudeAccount{}, fmt.Errorf("%s is a file, not a folder", abs)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return ClaudeAccount{}, err
	}
	if _, err := m.Providers.Upsert(providers.ProviderConfig{ID: id, Name: name, Driver: "claude", Enabled: true, ConfigDir: dir}); err != nil {
		return ClaudeAccount{}, err
	}
	m.OnProviderUpdated(id)
	return m.claudeAccount(id), nil
}

// accountSlug makes an id out of a name: lowercase letters and digits, words joined by "-", at most 24
// characters (the apps show the folder it gives before the account is added: ClaudeAccountsCard.tsx).
func accountSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
	}
	slug := b.String()
	if len(slug) > 24 {
		slug = strings.TrimRight(slug[:24], "-")
	}
	if slug == "" {
		return "account"
	}
	return slug
}

// RenameClaudeAccount names an account, the default one too.
func (m *Manager) RenameClaudeAccount(id, name string) error {
	if m.Providers == nil {
		return errors.New("providers are not available")
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return errors.New("give the account a name")
	}
	if len([]rune(name)) > 60 {
		return errors.New("the name is longer than 60 characters")
	}
	if !m.isClaudeAgent(id) {
		return fmt.Errorf("%q is not a Claude account", id)
	}
	pc, ok := m.Providers.Get(id)
	if !ok {
		if id != "claude" {
			return errors.New("account not found")
		}
		pc = providers.ProviderConfig{ID: "claude", Driver: "claude", Enabled: true, Builtin: true}
	}
	pc.Name = name
	if _, err := m.Providers.Upsert(pc); err != nil {
		return err
	}
	m.OnProviderUpdated(id)
	return nil
}

// RemoveClaudeAccount forgets an account that no thread runs as. Its folder stays: the login and the
// conversations in it come back if it is added again.
func (m *Manager) RemoveClaudeAccount(id string) error {
	if id == "claude" {
		return errors.New("the default account cannot be removed")
	}
	if !m.isClaudeAgent(id) {
		return fmt.Errorf("%q is not a Claude account", id)
	}
	if n := m.ClaudeAccountThreads(id); n > 0 {
		return fmt.Errorf("%s has %d thread%s; delete %s first", m.claudeAccount(id).Name, n, map[bool]string{true: "", false: "s"}[n == 1], map[bool]string{true: "it", false: "them"}[n == 1])
	}
	if err := m.Providers.Remove(id); err != nil {
		return err
	}
	m.OnProviderUpdated(id)
	return nil
}
