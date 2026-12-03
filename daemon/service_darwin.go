//go:build darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// The daemon as a launchd agent (see launchd.go).

// launchctl is found on the PATH, like systemctl on Linux, and not called by
// its full name: the tests of `agentc install` put a stand-in first on the
// PATH, and with the full name they would have reached the real launchd and
// replaced the service of whoever ran them.
func launchctl(args ...string) (string, error) {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("launchctl %s: %v %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

// launchdDomain is where the user's agents live: the desktop session when
// there is one. Without one (a Mac reached only over ssh, nobody logged in at
// its screen) there is the user's background session, which lasts until the
// Mac restarts.
func launchdDomain() (domain string, desktop bool) {
	gui := fmt.Sprintf("gui/%d", os.Getuid())
	if _, err := launchctl("print", gui); err == nil {
		return gui, true
	}
	return fmt.Sprintf("user/%d", os.Getuid()), false
}

func launchdLoaded(target string) bool {
	_, err := launchctl("print", target)
	return err == nil
}

// prepareInstall is what has to happen before anything is installed. Nothing,
// on macOS: there was never an "agyc" here to move over.
func prepareInstall(p paths) {}

// serviceSearchPath is the PATH the service will have.
func serviceSearchPath(home string) string {
	previous := ""
	if b, err := os.ReadFile(launchdPlistPath(home)); err == nil {
		previous = plistPath(string(b))
	}
	return launchdPath(home, previous, os.Getenv("PATH"), func(d string) bool {
		st, err := os.Stat(d)
		return err == nil && st.IsDir()
	})
}

// serviceStartHint says how to start the daemon, for the state the service is
// in: known to launchd but not answering, set up but taken out of launchd, or
// never set up.
func serviceStartHint() string {
	domain, _ := launchdDomain()
	home, _ := os.UserHomeDir()
	plist := launchdPlistPath(home)
	switch {
	case launchdLoaded(domain + "/" + launchdLabel):
		return fmt.Sprintf("start it with: launchctl kickstart -k %s/%s   (or: agentc install)", domain, launchdLabel)
	case fileExists(plist):
		return fmt.Sprintf("start it with: launchctl bootstrap %s %s   (or: agentc install)", domain, plist)
	default:
		return "set it up with: agentc install"
	}
}

// reloadScript takes the service out of launchd (waiting until it is really
// gone: putting it back too early fails) and puts it in again from its file.
// launchd has no single step for "start again with the new description", the
// way `systemctl restart` is one.
const reloadScript = `
target="$1"; domain="$2"; plist="$3"; other="$4"
for t in "$target" "$other"; do
  if launchctl print "$t" >/dev/null 2>&1; then
    launchctl bootout "$t" >/dev/null 2>&1
    i=0
    while launchctl print "$t" >/dev/null 2>&1 && [ "$i" -lt 350 ]; do /bin/sleep 0.2; i=$((i+1)); done
  fi
done
i=0
while :; do
  err="$(launchctl bootstrap "$domain" "$plist" 2>&1)" && break
  launchctl print "$target" >/dev/null 2>&1 && break
  i=$((i+1))
  if [ "$i" -ge 5 ]; then echo "$err" >&2; exit 1; fi
  /bin/sleep 0.5
done
launchctl enable "$target" >/dev/null 2>&1
launchctl print "$target" >/dev/null 2>&1 || { echo "launchd did not take the service" >&2; exit 1; }
`

// reloadLaunchdService runs reloadScript in a session of its own and waits for
// it. Between "taken out" and "put back" there is no daemon, and nothing in
// launchd that would start one. If this command were the one doing both and
// died in between, the daemon would stay down: and it does die there when it
// was started from inside the daemon it is restarting (an agent asked to
// upgrade agentc), because stopping the daemon ends its agents and what they
// run. The helper is outside that, and finishes either way.
func reloadLaunchdService(target, domain, plist, other string) error {
	cmd := exec.Command("/bin/sh", "-c", reloadScript, "agentc-reload", target, domain, plist, other)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		why := strings.TrimSpace(stderr.String())
		if why == "" {
			why = err.Error()
		}
		return errors.New("could not start the service: " + why + " (see: launchctl print " + target + ")")
	}
	return nil
}

// installService writes the agent's description and (re)starts it.
func installService(p paths, exe string) error {
	plist := launchdPlistPath(p.home)
	logFile := launchdLogFile(p.home)
	for _, dir := range []string{filepath.Dir(plist), filepath.Dir(logFile)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	spec := launchdSpec{
		Exe:     exe,
		Home:    p.home,
		Path:    serviceSearchPath(p.home),
		TmpDir:  userTempDir(),
		Lang:    os.Getenv("LANG"),
		LogFile: logFile,
	}
	if err := os.WriteFile(plist, []byte(launchdPlist(spec)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", plist, err)
	}
	fmt.Println("wrote", plist)

	domain, desktop := launchdDomain()
	target := domain + "/" + launchdLabel
	// The service loaded in the other session (installed over ssh, now from the desktop, or the reverse)
	// would be a second daemon on the same port: it is taken out as well.
	other := fmt.Sprintf("user/%d/%s", os.Getuid(), launchdLabel)
	if !desktop {
		other = fmt.Sprintf("gui/%d/%s", os.Getuid(), launchdLabel)
	}
	if err := reloadLaunchdService(target, domain, plist, other); err != nil {
		return err
	}
	fmt.Printf("service started (launchctl print %s; log: %s)\n", target, logFile)
	if desktop {
		fmt.Println("it starts by itself when you log in to this Mac")
	} else {
		fmt.Println("note: nobody is logged in at this Mac's screen, so the service runs until the Mac restarts.")
		fmt.Println("      Log in at its screen once and run `agentc install` again to have it start at every login.")
	}
	return nil
}
