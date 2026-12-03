//go:build darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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
	// An agent loaded in the other session (installed over ssh, now from the desktop, or the reverse) would
	// be a second daemon on the same port.
	for _, d := range []string{fmt.Sprintf("gui/%d", os.Getuid()), fmt.Sprintf("user/%d", os.Getuid())} {
		if t := d + "/" + launchdLabel; launchdLoaded(t) {
			if _, err := launchctl("bootout", t); err != nil && launchdLoaded(t) {
				return err
			}
			// Taking it out returns before it is gone, and putting it back too early fails.
			for deadline := time.Now().Add(70 * time.Second); launchdLoaded(t); time.Sleep(200 * time.Millisecond) {
				if time.Now().After(deadline) {
					return fmt.Errorf("the running agentc did not stop (launchctl print %s)", t)
				}
			}
		}
	}
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if _, err = launchctl("bootstrap", domain, plist); err == nil || launchdLoaded(target) {
			err = nil
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	_, _ = launchctl("enable", target)
	if !launchdLoaded(target) {
		return errors.New("launchd did not take the service; see: launchctl print " + target)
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
