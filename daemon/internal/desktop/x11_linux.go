package desktop

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/damage"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"golang.org/x/sys/unix"
)

// X11 desktops.
//
// An X session of the user (Xfce, MATE, Cinnamon, KDE or i3 on X11, and the
// sessions xrdp keeps for a remote login) is shown by the daemon itself. It
// speaks the X protocol to the session's display as any program of the
// session does, with the same key (the session's X authority): the pictures
// through shared memory, only for what DAMAGE says has changed; the pointer
// and the keys through XTEST; the clipboard through selections, watched with
// XFIXES; and the pointer, which an X server keeps out of the pictures,
// drawn into them. Nothing has to be installed for it.
//
// Which display: the one the login manager names for the user's X session,
// else the daemon's own $DISPLAY. Only displays of this computer: one that
// ssh forwards is another computer's screen.

func init() {
	// The X library's own messages go nowhere: what goes wrong comes back as errors, and is said where it matters.
	xgb.Logger = log.New(io.Discard, "", 0)
}

// localDisplay turns ":10", ":10.0" or "unix:10" into ":10". Any other kind of
// display (on another computer) is not local.
func localDisplay(d string) (string, bool) {
	d = strings.TrimPrefix(d, "unix")
	if !strings.HasPrefix(d, ":") {
		return "", false
	}
	num := d[1:]
	if i := strings.IndexByte(num, '.'); i >= 0 {
		num = num[:i]
	}
	if n, err := strconv.Atoi(num); err != nil || n < 0 {
		return "", false
	}
	return ":" + num, true
}

func x11SocketPath(display string) string {
	return "/tmp/.X11-unix/X" + strings.TrimPrefix(display, ":")
}

func x11SocketThere(display string) bool {
	fi, err := os.Stat(x11SocketPath(display))
	return err == nil && fi.Mode()&os.ModeSocket != 0
}

// logindX11Display asks the login manager for the user's X sessions and
// returns the display of the best of them: one in front before one that is
// not, then the lowest number.
func logindX11Display() string {
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return ""
	}
	defer sys.Close()
	var sessions []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if err := sys.Object("org.freedesktop.login1", "/org/freedesktop/login1").Call("org.freedesktop.login1.Manager.ListSessions", 0).Store(&sessions); err != nil {
		return ""
	}
	type found struct {
		display string
		active  bool
		num     int
	}
	var all []found
	uid := uint32(os.Getuid())
	for _, s := range sessions {
		if s.UID != uid {
			continue
		}
		o := sys.Object("org.freedesktop.login1", s.Path)
		prop := func(name string) string {
			v, err := o.GetProperty("org.freedesktop.login1.Session." + name)
			if err != nil {
				return ""
			}
			str, _ := v.Value().(string)
			return str
		}
		if prop("Type") != "x11" || prop("Class") != "user" {
			continue
		}
		state := prop("State")
		if state != "active" && state != "online" {
			continue // (one that is closing)
		}
		d, ok := localDisplay(prop("Display"))
		if !ok || !x11SocketThere(d) {
			continue
		}
		n, _ := strconv.Atoi(d[1:])
		all = append(all, found{d, state == "active", n})
	}
	if len(all) == 0 {
		return ""
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].active != all[j].active {
			return all[i].active
		}
		return all[i].num < all[j].num
	})
	return all[0].display
}

// x11Found keeps what was found out a moment ago: the apps ask often.
var x11Found struct {
	mu      sync.Mutex
	at      time.Time
	display string
	// Whether the display let the daemon in, when that was last tried.
	triedAt  time.Time
	tried    string
	triedErr error
}

func resetX11Found() {
	x11Found.mu.Lock()
	x11Found.at, x11Found.triedAt = time.Time{}, time.Time{}
	x11Found.mu.Unlock()
}

// currentX11Display is the display of the user's X session, or "" when there is none.
func currentX11Display() string {
	x11Found.mu.Lock()
	defer x11Found.mu.Unlock()
	if !x11Found.at.IsZero() && time.Since(x11Found.at) < 3*time.Second {
		return x11Found.display
	}
	d := logindX11Display()
	if d == "" {
		if e, ok := localDisplay(os.Getenv("DISPLAY")); ok && x11SocketThere(e) {
			d = e
		}
	}
	x11Found.at, x11Found.display = time.Now(), d
	return d
}

// x11LetsIn says whether the display takes a connection of the daemon's (tried at most every ten seconds).
func x11LetsIn(display string) error {
	x11Found.mu.Lock()
	if x11Found.tried == display && !x11Found.triedAt.IsZero() && time.Since(x11Found.triedAt) < 10*time.Second {
		err := x11Found.triedErr
		x11Found.mu.Unlock()
		return err
	}
	x11Found.mu.Unlock()
	c, err := dialX11(display)
	if err == nil {
		c.Close()
	}
	x11Found.mu.Lock()
	x11Found.tried, x11Found.triedAt, x11Found.triedErr = display, time.Now(), err
	x11Found.mu.Unlock()
	return err
}

// ---- the key to a display ----

// cookieIn reads an X authority file and returns the MIT-MAGIC-COOKIE-1 for a
// display of this computer (host is its name), or nil.
func cookieIn(file, host, num string) []byte {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var any []byte
	for len(data) >= 2 {
		family := binary.BigEndian.Uint16(data)
		data = data[2:]
		field := func() ([]byte, bool) {
			if len(data) < 2 {
				return nil, false
			}
			n := int(binary.BigEndian.Uint16(data))
			if len(data) < 2+n {
				return nil, false
			}
			v := data[2 : 2+n]
			data = data[2+n:]
			return v, true
		}
		addr, ok1 := field()
		disp, ok2 := field()
		name, ok3 := field()
		cookie, ok4 := field()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			break
		}
		if string(name) != "MIT-MAGIC-COOKIE-1" || len(cookie) != 16 {
			continue
		}
		// (FamilyLocal names the computer; FamilyWild stands for any.)
		if !(family == 0xffff || family == 256 && (string(addr) == host || string(addr) == "localhost")) {
			continue
		}
		switch string(disp) {
		case num:
			return cookie
		case "":
			if any == nil {
				any = cookie
			}
		}
	}
	return any
}

// sessionXauthority returns the authority files that programs of the user on that display were told to use.
func sessionXauthority(display string) []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	seen := map[string]bool{}
	var out []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		var disp, xa string
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte("DISPLAY=")); ok {
				disp = string(v)
			} else if v, ok := bytes.CutPrefix(kv, []byte("XAUTHORITY=")); ok {
				xa = string(v)
			}
		}
		if xa == "" || seen[xa] {
			continue
		}
		if d, ok := localDisplay(disp); ok && d == display {
			seen[xa] = true
			out = append(out, xa)
			if len(out) >= 4 {
				break
			}
		}
	}
	return out
}

// x11Cookie finds the key to a display: in the authority file the session's
// programs were told about, the daemon's own, the user's, or the one GDM keeps.
func x11Cookie(display string) ([]byte, error) {
	num := strings.TrimPrefix(display, ":")
	host, _ := os.Hostname()
	files := sessionXauthority(display)
	if f := os.Getenv("XAUTHORITY"); f != "" {
		files = append(files, f)
	}
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, ".Xauthority"))
	}
	files = append(files, filepath.Join(runtimeDir(), "gdm", "Xauthority"))
	seen := map[string]bool{}
	var looked []string
	for _, f := range files {
		if seen[f] {
			continue
		}
		seen[f] = true
		looked = append(looked, f)
		if c := cookieIn(f, host, num); c != nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("no key for display %s in %s", display, strings.Join(looked, ", "))
}

// dialX11 connects to a display of this computer with the session's key.
func dialX11(display string) (*xgb.Conn, error) {
	cookie, err := x11Cookie(display)
	if err != nil {
		return nil, err
	}
	path := x11SocketPath(display)
	nc, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		// (Linux X servers listen on an abstract socket of the same name too.)
		var err2 error
		if nc, err2 = net.DialTimeout("unix", "@"+path, 3*time.Second); err2 != nil {
			return nil, err
		}
	}
	_ = nc.SetDeadline(time.Now().Add(5 * time.Second))
	c, err := xgb.NewConnNetWithCookieHex(nc, hex.EncodeToString(cookie))
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	return c, nil
}

// ---- the backend ----

type x11Backend struct {
	m       *Manager
	display string
}

func findX11(m *Manager) backend {
	d := currentX11Display()
	if d == "" {
		return nil
	}
	return &x11Backend{m: m, display: d}
}

func (b *x11Backend) info() Info {
	i := Info{Kind: "x11", Name: "Desktop"}
	if err := x11LetsIn(b.display); err != nil {
		i.Problem = "This computer's X desktop (display " + b.display + ") does not let agentc in: " + err.Error()
		i.Hint = "agentc connects to the display as the session's own programs do, with the key in the user's X authority file (~/.Xauthority, or the one $XAUTHORITY names)."
		return i
	}
	i.Available = true
	return i
}

func (b *x11Backend) open(Request) (Source, error) {
	// (VP8 and pictures are taken as BT.601, H.264 as BT.709: see Frame.)
	return openX11(b.display, !CanH264(), b.m.cfg.Logf)
}

// ---- the source ----

// x11MaxFPS is how many pictures a second are taken at most.
const x11MaxFPS = 30

// x11ScrollStep is how many pixels of a finger's scrolling make one click of
// the wheel: X knows nothing finer.
const x11ScrollStep = 40.0

// x11MaxTempKeys is how many characters the layout lacks are given a key of
// their own at a time.
const x11MaxTempKeys = 32

type keyAt struct {
	code    byte
	shifted bool // in the column of the key with Shift
}

type x11Atoms struct {
	clipboard, utf8, targets, text, incr, prop xproto.Atom
}

type x11Source struct {
	display string
	c       *xgb.Conn
	root    xproto.Window
	bt601   bool
	logf    func(string, ...any)

	hub  *hub
	clip clipFan

	done     chan struct{}
	once     sync.Once
	errMu    sync.Mutex
	err      error
	captured sync.WaitGroup
	kick     chan struct{}

	// The size of the screen, as the display last said it (the capture goroutine follows).
	sizeMu sync.Mutex
	w, h   int

	// Only the capture goroutine: the screen as last seen (BGRx), the last picture handed out (I420).
	screen []byte
	sw, sh int
	frame  []byte
	full   bool
	shmOK  bool
	seg    shm.Seg
	shmMem []byte
	segSet bool

	haveDamage bool
	dmg        damage.Damage
	parts      xfixes.Region

	// The pointer: its shape (premultiplied ARGB), and where it was drawn in the last picture.
	curMu      sync.Mutex
	haveFixes  bool
	cur        []uint32
	curW, curH int
	hotX, hotY int
	curNew     bool
	px, py     int
	drawn      image.Rectangle

	// Keys.
	kbMu    sync.Mutex
	per     int
	lookup  map[uint32]keyAt
	free    []byte          // keycodes nothing is on
	temp    map[uint32]byte // characters the layout lacks, and the key each was given
	tempUse []uint32        // those characters, the one used longest ago first
	pressed map[uint32]byte // keys held, by what they are, and the keycode pressed for them
	shiftKC byte
	shifts  int // Shift keys held by viewers

	scrollMu sync.Mutex
	sx, sy   float64

	// The clipboard.
	win     xproto.Window
	atoms   x11Atoms
	maxClip int
	clipMu  sync.Mutex
	mine    string
	owner   bool
}

func openX11(display string, bt601 bool, logf func(string, ...any)) (*x11Source, error) {
	c, err := dialX11(display)
	if err != nil {
		return nil, fmt.Errorf("the X display %s does not let agentc in: %w", display, err)
	}
	s := &x11Source{display: display, c: c, bt601: bt601, logf: logf, hub: newHub(), done: make(chan struct{}),
		kick: make(chan struct{}, 1), full: true, pressed: map[uint32]byte{}, temp: map[uint32]byte{}}
	if err := s.setUp(); err != nil {
		c.Close()
		return nil, err
	}
	s.captured.Add(1)
	go s.events()
	go s.capture()
	s.poke()
	return s, nil
}

func (s *x11Source) say(format string, args ...any) {
	if s.logf != nil {
		s.logf(format, args...)
	}
}

// guard turns a fault in this code into the end of what is shown, not of the
// daemon: the user's agents run in the daemon, and would go down with it.
func (s *x11Source) guard(where string) {
	if r := recover(); r != nil {
		s.say("desktop: the X11 desktop failed in %s: %v", where, r)
		s.fail(fmt.Errorf("the X11 desktop failed (%v)", r))
	}
}

// pixelsReadable says whether the display's pictures come as this code reads
// them: 32 bits a pixel, blue first (true colour, depth 24 or 32).
func pixelsReadable(setup *xproto.SetupInfo, scr *xproto.ScreenInfo) error {
	if setup.ImageByteOrder != xproto.ImageOrderLSBFirst {
		return errors.New("the X display sends its pictures in an order agentc does not read")
	}
	bpp := 0
	for _, f := range setup.PixmapFormats {
		if f.Depth == scr.RootDepth {
			bpp = int(f.BitsPerPixel)
		}
	}
	if bpp != 32 {
		return fmt.Errorf("the X display's pictures have %d bits a pixel (depth %d); agentc reads 32", bpp, scr.RootDepth)
	}
	for _, d := range scr.AllowedDepths {
		if d.Depth != scr.RootDepth {
			continue
		}
		for _, v := range d.Visuals {
			if v.VisualId == scr.RootVisual {
				if v.RedMask != 0xff0000 || v.GreenMask != 0xff00 || v.BlueMask != 0xff {
					return errors.New("the X display's colours are laid out in a way agentc does not read")
				}
				return nil
			}
		}
	}
	return errors.New("the X display's colours could not be found out")
}

func (s *x11Source) setUp() error {
	setup := xproto.Setup(s.c)
	scr := setup.DefaultScreen(s.c)
	s.root = scr.Root
	s.w, s.h = int(scr.WidthInPixels), int(scr.HeightInPixels)
	if err := pixelsReadable(setup, scr); err != nil {
		return err
	}
	if err := xtest.Init(s.c); err != nil {
		return errors.New("the X display has no XTEST extension, which agentc points and types with")
	}
	if shm.Init(s.c) == nil {
		s.shmOK = true // (whether it works is seen when the first picture is taken)
	}
	if xfixes.Init(s.c) == nil {
		if _, err := xfixes.QueryVersion(s.c, 5, 0).Reply(); err == nil {
			s.haveFixes = true
		}
	}
	if s.haveFixes && damage.Init(s.c) == nil {
		if _, err := damage.QueryVersion(s.c, 1, 1).Reply(); err == nil {
			d, err1 := damage.NewDamageId(s.c)
			r, err2 := xfixes.NewRegionId(s.c)
			if err1 == nil && err2 == nil &&
				damage.CreateChecked(s.c, d, xproto.Drawable(s.root), damage.ReportLevelNonEmpty).Check() == nil &&
				xfixes.CreateRegionChecked(s.c, r, nil).Check() == nil {
				s.dmg, s.parts, s.haveDamage = d, r, true
			}
		}
	}
	// Changes of the screen's size.
	if err := xproto.ChangeWindowAttributesChecked(s.c, s.root, xproto.CwEventMask, []uint32{xproto.EventMaskStructureNotify}).Check(); err != nil {
		return fmt.Errorf("the X display refused to say when its size changes: %w", err)
	}
	// A window of no size, which the clipboard is exchanged through.
	win, err := xproto.NewWindowId(s.c)
	if err != nil {
		return err
	}
	if err := xproto.CreateWindowChecked(s.c, 0, win, s.root, -10, -10, 1, 1, 0, xproto.WindowClassInputOnly, 0,
		xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check(); err != nil {
		return fmt.Errorf("the X display refused a window: %w", err)
	}
	s.win = win
	intern := func(name string) xproto.Atom {
		r, err := xproto.InternAtom(s.c, false, uint16(len(name)), name).Reply()
		if err != nil {
			return 0
		}
		return r.Atom
	}
	s.atoms = x11Atoms{clipboard: intern("CLIPBOARD"), utf8: intern("UTF8_STRING"), targets: intern("TARGETS"),
		text: intern("TEXT"), incr: intern("INCR"), prop: intern("AGENTC_CLIPBOARD")}
	// What fits in one request: anything longer would have to go in pieces (INCR), which this code does not do.
	s.maxClip = int(setup.MaximumRequestLength)*4 - 64
	if s.haveFixes {
		xfixes.SelectSelectionInput(s.c, s.win, s.atoms.clipboard, xfixes.SelectionEventMaskSetSelectionOwner)
		xfixes.SelectCursorInput(s.c, s.root, xfixes.CursorNotifyMaskDisplayCursor)
		s.curNew = true
	}
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	return s.loadKeymapLocked()
}

// poke asks for a picture.
func (s *x11Source) poke() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *x11Source) events() {
	defer s.guard("reading the display")
	for {
		ev, xerr := s.c.WaitForEvent()
		if ev == nil && xerr == nil {
			s.fail(errors.New("the X display ended the connection: the session is over"))
			return
		}
		if xerr != nil {
			continue // the display's answer to something nobody waited for
		}
		switch e := ev.(type) {
		case damage.NotifyEvent:
			s.poke()
		case xfixes.CursorNotifyEvent:
			s.curMu.Lock()
			s.curNew = true
			s.curMu.Unlock()
			s.poke()
		case xproto.ConfigureNotifyEvent:
			if e.Window == s.root {
				s.sizeMu.Lock()
				changed := int(e.Width) != s.w || int(e.Height) != s.h
				s.w, s.h = int(e.Width), int(e.Height)
				s.sizeMu.Unlock()
				if changed {
					s.poke()
				}
			}
		case xproto.MappingNotifyEvent:
			select {
			case <-s.done:
				continue // (the keys being given back as the connection closes)
			default:
			}
			if e.Request == xproto.MappingKeyboard {
				s.kbMu.Lock()
				if err := s.loadKeymapLocked(); err != nil {
					s.say("desktop: the X display's keyboard layout could not be read again: %v", err)
				}
				s.kbMu.Unlock()
			}
		case xfixes.SelectionNotifyEvent:
			if e.Selection == s.atoms.clipboard && e.Owner != s.win && e.Owner != 0 {
				s.askClipboard(s.atoms.utf8)
			}
		case xproto.SelectionNotifyEvent:
			if e.Requestor == s.win {
				go s.clipboardArrived(e) // (reading it waits for an answer, which this loop must not)
			}
		case xproto.SelectionRequestEvent:
			s.answer(e)
		case xproto.SelectionClearEvent:
			if e.Selection == s.atoms.clipboard {
				s.clipMu.Lock()
				s.owner = false
				s.clipMu.Unlock()
			}
		}
	}
}

// ---- pictures ----

func (s *x11Source) capture() {
	defer s.captured.Done()
	defer s.freeShm()
	defer s.guard("taking pictures")
	poll := time.NewTicker(60 * time.Millisecond)
	defer poll.Stop()
	var last time.Time
	for {
		select {
		case <-s.done:
			return
		case <-s.kick:
		case <-poll.C:
			// The pointer may have been moved by someone at the computer; and without DAMAGE the screen is
			// looked at this way too.
			if s.haveDamage && !s.pointerMoved() {
				continue
			}
		}
		if wait := time.Second/x11MaxFPS - time.Since(last); wait > 0 {
			select {
			case <-s.done:
				return
			case <-time.After(wait):
			}
		}
		last = time.Now()
		if err := s.picture(); err != nil {
			s.fail(fmt.Errorf("the X display stopped answering: %w", err))
			return
		}
	}
}

func (s *x11Source) freeShm() {
	if s.shmMem != nil {
		_ = unix.SysvShmDetach(s.shmMem)
		s.shmMem = nil
	}
}

// allocShm shares memory of the screen's size with the display, which then
// puts pictures straight into it.
func (s *x11Source) allocShm(size int) error {
	if s.segSet {
		shm.Detach(s.c, s.seg)
		s.segSet = false
	}
	s.freeShm()
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, size, unix.IPC_CREAT|0o600)
	if err != nil {
		return err
	}
	mem, err := unix.SysvShmAttach(id, 0, 0)
	if err != nil {
		_, _ = unix.SysvShmCtl(id, unix.IPC_RMID, nil)
		return err
	}
	seg, err := shm.NewSegId(s.c)
	if err == nil {
		err = shm.AttachChecked(s.c, seg, uint32(id), false).Check()
	}
	// Marked to go now: it goes when both sides have let go of it, however the daemon ends.
	_, _ = unix.SysvShmCtl(id, unix.IPC_RMID, nil)
	if err != nil {
		_ = unix.SysvShmDetach(mem)
		return err
	}
	s.seg, s.segSet, s.shmMem = seg, true, mem
	return nil
}

// grab fetches a rectangle of the screen into s.screen.
func (s *x11Source) grab(r image.Rectangle) error {
	rw, rh := r.Dx(), r.Dy()
	var pix []byte
	if s.shmOK {
		_, err := shm.GetImage(s.c, xproto.Drawable(s.root), int16(r.Min.X), int16(r.Min.Y), uint16(rw), uint16(rh),
			0xffffffff, xproto.ImageFormatZPixmap, s.seg, 0).Reply()
		if err == nil {
			pix = s.shmMem[:rw*rh*4]
		} else {
			// (A display that offers shared memory and then cannot use it: pictures the plain way from now on.)
			s.shmOK = false
			s.say("desktop: the X display's shared memory does not work (%v); pictures come the slower way", err)
		}
	}
	if pix == nil {
		reply, err := xproto.GetImage(s.c, xproto.ImageFormatZPixmap, xproto.Drawable(s.root), int16(r.Min.X), int16(r.Min.Y),
			uint16(rw), uint16(rh), 0xffffffff).Reply()
		if err != nil {
			return err
		}
		if len(reply.Data) < rw*rh*4 {
			return errors.New("the X display sent less of a picture than was asked for")
		}
		pix = reply.Data
	}
	for y := 0; y < rh; y++ {
		o := ((r.Min.Y+y)*s.sw + r.Min.X) * 4
		copy(s.screen[o:o+rw*4], pix[y*rw*4:(y+1)*rw*4])
	}
	return nil
}

// pointerMoved says whether the pointer is no longer where it was drawn.
func (s *x11Source) pointerMoved() bool {
	p, err := xproto.QueryPointer(s.c, s.root).Reply()
	if err != nil {
		return false
	}
	s.curMu.Lock()
	defer s.curMu.Unlock()
	return int(p.RootX) != s.px || int(p.RootY) != s.py || s.curNew
}

// pointer finds where the pointer is and, if it changed, what it looks like.
// It returns the rectangle it covers now, and whether its shape is new.
func (s *x11Source) pointer() (image.Rectangle, bool) {
	if !s.haveFixes {
		return image.Rectangle{}, false
	}
	s.curMu.Lock()
	fetch := s.curNew
	s.curNew = false
	s.curMu.Unlock()
	if fetch {
		if r, err := xfixes.GetCursorImage(s.c).Reply(); err == nil {
			s.curMu.Lock()
			s.cur, s.curW, s.curH, s.hotX, s.hotY = r.CursorImage, int(r.Width), int(r.Height), int(r.Xhot), int(r.Yhot)
			s.curMu.Unlock()
		}
	}
	if p, err := xproto.QueryPointer(s.c, s.root).Reply(); err == nil {
		s.curMu.Lock()
		s.px, s.py = int(p.RootX), int(p.RootY)
		s.curMu.Unlock()
	}
	s.curMu.Lock()
	defer s.curMu.Unlock()
	if s.cur == nil {
		return image.Rectangle{}, fetch
	}
	return image.Rect(s.px-s.hotX, s.py-s.hotY, s.px-s.hotX+s.curW, s.py-s.hotY+s.curH), fetch
}

// picture takes what changed of the screen and hands out a new picture.
func (s *x11Source) picture() error {
	s.sizeMu.Lock()
	w, h := s.w, s.h
	s.sizeMu.Unlock()
	if w <= 0 || h <= 0 {
		return nil
	}
	if w != s.sw || h != s.sh || s.screen == nil {
		// The first picture, or the screen has another size now.
		s.sw, s.sh = w, h
		s.screen = make([]byte, w*h*4)
		s.frame = nil
		s.full = true
		if s.shmOK {
			if err := s.allocShm(w * h * 4); err != nil {
				s.shmOK = false
				s.say("desktop: no shared memory with the X display (%v); pictures come the slower way", err)
			}
		}
	}
	bounds := image.Rect(0, 0, w, h)
	var rects []image.Rectangle
	if s.full || !s.haveDamage {
		if s.haveDamage {
			damage.Subtract(s.c, s.dmg, xfixes.RegionNone, xfixes.RegionNone) // what changed so far is taken with all the rest
		}
		rects = []image.Rectangle{bounds}
	} else {
		if err := damage.SubtractChecked(s.c, s.dmg, xfixes.RegionNone, s.parts).Check(); err != nil {
			return err
		}
		reg, err := xfixes.FetchRegion(s.c, s.parts).Reply()
		if err != nil {
			return err
		}
		for _, r := range reg.Rectangles {
			rr := image.Rect(int(r.X), int(r.Y), int(r.X)+int(r.Width), int(r.Y)+int(r.Height)).Intersect(bounds)
			if !rr.Empty() {
				rects = append(rects, rr)
			}
		}
		if len(rects) > 24 {
			u := rects[0]
			for _, r := range rects[1:] {
				u = u.Union(r)
			}
			rects = []image.Rectangle{u}
		}
	}
	for _, r := range rects {
		if err := s.grab(r); err != nil {
			return err
		}
	}

	// The pointer: where it was drawn and where it is now are drawn again.
	before := s.drawn
	now, reshaped := s.pointer()
	s.curMu.Lock()
	shape, cw, ch := s.cur, s.curW, s.curH
	s.curMu.Unlock()
	dirty := rects
	if now != before || reshaped {
		dirty = append(dirty, before, now)
	}
	full := s.full || s.frame == nil
	l := LayoutOf(w, h)
	if full {
		dirty = []image.Rectangle{bounds}
	} else {
		empty := true
		for _, r := range dirty {
			if !r.Intersect(bounds).Empty() {
				empty = false
				break
			}
		}
		if empty {
			return nil // nothing to show that is not shown already
		}
	}
	data := make([]byte, l.Size)
	if !full {
		copy(data, s.frame)
	}
	var scratch []byte
	for _, r := range dirty {
		r = evenRect(r, w, h)
		if r.Empty() {
			continue
		}
		if shape != nil && r.Overlaps(now) {
			// Under the pointer: the screen with the pointer drawn on it.
			need := r.Dx() * r.Dy() * 4
			if cap(scratch) < need {
				scratch = make([]byte, need)
			}
			scratch = scratch[:need]
			for y := r.Min.Y; y < r.Max.Y; y++ {
				copy(scratch[(y-r.Min.Y)*r.Dx()*4:], s.screen[(y*w+r.Min.X)*4:(y*w+r.Max.X)*4])
			}
			blendCursor(scratch, r.Dx()*4, r, shape, cw, ch, now.Min.X, now.Min.Y)
			bgrxToI420(data, w, h, scratch, r.Dx()*4, r.Min, r, s.bt601)
		} else {
			bgrxToI420(data, w, h, s.screen, w*4, image.Point{}, r, s.bt601)
		}
	}
	s.drawn = now
	s.full = false
	s.frame = data
	s.hub.publish(w, h, s.bt601, data)
	return nil
}

// ---- the pointer and the keys ----

func (s *x11Source) fake(kind, detail byte, x, y int16) {
	xtest.FakeInput(s.c, kind, detail, 0, s.root, x, y, 0)
}

func (s *x11Source) PointerMove(x, y float64) {
	defer s.guard("moving the pointer")
	s.sizeMu.Lock()
	w, h := s.w, s.h
	s.sizeMu.Unlock()
	xi, yi := int(x+0.5), int(y+0.5)
	xi = max(0, min(xi, w-1))
	yi = max(0, min(yi, h-1))
	s.fake(xproto.MotionNotify, 0, int16(xi), int16(yi))
	s.poke()
}

func (s *x11Source) PointerButton(button int, down bool) {
	if button < 1 || button > 255 {
		return
	}
	kind := byte(xproto.ButtonPress)
	if !down {
		kind = xproto.ButtonRelease
	}
	s.fake(kind, byte(button), 0, 0)
}

func (s *x11Source) ScrollSteps(dx, dy int) {
	click := func(button byte, n int) {
		for i := 0; i < n; i++ {
			s.fake(xproto.ButtonPress, button, 0, 0)
			s.fake(xproto.ButtonRelease, button, 0, 0)
		}
	}
	switch {
	case dy > 0:
		click(5, dy)
	case dy < 0:
		click(4, -dy)
	}
	switch {
	case dx > 0:
		click(7, dx)
	case dx < 0:
		click(6, -dx)
	}
}

// Scroll: X knows clicks of a wheel only. (The apps send clicks for a desktop
// that says so, wheelOnly; this is for one that does not ask.)
func (s *x11Source) Scroll(dx, dy float64) {
	s.scrollMu.Lock()
	s.sx += dx
	s.sy += dy
	nx, ny := int(s.sx/x11ScrollStep), int(s.sy/x11ScrollStep)
	s.sx -= float64(nx) * x11ScrollStep
	s.sy -= float64(ny) * x11ScrollStep
	s.scrollMu.Unlock()
	if nx != 0 || ny != 0 {
		s.ScrollSteps(nx, ny)
	}
}

// loadKeymapLocked reads which keys the display's layout has for which characters.
func (s *x11Source) loadKeymapLocked() error {
	setup := xproto.Setup(s.c)
	first, last := setup.MinKeycode, setup.MaxKeycode
	n := int(last) - int(first) + 1
	r, err := xproto.GetKeyboardMapping(s.c, first, byte(n)).Reply()
	if err != nil {
		return err
	}
	per := int(r.KeysymsPerKeycode)
	if per == 0 || len(r.Keysyms) < n*per {
		return errors.New("the X display's keyboard layout is empty")
	}
	at := func(i, col int) uint32 { return uint32(r.Keysyms[i*per+col]) }
	lookup := map[uint32]keyAt{}
	// The key itself before the key with Shift: a character on both is typed without.
	for col := 0; col < 2 && col < per; col++ {
		for i := 0; i < n; i++ {
			if k := at(i, col); k != 0 {
				if _, ok := lookup[k]; !ok {
					lookup[k] = keyAt{code: byte(int(first) + i), shifted: col == 1}
				}
			}
		}
	}
	// The keys given to characters the layout lacks are theirs still, unless the display took them back
	// (xrdp, say, puts its own layout in place when someone connects).
	tempCode := map[byte]uint32{}
	for sym, code := range s.temp {
		i := int(code) - int(first)
		if i < 0 || i >= n || at(i, 0) != sym {
			delete(s.temp, sym)
			continue
		}
		tempCode[code] = sym
	}
	kept := s.tempUse[:0]
	for _, sym := range s.tempUse {
		if _, ok := s.temp[sym]; ok {
			kept = append(kept, sym)
		}
	}
	s.tempUse = kept
	var free []byte
	for i := 0; i < n; i++ {
		code := byte(int(first) + i)
		if _, ok := tempCode[code]; ok {
			continue
		}
		empty := true
		for col := 0; col < per; col++ {
			if at(i, col) != 0 {
				empty = false
				break
			}
		}
		if empty && code > 8 {
			free = append(free, code)
		}
	}
	s.per, s.lookup, s.free = per, lookup, free
	s.shiftKC = 0
	if k, ok := lookup[0xffe1]; ok { // Shift_L
		s.shiftKC = k.code
	}
	return nil
}

// giveKey puts a character the layout lacks on a key of its own.
func (s *x11Source) giveKey(sym uint32) (byte, error) {
	held := func(code byte) bool {
		for _, c := range s.pressed {
			if c == code {
				return true
			}
		}
		return false
	}
	var code byte
	if len(s.temp) < x11MaxTempKeys && len(s.free) > 0 {
		code = s.free[len(s.free)-1]
		s.free = s.free[:len(s.free)-1]
	} else {
		// The character given a key longest ago, and not held now, gives it up.
		for i, old := range s.tempUse {
			if c := s.temp[old]; !held(c) {
				code = c
				delete(s.temp, old)
				delete(s.lookup, old)
				s.tempUse = append(s.tempUse[:i:i], s.tempUse[i+1:]...)
				break
			}
		}
		if code == 0 {
			return 0, errors.New("no key is free for it")
		}
	}
	syms := make([]xproto.Keysym, s.per)
	syms[0] = xproto.Keysym(sym)
	if s.per > 1 {
		syms[1] = xproto.Keysym(sym) // with Shift or without, the same
	}
	if err := xproto.ChangeKeyboardMappingChecked(s.c, 1, xproto.Keycode(code), byte(s.per), syms).Check(); err != nil {
		s.free = append(s.free, code)
		return 0, err
	}
	s.temp[sym] = code
	s.tempUse = append(s.tempUse, sym)
	s.lookup[sym] = keyAt{code: code}
	return code, nil
}

func (s *x11Source) Key(sym uint32, down bool) {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	defer s.guard("typing")
	if sym == 0xffe1 || sym == 0xffe2 { // Shift_L, Shift_R
		if down {
			s.shifts++
		} else if s.shifts > 0 {
			s.shifts--
		}
	}
	if !down {
		if code, ok := s.pressed[sym]; ok {
			delete(s.pressed, sym)
			s.fake(xproto.KeyRelease, code, 0, 0)
		}
		return
	}
	at, ok := s.lookup[sym]
	if !ok {
		code, err := s.giveKey(sym)
		if err != nil {
			s.say("desktop: %s could not be typed: %v", keysymText(sym), err)
			return
		}
		at = keyAt{code: code}
	} else if code, ok := s.temp[sym]; ok && code == at.code {
		// Used again: it goes to the end of the line of those that give their key up.
		for i, t := range s.tempUse {
			if t == sym {
				s.tempUse = append(append(s.tempUse[:i:i], s.tempUse[i+1:]...), sym)
				break
			}
		}
	}
	// A character on the key with Shift, typed without Shift held: Shift for it alone.
	shift := at.shifted && s.shifts == 0 && s.shiftKC != 0
	if shift {
		s.fake(xproto.KeyPress, s.shiftKC, 0, 0)
	}
	s.fake(xproto.KeyPress, at.code, 0, 0)
	if shift {
		s.fake(xproto.KeyRelease, s.shiftKC, 0, 0)
	}
	s.pressed[sym] = at.code
}

// restoreKeys lets go of what is held and gives the keys it took back.
func (s *x11Source) restoreKeys() {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	for sym, code := range s.pressed {
		s.fake(xproto.KeyRelease, code, 0, 0)
		delete(s.pressed, sym)
	}
	if len(s.temp) == 0 {
		return
	}
	none := make([]xproto.Keysym, s.per)
	for sym, code := range s.temp {
		_ = xproto.ChangeKeyboardMappingChecked(s.c, 1, xproto.Keycode(code), byte(s.per), none).Check()
		delete(s.temp, sym)
	}
	s.tempUse = nil
}

// ---- the clipboard ----

func (s *x11Source) askClipboard(target xproto.Atom) {
	xproto.ConvertSelection(s.c, s.win, s.atoms.clipboard, target, s.atoms.prop, xproto.TimeCurrentTime)
}

func (s *x11Source) clipboardArrived(e xproto.SelectionNotifyEvent) {
	defer s.guard("reading the clipboard")
	if e.Selection != s.atoms.clipboard {
		return
	}
	if e.Property == 0 {
		// Refused: a program of the older kind gives plain text only.
		if e.Target == s.atoms.utf8 {
			s.askClipboard(xproto.AtomString)
		}
		return
	}
	r, err := xproto.GetProperty(s.c, true, s.win, e.Property, xproto.Atom(0), 0, uint32(max(s.maxClip, 4096)/4)).Reply()
	if err != nil || r.Format != 8 || r.Type == s.atoms.incr {
		return // (text that comes in pieces is not taken)
	}
	text := string(r.Value)
	if r.Type == xproto.AtomString {
		text = latin1(r.Value)
	}
	if text != "" {
		s.clip.publish(text)
	}
}

func (s *x11Source) SetClipboard(text string) {
	defer s.guard("copying")
	if len(text) > s.maxClip {
		cut := s.maxClip
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
		s.say("desktop: what was copied is longer than the X display takes at once; it was cut short")
	}
	s.clipMu.Lock()
	s.mine, s.owner = text, true
	s.clipMu.Unlock()
	xproto.SetSelectionOwner(s.c, s.win, s.atoms.clipboard, xproto.TimeCurrentTime)
}

// answer gives a program of the desktop what was copied in a viewer.
func (s *x11Source) answer(e xproto.SelectionRequestEvent) {
	prop := e.Property
	if prop == 0 {
		prop = e.Target // (a program of the older kind)
	}
	s.clipMu.Lock()
	text, own := s.mine, s.owner
	s.clipMu.Unlock()
	given := false
	if own && e.Selection == s.atoms.clipboard {
		switch e.Target {
		case s.atoms.targets:
			kinds := []xproto.Atom{s.atoms.targets, s.atoms.utf8, s.atoms.text, xproto.AtomString}
			b := make([]byte, 4*len(kinds))
			for i, a := range kinds {
				binary.LittleEndian.PutUint32(b[4*i:], uint32(a))
			}
			xproto.ChangeProperty(s.c, xproto.PropModeReplace, e.Requestor, prop, xproto.AtomAtom, 32, uint32(len(kinds)), b)
			given = true
		case s.atoms.utf8, s.atoms.text:
			xproto.ChangeProperty(s.c, xproto.PropModeReplace, e.Requestor, prop, s.atoms.utf8, 8, uint32(len(text)), []byte(text))
			given = true
		case xproto.AtomString:
			b := make([]byte, 0, len(text))
			for _, r := range text {
				if r < 256 {
					b = append(b, byte(r))
				} else {
					b = append(b, '?')
				}
			}
			xproto.ChangeProperty(s.c, xproto.PropModeReplace, e.Requestor, prop, xproto.AtomString, 8, uint32(len(b)), b)
			given = true
		}
	}
	if !given {
		prop = 0
	}
	ev := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: prop}
	xproto.SendEvent(s.c, false, e.Requestor, xproto.EventMaskNoEvent, string(ev.Bytes()))
}

// ---- the rest of a Source ----

// pointerInPicture: the pictures have the pointer drawn into them.
func (s *x11Source) pointerInPicture() {}

// wheelOnly: scrolling comes as clicks of a wheel.
func (s *x11Source) wheelOnly() {}

func (s *x11Source) Name() string { return "X11 desktop (" + s.display + ")" }

func (s *x11Source) Watch() *Watcher { return s.hub.watch() }

func (s *x11Source) Resize(w, h int) error { return ErrFixedSize }

func (s *x11Source) WatchClipboard() (<-chan string, func()) { return s.clip.watch() }

func (s *x11Source) Done() <-chan struct{} { return s.done }

func (s *x11Source) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

func (s *x11Source) fail(err error) {
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
	s.end(false)
}

func (s *x11Source) Close() { s.end(true) }

func (s *x11Source) end(tidy bool) {
	s.once.Do(func() {
		close(s.done)
		if tidy {
			// The display is still there: the keys go back as they were before the connection does.
			s.captured.Wait()
			s.restoreKeys()
			if s.segSet {
				shm.Detach(s.c, s.seg)
			}
		}
		// The display lets go of all else of this connection itself: the window, the clipboard, DAMAGE.
		s.c.Close()
		s.hub.close()
	})
}
