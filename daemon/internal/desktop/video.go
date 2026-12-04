package desktop

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Pictures as video. The encoding is done by GStreamer in a process of its
// own: raw pictures go in on its standard input, encoded ones come out on its
// standard output, each as RTP packets with their length in front (RFC 4571),
// so that the end of every picture is known the moment it is there.
//
// Why GStreamer and not ffmpeg: it hands back each picture as soon as it is
// encoded (14 ms for 1920x1080 on a laptop of 2017). ffmpeg keeps one picture
// back until the next arrives, whatever it is told, and on a desktop the next
// one may be a long time coming.
//
// H.264 by x264 is what is wanted (every phone and browser decodes it in
// hardware). VP8 is the second choice: its encoder is on every GNOME computer,
// which cannot be said of x264's.

// gstLaunch is the program; a test may point it elsewhere.
var gstLaunch = "gst-launch-1.0"

var (
	gstMu    sync.Mutex
	gstKnown = map[string]bool{}
)

// gstHas reports whether GStreamer is installed with all these elements.
func gstHas(elements ...string) bool {
	gstMu.Lock()
	defer gstMu.Unlock()
	for _, e := range elements {
		ok, seen := gstKnown[e]
		if !seen {
			ok = exec.Command("gst-inspect-1.0", "--exists", e).Run() == nil
			gstKnown[e] = ok
		}
		if !ok {
			return false
		}
	}
	return true
}

// CanH264 and CanVP8 say whether this computer can make that video.
func CanH264() bool {
	return gstHas("fdsrc", "rawvideoparse", "x264enc", "rtph264pay", "rtpstreampay", "fdsink")
}

func CanVP8() bool {
	return gstHas("fdsrc", "rawvideoparse", "vp8enc", "rtpvp8pay", "rtpstreampay", "fdsink")
}

// DefaultEncoders picks the best encoder that the computer has and the viewer
// can show. AGENTC_DESKTOP_ENCODER (h264, vp8, jpeg) forces one, for tests.
func DefaultEncoders(c Caps, f Format, q Quality) (Encoder, error) {
	force := os.Getenv("AGENTC_DESKTOP_ENCODER")
	even := f.W%2 == 0 && f.H%2 == 0 // video halves the colour planes
	if (force == "" || force == "h264") && c.H264 && even && CanH264() {
		if e, err := newGstEncoder("h264", f, q); err == nil {
			return e, nil
		} else if force != "" {
			return nil, err
		}
	}
	if (force == "" || force == "vp8") && c.VP8 && even && CanVP8() {
		if e, err := newGstEncoder("vp8", f, q); err == nil {
			return e, nil
		} else if force != "" {
			return nil, err
		}
	}
	if c.Tight {
		return NewJPEGEncoder(q.JPEG), nil
	}
	return nil, errors.New("the viewer can show neither video nor JPEG pictures")
}

type gstEncoder struct {
	codec string
	enc   int32
	w, h  int
	size  int

	cmd   *exec.Cmd
	stdin io.WriteCloser

	mu   sync.Mutex
	next *Frame
	wake chan struct{}

	out  chan []Rect
	done chan struct{}
	once sync.Once

	errMu  sync.Mutex
	err    error
	stderr tailBuffer
}

// tailBuffer keeps the end of what a program wrote, for an error message.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = t.b[len(t.b)-2000:]
	}
	t.mu.Unlock()
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// encoderArgs is the GStreamer pipeline that encodes pictures of that size.
func encoderArgs(codec string, f Format, q Quality) []string {
	fps := q.FPS
	if fps <= 0 {
		fps = 30
	}
	colours := "bt709"
	if f.BT601 {
		colours = "bt601"
	}
	a := []string{"-q", "fdsrc", "fd=0", "!",
		"rawvideoparse", "format=i420", fmt.Sprintf("width=%d", f.W), fmt.Sprintf("height=%d", f.H), fmt.Sprintf("framerate=%d/1", fps), "colorimetry=" + colours, "!"}
	maxKbps := q.MaxKbps
	if maxKbps <= 0 {
		maxKbps = 8000
	}
	switch codec {
	case "h264":
		crf := q.CRF
		if crf <= 0 {
			crf = 24
		}
		a = append(a, "x264enc", "tune=zerolatency", "speed-preset=superfast",
			// One thread: one slice per picture, which is what a browser's decoder is handed here, and no picture
			// is kept back. 1920x1080 takes about 13 ms this way.
			"threads=1", "sliced-threads=false",
			"aud=false", "byte-stream=true", "bframes=0", "key-int-max=1000000",
			// Constant quality, with a limit on how much a second may weigh: a picture that would be too heavy
			// (a whole new screen) comes rougher first and gets its detail with the next ones.
			"pass=qual", fmt.Sprintf("quantizer=%d", crf), fmt.Sprintf("bitrate=%d", maxKbps), "vbv-buf-capacity=300",
			// (The encoder writes its parameters in front of every key picture itself.)
			"!", "rtph264pay", "config-interval=0", "aggregate-mode=zero-latency", "mtu=60000")
	case "vp8":
		cq := 4 + (q.CRF-16)*2 // 20 → 12, 24 → 20, 29 → 30
		if cq < 4 {
			cq = 4
		}
		if cq > 50 {
			cq = 50
		}
		a = append(a, "vp8enc", "deadline=1", "cpu-used=8", "threads=4", "lag-in-frames=0", "error-resilient=0",
			"end-usage=cq", fmt.Sprintf("cq-level=%d", cq), fmt.Sprintf("target-bitrate=%d", maxKbps*1000),
			"min-quantizer=4", fmt.Sprintf("max-quantizer=%d", min(63, cq+26)), "keyframe-max-dist=1000000", "static-threshold=100",
			"buffer-size=300", "buffer-initial-size=200", "buffer-optimal-size=250",
			"!", "rtpvp8pay", "mtu=60000")
	}
	return append(a, "!", "rtpstreampay", "!", "fdsink", "fd=1", "sync=false")
}

func newGstEncoder(codec string, f Format, q Quality) (Encoder, error) {
	w, h := f.W, f.H
	e := &gstEncoder{codec: codec, w: w, h: h, size: LayoutOf(w, h).Size, wake: make(chan struct{}, 1), out: make(chan []Rect, 8), done: make(chan struct{})}
	e.enc = encH264
	if codec == "vp8" {
		e.enc = encVP8
	}
	e.cmd = exec.Command(gstLaunch, encoderArgs(codec, f, q)...)
	e.cmd.Stderr = &e.stderr
	var err error
	if e.stdin, err = e.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	stdout, err := e.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := e.cmd.Start(); err != nil {
		return nil, fmt.Errorf("gst-launch-1.0 could not be started: %w", err)
	}
	go e.feed()
	go e.collect(stdout)
	return e, nil
}

func (e *gstEncoder) Name() string { return e.codec }

func (e *gstEncoder) Updates() <-chan []Rect { return e.out }

func (e *gstEncoder) Err() error {
	e.errMu.Lock()
	defer e.errMu.Unlock()
	return e.err
}

func (e *gstEncoder) fail(err error) {
	e.errMu.Lock()
	if e.err == nil {
		if msg := e.stderr.String(); msg != "" {
			err = fmt.Errorf("%w: %s", err, lastLine(msg))
		}
		e.err = err
	}
	e.errMu.Unlock()
	e.Close()
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (e *gstEncoder) Close() {
	e.once.Do(func() {
		close(e.done)
		_ = e.stdin.Close()
		if e.cmd.Process != nil {
			_ = e.cmd.Process.Kill()
		}
		go func() { _ = e.cmd.Wait() }()
	})
}

func (e *gstEncoder) Submit(f *Frame) bool {
	e.mu.Lock()
	replaced := e.next != nil
	e.next = f
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
	return replaced
}

// feed writes pictures to the encoder, one at a time.
func (e *gstEncoder) feed() {
	for {
		select {
		case <-e.done:
			return
		case <-e.wake:
		}
		e.mu.Lock()
		f := e.next
		e.next = nil
		e.mu.Unlock()
		if f == nil {
			continue
		}
		if f.W != e.w || f.H != e.h || len(f.Data) < e.size {
			e.fail(fmt.Errorf("a picture of %dx%d for an encoder of %dx%d", f.W, f.H, e.w, e.h))
			return
		}
		if _, err := e.stdin.Write(f.Data[:e.size]); err != nil {
			e.fail(errors.New("the encoder stopped taking pictures"))
			return
		}
	}
}

// collect reads the encoder's output and hands on every finished picture.
func (e *gstEncoder) collect(r io.Reader) {
	defer close(e.out)
	br := bufio.NewReaderSize(r, 256<<10)
	var asm assembler
	if e.codec == "vp8" {
		asm = &vp8Assembler{}
	} else {
		asm = &h264Assembler{}
	}
	head := make([]byte, 2)
	var pkt []byte
	for {
		if _, err := io.ReadFull(br, head); err != nil {
			e.fail(errors.New("the encoder ended"))
			return
		}
		n := int(binary.BigEndian.Uint16(head))
		if cap(pkt) < n {
			pkt = make([]byte, n)
		}
		pkt = pkt[:n]
		if _, err := io.ReadFull(br, pkt); err != nil {
			e.fail(errors.New("the encoder ended"))
			return
		}
		payload, marker, ok := rtpPayload(pkt)
		if !ok {
			continue
		}
		asm.add(payload)
		if !marker {
			continue
		}
		data := asm.take()
		if len(data) == 0 {
			continue
		}
		// As the H.264 encoding of RFB has it: the length, flags, the picture.
		b := make([]byte, 8, 8+len(data))
		binary.BigEndian.PutUint32(b, uint32(len(data)))
		b = append(b, data...)
		select {
		case e.out <- []Rect{{X: 0, Y: 0, W: e.w, H: e.h, Enc: e.enc, Data: b}}:
		case <-e.done:
			return
		}
	}
}

// rtpPayload returns what an RTP packet carries and whether it is the last of its picture.
func rtpPayload(p []byte) (payload []byte, marker, ok bool) {
	if len(p) < 12 || p[0]>>6 != 2 {
		return nil, false, false
	}
	off := 12 + 4*int(p[0]&0x0f)
	if p[0]&0x10 != 0 { // a header extension
		if len(p) < off+4 {
			return nil, false, false
		}
		off += 4 + 4*int(binary.BigEndian.Uint16(p[off+2:]))
	}
	end := len(p)
	if p[0]&0x20 != 0 && end > off { // padding
		end -= int(p[end-1])
	}
	if off > end {
		return nil, false, false
	}
	return p[off:end], p[1]&0x80 != 0, true
}

// assembler puts a picture together from what the RTP packets carry.
type assembler interface {
	add(payload []byte)
	take() []byte
}

// h264Assembler makes an Annex B stream (every unit behind 00 00 00 01) of
// the units the viewers' decoders are given: slices, and the parameter sets
// and notes that go before them.
type h264Assembler struct {
	buf  []byte
	skip bool     // inside a fragmented unit that is left out
	sets [][]byte // the parameter sets of this picture so far: one of each is enough
}

// unit adds one whole unit to the picture.
func (a *h264Assembler) unit(u []byte) {
	kind := u[0] & 0x1f
	if !keepNAL(kind) {
		return
	}
	if kind == 7 || kind == 8 {
		for _, s := range a.sets {
			if string(s) == string(u) {
				return
			}
		}
		a.sets = append(a.sets, append([]byte(nil), u...))
	}
	a.buf = append(append(a.buf, startCode...), u...)
}

var startCode = []byte{0, 0, 0, 1}

func keepNAL(kind byte) bool {
	switch kind {
	case 1, 5, 6, 7, 8: // slice, key slice, note, sequence and picture parameters
		return true
	}
	return false
}

func (a *h264Assembler) add(p []byte) {
	if len(p) < 1 {
		return
	}
	switch kind := p[0] & 0x1f; {
	case kind >= 1 && kind <= 23: // one unit
		a.unit(p)
	case kind == 24: // several units, each behind its length
		p = p[1:]
		for len(p) >= 2 {
			n := int(binary.BigEndian.Uint16(p))
			p = p[2:]
			if n > len(p) || n == 0 {
				return
			}
			a.unit(p[:n])
			p = p[n:]
		}
	case kind == 28: // a piece of a unit
		if len(p) < 2 {
			return
		}
		if p[1]&0x80 != 0 { // its first piece
			a.skip = !keepNAL(p[1] & 0x1f)
			if !a.skip {
				a.buf = append(append(a.buf, startCode...), p[0]&0xe0|p[1]&0x1f)
			}
		}
		if !a.skip {
			a.buf = append(a.buf, p[2:]...)
		}
	}
}

func (a *h264Assembler) take() []byte {
	b := a.buf
	a.buf, a.sets = nil, nil
	a.skip = false
	return b
}

// vp8Assembler joins the pieces of a VP8 picture (RFC 7741).
type vp8Assembler struct{ buf []byte }

func (a *vp8Assembler) add(p []byte) {
	if len(p) < 1 {
		return
	}
	off := 1
	if p[0]&0x80 != 0 { // more of a header
		if len(p) < 2 {
			return
		}
		x := p[1]
		off = 2
		if x&0x80 != 0 { // picture id, one byte or two
			if len(p) <= off {
				return
			}
			if p[off]&0x80 != 0 {
				off++
			}
			off++
		}
		if x&0x40 != 0 {
			off++
		}
		if x&0x30 != 0 {
			off++
		}
	}
	if off > len(p) {
		return
	}
	a.buf = append(a.buf, p[off:]...)
}

func (a *vp8Assembler) take() []byte {
	b := a.buf
	a.buf = nil
	return b
}
