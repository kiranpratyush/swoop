package screen

import (
	"bytes"
	"image"
	"image/jpeg"
	"runtime"
	"sync"
)

// FitSize scales w×h down so its long edge is at most maxLong. Sizes stay even for 4:2:0.
func FitSize(w, h, maxLong int) (int, int) {
	if long := max(w, h); long > maxLong {
		w, h = (w*maxLong+long/2)/long, (h*maxLong+long/2)/long
	}
	return max(w&^1, 2), max(h&^1, 2)
}

// span is the source pixels one destination pixel covers; weights sum to 256.
type span struct {
	at int
	w  []uint32
}

func spans(off, src, dst int) []span {
	out := make([]span, dst)
	for i := range out {
		lo, hi := i*src, (i+1)*src // in units of 1/dst source pixels
		first, last := lo/dst, (hi-1)/dst
		s := span{at: off + first}
		left := uint32(256)
		for p := first; p <= last; p++ {
			c := min(hi, (p+1)*dst) - max(lo, p*dst)
			w := uint32(c * 256 / src)
			if p == last {
				w = left
			}
			left -= w
			s.w = append(s.w, w)
		}
		out[i] = s
	}
	return out
}

// Encode crops r out of f, area-averages it to w×h and compresses it. It goes
// straight to YCbCr planes, which skips image/jpeg's slow per-pixel path.
func Encode(f *Frame, r image.Rectangle, w, h, quality int) ([]byte, error) {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	xs, ys := spans(r.Min.X, r.Dx(), w), spans(r.Min.Y, r.Dy(), h)
	workers := min(runtime.GOMAXPROCS(0), 8)
	var wg sync.WaitGroup
	for k := range workers {
		y0, y1 := (h*k/workers)&^1, (h*(k+1)/workers)&^1
		if k == workers-1 {
			y1 = h
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			convert(f, img, xs, ys, y0, y1)
		}()
	}
	wg.Wait()
	var buf bytes.Buffer
	buf.Grow(256 << 10)
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	return buf.Bytes(), err
}

func convert(f *Frame, img *image.YCbCr, xs, ys []span, y0, y1 int) {
	x0 := xs[0].at
	last := xs[len(xs)-1]
	n := last.at + len(last.w) - x0
	acc := make([]uint32, n*3) // one vertically averaged source row, 8.8 fixed point
	cb, cr := make([]int32, len(xs)/2+1), make([]int32, len(xs)/2+1)
	ri, bi := 2, 0
	if f.RGB {
		ri, bi = 0, 2
	}
	for y := y0; y < y1; y++ {
		clear(acc)
		for j, wy := range ys[y].w {
			row := f.Pix[(ys[y].at+j)*f.Stride+x0*4:][:n*4]
			for i := range n {
				p, a := row[i*4:i*4+3:i*4+3], acc[i*3:i*3+3:i*3+3]
				a[0] += uint32(p[ri]) * wy
				a[1] += uint32(p[1]) * wy
				a[2] += uint32(p[bi]) * wy
			}
		}
		yrow := img.Y[y*img.YStride:][:len(xs)]
		for x := range xs {
			var r, g, b uint32
			o := (xs[x].at - x0) * 3
			for _, wx := range xs[x].w {
				r += acc[o] * wx
				g += acc[o+1] * wx
				b += acc[o+2] * wx
				o += 3
			}
			ir, ig, ib := int32(r>>16), int32(g>>16), int32(b>>16)
			yrow[x] = uint8((19595*ir + 38470*ig + 7471*ib + 1<<15) >> 16)
			cb[x/2] += -11059*ir - 21709*ig + 32768*ib
			cr[x/2] += 32768*ir - 27439*ig - 5329*ib
		}
		if y&1 == 1 {
			c := y / 2 * img.CStride
			for i := range len(xs) / 2 {
				img.Cb[c+i] = clamp(cb[i]>>18 + 128)
				img.Cr[c+i] = clamp(cr[i]>>18 + 128)
			}
			clear(cb)
			clear(cr)
		}
	}
}

func clamp(v int32) uint8 { return uint8(max(0, min(255, v))) }
