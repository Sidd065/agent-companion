package desktop

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// GNOME on Wayland.
//
// GNOME has no VNC server to pass through, and what it offers to the outside
// (RDP) is another protocol with a port of its own. But its compositor,
// Mutter, has an interface on the session bus that does everything a remote
// desktop needs: org.gnome.Mutter.RemoteDesktop for pointer, keys and the
// clipboard, org.gnome.Mutter.ScreenCast for the pictures. GNOME's own remote
// desktop is built on it. It asks nobody at the screen for permission (that
// is what the portals in front of it are for), so it works on a computer
// nobody sits at; and the daemon may use it because it runs as the user whose
// session it is.
//
// The pictures come through PipeWire. A gst-launch-1.0 process reads them
// (pipewiresrc) and writes them to its standard output as raw I420, one
// picture after the other.
//
// Two kinds of screen:
//
//   - a monitor that is there is shown as it is (RecordMonitor), asleep or not;
//   - where there is none to look at (a laptop with its lid closed and nothing
//     else attached, a computer without a monitor) Mutter is asked for a
//     monitor of its own (RecordVirtual), which has the size the viewer asks
//     for. On the laptop with its lid closed that monitor becomes the only
//     one: Mutter moves every window to it, and back when the viewer leaves.
//
// A locked screen cannot be shown: Mutter refuses the session ("Session
// creation inhibited"), and closes one that is open when the screen locks.

const (
	mutterRD = "org.gnome.Mutter.RemoteDesktop"
	mutterSC = "org.gnome.Mutter.ScreenCast"
	mutterDC = "org.gnome.Mutter.DisplayConfig"
)

func init() { finders = append(finders, findGnome) }

// sessionBusAddress is where the user's session bus is.
func sessionBusAddress() string {
	if a := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); a != "" {
		return a
	}
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		if _, err := os.Stat(rt + "/bus"); err == nil {
			return "unix:path=" + rt + "/bus"
		}
	}
	return ""
}

type gnomeBackend struct {
	m    *Manager
	addr string
}

// findGnome reports GNOME's interface when it is there.
func findGnome(m *Manager) backend {
	addr := sessionBusAddress()
	if addr == "" {
		return nil
	}
	conn, err := m.sessionBus(addr)
	if err != nil {
		return nil
	}
	for _, name := range []string{mutterRD, mutterSC} {
		var has bool
		if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&has); err != nil || !has {
			return nil
		}
	}
	return &gnomeBackend{m: m, addr: addr}
}

// sessionBus returns the Manager's connection to the session bus, for asking questions.
func (m *Manager) sessionBus(addr string) (*dbus.Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bus != nil && m.bus.Connected() && m.busAddr == addr {
		return m.bus, nil
	}
	if m.bus != nil {
		_ = m.bus.Close()
		m.bus = nil
	}
	conn, err := dbus.Connect(addr)
	if err != nil {
		return nil, err
	}
	m.bus, m.busAddr = conn, addr
	return conn, nil
}

// screenLocked asks GNOME Shell whether its lock screen is up.
func screenLocked(conn *dbus.Conn) bool {
	var active bool
	err := conn.Object("org.gnome.ScreenSaver", "/org/gnome/ScreenSaver").Call("org.gnome.ScreenSaver.GetActive", 0).Store(&active)
	return err == nil && active
}

// A monitor as Mutter describes it.
type gnomeMonitor struct {
	Connector string
	W, H      int
	BuiltIn   bool
}

type dcMonitor struct {
	Info  struct{ Connector, Vendor, Product, Serial string }
	Modes []struct {
		ID        string
		W, H      int32
		Refresh   float64
		PrefScale float64
		Scales    []float64
		Props     map[string]dbus.Variant
	}
	Props map[string]dbus.Variant
}

type dcLogical struct {
	X, Y      int32
	Scale     float64
	Transform uint32
	Primary   bool
	Monitors  []struct{ Connector, Vendor, Product, Serial string }
	Props     map[string]dbus.Variant
}

// monitors lists the monitors that are in use, the primary one first.
func monitors(conn *dbus.Conn) ([]gnomeMonitor, error) {
	var serial uint32
	var mons []dcMonitor
	var logical []dcLogical
	var props map[string]dbus.Variant
	err := conn.Object(mutterDC, "/org/gnome/Mutter/DisplayConfig").Call(mutterDC+".GetCurrentState", 0).Store(&serial, &mons, &logical, &props)
	if err != nil {
		return nil, err
	}
	byName := map[string]gnomeMonitor{}
	for _, m := range mons {
		g := gnomeMonitor{Connector: m.Info.Connector}
		if v, ok := m.Props["is-builtin"]; ok {
			g.BuiltIn, _ = v.Value().(bool)
		}
		for _, mode := range m.Modes {
			if v, ok := mode.Props["is-current"]; ok {
				if cur, _ := v.Value().(bool); cur {
					g.W, g.H = int(mode.W), int(mode.H)
				}
			}
		}
		byName[g.Connector] = g
	}
	var out []gnomeMonitor
	for _, l := range logical {
		for _, lm := range l.Monitors {
			g, ok := byName[lm.Connector]
			if !ok || g.W == 0 {
				continue
			}
			if l.Transform%2 == 1 { // turned on its side
				g.W, g.H = g.H, g.W
			}
			if l.Primary {
				out = append([]gnomeMonitor{g}, out...)
			} else {
				out = append(out, g)
			}
		}
	}
	return out, nil
}

// lidClosed asks UPower whether this is a laptop with its lid shut.
func lidClosed() bool {
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return false
	}
	defer sys.Close()
	v, err := sys.Object("org.freedesktop.UPower", "/org/freedesktop/UPower").GetProperty("org.freedesktop.UPower.LidIsClosed")
	if err != nil {
		return false
	}
	closed, _ := v.Value().(bool)
	return closed
}

// planMonitor, when set, is the monitor to show whatever state it is in. For trying things out (real_test.go).
var planMonitor string

// plan decides what is shown: a monitor that is on, by its connector, or ""
// for a screen of the viewer's own.
func (b *gnomeBackend) plan(conn *dbus.Conn) (connector string, w, h int) {
	mons, err := monitors(conn)
	if err != nil || len(mons) == 0 {
		return "", 0, 0
	}
	if planMonitor != "" {
		for _, m := range mons {
			if m.Connector == planMonitor {
				return m.Connector, m.W, m.H
			}
		}
	}
	// (A monitor that is asleep is shown as well as one that is on: Mutter goes on drawing for it. Tried on a
	// laptop whose panel was off.)
	lid := lidClosed()
	for _, m := range mons {
		if strings.HasPrefix(m.Connector, "Meta-") && len(mons) == 1 {
			// A session without any real monitor (headless): its one screen is what there is to show.
			return m.Connector, m.W, m.H
		}
		if m.BuiltIn && lid {
			continue
		}
		return m.Connector, m.W, m.H
	}
	return "", 0, 0
}

func (b *gnomeBackend) info() Info {
	i := Info{Kind: "gnome", Name: "GNOME desktop"}
	if !gstHas("pipewiresrc", "videoconvert", "videoscale", "fdsink") {
		i.Problem = "GNOME's screen can only be read with GStreamer's PipeWire plugin, which is not installed on this computer."
		i.Hint = "On Debian and Ubuntu: sudo apt install gstreamer1.0-pipewire gstreamer1.0-plugins-base gstreamer1.0-tools. On Fedora: sudo dnf install pipewire-gstreamer gstreamer1-plugins-base-tools."
		return i
	}
	conn, err := b.m.sessionBus(b.addr)
	if err != nil {
		i.Problem = "The session bus of this computer's desktop cannot be reached: " + err.Error()
		return i
	}
	if screenLocked(conn) {
		i.Locked, i.CanUnlock = true, true
		i.Problem = "The screen is locked."
		return i
	}
	connector, _, _ := b.plan(conn)
	i.Available = true
	i.Resizable = connector == ""
	i.OwnScreen = true
	return i
}

// logindSession finds the user's graphical session at the login manager.
func logindSession(sys *dbus.Conn) (dbus.ObjectPath, error) {
	var sessions []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if err := sys.Object("org.freedesktop.login1", "/org/freedesktop/login1").Call("org.freedesktop.login1.Manager.ListSessions", 0).Store(&sessions); err != nil {
		return "", err
	}
	uid := uint32(os.Getuid())
	for _, s := range sessions {
		if s.UID != uid {
			continue
		}
		o := sys.Object("org.freedesktop.login1", s.Path)
		typ, _ := o.GetProperty("org.freedesktop.login1.Session.Type")
		class, _ := o.GetProperty("org.freedesktop.login1.Session.Class")
		t, _ := typ.Value().(string)
		c, _ := class.Value().(string)
		if (t == "wayland" || t == "x11") && c == "user" {
			return s.Path, nil
		}
	}
	return "", errors.New("no graphical session of this user is known to the login manager")
}

// unlock takes the lock screen away. The login manager lets a session's own
// user do that, and GNOME Shell obeys it.
func (b *gnomeBackend) unlock() error {
	conn, err := b.m.sessionBus(b.addr)
	if err != nil {
		return err
	}
	if !screenLocked(conn) {
		return nil
	}
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return fmt.Errorf("the login manager cannot be reached: %w", err)
	}
	defer sys.Close()
	path, err := logindSession(sys)
	if err != nil {
		return err
	}
	if err := sys.Object("org.freedesktop.login1", path).Call("org.freedesktop.login1.Session.Unlock", 0).Err; err != nil {
		return fmt.Errorf("the login manager would not unlock the session: %w", err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for screenLocked(conn) {
		if time.Now().After(deadline) {
			return errors.New("the screen stayed locked")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// lock puts the lock screen up.
func (b *gnomeBackend) lock() error {
	conn, err := b.m.sessionBus(b.addr)
	if err != nil {
		return err
	}
	return conn.Object("org.gnome.ScreenSaver", "/org/gnome/ScreenSaver").Call("org.gnome.ScreenSaver.Lock", 0).Err
}

// The buttons of a pointer as Linux numbers them.
var evdevButton = map[int]int32{ButtonLeft: 0x110, ButtonRight: 0x111, ButtonMiddle: 0x112, ButtonBack: 0x113, ButtonForward: 0x114}

// The kinds of text a clipboard offers, the best first.
var textTypes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

type gnomeSource struct {
	b    *gnomeBackend
	conn *dbus.Conn // its own: when it closes, Mutter ends everything that was started through it
	hub  *hub
	clip clipFan

	rd        dbus.BusObject
	stream    dbus.ObjectPath
	node      uint32
	connector string // the monitor shown, "" for a screen of our own
	inhibit   uint32

	mu      sync.Mutex
	w, h    int
	bt601   bool
	capture *exec.Cmd
	gen     int
	failed  int
	ownClip string
	scroll  *time.Timer
	refused map[string]bool
	kb      keyOverlay // keys added for what the keyboard's layout lacks (gnome_keymap_linux.go)
	kbMu    sync.Mutex // guards kb: the input uses it, and whoever closes the session puts the keymap back

	in   chan func()
	sigs chan *dbus.Signal
	done chan struct{}
	once sync.Once
	err  error
}

func (s *gnomeSource) pointerInPicture() {}

func (s *gnomeSource) ownScreen() bool { return s.connector == "" }

func even(n, lo, hi int) int {
	if n < lo {
		n = lo
	}
	if n > hi {
		n = hi
	}
	return n &^ 1
}

func (b *gnomeBackend) open(req Request) (Source, error) {
	conn, err := dbus.Connect(b.addr)
	if err != nil {
		return nil, err
	}
	if screenLocked(conn) {
		_ = conn.Close()
		return nil, ErrLocked
	}
	s := &gnomeSource{b: b, conn: conn, hub: newHub(), bt601: !CanH264(), in: make(chan func(), 512), sigs: make(chan *dbus.Signal, 128), done: make(chan struct{})}
	fail := func(err error) (Source, error) {
		_ = conn.Close()
		return nil, err
	}
	if !req.Own {
		s.connector, s.w, s.h = b.plan(conn)
	}
	if s.connector == "" {
		s.w, s.h = even(req.Width, 640, 3840), even(req.Height, 480, 2160)
		if req.Width <= 0 || req.Height <= 0 {
			s.w, s.h = 1280, 800
		}
	}
	// Video halves the colour planes: an odd size is shown one pixel smaller.
	s.w, s.h = s.w&^1, s.h&^1

	var rdPath, scPath dbus.ObjectPath
	if err := conn.Object(mutterRD, "/org/gnome/Mutter/RemoteDesktop").Call(mutterRD+".CreateSession", 0).Store(&rdPath); err != nil {
		if strings.Contains(err.Error(), "inhibited") {
			return fail(ErrLocked)
		}
		return fail(fmt.Errorf("GNOME would not start a remote session: %w", err))
	}
	s.rd = conn.Object(mutterRD, rdPath)
	id, err := s.rd.GetProperty(mutterRD + ".Session.SessionId")
	if err != nil {
		return fail(err)
	}
	if err := conn.Object(mutterSC, "/org/gnome/Mutter/ScreenCast").Call(mutterSC+".CreateSession", 0,
		map[string]dbus.Variant{"remote-desktop-session-id": id}).Store(&scPath); err != nil {
		return fail(fmt.Errorf("GNOME would not share its screen: %w", err))
	}
	// cursor-mode 1: the pointer is part of the picture.
	props := map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(uint32(1))}
	sc := conn.Object(mutterSC, scPath)
	if s.connector == "" {
		err = sc.Call(mutterSC+".Session.RecordVirtual", 0, props).Store(&s.stream)
	} else {
		err = sc.Call(mutterSC+".Session.RecordMonitor", 0, s.connector, props).Store(&s.stream)
	}
	if err != nil {
		return fail(fmt.Errorf("GNOME would not share its screen: %w", err))
	}
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchObjectPath(s.stream), dbus.WithMatchInterface(mutterSC + ".Stream")},
		{dbus.WithMatchObjectPath(rdPath), dbus.WithMatchInterface(mutterRD + ".Session")},
		{dbus.WithMatchObjectPath(rdPath), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")},
		{dbus.WithMatchObjectPath("/org/gnome/Mutter/DisplayConfig"), dbus.WithMatchInterface(mutterDC), dbus.WithMatchMember("MonitorsChanged")},
	} {
		if err := conn.AddMatchSignal(match...); err != nil {
			return fail(err)
		}
	}
	conn.Signal(s.sigs)
	if err := s.rd.Call(mutterRD+".Session.Start", 0).Err; err != nil {
		return fail(fmt.Errorf("GNOME would not start the remote session: %w", err))
	}
	// The stream says under which number PipeWire has it.
	timeout := time.After(8 * time.Second)
	for s.node == 0 {
		select {
		case sig := <-s.sigs:
			if sig.Path == s.stream && sig.Name == mutterSC+".Stream.PipeWireStreamAdded" && len(sig.Body) == 1 {
				s.node, _ = sig.Body[0].(uint32)
			}
		case <-timeout:
			return fail(errors.New("GNOME did not hand over its screen"))
		}
	}
	if err := s.startCapture(); err != nil {
		return fail(err)
	}
	go s.signals()
	go s.input()
	// Mutter makes the session's keyboard and its pointer when the first key and the first movement arrive,
	// and a program hears of them a moment later. On a computer that has no keyboard or mouse of its own,
	// what was typed first was lost that way. So they are made now: a movement by nothing, and a key that no
	// keyboard has (VoidSymbol; Mutter notes in its log that it found no such key).
	s.tell("NotifyPointerMotionRelative", float64(0), float64(0))
	s.tell("NotifyKeyboardKeysym", uint32(0xffffff), true)
	s.tell("NotifyKeyboardKeysym", uint32(0xffffff), false)
	// The clipboard: we want to hear what is copied, and may offer text of our own.
	_ = s.rd.Call(mutterRD+".Session.EnableClipboard", 0, map[string]dbus.Variant{}).Err
	// Somebody is using the computer: it is not to blank its screen and lock under them.
	_ = conn.Object("org.gnome.SessionManager", "/org/gnome/SessionManager").Call("org.gnome.SessionManager.Inhibit", 0,
		"dev.agentc", uint32(0), "A paired device is using the desktop", uint32(8)).Store(&s.inhibit)
	what := "its own screen"
	if s.connector != "" {
		what = "monitor " + s.connector
	}
	b.m.logf("desktop: GNOME, %s, %dx%d (PipeWire node %d)", what, s.w, s.h, s.node)
	return s, nil
}

func (s *gnomeSource) Name() string {
	if s.connector == "" {
		return "GNOME desktop"
	}
	return "GNOME desktop (" + s.connector + ")"
}

func (s *gnomeSource) Watch() *Watcher { return s.hub.watch() }

func (s *gnomeSource) WatchClipboard() (<-chan string, func()) { return s.clip.watch() }

func (s *gnomeSource) Done() <-chan struct{} { return s.done }

func (s *gnomeSource) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *gnomeSource) fail(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
	s.Close()
}

func (s *gnomeSource) Close() {
	s.once.Do(func() {
		close(s.done)
		s.hub.close()
		s.mu.Lock()
		c := s.capture
		s.capture = nil
		s.gen++
		if s.scroll != nil {
			s.scroll.Stop()
		}
		s.mu.Unlock()
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
		if s.inhibit != 0 {
			_ = s.conn.Object("org.gnome.SessionManager", "/org/gnome/SessionManager").Call("org.gnome.SessionManager.Uninhibit", 0, s.inhibit).Err
		}
		// The session gets its own keymap back, if it was given ours.
		s.resetKeymap()
		_ = s.rd.Call(mutterRD+".Session.Stop", 0).Err
		_ = s.conn.Close()
	})
}

// captureArgs is the GStreamer pipeline that reads the screen.
func (s *gnomeSource) captureArgs(w, h int) []string {
	colours := "bt709"
	if s.bt601 {
		colours = "bt601"
	}
	a := []string{"-q", "pipewiresrc", fmt.Sprintf("path=%d", s.node), "do-timestamp=true", "!"}
	if s.connector == "" {
		// A screen of our own has the size that is asked for here.
		a = append(a, fmt.Sprintf("video/x-raw,width=%d,height=%d", w, h), "!")
	}
	// Whatever arrives leaves in the size and layout that the reader counts on: a monitor that changes its
	// resolution does not turn the pictures into noise before the capture is started again.
	return append(a, "videoconvert", "!", "videoscale", "!",
		fmt.Sprintf("video/x-raw,format=I420,width=%d,height=%d,colorimetry=%s", w, h, colours), "!", "fdsink", "fd=1", "sync=false")
}

func (s *gnomeSource) startCapture() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return errors.New("closed")
	default:
	}
	if old := s.capture; old != nil && old.Process != nil {
		_ = old.Process.Kill()
	}
	s.gen++
	gen, w, h := s.gen, s.w, s.h
	cmd := exec.Command(gstLaunch, s.captureArgs(w, h)...)
	var stderr tailBuffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("gst-launch-1.0 could not be started: %w", err)
	}
	s.capture = cmd
	go func() {
		size := LayoutOf(w, h).Size
		got := 0
		for {
			buf := make([]byte, size)
			if _, err := io.ReadFull(out, buf); err != nil {
				break
			}
			got++
			s.hub.publish(w, h, s.bt601, buf)
		}
		_ = cmd.Wait()
		s.mu.Lock()
		current := s.gen == gen
		if current {
			if got > 0 {
				s.failed = 0
			} else {
				s.failed++
			}
		}
		failed := s.failed
		s.mu.Unlock()
		select {
		case <-s.done:
			return
		default:
		}
		if !current {
			return // replaced by a newer one
		}
		// The reader ended by itself. Once more, unless it never works.
		if failed >= 3 {
			msg := "the screen could not be read"
			if e := stderr.String(); e != "" {
				msg += ": " + lastLine(e)
			}
			s.fail(errors.New(msg))
			return
		}
		time.Sleep(300 * time.Millisecond)
		if err := s.startCapture(); err != nil {
			s.fail(err)
		}
	}()
	return nil
}

func (s *gnomeSource) Resize(w, h int) error {
	if s.connector != "" {
		return ErrFixedSize
	}
	w, h = even(w, 640, 3840), even(h, 480, 2160)
	s.mu.Lock()
	same := w == s.w && h == s.h
	s.w, s.h = w, h
	s.mu.Unlock()
	if same {
		return nil
	}
	return s.startCapture()
}

// signals handles what Mutter tells the session.
func (s *gnomeSource) signals() {
	for {
		select {
		case <-s.done:
			return
		case sig, ok := <-s.sigs:
			if !ok {
				return
			}
			switch sig.Name {
			case mutterRD + ".Session.Closed":
				// Mutter ended it: the screen was locked, or the session is over.
				conn, err := s.b.m.sessionBus(s.b.addr)
				if err == nil && screenLocked(conn) {
					s.fail(ErrLocked)
				} else {
					s.fail(errors.New("GNOME ended the remote session"))
				}
				return
			case mutterDC + ".MonitorsChanged":
				s.monitorsChanged()
			case "org.freedesktop.DBus.Properties.PropertiesChanged":
				if len(sig.Body) >= 2 {
					if changed, ok := sig.Body[1].(map[string]dbus.Variant); ok {
						if cur, ok := changed["CurrentKeymap"].Value().(map[string]dbus.Variant); ok {
							s.keymapChanged(cur)
						}
					}
				}
			case mutterRD + ".Session.SelectionOwnerChanged":
				if len(sig.Body) == 1 {
					if opts, ok := sig.Body[0].(map[string]dbus.Variant); ok {
						go s.copied(opts)
					}
				}
			case mutterRD + ".Session.SelectionTransfer":
				if len(sig.Body) == 2 {
					mime, _ := sig.Body[0].(string)
					serial, _ := sig.Body[1].(uint32)
					go s.paste(mime, serial)
				}
			}
		}
	}
}

// monitorsChanged follows a monitor that has another resolution now.
func (s *gnomeSource) monitorsChanged() {
	if s.connector == "" {
		return
	}
	mons, err := monitors(s.conn)
	if err != nil {
		return
	}
	for _, m := range mons {
		if m.Connector != s.connector {
			continue
		}
		w, h := m.W&^1, m.H&^1
		s.mu.Lock()
		same := w == s.w && h == s.h
		s.w, s.h = w, h
		s.mu.Unlock()
		if !same {
			_ = s.startCapture()
		}
		return
	}
	s.fail(errors.New("the monitor that was shown is gone"))
}

// strings of a variant that holds a list of strings, plain or wrapped in a structure (Mutter does both).
func stringList(v dbus.Variant) []string {
	switch x := v.Value().(type) {
	case []string:
		return x
	case []interface{}:
		for _, e := range x {
			if l, ok := e.([]string); ok {
				return l
			}
		}
	}
	return nil
}

// copied is called when something was copied on the desktop.
func (s *gnomeSource) copied(opts map[string]dbus.Variant) {
	if v, ok := opts["session-is-owner"]; ok {
		if mine, _ := v.Value().(bool); mine {
			return
		}
	}
	have := map[string]bool{}
	for _, m := range stringList(opts["mime-types"]) {
		have[m] = true
	}
	for _, mime := range textTypes {
		if !have[mime] {
			continue
		}
		var fd dbus.UnixFD
		if err := s.rd.Call(mutterRD+".Session.SelectionRead", 0, mime).Store(&fd); err != nil {
			return
		}
		f := os.NewFile(uintptr(fd), "clipboard")
		_ = f.SetReadDeadline(time.Now().Add(5 * time.Second))
		b, _ := io.ReadAll(io.LimitReader(f, 4<<20))
		_ = f.Close()
		if text := string(b); text != "" {
			s.clip.publish(text)
		}
		return
	}
}

// paste is called when a program on the desktop wants what we offered.
func (s *gnomeSource) paste(mime string, serial uint32) {
	s.mu.Lock()
	text := s.ownClip
	s.mu.Unlock()
	var fd dbus.UnixFD
	if err := s.rd.Call(mutterRD+".Session.SelectionWrite", 0, serial).Store(&fd); err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), "clipboard")
	_ = f.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := f.Write([]byte(text))
	_ = f.Close()
	_ = s.rd.Call(mutterRD+".Session.SelectionWriteDone", 0, serial, err == nil).Err
}

func (s *gnomeSource) SetClipboard(text string) {
	s.mu.Lock()
	s.ownClip = text
	s.mu.Unlock()
	s.do(func() {
		_ = s.rd.Call(mutterRD+".Session.SetSelection", 0, map[string]dbus.Variant{"mime-types": dbus.MakeVariant(textTypes)}).Err
	})
}

// do queues something for the desktop. What a viewer does arrives in the order it was done.
func (s *gnomeSource) do(f func()) {
	select {
	case s.in <- f:
	case <-s.done:
	}
}

func (s *gnomeSource) input() {
	for {
		select {
		case <-s.done:
			return
		case f := <-s.in:
			f()
		}
	}
}

// tell passes something on to the session. What Mutter refuses is written to
// the log once per kind of thing: a refusal means that input does not arrive,
// which nobody would otherwise find out why.
func (s *gnomeSource) tell(method string, args ...interface{}) {
	if err := s.rd.Call(mutterRD+".Session."+method, 0, args...).Err; err != nil {
		s.mu.Lock()
		first := !s.refused[method]
		if s.refused == nil {
			s.refused = map[string]bool{}
		}
		s.refused[method] = true
		s.mu.Unlock()
		if first {
			s.b.m.logf("desktop: GNOME refused %s: %v", method, err)
		}
	}
}

func (s *gnomeSource) PointerMove(x, y float64) {
	s.do(func() { s.tell("NotifyPointerMotionAbsolute", string(s.stream), x, y) })
}

func (s *gnomeSource) PointerButton(button int, down bool) {
	code, ok := evdevButton[button]
	if !ok {
		return
	}
	s.do(func() { s.tell("NotifyPointerButton", code, down) })
}

func (s *gnomeSource) ScrollSteps(dx, dy int) {
	s.do(func() {
		if dy != 0 {
			s.tell("NotifyPointerAxisDiscrete", uint32(0), int32(dy))
		}
		if dx != 0 {
			s.tell("NotifyPointerAxisDiscrete", uint32(1), int32(dx))
		}
	})
}

// Flags of NotifyPointerAxis: the movement is over; it came from a finger.
const (
	axisFinish = 1 << 0
	axisFinger = 1 << 2
)

func (s *gnomeSource) Scroll(dx, dy float64) {
	s.do(func() { s.tell("NotifyPointerAxis", dx, dy, uint32(axisFinger)) })
	// When no more comes, the movement is over: programs let what was scrolled run out then.
	s.mu.Lock()
	if s.scroll != nil {
		s.scroll.Stop()
	}
	s.scroll = time.AfterFunc(120*time.Millisecond, func() {
		s.do(func() { s.tell("NotifyPointerAxis", float64(0), float64(0), uint32(axisFinish|axisFinger)) })
	})
	s.mu.Unlock()
}

// Key presses or releases the key that types keysym.
//
// Mutter looks for that key in the layout the desktop's keyboard has at the
// moment (first, second and third level, pressing Shift or AltGr as needed).
// A character that this layout has no key for is not typed that way: Mutter
// writes "No keycode found for keyval" to its log and that is all. Such
// characters get a key of their own (gnome_keymap_linux.go), which is pressed
// by its number.
func (s *gnomeSource) Key(keysym uint32, down bool) {
	s.do(func() {
		if code := s.keycodeFor(keysym, down); code != 0 {
			s.tell("NotifyKeyboardKeycode", uint32(code-8), down)
			return
		}
		s.tell("NotifyKeyboardKeysym", keysym, down)
	})
}
