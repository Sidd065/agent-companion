package desktop

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

// ---- pieces ----

func TestX11_PixelsBecomeTheColoursTheTestScreenHas(t *testing.T) {
	colours := [][3]byte{FakeRed, FakeGreen, FakeBlue, FakeYellow, {255, 255, 255}, {0, 0, 0}, {10, 200, 130}}
	for _, bt601 := range []bool{false, true} {
		for _, size := range [][2]int{{6, 4}, {5, 3}} {
			w, h := size[0], size[1]
			for _, col := range colours {
				src := make([]byte, w*h*4)
				for i := 0; i < w*h; i++ {
					src[i*4], src[i*4+1], src[i*4+2] = col[2], col[1], col[0]
				}
				dst := make([]byte, FrameSize(w, h))
				bgrxToI420(dst, w, h, src, w*4, image.Point{}, image.Rect(0, 0, w, h), bt601)
				want := fromRGB(float64(col[0]), float64(col[1]), float64(col[2]), bt601)
				f := &Frame{W: w, H: h, Data: dst}
				ys, cbs, crs, l := f.Planes()
				off := func(a, b byte) bool { d := int(a) - int(b); return d > 1 || d < -1 }
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						if v := ys[y*l.YStride+x]; off(v, want.y) {
							t.Fatalf("%v at %dx%d (bt601 %v): brightness %d at %d,%d, not %d", col, w, h, bt601, v, x, y, want.y)
						}
					}
				}
				for y := 0; y < l.CH; y++ {
					for x := 0; x < l.CW; x++ {
						if v := cbs[y*l.CStride+x]; off(v, want.cb) {
							t.Fatalf("%v at %dx%d (bt601 %v): blue difference %d, not %d", col, w, h, bt601, v, want.cb)
						}
						if v := crs[y*l.CStride+x]; off(v, want.cr) {
							t.Fatalf("%v at %dx%d (bt601 %v): red difference %d, not %d", col, w, h, bt601, v, want.cr)
						}
					}
				}
			}
		}
	}
}

// A piece converted from a copy of its own (the pointer is drawn on such a copy) comes out as the same piece
// converted from the whole screen.
func TestX11_APieceOfThePictureComesOutTheSameFromACopy(t *testing.T) {
	w, h := 40, 30
	src := make([]byte, w*h*4)
	_, _ = rand.Read(src)
	whole := make([]byte, FrameSize(w, h))
	bgrxToI420(whole, w, h, src, w*4, image.Point{}, image.Rect(0, 0, w, h), false)
	r := evenRect(image.Rect(7, 5, 23, 18), w, h)
	if r != image.Rect(6, 4, 24, 18) {
		t.Fatalf("even edges: %v", r)
	}
	piece := make([]byte, r.Dx()*r.Dy()*4)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(piece[(y-r.Min.Y)*r.Dx()*4:], src[(y*w+r.Min.X)*4:(y*w+r.Max.X)*4])
	}
	part := make([]byte, FrameSize(w, h))
	copy(part, whole)
	bgrxToI420(part, w, h, piece, r.Dx()*4, r.Min, r, false)
	if !bytes.Equal(part, whole) {
		t.Fatal("the piece came out otherwise from the copy")
	}

	// The pointer: half see-through black over white is grey, a hole in it leaves the white.
	white := bytes.Repeat([]byte{255, 255, 255, 0}, 4)
	cursor := []uint32{0x80000000, 0} // premultiplied: black at half, and nothing
	blendCursor(white, 8, image.Rect(10, 10, 12, 12), cursor, 2, 1, 10, 10)
	if white[0] != 127 || white[4] != 255 || white[8] != 255 {
		t.Errorf("after drawing the pointer: %v", white)
	}
}

func TestX11_TheKeyToADisplayIsFound(t *testing.T) {
	host, _ := os.Hostname()
	entry := func(family uint16, addr, disp string, cookie []byte) []byte {
		b := binary.BigEndian.AppendUint16(nil, family)
		for _, f := range [][]byte{[]byte(addr), []byte(disp), []byte("MIT-MAGIC-COOKIE-1"), cookie} {
			b = binary.BigEndian.AppendUint16(b, uint16(len(f)))
			b = append(b, f...)
		}
		return b
	}
	key := func(n byte) []byte { return bytes.Repeat([]byte{n}, 16) }
	dir := t.TempDir()
	file := filepath.Join(dir, "Xauthority")
	var data []byte
	data = append(data, entry(256, "another-computer", "10", key(1))...)
	data = append(data, entry(256, host, "11", key(2))...)
	data = append(data, entry(256, host, "10", key(3))...)
	data = append(data, entry(0xffff, "", "", key(4))...)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cookieIn(file, host, "10"); !bytes.Equal(got, key(3)) {
		t.Errorf("display 10: %x", got)
	}
	if got := cookieIn(file, host, "11"); !bytes.Equal(got, key(2)) {
		t.Errorf("display 11: %x", got)
	}
	if got := cookieIn(file, host, "12"); !bytes.Equal(got, key(4)) {
		t.Errorf("display 12, for which only the key for any display fits: %x", got)
	}
	_ = os.WriteFile(file, data[:len(data)-len(entry(0xffff, "", "", key(4)))], 0o600)
	if got := cookieIn(file, host, "12"); got != nil {
		t.Errorf("display 12 without a key for any display: %x", got)
	}
	if got := cookieIn(filepath.Join(dir, "none"), host, "10"); got != nil {
		t.Errorf("from a file that is not there: %x", got)
	}
}

func TestX11_OnlyDisplaysOfThisComputerAreLooked_At(t *testing.T) {
	for in, want := range map[string]string{":0": ":0", ":10.0": ":10", "unix:3": ":3", "unix:3.1": ":3",
		"localhost:10.0": "", "otherhost:0": "", "/private/tmp/launch/:0": "", "": "", ":x": ""} {
		got, ok := localDisplay(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
}

// ---- an X display of the test's own ----

type x11Rig struct {
	root    string
	display string
	auth    string
	events  string
	xvfb    *os.Process
}

func (r *x11Rig) seen() []map[string]any { return seenIn(r.events) }

func (r *x11Rig) wait(t *testing.T, what string, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	return waitIn(t, r.events, what, pred)
}

// startX11 starts an Xvfb of the test's own, protected by a key of its own, with the test window (GTK 3) on
// it, and makes it what the daemon finds: no login manager, no GNOME, no Wayland, and $DISPLAY. The daemon's
// own $XAUTHORITY leads nowhere: the key is to be found the way it is in a real session, in the authority
// file the session's programs use.
func startX11(t *testing.T, w, h int) *x11Rig {
	t.Helper()
	if testing.Short() {
		t.Skip("starts an X server: not in a short run")
	}
	have(t, "Xvfb", "xauth", "python3")
	if exec.Command("python3", "-c", "import gi; gi.require_version('Gtk', '3.0'); from gi.repository import Gtk").Run() != nil {
		t.Skip("python3 with GTK 3 is not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	base := filepath.Join(home, ".cache", "agentc-gotest")
	_ = os.MkdirAll(base, 0o700)
	root, err := os.MkdirTemp(base, "x11-")
	if err != nil {
		t.Fatal(err)
	}
	num := -1
	for n := 70; n < 90; n++ {
		_, e1 := os.Stat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		_, e2 := os.Stat(fmt.Sprintf("/tmp/.X%d-lock", n))
		if os.IsNotExist(e1) && os.IsNotExist(e2) {
			num = n
			break
		}
	}
	if num < 0 {
		t.Fatal("no display number is free")
	}
	r := &x11Rig{root: root, display: fmt.Sprintf(":%d", num), auth: filepath.Join(root, "Xauthority"), events: filepath.Join(root, "events.jsonl")}
	for _, d := range []string{"home", "rt"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cookie := make([]byte, 16)
	_, _ = rand.Read(cookie)
	if out, err := exec.Command("xauth", "-f", r.auth, "add", r.display, ".", hex.EncodeToString(cookie)).CombinedOutput(); err != nil {
		t.Fatalf("xauth: %v %s", err, out)
	}
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 1, Max: 1})
	var started []*exec.Cmd
	run := func(logName string, env []string, name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Env = env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if f, err := os.Create(filepath.Join(root, logName)); err == nil {
			cmd.Stdout, cmd.Stderr = f, f
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		started = append(started, cmd)
	}
	t.Cleanup(func() {
		for i := len(started) - 1; i >= 0; i-- {
			if p := started[i].Process; p != nil {
				_ = syscall.Kill(-p.Pid, syscall.SIGTERM)
			}
		}
		time.Sleep(300 * time.Millisecond)
		for _, c := range started {
			if p := c.Process; p != nil {
				_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
				_, _ = p.Wait()
			}
		}
		if t.Failed() {
			for _, name := range []string{"xvfb.log", "screen.log"} {
				if b, err := os.ReadFile(filepath.Join(root, name)); err == nil && len(b) > 0 {
					lines := strings.Split(strings.TrimSpace(string(b)), "\n")
					t.Logf("%s (its end):\n%s", name, strings.Join(lines[max(0, len(lines)-15):], "\n"))
				}
			}
		}
		_ = os.RemoveAll(root)
	})
	base0 := []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(root, "home"), "LANG=C.UTF-8", "XDG_RUNTIME_DIR=" + filepath.Join(root, "rt")}
	run("xvfb.log", base0, "Xvfb", r.display, "-screen", "0", fmt.Sprintf("%dx%dx24", w, h), "-auth", r.auth, "-nolisten", "tcp", "-noreset")
	r.xvfb = started[0].Process
	for deadline := time.Now().Add(10 * time.Second); !x11SocketThere(r.display); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Xvfb did not start")
		}
	}
	screen, err := filepath.Abs("testdata/wl_screen.py")
	if err != nil {
		t.Fatal(err)
	}
	run("screen.log", append(base0, "DISPLAY="+r.display, "XAUTHORITY="+r.auth, "GDK_BACKEND=x11", fmt.Sprintf("SCREEN_SIZE=%dx%d", w, h),
		"NO_AT_BRIDGE=1", "GSETTINGS_BACKEND=memory", "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(root, "no-bus")),
		"python3", screen, r.events)
	r.wait(t, "the test's window", func(e map[string]any) bool { return e["ev"] == "ready" })

	t.Setenv("DISPLAY", r.display)
	t.Setenv("XAUTHORITY", filepath.Join(root, "no-such-file"))
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+filepath.Join(root, "no-system-bus"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(root, "no-bus"))
	t.Setenv("WAYLAND_DISPLAY", filepath.Join(root, "no-wayland"))
	resetX11Found()
	t.Cleanup(resetX11Found)
	return r
}

// focus gives the keyboard to the test window: there is no window manager to do it.
func (r *x11Rig) focus(t *testing.T) {
	t.Helper()
	c, err := dialX11(r.display)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	root := xproto.Setup(c).DefaultScreen(c).Root
	tree, err := xproto.QueryTree(c, root).Reply()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range tree.Children {
		a, err := xproto.GetWindowAttributes(c, w).Reply()
		if err != nil || a.MapState != xproto.MapStateViewable || a.Class != xproto.WindowClassInputOutput {
			continue
		}
		if g, err := xproto.GetGeometry(c, xproto.Drawable(w)).Reply(); err == nil && g.Width >= 100 {
			if err := xproto.SetInputFocusChecked(c, xproto.InputFocusPointerRoot, w, xproto.TimeCurrentTime).Check(); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("the test window is not on the screen")
}

// onKeys returns those of the characters that are on a key of the display's keyboard.
func (r *x11Rig) onKeys(t *testing.T, syms ...uint32) []uint32 {
	t.Helper()
	c, err := dialX11(r.display)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	setup := xproto.Setup(c)
	m, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(int(setup.MaxKeycode)-int(setup.MinKeycode)+1)).Reply()
	if err != nil {
		t.Fatal(err)
	}
	var out []uint32
	for _, s := range syms {
		for _, k := range m.Keysyms {
			if uint32(k) == s {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

func TestX11_TheDesktopIsShown_AndUsed(t *testing.T) {
	r := startX11(t, 1280, 720)
	m := NewManager(Config{Linger: 300 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)

	info := m.Info()
	if !info.Available || info.Kind != "x11" || info.Resizable || info.OwnScreen || info.Locked {
		t.Fatalf("what the daemon says about this desktop: %+v", info)
	}
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	c, done := look(t, m, Request{Width: 640, Height: 1200}, allEncodings...)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 1280 || h != 720 {
		t.Fatalf("the screen is %dx%d, the display's 1280x720", w, h)
	}
	waitFor(t, "the picture of the desktop", func() bool {
		return near(c.at(12, 12), FakeRed, 22) && near(c.at(1268, 12), FakeGreen, 22) && near(c.at(12, 700), FakeBlue, 22) && near(c.at(1268, 700), FakeYellow, 22)
	})
	waitFor(t, "word of what is shown", func() bool { return c.said("ready") != nil })
	if r := c.said("ready"); r["smoothScroll"] != false {
		t.Errorf("an X desktop scrolls by clicks of a wheel, and says so: %v", r)
	}

	// The pointer, where it is put; and drawn into the picture, which an X server leaves it out of.
	c.pointer(0, 280, 180)
	c.pointer(0, 300, 200)
	r.wait(t, "the pointer at 300,200", func(e map[string]any) bool { return e["ev"] == "motion" && e["x"] == 300.0 && e["y"] == 200.0 })
	waitFor(t, "the pointer in the picture", func() bool {
		for dy := 0; dy < 12; dy++ {
			for dx := 0; dx < 12; dx++ {
				if !near(c.at(300+dx, 200+dy), FakeRed, 40) {
					return true
				}
			}
		}
		return false
	})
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
	// Away from the pointer's old place, the picture is the screen again.
	waitFor(t, "the pointer gone from its old place", func() bool {
		for dy := 0; dy < 12; dy++ {
			for dx := 0; dx < 12; dx++ {
				if !near(c.at(300+dx, 200+dy), FakeRed, 22) {
					return false
				}
			}
		}
		return true
	})
	c.pointer(1<<4, 900, 500)
	c.pointer(0, 900, 500)
	r.wait(t, "a click of the wheel", func(e map[string]any) bool {
		dy, _ := e["dy"].(float64)
		return e["ev"] == "scroll" && dy > 0
	})

	// Typing: capitals and signs on the key with Shift, and the euro sign, which an American layout has no key for.
	r.focus(t)
	tap := func(keys ...uint32) {
		for _, k := range keys {
			c.key(k, true)
			c.key(k, false)
		}
	}
	tap('H', 'i', ',', ' ', 0x20ac, '5', '!')
	r.wait(t, "the typed text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "Hi, €5!" })
	c.key(0xffe3, true)
	tap('a')
	c.key(0xffe3, false)
	tap('x')
	r.wait(t, "the text after Ctrl+A and a letter", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "x" })
	// The rupee sign, a Cyrillic letter by its older name, an emoji, and a plain letter after them.
	tap(0x10020b9, 0x6d6, 0x101f600, 'b')
	r.wait(t, "the characters the layout lacks, in their order", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "x₹ж😀b" })
	tap(0xff0d)
	r.wait(t, "Return", func(e map[string]any) bool { return e["ev"] == "enter" && e["text"] == "x₹ж😀b" })

	// The clipboard, both ways: F9 makes the window say what it finds there, F8 makes it copy something.
	c.copyText("from the viewer — नमस्ते")
	time.Sleep(300 * time.Millisecond)
	tap(0xffc6)
	r.wait(t, "the viewer's text on the desktop's clipboard", func(e map[string]any) bool {
		return e["ev"] == "clipboard" && e["text"] == "from the viewer — नमस्ते"
	})
	tap(0xffc5)
	waitFor(t, "the desktop's text at the viewer", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.clips) > 0 && c.clips[len(c.clips)-1] == "copied in the test session — ñ ✓"
	})

	// The keys given to characters the layout lacks are given back when nobody looks any more.
	if on := r.onKeys(t, 0x20ac, 0x10020b9); len(on) == 0 {
		t.Error("the characters the layout lacks were typed without a key of their own")
	}
	_ = c.conn.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer's leaving was not noticed")
	}
	waitFor(t, "the keys to be given back", func() bool { return len(r.onKeys(t, 0x20ac, 0x10020b9, 0x6d6, 0x101f600)) == 0 })
}

// The session ends while it is shown (the X server goes away): the viewer is told, and the daemon does not hang on.
func TestX11_ASessionThatEnds_EndsWhatIsShownOfIt(t *testing.T) {
	r := startX11(t, 800, 600)
	m := NewManager(Config{Linger: 200 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	c, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(12, 12), FakeRed, 22) })
	_ = r.xvfb.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the viewer was kept after the X server had gone")
	}
	resetX11Found()
	waitFor(t, "the desktop to be said to be gone", func() bool {
		resetX11Found()
		i := m.Info()
		return !i.Available
	})
}

// A fault in the X11 code ends what is shown, not the daemon (the user's agents run in it).
func TestX11_AFaultEndsThePicture_NotTheDaemon(t *testing.T) {
	r := startX11(t, 640, 480)
	src, err := openX11(r.display, false, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(src.Close)
	w := src.Watch()
	defer w.Close()
	select {
	case <-w.Wake():
	case <-time.After(10 * time.Second):
		t.Fatal("no picture")
	}
	// Bookkeeping of the keys gone (as if the display had sent nonsense): typing a character the layout lacks
	// falls over when it writes down the key it gave it.
	src.kbMu.Lock()
	src.lookup = nil
	src.temp = nil
	src.kbMu.Unlock()
	src.Key(0x20ac, true)
	select {
	case <-src.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the fault did not end what is shown")
	}
	if err := src.Err(); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Errorf("the reason given: %v", err)
	}
}
