package desktop

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// The GNOME desktop for real: a GNOME Shell of the test's own, without a
// monitor, with a window of the test's in it.
//
// It shares nothing with the session of whoever runs the test except the
// PipeWire daemon, through which Mutter hands out its pictures: its HOME and
// its settings are folders of its own, its message bus has no service
// folders, so nothing can be started through it, and where it looks for the
// system's bus it finds an empty one. (A GNOME Shell on an ordinary bus
// starts the user's indexer, keyring and mail services, against the user's
// real files. That is not something a test may do.)

type gnomeRig struct {
	root   string
	bus    string
	env    []string
	events string
}

func have(t *testing.T, programs ...string) {
	t.Helper()
	for _, p := range programs {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed", p)
		}
	}
}

func startGnome(t *testing.T) *gnomeRig {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a GNOME Shell: not in a short run")
	}
	if os.Getenv("AGENTC_NO_GNOME_TEST") != "" {
		t.Skip("AGENTC_NO_GNOME_TEST is set")
	}
	have(t, "gnome-shell", "dbus-daemon", "python3", "gst-launch-1.0", "gst-inspect-1.0")
	if !gstHas("pipewiresrc", "videoconvert", "videoscale", "fdsink") {
		t.Skip("GStreamer's PipeWire plugin is not installed")
	}
	if exec.Command("python3", "-c", "import gi; gi.require_version('Gtk', '4.0'); from gi.repository import Gtk").Run() != nil {
		t.Skip("python3 with GTK 4 is not installed")
	}
	pipewire := fmt.Sprintf("/run/user/%d/pipewire-0", os.Getuid())
	if _, err := os.Stat(pipewire); err != nil {
		t.Skip("no PipeWire daemon of this user is running")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	// A short path, for the sockets; and not the temporary folder, which may be small.
	base := filepath.Join(home, ".cache", "agentc-gotest")
	_ = os.MkdirAll(base, 0o700)
	root, err := os.MkdirTemp(base, "gn-")
	if err != nil {
		t.Fatal(err)
	}
	r := &gnomeRig{root: root, bus: "unix:path=" + filepath.Join(root, "rt", "bus"), events: filepath.Join(root, "events.jsonl")}
	for _, d := range []string{"rt", "home", "cfg", "data", "cache"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(pipewire, filepath.Join(root, "rt", "pipewire-0")); err != nil {
		t.Fatal(err)
	}
	// Two buses with nobody on them and no way of starting anybody: one for the session, and one in the place
	// of the system's, so that this shell has no business with the real login manager or the network either.
	systemBus := "unix:path=" + filepath.Join(root, "rt", "system-bus")
	for name, listen := range map[string]string{"bus.conf": r.bus, "system-bus.conf": systemBus} {
		conf := `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>` + listen + `</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`
		if err := os.WriteFile(filepath.Join(root, name), []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.env = []string{
		"HOME=" + filepath.Join(root, "home"), "PATH=/usr/bin:/bin", "USER=" + os.Getenv("USER"), "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "rt"), "XDG_CONFIG_HOME=" + filepath.Join(root, "cfg"),
		"XDG_DATA_HOME=" + filepath.Join(root, "data"), "XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
		"XDG_SESSION_TYPE=wayland", "XDG_CURRENT_DESKTOP=GNOME", "GSETTINGS_BACKEND=memory",
		"DBUS_SESSION_BUS_ADDRESS=" + r.bus, "DBUS_SYSTEM_BUS_ADDRESS=" + systemBus, "NO_AT_BRIDGE=1", "GTK_A11Y=none",
	}
	// Should the test's shell fall over, that is for this test to say, not for the computer's crash reporter
	// to write up and show to its user. (A core limit of exactly 1 is what tells the kernel not to call it.)
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 1, Max: 1})
	var started []*exec.Cmd
	run := func(logName string, extra []string, name string, args ...string) *exec.Cmd {
		cmd := exec.Command(name, args...)
		cmd.Env = append(append([]string{}, r.env...), extra...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if f, err := os.Create(filepath.Join(root, logName)); err == nil {
			cmd.Stdout, cmd.Stderr = f, f
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		started = append(started, cmd)
		return cmd
	}
	t.Cleanup(func() {
		// Everything that was started, and whatever those started, by their process groups.
		for i := len(started) - 1; i >= 0; i-- {
			if p := started[i].Process; p != nil {
				_ = syscall.Kill(-p.Pid, syscall.SIGTERM)
			}
		}
		time.Sleep(400 * time.Millisecond)
		for _, c := range started {
			if p := c.Process; p != nil {
				_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
				_, _ = p.Wait()
			}
		}
		if t.Failed() {
			for _, name := range []string{"shell.log", "screen.log"} {
				if b, err := os.ReadFile(filepath.Join(root, name)); err == nil && len(b) > 0 {
					lines := strings.Split(strings.TrimSpace(string(b)), "\n")
					t.Logf("%s (its end):\n%s", name, strings.Join(lines[max(0, len(lines)-15):], "\n"))
				}
			}
		}
		_ = os.RemoveAll(root)
	})
	waitPath := func(what, path string) {
		deadline := time.Now().Add(20 * time.Second)
		for {
			if _, err := os.Stat(path); err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not appear", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	run("dbus.log", nil, "dbus-daemon", "--config-file="+filepath.Join(root, "bus.conf"), "--nofork")
	run("system-dbus.log", nil, "dbus-daemon", "--config-file="+filepath.Join(root, "system-bus.conf"), "--nofork")
	waitPath("the test's message bus", filepath.Join(root, "rt", "bus"))
	waitPath("the test's stand-in for the system's bus", filepath.Join(root, "rt", "system-bus"))
	run("shell.log", nil, "gnome-shell", "--headless", "--no-x11", "--wayland-display=agc-wl", "--virtual-monitor", "1280x800")
	waitPath("the test's GNOME Shell", filepath.Join(root, "rt", "agc-wl"))
	run("screen.log", []string{"WAYLAND_DISPLAY=agc-wl", "GDK_BACKEND=wayland"}, "python3", "testdata/gnome_screen.py", r.events)
	r.wait(t, "the test's window", func(e map[string]any) bool { return e["ev"] == "ready" })
	// GNOME Shell starts in its overview, where windows are small pictures of themselves and the pointer is
	// the shell's. The test wants the window itself.
	if conn, err := dbus.Connect(r.bus); err == nil {
		shell := conn.Object("org.gnome.Shell", "/org/gnome/Shell")
		overview := func() (on, known bool) {
			v, err := shell.GetProperty("org.gnome.Shell.OverviewActive")
			if err != nil {
				return false, false
			}
			on, known = v.Value().(bool)
			return on, known
		}
		// It opens at the end of the shell's start, which may be after the window is there: wait for it to
		// have opened before closing it.
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if on, _ := overview(); on {
				break
			}
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			_ = shell.SetProperty("org.gnome.Shell.OverviewActive", dbus.MakeVariant(false))
			if on, known := overview(); known && !on {
				break
			}
		}
		_ = conn.Close()
		time.Sleep(700 * time.Millisecond) // the overview closes with a movement
	}

	// What the daemon would find in its own surroundings: this session's bus and compositor, and the user's PipeWire.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", r.bus)
	t.Setenv("WAYLAND_DISPLAY", filepath.Join(root, "rt", "agc-wl"))
	t.Setenv("XDG_RUNTIME_DIR", fmt.Sprintf("/run/user/%d", os.Getuid()))
	return r
}

// seen returns what the test's window wrote down so far.
func (r *gnomeRig) seen() []map[string]any { return seenIn(r.events) }

func (r *gnomeRig) wait(t *testing.T, what string, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	return waitIn(t, r.events, what, pred)
}

// seenIn reads the record a test window keeps (testdata/gnome_screen.py, testdata/wl_screen.py).
func seenIn(events string) []map[string]any {
	f, err := os.Open(events)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// waitIn waits for the test window to have written down something.
func waitIn(t *testing.T, events, what string, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		all := seenIn(events)
		for _, e := range all {
			if pred(e) {
				return e
			}
		}
		if time.Now().After(deadline) {
			tail := all
			if len(tail) > 12 {
				tail = tail[len(tail)-12:]
			}
			t.Fatalf("gave up waiting for %s; the window last saw %v", what, tail)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// look connects a viewer to the Manager's desktop.
func look(t *testing.T, m *Manager, req Request, encodings ...int32) (*testClient, chan error) {
	t.Helper()
	s, c := memPair()
	done := make(chan error, 1)
	go func() { done <- m.Serve(s, req) }()
	t.Cleanup(func() { _ = c.Close() })
	return connect(t, c, encodings...), done
}

func TestGnome_TheDesktopIsShown_AndUsed(t *testing.T) {
	r := startGnome(t)
	m := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m.Close)

	info := m.Info()
	if !info.Available || info.Kind != "gnome" || info.Locked || !info.OwnScreen || info.Resizable {
		t.Fatalf("what the daemon says about this desktop: %+v", info)
	}

	// Pictures as JPEG here: the test can read those. (Video is looked at below.)
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	c, _ := look(t, m, Request{}, allEncodings...)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 1280 || h != 800 {
		t.Fatalf("the screen is %dx%d, the monitor 1280x800", w, h)
	}
	// The window's four quarters, as they are on the screen: to its very corners.
	waitFor(t, "the picture of the desktop", func() bool {
		return near(c.at(12, 12), FakeRed, 22) && near(c.at(1268, 12), FakeGreen, 22) && near(c.at(12, 788), FakeBlue, 22) && near(c.at(1268, 788), FakeYellow, 22) &&
			near(c.at(600, 380), FakeRed, 22) && near(c.at(680, 420), FakeYellow, 22)
	})

	// The pointer, where it is put. (The picture has the pointer in it: the viewer draws none.)
	// (The first move brings the pointer into the window, which a window is told in another way.)
	c.pointer(0, 280, 180)
	c.pointer(0, 300, 200)
	r.wait(t, "the pointer at 300,200", func(e map[string]any) bool { return e["ev"] == "motion" && e["x"] == 300.0 && e["y"] == 200.0 })
	c.mu.Lock()
	cursors := c.cursors
	c.mu.Unlock()
	if cursors != 1 {
		t.Errorf("the viewer was told %d times to draw no pointer of its own", cursors)
	}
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
	// A click of the wheel, and a finger's scrolling.
	c.pointer(1<<4, 900, 500)
	c.pointer(0, 900, 500)
	r.wait(t, "a click of the wheel", func(e map[string]any) bool { return e["ev"] == "scroll" && e["dy"] == 1.0 })
	_ = c.conn.WriteText([]byte(`{"type":"scroll","dx":0,"dy":25}`))
	r.wait(t, "a finger's scrolling", func(e map[string]any) bool {
		dy, _ := e["dy"].(float64)
		return e["ev"] == "scroll" && dy > 1 && dy != 1.0
	})

	// Typing. The very first keys too: this session has no keyboard until the daemon gives it one.
	for _, k := range []uint32{'H', 'i', ',', ' ', 0x20ac, '5', '!'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "the typed text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "Hi, €5!" })
	// A combination: Ctrl+A, then a letter, replaces what was typed.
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

	// The clipboard. From the viewer to the desktop: F9 makes the window say what it finds there.
	c.copyText("from the viewer — नमस्ते")
	time.Sleep(300 * time.Millisecond)
	c.key(0xffc6, true)
	c.key(0xffc6, false)
	r.wait(t, "the viewer's text on the desktop's clipboard", func(e map[string]any) bool {
		return e["ev"] == "clipboard" && e["text"] == "from the viewer — नमस्ते"
	})
	// From the desktop to the viewer: F8 makes the window copy something.
	c.key(0xffc5, true)
	c.key(0xffc5, false)
	waitFor(t, "the desktop's text at the viewer", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.clips) > 0 && c.clips[len(c.clips)-1] == "copied in the GNOME session — ñ ✓"
	})

	if info := m.Info(); info.Viewers != 1 {
		t.Errorf("viewers: %d", info.Viewers)
	}
}

// A viewer's keyboard is not the desktop's: what it types that the desktop's
// layout has no key for is typed all the same, and the desktop's own keymap is
// back when the viewer has gone.
func TestGnome_CharactersTheKeyboardLayoutLacks_AreTypedAllTheSame(t *testing.T) {
	r := startGnome(t)
	m := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m.Close)
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	c, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture of the desktop", func() bool { return near(c.at(12, 12), FakeRed, 22) && near(c.at(1268, 788), FakeYellow, 22) })

	own, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatalf("the session's keymap: %v", err)
	}
	// (A compositor writes a character that has no name of its own as its number: the rupee sign is 0x10020b9.)
	rupee := func(keymap string) bool { return strings.Contains(strings.ToLower(keymap), "20b9") }
	if !strings.Contains(own, "xkb_symbols") || rupee(own) {
		t.Fatalf("the session's own keymap is not what was expected (%d bytes)", len(own))
	}

	// A letter every layout has; o with two dots; the rupee sign; a Cyrillic letter by its old number; a face; a letter.
	for _, k := range []uint32{'a', 0xf6, 0x010020b9, 0x6d6, 0x0101f600, 'b'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "the typed text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "aö₹ж😀b" })
	// The same characters again need no new keymap; and the keyboard's own keys are what they were.
	for _, k := range []uint32{0x010020b9, 'Z', '!'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "more text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "aö₹ж😀b₹Z!" })

	with, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !rupee(with) || !strings.Contains(strings.ToLower(with), "1f600") {
		t.Errorf("the keymap in use does not have the added keys")
	}
	// Every key the session's own keymap has is still there.
	if strings.Count(with, "\n") < strings.Count(own, "\n") {
		t.Errorf("the keymap in use is shorter than the session's own")
	}

	// The viewer leaves, the daemon lets go of the screen: the session's keymap is its own again. (Seen by
	// the next one to look, before it types anything.)
	_ = c.conn.Close()
	<-done
	m.Close()
	m2 := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m2.Close)
	c2, _ := look(t, m2, Request{}, allEncodings...)
	waitFor(t, "the picture again", func() bool { return near(c2.at(12, 12), FakeRed, 22) })
	after, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if rupee(after) {
		t.Errorf("the session still has the keymap with the added keys")
	}
}

func TestGnome_Video_AndAScreenOfTheViewersOwn(t *testing.T) {
	startGnome(t)
	if !CanH264() && !CanVP8() {
		t.Skip("GStreamer has neither x264enc nor vp8enc")
	}
	m := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m.Close)

	// A screen of the viewer's own, of the size it asks for.
	video := int32(encH264)
	if !CanH264() {
		video = encVP8
	}
	c, _ := look(t, m, Request{Own: true, Width: 1024, Height: 768}, append([]int32{video}, allEncodings...)...)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 1024 || h != 768 {
		t.Fatalf("the screen is %dx%d, asked for was 1024x768", w, h)
	}
	count := func() int {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.video)
	}
	waitFor(t, "video", func() bool { return count() >= 1 })
	c.mu.Lock()
	first := c.video[0]
	c.mu.Unlock()
	if first.enc != video || first.w != 1024 || first.h != 768 || first.flags != videoReset {
		t.Errorf("the first picture: encoding %d, %dx%d, flags %d", first.enc, first.w, first.h, first.flags)
	}
	if video == encH264 {
		if k := nals(first.data); len(k) < 3 || k[0][0]&0x1f != 7 {
			t.Errorf("the first picture does not start with its parameters")
		}
	}
	// The pointer moves on it: more pictures.
	n := count()
	for i := 0; i < 20; i++ {
		c.pointer(0, 100+i*20, 300)
		time.Sleep(30 * time.Millisecond)
	}
	waitFor(t, "pictures of the moving pointer", func() bool { return count() >= n+3 })

	// It takes another size when the viewer asks.
	b := []byte{251, 0}
	b = binary.BigEndian.AppendUint16(b, 800)
	b = binary.BigEndian.AppendUint16(b, 600)
	c.send(append(b, 0, 0))
	waitFor(t, "the screen at 800x600", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.fb.Bounds().Dx() == 800 && c.fb.Bounds().Dy() == 600 && len(c.video) > 0 && c.video[len(c.video)-1].w == 800
	})
}
