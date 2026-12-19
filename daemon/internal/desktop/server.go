package desktop

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

// The RFB server: what a viewer talks to when the daemon captures the screen
// itself. It is RFB 3.8 with the parts a desktop over a long line needs:
//
//   - pictures as H.264 (the "Open H.264" encoding), VP8 (an encoding of our
//     own, for computers without an H.264 encoder) or JPEG tiles (Tight);
//   - the Fence and ContinuousUpdates extensions, with which the server knows
//     how far the viewer has come and never has more than a few pictures on
//     their way to it;
//   - the extended clipboard (text in any script, not only Latin-1), the
//     screen changing its size, and the two extra buttons of a mouse.
//
// Next to the RFB bytes (binary messages) the connection carries a few JSON
// messages (text): what RFB has no word for.

// Transport is the connection to one viewer.
type Transport interface {
	// ReadMessage returns the next message: RFB bytes, or a JSON message.
	ReadMessage() (binary bool, data []byte, err error)
	WriteBinary(p []byte) error
	WriteText(p []byte) error
	Close() error
}

// RFB numbers.
const (
	encTight = 7
	encH264  = 50
	// encVP8 is not in anybody's list: "VP8 " as a number, in the range a
	// vendor may use. Its rectangles look like the H.264 ones.
	encVP8 = 0x56503820

	pseudoDesktopSize    = -223
	pseudoLastRect       = -224
	pseudoCursor         = -239
	pseudoJPEGQuality0   = -32 // to -23: how good a picture, from worst to best
	pseudoExtDesktopSize = -308
	pseudoFence          = -312
	pseudoContinuous     = -313
	pseudoExtMouse       = -316
	pseudoExtClipboard   = -1063131698 // 0xc0a1e5ce

	fenceBlockBefore = 1 << 0
	fenceRequest     = 1 << 31

	clipText    = 1 << 0
	clipCaps    = 1 << 24
	clipRequest = 1 << 25
	clipPeek    = 1 << 26
	clipNotify  = 1 << 27
	clipProvide = 1 << 28

	// videoReset tells the viewer to start its decoder afresh with this rectangle.
	videoReset = 1
)

// Caps is what a viewer said it can show.
type Caps struct {
	H264, VP8, Tight bool
}

// Quality is how good and how heavy the pictures are.
type Quality struct {
	Name string
	// CRF is the constant quality of the video: lower is better, 18 is very good, 30 visibly rough.
	CRF int
	// MaxKbps bounds how much one second of video may weigh.
	MaxKbps int
	FPS     int
	JPEG    int
}

// Qualities by name. "balanced" is what a viewer gets that does not ask.
var Qualities = map[string]Quality{
	"high":     {Name: "high", CRF: 20, MaxKbps: 20000, FPS: 60, JPEG: 88},
	"balanced": {Name: "balanced", CRF: 24, MaxKbps: 8000, FPS: 30, JPEG: 75},
	"low":      {Name: "low", CRF: 29, MaxKbps: 2500, FPS: 20, JPEG: 55},
}

// QualityOf returns the quality of that name, the usual one for a name nobody knows.
func QualityOf(name string) Quality {
	if q, ok := Qualities[strings.ToLower(strings.TrimSpace(name))]; ok {
		return q
	}
	return Qualities["balanced"]
}

// EncoderFactory makes the encoder for a viewer and a kind of picture.
type EncoderFactory func(c Caps, f Format, q Quality) (Encoder, error)

// Options is how a viewer is served.
type Options struct {
	Quality  Quality
	Encoders EncoderFactory // nil: JPEG tiles
	// PointerInPicture says that the pictures show the pointer already: the
	// viewer is then told not to draw one of its own.
	PointerInPicture bool
	Logf             func(format string, args ...any)
	// Stopping is closed when the daemon stops. The screen ending then is not
	// the screen going away: the viewer is not told it ended, its connection
	// just drops, and the apps come back when the daemon is back. (Told
	// "ended", they would give up on a desktop that is about to return.)
	Stopping <-chan struct{}
}

type viewer struct {
	t   Transport
	src Source
	opt Options

	in      []byte // RFB bytes read and not parsed
	pending [][]byte

	out     chan []byte
	outText chan []byte
	done    chan struct{}
	once    sync.Once
	err     error

	mu          sync.Mutex
	encodings   map[int32]bool
	haveEncs    bool
	credits     int  // update requests not answered yet (a viewer without continuous updates)
	continuous  bool // the viewer asked for updates without requesting each
	acked       uint32
	rtt         time.Duration
	fenceSent   map[uint32]time.Time
	wantSize    [2]int // a size the viewer asked the screen to take
	sizeAsked   bool
	refresh     bool
	quality     Quality
	extMouse    bool
	buttons     int
	keys        map[uint32]bool // the keys this viewer holds down
	gone        bool            // it left: what still arrives from it is not passed on
	clipboard   string          // what the viewer last put on the desktop's clipboard, or the desktop on the viewer's
	clipPending bool            // the viewer was told there is text and has not fetched it
	notify      chan struct{}
}

func (v *viewer) logf(format string, args ...any) {
	if v.opt.Logf != nil {
		v.opt.Logf(format, args...)
	}
}

func (v *viewer) fail(err error) {
	v.once.Do(func() {
		v.err = err
		close(v.done)
	})
}

func (v *viewer) kick() {
	select {
	case v.notify <- struct{}{}:
	default:
	}
}

// need returns the next n RFB bytes, reading more as needed. JSON messages
// that arrive meanwhile are handled as they come.
func (v *viewer) need(n int) ([]byte, error) {
	for len(v.in) < n {
		bin, data, err := v.t.ReadMessage()
		if err != nil {
			return nil, err
		}
		if !bin {
			v.control(data)
			continue
		}
		v.in = append(v.in, data...)
	}
	b := v.in[:n]
	v.in = v.in[n:]
	return b, nil
}

func (v *viewer) send(b []byte) {
	// A long picture goes out in pieces: the other end reads a stream of
	// bytes, and no single message has to be large.
	const piece = 256 << 10
	for len(b) > 0 {
		n := min(len(b), piece)
		select {
		case v.out <- b[:n]:
		case <-v.done:
			return
		}
		b = b[n:]
	}
}

func (v *viewer) sendJSON(m map[string]any) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	select {
	case v.outText <- b:
	case <-v.done:
	}
}

func (v *viewer) writer() {
	for {
		select {
		case <-v.done:
			return
		case b := <-v.out:
			if err := v.t.WriteBinary(b); err != nil {
				v.fail(err)
				return
			}
		case b := <-v.outText:
			if err := v.t.WriteText(b); err != nil {
				v.fail(err)
				return
			}
		}
	}
}

// Serve shows a screen to one viewer until the viewer leaves or the screen
// ends. The error says which: nil when the viewer left.
func Serve(t Transport, src Source, opt Options) error {
	if opt.Quality.Name == "" {
		opt.Quality = Qualities["balanced"]
	}
	v := &viewer{t: t, src: src, opt: opt, out: make(chan []byte, 64), outText: make(chan []byte, 16), done: make(chan struct{}),
		encodings: map[int32]bool{}, fenceSent: map[uint32]time.Time{}, quality: opt.Quality, notify: make(chan struct{}, 1)}
	defer t.Close()
	w := src.Watch()
	defer w.Close()

	// The first picture says how large the screen is.
	var first *Frame
	select {
	case <-w.Wake():
		first = w.Peek()
	case <-src.Done():
	case <-time.After(15 * time.Second):
	}
	if first == nil {
		err := src.Err()
		if err == nil {
			err = errors.New("the screen gave no picture")
		}
		_ = t.WriteText(mustJSON(map[string]any{"type": "error", "message": err.Error()}))
		return err
	}
	if err := v.handshake(first.W, first.H); err != nil {
		return nil // the viewer went away, or was not one
	}
	go v.writer()
	go v.reader()
	// A desktop that knows only clicks of a wheel says so: the apps then turn a finger's scrolling into clicks themselves.
	_, wheels := src.(interface{ wheelOnly() })
	v.sendJSON(map[string]any{"type": "ready", "name": src.Name(), "width": first.W, "height": first.H, "smoothScroll": !wheels, "quality": v.quality.Name})
	v.run(w, first.W, first.H)
	v.letGo()
	v.drain(time.Second)
	v.fail(nil)
	if v.err != nil && !errors.Is(v.err, io.EOF) {
		return v.err
	}
	return nil
}

// drain lets what is queued for the viewer leave before the connection is closed.
func (v *viewer) drain(limit time.Duration) {
	deadline := time.Now().Add(limit)
	for (len(v.out) > 0 || len(v.outText) > 0) && time.Now().Before(deadline) {
		select {
		case <-v.done:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	// What the writer took last may still be on its way out.
	time.Sleep(30 * time.Millisecond)
}

func mustJSON(m map[string]any) []byte {
	b, _ := json.Marshal(m)
	return b
}

func (v *viewer) handshake(w, h int) error {
	if err := v.t.WriteBinary([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	ver, err := v.need(12)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(ver, []byte("RFB 003.")) {
		return errors.New("not an RFB client")
	}
	if string(ver[8:11]) == "003" {
		// The first version of the protocol: the server decides, and says nothing more.
		if err := v.t.WriteBinary([]byte{0, 0, 0, 1}); err != nil {
			return err
		}
	} else {
		// One way to sign in: none. Whoever is here came through the daemon's own encrypted connection.
		if err := v.t.WriteBinary([]byte{1, 1}); err != nil {
			return err
		}
		if _, err := v.need(1); err != nil {
			return err
		}
		if err := v.t.WriteBinary([]byte{0, 0, 0, 0}); err != nil {
			return err
		}
	}
	if _, err := v.need(1); err != nil { // ClientInit
		return err
	}
	name := v.src.Name()
	b := make([]byte, 0, 24+len(name))
	b = binary.BigEndian.AppendUint16(b, uint16(w))
	b = binary.BigEndian.AppendUint16(b, uint16(h))
	// 32 bits a pixel, 24 of them colour, little-endian, red in the third byte.
	b = append(b, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(name)))
	b = append(b, name...)
	return v.t.WriteBinary(b)
}

// reader takes in what the viewer sends, for as long as it is there.
func (v *viewer) reader() {
	for {
		head, err := v.need(1)
		if err != nil {
			v.fail(io.EOF)
			return
		}
		if err := v.message(head[0]); err != nil {
			v.fail(err)
			return
		}
	}
}

func (v *viewer) message(kind byte) error {
	switch kind {
	case 0: // SetPixelFormat: pictures are video or JPEG, which have their own
		_, err := v.need(19)
		return err
	case 2: // SetEncodings
		b, err := v.need(3)
		if err != nil {
			return err
		}
		n := int(binary.BigEndian.Uint16(b[1:]))
		list, err := v.need(4 * n)
		if err != nil {
			return err
		}
		encs := map[int32]bool{}
		level := -1
		for i := 0; i < n; i++ {
			e := int32(binary.BigEndian.Uint32(list[4*i:]))
			encs[e] = true
			if e >= pseudoJPEGQuality0 && e <= pseudoJPEGQuality0+9 {
				level = int(e - pseudoJPEGQuality0)
			}
		}
		// How good a picture the viewer asks a VNC server for (0 to 9). This server is told in words of
		// its own (the "quality" message); a test screen writes the figure down, for tests of viewers.
		if n, ok := v.src.(interface{ askedQuality(level int) }); ok && level >= 0 {
			n.askedQuality(level)
		}
		v.mu.Lock()
		first := !v.haveEncs
		v.encodings, v.haveEncs = encs, true
		v.mu.Unlock()
		if first {
			v.greet(encs)
		}
		v.kick()
		return nil
	case 3: // FramebufferUpdateRequest
		b, err := v.need(9)
		if err != nil {
			return err
		}
		v.mu.Lock()
		v.credits = 1
		if b[0] == 0 {
			v.refresh = true // not incremental: the viewer has nothing, or lost it
		}
		v.mu.Unlock()
		v.kick()
		return nil
	case 4: // KeyEvent
		b, err := v.need(7)
		if err != nil {
			return err
		}
		v.key(binary.BigEndian.Uint32(b[3:]), b[0] != 0)
		return nil
	case 5: // PointerEvent
		b, err := v.need(5)
		if err != nil {
			return err
		}
		mask := int(b[0])
		v.mu.Lock()
		ext := v.extMouse
		v.mu.Unlock()
		if ext && mask&0x80 != 0 {
			more, err := v.need(1)
			if err != nil {
				return err
			}
			mask = mask&0x7f | int(more[0])<<7
		}
		v.pointer(mask, float64(binary.BigEndian.Uint16(b[1:])), float64(binary.BigEndian.Uint16(b[3:])))
		return nil
	case 6: // ClientCutText
		b, err := v.need(7)
		if err != nil {
			return err
		}
		n := int32(binary.BigEndian.Uint32(b[3:]))
		if n >= 0 {
			if n > 8<<20 {
				return errors.New("clipboard text too long")
			}
			text, err := v.need(int(n))
			if err != nil {
				return err
			}
			v.clipboardFromViewer(latin1(text))
			return nil
		}
		if n < -(8 << 20) {
			return errors.New("clipboard message too long")
		}
		body, err := v.need(int(-n))
		if err != nil {
			return err
		}
		return v.extClipboard(body)
	case 150: // EnableContinuousUpdates
		b, err := v.need(9)
		if err != nil {
			return err
		}
		v.mu.Lock()
		v.continuous = b[0] != 0
		v.mu.Unlock()
		v.kick()
		return nil
	case 248: // Fence
		b, err := v.need(8)
		if err != nil {
			return err
		}
		flags := binary.BigEndian.Uint32(b[3:])
		payload, err := v.need(int(b[7]))
		if err != nil {
			return err
		}
		if flags&fenceRequest != 0 {
			// The viewer asks; answer with what it sent.
			out := append([]byte{248, 0, 0, 0, 0, 0, 0, 0, byte(len(payload))}, payload...)
			binary.BigEndian.PutUint32(out[4:], flags&fenceBlockBefore)
			v.send(out)
			return nil
		}
		if len(payload) == 4 {
			seq := binary.BigEndian.Uint32(payload)
			v.mu.Lock()
			if at, ok := v.fenceSent[seq]; ok {
				d := time.Since(at)
				if v.rtt == 0 {
					v.rtt = d
				} else {
					v.rtt = (v.rtt*7 + d) / 8
				}
				for s := range v.fenceSent {
					if s <= seq {
						delete(v.fenceSent, s)
					}
				}
			}
			if seq > v.acked {
				v.acked = seq
			}
			v.mu.Unlock()
			v.kick()
		}
		return nil
	case 250: // xvp
		_, err := v.need(3)
		return err
	case 251: // SetDesktopSize
		b, err := v.need(7)
		if err != nil {
			return err
		}
		w, h, n := int(binary.BigEndian.Uint16(b[1:])), int(binary.BigEndian.Uint16(b[3:])), int(b[5])
		if _, err := v.need(16 * n); err != nil {
			return err
		}
		v.mu.Lock()
		v.wantSize, v.sizeAsked = [2]int{w, h}, true
		v.mu.Unlock()
		v.kick()
		return nil
	case 255: // QEMU: a key with its position on the keyboard. Not asked for; taken by its keysym.
		b, err := v.need(11)
		if err != nil {
			return err
		}
		if b[0] == 0 {
			v.key(binary.BigEndian.Uint32(b[3:]), binary.BigEndian.Uint16(b[1:]) != 0)
		}
		return nil
	}
	return fmt.Errorf("unknown RFB message %d", kind)
}

// greet tells a viewer, once its abilities are known, which of ours it may use.
func (v *viewer) greet(encs map[int32]bool) {
	if encs[pseudoFence] && encs[pseudoContinuous] {
		v.send([]byte{150}) // EndOfContinuousUpdates: "I can do continuous updates"
	}
	if encs[pseudoExtClipboard] {
		// What we take and give: text, asked for when wanted.
		b := []byte{3, 0, 0, 0, 0, 0, 0, 0}
		b = binary.BigEndian.AppendUint32(b, clipCaps|clipRequest|clipPeek|clipNotify|clipProvide|clipText)
		b = binary.BigEndian.AppendUint32(b, 0)
		binary.BigEndian.PutUint32(b[4:], uint32(-int32(len(b)-8)))
		v.send(b)
	}
}

// key passes a key on, and keeps in mind which ones are down.
func (v *viewer) key(sym uint32, down bool) {
	if sym == 0 {
		return
	}
	v.mu.Lock()
	if v.gone {
		v.mu.Unlock()
		return
	}
	if down {
		if v.keys == nil {
			v.keys = map[uint32]bool{}
		}
		// (A key held down arrives again and again, as a keyboard repeats it: that is passed on as it is.)
		v.keys[sym] = true
	} else {
		delete(v.keys, sym)
	}
	v.mu.Unlock()
	v.src.Key(sym, down)
}

// letGo releases what the viewer still holds when it leaves. A connection
// that breaks in the middle of Ctrl+C must not leave Ctrl down on a desktop
// that others use after it.
func (v *viewer) letGo() {
	v.mu.Lock()
	keys, buttons := v.keys, v.buttons
	v.keys, v.buttons, v.gone = nil, 0, true
	v.mu.Unlock()
	for sym := range keys {
		v.src.Key(sym, false)
	}
	for _, b := range []struct{ bit, button int }{{0, ButtonLeft}, {1, ButtonMiddle}, {2, ButtonRight}, {7, ButtonBack}, {8, ButtonForward}} {
		if buttons&(1<<b.bit) != 0 {
			v.src.PointerButton(b.button, false)
		}
	}
}

func (v *viewer) pointer(mask int, x, y float64) {
	v.mu.Lock()
	if v.gone {
		v.mu.Unlock()
		return
	}
	was := v.buttons
	v.buttons = mask
	v.mu.Unlock()
	v.src.PointerMove(x, y)
	for _, b := range []struct{ bit, button int }{{0, ButtonLeft}, {1, ButtonMiddle}, {2, ButtonRight}, {7, ButtonBack}, {8, ButtonForward}} {
		if (was^mask)&(1<<b.bit) != 0 {
			v.src.PointerButton(b.button, mask&(1<<b.bit) != 0)
		}
	}
	// The wheel is four buttons that are only ever clicked.
	for _, wh := range []struct{ bit, dx, dy int }{{3, 0, -1}, {4, 0, 1}, {5, -1, 0}, {6, 1, 0}} {
		if mask&(1<<wh.bit) != 0 && was&(1<<wh.bit) == 0 {
			v.src.ScrollSteps(wh.dx, wh.dy)
		}
	}
}

// control handles a JSON message of the viewer.
func (v *viewer) control(data []byte) {
	var m struct {
		Type    string  `json:"type"`
		DX      float64 `json:"dx"`
		DY      float64 `json:"dy"`
		Quality string  `json:"quality"`
	}
	if json.Unmarshal(data, &m) != nil {
		return
	}
	switch m.Type {
	case "scroll":
		if !math.IsNaN(m.DX) && !math.IsNaN(m.DY) && math.Abs(m.DX) < 1e5 && math.Abs(m.DY) < 1e5 {
			v.src.Scroll(m.DX, m.DY)
		}
	case "quality":
		v.mu.Lock()
		v.quality = QualityOf(m.Quality)
		v.refresh = true
		v.mu.Unlock()
		v.kick()
	case "refresh":
		v.mu.Lock()
		v.refresh = true
		v.mu.Unlock()
		v.kick()
	}
}

// ---- the clipboard ----

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func toLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 255 {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

func (v *viewer) clipboardFromViewer(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	v.mu.Lock()
	same := v.clipboard == text
	v.clipboard = text
	v.mu.Unlock()
	if !same {
		v.src.SetClipboard(text)
	}
}

func (v *viewer) extClipboard(body []byte) error {
	if len(body) < 4 {
		return errors.New("short clipboard message")
	}
	flags := binary.BigEndian.Uint32(body)
	switch {
	case flags&clipCaps != 0:
		// What the viewer takes: nothing to do with it, text is all there is.
	case flags&clipNotify != 0:
		// The viewer has something new. Ask for it if it is text.
		if flags&clipText != 0 {
			b := []byte{3, 0, 0, 0, 0xff, 0xff, 0xff, 0xfc}
			v.send(binary.BigEndian.AppendUint32(b, clipRequest|clipText))
		}
	case flags&clipPeek != 0:
		v.mu.Lock()
		has := v.clipboard != ""
		v.mu.Unlock()
		b := []byte{3, 0, 0, 0, 0xff, 0xff, 0xff, 0xfc}
		f := uint32(clipNotify)
		if has {
			f |= clipText
		}
		v.send(binary.BigEndian.AppendUint32(b, f))
	case flags&clipRequest != 0:
		if flags&clipText != 0 {
			v.mu.Lock()
			text := v.clipboard
			v.clipPending = false
			v.mu.Unlock()
			v.provideClipboard(text)
		}
	case flags&clipProvide != 0:
		if flags&clipText == 0 {
			return nil
		}
		zr, err := zlib.NewReader(bytes.NewReader(body[4:]))
		if err != nil {
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(zr, 16<<20))
		if err != nil && len(raw) < 4 {
			return nil
		}
		if len(raw) < 4 {
			return nil
		}
		n := int(binary.BigEndian.Uint32(raw))
		if n > len(raw)-4 {
			n = len(raw) - 4
		}
		text := string(bytes.TrimRight(raw[4:4+n], "\x00"))
		v.clipboardFromViewer(text)
	}
	return nil
}

func (v *viewer) provideClipboard(text string) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	t := append([]byte(strings.ReplaceAll(text, "\n", "\r\n")), 0)
	_ = binary.Write(zw, binary.BigEndian, uint32(len(t)))
	_, _ = zw.Write(t)
	_ = zw.Close()
	b := []byte{3, 0, 0, 0, 0, 0, 0, 0}
	b = binary.BigEndian.AppendUint32(b, clipProvide|clipText)
	b = append(b, z.Bytes()...)
	binary.BigEndian.PutUint32(b[4:], uint32(-int32(len(b)-8)))
	v.send(b)
}

// clipboardToViewer tells the viewer what was copied on the desktop.
func (v *viewer) clipboardToViewer(text string) {
	v.mu.Lock()
	if v.clipboard == text {
		// It came from this viewer in the first place.
		v.mu.Unlock()
		return
	}
	ext := v.encodings[pseudoExtClipboard]
	v.clipboard = text
	v.clipPending = ext
	v.mu.Unlock()
	if ext {
		b := []byte{3, 0, 0, 0, 0xff, 0xff, 0xff, 0xfc}
		v.send(binary.BigEndian.AppendUint32(b, clipNotify|clipText))
		return
	}
	t := toLatin1(text)
	b := []byte{3, 0, 0, 0}
	b = binary.BigEndian.AppendUint32(b, uint32(len(t)))
	v.send(append(b, t...))
}

// ---- pictures ----

// update writes rectangles as one FramebufferUpdate.
func update(rects []Rect) []byte {
	n := 4
	for _, r := range rects {
		n += 12 + len(r.Data)
	}
	b := make([]byte, 0, n)
	b = append(b, 0, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(rects)))
	for _, r := range rects {
		b = binary.BigEndian.AppendUint16(b, uint16(r.X))
		b = binary.BigEndian.AppendUint16(b, uint16(r.Y))
		b = binary.BigEndian.AppendUint16(b, uint16(r.W))
		b = binary.BigEndian.AppendUint16(b, uint16(r.H))
		b = binary.BigEndian.AppendUint32(b, uint32(r.Enc))
		b = append(b, r.Data...)
	}
	return b
}

// sizeRect announces a new size of the screen. reason and status are those of
// the extended form: who caused it (0 the desktop, 1 this viewer) and whether
// it worked (0) or was refused (1).
func sizeRect(ext bool, w, h, reason, status int) Rect {
	if !ext {
		return Rect{W: w, H: h, Enc: pseudoDesktopSize}
	}
	d := []byte{1, 0, 0, 0}
	d = binary.BigEndian.AppendUint32(d, 0) // the one screen there is
	d = binary.BigEndian.AppendUint16(d, 0)
	d = binary.BigEndian.AppendUint16(d, 0)
	d = binary.BigEndian.AppendUint16(d, uint16(w))
	d = binary.BigEndian.AppendUint16(d, uint16(h))
	d = binary.BigEndian.AppendUint32(d, 0)
	return Rect{X: reason, Y: status, W: w, H: h, Enc: pseudoExtDesktopSize, Data: d}
}

// run sends pictures for as long as the viewer and the screen are there.
func (v *viewer) run(w *Watcher, width, height int) {
	var (
		enc       Encoder
		encOut    <-chan []Rect
		submitted uint32 // pictures handed to the encoder
		sent      uint32 // pictures (or their absence) that came back from it
		pending   *Frame
		last      *Frame
		lastSub   time.Time
		refines   int
		announced bool
		bt601     bool
		deaths    int // encoders that ended without having made a picture, in a row
		made      int // pictures the encoder in use has made
		quality   = v.quality
		reset     = true
		bytesOut  int
		frames    int
		statAt    = time.Now()
	)
	defer func() {
		if enc != nil {
			enc.Close()
		}
	}()
	// The picture that told the size is the first to go out.
	if f := w.Take(); f != nil {
		pending, bt601 = f, f.BT601
	}
	clips, stopClips := v.src.WatchClipboard()
	defer stopClips()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	stats := time.NewTicker(2 * time.Second)
	defer stats.Stop()

	startEncoder := func() bool {
		if enc != nil {
			enc.Close()
			enc, encOut = nil, nil
		}
		v.mu.Lock()
		caps := Caps{H264: v.encodings[encH264], VP8: v.encodings[encVP8], Tight: v.encodings[encTight]}
		v.mu.Unlock()
		factory := v.opt.Encoders
		if factory == nil || deaths >= 2 {
			// Nothing else is there, or what else there is has failed twice in a row.
			factory = func(c Caps, f Format, q Quality) (Encoder, error) { return NewJPEGEncoder(q.JPEG), nil }
		}
		e, err := factory(caps, Format{W: width, H: height, BT601: bt601}, quality)
		if err != nil {
			v.sendJSON(map[string]any{"type": "error", "message": "The picture cannot be encoded: " + err.Error()})
			v.fail(err)
			return false
		}
		enc, encOut = e, e.Updates()
		made = 0
		// What was on its way through the old encoder is gone with it.
		v.mu.Lock()
		v.acked = submitted
		sent = submitted
		v.mu.Unlock()
		reset = true
		v.sendJSON(map[string]any{"type": "encoder", "name": e.Name(), "quality": quality.Name, "width": width, "height": height})
		v.logf("desktop: %dx%d as %s (%s)", width, height, e.Name(), quality.Name)
		return true
	}

	for {
		// What changed on the viewer's side.
		v.mu.Lock()
		haveEncs := v.haveEncs
		ext := v.encodings[pseudoExtDesktopSize]
		plainSize := v.encodings[pseudoDesktopSize]
		cursor := v.encodings[pseudoCursor]
		fence := v.encodings[pseudoFence]
		extMouse := v.encodings[pseudoExtMouse]
		refresh := v.refresh
		v.refresh = false
		wantSize, sizeAsked := v.wantSize, v.sizeAsked
		v.sizeAsked = false
		q := v.quality
		rtt := v.rtt
		inFlight := int(submitted - v.acked)
		credits := v.credits
		continuous := v.continuous && fence
		v.mu.Unlock()

		if haveEncs && !announced {
			announced = true
			var rects []Rect
			if cursor && v.opt.PointerInPicture {
				// A pointer of nothing: the one in the picture is the pointer.
				rects = append(rects, Rect{Enc: pseudoCursor})
			}
			if extMouse {
				rects = append(rects, Rect{Enc: pseudoExtMouse})
				v.mu.Lock()
				v.extMouse = true
				v.mu.Unlock()
			}
			if ext {
				rects = append(rects, sizeRect(true, width, height, 0, 0))
			}
			if len(rects) > 0 {
				v.send(update(rects))
			}
		}
		if sizeAsked && (wantSize[0] != width || wantSize[1] != height) {
			if err := v.src.Resize(wantSize[0], wantSize[1]); err != nil {
				if ext {
					v.send(update([]Rect{sizeRect(true, width, height, 1, 1)}))
				}
			}
			// When it worked, pictures of the new size follow, and say so themselves.
		}
		if refresh && sent == 0 {
			refresh = false // nothing was sent yet, so nothing can have been lost
		}
		if q != quality {
			quality = q
			refresh = true
		}
		if haveEncs && (enc == nil || refresh) {
			if !startEncoder() {
				return
			}
			if last != nil && pending == nil {
				pending = last
			}
		}

		// May the next picture go out?
		can := false
		if enc != nil && pending != nil {
			if continuous {
				window := 2
				if rtt > 0 && quality.FPS > 0 {
					window = 1 + int(math.Ceil(rtt.Seconds()*float64(quality.FPS)))
				}
				window = max(2, min(window, 8))
				can = inFlight < window
			} else {
				can = credits > 0 && inFlight == 0
			}
		}
		wait := time.Duration(-1)
		if can && quality.FPS > 0 {
			if d := time.Second/time.Duration(quality.FPS) - time.Since(lastSub); d > 0 {
				can, wait = false, d
			}
		}
		if can {
			f := pending
			pending = nil
			if f.W != width || f.H != height || f.BT601 != bt601 {
				// The screen has another size now: say so, and start the video afresh.
				width, height, bt601 = f.W, f.H, f.BT601
				if ext || plainSize {
					v.send(update([]Rect{sizeRect(ext, width, height, 0, 0)}))
				}
				if !startEncoder() {
					return
				}
			}
			if !enc.Submit(f) {
				submitted++
			}
			if !continuous {
				v.mu.Lock()
				v.credits = 0
				v.mu.Unlock()
			}
			if f != last {
				refines = 0
			}
			last, lastSub = f, time.Now()
			// When nothing more moves, the same picture is encoded again a
			// couple of times: what the limit on a second's weight made rough
			// gets its detail then.
			wait = 150 * time.Millisecond
		} else if wait < 0 && pending == nil && last != nil && refines < 2 && enc != nil && enc.Name() != "jpeg" && inFlight == 0 {
			wait = 150*time.Millisecond - time.Since(lastSub)
			if wait <= 0 {
				pending = last
				refines++
				continue
			}
		}
		if wait >= 0 {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}

		select {
		case <-v.done:
			return
		case <-v.src.Done():
			if v.opt.Stopping != nil {
				select {
				case <-v.opt.Stopping:
					return
				default:
				}
			}
			msg := "The screen is no longer there."
			if err := v.src.Err(); err != nil {
				msg = err.Error()
			}
			v.sendJSON(map[string]any{"type": "ended", "message": msg, "locked": errors.Is(v.src.Err(), ErrLocked)})
			return
		case <-w.Wake():
			if w.Closed() {
				continue
			}
			if f := w.Take(); f != nil {
				pending = f
			}
		case <-v.notify:
		case <-timer.C:
		case text := <-clips:
			v.clipboardToViewer(text)
		case rects, ok := <-encOut:
			if !ok {
				err := enc.Err()
				if err == nil {
					err = errors.New("the encoder stopped")
				}
				v.logf("desktop: %s ended: %v", enc.Name(), err)
				if made == 0 {
					deaths++
				} else {
					deaths = 0
				}
				enc.Close()
				enc, encOut = nil, nil
				v.mu.Lock()
				v.refresh = true
				v.mu.Unlock()
				if last != nil {
					pending = last
				}
				continue
			}
			sent++
			made++
			if len(rects) == 0 {
				v.mu.Lock()
				if sent > v.acked && !fence {
					v.acked = sent
				}
				v.mu.Unlock()
				if fence {
					v.sendFence(sent)
				}
				continue
			}
			if reset {
				for i := range rects {
					if rects[i].Enc == encH264 || rects[i].Enc == encVP8 {
						binary.BigEndian.PutUint32(rects[i].Data[4:], videoReset)
					}
				}
				reset = false
			}
			b := update(rects)
			bytesOut += len(b)
			frames++
			v.send(b)
			if fence {
				v.sendFence(sent)
			} else {
				v.mu.Lock()
				v.acked = sent
				v.mu.Unlock()
			}
		case <-stats.C:
			d := time.Since(statAt).Seconds()
			v.mu.Lock()
			r := v.rtt
			v.mu.Unlock()
			v.sendJSON(map[string]any{"type": "stats", "fps": math.Round(float64(frames)/d*10) / 10, "kbps": int(float64(bytesOut) * 8 / 1000 / d), "rttMs": r.Milliseconds()})
			bytesOut, frames, statAt = 0, 0, time.Now()
		}
	}
}

// sendFence asks the viewer to say when it has come this far.
func (v *viewer) sendFence(seq uint32) {
	b := []byte{248, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[4:], fenceRequest|fenceBlockBefore)
	binary.BigEndian.PutUint32(b[9:], seq)
	v.mu.Lock()
	v.fenceSent[seq] = time.Now()
	v.mu.Unlock()
	v.send(b)
}
