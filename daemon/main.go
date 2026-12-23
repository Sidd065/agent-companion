// agentc is the host-side daemon of the Agent Companion app. It exposes agent
// sessions (agy today; claude and codex next), files and terminals to paired
// phones over an end-to-end encrypted channel, reachable through a Cloudflare
// quick tunnel.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/creack/pty"

	"agentc/internal/agycli"
	"agentc/internal/core"
	"agentc/internal/desktop"
	"agentc/internal/nettrust"
	"agentc/internal/providers"
	"agentc/internal/push"
	"agentc/internal/qrterm"
	"agentc/internal/secure"
	"agentc/internal/server"
	"agentc/internal/term"
	"agentc/internal/tunnel"
)

var version = "dev"

const defaultPort = 9473

// Config is ~/.config/agentc/config.json.
type Config struct {
	Port                   int   `json:"port"`
	IdleHibernateMinutes   int   `json:"idleHibernateMinutes"`
	MaxLive                int   `json:"maxLive"`
	DefaultSkipPermissions *bool `json:"defaultSkipPermissions,omitempty"`
	AgyAutoAllowReads       bool  `json:"agyAutoAllowReads,omitempty"`
	ClaudeAutoResume        bool  `json:"claudeAutoResume,omitempty"`
	ClaudeAutoApproveSafety bool  `json:"claudeAutoApproveSafety,omitempty"`
	// Listen is the local address the daemon serves on (cloudflared connects
	// to it). Default 127.0.0.1:<port>.
	Listen string `json:"listen,omitempty"`
	// Tunnel: "auto"/"" (static Cloudflare tunnel if configured, else free quick tunnel),
	// "static" (Cloudflare Named Tunnel with free quick-tunnel fallback unless CloudflareNoFallback),
	// "quick" (force free trycloudflare.com quick tunnel), or "none" (manual PublicURL).
	Tunnel                string   `json:"tunnel,omitempty"`
	PublicURL             string   `json:"publicUrl,omitempty"`
	Cloudflared           string   `json:"cloudflared,omitempty"`
	TunnelMetrics         string   `json:"tunnelMetrics,omitempty"`
	CloudflareCredsFile   string   `json:"cloudflareCredsFile,omitempty"`
	CloudflareAPIToken    string   `json:"cloudflareApiToken,omitempty"`
	CloudflareAccountID   string   `json:"cloudflareAccountId,omitempty"`
	CloudflareDomain      string   `json:"cloudflareDomain,omitempty"`
	CloudflareHostname    string   `json:"cloudflareHostname,omitempty"`
	CloudflareTunnelName  string   `json:"cloudflareTunnelName,omitempty"`
	CloudflareTunnelToken string   `json:"cloudflareTunnelToken,omitempty"`
	CloudflareForceDNS    bool     `json:"cloudflareForceDns,omitempty"`
	CloudflareNoFallback  bool     `json:"cloudflareNoFallback,omitempty"`
	NotifyEvents          []string `json:"notifyEvents,omitempty"`
	// Desktop set to false keeps the computer's graphical desktop to itself: the apps are not offered it.
	Desktop *bool `json:"desktop,omitempty"`
	// DesktopVnc names a VNC server (or screen sharing) on this computer for the apps to be shown the desktop
	// through, where agentc cannot get at the screen itself: {"address": "127.0.0.1:5900", "password": "…"}.
	DesktopVnc *desktop.VNCConfig `json:"desktopVnc,omitempty"`
	AgyPath       string `json:"agyPath,omitempty"`
	// ClaudePath is the Claude Code executable (default ~/.local/bin/claude or PATH).
	ClaudePath string `json:"claudePath,omitempty"`
	// CodexPath is the OpenAI Codex CLI executable (default ~/.local/bin/codex or PATH).
	CodexPath            string            `json:"codexPath,omitempty"`
	OpenRouterAPIKey          string            `json:"openRouterApiKey,omitempty"`
	OpenRouterAPIKeyFile      string            `json:"openRouterApiKeyFile,omitempty"`
	OpenRouterMaxOutputTokens int               `json:"openRouterMaxOutputTokens,omitempty"`
	GeminiAPIKey         string            `json:"geminiApiKey,omitempty"`
	GeminiAPIKeyFile     string            `json:"geminiApiKeyFile,omitempty"`
	GeminiBaseURL        string            `json:"geminiBaseUrl,omitempty"`
	ClaudeOAuthToken     string            `json:"claudeOAuthToken,omitempty"`
	ClaudeOAuthTokenFile string            `json:"claudeOAuthTokenFile,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	// ClaudrArgs are the default claude flags `claudr` adds.
	ClaudrArgs *[]string `json:"claudrArgs,omitempty"`
	// AgyrArgs are the default agy flags `agyr` adds (configurable; --safe drops
	// --dangerously-skip-permissions for one run).
	AgyrArgs *[]string `json:"agyrArgs,omitempty"`
	// PushContent: "full" sends a title + short excerpt through FCM; "minimal"
	// sends no conversation content (the app shows a generic message).
	PushContent string `json:"pushContent,omitempty"`
	// FirebaseServiceAccount: path to the Firebase service account key JSON.
	FirebaseServiceAccount string `json:"firebaseServiceAccount,omitempty"`
}

type paths struct {
	home, config, state, runtime, share string
}

func getPaths() paths {
	home, _ := os.UserHomeDir()
	p := paths{home: home}
	p.config = envOr("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	p.config = filepath.Join(p.config, "agentc")
	p.state = filepath.Join(envOr("XDG_STATE_HOME", filepath.Join(home, ".local", "state")), "agentc")
	rt := runtimeBase(os.Getenv("XDG_RUNTIME_DIR"), fmt.Sprintf("/run/user/%d", os.Getuid()), userTempDir(), os.Getuid())
	p.runtime = filepath.Join(rt, "agentc")
	p.share = filepath.Join(envOr("XDG_DATA_HOME", filepath.Join(home, ".local", "share")), "agentc")
	return p
}

// runtimeBase returns the directory this user's runtime files live in: the
// daemon's socket and its tmux server are below it. The service always has
// $XDG_RUNTIME_DIR. A command sent over ssh may come without it while systemd
// still answers (it finds the user's bus by itself). The command line then
// looked for the socket under the temporary directory: it called a running
// daemon "not running", and `install` restarted it without seeing what that
// would interrupt. userDir is where systemd keeps that directory
// (/run/user/<uid>); it is used when it is there.
func runtimeBase(env, userDir, tmp string, uid int) string {
	if env != "" {
		return env
	}
	if st, err := os.Stat(userDir); err == nil && st.IsDir() && syscall.Access(userDir, 2 /* may write */) == nil {
		return userDir
	}
	return filepath.Join(tmp, fmt.Sprintf("agentc-%d", uid))
}

// userTempDir is the temporary directory the daemon's runtime files go below
// when there is no better place (no systemd): on macOS, always.
//
// macOS gives every user a private one (/var/folders/…/T/). TMPDIR usually
// names it, but not everywhere, and not always that one: a command started by
// cron or over some ssh setups has no TMPDIR, and a shell or a tool may have
// set its own. The daemon and the command line have to agree on the place
// whatever started them, so on macOS the system is asked, not the variable.
// (Tests and anything else that wants its own place set XDG_RUNTIME_DIR.)
func userTempDir() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output(); err == nil {
			if dir := strings.TrimSpace(string(out)); dir != "" {
				return dir
			}
		}
	}
	return os.TempDir()
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (p paths) configFile() string  { return filepath.Join(p.config, "config.json") }
func (p paths) tmuxSock() string    { return filepath.Join(p.runtime, "tmux.sock") }
func (p paths) tmuxConf() string    { return filepath.Join(p.config, "tmux.conf") }
func (p paths) localSock() string   { return filepath.Join(p.runtime, "agentc.sock") }
func (p paths) identity() string    { return filepath.Join(p.state, "identity.json") }
func (p paths) devices() string     { return filepath.Join(p.state, "devices.json") }
func (p paths) tunnelState() string { return filepath.Join(p.state, "tunnel.json") }
func (p paths) tunnelCache() string { return filepath.Join(p.state, "cloudflare-tunnel.json") }
func (p paths) tunnelToken() string { return filepath.Join(p.state, "cloudflared.token") }
func (p paths) tunnelLog() string   { return filepath.Join(p.state, "cloudflared.log") }

func buildStaticTunnelConfig(p paths, cfg Config, listenAddr, hostID string) tunnel.StaticConfig {
	credsFile := expandHomePath(p.home, cfg.CloudflareCredsFile)
	if credsFile == "" && (cfg.CloudflareDomain != "" || cfg.CloudflareHostname != "") {
		def := filepath.Join(p.home, ".cloudflare_creds")
		if fileExists(def) {
			credsFile = def
		}
	}
	apiTok := strings.TrimSpace(cfg.CloudflareAPIToken)
	if apiTok == providers.RedactedSecret {
		apiTok = ""
	}
	tunTok := strings.TrimSpace(cfg.CloudflareTunnelToken)
	if tunTok == providers.RedactedSecret {
		tunTok = ""
	}
	return tunnel.StaticConfig{
		CredsFile:   credsFile,
		APIToken:    apiTok,
		AccountID:   strings.TrimSpace(cfg.CloudflareAccountID),
		Domain:      strings.TrimSpace(cfg.CloudflareDomain),
		Hostname:    strings.TrimSpace(cfg.CloudflareHostname),
		TunnelName:  strings.TrimSpace(cfg.CloudflareTunnelName),
		TunnelToken: tunTok,
		HostID:      hostID,
		Target:      "http://" + listenAddr,
		CacheFile:   p.tunnelCache(),
		ForceDNS:    cfg.CloudflareForceDNS,
		NoFallback:  cfg.CloudflareNoFallback,
	}
}

func (c Config) listenAddr() string {
	if c.Listen != "" {
		return c.Listen
	}
	return fmt.Sprintf("127.0.0.1:%d", c.Port)
}

func (c Config) metricsAddr() string {
	if c.TunnelMetrics != "" {
		return c.TunnelMetrics
	}
	return fmt.Sprintf("127.0.0.1:%d", c.Port+1)
}

func loadConfig(p paths) Config {
	c := Config{Port: defaultPort, IdleHibernateMinutes: 30, MaxLive: 8}
	if b, err := os.ReadFile(p.configFile()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Port == 0 {
		c.Port = defaultPort
	}
	if c.AgyPath == "" {
		c.AgyPath = findAgy(p.home)
	}
	return c
}

func saveConfig(p paths, c Config) error {
	if err := os.MkdirAll(p.config, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p.configFile(), append(b, '\n'), 0o600)
}

func findAgy(home string) string {
	if p, err := exec.LookPath("agy"); err == nil {
		return p
	}
	cand := filepath.Join(home, ".local", "bin", "agy")
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	return "agy"
}

func expandHomePath(home, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" && home != "" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, p[2:])
	}
	return p
}

func findClaude(home, configured string) string {
	if c := expandHomePath(home, configured); c != "" {
		return c
	}
	cand := filepath.Join(home, ".local", "bin", "claude")
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	return "claude"
}

func findCodex(home, configured string) string {
	if c := expandHomePath(home, configured); c != "" {
		return c
	}
	if envBin := expandHomePath(home, os.Getenv("AGENTC_CODEX_PATH")); envBin != "" {
		return envBin
	}
	cand := filepath.Join(home, ".local", "bin", "codex")
	if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		return cand
	}
	if p, err := exec.LookPath("codex"); err == nil {
		return p
	}
	return "codex"
}

func readKeyFileStrict(home, path string) (string, error) {
	full := expandHomePath(home, path)
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		line = strings.TrimPrefix(line, "OPENROUTER_API_KEY=")
		line = strings.TrimPrefix(line, "GEMINI_API_KEY=")
		line = strings.Trim(line, `"'`)
		if line != "" {
			return strings.TrimSpace(line), nil
		}
	}
	return "", fmt.Errorf("key file %s is empty", full)
}

func resolveOpenRouterKey(flagKey, flagKeyFile string, cfg Config, home string) (string, error) {
	if v := strings.TrimSpace(flagKey); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if strings.TrimSpace(flagKeyFile) != "" {
		return readKeyFileStrict(home, flagKeyFile)
	}
	if v := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if envFile := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY_FILE")); envFile != "" {
		if v, err := readKeyFileStrict(home, envFile); err == nil && v != "" {
			return v, nil
		}
	}
	if v := strings.TrimSpace(cfg.OpenRouterAPIKey); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if cfg.Env != nil {
		if v := strings.TrimSpace(cfg.Env["OPENROUTER_API_KEY"]); v != "" && v != providers.RedactedSecret {
			return v, nil
		}
	}
	if strings.TrimSpace(cfg.OpenRouterAPIKeyFile) != "" {
		if v, err := readKeyFileStrict(home, cfg.OpenRouterAPIKeyFile); err == nil && v != "" {
			return v, nil
		}
	}
	return "", nil
}

func resolveGeminiKey(flagKey, flagKeyFile string, cfg Config, home string) (string, error) {
	if v := strings.TrimSpace(flagKey); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if strings.TrimSpace(flagKeyFile) != "" {
		return readKeyFileStrict(home, flagKeyFile)
	}
	if v := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if envFile := strings.TrimSpace(os.Getenv("GEMINI_API_KEY_FILE")); envFile != "" {
		if v, err := readKeyFileStrict(home, envFile); err == nil && v != "" {
			return v, nil
		}
	}
	if v := strings.TrimSpace(cfg.GeminiAPIKey); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if cfg.Env != nil {
		if v := strings.TrimSpace(cfg.Env["GEMINI_API_KEY"]); v != "" && v != providers.RedactedSecret {
			return v, nil
		}
	}
	if strings.TrimSpace(cfg.GeminiAPIKeyFile) != "" {
		if v, err := readKeyFileStrict(home, cfg.GeminiAPIKeyFile); err == nil && v != "" {
			return v, nil
		}
	}
	return "", nil
}

func resolveClaudeOAuthToken(flagVal, flagFile string, cfg Config, home string) (string, error) {
	if v := strings.TrimSpace(flagVal); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if strings.TrimSpace(flagFile) != "" {
		return readKeyFileStrict(home, flagFile)
	}
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if envFile := strings.TrimSpace(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN_FILE")); envFile != "" {
		if v, err := readKeyFileStrict(home, envFile); err == nil && v != "" {
			return v, nil
		}
	}
	if v := strings.TrimSpace(cfg.ClaudeOAuthToken); v != "" && v != providers.RedactedSecret {
		return v, nil
	}
	if cfg.Env != nil {
		if v := strings.TrimSpace(cfg.Env["CLAUDE_CODE_OAUTH_TOKEN"]); v != "" && v != providers.RedactedSecret {
			return v, nil
		}
	}
	if strings.TrimSpace(cfg.ClaudeOAuthTokenFile) != "" {
		if v, err := readKeyFileStrict(home, cfg.ClaudeOAuthTokenFile); err == nil && v != "" {
			return v, nil
		}
	}
	return "", nil
}

func selfExe() string {
	exe, err := os.Executable()
	if err != nil {
		return "agentc"
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		return r
	}
	return exe
}

func termManager(p paths, c Config, env func() []string) *term.Manager {
	skip := true
	if c.DefaultSkipPermissions != nil {
		skip = *c.DefaultSkipPermissions
	}
	return &term.Manager{Sock: p.tmuxSock(), Conf: p.tmuxConf(), SelfExe: selfExe(), LocalSock: p.localSock(), AgyPath: c.AgyPath,
		ClaudePath: findClaude(p.home, c.ClaudePath), CodexPath: findCodex(p.home, c.CodexPath), DefaultSkip: skip, Env: env}
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	name := filepath.Base(os.Args[0])
	args := os.Args[1:]
	if name == "agyr" {
		os.Exit(runAgyr(args))
	}
	if name == "claudr" {
		os.Exit(runClaudr(args))
	}
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	switch args[0] {
	case "serve":
		os.Exit(serve(args[1:]))
	case "run", "agyr":
		if len(args) > 1 && args[1] == "claude" {
			os.Exit(runClaudr(args[2:]))
		}
		os.Exit(runAgyr(args[1:]))
	case "claudr":
		os.Exit(runClaudr(args[1:]))
	case "claude-hook":
		os.Exit(claudeHook(args[1:]))
	case "term", "terms":
		os.Exit(termCmd(args[1:]))
	case "status":
		os.Exit(status(true))
	case "pair", "qr":
		os.Exit(pairCmd(args[1:]))
	case "devices", "device":
		os.Exit(devicesCmd(args[1:]))
	case "share", "shares":
		os.Exit(shareCmd(args[1:]))
	case "trash", "deleted":
		os.Exit(trashCmd(args[1:]))
	case "tunnel":
		os.Exit(tunnelCmd(args[1:]))
	case "config":
		os.Exit(configCmd(args[1:]))
	case "install":
		os.Exit(install(args[1:]))
	case "osc-watch":
		os.Exit(oscWatch(args[1:]))
	case "version", "--version", "-v":
		fmt.Println("agentc", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `agentc — Agent Companion daemon (remote control for coding agents)

usage:
  agentc install [--port N] [--force]
                                     install the binary, the agyr link and the systemd user service;
                                     an upgrade restarts the daemon, and asks first when that would
                                     interrupt threads at work (--force: restart anyway)
  agentc pair                        show a QR code that pairs a phone (one-time, expires in 10 min)
  agentc status                      show the daemon, tunnel and paired devices
  agentc devices [revoke ID|revoke-all]  list paired devices, or unpair one / all
  agentc share SESSION [--send ask|direct] [--show all] [--for NAME] [--ttl 7d]
                                     make a link that shows a session in a browser to someone who is
                                     not paired: to read, or with --send to write to it (ask: each
                                     message waits for you; direct: it goes to the agent)
  agentc share list | revoke ID      list the links, or end one
  agentc trash                       list deleted threads; each can be restored for 30 days
  agentc trash restore ID | purge ID|--all
                                     put a deleted thread back, or delete it (or all of them) for good
  agentc tunnel [status|auth|quick|clear-auth|reload|stop]
                                     configure static Cloudflare tunnels (with free quick-tunnel fallback)
  agentc serve [--listen ADDR] [--openrouter-api-key KEY] [--openrouter-api-key-file FILE] [--codex-path PATH]
  agentc config set|get|list         view or update ~/.config/agentc/config.json
  agentc term ls | attach ID | kill ID   manage shared terminals
  claudr [claude args...]            run Claude Code in a shared terminal the phone can see
                                     (adds "claudrArgs"; --safe drops --dangerously-skip-permissions)
  claudr ls | attach [ID]            list / attach shared Claude Code terminals
  agyr [agy args...]                 run agy in a shared terminal the phone can see
                                     (adds "agyrArgs" from ~/.config/agentc/config.json,
                                     default --dangerously-skip-permissions; --safe omits it)
  agyr ls | attach [ID]              list / attach shared agy terminals
  agentc version
`)
}

// ---- serve ----

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

type serveOptions struct {
	listen            string
	apk               string
	openRouterKey     string
	openRouterKeyFile string
	geminiKey           string
	geminiKeyFile       string
	claudeOAuthToken    string
	claudeOAuthTokenFile string
	codexPath           string
}

func parseServeArgs(cfg Config, args []string) (serveOptions, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var opts serveOptions
	fs.StringVar(&opts.listen, "listen", cfg.listenAddr(), "local listen address (cloudflared connects here)")
	fs.StringVar(&opts.apk, "apk", "", "an APK file to offer on pairing pages instead of the latest release (for a network that cannot reach GitHub)")
	fs.StringVar(&opts.openRouterKey, "openrouter-api-key", "", "OpenRouter API key (held in daemon memory)")
	fs.StringVar(&opts.openRouterKeyFile, "openrouter-api-key-file", "", "path to file containing OpenRouter API key")
	fs.StringVar(&opts.geminiKey, "gemini-api-key", "", "Gemini API key for agy modelProvider=gemini (held in daemon memory)")
	fs.StringVar(&opts.geminiKeyFile, "gemini-api-key-file", "", "path to file containing Gemini API key")
	fs.StringVar(&opts.claudeOAuthToken, "claude-oauth-token", "", "Claude Code OAuth setup-token (CLAUDE_CODE_OAUTH_TOKEN, held in daemon memory)")
	fs.StringVar(&opts.claudeOAuthTokenFile, "claude-oauth-token-file", "", "path to file containing CLAUDE_CODE_OAUTH_TOKEN")
	fs.StringVar(&opts.codexPath, "codex-path", "", "path to codex executable")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	return opts, nil
}

func serve(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	opts, err := parseServeArgs(cfg, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	listen := &opts.listen
	apk := &opts.apk
	// Before the first connection goes out (see nettrust: SSL_CERT_FILE on macOS).
	if err := nettrust.Install(); err != nil {
		log.Printf("%v (carrying on with the certificate authorities the system trusts)", err)
	}
	resolvedORKey, err := resolveOpenRouterKey(opts.openRouterKey, opts.openRouterKeyFile, cfg, p.home)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: openrouter key file: %v\n", err)
		return 1
	}
	resolvedGeminiKey, err := resolveGeminiKey(opts.geminiKey, opts.geminiKeyFile, cfg, p.home)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: gemini key file: %v\n", err)
		return 1
	}
	resolvedClaudeToken, err := resolveClaudeOAuthToken(opts.claudeOAuthToken, opts.claudeOAuthTokenFile, cfg, p.home)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: claude oauth token file: %v\n", err)
		return 1
	}
	codexBin := findCodex(p.home, firstNonEmpty(opts.codexPath, cfg.CodexPath))

	for _, d := range []string{p.state, p.runtime, p.config, p.share} {
		_ = os.MkdirAll(d, 0o700)
	}
	lf, err := os.OpenFile(filepath.Join(p.state, "agentc.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, lf))
	}
	log.Printf("agentc %s starting (agy: %s)", version, cfg.AgyPath)

	identity, err := secure.LoadOrCreateIdentity(p.identity())
	if err != nil {
		log.Printf("identity: %v", err)
		return 1
	}
	devices, err := secure.OpenRegistry(p.devices())
	if err != nil {
		log.Printf("devices: %v", err)
		return 1
	}
	log.Printf("host id %s, fingerprint %s, %d paired device(s)", identity.ID(), secure.Fingerprint(identity.Key.Public), len(devices.List()))

	skip := true
	if cfg.DefaultSkipPermissions != nil {
		skip = *cfg.DefaultSkipPermissions
	}
	hub := core.NewHub()
	mgr := core.NewManager(core.Config{
		AgyPath: cfg.AgyPath, ClaudePath: findClaude(p.home, cfg.ClaudePath), CodexPath: codexBin,
		OpenRouterAPIKey: resolvedORKey, OpenRouterAPIKeyFile: firstNonEmpty(opts.openRouterKeyFile, cfg.OpenRouterAPIKeyFile),
		OpenRouterMaxOutputTokens: cfg.OpenRouterMaxOutputTokens,
		GeminiAPIKey: resolvedGeminiKey, GeminiAPIKeyFile: firstNonEmpty(opts.geminiKeyFile, cfg.GeminiAPIKeyFile),
		GeminiBaseURL: cfg.GeminiBaseURL,
		ClaudeOAuthToken: resolvedClaudeToken, ClaudeOAuthTokenFile: firstNonEmpty(opts.claudeOAuthTokenFile, cfg.ClaudeOAuthTokenFile),
		Env:      cfg.Env,
		StateDir: p.state, ConfigDir: p.config, WorktreeDir: filepath.Join(p.share, "worktrees"), HomeDir: p.home,
		AgyDataDir: filepath.Join(p.home, ".gemini", "antigravity-cli"), IdleHibernate: time.Duration(cfg.IdleHibernateMinutes) * time.Minute,
		MaxLive: cfg.MaxLive, DefaultSkip: skip, AgyAutoAllowReads: cfg.AgyAutoAllowReads, ClaudeAutoResume: cfg.ClaudeAutoResume, ClaudeAutoApproveSafety: cfg.ClaudeAutoApproveSafety, NotifyEvents: cfg.NotifyEvents,
	}, hub)
	terms := termManager(p, cfg, mgr.AgyProcessEnv)
	terms.ClaudeEnv = mgr.ClaudeTermEnv
	terms.ClaudeAccount = func(account string) (string, map[string]string) {
		return mgr.ClaudeBinOf(account), mgr.ClaudeTermEnvOf(account)
	}
	terms.CodexPath = codexBin
	terms.CodexLaunch = mgr.CodexTermLaunch
	if err := terms.Init(); err != nil {
		log.Printf("terminal init: %v", err)
	}
	cli := &agycli.CLI{Agy: cfg.AgyPath, DataDir: filepath.Join(p.home, ".gemini", "antigravity-cli"), Gemini: filepath.Join(p.home, ".gemini"), Env: mgr.AgyProcessEnv}
	saPath := cfg.FirebaseServiceAccount
	if saPath == "" {
		saPath = filepath.Join(p.config, "firebase-service-account.json")
	}
	pusher := push.New(saPath, filepath.Join(p.state, "push-devices.json"))
	if cfg.PushContent == "minimal" {
		pusher.Content = "minimal"
	}
	mgr.Sink = func(n core.Notification) {
		pusher.Send(push.Message{Kind: n.Kind, Title: n.Title, Body: n.Body, SessionID: n.SessionID, TermID: n.TermID,
			ReqID: n.ReqID, Options: n.Options, Seq: n.Seq, ID: n.ID, Ts: n.Ts})
	}
	if pusher.Configured() {
		log.Printf("push: Firebase Cloud Messaging enabled")
	} else {
		log.Printf("push: disabled until a Firebase service account key is saved to %s", saPath)
	}
	server.Version = version
	srv := &server.Server{Mgr: mgr, Terms: terms, CLI: cli, Push: pusher, Identity: identity, Devices: devices,
		Tokens: secure.NewTokens(), APKPath: *apk, Started: time.Now()}
	// The computer's own desktop, for the apps to look at and use ("desktop": false in the configuration
	// switches it off, and so does AGENTC_DESKTOP=off). AGENTC_DESKTOP_FAKE=1280x720 puts a test screen in
	// its place. A daemon that is started by a test gets one of the two: a test never captures the screen of
	// the machine it runs on.
	// (For tests of the apps: AGENTC_DESKTOP_FAKE_LOCKED=1 starts the test screen locked, AGENTC_DESKTOP_FAKE_VNC=1
	// shows it the way a computer's own VNC server is shown, and AGENTC_DESKTOP_LINGER=2s shortens how long a
	// screen stays captured, and unlocked, after its last viewer.)
	desktopLinger, _ := time.ParseDuration(os.Getenv("AGENTC_DESKTOP_LINGER"))
	srv.Desktop = desktop.NewManager(desktop.Config{Fake: os.Getenv("AGENTC_DESKTOP_FAKE"), FakeLog: os.Getenv("AGENTC_DESKTOP_FAKE_LOG"),
		FakeLocked: os.Getenv("AGENTC_DESKTOP_FAKE_LOCKED") != "", FakeVNC: os.Getenv("AGENTC_DESKTOP_FAKE_VNC") != "",
		Linger: desktopLinger, VNC: cfg.DesktopVnc,
		Disabled: (cfg.Desktop != nil && !*cfg.Desktop) || os.Getenv("AGENTC_DESKTOP") == "off", Logf: log.Printf,
		// The apps hear when the daemon has unlocked the screen for a viewer, or locked it again.
		OnChange: func() { mgr.Hub().Broadcast("desktop.changed", srv.Desktop.Info()) }})
	defer srv.Desktop.Close()

	// Public URL: static Cloudflare Named Tunnel when configured, falling back to a free quick tunnel
	// unless the user explicitly configured "none" / manual PublicURL.
	var cfgMu sync.Mutex
	staticCfg := buildStaticTunnelConfig(p, cfg, *listen, identity.ID())
	var tun *tunnel.Manager
	mode := strings.ToLower(strings.TrimSpace(cfg.Tunnel))
	if mode == "" {
		if staticCfg.Configured() {
			mode = "static"
		} else if cfg.PublicURL != "" {
			mode = "none"
		} else {
			mode = "quick"
		}
	}
	if mode != "none" {
		tun = &tunnel.Manager{
			Bin:         firstNonEmpty(cfg.Cloudflared, "cloudflared"),
			Target:      "http://" + *listen,
			MetricsAddr: cfg.metricsAddr(),
			StateFile:   p.tunnelState(),
			TokenFile:   p.tunnelToken(),
			LogFile:     p.tunnelLog(),
			Mode:        cfg.Tunnel,
			Static:      staticCfg,
		}
		tun.OnURL = func(url string) {
			log.Printf("public URL: %s", url)
			mgr.Hub().Broadcast("host.url", map[string]any{"url": url})
			// Paired clients follow the updated address seamlessly via WebSocket or push.
			pusher.Send(push.Message{Kind: "host_url", URL: url, ID: fmt.Sprintf("url-%d", time.Now().UnixNano()), Ts: time.Now().UnixMilli()})
		}
		srv.PublicURL = tun.URL
		srv.Tunnel = tun.Status
		srv.TunnelReload = func() (map[string]any, error) {
			cfgMu.Lock()
			cfg = loadConfig(p)
			mgr.SetNotifyEvents(cfg.NotifyEvents)
			sc := buildStaticTunnelConfig(p, cfg, *listen, identity.ID())
			tmode := cfg.Tunnel
			cfgMu.Unlock()
			tun.Reconfigure(tmode, sc)
			return tun.Status(), nil
		}
	} else {
		pub := strings.TrimRight(cfg.PublicURL, "/")
		srv.PublicURL = func() string { return pub }
		srv.Tunnel = func() map[string]any { return map[string]any{"mode": "none", "url": pub} }
	}
	srv.ConfigGet = func() map[string]any {
		cfgMu.Lock()
		defer cfgMu.Unlock()
		sc := buildStaticTunnelConfig(p, cfg, *listen, identity.ID())
		res, _ := sc.Resolve()
		curSkip := skip
		if cfg.DefaultSkipPermissions != nil {
			curSkip = *cfg.DefaultSkipPermissions
		}
		return map[string]any{
			"listen":                 *listen,
			"tunnel":                 firstNonEmpty(cfg.Tunnel, mode),
			"publicUrl":              srv.PublicURL(),
			"idleHibernateMinutes":   cfg.IdleHibernateMinutes,
			"maxLive":                cfg.MaxLive,
			"defaultSkipPermissions": curSkip,
			"agyAutoAllowReads":       mgr.AgyAutoAllowReads(),
			"claudeAutoResume":        mgr.ClaudeAutoResume(),
			"claudeAutoApproveSafety": mgr.ClaudeAutoApproveSafety(),
			"agyPath":                cfg.AgyPath,
			"claudePath":             findClaude(p.home, cfg.ClaudePath),
			"codexPath":              codexBin,
			"openRouterConfigured":       mgr.OpenRouterConfigured(),
			"claudeOAuthTokenConfigured": mgr.ClaudeOAuthTokenConfigured(),
			"pushContent":            pusher.Content,
			"firebaseServiceAccount": saPath,
			"notifyEvents":           mgr.NotifyEvents(),
			"cloudflareConfigured":   sc.Configured(),
			"cloudflareDomain":       cfg.CloudflareDomain,
			"cloudflareHostname":     res.Hostname,
			"cloudflareCredsFile":    cfg.CloudflareCredsFile,
			"cloudflareNoFallback":   cfg.CloudflareNoFallback,
		}
	}
	srv.ConfigSet = func(in map[string]any) (map[string]any, error) {
		cfgMu.Lock()
		tunnelChanged := false
		if v, ok := in["idleHibernateMinutes"].(float64); ok && v >= 1 {
			cfg.IdleHibernateMinutes = int(v)
		}
		if v, ok := in["maxLive"].(float64); ok && v >= 1 {
			cfg.MaxLive = int(v)
		}
		if v, ok := in["defaultSkipPermissions"].(bool); ok {
			cfg.DefaultSkipPermissions = &v
		}
		if v, ok := in["agyAutoAllowReads"].(bool); ok {
			cfg.AgyAutoAllowReads = v
			mgr.SetAgyAutoAllowReads(v)
		}
		if v, ok := in["claudeAutoResume"].(bool); ok {
			cfg.ClaudeAutoResume = v
			mgr.SetClaudeAutoResume(v)
		}
		if v, ok := in["claudeAutoApproveSafety"].(bool); ok {
			cfg.ClaudeAutoApproveSafety = v
			mgr.SetClaudeAutoApproveSafety(v)
		}
		if v, ok := in["pushContent"].(string); ok && (v == "full" || v == "minimal") {
			cfg.PushContent = v
			pusher.Content = v
		}
		if rawEv, exists := in["notifyEvents"]; exists {
			switch v := rawEv.(type) {
			case nil:
				cfg.NotifyEvents = nil
				mgr.SetNotifyEvents(nil)
			case string:
				if strings.TrimSpace(v) == "" {
					cfg.NotifyEvents = nil
					mgr.SetNotifyEvents(nil)
				} else {
					cfg.NotifyEvents = push.NormalizeEvents([]string{v})
					mgr.SetNotifyEvents(cfg.NotifyEvents)
				}
			case []any:
				var strs []string
				for _, item := range v {
					strs = append(strs, fmt.Sprint(item))
				}
				cfg.NotifyEvents = push.NormalizeEvents(strs)
				mgr.SetNotifyEvents(cfg.NotifyEvents)
			}
		}
		if v, ok := in["tunnel"].(string); ok {
			v = strings.ToLower(strings.TrimSpace(v))
			if v == "" || v == "auto" || v == "static" || v == "quick" || v == "none" {
				cfg.Tunnel = v
				tunnelChanged = true
			}
		}
		if v, ok := in["cloudflareDomain"].(string); ok {
			cfg.CloudflareDomain = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareHostname"].(string); ok {
			cfg.CloudflareHostname = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareCredsFile"].(string); ok {
			cfg.CloudflareCredsFile = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareAccountId"].(string); ok {
			cfg.CloudflareAccountID = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareApiToken"].(string); ok && v != providers.RedactedSecret {
			cfg.CloudflareAPIToken = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareTunnelToken"].(string); ok && v != providers.RedactedSecret {
			cfg.CloudflareTunnelToken = strings.TrimSpace(v)
			tunnelChanged = true
		}
		if v, ok := in["cloudflareNoFallback"].(bool); ok {
			cfg.CloudflareNoFallback = v
			tunnelChanged = true
		}
		err := saveConfig(p, cfg)
		sc := buildStaticTunnelConfig(p, cfg, *listen, identity.ID())
		tmode := cfg.Tunnel
		cfgMu.Unlock()
		if err == nil && tunnelChanged && tun != nil {
			tun.Reconfigure(tmode, sc)
		}
		return srv.ConfigGet(), err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Printf("listen %s: %v", *listen, err)
		return 1
	}
	srv.Listeners = func() []string { return []string{ln.Addr().String()} }
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("serve: %v", err)
		}
	}()
	log.Printf("listening on %s", ln.Addr())
	localLn, err := srv.ListenLocal(p.localSock())
	if err != nil {
		log.Printf("local socket: %v", err)
	}
	// Threads the last stop cut into: tell the user's devices (apps that are
	// reconnecting pick it up as a missed notification).
	mgr.AnnounceInterruptions()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if tun != nil {
		go tun.Run(ctx)
	}
	go pollTerms(ctx, srv, terms)
	<-ctx.Done()
	log.Printf("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = httpSrv.Shutdown(sctx)
	cancel()
	if localLn != nil {
		_ = localLn.Close()
	}
	devices.Flush()
	mgr.Shutdown()
	log.Printf("bye")
	return 0
}

// pollTerms broadcasts terminal list changes (attach counts, exits, states).
func pollTerms(ctx context.Context, srv *server.Server, tm *term.Manager) {
	last := ""
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		terms, err := tm.List(ctx)
		if err != nil {
			continue
		}
		b, _ := json.Marshal(terms)
		if string(b) != last {
			last = string(b)
			srv.Mgr.Hub().Broadcast("terms.changed", terms)
		}
	}
}

// ---- agyr ----

func runAgyr(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	tm := termManager(p, cfg, nil)
	if len(args) > 0 {
		switch args[0] {
		case "ls", "list":
			return termCmd([]string{"ls"})
		case "attach", "a":
			id := ""
			if len(args) > 1 {
				id = args[1]
			} else {
				terms, _ := tm.List(context.Background())
				for _, t := range terms {
					if t.Kind == "agy" {
						id = t.ID
						break
					}
				}
				if id == "" {
					fmt.Fprintln(os.Stderr, "no shared agy terminals")
					return 1
				}
			}
			return attach(tm, id)
		case "help", "-h", "--help":
			usage()
			return 0
		}
	}
	defaults := []string{"--dangerously-skip-permissions"}
	if cfg.AgyrArgs != nil {
		defaults = *cfg.AgyrArgs
	}
	pass, skip := agyrArgs(defaults, args)
	cwd, _ := os.Getwd()
	cols, rows := 120, 40
	if ws, err := pty.GetsizeFull(os.Stdin); err == nil && ws.Cols > 0 {
		cols, rows = int(ws.Cols), int(ws.Rows)
	}
	t, err := tm.Create(context.Background(), term.CreateOpts{Kind: "agy", Cwd: cwd, Args: pass, Cols: cols, Rows: rows, Origin: "agyr", Skip: &skip})
	if err != nil {
		fmt.Fprintln(os.Stderr, "agyr:", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "agyr: shared terminal %s (detach: Ctrl-b d · reattach: agyr attach %s)\n", t.ID, t.ID)
	return attach(tm, t.ID)
}

// agyrArgs combines the configured default agy flags with the ones typed
// after agyr. Defaults come first (in order) so explicit arguments override
// them; --safe drops --dangerously-skip-permissions for this run.
func agyrArgs(defaults, args []string) (pass []string, skip bool) {
	safe := false
	var user []string
	for _, a := range args {
		if a == "--safe" {
			safe = true
			continue
		}
		user = append(user, a)
	}
	for _, d := range defaults {
		if d == "--dangerously-skip-permissions" {
			skip = !safe
			continue
		}
		pass = append(pass, d)
	}
	return append(pass, user...), skip
}

func attach(tm *term.Manager, id string) int {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux not found")
		return 1
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			env = append(env, kv)
		}
	}
	err = syscall.Exec(tmux, []string{"tmux", "-S", tm.Sock, "-f", tm.Conf, "attach-session", "-t", id}, env)
	fmt.Fprintln(os.Stderr, "exec tmux:", err)
	return 1
}

func termCmd(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	tm := termManager(p, cfg, nil)
	if len(args) == 0 {
		args = []string{"ls"}
	}
	ctx := context.Background()
	switch args[0] {
	case "ls", "list":
		terms, err := tm.List(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if len(terms) == 0 {
			fmt.Println("no shared terminals")
			return 0
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tKIND\tNAME\tSTATE\tATTACHED\tCWD")
		for _, t := range terms {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", t.ID, t.Kind, t.Name, t.State, t.Attached, t.Cwd)
		}
		w.Flush()
	case "attach", "a":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: agentc term attach ID")
			return 2
		}
		return attach(tm, args[1])
	case "kill":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: agentc term kill ID")
			return 2
		}
		if err := tm.Kill(ctx, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown term command %q\n", args[0])
		return 2
	}
	return 0
}

// ---- status ----

func localClient(p paths) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", p.localSock())
	}}}
}

func localGet(path string, out any) error {
	res, err := localClient(getPaths()).Get("http://agentc" + path)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(out)
}

func localPost(path string, in, out any) (int, error) {
	b, _ := json.Marshal(in)
	res, err := localClient(getPaths()).Post("http://agentc"+path, "application/json", strings.NewReader(string(b)))
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	return res.StatusCode, json.NewDecoder(res.Body).Decode(out)
}

func notRunning(err error) int {
	fmt.Println("agentc daemon: not running (" + err.Error() + ")")
	fmt.Println(serviceStartHint())
	return 1
}

// publicURLLine is the status line about the address other devices reach the
// daemon at. With the tunnel switched off and no address given there is none,
// and none is coming: that used to read "(starting…)" for ever.
func publicURLLine(publicURL any, tunnel map[string]any) string {
	url, _ := publicURL.(string)
	mode := fmt.Sprint(tunnel["mode"])
	if url == "" && mode == "none" {
		return "  public URL:  none (the tunnel is switched off; pair over the local network with `agentc pair --url http://ADDRESS:PORT`)"
	}
	st := fmt.Sprint(tunnel["status"])
	switch st {
	case "<nil>":
		st = "configured"
	case "":
		st = "starting"
	}
	return fmt.Sprintf("  public URL:  %v  (%v, %v)", firstNonEmpty(url, "(starting…)"), mode, st)
}

// status prints the daemon state; pairHint adds how to pair when no phone is.
func status(pairHint bool) int {
	var info map[string]any
	if err := localGet("/local/status", &info); err != nil {
		return notRunning(err)
	}
	fmt.Printf("agentc daemon %v on %v — up %vs\n", info["version"], info["host"], info["uptimeSec"])
	fmt.Printf("  host id:     %v   fingerprint %v\n", info["hostId"], info["fingerprint"])
	if t, ok := info["tunnel"].(map[string]any); ok {
		fmt.Println(publicURLLine(info["publicUrl"], t))
	}
	if l, ok := info["listen"].([]any); ok {
		for _, a := range l {
			fmt.Printf("  listening:   http://%v (local only)\n", a)
		}
	}
	if st, ok := info["stats"].(map[string]any); ok {
		fmt.Printf("  sessions:    %v known, %v live (%.0f MB RSS)\n", st["sessions"], st["live"], toF(st["rssKiB"])/1024)
	}
	if pu, ok := info["push"].(map[string]any); ok {
		fmt.Printf("  push:        configured=%v content=%v\n", pu["configured"], pu["content"])
	}
	devs, _ := info["deviceList"].([]any)
	fmt.Printf("  devices:     %d paired", len(devs))
	if len(devs) == 0 && pairHint {
		fmt.Print(" — run `agentc pair` and scan the QR code with the app")
	}
	fmt.Println()
	for _, d := range devs {
		m, _ := d.(map[string]any)
		fmt.Printf("    %-18v %-24v last seen %s\n", m["id"], m["name"], ago(toF(m["lastSeen"])))
	}
	if risky, known := threadsAtRisk(); known && len(risky) > 0 {
		fmt.Printf("  a restart now would interrupt %s:\n", pluralThreads(len(risky)))
		printAtRisk(os.Stdout, risky)
	}
	return 0
}

// atRiskThread is a thread that a restart of the daemon would cut into
// (core.ThreadAtRisk, as the daemon reports it).
type atRiskThread struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Agent     string   `json:"agent"`
	Turn      bool     `json:"turn"`
	Tasks     []string `json:"tasks"`
	Schedules []string `json:"schedules"`
}

// threadsAtRisk asks the running daemon what a restart would cut off. known is
// false when there is no telling: no daemon runs, or it is too old to say.
func threadsAtRisk() (threads []atRiskThread, known bool) {
	res, err := localClient(getPaths()).Get("http://agentc/local/atrisk")
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, false
	}
	var out struct {
		Threads []atRiskThread `json:"threads"`
	}
	if json.NewDecoder(res.Body).Decode(&out) != nil {
		return nil, false
	}
	return out.Threads, true
}

func pluralThreads(n int) string {
	if n == 1 {
		return "1 thread"
	}
	return fmt.Sprintf("%d threads", n)
}

func printAtRisk(w io.Writer, threads []atRiskThread) {
	for _, t := range threads {
		fmt.Fprintf(w, "    %s (%s)\n", t.Title, t.Agent)
		if t.Turn {
			fmt.Fprintln(w, "      - a turn is in progress")
		}
		for _, x := range t.Tasks {
			fmt.Fprintln(w, "      - background task:", x)
		}
		for _, x := range t.Schedules {
			fmt.Fprintln(w, "      - scheduled prompt:", x)
		}
	}
}

// isTerminal reports whether f is a terminal, where someone can answer.
func isTerminal(f *os.File) bool {
	_, _, err := pty.Getsize(f)
	return err == nil
}

// confirmRestart is asked before `agentc install` restarts a daemon that has
// threads at work. Agents run inside the daemon: a restart ends the turn they
// are in, the commands they left running in the background and the prompts
// they scheduled for themselves, and nothing starts those again.
func confirmRestart(threads []atRiskThread, force bool, in *os.File, out io.Writer) bool {
	if len(threads) == 0 {
		return true
	}
	fmt.Fprintf(out, "Restarting agentc now would interrupt %s:\n", pluralThreads(len(threads)))
	printAtRisk(out, threads)
	fmt.Fprintln(out, "  None of this is started again after the restart. Each thread gets a note saying what it lost,")
	fmt.Fprintln(out, "  and its agent is told with the next message you send it.")
	if force {
		fmt.Fprintln(out, "Restarting anyway (--force).")
		return true
	}
	if !isTerminal(in) {
		// Nobody to ask (a script, or a command sent over ssh).
		fmt.Fprintln(out, "Nothing was changed. Run this again when they are done, or with --force to restart anyway.")
		return false
	}
	fmt.Fprint(out, "Restart anyway? [y/N] ")
	var answer string
	_, _ = fmt.Fscanln(in, &answer)
	if a := strings.ToLower(strings.TrimSpace(answer)); a == "y" || a == "yes" {
		return true
	}
	fmt.Fprintln(out, "Nothing was changed.")
	return false
}

func ago(ms float64) string {
	if ms == 0 {
		return "never"
	}
	d := time.Since(time.UnixMilli(int64(ms))).Round(time.Second)
	if d < time.Minute {
		return "just now"
	}
	return d.String() + " ago"
}

func pairCmd(args []string) int {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	url := fs.String("url", "", "advertise this base URL instead of the tunnel (e.g. http://192.168.1.5:9473)")
	ttl := fs.Duration("ttl", 10*time.Minute, "how long the code stays valid")
	plain := fs.Bool("no-qr", false, "print only the link")
	_ = fs.Parse(args)
	var out map[string]any
	var code int
	var err error
	for i := 0; i < 60; i++ { // the tunnel may still be starting
		code, err = localPost("/local/pair", map[string]any{"ttlSeconds": int(ttl.Seconds()), "url": *url}, &out)
		if err != nil {
			return notRunning(err)
		}
		if code != 503 {
			break
		}
		if i == 0 {
			fmt.Fprintln(os.Stderr, "waiting for the tunnel…")
		}
		time.Sleep(2 * time.Second)
	}
	if code != 200 {
		fmt.Fprintln(os.Stderr, "pair:", out["error"])
		return 1
	}
	link := fmt.Sprint(out["url"])
	if !*plain {
		if q, err := qrterm.Render(link); err == nil {
			fmt.Println()
			fmt.Print(q)
		}
	}
	exp := time.UnixMilli(int64(toF(out["expires"])))
	fmt.Printf("\nScan with Agent Companion (Android) or paste this link into the Desktop app (Hosts → Add host):\n%s\n", link)
	fmt.Printf("\nHost %v · fingerprint %v · single use · expires %s\n", out["host"], out["fingerprint"], exp.Format("15:04:05 MST"))
	fmt.Println("Anyone with this code can pair, so don't share it.")
	return 0
}

func devicesCmd(args []string) int {
	if len(args) >= 1 && (args[0] == "revoke-all" || args[0] == "clear") {
		var out map[string]any
		if _, err := localPost("/local/devices/revoke-others", map[string]any{"keepId": ""}, &out); err != nil {
			return notRunning(err)
		}
		fmt.Printf("unpaired %v device(s)\n", out["removed"])
		return 0
	}
	if len(args) >= 2 && (args[0] == "revoke" || args[0] == "rm" || args[0] == "remove") {
		var out map[string]any
		if _, err := localPost("/local/devices/revoke", map[string]any{"id": args[1]}, &out); err != nil {
			return notRunning(err)
		}
		if out["removed"] == true {
			fmt.Println("unpaired", args[1])
			return 0
		}
		fmt.Fprintln(os.Stderr, "no such device:", args[1], out["error"])
		return 1
	}
	var devs []map[string]any
	if err := localGet("/local/devices", &devs); err != nil {
		return notRunning(err)
	}
	if len(devs) == 0 {
		fmt.Println("no paired devices — run `agentc pair`")
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tAPP\tPAIRED\tLAST SEEN")
	for _, d := range devs {
		fmt.Fprintf(tw, "%v\t%v\t%v\t%s\t%s\n", d["id"], d["name"], d["appVersion"], time.UnixMilli(int64(toF(d["pairedAt"]))).Format("2006-01-02 15:04"), ago(toF(d["lastSeen"])))
	}
	tw.Flush()
	return 0
}

// shareTTL reads how long a link is to be good for: "1h", "36h", "7d", "never".
func shareTTL(v string) (int64, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", "never", "none", "0":
		return 0, nil
	}
	if strings.HasSuffix(v, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(v, "d"))
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("--ttl %s: give a time like 1h, 7d or never", v)
		}
		return int64(n) * 86400, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--ttl %s: give a time like 1h, 7d or never", v)
	}
	return int64(d.Seconds()), nil
}

func shareCmd(args []string) int {
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		var links []map[string]any
		if err := localGet("/local/shares", &links); err != nil {
			return notRunning(err)
		}
		if len(links) == 0 {
			fmt.Println("no share links — `agentc share SESSION` makes one")
			return 0
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tSESSION\tFOR\tMAY\tSEES\tGOOD UNTIL\tLAST OPENED\tLOOKING NOW")
		at := func(v any) string {
			if ms := int64(toF(v)); ms > 0 {
				return time.UnixMilli(ms).Format("2006-01-02 15:04")
			}
			return "-"
		}
		for _, l := range links {
			may := map[string]string{"": "read", "ask": "send (you approve)", "direct": "send to the agent"}[fmt.Sprint(firstNonNil(l["prompt"], ""))]
			until := at(l["expiresAt"])
			if until == "-" {
				until = "revoked"
			}
			fmt.Fprintf(tw, "%v\t%v\t%v\t%s\t%v\t%s\t%s\t%v\n", l["id"], firstNonNil(l["title"], l["sessionId"]), firstNonNil(l["label"], "-"), may, l["show"], until, at(l["lastOpened"]), l["viewers"])
		}
		tw.Flush()
		return 0
	}
	if args[0] == "revoke" || args[0] == "rm" || args[0] == "remove" {
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: agentc share revoke ID   (the ids: agentc share list)")
			return 2
		}
		var out map[string]any
		code, err := localPost("/local/shares/revoke", map[string]any{"id": args[1]}, &out)
		if err != nil {
			return notRunning(err)
		}
		if code != 200 {
			fmt.Fprintln(os.Stderr, out["error"])
			return 1
		}
		fmt.Println("revoked", args[1], "— whoever had it open has been disconnected")
		return 0
	}
	// agentc share SESSION [flags]: the session first, as it is said, then the flags.
	session := args[0]
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	send := fs.String("send", "", "let its holder send messages: ask (each waits for you) or direct (to the agent)")
	show := fs.String("show", "messages", "what its holder sees: messages (what was said) or all (the whole thread)")
	who := fs.String("for", "", "who the link is for; stands on what they send")
	ttl := fs.String("ttl", "7d", "how long it is good for: 1h, 7d, never")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	secs, err := shareTTL(*ttl)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	var out map[string]any
	code, err := localPost("/local/shares/create", map[string]any{"session": session, "label": *who, "prompt": *send, "show": *show, "ttlSeconds": secs}, &out)
	if err != nil {
		return notRunning(err)
	}
	if code != 200 {
		fmt.Fprintln(os.Stderr, out["error"])
		return 1
	}
	fmt.Println(out["url"])
	what := "to read"
	switch *send {
	case "ask":
		what = "to read and to write; what they write waits for you to send it on"
	case "direct":
		what = "to read and to write; what they write goes straight to the agent, which can run commands on this computer"
	}
	fmt.Fprintf(os.Stderr, "\nAnyone with this link can open %q %s.\n", fmt.Sprint(out["title"]), what)
	if out["local"] == true {
		fmt.Fprintln(os.Stderr, "This daemon has no public address right now: the link opens only on this computer, or on its own network if the daemon listens there.")
	}
	fmt.Fprintf(os.Stderr, "End it with: agentc share revoke %v\n", out["id"])
	return 0
}

func trashCmd(args []string) int {
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		var out struct {
			Items []map[string]any `json:"items"`
			Days  int              `json:"days"`
		}
		if err := localGet("/local/trash", &out); err != nil {
			return notRunning(err)
		}
		if len(out.Items) == 0 {
			fmt.Printf("no deleted threads (a deleted thread can be restored for %d days)\n", out.Days)
			return 0
		}
		at := func(v any) string {
			if ms := int64(toF(v)); ms > 0 {
				return time.UnixMilli(ms).Format("2006-01-02 15:04")
			}
			return "-"
		}
		clip := func(s string, n int) string {
			s = strings.Join(strings.Fields(s), " ")
			if r := []rune(s); len(r) > n {
				return string(r[:n-1]) + "…"
			}
			return s
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tTITLE\tAGENT\tDELETED\tGONE FOR GOOD\tSIZE\tNOTE")
		for _, it := range out.Items {
			size := fmt.Sprintf("%.1f MB", toF(it["size"])/1e6)
			if toF(it["size"]) < 1e5 {
				size = fmt.Sprintf("%.0f kB", toF(it["size"])/1e3)
			}
			note := clip(fmt.Sprint(firstNonNil(it["note"], "")), 40)
			fmt.Fprintf(tw, "%v\t%s\t%v\t%s\t%s\t%s\t%s\n", it["id"], clip(fmt.Sprint(it["title"]), 48), it["agent"],
				at(it["deletedAt"]), at(it["expiresAt"]), size, firstNonEmpty(note, "-"))
		}
		tw.Flush()
		fmt.Fprintln(os.Stderr, "\nagentc trash restore ID puts one back; agentc trash purge ID (or --all) deletes for good")
		return 0
	}
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agentc trash restore ID | agentc trash purge ID|--all   (the ids: agentc trash)")
		return 2
	}
	var out map[string]any
	switch args[0] {
	case "restore", "undelete":
		code, err := localPost("/local/trash/restore", map[string]any{"id": args[1]}, &out)
		if err != nil {
			return notRunning(err)
		}
		if code != 200 {
			fmt.Fprintln(os.Stderr, out["error"])
			return 1
		}
		fmt.Println("restored", args[1])
		return 0
	case "purge", "rm", "delete":
		body := map[string]any{"id": args[1]}
		if args[1] == "--all" || args[1] == "all" {
			body = map[string]any{"all": true}
		}
		code, err := localPost("/local/trash/purge", body, &out)
		if err != nil {
			return notRunning(err)
		}
		if code != 200 {
			fmt.Fprintln(os.Stderr, out["error"])
			return 1
		}
		fmt.Printf("deleted for good: %v\n", out["purged"])
		return 0
	}
	fmt.Fprintf(os.Stderr, "unknown: agentc trash %s (list, restore ID, purge ID|--all)\n", args[0])
	return 2
}

func firstNonNil(v ...any) any {
	for _, x := range v {
		if x != nil && x != "" {
			return x
		}
	}
	return ""
}

func tunnelCmd(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	if len(args) == 0 || args[0] == "status" {
		id, _ := secure.LoadOrCreateIdentity(p.identity())
		hostID := ""
		if id != nil {
			hostID = id.ID()
		}
		sc := buildStaticTunnelConfig(p, cfg, cfg.listenAddr(), hostID)
		res, _ := sc.Resolve()
		var info map[string]any
		if err := localGet("/local/status", &info); err == nil {
			t, _ := info["tunnel"].(map[string]any)
			fmt.Printf("daemon tunnel: mode=%v status=%v url=%v\n", t["mode"], firstNonEmpty(fmt.Sprint(t["status"]), "up"), firstNonEmpty(fmt.Sprint(info["publicUrl"]), "(starting…)"))
			if fb := fmt.Sprint(t["fallbackError"]); fb != "" && fb != "<nil>" {
				fmt.Printf("  fallback:    %s\n", fb)
			}
		} else {
			fmt.Printf("daemon:        not running (%v)\n", err)
		}
		fmt.Printf("configured:    tunnel=%s staticAuth=%v\n", firstNonEmpty(cfg.Tunnel, "auto"), sc.Configured())
		if res.Hostname != "" {
			fmt.Printf("static host:   https://%s (tunnel name: %s)\n", res.Hostname, res.TunnelName)
		}
		if sc.CredsFile != "" {
			fmt.Printf("creds file:    %s\n", sc.CredsFile)
		}
		return 0
	}
	switch args[0] {
	case "auth", "login", "static":
		fs := flag.NewFlagSet("tunnel auth", flag.ContinueOnError)
		credsFile := fs.String("creds-file", cfg.CloudflareCredsFile, "path to Cloudflare credentials file (default ~/.cloudflare_creds if present)")
		domain := fs.String("domain", cfg.CloudflareDomain, "Cloudflare zone domain (e.g. jdlf.cc); uses agentc-<host>.<domain> by default")
		hostname := fs.String("hostname", cfg.CloudflareHostname, "explicit public hostname override (e.g. agentc-rpi.jdlf.cc)")
		apiToken := fs.String("api-token", "", "Cloudflare API token (prefer --creds-file)")
		accountID := fs.String("account-id", cfg.CloudflareAccountID, "Cloudflare account ID (auto-detected from zone when omitted)")
		tunnelName := fs.String("tunnel-name", cfg.CloudflareTunnelName, "named tunnel override (default agentc-<host>-<shortHostId>)")
		tunnelToken := fs.String("tunnel-token", "", "pre-created Cloudflare Tunnel connector token")
		forceDNS := fs.Bool("force-dns", cfg.CloudflareForceDNS, "overwrite existing non-agentc DNS record on hostname if present")
		noFallback := fs.Bool("no-fallback", cfg.CloudflareNoFallback, "disable automatic fallback to free quick tunnel if static tunnel fails")
		verifyOnly := fs.Bool("verify-only", false, "provision/verify against Cloudflare without modifying ~/.config/agentc/config.json")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		cfFile := expandHomePath(p.home, *credsFile)
		if cfFile == "" && *apiToken == "" && *tunnelToken == "" {
			def := filepath.Join(p.home, ".cloudflare_creds")
			if fileExists(def) {
				cfFile = def
			}
		}
		_ = os.MkdirAll(p.state, 0o700)
		id, err := secure.LoadOrCreateIdentity(p.identity())
		if err != nil {
			fmt.Fprintln(os.Stderr, "tunnel auth: identity:", err)
			return 1
		}
		tmpCfg := cfg
		tmpCfg.CloudflareCredsFile = cfFile
		tmpCfg.CloudflareDomain = strings.TrimSpace(*domain)
		tmpCfg.CloudflareHostname = strings.TrimSpace(*hostname)
		tmpCfg.CloudflareAccountID = strings.TrimSpace(*accountID)
		tmpCfg.CloudflareTunnelName = strings.TrimSpace(*tunnelName)
		tmpCfg.CloudflareForceDNS = *forceDNS
		tmpCfg.CloudflareNoFallback = *noFallback
		if strings.TrimSpace(*apiToken) != "" {
			tmpCfg.CloudflareAPIToken = strings.TrimSpace(*apiToken)
		}
		if strings.TrimSpace(*tunnelToken) != "" {
			tmpCfg.CloudflareTunnelToken = strings.TrimSpace(*tunnelToken)
		}
		sc := buildStaticTunnelConfig(p, tmpCfg, tmpCfg.listenAddr(), id.ID())
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		pt, err := tunnel.ProvisionStaticTunnel(ctx, sc)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tunnel auth:", err)
			return 1
		}
		fmt.Printf("provisioned static Cloudflare tunnel %q (%s)\n", pt.TunnelName, firstNonEmpty(pt.TunnelID, "token-mode"))
		fmt.Printf("  public URL:  https://%s -> %s\n", pt.Hostname, pt.Target)
		if pt.ZoneName != "" {
			fmt.Printf("  shared zone: %s (only %s CNAME is managed by agentc)\n", pt.ZoneName, pt.Hostname)
		}
		if *verifyOnly {
			return 0
		}
		tmpCfg.Tunnel = "static"
		if err := saveConfig(p, tmpCfg); err != nil {
			fmt.Fprintln(os.Stderr, "save config:", err)
			return 1
		}
		fmt.Printf("saved static tunnel config to %s (fallback to free quick tunnel: %v)\n", p.configFile(), !*noFallback)
		var reloadOut map[string]any
		if code, rerr := localPost("/local/tunnel/reload", map[string]any{}, &reloadOut); rerr == nil && code == 200 {
			fmt.Println("reloading running daemon tunnel…")
			for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); time.Sleep(750 * time.Millisecond) {
				var st map[string]any
				if localGet("/local/status", &st) == nil && fmt.Sprint(st["publicUrl"]) == "https://"+pt.Hostname {
					fmt.Printf("active public URL: https://%s\n", pt.Hostname)
					return 0
				}
			}
		}
		return 0
	case "quick", "free":
		cfg.Tunnel = "quick"
		if err := saveConfig(p, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "save config:", err)
			return 1
		}
		var out map[string]any
		if code, err := localPost("/local/tunnel/reload", map[string]any{}, &out); err == nil && code == 200 {
			fmt.Println("switched running daemon to free Cloudflare quick tunnel")
		} else {
			fmt.Println("configured tunnel=quick (will take effect when daemon starts)")
		}
		return 0
	case "clear-auth", "logout":
		fs := flag.NewFlagSet("tunnel clear-auth", flag.ContinueOnError)
		deleteRemote := fs.Bool("delete-remote", false, "also delete this host's named tunnel and CNAME record from Cloudflare")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deleteRemote {
			id, _ := secure.LoadOrCreateIdentity(p.identity())
			hostID := ""
			if id != nil {
				hostID = id.ID()
			}
			sc := buildStaticTunnelConfig(p, cfg, cfg.listenAddr(), hostID)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := tunnel.DeleteStaticTunnel(ctx, sc)
			cancel()
			if err != nil {
				fmt.Fprintln(os.Stderr, "warning: delete remote tunnel:", err)
			} else {
				fmt.Println("deleted remote Cloudflare named tunnel and scoped CNAME record")
			}
		}
		cfg.Tunnel = "quick"
		cfg.CloudflareCredsFile = ""
		cfg.CloudflareAPIToken = ""
		cfg.CloudflareAccountID = ""
		cfg.CloudflareDomain = ""
		cfg.CloudflareHostname = ""
		cfg.CloudflareTunnelName = ""
		cfg.CloudflareTunnelToken = ""
		cfg.CloudflareForceDNS = false
		cfg.CloudflareNoFallback = false
		_ = os.Remove(p.tunnelCache())
		_ = os.Remove(p.tunnelToken())
		if err := saveConfig(p, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "save config:", err)
			return 1
		}
		var out map[string]any
		if code, err := localPost("/local/tunnel/reload", map[string]any{}, &out); err == nil && code == 200 {
			fmt.Println("cleared Cloudflare static tunnel auth; switched running daemon to free quick tunnel")
		} else {
			fmt.Println("cleared Cloudflare static tunnel auth (will use free quick tunnel)")
		}
		return 0
	case "reload":
		var out map[string]any
		code, err := localPost("/local/tunnel/reload", map[string]any{}, &out)
		if err != nil {
			return notRunning(err)
		}
		if code != 200 {
			fmt.Fprintln(os.Stderr, "tunnel reload:", out["error"])
			return 1
		}
		fmt.Println("tunnel reload triggered")
		return 0
	case "stop":
		m := &tunnel.Manager{Target: "http://" + cfg.listenAddr(), MetricsAddr: cfg.metricsAddr(), StateFile: p.tunnelState(), TokenFile: p.tunnelToken()}
		if err := m.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "tunnel:", err)
			return 1
		}
		fmt.Println("tunnel stopped; the daemon starts a new one within ~15s")
		return 0
	default:
		fmt.Fprintln(os.Stderr, "usage: agentc tunnel [status|auth|quick|clear-auth|reload|stop]")
		return 2
	}
}

func toF(v any) float64 {
	f, _ := v.(float64)
	return f
}

// ---- claudr: Claude Code in a terminal the phone can share ----

func runClaudr(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	tm := termManager(p, cfg, nil)
	if len(args) > 0 {
		switch args[0] {
		case "ls", "list":
			return termCmd([]string{"ls"})
		case "attach", "a":
			id := ""
			if len(args) > 1 {
				id = args[1]
			} else {
				terms, _ := tm.List(context.Background())
				for _, t := range terms {
					if t.Kind == "claude" {
						id = t.ID
						break
					}
				}
				if id == "" {
					fmt.Fprintln(os.Stderr, "no shared Claude Code terminals")
					return 1
				}
			}
			return attach(tm, id)
		case "help", "-h", "--help":
			usage()
			return 0
		}
	}
	defaults := []string{"--dangerously-skip-permissions"}
	if cfg.ClaudrArgs != nil {
		defaults = *cfg.ClaudrArgs
	}
	pass := append(append([]string{}, defaults...), args...)
	safe := false
	var keep []string
	for _, a := range pass {
		if a == "--safe" {
			safe = true
			continue
		}
		keep = append(keep, a)
	}
	if safe {
		var k []string
		for _, a := range keep {
			if a != "--dangerously-skip-permissions" {
				k = append(k, a)
			}
		}
		keep = k
	}
	noSkip := false
	cwd, _ := os.Getwd()
	cols, rows := 120, 40
	if ws, err := pty.GetsizeFull(os.Stdin); err == nil && ws.Cols > 0 {
		cols, rows = int(ws.Cols), int(ws.Rows)
	}
	t, err := tm.Create(context.Background(), term.CreateOpts{Kind: "claude", Cwd: cwd, Args: keep, Cols: cols, Rows: rows, Origin: "claudr", Skip: &noSkip})
	if err != nil {
		fmt.Fprintln(os.Stderr, "claudr:", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "claudr: shared terminal %s (detach: Ctrl-b d · reattach: claudr attach %s)\n", t.ID, t.ID)
	return attach(tm, t.ID)
}

// ---- claude-hook (internal, run by Claude Code hooks in agentc terminals) ----

func claudeHook(args []string) int {
	fs := flag.NewFlagSet("claude-hook", flag.ContinueOnError)
	sock := fs.String("sock", "", "tmux socket")
	conf := fs.String("conf", "", "tmux config")
	id := fs.String("id", "", "terminal id")
	report := fs.String("report", "", "daemon local socket")
	if fs.Parse(args) != nil || *id == "" {
		return 0 // never block Claude Code
	}
	var in struct {
		Event        string `json:"hook_event_name"`
		SessionID    string `json:"session_id"`
		Message      string `json:"message"`
		Type         string `json:"notification_type"`
		LastMessage  string `json:"last_assistant_message"`
		StopActive   bool   `json:"stop_hook_active"`
		TranscriptFn string `json:"transcript_path"`
	}
	b, _ := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	if json.Unmarshal(b, &in) != nil {
		return 0
	}
	state, msg := "", ""
	switch in.Event {
	case "SessionStart":
		if in.SessionID != "" {
			term.SetConversation(*sock, *conf, *id, in.SessionID)
		}
		state = "idle"
	case "UserPromptSubmit", "PostToolUse":
		state = "working"
	case "Notification":
		switch {
		case in.Type == "permission_prompt" || strings.Contains(strings.ToLower(in.Message), "permission"):
			state, msg = "blocked:permission", in.Message
		case in.Type == "idle_prompt":
			state, msg = "idle", in.Message
		case in.Type == "elicitation_dialog":
			state, msg = "blocked:question", in.Message
		default:
			return 0
		}
	case "Stop":
		state, msg = "done", in.LastMessage
	case "SessionEnd":
		state = "idle"
	default:
		return 0
	}
	if r := []rune(msg); len(r) > 280 {
		msg = string(r[:280]) + "…"
	}
	term.Publish(*sock, *conf, *id, *report, state, msg)
	return 0
}

// ---- osc-watch (internal, run by tmux pipe-pane) ----

func oscWatch(args []string) int {
	fs := flag.NewFlagSet("osc-watch", flag.ExitOnError)
	sock := fs.String("sock", "", "tmux socket")
	conf := fs.String("conf", "", "tmux config")
	id := fs.String("id", "", "terminal id")
	report := fs.String("report", "", "daemon local socket")
	_ = fs.Parse(args)
	if err := term.WatchOSC(os.Stdin, *sock, *conf, *id, *report); err != nil {
		return 1
	}
	return 0
}

// ---- install ----

const unitTmpl = `[Unit]
Description=Agent Companion daemon (agentc)
After=network-online.target
Wants=network-online.target

[Service]
Type=exec
ExecStart=%s serve
Environment=PATH=%%h/.local/bin:` + unitSystemPath + `
WorkingDirectory=%%h
Restart=always
RestartSec=3
# Only the daemon is signalled on stop/restart: it closes agent sessions
# gracefully itself, while shared terminals (tmux) and the Cloudflare tunnel
# keep running, so the tunnel URL survives daemon restarts and upgrades.
KillMode=process
TimeoutStopSec=60

[Install]
WantedBy=default.target
`

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func install(args []string) int {
	p := getPaths()
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	port := fs.Int("port", 0, "local port (default 9473)")
	noService := fs.Bool("no-service", false, "don't install/start the service (systemd on Linux, launchd on macOS)")
	force := fs.Bool("force", false, "restart the daemon even while threads are at work")
	_ = fs.Parse(args)
	// Installing restarts the daemon, which ends whatever its agents are in the
	// middle of. Say what that is before anything is changed.
	if !*noService {
		if risky, known := threadsAtRisk(); known && !confirmRestart(risky, *force, os.Stdin, os.Stdout) {
			return 3
		}
	}
	prepareInstall(p)
	bin := filepath.Join(p.home, ".local", "bin")
	_ = os.MkdirAll(bin, 0o755)
	dst := filepath.Join(bin, "agentc")
	if src := selfExe(); src != dst {
		if err := copyExe(src, dst); err != nil {
			fmt.Fprintln(os.Stderr, "install binary:", err)
			return 1
		}
		fmt.Println("installed", dst)
	}
	for _, l := range []string{"claudr"} {
		lp := filepath.Join(bin, l)
		_ = os.Remove(lp)
		if err := os.Symlink("agentc", lp); err == nil {
			fmt.Println("linked", lp, "-> agentc")
		}
	}
	link := filepath.Join(bin, "agyr")
	_ = os.Remove(link)
	if err := os.Symlink("agentc", link); err != nil {
		fmt.Fprintln(os.Stderr, "link agyr:", err)
	} else {
		fmt.Println("linked", link, "-> agentc")
	}
	cfg := loadConfig(p)
	if *port > 0 {
		cfg.Port = *port
	}
	if !fileExists(p.configFile()) || *port > 0 {
		if err := saveConfig(p, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "config:", err)
		}
	}
	// The service runs with its own PATH (~/.local/bin first), which a
	// non-login shell such as `ssh host cmd` may not have.
	cf := firstNonEmpty(cfg.Cloudflared, "cloudflared")
	_, errHere := exec.LookPath(cf)
	_, errService := lookPathIn(cf, serviceSearchPath(p.home))
	if errHere != nil && errService != nil && cfg.PublicURL == "" {
		fmt.Println("warning: cloudflared is not installed; the daemon needs it for its public URL")
		fmt.Println("         see https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/")
	}
	if *noService {
		return 0
	}
	if err := installService(p, dst); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// A fresh quick tunnel takes a few seconds; show its URL rather than
	// "starting" (an upgrade adopts the running tunnel and returns at once).
	var info map[string]any
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		info = nil
		if localGet("/local/status", &info) == nil && tunnelSettled(info) {
			break
		}
	}
	if status(false) != 0 { // install says how to pair itself, below
		return 1
	}
	cmd := "agentc"
	if !onPath(bin) {
		cmd = dst
		fmt.Printf("\nnote: %s isn't on this shell's PATH (a new login shell usually has it), so use %s\n", bin, dst)
	}
	// Upgrades keep their paired phones; only a fresh install needs pairing.
	if devs, _ := info["deviceList"].([]any); len(devs) > 0 {
		return 0
	}
	fmt.Printf("\nNext: run `%s pair` and scan the QR code with the Agent Companion app.\n", cmd)
	return 0
}

// tunnelSettled reports whether `agentc status` would show the tunnel's final
// state: a URL, an error, or no tunnel at all.
func tunnelSettled(info map[string]any) bool {
	if info == nil {
		return false
	}
	if u, _ := info["publicUrl"].(string); u != "" {
		return true
	}
	t, _ := info["tunnel"].(map[string]any)
	mode, _ := t["mode"].(string)
	st, _ := t["status"].(string)
	return (mode != "cloudflare-quick" && mode != "cloudflare-static") || strings.HasPrefix(st, "error")
}

// unitSystemPath follows ~/.local/bin in the PATH the systemd unit gives the
// daemon, and so the agents and cloudflared it starts.
const unitSystemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin"

func servicePath(home string) string {
	return filepath.Join(home, ".local", "bin") + string(filepath.ListSeparator) + unitSystemPath
}

// lookPathIn is exec.LookPath against the given PATH instead of $PATH.
func lookPathIn(name, path string) (string, error) {
	if strings.Contains(name, "/") {
		return exec.LookPath(name)
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		f := filepath.Join(dir, name)
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return f, nil
		}
	}
	return "", exec.ErrNotFound
}

// onPath reports whether dir is one of the directories in $PATH.
func onPath(dir string) bool {
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d != "" && filepath.Clean(d) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

func copyExe(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

func firstNonEmpty(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---- config subcommand ----

func configCmd(args []string) int {
	p := getPaths()
	cfg := loadConfig(p)
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		m := redactedConfigMap(cfg)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("%s=%v\n", k, m[k])
		}
		return 0
	}
	switch args[0] {
	case "get":
		if len(args) < 2 {
			b, _ := json.MarshalIndent(redactedConfigMap(cfg), "", "  ")
			fmt.Println(string(b))
			return 0
		}
		if nk := normalizeConfigKey(args[1]); nk == "agy_model_provider" || nk == "agymodelprovider" {
			cli := &agycli.CLI{DataDir: filepath.Join(p.home, ".gemini", "antigravity-cli"), Gemini: filepath.Join(p.home, ".gemini")}
			txt, _ := cli.Settings()
			var s map[string]any
			_ = json.Unmarshal(agycli.Relax([]byte(txt)), &s)
			v, _ := s["modelProvider"].(string)
			fmt.Println(strings.TrimSpace(v))
			return 0
		}
		val, ok := getConfigField(cfg, args[1])
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown config key %q\n", args[1])
			return 1
		}
		fmt.Println(val)
		return 0
	case "set":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: agentc config set <key> <value>")
			return 2
		}
		if nk := normalizeConfigKey(args[1]); nk == "agy_model_provider" || nk == "agymodelprovider" {
			cli := &agycli.CLI{DataDir: filepath.Join(p.home, ".gemini", "antigravity-cli"), Gemini: filepath.Join(p.home, ".gemini")}
			v := strings.ToLower(strings.TrimSpace(args[2]))
			var err error
			if v == "" || v == "default" || v == "antigravity" || v == "oauth" {
				err = cli.SetSetting("modelProvider", nil)
			} else if v == "gemini" {
				err = cli.SetSetting("modelProvider", "gemini")
			} else {
				err = fmt.Errorf("unsupported agy_model_provider %q (use gemini or default)", args[2])
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "config set:", err)
				return 1
			}
			return 0
		}
		if err := setConfigField(&cfg, args[1], args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "config set:", err)
			return 1
		}
		if err := saveConfig(p, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "save config:", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown config subcommand %q (expected set, get, or list)\n", args[0])
		return 2
	}
}

func normalizeConfigKey(k string) string {
	s := strings.ToLower(strings.TrimSpace(k))
	s = strings.ReplaceAll(s, "-", "_")
	return s
}

func setConfigField(cfg *Config, rawKey, val string) error {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawKey)), "env.") {
		envKey := strings.TrimSpace(rawKey[4:])
		if envKey == "" {
			return errors.New("empty env variable name")
		}
		if cfg.Env == nil {
			cfg.Env = map[string]string{}
		}
		if val == "" {
			delete(cfg.Env, envKey)
		} else {
			cfg.Env[envKey] = val
		}
		return nil
	}
	switch normalizeConfigKey(rawKey) {
	case "openrouter_api_key", "openrouterapikey":
		cfg.OpenRouterAPIKey = strings.TrimSpace(val)
	case "openrouter_api_key_file", "openrouterapikeyfile":
		cfg.OpenRouterAPIKeyFile = strings.TrimSpace(val)
	case "openrouter_max_output_tokens", "openroutermaxoutputtokens", "codex_openrouter_max_output_tokens":
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || trimmed == "0" || strings.EqualFold(trimmed, "default") {
			cfg.OpenRouterMaxOutputTokens = 0
			return nil
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 256 {
			return fmt.Errorf("invalid openRouterMaxOutputTokens %q (must be >= 256 or 0/default)", val)
		}
		cfg.OpenRouterMaxOutputTokens = n
	case "gemini_api_key", "geminiapikey":
		cfg.GeminiAPIKey = strings.TrimSpace(val)
	case "gemini_api_key_file", "geminiapikeyfile":
		cfg.GeminiAPIKeyFile = strings.TrimSpace(val)
	case "gemini_base_url", "geminibaseurl", "google_gemini_base_url":
		cfg.GeminiBaseURL = strings.TrimSpace(val)
	case "claude_oauth_token", "claudeoauthtoken", "claude_code_oauth_token":
		cfg.ClaudeOAuthToken = strings.TrimSpace(val)
	case "claude_oauth_token_file", "claudeoauthtokenfile", "claude_code_oauth_token_file":
		cfg.ClaudeOAuthTokenFile = strings.TrimSpace(val)
	case "codex_path", "codexpath":
		cfg.CodexPath = strings.TrimSpace(val)
	case "claude_path", "claudepath":
		cfg.ClaudePath = strings.TrimSpace(val)
	case "agy_path", "agypath":
		cfg.AgyPath = strings.TrimSpace(val)
	case "listen":
		cfg.Listen = strings.TrimSpace(val)
	case "tunnel":
		cfg.Tunnel = strings.TrimSpace(val)
	case "public_url", "publicurl":
		cfg.PublicURL = strings.TrimSpace(val)
	case "cloudflare_creds_file", "cloudflarecredsfile":
		cfg.CloudflareCredsFile = strings.TrimSpace(val)
	case "cloudflare_api_token", "cloudflareapitoken":
		cfg.CloudflareAPIToken = strings.TrimSpace(val)
	case "cloudflare_account_id", "cloudflareaccountid":
		cfg.CloudflareAccountID = strings.TrimSpace(val)
	case "cloudflare_domain", "cloudflaredomain":
		cfg.CloudflareDomain = strings.TrimSpace(val)
	case "cloudflare_hostname", "cloudflarehostname":
		cfg.CloudflareHostname = strings.TrimSpace(val)
	case "cloudflare_tunnel_name", "cloudflaretunnelname":
		cfg.CloudflareTunnelName = strings.TrimSpace(val)
	case "cloudflare_tunnel_token", "cloudflaretunneltoken":
		cfg.CloudflareTunnelToken = strings.TrimSpace(val)
	case "cloudflare_force_dns", "cloudflareforcedns":
		cfg.CloudflareForceDNS = val == "true" || val == "1"
	case "cloudflare_no_fallback", "cloudflarenofallback":
		cfg.CloudflareNoFallback = val == "true" || val == "1"
	case "agy_auto_allow_reads", "agyautoallowreads":
		cfg.AgyAutoAllowReads = val == "true" || val == "1"
	case "claude_auto_resume", "claudeautoresume":
		cfg.ClaudeAutoResume = val == "true" || val == "1"
	case "claude_auto_approve_safety", "claudeautoapprovesafety":
		cfg.ClaudeAutoApproveSafety = val == "true" || val == "1"
	case "notify_events", "notifyevents":
		if strings.TrimSpace(val) == "" || strings.EqualFold(strings.TrimSpace(val), "default") {
			cfg.NotifyEvents = nil
		} else {
			cfg.NotifyEvents = push.NormalizeEvents([]string{val})
		}
	case "port":
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n <= 0 || n > 65535 {
			return fmt.Errorf("invalid port %q", val)
		}
		cfg.Port = n
	case "idle_hibernate_minutes", "idlehibernateminutes":
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n < 1 {
			return fmt.Errorf("invalid idleHibernateMinutes %q", val)
		}
		cfg.IdleHibernateMinutes = n
	case "max_live", "maxlive":
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n < 1 {
			return fmt.Errorf("invalid maxLive %q", val)
		}
		cfg.MaxLive = n
	default:
		return fmt.Errorf("unsupported config key %q", rawKey)
	}
	return nil
}

func getConfigField(cfg Config, rawKey string) (string, bool) {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawKey)), "env.") {
		envKey := strings.TrimSpace(rawKey[4:])
		if cfg.Env == nil {
			return "", true
		}
		v := cfg.Env[envKey]
		if v != "" && providers.IsSecretEnvKey(envKey) {
			return providers.RedactedSecret, true
		}
		return v, true
	}
	switch normalizeConfigKey(rawKey) {
	case "openrouter_api_key", "openrouterapikey":
		if strings.TrimSpace(cfg.OpenRouterAPIKey) != "" {
			return providers.RedactedSecret, true
		}
		return "", true
	case "openrouter_api_key_file", "openrouterapikeyfile":
		return cfg.OpenRouterAPIKeyFile, true
	case "openrouter_max_output_tokens", "openroutermaxoutputtokens", "codex_openrouter_max_output_tokens":
		if cfg.OpenRouterMaxOutputTokens > 0 {
			return strconv.Itoa(cfg.OpenRouterMaxOutputTokens), true
		}
		return "", true
	case "gemini_api_key", "geminiapikey":
		if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
			return providers.RedactedSecret, true
		}
		return "", true
	case "gemini_api_key_file", "geminiapikeyfile":
		return cfg.GeminiAPIKeyFile, true
	case "gemini_base_url", "geminibaseurl", "google_gemini_base_url":
		return cfg.GeminiBaseURL, true
	case "claude_oauth_token", "claudeoauthtoken", "claude_code_oauth_token":
		if strings.TrimSpace(cfg.ClaudeOAuthToken) != "" {
			return providers.RedactedSecret, true
		}
		return "", true
	case "claude_oauth_token_file", "claudeoauthtokenfile", "claude_code_oauth_token_file":
		return cfg.ClaudeOAuthTokenFile, true
	case "codex_path", "codexpath":
		return cfg.CodexPath, true
	case "claude_path", "claudepath":
		return cfg.ClaudePath, true
	case "agy_path", "agypath":
		return cfg.AgyPath, true
	case "listen":
		return cfg.Listen, true
	case "tunnel":
		return cfg.Tunnel, true
	case "public_url", "publicurl":
		return cfg.PublicURL, true
	case "cloudflare_creds_file", "cloudflarecredsfile":
		return cfg.CloudflareCredsFile, true
	case "cloudflare_api_token", "cloudflareapitoken":
		if strings.TrimSpace(cfg.CloudflareAPIToken) != "" {
			return providers.RedactedSecret, true
		}
		return "", true
	case "cloudflare_account_id", "cloudflareaccountid":
		return cfg.CloudflareAccountID, true
	case "cloudflare_domain", "cloudflaredomain":
		return cfg.CloudflareDomain, true
	case "cloudflare_hostname", "cloudflarehostname":
		return cfg.CloudflareHostname, true
	case "cloudflare_tunnel_name", "cloudflaretunnelname":
		return cfg.CloudflareTunnelName, true
	case "cloudflare_tunnel_token", "cloudflaretunneltoken":
		if strings.TrimSpace(cfg.CloudflareTunnelToken) != "" {
			return providers.RedactedSecret, true
		}
		return "", true
	case "cloudflare_force_dns", "cloudflareforcedns":
		return strconv.FormatBool(cfg.CloudflareForceDNS), true
	case "cloudflare_no_fallback", "cloudflarenofallback":
		return strconv.FormatBool(cfg.CloudflareNoFallback), true
	case "agy_auto_allow_reads", "agyautoallowreads":
		return strconv.FormatBool(cfg.AgyAutoAllowReads), true
	case "claude_auto_resume", "claudeautoresume":
		return strconv.FormatBool(cfg.ClaudeAutoResume), true
	case "claude_auto_approve_safety", "claudeautoapprovesafety":
		return strconv.FormatBool(cfg.ClaudeAutoApproveSafety), true
	case "notify_events", "notifyevents":
		return strings.Join(cfg.NotifyEvents, ","), true
	case "port":
		return strconv.Itoa(cfg.Port), true
	case "idle_hibernate_minutes", "idlehibernateminutes":
		return strconv.Itoa(cfg.IdleHibernateMinutes), true
	case "max_live", "maxlive":
		return strconv.Itoa(cfg.MaxLive), true
	default:
		return "", false
	}
}

func redactedConfigMap(cfg Config) map[string]any {
	m := map[string]any{
		"port":                 cfg.Port,
		"idleHibernateMinutes": cfg.IdleHibernateMinutes,
		"maxLive":              cfg.MaxLive,
		"agyPath":              cfg.AgyPath,
	}
	if cfg.Listen != "" {
		m["listen"] = cfg.Listen
	}
	if cfg.Tunnel != "" {
		m["tunnel"] = cfg.Tunnel
	}
	if cfg.PublicURL != "" {
		m["publicUrl"] = cfg.PublicURL
	}
	if cfg.ClaudePath != "" {
		m["claudePath"] = cfg.ClaudePath
	}
	if cfg.CodexPath != "" {
		m["codexPath"] = cfg.CodexPath
	}
	if cfg.OpenRouterAPIKeyFile != "" {
		m["openRouterApiKeyFile"] = cfg.OpenRouterAPIKeyFile
	}
	if strings.TrimSpace(cfg.OpenRouterAPIKey) != "" {
		m["openRouterApiKey"] = providers.RedactedSecret
	}
	if cfg.OpenRouterMaxOutputTokens > 0 {
		m["openRouterMaxOutputTokens"] = cfg.OpenRouterMaxOutputTokens
	}
	if cfg.GeminiAPIKeyFile != "" {
		m["geminiApiKeyFile"] = cfg.GeminiAPIKeyFile
	}
	if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
		m["geminiApiKey"] = providers.RedactedSecret
	}
	if cfg.GeminiBaseURL != "" {
		m["geminiBaseUrl"] = cfg.GeminiBaseURL
	}
	if cfg.ClaudeOAuthTokenFile != "" {
		m["claudeOAuthTokenFile"] = cfg.ClaudeOAuthTokenFile
	}
	if strings.TrimSpace(cfg.ClaudeOAuthToken) != "" {
		m["claudeOAuthToken"] = providers.RedactedSecret
	}
	if cfg.CloudflareCredsFile != "" {
		m["cloudflareCredsFile"] = cfg.CloudflareCredsFile
	}
	if strings.TrimSpace(cfg.CloudflareAPIToken) != "" {
		m["cloudflareApiToken"] = providers.RedactedSecret
	}
	if cfg.CloudflareAccountID != "" {
		m["cloudflareAccountId"] = cfg.CloudflareAccountID
	}
	if cfg.CloudflareDomain != "" {
		m["cloudflareDomain"] = cfg.CloudflareDomain
	}
	if cfg.CloudflareHostname != "" {
		m["cloudflareHostname"] = cfg.CloudflareHostname
	}
	if cfg.CloudflareTunnelName != "" {
		m["cloudflareTunnelName"] = cfg.CloudflareTunnelName
	}
	if strings.TrimSpace(cfg.CloudflareTunnelToken) != "" {
		m["cloudflareTunnelToken"] = providers.RedactedSecret
	}
	if cfg.CloudflareForceDNS {
		m["cloudflareForceDns"] = true
	}
	if cfg.CloudflareNoFallback {
		m["cloudflareNoFallback"] = true
	}
	if cfg.AgyAutoAllowReads {
		m["agyAutoAllowReads"] = true
	}
	if cfg.ClaudeAutoResume {
		m["claudeAutoResume"] = true
	}
	if cfg.ClaudeAutoApproveSafety {
		m["claudeAutoApproveSafety"] = true
	}
	if len(cfg.NotifyEvents) > 0 {
		m["notifyEvents"] = cfg.NotifyEvents
	}
	if len(cfg.Env) > 0 {
		red := make(map[string]string, len(cfg.Env))
		for k, v := range cfg.Env {
			if v != "" && providers.IsSecretEnvKey(k) {
				red[k] = providers.RedactedSecret
			} else {
				red[k] = v
			}
		}
		m["env"] = red
	}
	return m
}
