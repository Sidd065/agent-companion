package term

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	captureLongURL = "https://example.com/releases/download/v9.9.9/agent-companion_9.9.9_amd64.deb?token=0123456789abcdef0123456789abcdef"
	captureTUIURL  = "https://example.org/a/very/long/address/that/the/program/wraps/by/itself/final-part"
)

// newCaptureTerm starts a 46-column terminal (a phone held upright) running script.
func newCaptureTerm(t *testing.T, script string) (*Manager, *Term) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" || strings.HasPrefix(home, "/tmp") {
		home = "/var/tmp"
	}
	base := filepath.Join(home, ".cache", "agentc-gotest")
	_ = os.MkdirAll(base, 0o700)
	dir, err := os.MkdirTemp(base, "term-cap-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	prog := filepath.Join(dir, "show.sh")
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tm := &Manager{Sock: filepath.Join(dir, "tmux.sock"), Conf: filepath.Join(dir, "tmux.conf")}
	ctx := context.Background()
	t.Cleanup(func() { _, _ = tm.tmux(ctx, "kill-server") })
	trm, err := tm.Create(ctx, CreateOpts{Kind: "cmd", Command: prog, Cwd: dir, Cols: 46, Rows: 20})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Wait until the program has drawn its last line.
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, _ := tm.Capture(ctx, trm.ID, 0)
		if strings.Contains(out, "READY") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("program never finished drawing; screen:\n%s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return tm, trm
}

// A program prints a long link and tmux wraps it; a second program wraps its
// own link and marks each row as a hyperlink behind a plain two-space indent,
// which is the shape Claude Code 2.1 produces at this width.
const captureScript = `#!/bin/sh
printf 'Sign in here:\n'
printf '%s\n' '` + captureLongURL + `'
printf '  \033]8;id=k1;` + captureTUIURL + `\033\\https://example.org/a/very/long/address/that\033]8;;\033\\\n'
printf '  \033]8;id=k1;` + captureTUIURL + `\033\\/the/program/wraps/by/itself/final-part\033]8;;\033\\\n'
printf 'READY\n'
sleep 60
`

func TestCaptureScreenPlainSplitsALongLinkAcrossRows(t *testing.T) {
	tm, trm := newCaptureTerm(t, captureScript)
	sc, err := tm.CaptureScreen(context.Background(), trm.ID, CaptureOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Width != 46 || sc.Height != 20 {
		t.Fatalf("size = %dx%d, want 46x20", sc.Width, sc.Height)
	}
	if sc.Alt || sc.Joined || sc.Escapes {
		t.Fatalf("unexpected flags: %+v", sc)
	}
	if strings.Contains(sc.Text, captureLongURL) {
		t.Fatalf("a plain capture is expected to break the link at the pane edge, got it whole:\n%s", sc.Text)
	}
	if !strings.Contains(sc.Text, captureLongURL[:46]+"\n"+captureLongURL[46:92]) {
		t.Fatalf("link not split at column 46 as expected:\n%s", sc.Text)
	}
	if strings.Contains(sc.Text, "\x1b") {
		t.Fatalf("plain capture must not contain escape sequences:\n%q", sc.Text)
	}
}

func TestCaptureScreenJoinedGivesBackTheWholeLink(t *testing.T) {
	tm, trm := newCaptureTerm(t, captureScript)
	sc, err := tm.CaptureScreen(context.Background(), trm.ID, CaptureOpts{Joined: true})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Joined {
		t.Fatal("Joined not reported")
	}
	if !strings.Contains(sc.Text, captureLongURL) {
		t.Fatalf("joined capture should contain the whole link on one line:\n%s", sc.Text)
	}
	// The second link was wrapped by the program, not by tmux: joining cannot help.
	if strings.Contains(sc.Text, captureTUIURL) {
		t.Fatalf("a link wrapped by the program itself was unexpectedly rejoined:\n%s", sc.Text)
	}
}

func TestCaptureScreenEscapesCarryTheHyperlinkTarget(t *testing.T) {
	tm, trm := newCaptureTerm(t, captureScript)
	sc, err := tm.CaptureScreen(context.Background(), trm.ID, CaptureOpts{Joined: true, Escapes: true})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Escapes {
		t.Fatal("Escapes not reported")
	}
	if n := strings.Count(sc.Text, "\x1b]8;"); n < 4 {
		t.Fatalf("want hyperlink open+close on both rows (4 sequences), got %d in:\n%q", n, sc.Text)
	}
	if n := strings.Count(sc.Text, captureTUIURL); n != 2 {
		t.Fatalf("the whole address should ride on each of the two rows, found %d times in:\n%q", n, sc.Text)
	}
}

func TestCaptureScreenReportsAlternateScreenAndClampsHistory(t *testing.T) {
	tm, trm := newCaptureTerm(t, "#!/bin/sh\nprintf '\\033[?1049h'\nprintf 'full screen program\\nREADY\\n'\nsleep 60\n")
	sc, err := tm.CaptureScreen(context.Background(), trm.ID, CaptureOpts{Lines: 9_000_000, Joined: true})
	if err != nil {
		t.Fatalf("an oversized history request must be clamped, not fail: %v", err)
	}
	if !sc.Alt {
		t.Fatalf("alternate screen not reported: %+v", sc)
	}
	if sc.History != 0 {
		t.Fatalf("a full-screen program has no history, got %d", sc.History)
	}
	if !strings.Contains(sc.Text, "full screen program") {
		t.Fatalf("screen text missing:\n%s", sc.Text)
	}
}

func TestCaptureRejectsBadID(t *testing.T) {
	tm := &Manager{Sock: "/nonexistent/sock", Conf: "/nonexistent/conf"}
	if _, err := tm.CaptureScreen(context.Background(), "x; rm -rf /", CaptureOpts{}); err == nil {
		t.Fatal("want an error for a bad id")
	}
}
