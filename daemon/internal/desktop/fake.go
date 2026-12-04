package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A screen made up here, for tests of the daemon and of the apps: no display
// server is needed to show that pictures arrive and that what a viewer does
// reaches the desktop.
//
// What it shows can be checked from a picture of it:
//
//   - four quarters in plain colours (red, green, blue, yellow from the top left);
//   - a white square of 40 pixels around the pointer, black while a button is down;
//   - a row of small squares along the bottom, one for every key that was
//     pressed (grey for an ordinary key, cyan for Return);
//   - a bar along the top that grows a step four times a second, so that
//     pictures keep coming when nobody does anything.
//
// What it is told is kept, in memory and (AGENTC_DESKTOP_FAKE_LOG) as one
// JSON object per line in a file, for a test to read.

// FakeEvent is something a viewer did to the fake screen.
type FakeEvent struct {
	Kind   string  `json:"kind"` // move | button | scroll | steps | key | clipboard | resize | quality
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	Button int     `json:"button,omitempty"`
	Down   bool    `json:"down,omitempty"`
	Keysym uint32  `json:"keysym,omitempty"`
	Text   string  `json:"text,omitempty"`
	W      int     `json:"w,omitempty"`
	H      int     `json:"h,omitempty"`
	// Level is the picture quality a viewer asked a VNC server for, 1 (worst) to 10 (best): one more than
	// the protocol's figure, so that the worst is not left out of the line as a nought.
	Level int `json:"level,omitempty"`
}

// FakeCopyKey is the key that makes the fake desktop copy something: F12.
const FakeCopyKey = 0xffc9

// FakeSource is the made-up screen.
type FakeSource struct {
	hub *hub
	// BT601 makes the pictures in the older colour system (see Frame). Set before anyone watches.
	BT601 bool

	mu      sync.Mutex
	w, h    int
	px, py  float64
	down    map[int]bool
	keys    []uint32
	tick    int
	events  []FakeEvent
	clipIn  string
	copies  int
	logFile *os.File
	dirty   bool
	// Motion, when set, is how many times a second something moves across the screen: for seeing how many
	// pictures a second a viewer keeps up with. Set before anyone watches.
	Motion int
	phase  int

	clip clipFan
	done chan struct{}
	once sync.Once
	kick chan struct{}
}

// ParseMotion reads the "@30" of "1280x720@30": a test screen on which something moves that many times a
// second. Zero where there is none.
func ParseMotion(s string) int {
	_, m, found := strings.Cut(strings.TrimSpace(s), "@")
	if !found {
		return 0
	}
	n, err := strconv.Atoi(m)
	if err != nil || n < 1 || n > 120 {
		return 0
	}
	return n
}

// ParseSize reads "1280x720" (and the size of "1280x720@30").
func ParseSize(s string) (w, h int, ok bool) {
	s, _, _ = strings.Cut(s, "@")
	a, b, found := strings.Cut(strings.ToLower(strings.TrimSpace(s)), "x")
	if !found {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(a)
	h, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || w < 16 || h < 16 || w > 8192 || h > 8192 {
		return 0, 0, false
	}
	return w, h, true
}

// NewFakeSource makes a fake screen of that size. logPath may be empty.
func NewFakeSource(w, h int, logPath string) *FakeSource {
	return newFakeSource(w, h, logPath, false, 0)
}

func newFakeSource(w, h int, logPath string, bt601 bool, motion int) *FakeSource {
	s := &FakeSource{hub: newHub(), BT601: bt601, Motion: motion, w: w, h: h, px: -100, py: -100, down: map[int]bool{},
		done: make(chan struct{}), kick: make(chan struct{}, 1), dirty: true}
	if logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			s.logFile = f
		}
	}
	go s.run()
	return s
}

func (s *FakeSource) Name() string { return "Test screen" }

func (s *FakeSource) Watch() *Watcher { return s.hub.watch() }

func (s *FakeSource) WatchClipboard() (<-chan string, func()) { return s.clip.watch() }

func (s *FakeSource) Done() <-chan struct{} { return s.done }

func (s *FakeSource) Err() error { return nil }

func (s *FakeSource) Close() {
	s.once.Do(func() {
		close(s.done)
		s.hub.close()
		s.mu.Lock()
		if s.logFile != nil {
			_ = s.logFile.Close()
			s.logFile = nil
		}
		s.mu.Unlock()
	})
}

// Events returns what the screen was told so far.
func (s *FakeSource) Events() []FakeEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]FakeEvent(nil), s.events...)
}

func (s *FakeSource) record(e FakeEvent) {
	s.events = append(s.events, e)
	if s.logFile != nil {
		if b, err := json.Marshal(e); err == nil {
			_, _ = s.logFile.Write(append(b, '\n'))
		}
	}
	s.dirty = true
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// askedQuality writes down the picture quality a viewer asked for in the protocol's own way.
func (s *FakeSource) askedQuality(level int) {
	s.mu.Lock()
	s.record(FakeEvent{Kind: "quality", Level: level + 1})
	s.mu.Unlock()
}

func (s *FakeSource) PointerMove(x, y float64) {
	s.mu.Lock()
	s.px, s.py = x, y
	s.record(FakeEvent{Kind: "move", X: x, Y: y})
	s.mu.Unlock()
}

func (s *FakeSource) PointerButton(button int, down bool) {
	s.mu.Lock()
	s.down[button] = down
	s.record(FakeEvent{Kind: "button", Button: button, Down: down, X: s.px, Y: s.py})
	s.mu.Unlock()
}

func (s *FakeSource) Scroll(dx, dy float64) {
	s.mu.Lock()
	s.record(FakeEvent{Kind: "scroll", X: dx, Y: dy})
	s.mu.Unlock()
}

func (s *FakeSource) ScrollSteps(dx, dy int) {
	s.mu.Lock()
	s.record(FakeEvent{Kind: "steps", X: float64(dx), Y: float64(dy)})
	s.mu.Unlock()
}

func (s *FakeSource) Key(keysym uint32, down bool) {
	s.mu.Lock()
	if down {
		s.keys = append(s.keys, keysym)
	}
	s.record(FakeEvent{Kind: "key", Keysym: keysym, Down: down})
	copyNow := down && keysym == FakeCopyKey
	if copyNow {
		s.copies++
	}
	n := s.copies
	s.mu.Unlock()
	if copyNow {
		s.clip.publish(fmt.Sprintf("copied on the test screen (%d) — ünïcödé ✓", n))
	}
}

func (s *FakeSource) SetClipboard(text string) {
	s.mu.Lock()
	s.clipIn = text
	s.record(FakeEvent{Kind: "clipboard", Text: text})
	s.mu.Unlock()
}

func (s *FakeSource) Resize(w, h int) error {
	if w < 64 || h < 64 || w > 8192 || h > 8192 {
		return fmt.Errorf("a screen of %dx%d cannot be made", w, h)
	}
	s.mu.Lock()
	s.w, s.h = w, h
	s.record(FakeEvent{Kind: "resize", W: w, H: h})
	s.mu.Unlock()
	return nil
}

func (s *FakeSource) run() {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var motion <-chan time.Time
	if s.Motion > 0 {
		m := time.NewTicker(time.Second / time.Duration(s.Motion))
		defer m.Stop()
		motion = m.C
	}
	var last time.Time
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
			s.mu.Lock()
			s.tick++
			s.dirty = true
			s.mu.Unlock()
		case <-motion:
			s.mu.Lock()
			s.phase++
			s.dirty = true
			s.mu.Unlock()
		case <-s.kick:
		}
		// At most sixty pictures a second, as a real screen.
		if d := time.Since(last); d < 16*time.Millisecond {
			select {
			case <-s.done:
				return
			case <-time.After(16*time.Millisecond - d):
			}
		}
		s.mu.Lock()
		if !s.dirty {
			s.mu.Unlock()
			continue
		}
		s.dirty = false
		w, h, data := s.paint()
		s.mu.Unlock()
		last = time.Now()
		s.hub.publish(w, h, s.BT601, data)
	}
}

// yuv is a colour as the pictures hold it: 16 to 235, in one of the two systems.
type yuv struct{ y, cb, cr byte }

func fromRGB(r, g, b float64, bt601 bool) yuv {
	kr, kb := 0.2126, 0.0722
	if bt601 {
		kr, kb = 0.299, 0.114
	}
	y := kr*r + (1-kr-kb)*g + kb*b
	cb := (b - y) / (2 * (1 - kb))
	cr := (r - y) / (2 * (1 - kr))
	clamp := func(v float64) byte {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return byte(v + 0.5)
	}
	return yuv{clamp(16 + 219*y/255), clamp(128 + 224*cb/255), clamp(128 + 224*cr/255)}
}

// The colours of the fake screen, as RGB.
var (
	FakeRed    = [3]byte{200, 30, 30}
	FakeGreen  = [3]byte{30, 170, 30}
	FakeBlue   = [3]byte{30, 60, 220}
	FakeYellow = [3]byte{230, 220, 40}
	fakeWhite  = [3]byte{255, 255, 255}
	fakeBlack  = [3]byte{0, 0, 0}
	fakeGrey   = [3]byte{150, 150, 150}
	fakeCyan   = [3]byte{40, 220, 220}
	fakeBar    = [3]byte{250, 140, 20}
)

func (s *FakeSource) col(c [3]byte) yuv {
	return fromRGB(float64(c[0]), float64(c[1]), float64(c[2]), s.BT601)
}

// fill paints a rectangle into a picture.
func fill(data []byte, l Layout, w, h, x0, y0, x1, y1 int, c yuv) {
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	for y := y0; y < y1; y++ {
		row := data[y*l.YStride+x0 : y*l.YStride+x1]
		for i := range row {
			row[i] = c.y
		}
	}
	cx0, cx1, cy0, cy1 := x0/2, (x1+1)/2, y0/2, (y1+1)/2
	for y := cy0; y < cy1; y++ {
		cb := data[l.CbOff+y*l.CStride+cx0 : l.CbOff+y*l.CStride+cx1]
		cr := data[l.CrOff+y*l.CStride+cx0 : l.CrOff+y*l.CStride+cx1]
		for i := range cb {
			cb[i], cr[i] = c.cb, c.cr
		}
	}
}

func (s *FakeSource) paint() (int, int, []byte) {
	w, h := s.w, s.h
	l := LayoutOf(w, h)
	data := make([]byte, l.Size)
	fill(data, l, w, h, 0, 0, w/2, h/2, s.col(FakeRed))
	fill(data, l, w, h, w/2, 0, w, h/2, s.col(FakeGreen))
	fill(data, l, w, h, 0, h/2, w/2, h, s.col(FakeBlue))
	fill(data, l, w, h, w/2, h/2, w, h, s.col(FakeYellow))
	// The bar along the top: it wraps around after forty steps.
	fill(data, l, w, h, 0, 0, (s.tick%40+1)*w/40, 8, s.col(fakeBar))
	// One square per key pressed, the last sixty of them.
	keys := s.keys
	if len(keys) > 60 {
		keys = keys[len(keys)-60:]
	}
	for i, k := range keys {
		c := s.col(fakeGrey)
		if k == 0xff0d {
			c = s.col(fakeCyan)
		}
		fill(data, l, w, h, 8+i*14, h-20, 8+i*14+10, h-10, c)
	}
	// Something that moves, where that was asked for: a square going to and fro across the upper half.
	if s.Motion > 0 && w > 200 {
		span := w - 120
		x := (s.phase * 12) % (2 * span)
		if x > span {
			x = 2*span - x
		}
		fill(data, l, w, h, x, h/4-60, x+120, h/4+60, s.col(fakeCyan))
	}
	// The pointer.
	c := s.col(fakeWhite)
	for _, d := range s.down {
		if d {
			c = s.col(fakeBlack)
		}
	}
	x, y := int(s.px), int(s.py)
	fill(data, l, w, h, x-20, y-20, x+20, y+20, c)
	return w, h, data
}
