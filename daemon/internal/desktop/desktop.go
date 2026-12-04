// Package desktop shows the computer's graphical desktop to the apps and lets
// them use it: the screen as moving pictures, pointer and keyboard the other
// way, the clipboard both ways.
//
// To an app it is one thing whatever the computer runs: a second encrypted
// connection (purpose "desktop", as a terminal has its own) that carries the
// RFB protocol, the one VNC uses, with the screen as H.264 video where the
// app can show that. No port is opened and nothing is set up on the computer:
// the daemon already runs as the user whose desktop it is.
//
// Behind that, a desktop is one of two kinds.
//
//   - A Source: the daemon gets the pictures itself and is the RFB server
//     (server.go). GNOME on Wayland is one (gnome.go: Mutter's own
//     remote-desktop interface on the session bus, pictures through
//     PipeWire); the test screen is another (fake.go).
//
//   - An upstream RFB server that the daemon starts or was told about, and
//     passes through (proxy.go): wayvnc on wlroots compositors, the VNC
//     server of macOS or of anything else.
//
// A Source hands over pictures as raw I420 and the daemon decides what
// becomes of each: a viewer that cannot take more is not sent more, and what
// is left out is left out before it is encoded, so that the video the viewer
// does get is whole. Each viewer has an encoder of its own (video.go):
// GStreamer's x264enc or vp8enc in a process of their own, or JPEG tiles made
// here when neither is installed.
package desktop

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// Frame is one picture of the screen: I420 (a full-size brightness plane, then
// two colour planes of half the width and height), the way capture delivers it.
// A frame is shared by everyone who looks at it and is not written to again.
type Frame struct {
	W, H int
	Data []byte // see Layout
	// BT601 says which of the two ways to turn colours into the three planes
	// was used: the older one (BT.601) or the one of HD video (BT.709). Both
	// in the range video uses, 16 to 235. H.264 says in its stream which it
	// holds, so it gets BT.709; VP8 cannot say, and is taken to be BT.601
	// by everything that decodes it.
	BT601 bool
	Seq   uint64
	At    time.Time
}

// Format is what an encoder has to know about the pictures it will be given.
type Format struct {
	W, H  int
	BT601 bool
}

// Layout says where the three planes of an I420 picture lie in its bytes. It
// is GStreamer's arrangement, which is what its elements read and write when
// nothing else is agreed: every row is padded to a multiple of four bytes, and
// the brightness plane to an even number of rows. For a width that is a
// multiple of eight and an even height that is the plain w*h*3/2.
type Layout struct {
	YStride, CStride int // bytes per row of the brightness plane and of a colour plane
	CbOff, CrOff     int // where the colour planes start
	CW, CH           int // size of a colour plane in samples
	Size             int // bytes in all
}

// LayoutOf returns the layout of a picture of that size.
func LayoutOf(w, h int) Layout {
	up2 := func(n int) int { return (n + 1) &^ 1 }
	up4 := func(n int) int { return (n + 3) &^ 3 }
	l := Layout{YStride: up4(w), CStride: up4(up2(w) / 2), CW: up2(w) / 2, CH: up2(h) / 2}
	l.CbOff = l.YStride * up2(h)
	l.CrOff = l.CbOff + l.CStride*l.CH
	l.Size = l.CrOff + l.CStride*l.CH
	return l
}

// FrameSize is how many bytes a picture of that size takes.
func FrameSize(w, h int) int { return LayoutOf(w, h).Size }

// Planes returns the three planes of the picture and their layout.
func (f *Frame) Planes() (y, cb, cr []byte, l Layout) {
	l = LayoutOf(f.W, f.H)
	return f.Data[:l.CbOff], f.Data[l.CbOff:l.CrOff], f.Data[l.CrOff:l.Size], l
}

// Buttons of a pointer, as a Source is told about them.
const (
	ButtonLeft    = 1
	ButtonMiddle  = 2
	ButtonRight   = 3
	ButtonBack    = 8
	ButtonForward = 9
)

// Input is what a viewer does to the desktop.
type Input interface {
	// PointerMove puts the pointer at a place on the screen, in the pixels of the picture.
	PointerMove(x, y float64)
	PointerButton(button int, down bool)
	// Scroll moves what is under the pointer by so many pixels (a finger on a
	// touch screen, a touchpad); ScrollSteps by clicks of a mouse wheel. Down
	// and right are positive.
	Scroll(dx, dy float64)
	ScrollSteps(dx, dy int)
	// Key presses or releases a key, named by its X keysym: what is to
	// appear, not where it sits on a keyboard.
	Key(keysym uint32, down bool)
	// SetClipboard makes text the desktop's clipboard.
	SetClipboard(text string)
}

// Source is a screen the daemon captures itself.
type Source interface {
	Input
	// Name says what is shown, for a title.
	Name() string
	// Watch delivers the pictures of the screen from now on, the newest
	// first of all. The watcher is closed when the screen is.
	Watch() *Watcher
	// Resize asks for a screen of another size. ErrFixedSize when the screen
	// is a real monitor.
	Resize(w, h int) error
	// WatchClipboard delivers what is copied on the desktop from now on,
	// until stop is called.
	WatchClipboard() (texts <-chan string, stop func())
	// Done is closed when the screen is gone; Err says why.
	Done() <-chan struct{}
	Err() error
	Close()
}

// ErrFixedSize is returned by Resize for a screen that has the size it has.
var ErrFixedSize = errors.New("this screen cannot be resized")

// ErrLocked says that the desktop cannot be looked at because its screen is locked.
var ErrLocked = errors.New("the screen is locked")

// Watcher is one viewer's place in a stream of pictures. It holds the newest
// picture only: a viewer that is slow misses pictures, it does not fall behind.
type Watcher struct {
	mu     sync.Mutex
	latest *Frame
	wake   chan struct{}
	closed atomic.Bool
	hub    *hub
}

func newWatcher(h *hub) *Watcher { return &Watcher{wake: make(chan struct{}, 1), hub: h} }

// Wake is signalled when there is a picture that Take has not handed out, and when the watcher is closed.
func (w *Watcher) Wake() <-chan struct{} { return w.wake }

// Take returns the newest picture not handed out yet, or nil.
func (w *Watcher) Take() *Frame {
	w.mu.Lock()
	defer w.mu.Unlock()
	f := w.latest
	w.latest = nil
	return f
}

// Peek returns the newest picture not handed out yet without taking it.
func (w *Watcher) Peek() *Frame {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.latest
}

// Closed reports whether the stream has ended.
func (w *Watcher) Closed() bool { return w.closed.Load() }

// Close stops watching.
func (w *Watcher) Close() {
	if w.hub != nil {
		w.hub.remove(w)
	}
	w.end()
}

func (w *Watcher) end() {
	if w.closed.CompareAndSwap(false, true) {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

func (w *Watcher) put(f *Frame) {
	w.mu.Lock()
	w.latest = f
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// hub hands each picture to everyone who watches, and remembers the last one
// for whoever starts watching between two changes of a screen that is still.
type hub struct {
	mu       sync.Mutex
	watchers map[*Watcher]struct{}
	last     *Frame
	seq      uint64
	closed   bool
}

func newHub() *hub { return &hub{watchers: map[*Watcher]struct{}{}} }

func (h *hub) watch() *Watcher {
	w := newWatcher(h)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		w.end()
		return w
	}
	h.watchers[w] = struct{}{}
	last := h.last
	h.mu.Unlock()
	if last != nil {
		w.put(last)
	}
	return w
}

func (h *hub) remove(w *Watcher) {
	h.mu.Lock()
	delete(h.watchers, w)
	h.mu.Unlock()
}

// publish hands out a picture. The data belongs to the hub from here on.
func (h *hub) publish(w, hh int, bt601 bool, data []byte) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.seq++
	f := &Frame{W: w, H: hh, Data: data, BT601: bt601, Seq: h.seq, At: time.Now()}
	h.last = f
	ws := make([]*Watcher, 0, len(h.watchers))
	for x := range h.watchers {
		ws = append(ws, x)
	}
	h.mu.Unlock()
	for _, x := range ws {
		x.put(f)
	}
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.watchers)
}

func (h *hub) close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	ws := make([]*Watcher, 0, len(h.watchers))
	for x := range h.watchers {
		ws = append(ws, x)
	}
	h.watchers = map[*Watcher]struct{}{}
	h.mu.Unlock()
	for _, x := range ws {
		x.end()
	}
}

// clipFan hands what was copied on a desktop to everyone who watches it.
type clipFan struct {
	mu sync.Mutex
	to map[chan string]struct{}
}

func (c *clipFan) watch() (<-chan string, func()) {
	ch := make(chan string, 4)
	c.mu.Lock()
	if c.to == nil {
		c.to = map[chan string]struct{}{}
	}
	c.to[ch] = struct{}{}
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		delete(c.to, ch)
		c.mu.Unlock()
	}
}

func (c *clipFan) publish(text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ch := range c.to {
		select {
		case ch <- text:
		default: // a watcher that does not listen misses it
		}
	}
}
