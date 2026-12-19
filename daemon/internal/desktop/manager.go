package desktop

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Manager is the daemon's desk for desktops: it knows what kind of desktop
// this computer has, says so to the apps, and shows it to whoever asks. The
// screen is captured while somebody looks and not otherwise.

// Config is what the Manager is told at start.
type Config struct {
	// Fake makes the desktop the test screen of that size ("1280x720"), for
	// tests of the daemon and of the apps. "1280x720@30" has something move
	// on it thirty times a second.
	Fake string
	// FakeLog is the file the test screen writes down what it is told in.
	FakeLog string
	// FakeLocked makes the test screen start behind a lock screen, which the
	// daemon can take away and put back as it can GNOME's.
	FakeLocked bool
	// FakeVNC shows the test screen the way a computer's own VNC server is
	// shown: through one, which the daemon makes for the purpose (fakevnc.go).
	FakeVNC bool
	// Linger is how long a screen stays captured after its last viewer has
	// left (a viewer whose connection broke is often back at once), and
	// UnlockWait how long a screen that was unlocked for a viewer waits for
	// one. Zero: 8 seconds, and a minute.
	Linger     time.Duration
	UnlockWait time.Duration
	// OnChange is called when what Info says has changed by the Manager's own doing (a screen it unlocked or
	// locked again).
	OnChange func()
	// VNC names a VNC server on this computer to show instead of whatever the
	// daemon would find by itself (vnc.go).
	VNC *VNCConfig
	// Disabled switches the desktop off: the apps are told it is not offered.
	Disabled bool
	Logf     func(format string, args ...any)
}

// Info is what an app is told about the desktop of this computer.
type Info struct {
	// Available says whether the desktop can be shown right now.
	Available bool `json:"available"`
	// Kind is how it is captured: gnome, wlroots, x11, vnc, test; empty when there is no desktop.
	Kind string `json:"kind,omitempty"`
	// Name is what it is called, for a title.
	Name string `json:"name,omitempty"`
	// Locked says that the screen is locked and nothing can be shown until it is unlocked.
	Locked bool `json:"locked,omitempty"`
	// CanUnlock says that the daemon can unlock it when asked (desktop.unlock).
	CanUnlock bool `json:"canUnlock,omitempty"`
	// Video is the best kind of picture this computer can make: h264, vp8 or jpeg.
	Video string `json:"video,omitempty"`
	// Resizable says that the screen takes the size its viewer asks for.
	Resizable bool `json:"resizable,omitempty"`
	// OwnScreen says that a viewer can be given a screen of its own next to
	// the computer's monitors (Request.Own): one that has the viewer's size.
	OwnScreen bool `json:"ownScreen,omitempty"`
	// Viewers is how many are looking now.
	Viewers int `json:"viewers"`
	// Problem says, in words for the user, why the desktop cannot be shown; Hint what to do about it.
	Problem string `json:"problem,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// Request is what a viewer asks for when it connects.
type Request struct {
	// Width and Height are the size the viewer would like the screen to have, where the screen can be made to measure.
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Quality string `json:"quality"`
	// Own asks for a screen of the viewer's own, of that size, where the
	// desktop can make one, instead of a monitor of the computer's as it is.
	Own bool `json:"own,omitempty"`
}

// backend is one way of getting at a desktop.
type backend interface {
	// info says whether this way works here and now.
	info() Info
	// open starts capturing. Called when the first viewer comes.
	open(req Request) (Source, error)
}

func isPassThrough(b backend) bool {
	_, ok := b.(passThrough)
	return ok
}

// passThrough is a backend that has an RFB server of its own to hand a viewer to.
type passThrough interface {
	serve(t Transport, req Request) error
}

// locker is a desktop whose lock screen the daemon can take away and put back.
type locker interface {
	unlock() error
	lock() error
}

type Manager struct {
	cfg Config

	mu      sync.Mutex
	src     Source
	viewers int
	idle    *time.Timer
	// relock is set while the screen is unlocked because a viewer asked: it is locked again when nobody looks.
	relock    locker
	relockArm *time.Timer
	// The connection to the session bus over which questions are asked (gnome.go).
	bus     *dbus.Conn
	busAddr string
	// Whether the test screen is locked.
	fakeLocked bool
	// The daemon's own wayvnc, where the desktop is shown through one (vnc.go).
	wayvnc wayvncProc
	// The VNC server the test screen is shown through, where a test asks for that (fakevnc.go).
	standIn standInVNC
	// stopping is closed when the daemon stops (Close), before the screen is let go.
	stopping     chan struct{}
	stoppingOnce sync.Once
}

// NewManager makes the Manager. It looks at nothing yet.
func NewManager(cfg Config) *Manager {
	if cfg.Linger <= 0 {
		cfg.Linger = 8 * time.Second
	}
	if cfg.UnlockWait <= 0 {
		cfg.UnlockWait = time.Minute
	}
	return &Manager{cfg: cfg, fakeLocked: cfg.FakeLocked, stopping: make(chan struct{})}
}

func (m *Manager) changed() {
	if m.cfg.OnChange != nil {
		m.cfg.OnChange()
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.cfg.Logf != nil {
		m.cfg.Logf(format, args...)
	}
}

// pick finds the way to this computer's desktop. It is looked for again every
// time: a session may start or end while the daemon runs.
func (m *Manager) pick() backend {
	if m.cfg.Disabled {
		return nil
	}
	if w, h, ok := ParseSize(m.cfg.Fake); ok {
		if m.cfg.FakeVNC {
			return &standInBackend{m: m}
		}
		return &fakeBackend{m: m, w: w, h: h, log: m.cfg.FakeLog}
	}
	// What the configuration names goes before what would be found.
	if m.cfg.VNC != nil && strings.TrimSpace(m.cfg.VNC.Address) != "" {
		return &vncBackend{m: m, cfg: *m.cfg.VNC}
	}
	for _, find := range finders {
		if b := find(m); b != nil {
			return b
		}
	}
	return nil
}

// finders are the ways to a desktop this build knows, the better ones first:
// GNOME through its own interface (gnome.go), any other Wayland session
// through wayvnc (vnc.go), then an X session (x11_linux.go).
var finders = []func(m *Manager) backend{findGnome, findWlroots, findX11}

// Info says what an app may know about the desktop.
func (m *Manager) Info() Info {
	if m.cfg.Disabled {
		return Info{Problem: "The desktop is switched off in this computer's agentc configuration."}
	}
	b := m.pick()
	if b == nil {
		return Info{Problem: "This computer has no graphical session that agentc can show.",
			Hint: "It shows the desktop of GNOME (Wayland), of wlroots compositors (labwc, sway…) where wayvnc is installed, of X11 sessions (Xfce, MATE, KDE on X11, xrdp's…), and of any computer whose own VNC server or screen sharing is named in agentc's configuration (desktopVnc)."}
	}
	i := b.info()
	m.mu.Lock()
	i.Viewers = m.viewers
	src := m.src
	m.mu.Unlock()
	// A screen that is being shown says itself whether it takes its viewer's size: what would be shown to
	// a first viewer is not the question then.
	if o, ok := src.(interface{ ownScreen() bool }); ok && i.Available {
		select {
		case <-src.Done():
		default:
			i.Resizable = o.ownScreen()
		}
	}
	switch {
	case isPassThrough(b):
		// The computer's own VNC server makes the pictures, the way it and the viewer agree on.
		i.Video = "vnc"
	case CanH264():
		i.Video = "h264"
	case CanVP8():
		i.Video = "vp8"
	default:
		i.Video = "jpeg"
	}
	return i
}

// Serve shows the desktop to one viewer until it leaves.
func (m *Manager) Serve(t Transport, req Request) error {
	b := m.pick()
	if b == nil {
		i := m.Info()
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": i.Problem, "hint": i.Hint}))
		_ = t.Close()
		return errors.New(i.Problem)
	}
	if p, ok := b.(passThrough); ok {
		m.count(1)
		defer m.count(-1)
		return p.serve(t, req)
	}
	src, err := m.acquire(b, req)
	if err != nil {
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": err.Error(), "locked": errors.Is(err, ErrLocked)}))
		_ = t.Close()
		return err
	}
	defer m.release(src)
	_, pointer := src.(interface{ pointerInPicture() })
	return Serve(t, src, Options{Quality: QualityOf(req.Quality), Encoders: DefaultEncoders, PointerInPicture: pointer, Logf: m.cfg.Logf, Stopping: m.stopping})
}

func (m *Manager) count(d int) {
	m.mu.Lock()
	m.viewers += d
	m.mu.Unlock()
}

// Unlock takes the lock screen away so that the desktop can be shown. The
// screen is locked again when the last viewer has gone, or after a minute if
// none came.
func (m *Manager) Unlock() error {
	b := m.pick()
	l, ok := b.(locker)
	if !ok {
		return errors.New("this desktop cannot be unlocked from here")
	}
	if !b.info().Locked {
		// Nothing to take away, and so nothing to put back: a screen its user left open stays open.
		return nil
	}
	if err := l.unlock(); err != nil {
		return err
	}
	m.logf("desktop: the screen was unlocked for a viewer")
	m.mu.Lock()
	m.relock = l
	if m.relockArm != nil {
		m.relockArm.Stop()
	}
	m.relockArm = time.AfterFunc(m.cfg.UnlockWait, func() {
		m.mu.Lock()
		nobody := m.viewers == 0 && m.src == nil
		m.mu.Unlock()
		if nobody {
			m.lockAgain()
		}
	})
	m.mu.Unlock()
	m.changed()
	return nil
}

// lockAgain puts the lock screen back if it was this daemon that took it away.
func (m *Manager) lockAgain() {
	m.mu.Lock()
	l := m.relock
	m.relock = nil
	if m.relockArm != nil {
		m.relockArm.Stop()
		m.relockArm = nil
	}
	m.mu.Unlock()
	if l == nil {
		return
	}
	if err := l.lock(); err != nil {
		m.logf("desktop: the screen could not be locked again: %v", err)
		return
	}
	m.logf("desktop: the screen is locked again")
	m.changed()
}

// acquire returns the screen that is being captured, starting the capture if nobody looks yet.
func (m *Manager) acquire(b backend, req Request) (Source, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	if m.src != nil {
		select {
		case <-m.src.Done():
			m.src = nil
		default:
		}
	}
	if m.src == nil {
		// (Holding the lock while it starts: a second viewer that comes at the same moment waits for the same screen.)
		src, err := b.open(req)
		if err != nil {
			return nil, err
		}
		m.src = src
		m.logf("desktop: showing %s", src.Name())
	}
	m.viewers++
	return m.src, nil
}

// release is a viewer leaving. The capture goes on for a moment: a viewer
// whose connection broke is often back at once.
func (m *Manager) release(src Source) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.viewers--
	if m.viewers > 0 || m.src != src {
		return
	}
	m.idle = time.AfterFunc(m.cfg.Linger, func() {
		m.mu.Lock()
		if m.viewers > 0 || m.src != src {
			m.mu.Unlock()
			return
		}
		m.src = nil
		m.mu.Unlock()
		src.Close()
		m.logf("desktop: nobody is looking any more")
		m.lockAgain()
	})
}

// Close stops whatever is being captured. The daemon calls it as it stops:
// the viewers are then not told that the screen is gone (see Options.Stopping).
func (m *Manager) Close() {
	m.stoppingOnce.Do(func() { close(m.stopping) })
	m.mu.Lock()
	src := m.src
	m.src = nil
	if m.idle != nil {
		m.idle.Stop()
	}
	bus := m.bus
	m.bus = nil
	m.mu.Unlock()
	if src != nil {
		src.Close()
	}
	m.wayvnc.close()
	m.standIn.close()
	// A screen that was unlocked for a viewer does not stay open because the daemon stops.
	m.lockAgain()
	if bus != nil {
		_ = bus.Close()
	}
}

// fakeBackend is the test screen as a desktop.
type fakeBackend struct {
	m    *Manager
	w, h int
	log  string
}

func (f *fakeBackend) locked() bool {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	return f.m.fakeLocked
}

func (f *fakeBackend) info() Info {
	if f.locked() {
		return Info{Kind: "test", Name: "Test screen", Locked: true, CanUnlock: true, Problem: "The screen is locked."}
	}
	return Info{Available: true, Kind: "test", Name: "Test screen", Resizable: true}
}

func (f *fakeBackend) open(req Request) (Source, error) {
	// (Called with the Manager's lock held.)
	if f.m.fakeLocked {
		return nil, ErrLocked
	}
	// As a real capture would: in the colours of the best video this computer makes.
	return newFakeSource(f.w, f.h, f.log, !CanH264(), ParseMotion(f.m.cfg.Fake)), nil
}

// The test screen's lock, taken away and put back as a real one is. Both are written to the screen's log.
func (f *fakeBackend) unlock() error { return f.setLocked(false) }
func (f *fakeBackend) lock() error   { return f.setLocked(true) }

func (f *fakeBackend) setLocked(locked bool) error {
	f.m.mu.Lock()
	f.m.fakeLocked = locked
	f.m.mu.Unlock()
	if f.log != "" {
		if file, err := os.OpenFile(f.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			kind := "unlock"
			if locked {
				kind = "lock"
			}
			_, _ = file.WriteString(`{"kind":"` + kind + `"}` + "\n")
			_ = file.Close()
		}
	}
	return nil
}

func (s *FakeSource) pointerInPicture() {}
