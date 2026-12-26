package screen

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

func solid(w, h int, r, g, b byte) *Frame {
	f := &Frame{Pix: make([]byte, w*h*4), W: w, H: h, Stride: w * 4}
	for i := 0; i < len(f.Pix); i += 4 {
		f.Pix[i], f.Pix[i+1], f.Pix[i+2] = b, g, r
	}
	return f
}

func TestSpansCoverSourceExactly(t *testing.T) {
	for _, c := range [][2]int{{1920, 1280}, {1080, 720}, {2560, 1280}, {1366, 1280}, {300, 300}, {7, 6}} {
		ss := spans(0, c[0], c[1])
		for i, s := range ss {
			var sum uint32
			for _, w := range s.w {
				sum += w
			}
			if sum != 256 || s.at+len(s.w) > c[0] {
				t.Fatalf("%v span %d: %+v sums to %d", c, i, s, sum)
			}
		}
		if l := ss[len(ss)-1]; l.at+len(l.w) != c[0] {
			t.Errorf("%v: last span ends at %d", c, l.at+len(l.w))
		}
	}
}

func TestEncodeKeepsColour(t *testing.T) {
	for _, c := range [][3]byte{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {255, 255, 255}, {0, 0, 0}, {200, 120, 40}} {
		f := solid(192, 108, c[0], c[1], c[2])
		b, err := Encode(f, image.Rect(0, 0, 192, 108), 128, 72, 90)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r, g, bl, _ := img.At(64, 36).RGBA()
		for i, v := range []uint32{r >> 8, g >> 8, bl >> 8} {
			if d := int(v) - int(c[i]); d > 5 || d < -5 {
				t.Errorf("%v came back as %d,%d,%d", c, r>>8, g>>8, bl>>8)
				break
			}
		}
	}
}

func TestDiffCountsTiles(t *testing.T) {
	a, b := solid(640, 360, 1, 2, 3), solid(640, 360, 1, 2, 3)
	if Diff(a, b) != 0 {
		t.Error("identical frames differ")
	}
	b.Pix[(100*640+100)*4] = 9
	b.Pix[(359*640+639)*4] = 9
	if n := Diff(a, b); n != 2 {
		t.Errorf("got %d tiles, want 2", n)
	}
}

func BenchmarkEncode(b *testing.B) {
	f := solid(1920, 1080, 0, 0, 0)
	for i := range f.Pix {
		f.Pix[i] = byte(i * i >> 7 & 0x3f)
	}
	for b.Loop() {
		Encode(f, image.Rect(0, 0, 1920, 1080), 1280, 720, 75)
	}
}
