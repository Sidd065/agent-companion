package desktop

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// nals splits an Annex B stream into its units.
func nals(b []byte) [][]byte {
	var out [][]byte
	for {
		i := bytes.Index(b, startCode)
		if i < 0 {
			return out
		}
		b = b[i+4:]
		j := bytes.Index(b, startCode)
		if j < 0 {
			return append(out, b)
		}
		out = append(out, b[:j])
		b = b[j:]
	}
}

func video(t *testing.T, codec string, w, h, n int) (pictures [][]byte, took []time.Duration) {
	t.Helper()
	// VP8 cannot say which colour system it holds and is taken to hold the older one.
	bt601 := codec == "vp8"
	e, err := newGstEncoder(codec, Format{W: w, H: h, BT601: bt601}, Qualities["balanced"])
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	src := &FakeSource{w: w, h: h, down: map[int]bool{}, BT601: bt601}
	for i := 0; i < n; i++ {
		src.px, src.py = float64(40+i*7), float64(h/2)
		_, _, data := src.paint()
		at := time.Now()
		if e.Submit(&Frame{W: w, H: h, Data: data, BT601: bt601, Seq: uint64(i + 1)}) {
			t.Fatal("a picture was dropped although the one before had come back")
		}
		select {
		case rects, ok := <-e.Updates():
			if !ok {
				t.Fatalf("the encoder ended: %v", e.Err())
			}
			if len(rects) != 1 || rects[0].W != w || rects[0].H != h || rects[0].X != 0 || rects[0].Y != 0 {
				t.Fatalf("picture %d came back as %d rectangles", i, len(rects))
			}
			d := rects[0].Data
			if int(binary.BigEndian.Uint32(d)) != len(d)-8 || binary.BigEndian.Uint32(d[4:]) != 0 {
				t.Fatalf("picture %d: header %v for %d bytes", i, d[:8], len(d)-8)
			}
			pictures = append(pictures, d[8:])
			took = append(took, time.Since(at))
		case <-time.After(10 * time.Second):
			t.Fatalf("picture %d did not come back (the encoder keeps it?): %v", i, e.Err())
		}
	}
	return pictures, took
}

// decoded has another program (ffmpeg) decode the video and returns the last picture as RGB.
func decoded(t *testing.T, format string, stream []byte, w, h int) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed: nothing to decode the video with")
	}
	in := filepath.Join(t.TempDir(), "in."+format)
	if err := os.WriteFile(in, stream, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", format, "-i", in, "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1").Output()
	if err != nil {
		t.Fatalf("ffmpeg could not decode what the encoder made: %v", err)
	}
	if len(out) < w*h*3 || len(out)%(w*h*3) != 0 {
		t.Fatalf("decoded %d bytes, not a number of %dx%d pictures", len(out), w, h)
	}
	return out[len(out)-w*h*3:]
}

func rgbNear(img []byte, w, x, y int, want [3]byte, tol int) bool {
	p := img[(y*w+x)*3:]
	for i := 0; i < 3; i++ {
		d := int(p[i]) - int(want[i])
		if d < -tol || d > tol {
			return false
		}
	}
	return true
}

func TestH264_EveryPictureComesBackAtOnce_AsOneSlice_InTheRightColours(t *testing.T) {
	if !CanH264() {
		t.Skip("GStreamer with x264enc is not installed")
	}
	const w, h, n = 640, 480, 12
	pictures, took := video(t, "h264", w, h, n)
	var stream []byte
	for i, p := range pictures {
		kinds := map[byte]int{}
		for _, u := range nals(p) {
			kinds[u[0]&0x1f]++
		}
		if kinds[1]+kinds[5] != 1 {
			t.Errorf("picture %d has %d slices: the browsers' decoder is given a picture as one", i, kinds[1]+kinds[5])
		}
		if i == 0 && (kinds[7] != 1 || kinds[8] != 1 || kinds[5] != 1) {
			t.Errorf("the first picture must be a key picture with its parameters: %v", kinds)
		}
		for k := range kinds {
			if !keepNAL(k) {
				t.Errorf("picture %d has a unit of kind %d", i, k)
			}
		}
		stream = append(stream, p...)
	}
	// A picture that only moves the pointer is small.
	if len(pictures[n-1]) > len(pictures[0])/3 {
		t.Errorf("the last picture has %d bytes, the first %d", len(pictures[n-1]), len(pictures[0]))
	}
	var worst time.Duration
	for _, d := range took[1:] {
		worst = max(worst, d)
	}
	if worst > 250*time.Millisecond {
		t.Errorf("a picture took %v to come back: %v", worst, took)
	}
	img := decoded(t, "h264", stream, w, h)
	for _, c := range []struct {
		x, y int
		want [3]byte
	}{{100, 100, FakeRed}, {540, 100, FakeGreen}, {100, 400, FakeBlue}, {540, 400, FakeYellow}, {40 + (n-1)*7, h / 2, fakeWhite}} {
		if !rgbNear(img, w, c.x, c.y, c.want, 14) {
			p := img[(c.y*w+c.x)*3:]
			t.Errorf("at %d,%d the decoded picture has %v, want about %v", c.x, c.y, p[:3], c.want)
		}
	}
}

func TestVP8_EveryPictureComesBackAtOnce_InTheRightColours(t *testing.T) {
	if !CanVP8() {
		t.Skip("GStreamer with vp8enc is not installed")
	}
	const w, h, n = 640, 480, 12
	pictures, took := video(t, "vp8", w, h, n)
	if pictures[0][0]&1 != 0 {
		t.Errorf("the first picture is not a key picture")
	}
	for i, p := range pictures[1:] {
		if p[0]&1 == 0 {
			t.Errorf("picture %d is a key picture: only the first should be", i+1)
		}
	}
	var worst time.Duration
	for _, d := range took[1:] {
		worst = max(worst, d)
	}
	if worst > 250*time.Millisecond {
		t.Errorf("a picture took %v to come back: %v", worst, took)
	}
	// As an IVF file, which is VP8 pictures behind their lengths.
	ivf := []byte("DKIF")
	ivf = binary.LittleEndian.AppendUint16(ivf, 0)
	ivf = binary.LittleEndian.AppendUint16(ivf, 32)
	ivf = append(ivf, "VP80"...)
	ivf = binary.LittleEndian.AppendUint16(ivf, w)
	ivf = binary.LittleEndian.AppendUint16(ivf, h)
	ivf = binary.LittleEndian.AppendUint32(ivf, 30)
	ivf = binary.LittleEndian.AppendUint32(ivf, 1)
	ivf = binary.LittleEndian.AppendUint32(ivf, uint32(len(pictures)))
	ivf = binary.LittleEndian.AppendUint32(ivf, 0)
	for i, p := range pictures {
		ivf = binary.LittleEndian.AppendUint32(ivf, uint32(len(p)))
		ivf = binary.LittleEndian.AppendUint64(ivf, uint64(i))
		ivf = append(ivf, p...)
	}
	img := decoded(t, "ivf", ivf, w, h)
	for _, c := range []struct {
		x, y int
		want [3]byte
	}{{100, 100, FakeRed}, {540, 100, FakeGreen}, {100, 400, FakeBlue}, {540, 400, FakeYellow}, {40 + (n-1)*7, h / 2, fakeWhite}} {
		if !rgbNear(img, w, c.x, c.y, c.want, 16) {
			p := img[(c.y*w+c.x)*3:]
			t.Errorf("at %d,%d the decoded picture has %v, want about %v", c.x, c.y, p[:3], c.want)
		}
	}
}

func TestRTP_PicturesArePutTogetherFromTheirPackets(t *testing.T) {
	rtp := func(marker bool, payload ...byte) []byte {
		p := []byte{0x80, 96, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0}
		if marker {
			p[1] |= 0x80
		}
		return append(p, payload...)
	}
	a := &h264Assembler{}
	feed := func(pkt []byte) bool {
		payload, marker, ok := rtpPayload(pkt)
		if !ok {
			t.Fatalf("not taken for RTP: %v", pkt)
		}
		a.add(payload)
		return marker
	}
	// Parameters bundled together, a delimiter that is left out, then a key slice in two pieces.
	feed(rtp(false, 24, 0, 2, 0x67, 0xaa, 0, 2, 0x68, 0xbb))
	feed(rtp(false, 0x09, 0xf0))
	feed(rtp(false, 0x7c, 0x85, 1, 2))
	if !feed(rtp(true, 0x7c, 0x45, 3, 4)) {
		t.Fatal("the last packet of a picture was not seen as that")
	}
	want := []byte{0, 0, 0, 1, 0x67, 0xaa, 0, 0, 0, 1, 0x68, 0xbb, 0, 0, 0, 1, 0x65, 1, 2, 3, 4}
	if got := a.take(); !bytes.Equal(got, want) {
		t.Errorf("picture = %v\nwant      %v", got, want)
	}
	if got := a.take(); len(got) != 0 {
		t.Errorf("after a picture was taken, %v is left", got)
	}

	v := &vp8Assembler{}
	v.add([]byte{0x10, 0xd0, 1, 2})             // start of the picture, no more header
	v.add([]byte{0x80, 0x80, 0x81, 0x23, 3, 4}) // with a picture id of two bytes
	v.add([]byte{0x80, 0xe0, 0x11, 0x22, 0x33, 5})
	if got := v.take(); !bytes.Equal(got, []byte{0xd0, 1, 2, 3, 4, 5}) {
		t.Errorf("VP8 picture = %v", got)
	}
}
