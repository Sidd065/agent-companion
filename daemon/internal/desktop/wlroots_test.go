package desktop

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A wlroots desktop for real: a labwc of the test's own, without a monitor,
// with a window of the test's in it, shown through the wayvnc the daemon
// starts. It runs where labwc and wayvnc are installed (a Raspberry Pi), and
// has nothing to do with the session of whoever runs it: its own folders, no
// message bus, none of the user's labwc configuration.

type wlRig struct {
	root   string
	events string
}

func (r *wlRig) seen() []map[string]any { return seenIn(r.events) }

func (r *wlRig) wait(t *testing.T, what string, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	return waitIn(t, r.events, what, pred)
}

func startWlroots(t *testing.T) *wlRig {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a compositor: not in a short run")
	}
	if os.Getenv("AGENTC_NO_WLROOTS_TEST") != "" {
		t.Skip("AGENTC_NO_WLROOTS_TEST is set")
	}
	have(t, "labwc", "wayvnc", "python3")
	if exec.Command("python3", "-c", "import gi; gi.require_version('Gtk', '3.0'); from gi.repository import Gtk").Run() != nil {
		t.Skip("python3 with GTK 3 is not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	// A short path, for the sockets (a socket's path may be 107 letters long, and wayvnc gets two).
	base := filepath.Join(home, ".cache", "agentc-gotest")
	_ = os.MkdirAll(base, 0o700)
	root, err := os.MkdirTemp(base, "wl-")
	if err != nil {
		t.Fatal(err)
	}
	r := &wlRig{root: root, events: filepath.Join(root, "events.jsonl")}
	for _, d := range []string{"rt", "home", "cfg/labwc", "daemon-rt"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A labwc that starts nothing but what it is told to, and looks like nothing in particular.
	for name, text := range map[string]string{"autostart": "", "environment": "", "rc.xml": "<?xml version=\"1.0\"?>\n<labwc_config></labwc_config>\n"} {
		if err := os.WriteFile(filepath.Join(root, "cfg", "labwc", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{
		"HOME=" + filepath.Join(root, "home"), "PATH=/usr/bin:/bin", "USER=" + os.Getenv("USER"), "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "rt"), "XDG_CONFIG_HOME=" + filepath.Join(root, "cfg"),
		// No monitor, no keyboard or mouse of the computer's, pictures made by the processor, and no X
		// server for programs of the older kind (labwc would start one at once).
		"WLR_BACKENDS=headless", "WLR_LIBINPUT_NO_DEVICES=1", "WLR_RENDERER=pixman", "WLR_XWAYLAND=" + filepath.Join(root, "no-x-server"),
		"GDK_BACKEND=wayland", "GSETTINGS_BACKEND=memory", "NO_AT_BRIDGE=1",
	}
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 1, Max: 1})
	screen, err := filepath.Abs("testdata/wl_screen.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("labwc", "-C", filepath.Join(root, "cfg", "labwc"), "-s", "python3 "+screen+" "+r.events)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if f, err := os.Create(filepath.Join(root, "labwc.log")); err == nil {
		cmd.Stdout, cmd.Stderr = f, f
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("labwc: %v", err)
	}
	t.Cleanup(func() {
		// labwc, and the window it started, by their process group.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		time.Sleep(300 * time.Millisecond)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
		if t.Failed() {
			if b, err := os.ReadFile(filepath.Join(root, "labwc.log")); err == nil && len(b) > 0 {
				lines := strings.Split(strings.TrimSpace(string(b)), "\n")
				t.Logf("labwc.log (its end):\n%s", strings.Join(lines[max(0, len(lines)-15):], "\n"))
			}
		}
		_ = os.RemoveAll(root)
	})
	r.wait(t, "the test's window", func(e map[string]any) bool { return e["ev"] == "ready" })

	// What the daemon would find in its own surroundings: this compositor, a runtime folder, and no GNOME.
	t.Setenv("WAYLAND_DISPLAY", filepath.Join(root, "rt", "wayland-0"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "daemon-rt"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(root, "no-bus"))
	return r
}

func TestWlroots_TheDesktopIsShownThroughWayvnc_AndUsed(t *testing.T) {
	r := startWlroots(t)
	m := NewManager(Config{Linger: 500 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)

	info := m.Info()
	if !info.Available || info.Kind != "wlroots" || info.Video != "vnc" || info.Locked || info.Resizable {
		t.Fatalf("what the daemon says about this desktop: %+v", info)
	}
	running := func() bool {
		return exec.Command("pgrep", "-f", filepath.Join(r.root, "daemon-rt", "agentc", "desktop-vnc.sock")).Run() == nil
	}
	if running() {
		t.Fatal("wayvnc runs before anybody looks")
	}

	// Raw pixels: what every VNC server sends, and this test's viewer reads.
	c, done := look(t, m, Request{}, 0, pseudoDesktopSize, pseudoCursor, pseudoExtClipboard)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 1280 || h != 720 {
		t.Fatalf("the screen is %dx%d, the compositor's 1280x720", w, h)
	}
	waitFor(t, "the picture of the desktop", func() bool {
		return near(c.at(12, 12), FakeRed, 4) && near(c.at(1268, 12), FakeGreen, 4) && near(c.at(12, 700), FakeBlue, 4) && near(c.at(1268, 700), FakeYellow, 4)
	})
	if ready := c.said("ready"); ready == nil || ready["passThrough"] != true {
		t.Errorf("the viewer was not told that it talks to the desktop's own VNC server: %v", ready)
	}

	// The pointer, where it is put, and its buttons.
	c.pointer(0, 280, 180)
	c.pointer(0, 300, 200)
	r.wait(t, "the pointer at 300,200", func(e map[string]any) bool { return e["ev"] == "motion" && e["x"] == 300.0 && e["y"] == 200.0 })
	c.pointer(1, 300, 200)
	c.pointer(0, 300, 200)
	c.pointer(4, 900, 500)
	c.pointer(0, 900, 500)
	r.wait(t, "the right button at 900,500", func(e map[string]any) bool {
		return e["ev"] == "button" && e["button"] == 3.0 && e["down"] == false && e["x"] == 900.0 && e["y"] == 500.0
	})
	var buttons []string
	for _, e := range r.seen() {
		if e["ev"] == "button" {
			buttons = append(buttons, fmt.Sprintf("%v %v", e["button"], e["down"]))
		}
	}
	if got := strings.Join(buttons, ", "); got != "1 true, 1 false, 3 true, 3 false" {
		t.Errorf("buttons: %s", got)
	}
	c.pointer(1<<4, 900, 500)
	c.pointer(0, 900, 500)
	r.wait(t, "a click of the wheel", func(e map[string]any) bool {
		dy, _ := e["dy"].(float64)
		return e["ev"] == "scroll" && dy > 0
	})

	// Typing, capitals and signs too (the viewer sends the letter, not the Shift that makes it).
	for _, k := range []uint32{'H', 'i', ',', ' ', '5', '!', '?'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "the typed text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "Hi, 5!?" })
	c.key(0xffe3, true)
	c.key('a', true)
	c.key('a', false)
	c.key(0xffe3, false)
	c.key('x', true)
	c.key('x', false)
	r.wait(t, "the text after Ctrl+A and a letter", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "x" })
	c.key(0xff0d, true)
	c.key(0xff0d, false)
	r.wait(t, "Return", func(e map[string]any) bool { return e["ev"] == "enter" && e["text"] == "x" })

	// The clipboard, both ways: F9 makes the window say what it finds there, F8 makes it copy something.
	c.mu.Lock()
	anyText := c.extClipOK
	c.mu.Unlock()
	t.Logf("the clipboard that carries any text: %v", anyText)
	if anyText {
		c.copyText("from the viewer — नमस्ते")
	} else {
		text := "from the viewer"
		c.send(append(binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0}, uint32(len(text))), text...))
	}
	time.Sleep(300 * time.Millisecond)
	c.key(0xffc6, true)
	c.key(0xffc6, false)
	// (Whole where the server knows the clipboard that carries any text, as wayvnc 0.10 does; an older one
	// carries what Latin-1 has letters for.)
	whole := func(got, want string) bool {
		if anyText {
			return got == want
		}
		return strings.HasPrefix(got, want[:strings.Index(want, " —")])
	}
	r.wait(t, "the viewer's text on the desktop's clipboard", func(e map[string]any) bool {
		text, _ := e["text"].(string)
		return e["ev"] == "clipboard" && whole(text, "from the viewer — नमस्ते")
	})
	c.key(0xffc5, true)
	c.key(0xffc5, false)
	waitFor(t, "the desktop's text at the viewer", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.clips) > 0 && whole(c.clips[len(c.clips)-1], "copied in the wlroots session — ñ ✓")
	})

	// wayvnc runs while somebody looks, and no longer.
	if !running() {
		t.Error("wayvnc is not running while somebody looks")
	}
	_ = c.conn.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer's leaving was not noticed")
	}
	waitFor(t, "wayvnc to be stopped", func() bool { return !running() })
}

// A viewer's keyboard is not the desktop's: what wayvnc's keyboard layout has
// no key for, the daemon types with a keyboard of its own in the session, and
// the letters of a word that needs both arrive in their order.
func TestWlroots_CharactersTheKeyboardLayoutLacks_AreTypedAllTheSame(t *testing.T) {
	r := startWlroots(t)
	m := NewManager(Config{Linger: 500 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)
	c, _ := look(t, m, Request{}, 0, pseudoDesktopSize, pseudoCursor)
	waitFor(t, "the picture of the desktop", func() bool { return near(c.at(12, 12), FakeRed, 4) })
	tap := func(keys ...uint32) {
		for _, k := range keys {
			c.key(k, true)
			c.key(k, false)
		}
	}
	// A plain letter, é (which a layout may or may not have), the rupee sign, a Cyrillic letter by its older
	// name, an emoji, and a plain letter again.
	tap('a', 0xe9, 0x10020b9, 0x6d6, 0x101f600, 'b')
	r.wait(t, "the characters, in their order", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "aé₹ж😀b" })
	// Return still belongs to the session's own keyboard, and so does a combination.
	tap(0xff0d)
	r.wait(t, "Return after them", func(e map[string]any) bool { return e["ev"] == "enter" && e["text"] == "aé₹ж😀b" })
	c.key(0xffe3, true)
	tap('a')
	c.key(0xffe3, false)
	// A word typed as fast as a paste, a letter of each kind in turn.
	tap('x', 0x10020b9, 'y', 0x10020b9, 'z', 0xe9, '1')
	r.wait(t, "a word of both kinds of letters, in its order", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "x₹y₹zé1" })
}
