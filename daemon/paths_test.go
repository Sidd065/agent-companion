package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// The daemon's socket is in the user's runtime directory. Over ssh on one of
// the computers this is used on, a command arrived without XDG_RUNTIME_DIR
// while systemctl still worked: `agentc status` said "not running" about a
// daemon that was running, and `agentc install` would have restarted it
// without seeing the threads at work.
func TestRuntimeBase(t *testing.T) {
	userDir := t.TempDir() // stands for /run/user/<uid>
	tmp := t.TempDir()
	missing := filepath.Join(tmp, "no-such-user-dir")

	if got := runtimeBase("/somewhere/named", userDir, tmp, 1000); got != "/somewhere/named" {
		t.Fatalf("with the variable set it is not second-guessed: got %s", got)
	}
	if got := runtimeBase("", userDir, tmp, 1000); got != userDir {
		t.Fatalf("without the variable, where systemd keeps it: got %s, want %s", got, userDir)
	}
	if got, want := runtimeBase("", missing, tmp, 1000), filepath.Join(tmp, "agentc-1000"); got != want {
		t.Fatalf("on a system without one: got %s, want %s", got, want)
	}
	// A file of that name, or a directory this user may not write to, is not it.
	file := filepath.Join(tmp, "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := runtimeBase("", file, tmp, 7), filepath.Join(tmp, "agentc-7"); got != want {
		t.Fatalf("a file is not a runtime directory: got %s, want %s", got, want)
	}
	if os.Getuid() != 0 { // root may write anywhere
		locked := filepath.Join(tmp, "locked")
		if err := os.Mkdir(locked, 0o500); err != nil {
			t.Fatal(err)
		}
		if got, want := runtimeBase("", locked, tmp, 7), filepath.Join(tmp, "agentc-7"); got != want {
			t.Fatalf("a directory that cannot be written to: got %s, want %s", got, want)
		}
	}
}

func TestGetPathsFindsTheServicesRuntimeDirectoryWithoutTheVariable(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	p := getPaths()
	want := filepath.Join(os.TempDir(), "agentc-"+strconv.Itoa(os.Getuid()), "agentc")
	if st, err := os.Stat(filepath.Join("/run/user", strconv.Itoa(os.Getuid()))); err == nil && st.IsDir() {
		want = filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "agentc")
	}
	if p.runtime != want {
		t.Fatalf("runtime directory %s, want %s", p.runtime, want)
	}
	t.Setenv("XDG_RUNTIME_DIR", "/named/by/the/session")
	if got := getPaths().runtime; got != "/named/by/the/session/agentc" {
		t.Fatalf("runtime directory %s", got)
	}
}
