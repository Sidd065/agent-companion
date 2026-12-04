package desktop

import (
	"image"
	"math"
)

// Pictures that come as pixels (an X server's) are turned here into the I420
// that a Frame holds, with the colours the test screen and GStreamer give
// (fromRGB in fake.go is the same formula, one pixel at a time).

// yuvCoef holds the factors of a colour system, times 65536.
type yuvCoef struct{ yr, yg, yb, ur, ug, ub, vr, vg, vb int32 }

var coef709, coef601 = makeCoef(false), makeCoef(true)

func makeCoef(bt601 bool) yuvCoef {
	kr, kb := 0.2126, 0.0722
	if bt601 {
		kr, kb = 0.299, 0.114
	}
	kg := 1 - kr - kb
	f := func(v float64) int32 { return int32(math.Round(v * 65536)) }
	// The range video uses: 16 to 235 for brightness, 16 to 240 for colour.
	ys, cs := 219.0/255, 224.0/255
	return yuvCoef{
		yr: f(ys * kr), yg: f(ys * kg), yb: f(ys * kb),
		ur: f(-cs * kr / (2 * (1 - kb))), ug: f(-cs * kg / (2 * (1 - kb))), ub: f(cs / 2),
		vr: f(cs / 2), vg: f(-cs * kg / (2 * (1 - kr))), vb: f(-cs * kb / (2 * (1 - kr))),
	}
}

func clampByte(v int32) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// evenRect widens a rectangle to even edges, as the colour planes of I420
// need (they hold one sample for every two by two pixels), and cuts it to a
// picture of w×h.
func evenRect(r image.Rectangle, w, h int) image.Rectangle {
	r = image.Rect(r.Min.X&^1, r.Min.Y&^1, (r.Max.X+1)&^1, (r.Max.Y+1)&^1)
	return r.Intersect(image.Rect(0, 0, w, h))
}

// bgrxToI420 writes the pixels of r into dst, an I420 picture of w×h. They
// are read from src, four bytes a pixel (blue, green, red, one more), the
// pixel at x, y at (y-origin.Y)*stride + (x-origin.X)*4. r has even edges
// (evenRect), but for the far edge of a picture of an odd size.
func bgrxToI420(dst []byte, w, h int, src []byte, stride int, origin image.Point, r image.Rectangle, bt601 bool) {
	l := LayoutOf(w, h)
	c := coef709
	if bt601 {
		c = coef601
	}
	luma := func(r, g, b int32) byte { return byte(16 + (c.yr*r+c.yg*g+c.yb*b+32768)>>16) }
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		y2 := y + 1
		if y2 >= h || y2 >= r.Max.Y {
			y2 = y // (a last row of its own stands for two)
		}
		row0 := src[(y-origin.Y)*stride:]
		row1 := src[(y2-origin.Y)*stride:]
		lum0 := dst[y*l.YStride:]
		lum1 := dst[y2*l.YStride:]
		cb := dst[l.CbOff+(y/2)*l.CStride:]
		cr := dst[l.CrOff+(y/2)*l.CStride:]
		for x := r.Min.X; x < r.Max.X; x += 2 {
			x2 := x + 1
			if x2 >= w || x2 >= r.Max.X {
				x2 = x
			}
			o0, o1 := (x-origin.X)*4, (x2-origin.X)*4
			b00, g00, r00 := int32(row0[o0]), int32(row0[o0+1]), int32(row0[o0+2])
			b01, g01, r01 := int32(row0[o1]), int32(row0[o1+1]), int32(row0[o1+2])
			b10, g10, r10 := int32(row1[o0]), int32(row1[o0+1]), int32(row1[o0+2])
			b11, g11, r11 := int32(row1[o1]), int32(row1[o1+1]), int32(row1[o1+2])
			lum0[x] = luma(r00, g00, b00)
			lum0[x2] = luma(r01, g01, b01)
			lum1[x] = luma(r10, g10, b10)
			lum1[x2] = luma(r11, g11, b11)
			// The colour of the four together: their sums, divided by four along with the rest.
			rs, gs, bs := r00+r01+r10+r11, g00+g01+g10+g11, b00+b01+b10+b11
			cb[x/2] = clampByte(128 + (c.ur*rs+c.ug*gs+c.ub*bs+(1<<17))>>18)
			cr[x/2] = clampByte(128 + (c.vr*rs+c.vg*gs+c.vb*bs+(1<<17))>>18)
		}
	}
}

// blendCursor draws a pointer onto BGRx pixels: an image of cw×ch pixels in
// premultiplied ARGB (as XFIXES gives it), with its top left corner at cx, cy.
// dst holds the rectangle area, the pixel at x, y at (y-area.Min.Y)*stride +
// (x-area.Min.X)*4.
func blendCursor(dst []byte, stride int, area image.Rectangle, pix []uint32, cw, ch, cx, cy int) {
	if len(pix) < cw*ch {
		return
	}
	for j := 0; j < ch; j++ {
		y := cy + j
		if y < area.Min.Y || y >= area.Max.Y {
			continue
		}
		for i := 0; i < cw; i++ {
			x := cx + i
			if x < area.Min.X || x >= area.Max.X {
				continue
			}
			p := pix[j*cw+i]
			a := p >> 24
			if a == 0 {
				continue
			}
			o := (y-area.Min.Y)*stride + (x-area.Min.X)*4
			inv := 255 - a
			dst[o] = byte((uint32(dst[o])*inv+127)/255 + p&0xff)
			dst[o+1] = byte((uint32(dst[o+1])*inv+127)/255 + p>>8&0xff)
			dst[o+2] = byte((uint32(dst[o+2])*inv+127)/255 + p>>16&0xff)
		}
	}
}
