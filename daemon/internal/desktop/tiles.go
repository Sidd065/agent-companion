package desktop

import (
	"bytes"
	"image"
	"image/jpeg"
	"sync"
)

// Pictures as JPEG, made here: the encoder that is always there. It needs no
// program on the computer and no video decoder in the viewer, and every RFB
// client understands what it makes (the Tight encoding's JPEG rectangles).
// Only what changed since the picture before is sent: a desktop mostly stands
// still, and then this is all that is needed. Where a lot moves it is slow
// and heavy on the line next to video, which is why it comes last.

// Rect is a piece of the screen as it goes to a viewer.
type Rect struct {
	X, Y, W, H int
	Enc        int32
	Data       []byte
}

// Encoder turns pictures into what a viewer is sent.
type Encoder interface {
	// Name says what it is, for the viewer's information and the log.
	Name() string
	// Submit hands over the next picture. One that was handed over before
	// and not started on yet is dropped for it; replaced says so.
	Submit(f *Frame) (replaced bool)
	// Updates delivers what became of each picture, in order: the rectangles
	// to send, none when nothing changed. Closed when the encoder ends.
	Updates() <-chan []Rect
	Err() error
	Close()
}

const tileSize = 64

// The picture holds colours in the 16..235 range that video uses, in BT.709
// or BT.601. JPEG holds BT.601 colours in the full range. These are the
// factors from each to JPEG's, in 1/65536ths.
var toJPEG709, toJPEG601 = jpegFactors(0.2126, 0.0722), jpegFactors(0.299, 0.114)

func jpegFactors(kr, kb float64) (m [3][4]int32) {
	// From the 16..235 planes to RGB.
	const ky, kc = 255.0 / 219.0, 255.0 / 224.0
	kg := 1 - kr - kb
	rgb := [3][3]float64{ // columns: Y-16, Cb-128, Cr-128
		{ky, 0, 2 * (1 - kr) * kc},
		{ky, -2 * (1 - kb) * kb / kg * kc, -2 * (1 - kr) * kr / kg * kc},
		{ky, 2 * (1 - kb) * kc, 0},
	}
	// From RGB to BT.601 full range.
	out := [3][3]float64{
		{0.299, 0.587, 0.114},
		{-0.168736, -0.331264, 0.5},
		{0.5, -0.418688, -0.081312},
	}
	for i := 0; i < 3; i++ {
		var row [3]float64
		for j := 0; j < 3; j++ {
			for k := 0; k < 3; k++ {
				row[j] += out[i][k] * rgb[k][j]
			}
		}
		off := -16*row[0] - 128*row[1] - 128*row[2]
		if i > 0 {
			off += 128
		}
		m[i] = [4]int32{int32(row[0]*65536 + 0.5), int32(row[1]*65536 + 0.5*sign(row[1])), int32(row[2]*65536 + 0.5*sign(row[2])), int32(off*65536 + 0.5*sign(off))}
	}
	return m
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func clamp8(v int32) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// jpegOf makes a JPEG of one rectangle of a picture. x, y, w and h are even.
func jpegOf(f *Frame, x, y, w, h, quality int, buf *bytes.Buffer) error {
	ys, cbs, crs, l := f.Planes()
	cw, ch := w/2, h/2
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	m := &toJPEG709
	if f.BT601 {
		m = &toJPEG601
	}
	my, mcb, mcr := m[0], m[1], m[2]
	for r := 0; r < h; r++ {
		src := ys[(y+r)*l.YStride+x : (y+r)*l.YStride+x+w]
		cb := cbs[((y+r)/2)*l.CStride+x/2 : ((y+r)/2)*l.CStride+x/2+cw]
		cr := crs[((y+r)/2)*l.CStride+x/2 : ((y+r)/2)*l.CStride+x/2+cw]
		dst := img.Y[r*img.YStride : r*img.YStride+w]
		for i := 0; i < w; i++ {
			c := i >> 1
			dst[i] = clamp8((my[0]*int32(src[i]) + my[1]*int32(cb[c]) + my[2]*int32(cr[c]) + my[3]) >> 16)
		}
	}
	for r := 0; r < ch; r++ {
		src := ys[(y+2*r)*l.YStride+x : (y+2*r)*l.YStride+x+w]
		cb := cbs[(y/2+r)*l.CStride+x/2 : (y/2+r)*l.CStride+x/2+cw]
		cr := crs[(y/2+r)*l.CStride+x/2 : (y/2+r)*l.CStride+x/2+cw]
		dcb := img.Cb[r*img.CStride : r*img.CStride+cw]
		dcr := img.Cr[r*img.CStride : r*img.CStride+cw]
		for i := 0; i < cw; i++ {
			yy, b, c := int32(src[2*i]), int32(cb[i]), int32(cr[i])
			dcb[i] = clamp8((mcb[0]*yy + mcb[1]*b + mcb[2]*c + mcb[3]) >> 16)
			dcr[i] = clamp8((mcr[0]*yy + mcr[1]*b + mcr[2]*c + mcr[3]) >> 16)
		}
	}
	buf.Reset()
	return jpeg.Encode(buf, img, &jpeg.Options{Quality: quality})
}

// tightJPEG wraps a JPEG as the payload of a Tight rectangle.
func tightJPEG(j []byte) []byte {
	out := make([]byte, 0, len(j)+4)
	out = append(out, 0x90) // JPEG, no zlib stream reset
	n := len(j)
	// The length in up to three bytes, seven bits each, low bits first.
	out = append(out, byte(n&0x7f))
	if n > 0x7f {
		out[len(out)-1] |= 0x80
		out = append(out, byte(n>>7&0x7f))
		if n > 0x3fff {
			out[len(out)-1] |= 0x80
			out = append(out, byte(n>>14))
		}
	}
	return append(out, j...)
}

// changed lists the rectangles in which two pictures of the same size differ,
// as whole tiles, joined where they touch.
func changed(a, b *Frame) []image.Rectangle {
	w, h := b.W, b.H
	if a == nil || a.W != w || a.H != h {
		return []image.Rectangle{image.Rect(0, 0, w, h)}
	}
	ay, acb, acr, l := a.Planes()
	by, bcb, bcr, _ := b.Planes()
	cols, rows := (w+tileSize-1)/tileSize, (h+tileSize-1)/tileSize
	dirty := make([]bool, cols*rows)
	any := false
	for ty := 0; ty < rows; ty++ {
		y0, y1 := ty*tileSize, min((ty+1)*tileSize, h)
		for tx := 0; tx < cols; tx++ {
			x0, x1 := tx*tileSize, min((tx+1)*tileSize, w)
			d := false
			for y := y0; y < y1 && !d; y++ {
				if !bytes.Equal(ay[y*l.YStride+x0:y*l.YStride+x1], by[y*l.YStride+x0:y*l.YStride+x1]) {
					d = true
				}
			}
			for y := y0 / 2; y < (y1+1)/2 && !d; y++ {
				o0, o1 := y*l.CStride+x0/2, y*l.CStride+(x1+1)/2
				if !bytes.Equal(acb[o0:o1], bcb[o0:o1]) || !bytes.Equal(acr[o0:o1], bcr[o0:o1]) {
					d = true
				}
			}
			if d {
				dirty[ty*cols+tx] = true
				any = true
			}
		}
	}
	if !any {
		return nil
	}
	// Runs of dirty tiles in a row, then rows with the same run joined downwards.
	var out []image.Rectangle
	type run struct{ x0, x1, y0 int }
	var open []run
	flush := func(r run, y1 int) {
		out = append(out, image.Rect(r.x0*tileSize, r.y0*tileSize, min(r.x1*tileSize, w), min(y1*tileSize, h)))
	}
	for ty := 0; ty <= rows; ty++ {
		var here []run
		if ty < rows {
			for tx := 0; tx < cols; {
				if !dirty[ty*cols+tx] {
					tx++
					continue
				}
				x0 := tx
				for tx < cols && dirty[ty*cols+tx] {
					tx++
				}
				here = append(here, run{x0, tx, ty})
			}
		}
		var next []run
		for _, o := range open {
			kept := false
			for i, r := range here {
				if r.x0 == o.x0 && r.x1 == o.x1 {
					next = append(next, o)
					here = append(here[:i], here[i+1:]...)
					kept = true
					break
				}
			}
			if !kept {
				flush(o, ty)
			}
		}
		open = append(next, here...)
	}
	if len(out) > 48 {
		// Too many pieces to be worth their headers: one rectangle around them all.
		u := out[0]
		for _, r := range out[1:] {
			u = u.Union(r)
		}
		return []image.Rectangle{u}
	}
	return out
}

// jpegEncoder is the Encoder that makes JPEG tiles.
type jpegEncoder struct {
	quality int

	mu   sync.Mutex
	next *Frame
	wake chan struct{}

	out  chan []Rect
	done chan struct{}
	once sync.Once
}

// NewJPEGEncoder makes the encoder that is always available. quality is 1 to 100.
func NewJPEGEncoder(quality int) Encoder {
	e := &jpegEncoder{quality: quality, wake: make(chan struct{}, 1), out: make(chan []Rect, 4), done: make(chan struct{})}
	go e.run()
	return e
}

func (e *jpegEncoder) Name() string { return "jpeg" }

func (e *jpegEncoder) Err() error { return nil }

func (e *jpegEncoder) Updates() <-chan []Rect { return e.out }

func (e *jpegEncoder) Close() { e.once.Do(func() { close(e.done) }) }

func (e *jpegEncoder) Submit(f *Frame) bool {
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

func (e *jpegEncoder) run() {
	defer close(e.out)
	var prev *Frame
	var buf bytes.Buffer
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
		var rects []Rect
		for _, r := range changed(prev, f) {
			// Tight rectangles are at most 2048 wide; JPEG wants even sizes
			// here, because the colour planes are half as large.
			for x := r.Min.X; x < r.Max.X; x += 2048 {
				x0, x1 := x&^1, min(x+2048, r.Max.X)
				y0, y1 := r.Min.Y&^1, r.Max.Y
				w, h := x1-x0, y1-y0
				ew, eh := (w+1)&^1, (h+1)&^1
				if x0+ew > f.W+f.W%2 || y0+eh > f.H+f.H%2 {
					continue
				}
				if err := jpegOf(padded(f), x0, y0, ew, eh, e.quality, &buf); err != nil {
					continue
				}
				rects = append(rects, Rect{X: x0, Y: y0, W: min(ew, f.W-x0), H: min(eh, f.H-y0), Enc: encTight, Data: tightJPEG(cropJPEG(buf.Bytes()))})
			}
		}
		prev = f
		select {
		case e.out <- rects:
		case <-e.done:
			return
		}
	}
}

// padded returns the picture itself: its layout already has room for an even
// number of columns and rows (see LayoutOf), which is what jpegOf reads when
// the size is odd.
func padded(f *Frame) *Frame { return f }

// cropJPEG returns a copy of the encoder's buffer: the buffer is reused.
func cropJPEG(b []byte) []byte { return append([]byte(nil), b...) }
