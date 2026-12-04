package desktop

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A desktop that is shown through a VNC server on the computer: the daemon
// signs in there and passes the protocol on. The VNC server here is one made
// for the test: it has a screen of one colour and keeps what it is sent.

type fakeVNC struct {
	t        *testing.T
	ln       net.Listener
	address  string
	password string // the server asks for one when this is not empty

	mu      sync.Mutex
	keys    []uint32
	clicks  [][3]int
	shared  []byte
	conns   []net.Conn
	refused int
}

func startFakeVNC(t *testing.T, password string) *fakeVNC {
	t.Helper()
	dir, err := os.MkdirTemp("", "agc-vnc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "vnc.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeVNC{t: t, ln: ln, address: "unix:" + path, password: password}
	t.Cleanup(f.stop)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeVNC) stop() {
	_ = f.ln.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.Close()
	}
}

// hangUp ends every connection, as a VNC server that is stopped does.
func (f *fakeVNC) hangUp() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.Close()
	}
}

func (f *fakeVNC) serve(c net.Conn) {
	defer c.Close()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c, b); err != nil {
			panic(err)
		}
		return b
	}
	defer func() { _ = recover() }()
	_, _ = c.Write([]byte("RFB 003.008\n"))
	read(12)
	if f.password == "" {
		_, _ = c.Write([]byte{1, 1})
		read(1)
		_, _ = c.Write([]byte{0, 0, 0, 0})
	} else {
		_, _ = c.Write([]byte{1, 2})
		read(1)
		challenge := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
		_, _ = c.Write(challenge)
		got := read(16)
		want, _ := vncResponse(f.password, challenge)
		if string(got) != string(want) {
			f.mu.Lock()
			f.refused++
			f.mu.Unlock()
			msg := "Authentication failed"
			b := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 1}, uint32(len(msg)))
			_, _ = c.Write(append(b, msg...))
			return
		}
		_, _ = c.Write([]byte{0, 0, 0, 0})
	}
	shared := read(1)
	f.mu.Lock()
	f.shared = append(f.shared, shared[0])
	f.mu.Unlock()
	const w, h = 64, 48
	init := binary.BigEndian.AppendUint16(nil, w)
	init = binary.BigEndian.AppendUint16(init, h)
	init = append(init, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0)
	name := "A VNC server's screen"
	init = binary.BigEndian.AppendUint32(init, uint32(len(name)))
	_, _ = c.Write(append(init, name...))
	for {
		switch read(1)[0] {
		case 0:
			read(19)
		case 2:
			b := read(3)
			read(4 * int(binary.BigEndian.Uint16(b[1:])))
		case 3:
			read(9)
			// The whole screen, raw: green.
			u := []byte{0, 0, 0, 1, 0, 0, 0, 0, 0, w, 0, h, 0, 0, 0, 0}
			px := make([]byte, w*h*4)
			for i := 0; i < w*h; i++ {
				px[i*4], px[i*4+1], px[i*4+2] = FakeGreen[2], FakeGreen[1], FakeGreen[0]
			}
			_, _ = c.Write(append(u, px...))
		case 4:
			b := read(7)
			if b[0] != 0 {
				f.mu.Lock()
				f.keys = append(f.keys, binary.BigEndian.Uint32(b[3:]))
				f.mu.Unlock()
			}
		case 5:
			b := read(5)
			if b[0] != 0 {
				f.mu.Lock()
				f.clicks = append(f.clicks, [3]int{int(b[0]), int(binary.BigEndian.Uint16(b[1:])), int(binary.BigEndian.Uint16(b[3:]))})
				f.mu.Unlock()
			}
		case 6:
			b := read(7)
			read(int(binary.BigEndian.Uint32(b[3:])))
		default:
			return
		}
	}
}

func TestVNC_APasswordIsAnsweredTheWayVNCDoesIt(t *testing.T) {
	// What OpenSSL makes of it (DES, the key being the password with the bits of every byte in reverse):
	//   printf '\x00..\x0f' | openssl enc -des-ecb -K cea6c64ea62e8c4c -nopad
	if k := hex.EncodeToString(vncKey("secret12")); k != "cea6c64ea62e8c4c" {
		t.Errorf("the key: %s", k)
	}
	got, err := vncResponse("secret12", []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	if err != nil || hex.EncodeToString(got) != "adcd997f8e16fee575e973f93c2b62b4" {
		t.Errorf("the answer: %x (%v)", got, err)
	}
	// Only the first eight characters count, and a short password is filled up with nothing.
	long, _ := vncResponse("secret12345", make([]byte, 16))
	same, _ := vncResponse("secret12", make([]byte, 16))
	if string(long) != string(same) {
		t.Error("a password longer than eight characters gives another answer")
	}
}

// texts returns the JSON messages the viewer got so far.
func (c *testClient) said(kind string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.texts {
		if m["type"] == kind {
			return m
		}
	}
	return nil
}

func TestVNC_ADesktopShownThroughTheComputersOwnVNCServer(t *testing.T) {
	srv := startFakeVNC(t, "")
	m := NewManager(Config{VNC: &VNCConfig{Address: srv.address, Name: "Screen sharing"}, Logf: t.Logf})
	t.Cleanup(m.Close)

	info := m.Info()
	if !info.Available || info.Kind != "vnc" || info.Name != "Screen sharing" || info.Resizable {
		t.Fatalf("what the daemon says about it: %+v", info)
	}
	// A viewer that asks for raw pixels, as any VNC client may.
	c, done := look(t, m, Request{}, 0, pseudoDesktopSize)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 64 || h != 48 {
		t.Fatalf("the screen is %dx%d", w, h)
	}
	waitFor(t, "the VNC server's picture", func() bool { return near(c.at(10, 10), FakeGreen, 2) && near(c.at(63, 47), FakeGreen, 2) })
	waitFor(t, "word of what is shown", func() bool { return c.said("ready") != nil && c.said("encoder") != nil })
	if r := c.said("ready"); r["name"] != "Screen sharing" || r["width"] != 64.0 || r["smoothScroll"] != false || r["passThrough"] != true {
		t.Errorf("ready: %v", r)
	}
	if e := c.said("encoder"); e["name"] != "vnc" {
		t.Errorf("encoder: %v", e)
	}
	// What the viewer does reaches the VNC server as it was done.
	c.key('x', true)
	c.key('x', false)
	c.pointer(1, 20, 30)
	c.pointer(0, 20, 30)
	waitFor(t, "the key and the click at the VNC server", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.keys) == 1 && srv.keys[0] == 'x' && len(srv.clicks) == 1 && srv.clicks[0] == [3]int{1, 20, 30}
	})
	if got := m.Info().Viewers; got != 1 {
		t.Errorf("viewers: %d", got)
	}
	// The VNC server goes away: the viewer is told, and the daemon's side ends.
	srv.hangUp()
	waitFor(t, "word that it ended", func() bool { return c.said("ended") != nil })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon did not let go")
	}
	if got := m.Info().Viewers; got != 0 {
		t.Errorf("viewers afterwards: %d", got)
	}
}

func TestVNC_TheDaemonSignsIn_AndSaysWhatIsWrongWhenItCannot(t *testing.T) {
	srv := startFakeVNC(t, "secret12")
	try := func(password string) (*memEnd, chan error) {
		m := NewManager(Config{VNC: &VNCConfig{Address: srv.address, Password: password}, Logf: t.Logf})
		t.Cleanup(m.Close)
		s, c := memPair()
		done := make(chan error, 1)
		go func() { done <- m.Serve(s, Request{}) }()
		t.Cleanup(func() { _ = c.Close() })
		return c, done
	}
	told := func(c *memEnd) string {
		for {
			bin, data, err := c.ReadMessage()
			if err != nil {
				return "(nothing: " + err.Error() + ")"
			}
			if !bin {
				return string(data)
			}
		}
	}
	// The right password: the viewer needs none of its own.
	m := NewManager(Config{VNC: &VNCConfig{Address: srv.address, Password: "secret12"}, Logf: t.Logf})
	t.Cleanup(m.Close)
	c, _ := look(t, m, Request{}, 0)
	waitFor(t, "the picture behind the password", func() bool { return near(c.at(5, 5), FakeGreen, 2) })

	// A wrong one, and none.
	wrong, done := try("not-it")
	if msg := told(wrong); !strings.Contains(msg, `"type":"error"`) || !strings.Contains(msg, "did not accept the password") || !strings.Contains(msg, "Authentication failed") {
		t.Errorf("with a wrong password the viewer was told: %s", msg)
	}
	<-done
	none, done := try("")
	if msg := told(none); !strings.Contains(msg, "desktopVnc.password") {
		t.Errorf("without a password the viewer was told: %s", msg)
	}
	<-done
	// The password never reaches a viewer.
	srv.mu.Lock()
	refused := srv.refused
	srv.mu.Unlock()
	if refused != 1 {
		t.Errorf("the server refused %d times", refused)
	}
}

func TestVNC_AServerThatIsNotThere_IsSaidToBeMissing(t *testing.T) {
	m := NewManager(Config{VNC: &VNCConfig{Address: "unix:/nonexistent/vnc.sock"}, Logf: t.Logf})
	t.Cleanup(m.Close)
	info := m.Info()
	if info.Available || info.Kind != "vnc" || !strings.Contains(info.Problem, "does not answer") || info.Hint == "" {
		t.Errorf("what the daemon says: %+v", info)
	}
	s, c := memPair()
	go func() { _ = m.Serve(s, Request{}) }()
	_, data, err := c.ReadMessage()
	if err != nil || !strings.Contains(string(data), "does not answer") {
		t.Errorf("the viewer was told: %s (%v)", data, err)
	}
}

// wayvnc for a wlroots desktop is the daemon's own: started for the first
// viewer, stopped after the last. (wayvnc here is a stand-in that listens
// where it is told and is a VNC server with a screen of one colour.)
func TestVNC_WayvncIsStartedForTheFirstViewer_AndStoppedAfterTheLast(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	dir, err := os.MkdirTemp("", "agc-wv-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// A Wayland socket that is there (nothing is asked of it), and wayvnc on the PATH.
	ln, err := net.Listen("unix", filepath.Join(dir, "wayland-9"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	started := filepath.Join(dir, "started")
	standIn := `#!/usr/bin/env python3
import os, socket, struct, sys, threading
open(os.environ["STAND_IN_LOG"], "a").write(" ".join(sys.argv[1:]) + "|" + os.environ.get("WAYLAND_DISPLAY", "") + "|" + os.environ.get("XKB_DEFAULT_LAYOUT", "") + "," + os.environ.get("XKB_DEFAULT_VARIANT", "-") + "," + os.environ.get("XKB_DEFAULT_MODEL", "") + "\n")
path = sys.argv[-1]
s = socket.socket(socket.AF_UNIX); s.bind(path); s.listen(4)
def serve(c):
    def read(n):
        b = b""
        while len(b) < n:
            d = c.recv(n - len(b))
            if not d: raise EOFError
            b += d
        return b
    try:
        c.sendall(b"RFB 003.008\n"); read(12); c.sendall(bytes([1, 1])); read(1); c.sendall(bytes(4)); read(1)
        name = b"WayVNC"
        c.sendall(struct.pack(">HH", 32, 24) + bytes([32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0]) + struct.pack(">I", len(name)) + name)
        while True:
            t = read(1)[0]
            if t == 0: read(19)
            elif t == 2: read(4 * struct.unpack(">H", read(3)[1:])[0])
            elif t == 3:
                read(9)
                c.sendall(bytes([0, 0, 0, 1, 0, 0, 0, 0, 0, 32, 0, 24, 0, 0, 0, 0]) + bytes([220, 60, 30, 0]) * (32 * 24))
            elif t == 4: read(7)
            elif t == 5: read(5)
            else: return
    except Exception:
        pass
while True:
    c, _ = s.accept()
    threading.Thread(target=serve, args=(c,), daemon=True).start()
`
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	if err := os.WriteFile(filepath.Join(bin, "wayvnc"), []byte(standIn), 0o755); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "rt")
	_ = os.MkdirAll(rt, 0o700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("STAND_IN_LOG", started)
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("WAYLAND_DISPLAY", filepath.Join(dir, "wayland-9"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "no-bus")) // no GNOME here
	// The computer's keyboard, as Debian writes it down; the daemon itself was told nothing about keyboards.
	t.Setenv("XKB_DEFAULT_LAYOUT", "")
	keyboard := filepath.Join(dir, "keyboard")
	if err := os.WriteFile(keyboard, []byte("# KEYBOARD CONFIGURATION FILE\n\nXKBMODEL=\"pc105\"\nXKBLAYOUT=\"gb\"\nXKBVARIANT=\"\"\nXKBOPTIONS=\"\"\n\nBACKSPACE=\"guess\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	was := systemKeyboard
	systemKeyboard = keyboard
	t.Cleanup(func() { systemKeyboard = was })

	m := NewManager(Config{Linger: 300 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)
	info := m.Info()
	if !info.Available || info.Kind != "wlroots" {
		t.Fatalf("what the daemon says about this session: %+v", info)
	}
	if _, err := os.Stat(started); err == nil {
		t.Fatal("wayvnc was started before anybody looked")
	}
	running := func() bool { return exec.Command("pgrep", "-f", filepath.Join(bin, "wayvnc")).Run() == nil }

	c, done := look(t, m, Request{}, 0)
	waitFor(t, "wayvnc's picture", func() bool { return near(c.at(5, 5), FakeBlue, 2) })
	// A second viewer is shown the same wayvnc.
	c2, done2 := look(t, m, Request{}, 0)
	waitFor(t, "the picture at the second viewer", func() bool { return near(c2.at(5, 5), FakeBlue, 2) })
	b, _ := os.ReadFile(started)
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); len(lines) != 1 {
		t.Errorf("wayvnc was started %d times", len(lines))
	} else {
		// On a socket in the user's own runtime folder, with a configuration of its own, for this session's
		// compositor, typing with the computer's keyboard layout.
		args := lines[0]
		for _, want := range []string{"--unix-socket", "--config " + filepath.Join(rt, "agentc", "wayvnc.config"), filepath.Join(rt, "agentc", "desktop-vnc.sock") + "|wayland-9|gb,-,pc105"} {
			if !strings.Contains(args, want) {
				t.Errorf("wayvnc was started with %q, which lacks %q", args, want)
			}
		}
	}
	if !running() {
		t.Fatal("wayvnc is not running while two look")
	}
	_ = c.conn.Close()
	<-done
	time.Sleep(600 * time.Millisecond)
	if !running() {
		t.Fatal("wayvnc was stopped while somebody still looks")
	}
	_ = c2.conn.Close()
	<-done2
	waitFor(t, "wayvnc to be stopped", func() bool { return !running() })

	// Whoever looks later gets a wayvnc again.
	c3, done3 := look(t, m, Request{}, 0)
	waitFor(t, "the picture at a later viewer", func() bool { return near(c3.at(5, 5), FakeBlue, 2) })
	// And when wayvnc ends by itself (its compositor went away, somebody ended it), the viewer is told, and
	// the next one is shown the desktop by another.
	if err := exec.Command("pkill", "-f", filepath.Join(bin, "wayvnc")).Run(); err != nil {
		t.Fatalf("the stand-in could not be ended: %v", err)
	}
	select {
	case <-done3:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer was kept after wayvnc had ended")
	}
	waitFor(t, "the viewer to be told that the desktop has ended", func() bool { return c3.said("ended") != nil })
	c4, done4 := look(t, m, Request{}, 0)
	waitFor(t, "the picture after wayvnc was started anew", func() bool { return near(c4.at(5, 5), FakeBlue, 2) })
	if b, _ := os.ReadFile(started); len(strings.Split(strings.TrimSpace(string(b)), "\n")) != 3 {
		t.Errorf("wayvnc was started %d times in all, not 3", len(strings.Split(strings.TrimSpace(string(b)), "\n")))
	}
	_ = c4.conn.Close()
	<-done4
}

// The stand-in that tests of the apps look at: the test screen, shown the way
// a computer's own VNC server is shown.
func TestVNC_TheTestScreenThroughTheStandInServer(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.jsonl")
	m := NewManager(Config{Fake: "320x240", FakeVNC: true, FakeLog: log, Linger: 200 * time.Millisecond, Logf: t.Logf})
	t.Cleanup(m.Close)
	if info := m.Info(); !info.Available || info.Kind != "vnc" || info.Video != "vnc" || info.Name != "Test screen" {
		t.Fatalf("what the daemon says about it: %+v", info)
	}
	// A viewer that reads JPEG tiles and asks the server for a middling picture, in the protocol's own way.
	c, done := look(t, m, Request{}, append(append([]int32{}, allEncodings...), pseudoJPEGQuality0+4)...)
	if w, h := c.fb.Bounds().Dx(), c.fb.Bounds().Dy(); w != 320 || h != 240 {
		t.Fatalf("the screen is %dx%d", w, h)
	}
	waitFor(t, "the picture of the test screen", func() bool {
		return near(c.at(40, 60), FakeRed, 22) && near(c.at(280, 60), FakeGreen, 22) && near(c.at(40, 200), FakeBlue, 22) && near(c.at(280, 200), FakeYellow, 22)
	})
	if ready := c.said("ready"); ready == nil || ready["passThrough"] != true || ready["name"] != "Test screen" {
		t.Errorf("what the viewer was told at the start: %v", ready)
	}
	c.pointer(1, 40, 30)
	c.pointer(0, 40, 30)
	c.key('a', true)
	c.key('a', false)
	wrote := func(pred func(FakeEvent) bool) bool {
		b, _ := os.ReadFile(log)
		for _, line := range strings.Split(string(b), "\n") {
			var e FakeEvent
			if json.Unmarshal([]byte(line), &e) == nil && pred(e) {
				return true
			}
		}
		return false
	}
	waitFor(t, "the click on the test screen", func() bool {
		return wrote(func(e FakeEvent) bool { return e.Kind == "button" && e.Down && e.X == 40 && e.Y == 30 })
	})
	waitFor(t, "the key", func() bool {
		return wrote(func(e FakeEvent) bool { return e.Kind == "key" && e.Keysym == 'a' && e.Down })
	})
	waitFor(t, "the picture quality that was asked for", func() bool {
		return wrote(func(e FakeEvent) bool { return e.Kind == "quality" && e.Level == 5 })
	})
	_ = c.conn.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer's leaving was not noticed")
	}
}

// typed keeps what a keyTyper was asked to type, and when: between which of the pieces that were passed on.
type typed struct {
	log    []string
	refuse bool
}

func (k *typed) wants(sym uint32) bool { return sym >= 0xa0 && sym < 0xff00 || sym >= 0x01000000 }
func (k *typed) typeKey(sym uint32, down bool) bool {
	if k.refuse {
		return false
	}
	k.log = append(k.log, fmt.Sprintf("key %x %v", sym, down))
	return true
}

// What a viewer sends is cut into the protocol's messages, so that the keys the
// VNC server cannot type are typed by the daemon, in their place among the rest.
func TestVNC_TheKeysTheServerCannotType_AreTakenOutOfWhatIsPassedOn_InTheirOrder(t *testing.T) {
	be := binary.BigEndian
	key := func(sym uint32, down bool) []byte {
		b := []byte{4, 0, 0, 0, 0, 0, 0, 0}
		if down {
			b[1] = 1
		}
		be.PutUint32(b[4:], sym)
		return b
	}
	cut := func(n int32, body []byte) []byte {
		return append(be.AppendUint32([]byte{6, 0, 0, 0}, uint32(n)), body...)
	}
	// One of every message the two apps send, with keys of both kinds among them.
	msgs := [][]byte{
		append([]byte{0, 0, 0, 0}, make([]byte, 16)...), // pixel format
		append([]byte{2, 0, 0, 3}, make([]byte, 12)...), // three encodings
		{3, 1, 0, 0, 0, 0, 5, 0, 2, 0xd0},               // update request
		key('a', true), key('a', false),                 // a key the server has
		key(0x10020b9, true), key(0x10020b9, false), // ₹: the daemon's to type
		{5, 1, 0, 10, 0, 20},                                               // pointer
		{5, 0x81, 0, 10, 0, 20, 2},                                         // pointer with a button beyond the seventh
		cut(5, []byte("hello")),                                            // clipboard, the plain kind
		cut(-6, []byte{0, 0, 0, 1, 9, 9}),                                  // clipboard, the kind that carries any text
		{248, 0, 0, 0, 0, 0, 0, 1, 2, 7, 7},                                // fence
		{150, 1, 0, 0, 0, 0, 5, 0, 2, 0xd0},                                // continuous updates
		append([]byte{251, 0, 5, 0, 2, 0xd0, 1, 0}, make([]byte, 16)...),   // desktop size, one screen
		{255, 0, 0, 1, 0, 0, 0, 0x61, 0, 0, 0, 0x1e},                       // QEMU key
		key(0xe9, true), key('b', true), key(0xe9, false), key('b', false), // é and b, overlapping
	}
	var all, want []byte
	for _, m := range msgs {
		all = append(all, m...)
		if m[0] == 4 && be.Uint32(m[4:]) >= 0xa0 {
			continue
		}
		want = append(want, m...)
	}
	for _, step := range []int{1, 3, 7, 64, len(all)} {
		k := &typed{}
		var got []byte
		s := clientStream{keys: k, forward: func(b []byte) error {
			got = append(got, b...)
			k.log = append(k.log, "passed on")
			return nil
		}}
		for i := 0; i < len(all); i += step {
			if err := s.feed(all[i:min(len(all), i+step)]); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("in pieces of %d: passed on\n%v\nnot\n%v", step, got, want)
		}
		var keys []string
		for _, l := range k.log {
			if l != "passed on" {
				keys = append(keys, l)
			}
		}
		if g := strings.Join(keys, ", "); g != "key 10020b9 true, key 10020b9 false, key e9 true, key e9 false" {
			t.Errorf("in pieces of %d: typed %s", step, g)
		}
		// In their order: what came before a key was passed on before the key was typed.
		if first := strings.Join(k.log, ", "); !strings.HasPrefix(first, "passed on") || strings.Contains(first, "key 10020b9 false, key e9 true") {
			t.Errorf("in pieces of %d: the order was %s", step, first)
		}
	}

	// A typer that cannot type after all: its keys go to the server as they came.
	k := &typed{refuse: true}
	var got []byte
	s := clientStream{keys: k, forward: func(b []byte) error { got = append(got, b...); return nil }}
	_ = s.feed(all)
	if !bytes.Equal(got, all) {
		t.Errorf("with a typer that refuses, not everything was passed on")
	}

	// Something this code does not know: from there on everything is passed on as it comes, keys too.
	k = &typed{}
	got = nil
	s = clientStream{keys: k, forward: func(b []byte) error { got = append(got, b...); return nil }}
	odd := append(append(append([]byte{}, key(0xe9, true)...), 99, 1, 2, 3), key(0x10020b9, true)...)
	_ = s.feed(odd)
	_ = s.feed(key(0xe9, false))
	if want := append(append([]byte{99, 1, 2, 3}, key(0x10020b9, true)...), key(0xe9, false)...); !bytes.Equal(got, want) || len(k.log) != 1 {
		t.Errorf("after a message nobody knows: passed on %v, typed %v", got, k.log)
	}
	// Where nobody types, everything is passed on.
	got = nil
	s = clientStream{forward: func(b []byte) error { got = append(got, b...); return nil }}
	_ = s.feed(all)
	if !bytes.Equal(got, all) {
		t.Errorf("without a typer, not everything was passed on")
	}

	// A viewer's offer to send keys by their place on the keyboard is taken out of its list, whoever types:
	// the VNC server then gets every key by its character.
	offer := []byte{2, 0, 0, 4}
	for _, e := range []int32{7, pseudoQEMUKeys, 0, pseudoCursor} {
		offer = be.AppendUint32(offer, uint32(e))
	}
	wantOffer := []byte{2, 0, 0, 3}
	for _, e := range []int32{7, 0, pseudoCursor} {
		wantOffer = be.AppendUint32(wantOffer, uint32(e))
	}
	for _, typer := range []keyTyper{nil, &typed{}} {
		got = nil
		s = clientStream{keys: typer, forward: func(b []byte) error { got = append(got, b...); return nil }}
		_ = s.feed(append([]byte{}, offer[:9]...))
		_ = s.feed(append(append([]byte{}, offer[9:]...), key('a', true)...))
		if want := append(append([]byte{}, wantOffer...), key('a', true)...); !bytes.Equal(got, want) {
			t.Errorf("the list of what the viewer can do was passed on as %v, not %v", got, want)
		}
	}
}
