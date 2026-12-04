package desktop

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- a connection in memory ----

type memMsg struct {
	bin  bool
	data []byte
}

type memEnd struct {
	in   chan memMsg
	out  chan memMsg
	done chan struct{}
	once *sync.Once
}

func memPair() (server, client *memEnd) {
	a, b := make(chan memMsg, 4096), make(chan memMsg, 4096)
	done, once := make(chan struct{}), &sync.Once{}
	return &memEnd{in: a, out: b, done: done, once: once}, &memEnd{in: b, out: a, done: done, once: once}
}

func (m *memEnd) ReadMessage() (bool, []byte, error) {
	select {
	case msg := <-m.in:
		return msg.bin, msg.data, nil
	case <-m.done:
		// What was sent before the end is still read.
		select {
		case msg := <-m.in:
			return msg.bin, msg.data, nil
		default:
			return false, nil, io.EOF
		}
	}
}

func (m *memEnd) write(bin bool, p []byte) error {
	select {
	case <-m.done:
		return io.ErrClosedPipe
	default:
	}
	select {
	case m.out <- memMsg{bin, append([]byte(nil), p...)}:
		return nil
	case <-m.done:
		return io.ErrClosedPipe
	}
}

func (m *memEnd) WriteBinary(p []byte) error { return m.write(true, p) }
func (m *memEnd) WriteText(p []byte) error   { return m.write(false, p) }
func (m *memEnd) Close() error               { m.once.Do(func() { close(m.done) }); return nil }

// ---- an RFB client, as far as these tests need one ----

type testClient struct {
	t    *testing.T
	conn *memEnd
	buf  []byte

	mu        sync.Mutex
	fb        *image.RGBA
	updates   int
	fences    []uint32 // fences the server sent, by their number
	texts     []map[string]any
	clips     []string
	sizes     [][4]int // w, h, reason, status of every size announcement
	cursors   int
	video     []videoRect
	extMouse  bool
	extClipOK bool // the server knows the clipboard that carries any text
	contOK    bool
	closed    bool
	err       error

	// How the client behaves.
	answerFences bool
	wantClip     bool
	myClip       string
}

type videoRect struct {
	enc   int32
	w, h  int
	flags uint32
	data  []byte
}

func (c *testClient) read(n int) []byte {
	for len(c.buf) < n {
		bin, data, err := c.conn.ReadMessage()
		if err != nil {
			panic(err)
		}
		if !bin {
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			c.mu.Lock()
			c.texts = append(c.texts, m)
			c.mu.Unlock()
			continue
		}
		c.buf = append(c.buf, data...)
	}
	b := c.buf[:n]
	c.buf = c.buf[n:]
	return b
}

func (c *testClient) send(b []byte) { _ = c.conn.WriteBinary(b) }

// connect does the handshake and says what the client can show.
func connect(t *testing.T, conn *memEnd, encodings ...int32) *testClient {
	t.Helper()
	c := &testClient{t: t, conn: conn, answerFences: true, wantClip: true}
	defer func() {
		// A server that ends the connection instead of showing a desktop has said why.
		if r := recover(); r != nil {
			t.Fatalf("no desktop was shown (%v); the server said: %v", r, c.texts)
		}
	}()
	if v := string(c.read(12)); v != "RFB 003.008\n" {
		t.Fatalf("server version %q", v)
	}
	c.send([]byte("RFB 003.008\n"))
	if types := c.read(2); types[0] != 1 || types[1] != 1 {
		t.Fatalf("security types %v: only None is expected", types)
	}
	c.send([]byte{1})
	if r := c.read(4); binary.BigEndian.Uint32(r) != 0 {
		t.Fatalf("security result %v", r)
	}
	c.send([]byte{1}) // shared
	init := c.read(24)
	w, h := int(binary.BigEndian.Uint16(init)), int(binary.BigEndian.Uint16(init[2:]))
	if init[4] != 32 || init[5] != 24 || init[7] != 1 {
		t.Fatalf("pixel format %v", init[4:20])
	}
	c.read(int(binary.BigEndian.Uint32(init[20:])))
	c.fb = image.NewRGBA(image.Rect(0, 0, w, h))
	b := []byte{2, 0}
	b = binary.BigEndian.AppendUint16(b, uint16(len(encodings)))
	for _, e := range encodings {
		b = binary.BigEndian.AppendUint32(b, uint32(e))
	}
	c.send(b)
	c.request(false)
	go c.loop()
	return c
}

var allEncodings = []int32{encTight, pseudoDesktopSize, pseudoExtDesktopSize, pseudoFence, pseudoContinuous, pseudoExtClipboard, pseudoCursor, pseudoExtMouse}

func (c *testClient) request(incremental bool) {
	b := []byte{3, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}
	if incremental {
		b[1] = 1
	}
	c.send(b)
}

func (c *testClient) loop() {
	defer func() {
		r := recover()
		c.mu.Lock()
		c.closed = true
		if e, ok := r.(error); ok && !errors.Is(e, io.EOF) {
			c.err = e
		} else if r != nil && !ok {
			c.err = fmt.Errorf("%v", r)
		}
		c.mu.Unlock()
	}()
	for {
		switch kind := c.read(1)[0]; kind {
		case 0:
			h := c.read(3)
			n := int(binary.BigEndian.Uint16(h[1:]))
			for i := 0; i < n; i++ {
				c.rect()
			}
			c.mu.Lock()
			c.updates++
			cont := c.contOK
			c.mu.Unlock()
			if !cont {
				c.request(true)
			}
		case 3:
			h := c.read(7)
			n := int32(binary.BigEndian.Uint32(h[3:]))
			if n >= 0 {
				text := latin1(c.read(int(n)))
				c.mu.Lock()
				c.clips = append(c.clips, text)
				c.mu.Unlock()
				continue
			}
			c.extClip(c.read(int(-n)))
		case 150:
			c.mu.Lock()
			c.contOK = true
			w, hh := c.fb.Bounds().Dx(), c.fb.Bounds().Dy()
			c.mu.Unlock()
			b := []byte{150, 1, 0, 0, 0, 0}
			b = binary.BigEndian.AppendUint16(b, uint16(w))
			b = binary.BigEndian.AppendUint16(b, uint16(hh))
			c.send(b)
		case 248:
			h := c.read(8)
			flags := binary.BigEndian.Uint32(h[3:])
			payload := append([]byte(nil), c.read(int(h[7]))...)
			if flags&fenceRequest == 0 {
				panic(errors.New("a fence that is not a request"))
			}
			c.mu.Lock()
			if len(payload) == 4 {
				c.fences = append(c.fences, binary.BigEndian.Uint32(payload))
			}
			answer := c.answerFences
			c.mu.Unlock()
			if answer {
				c.answerFence(payload)
			}
		default:
			panic(fmt.Errorf("unexpected server message %d", kind))
		}
	}
}

func (c *testClient) answerFence(payload []byte) {
	b := []byte{248, 0, 0, 0, 0, 0, 0, fenceBlockBefore, byte(len(payload))}
	c.send(append(b, payload...))
}

func (c *testClient) rect() {
	h := c.read(12)
	x, y := int(binary.BigEndian.Uint16(h)), int(binary.BigEndian.Uint16(h[2:]))
	w, hh := int(binary.BigEndian.Uint16(h[4:])), int(binary.BigEndian.Uint16(h[6:]))
	switch enc := int32(binary.BigEndian.Uint32(h[8:])); enc {
	case encTight:
		if ctl := c.read(1)[0]; ctl != 0x90 {
			panic(fmt.Errorf("tight rectangle of kind %#x: only JPEG is expected", ctl))
		}
		n := int(c.read(1)[0])
		if n&0x80 != 0 {
			n = n&0x7f | int(c.read(1)[0])<<7
			if n&0x4000 != 0 {
				n = n&0x3fff | int(c.read(1)[0])<<14
			}
		}
		img, err := jpeg.Decode(bytes.NewReader(c.read(n)))
		if err != nil {
			panic(err)
		}
		c.mu.Lock()
		draw.Draw(c.fb, image.Rect(x, y, x+w, y+hh), img, image.Point{}, draw.Src)
		c.mu.Unlock()
	case 0: // raw pixels: blue, green, red and a spare byte each
		px := c.read(w * hh * 4)
		c.mu.Lock()
		for i := 0; i < w*hh; i++ {
			c.fb.SetRGBA(x+i%w, y+i/w, color.RGBA{R: px[i*4+2], G: px[i*4+1], B: px[i*4], A: 255})
		}
		c.mu.Unlock()
	case encH264, encVP8:
		vh := c.read(8)
		data := append([]byte(nil), c.read(int(binary.BigEndian.Uint32(vh)))...)
		c.mu.Lock()
		c.video = append(c.video, videoRect{enc: enc, w: w, h: hh, flags: binary.BigEndian.Uint32(vh[4:]), data: data})
		c.mu.Unlock()
	case pseudoDesktopSize, pseudoExtDesktopSize:
		if enc == pseudoExtDesktopSize {
			n := int(c.read(4)[0])
			c.read(16 * n)
		}
		c.mu.Lock()
		if enc == pseudoDesktopSize {
			c.sizes = append(c.sizes, [4]int{w, hh, 0, 0})
		} else {
			c.sizes = append(c.sizes, [4]int{w, hh, x, y})
		}
		if enc == pseudoDesktopSize || y == 0 {
			c.fb = image.NewRGBA(image.Rect(0, 0, w, hh))
		}
		c.mu.Unlock()
	case pseudoCursor:
		c.read(w*hh*4 + (w+7)/8*hh)
		c.mu.Lock()
		c.cursors++
		c.mu.Unlock()
	case pseudoExtMouse:
		c.mu.Lock()
		c.extMouse = true
		c.mu.Unlock()
	default:
		panic(fmt.Errorf("rectangle with encoding %d", enc))
	}
}

func (c *testClient) extClip(body []byte) {
	flags := binary.BigEndian.Uint32(body)
	switch {
	case flags&clipCaps != 0:
		c.mu.Lock()
		c.extClipOK = true
		c.mu.Unlock()
	case flags&clipNotify != 0:
		c.mu.Lock()
		want := c.wantClip
		c.mu.Unlock()
		if want && flags&clipText != 0 {
			c.send(binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0, 0xff, 0xff, 0xff, 0xfc}, clipRequest|clipText))
		}
	case flags&clipRequest != 0:
		c.mu.Lock()
		text := c.myClip
		c.mu.Unlock()
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		t := append([]byte(text), 0)
		_ = binary.Write(zw, binary.BigEndian, uint32(len(t)))
		_, _ = zw.Write(t)
		_ = zw.Close()
		b := []byte{6, 0, 0, 0, 0, 0, 0, 0}
		b = binary.BigEndian.AppendUint32(b, clipProvide|clipText)
		b = append(b, z.Bytes()...)
		binary.BigEndian.PutUint32(b[4:], uint32(-int32(len(b)-8)))
		c.send(b)
	case flags&clipProvide != 0:
		zr, err := zlib.NewReader(bytes.NewReader(body[4:]))
		if err != nil {
			panic(err)
		}
		raw, _ := io.ReadAll(zr)
		n := int(binary.BigEndian.Uint32(raw))
		c.mu.Lock()
		c.clips = append(c.clips, string(bytes.TrimRight(raw[4:4+n], "\x00")))
		c.mu.Unlock()
	}
}

// copyText is the client's user copying something: the server is told that there is text.
func (c *testClient) copyText(text string) {
	c.mu.Lock()
	c.myClip = text
	c.mu.Unlock()
	c.send(binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0, 0xff, 0xff, 0xff, 0xfc}, clipNotify|clipText))
}

func (c *testClient) pointer(mask, x, y int) {
	b := []byte{5, byte(mask & 0x7f)}
	c.mu.Lock()
	ext := c.extMouse
	c.mu.Unlock()
	if ext && mask > 0x7f {
		b[1] |= 0x80
	}
	b = binary.BigEndian.AppendUint16(b, uint16(x))
	b = binary.BigEndian.AppendUint16(b, uint16(y))
	if b[1]&0x80 != 0 {
		b = append(b, byte(mask>>7))
	}
	c.send(b)
}

func (c *testClient) key(keysym uint32, down bool) {
	b := []byte{4, 0, 0, 0}
	if down {
		b[1] = 1
	}
	c.send(binary.BigEndian.AppendUint32(b, keysym))
}

func (c *testClient) at(x, y int) color.RGBA {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fb.RGBAAt(x, y)
}

func near(a color.RGBA, b [3]byte, tol int) bool {
	d := func(x, y byte) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b[0]) <= tol && d(a.G, b[1]) <= tol && d(a.B, b[2]) <= tol
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// serve starts a server for a fake screen and returns the client's end.
func serve(t *testing.T, w, h int, opt Options) (*FakeSource, *memEnd, chan error) {
	t.Helper()
	src := NewFakeSource(w, h, "")
	t.Cleanup(src.Close)
	s, c := memPair()
	done := make(chan error, 1)
	go func() { done <- Serve(s, src, opt) }()
	t.Cleanup(func() { _ = c.Close() })
	return src, c, done
}

func hasEvent(src *FakeSource, pred func(FakeEvent) bool) bool {
	for _, e := range src.Events() {
		if pred(e) {
			return true
		}
	}
	return false
}

// ---- the tests ----

func TestViewer_SeesTheScreen_AndWhatItDoesReachesTheDesktop(t *testing.T) {
	src, conn, _ := serve(t, 640, 480, Options{PointerInPicture: true})
	c := connect(t, conn, allEncodings...)

	// The four quarters, in their colours.
	waitFor(t, "the picture", func() bool {
		return near(c.at(100, 100), FakeRed, 12) && near(c.at(540, 100), FakeGreen, 12) && near(c.at(100, 400), FakeBlue, 12) && near(c.at(540, 400), FakeYellow, 12)
	})
	// The pictures show the pointer, so the viewer is told to draw none; and it may use every button.
	waitFor(t, "the empty pointer and the extra buttons", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.cursors == 1 && c.extMouse
	})

	// The pointer goes where the viewer puts it, and the picture shows it there.
	c.pointer(0, 200, 150)
	waitFor(t, "the pointer in the picture", func() bool { return near(c.at(200, 150), fakeWhite, 12) })
	if !near(c.at(100, 100), FakeRed, 12) {
		t.Errorf("the rest of the picture changed: %v", c.at(100, 100))
	}
	c.pointer(1, 200, 150)
	waitFor(t, "the pressed button in the picture", func() bool { return near(c.at(200, 150), fakeBlack, 12) })
	c.pointer(0, 200, 150)
	waitFor(t, "the released button in the picture", func() bool { return near(c.at(200, 150), fakeWhite, 12) })

	// Right button, middle button, the two extra ones, the wheel in its four directions.
	c.pointer(4, 10, 20)
	c.pointer(0, 10, 20)
	c.pointer(2, 10, 20)
	c.pointer(0, 10, 20)
	c.pointer(1<<7, 10, 20)
	c.pointer(0, 10, 20)
	c.pointer(1<<8, 10, 20)
	c.pointer(0, 10, 20)
	for _, bit := range []int{3, 4, 5, 6} {
		c.pointer(1<<bit, 10, 20)
		c.pointer(0, 10, 20)
	}
	// Keys by what they mean: a letter, a letter of another script, Return.
	for _, k := range []uint32{'a', 0x01000416, 0xff0d} {
		c.key(k, true)
		c.key(k, false)
	}
	// A finger's scrolling, which RFB has no message for.
	_ = conn.WriteText([]byte(`{"type":"scroll","dx":0,"dy":37.5}`))

	waitFor(t, "everything to arrive", func() bool {
		return hasEvent(src, func(e FakeEvent) bool { return e.Kind == "scroll" && e.Y == 37.5 })
	})
	var got []string
	for _, e := range src.Events() {
		switch e.Kind {
		case "button":
			got = append(got, fmt.Sprintf("button %d %v", e.Button, e.Down))
		case "steps":
			got = append(got, fmt.Sprintf("steps %v %v", e.X, e.Y))
		case "key":
			got = append(got, fmt.Sprintf("key %#x %v", e.Keysym, e.Down))
		case "scroll":
			got = append(got, fmt.Sprintf("scroll %v %v", e.X, e.Y))
		}
	}
	want := []string{
		"button 1 true", "button 1 false",
		"button 3 true", "button 3 false", "button 2 true", "button 2 false",
		"button 8 true", "button 8 false", "button 9 true", "button 9 false",
		"steps 0 -1", "steps 0 1", "steps -1 0", "steps 1 0",
		"key 0x61 true", "key 0x61 false", "key 0x1000416 true", "key 0x1000416 false", "key 0xff0d true", "key 0xff0d false",
		"scroll 0 37.5",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the desktop was told\n  %v\nwant\n  %v", got, want)
	}
	if !hasEvent(src, func(e FakeEvent) bool { return e.Kind == "move" && e.X == 200 && e.Y == 150 }) {
		t.Errorf("the pointer was not moved to 200,150: %v", src.Events())
	}
	// A key shows in the picture: the square for Return is the third in the row.
	waitFor(t, "the keys in the picture", func() bool {
		ok := near(c.at(8+2*14+5, 480-15), fakeCyan, 30)
		if !ok && testing.Verbose() {
			t.Logf("at the third key: %v, at the first: %v", c.at(8+2*14+5, 480-15), c.at(8+5, 480-15))
		}
		return ok
	})
}

func TestViewer_OnlyWhatChangedIsSent(t *testing.T) {
	_, conn, _ := serve(t, 640, 480, Options{})
	var sizes []int
	var mu sync.Mutex
	// Count the bytes of every picture message by watching the connection.
	tap := &memEnd{in: make(chan memMsg, 4096), out: conn.out, done: conn.done, once: conn.once}
	go func() {
		for {
			bin, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if bin && len(data) > 0 && data[0] == 0 {
				mu.Lock()
				sizes = append(sizes, len(data))
				mu.Unlock()
			}
			tap.in <- memMsg{bin, data}
		}
	}()
	c := connect(t, tap, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(100, 100), FakeRed, 12) })
	time.Sleep(600 * time.Millisecond) // the bar at the top moves on twice
	mu.Lock()
	defer mu.Unlock()
	// Among the messages is one with the whole screen. What follows it is a strip of the bar: a small part of it.
	whole := 0
	for i, n := range sizes {
		if n > sizes[whole] {
			whole = i
		}
	}
	if sizes[whole] < 2000 || len(sizes) < whole+3 {
		t.Fatalf("pictures: %v", sizes)
	}
	for _, n := range sizes[whole+1:] {
		if n*4 > sizes[whole] {
			t.Errorf("a picture of %d bytes after the whole screen in %d: more than the part that changed was sent (%v)", n, sizes[whole], sizes)
			break
		}
	}
}

func TestViewer_Clipboard_BothWays_InAnyScript(t *testing.T) {
	src, conn, _ := serve(t, 320, 240, Options{})
	c := connect(t, conn, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })

	// Copied by the viewer: on the desktop's clipboard.
	c.copyText("नमस्ते — two\nlines")
	waitFor(t, "the viewer's text on the desktop", func() bool {
		return hasEvent(src, func(e FakeEvent) bool { return e.Kind == "clipboard" && e.Text == "नमस्ते — two\nlines" })
	})
	// Copied on the desktop: the viewer has it, with what is not Latin-1 intact.
	c.key(FakeCopyKey, true)
	c.key(FakeCopyKey, false)
	waitFor(t, "the desktop's text at the viewer", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.clips) == 1
	})
	if got := c.clips[0]; got != "copied on the test screen (1) — ünïcödé ✓" {
		t.Errorf("the viewer got %q", got)
	}
	// What the viewer put there is not sent back to it.
	time.Sleep(100 * time.Millisecond)
	if n := len(c.clips); n != 1 {
		t.Errorf("clipboard messages to the viewer: %v", c.clips)
	}
}

func TestViewer_Clipboard_ForAClientThatOnlyKnowsTheOldWay(t *testing.T) {
	src, conn, _ := serve(t, 320, 240, Options{})
	c := connect(t, conn, encTight)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })
	text := toLatin1("grüße")
	c.send(append(binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0}, uint32(len(text))), text...))
	waitFor(t, "the text on the desktop", func() bool {
		return hasEvent(src, func(e FakeEvent) bool { return e.Kind == "clipboard" && e.Text == "grüße" })
	})
	c.key(FakeCopyKey, true)
	waitFor(t, "the desktop's text", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.clips) == 1
	})
	// Latin-1 is all that way can carry: the rest is marked, not garbled.
	if got := c.clips[0]; got != "copied on the test screen (1) ? ünïcödé ?" {
		t.Errorf("the viewer got %q", got)
	}
}

func TestViewer_AsksForAnotherSizeOfScreen(t *testing.T) {
	src, conn, _ := serve(t, 640, 480, Options{})
	c := connect(t, conn, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(100, 100), FakeRed, 12) })

	b := []byte{251, 0}
	b = binary.BigEndian.AppendUint16(b, 801)
	b = binary.BigEndian.AppendUint16(b, 601)
	b = append(b, 0, 0)
	c.send(b)
	waitFor(t, "the screen to have the new size", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.fb.Bounds().Dx() == 801 && c.fb.Bounds().Dy() == 601
	})
	if !hasEvent(src, func(e FakeEvent) bool { return e.Kind == "resize" && e.W == 801 && e.H == 601 }) {
		t.Errorf("events: %v", src.Events())
	}
	// A picture of the new size, whole, also where the size is odd.
	waitFor(t, "the picture at the new size", func() bool {
		return near(c.at(100, 100), FakeRed, 12) && near(c.at(799, 599), FakeYellow, 14) && near(c.at(10, 590), FakeBlue, 12)
	})

	// A size that cannot be: refused, and said so.
	b = []byte{251, 0}
	b = binary.BigEndian.AppendUint16(b, 10)
	b = binary.BigEndian.AppendUint16(b, 10)
	c.send(append(b, 0, 0))
	waitFor(t, "the refusal", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		last := c.sizes[len(c.sizes)-1]
		return last[2] == 1 && last[3] == 1
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fb.Bounds().Dx() != 801 {
		t.Errorf("the screen is %v after a refused size", c.fb.Bounds())
	}
}

func TestViewer_ThatFallsBehind_IsNotSentMoreThanItCanTake(t *testing.T) {
	src, conn, _ := serve(t, 320, 240, Options{Quality: Quality{Name: "test", FPS: 0, JPEG: 60}})
	c := connect(t, conn, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })
	waitFor(t, "updates without asking", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.contOK
	})

	// The viewer stops saying how far it has come.
	c.mu.Lock()
	c.answerFences = false
	before := c.updates
	c.mu.Unlock()
	for i := 0; i < 40; i++ {
		src.PointerMove(float64(20+i*5), 100)
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	c.mu.Lock()
	held := c.updates - before
	var unanswered []uint32
	if n := len(c.fences); n >= held {
		unanswered = append(unanswered, c.fences[n-held:]...)
	}
	c.mu.Unlock()
	if held > 3 {
		t.Fatalf("%d pictures were sent to a viewer that had not taken in the ones before", held)
	}

	// It catches up: what it gets now is the screen as it is, not the forty steps in between.
	c.mu.Lock()
	c.answerFences = true
	c.mu.Unlock()
	for _, f := range unanswered {
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, f)
		c.answerFence(b)
	}
	waitFor(t, "the pointer where it ended up", func() bool { return near(c.at(20+39*5, 100), fakeWhite, 14) })
	c.mu.Lock()
	total := c.updates - before
	c.mu.Unlock()
	if total > 12 {
		t.Errorf("%d pictures for forty moves of the pointer while the viewer was behind", total)
	}
}

func TestViewer_WithoutTheExtensions_GetsAPictureForEveryRequest(t *testing.T) {
	src, conn, _ := serve(t, 320, 240, Options{Quality: Quality{Name: "test", JPEG: 60}})
	c := connect(t, conn, encTight)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })
	src.PointerMove(160, 120)
	waitFor(t, "the pointer", func() bool { return near(c.at(160, 120), fakeWhite, 14) })
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.fences) != 0 || c.contOK || c.cursors != 0 {
		t.Errorf("the client was sent what it did not ask for: fences %v, continuous %v, cursors %d", c.fences, c.contOK, c.cursors)
	}
}

// A connection that breaks while a key and a button are down: the desktop
// gets them back, or Ctrl would stay pressed for whoever uses it next.
func TestViewer_ThatLeaves_LetsGoOfWhatItHeld(t *testing.T) {
	src, conn, done := serve(t, 320, 240, Options{})
	c := connect(t, conn, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })
	c.key(0xffe3, true) // Ctrl
	c.key('c', true)
	c.key('c', false)
	c.pointer(1, 40, 40)
	waitFor(t, "the key and the button to arrive", func() bool {
		return hasEvent(src, func(e FakeEvent) bool { return e.Kind == "button" && e.Button == ButtonLeft && e.Down })
	})
	_ = conn.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end with the viewer")
	}
	var after []string
	for _, e := range src.Events() {
		switch e.Kind {
		case "key":
			after = append(after, fmt.Sprintf("key %x %v", e.Keysym, e.Down))
		case "button":
			after = append(after, fmt.Sprintf("button %d %v", e.Button, e.Down))
		}
	}
	want := "key ffe3 true, key 63 true, key 63 false, button 1 true, key ffe3 false, button 1 false"
	if got := strings.Join(after, ", "); got != want {
		t.Errorf("what the desktop was told:\n  %s\nwant\n  %s", got, want)
	}
}

func TestViewer_IsToldWhenTheScreenEnds(t *testing.T) {
	src, conn, done := serve(t, 320, 240, Options{})
	c := connect(t, conn, allEncodings...)
	waitFor(t, "the picture", func() bool { return near(c.at(50, 50), FakeRed, 12) })
	src.Close()
	waitFor(t, "word that it ended", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, m := range c.texts {
			if m["type"] == "ended" {
				return true
			}
		}
		return false
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end with the screen")
	}
}

func TestChanged_FindsTheTilesThatDiffer(t *testing.T) {
	mk := func() *Frame {
		l := LayoutOf(300, 200)
		return &Frame{W: 300, H: 200, Data: make([]byte, l.Size)}
	}
	a, b := mk(), mk()
	if r := changed(a, b); r != nil {
		t.Errorf("two equal pictures differ in %v", r)
	}
	if r := changed(nil, b); len(r) != 1 || r[0] != image.Rect(0, 0, 300, 200) {
		t.Errorf("a first picture: %v", r)
	}
	l := LayoutOf(300, 200)
	b.Data[70*l.YStride+70] = 9     // tile 1,1
	b.Data[70*l.YStride+130] = 9    // tile 2,1: joined with it
	b.Data[199*l.YStride+299] = 9   // the last, short tile
	b.Data[l.CbOff+5*l.CStride] = 9 // colour only, tile 0,0
	got := changed(a, b)
	want := []image.Rectangle{image.Rect(0, 0, 64, 64), image.Rect(64, 64, 192, 128), image.Rect(256, 192, 300, 200)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
}

func TestLayout_IsGStreamers(t *testing.T) {
	// 1366x768, the size of many laptop panels: rows of 1368 and 684 bytes.
	if l := LayoutOf(1366, 768); l.YStride != 1368 || l.CStride != 684 || l.Size != 1368*768+2*684*384 {
		t.Errorf("layout of 1366x768: %+v", l)
	}
	if l := LayoutOf(1280, 800); l.Size != 1280*800*3/2 {
		t.Errorf("layout of 1280x800: %+v", l)
	}
	// An odd height: the brightness plane has a row to spare.
	if l := LayoutOf(801, 601); l.YStride != 804 || l.CbOff != 804*602 || l.CH != 301 || l.CW != 401 {
		t.Errorf("layout of 801x601: %+v", l)
	}
}

func TestViewer_ThatCanShowVideo_GetsVideo_AndAFreshStartWhenTheScreenChangesItsSize(t *testing.T) {
	if !CanH264() {
		t.Skip("GStreamer with x264enc is not installed")
	}
	src, conn, _ := serve(t, 640, 480, Options{Encoders: DefaultEncoders})
	c := connect(t, conn, append([]int32{encH264}, allEncodings...)...)
	count := func() int {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.video)
	}
	waitFor(t, "the first picture", func() bool { return count() >= 1 })
	for i := 0; i < 10; i++ {
		src.PointerMove(float64(100+i*10), 100)
		time.Sleep(40 * time.Millisecond)
	}
	waitFor(t, "more pictures", func() bool { return count() >= 5 })
	c.mu.Lock()
	first, later := c.video[0], c.video[1:]
	c.mu.Unlock()
	if first.enc != encH264 || first.w != 640 || first.h != 480 || first.flags != videoReset {
		t.Errorf("the first picture: encoding %d, %dx%d, flags %d", first.enc, first.w, first.h, first.flags)
	}
	if k := nals(first.data); len(k) < 3 || k[0][0]&0x1f != 7 {
		t.Errorf("the first picture does not start with its parameters")
	}
	for i, v := range later {
		if v.flags != 0 {
			t.Errorf("picture %d tells the viewer to start afresh", i+1)
		}
	}

	// Another size: the viewer is told the size, then to start its decoder afresh, with a key picture.
	n := count()
	if err := src.Resize(800, 600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "video of the new size", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.video) > n && c.video[len(c.video)-1].w == 800
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	var fresh *videoRect
	for i := range c.video[n:] {
		if c.video[n+i].w == 800 {
			fresh = &c.video[n+i]
			break
		}
	}
	if fresh.flags != videoReset || fresh.h != 600 {
		t.Errorf("the first picture of the new size: flags %d, height %d", fresh.flags, fresh.h)
	}
	if k := nals(fresh.data); len(k) < 3 || k[0][0]&0x1f != 7 {
		t.Errorf("the first picture of the new size does not start with its parameters")
	}
	if c.fb.Bounds().Dx() != 800 {
		t.Errorf("the viewer was not told the new size: %v", c.sizes)
	}
}
