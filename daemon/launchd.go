package main

import (
	"encoding/xml"
	"path/filepath"
	"regexp"
	"strings"
)

// On macOS the daemon runs as a launchd agent of the user, which is what a
// systemd user service is on Linux: started at login, started again when it
// dies. This file holds what can be worked out without launchd itself (and so
// can be tested on any system); service_darwin.go does the talking to it.

// launchdLabel names the agent. An install made by install-mac.sh before
// `agentc install` knew launchd used the same name, so an upgrade replaces it.
const launchdLabel = "dev.agentc.agentc"

type launchdSpec struct {
	Exe     string // the installed agentc
	Home    string
	Path    string // the PATH the daemon, and so its agents, run with
	TmpDir  string // the user's own temporary directory: the daemon's sockets are below it
	Lang    string
	LogFile string
}

func launchdPlistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist")
}

func launchdLogFile(home string) string {
	return filepath.Join(home, "Library", "Logs", "agentc", "agentc.log")
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// launchdPlist is the agent's description.
//
// AbandonProcessGroup is launchd's KillMode=process: stopping the daemon
// leaves the shared terminals (tmux) and the Cloudflare tunnel running, so the
// tunnel's address survives restarts and upgrades. ExitTimeOut gives the
// daemon the same minute systemd does to close its agents' sessions.
func launchdPlist(s launchdSpec) string {
	lang := s.Lang
	if lang == "" {
		lang = "en_US.UTF-8"
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchdLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlText(s.Exe) + `</string>
    <string>serve</string>
  </array>
  <key>WorkingDirectory</key>
  <string>` + xmlText(s.Home) + `</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>` + xmlText(s.Path) + `</string>
    <key>HOME</key>
    <string>` + xmlText(s.Home) + `</string>
`)
	if s.TmpDir != "" {
		b.WriteString(`    <key>TMPDIR</key>
    <string>` + xmlText(s.TmpDir) + `</string>
`)
	}
	b.WriteString(`    <key>LANG</key>
    <string>` + xmlText(lang) + `</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>3</integer>
  <key>AbandonProcessGroup</key>
  <true/>
  <key>ExitTimeOut</key>
  <integer>60</integer>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>StandardOutPath</key>
  <string>` + xmlText(s.LogFile) + `</string>
  <key>StandardErrorPath</key>
  <string>` + xmlText(s.LogFile) + `</string>
</dict>
</plist>
`)
	return b.String()
}

var plistPathRe = regexp.MustCompile(`(?s)<key>PATH</key>\s*<string>(.*?)</string>`)

// plistPath reads the PATH back out of an agent description this program (or
// install-mac.sh) wrote; "" when there is none.
func plistPath(plist string) string {
	m := plistPathRe.FindStringSubmatch(plist)
	if m == nil {
		return ""
	}
	// The five characters XML escapes; "&amp;" last, so that "&amp;lt;" stays "&lt;".
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#34;", `"`, "&apos;", "'", "&#39;", "'", "&amp;", "&").Replace(m[1])
}

// macSystemPath is where macOS and Homebrew (Apple silicon, then Intel) keep
// programs: the daemon needs tmux, git and cloudflared from there.
var macSystemPath = []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// launchdPath is the PATH the daemon gets, and with it every agent it starts.
// launchd gives its agents a bare one (/usr/bin:/bin:/usr/sbin:/sbin), without
// Homebrew or the places agents are installed to.
//
// ~/.local/bin comes first, as on Linux. Then what the service already had,
// then the PATH of the shell running the install, then the system's own. What
// the service already had is kept because an upgrade may be run from a much
// poorer shell than the first install was (over ssh, or by the laptop app): it
// must not lose the directory an agent lives in.
func launchdPath(home, previous, shell string, isDir func(string) bool) string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if seen[dir] || !isDir(dir) {
			return
		}
		seen[dir] = true
		out = append(out, dir)
	}
	local := filepath.Join(home, ".local", "bin")
	// Always there, also before it exists: `agentc install` creates it.
	seen[local] = true
	out = append(out, local)
	for _, d := range macSystemPath[:3] {
		add(d)
	}
	for _, list := range []string{previous, shell} {
		for _, d := range filepath.SplitList(list) {
			add(d)
		}
	}
	for _, d := range macSystemPath[3:] {
		add(d)
	}
	return strings.Join(out, string(filepath.ListSeparator))
}
