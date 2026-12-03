package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// What the command line does before it restarts the daemon. The daemon here is
// a stand-in that answers on the local socket, and `systemctl` is a stand-in
// too: nothing in these tests can reach the real service.

type stubDaemon struct {
	root      string
	systemctl string // where the stand-in writes down how it was called
}

func (d stubDaemon) systemctlCalls(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(d.systemctl)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// startStubDaemon points the command line at a private home and a local socket
// served by atRisk: nil stands for a daemon too old to answer the question.
func startStubDaemon(t *testing.T, atRisk func() []atRiskThread) stubDaemon {
	t.Helper()
	// A short path: unix socket addresses have a length limit.
	root, err := os.MkdirTemp("", "agentc-cli")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	d := stubDaemon{root: root, systemctl: filepath.Join(root, "systemctl.log")}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(bin, "systemctl")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> '"+d.systemctl+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("USER", "nobody-in-particular")
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "rt"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "share"))
	t.Setenv("PATH", bin)
	if got, err := exec.LookPath("systemctl"); err != nil || got != fake {
		t.Fatalf("the real systemctl is within reach (%q, %v): not running this test", got, err)
	}

	sock := getPaths().localSock()
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /local/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.0.0-test", "host": "stub", "uptimeSec": 1, "publicUrl": "https://stub.example",
			"tunnel": map[string]any{"mode": "cloudflare-quick", "status": "connected"}, "deviceList": []any{map[string]any{"id": "d1", "name": "Phone"}}})
	})
	if atRisk != nil {
		mux.HandleFunc("GET /local/atrisk", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"threads": atRisk()})
		})
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return d
}

// captureStdout runs f and returns what it printed.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = old }()
	f()
	_ = w.Close()
	return <-done
}

var watchThread = atRiskThread{ID: "c1", Title: "Deploy watch", Agent: "claude",
	Tasks: []string{"errors in deploy.log"}, Schedules: []string{"*/10 * * * *: Check the deploy and report"}}
var busyThread = atRiskThread{ID: "c2", Title: "Refactor billing", Agent: "codex", Turn: true}

func TestThreadsAtRiskFromTheRunningDaemon(t *testing.T) {
	startStubDaemon(t, func() []atRiskThread { return []atRiskThread{watchThread, busyThread} })
	got, known := threadsAtRisk()
	if !known || len(got) != 2 || got[0].Title != "Deploy watch" || !got[1].Turn || got[0].Schedules[0] != watchThread.Schedules[0] {
		t.Fatalf("got %+v known=%v", got, known)
	}
}

func TestThreadsAtRiskIsUnknownForAnOlderDaemonOrNone(t *testing.T) {
	startStubDaemon(t, nil) // answers /local/status, has never heard of /local/atrisk
	if got, known := threadsAtRisk(); known || got != nil {
		t.Fatalf("an older daemon cannot say: got %+v known=%v", got, known)
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), "nothing-here"))
	if got, known := threadsAtRisk(); known || got != nil {
		t.Fatalf("no daemon: got %+v known=%v", got, known)
	}
}

func TestConfirmRestart(t *testing.T) {
	threads := []atRiskThread{watchThread, busyThread}
	notATerminal, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer notATerminal.Close()

	t.Run("nothing at work: no question", func(t *testing.T) {
		var out bytes.Buffer
		if !confirmRestart(nil, false, notATerminal, &out) || out.Len() != 0 {
			t.Fatalf("got %q", out.String())
		}
	})

	t.Run("nobody to ask: it says what would be lost and changes nothing", func(t *testing.T) {
		var out bytes.Buffer
		if confirmRestart(threads, false, notATerminal, &out) {
			t.Fatal("went ahead without being told to")
		}
		want := `Restarting agentc now would interrupt 2 threads:
    Deploy watch (claude)
      - background task: errors in deploy.log
      - scheduled prompt: */10 * * * *: Check the deploy and report
    Refactor billing (codex)
      - a turn is in progress
  None of this is started again after the restart. Each thread gets a note saying what it lost,
  and its agent is told with the next message you send it.
Nothing was changed. Run this again when they are done, or with --force to restart anyway.
`
		if out.String() != want {
			t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
		}
	})

	t.Run("--force goes ahead, and still says what is lost", func(t *testing.T) {
		var out bytes.Buffer
		if !confirmRestart(threads, true, notATerminal, &out) {
			t.Fatal("--force did not go ahead")
		}
		if !strings.Contains(out.String(), "would interrupt 2 threads") || !strings.HasSuffix(out.String(), "Restarting anyway (--force).\n") {
			t.Fatalf("got %q", out.String())
		}
	})

	answerAtTerminal := func(t *testing.T, answer string) (bool, string) {
		t.Helper()
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Skipf("no terminal to test with: %v", err)
		}
		defer ptmx.Close()
		defer tty.Close()
		go func() { _, _ = ptmx.Write([]byte(answer + "\n")) }()
		var out bytes.Buffer
		done := make(chan bool, 1)
		go func() { done <- confirmRestart(threads[:1], false, tty, &out) }()
		select {
		case ok := <-done:
			return ok, out.String()
		case <-time.After(5 * time.Second):
			t.Fatal("no answer was read from the terminal")
			return false, ""
		}
	}
	t.Run("at a terminal it asks, and yes goes ahead", func(t *testing.T) {
		ok, out := answerAtTerminal(t, "y")
		if !ok || !strings.Contains(out, "would interrupt 1 thread:") || !strings.HasSuffix(out, "Restart anyway? [y/N] ") {
			t.Fatalf("ok=%v out=%q", ok, out)
		}
	})
	t.Run("at a terminal anything else changes nothing", func(t *testing.T) {
		for _, a := range []string{"n", "", "maybe"} {
			ok, out := answerAtTerminal(t, a)
			if ok || !strings.HasSuffix(out, "Restart anyway? [y/N] Nothing was changed.\n") {
				t.Fatalf("answer %q: ok=%v out=%q", a, ok, out)
			}
		}
	})
}

func TestInstallDoesNotRestartThreadsAtWorkUnlessTold(t *testing.T) {
	risky := []atRiskThread{watchThread}
	d := startStubDaemon(t, func() []atRiskThread { return risky })
	installed := filepath.Join(d.root, ".local", "bin", "agentc")
	unit := filepath.Join(d.root, "cfg", "systemd", "user", "agentc.service")

	// Sent over ssh or run by a script: nobody to ask, so nothing happens.
	var code int
	out := captureStdout(t, func() { code = install(nil) })
	if code != 3 {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
	if !strings.Contains(out, "Restarting agentc now would interrupt 1 thread:") || !strings.Contains(out, "Deploy watch (claude)") ||
		!strings.Contains(out, "Nothing was changed.") {
		t.Fatalf("output:\n%s", out)
	}
	if calls := d.systemctlCalls(t); calls != nil {
		t.Fatalf("the service was touched: %q", calls)
	}
	for _, f := range []string{installed, unit} {
		if _, err := os.Stat(f); err == nil {
			t.Fatalf("%s was written although the install was refused", f)
		}
	}

	// Told to go ahead: it restarts, after saying what that interrupts.
	out = captureStdout(t, func() { code = install([]string{"--force"}) })
	if code != 0 {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
	if !strings.Contains(out, "Restarting anyway (--force).") {
		t.Fatalf("output:\n%s", out)
	}
	calls := d.systemctlCalls(t)
	if len(calls) != 3 || calls[2] != "--user restart agentc.service" {
		t.Fatalf("systemctl calls: %q", calls)
	}
	for _, f := range []string{installed, unit} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("%s is missing after the install: %v", f, err)
		}
	}

	// Nothing at work any more: no question, no --force needed.
	risky = nil
	_ = os.Remove(d.systemctl)
	out = captureStdout(t, func() { code = install(nil) })
	if code != 0 || strings.Contains(out, "would interrupt") {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
	if calls := d.systemctlCalls(t); len(calls) != 3 {
		t.Fatalf("systemctl calls: %q", calls)
	}
}

func TestInstallOverAnOlderDaemonGoesAhead(t *testing.T) {
	// A daemon from before this check cannot say what it holds. Installing over
	// it works as it always did (the version being installed is the first that can).
	d := startStubDaemon(t, nil)
	var code int
	out := captureStdout(t, func() { code = install(nil) })
	if code != 0 {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
	if calls := d.systemctlCalls(t); len(calls) != 3 || calls[2] != "--user restart agentc.service" {
		t.Fatalf("systemctl calls: %q", calls)
	}
}

func TestStatusShowsWhatARestartWouldInterrupt(t *testing.T) {
	risky := []atRiskThread{watchThread}
	startStubDaemon(t, func() []atRiskThread { return risky })
	var code int
	out := captureStdout(t, func() { code = status(true) })
	want := `  a restart now would interrupt 1 thread:
    Deploy watch (claude)
      - background task: errors in deploy.log
      - scheduled prompt: */10 * * * *: Check the deploy and report
`
	if code != 0 || !strings.HasSuffix(out, want) {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
	risky = nil
	out = captureStdout(t, func() { code = status(true) })
	if code != 0 || strings.Contains(out, "restart") {
		t.Fatalf("exit code %d, output:\n%s", code, out)
	}
}
