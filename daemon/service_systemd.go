//go:build !darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The daemon as a systemd user service (the unit itself is unitTmpl in main.go).

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// prepareInstall is what has to happen before anything is installed.
func prepareInstall(p paths) { migrateFromAgyc(p) }

// migrateFromAgyc moves an older "agyc" install (Tailscale-era name) over.
func migrateFromAgyc(p paths) {
	unitDir := filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(p.home, ".config")), "systemd", "user")
	old := filepath.Join(unitDir, "agyc.service")
	if _, err := os.Stat(old); err == nil {
		_ = systemctl("disable", "--now", "agyc.service")
		_ = os.Remove(old)
		fmt.Println("removed the old agyc service")
	}
	if b := filepath.Join(p.home, ".local", "bin", "agyc"); fileExists(b) {
		_ = os.Remove(b)
	}
	oldCfg := filepath.Join(filepath.Dir(p.config), "agyc")
	for _, name := range []string{"firebase-service-account.json", "config.json"} {
		src, dst := filepath.Join(oldCfg, name), filepath.Join(p.config, name)
		if fileExists(src) && !fileExists(dst) {
			_ = os.MkdirAll(p.config, 0o700)
			if err := os.Rename(src, dst); err == nil {
				fmt.Println("moved", src, "->", dst)
			}
		}
	}
	oldState := filepath.Join(filepath.Dir(p.state), "agyc")
	if fileExists(filepath.Join(oldState, "sessions")) && !fileExists(filepath.Join(p.state, "sessions")) {
		_ = os.MkdirAll(p.state, 0o700)
		if err := os.Rename(filepath.Join(oldState, "sessions"), filepath.Join(p.state, "sessions")); err == nil {
			fmt.Println("moved session metadata to", p.state)
		}
	}
}

// serviceSearchPath is the PATH the service will have.
func serviceSearchPath(home string) string { return servicePath(home) }

func serviceStartHint() string {
	return "start it with: systemctl --user start agentc   (or: agentc install)"
}

// installService writes the unit and (re)starts the service.
func installService(p paths, exe string) error {
	unitDir := filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(p.home, ".config")), "systemd", "user")
	_ = os.MkdirAll(unitDir, 0o755)
	unit := filepath.Join(unitDir, "agentc.service")
	if err := os.WriteFile(unit, []byte(fmt.Sprintf(unitTmpl, exe)), 0o644); err != nil {
		return fmt.Errorf("write unit: %w", err)
	}
	fmt.Println("wrote", unit)
	for _, c := range [][]string{{"daemon-reload"}, {"enable", "agentc.service"}, {"restart", "agentc.service"}} {
		if err := systemctl(c...); err != nil {
			return err
		}
	}
	fmt.Println("service enabled and started (systemctl --user status agentc)")
	if out, err := exec.Command("loginctl", "show-user", os.Getenv("USER"), "-p", "Linger").Output(); err == nil && strings.TrimSpace(string(out)) == "Linger=no" {
		fmt.Println("tip: run `loginctl enable-linger` so agentc keeps running when you log out")
	}
	return nil
}
