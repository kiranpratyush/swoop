package sketch

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func picture(t *testing.T, dir string) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			c := color.RGBA{30, 60, 110, 255}
			if math.Hypot(float64(x-200), float64(y-150)) < 90 {
				c = color.RGBA{230, 90, 70, 255}
			}
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	f := filepath.Join(dir, "sun.png")
	if err := os.WriteFile(f, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(f)
}
func TestStrokes(t *testing.T) {
	ls, err := Strokes(`<svg viewBox="0 0 100 100"><rect x="20" y="20" width="60" height="60" fill="red"/><g transform="translate(10 0)"><line x1="0" y1="50" x2="80" y2="50"/></g></svg>`, 200, 400)
	if err != nil {
		t.Fatal(err)
	}
	flat, hatch := false, 0
	for _, l := range ls {
		for _, p := range l {
			if p.X < 0 || p.X > 200 || p.Y < 100 || p.Y > 300 { // square, in the middle
				t.Errorf("%v is outside", p)
			}
		}
		a, b := l[0], l[len(l)-1]
		flat = flat || len(l) == 2 && a.Y == 200 && math.Abs(a.X-b.X) == 160
		hatch = max(hatch, len(l))
	}
	if !flat || hatch < 30 {
		t.Errorf("line %v, hatch of %d points", flat, hatch)
	}
	ls, _ = Strokes(`<svg viewBox="0 0 100 100"><line x1="0" y1="50" x2="100" y2="50"/><rect x="20" y="20" width="60" height="60" fill="white"/></svg>`, 100, 100)
	if len(ls) != 3 { // the outline, and what sticks out of the line on both sides
		t.Errorf("behind a shape: %v", ls)
	}
	for _, s := range []string{"", "hello", "<svg></svg>", `<path d="M 1"/>`, `<path d="L5 5"/>`} {
		if _, err := Strokes(s, 100, 100); err == nil {
			t.Errorf("%q was drawn", s)
		}
	}
	p, err := NewAlbum(t.TempDir()).Open(picture(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	long := 0.0
	for _, l := range p.Trace(400, 300, 1e10) {
		for i, q := range l {
			if d := math.Hypot(q.X-200, q.Y-150); d < 84 || d > 96 {
				t.Errorf("%v is not on the edge of the circle", q)
			}
			if i > 0 {
				long += dist(l[i-1], q)
			}
		}
	}
	if long < 500 {
		t.Errorf("only %.0f of the circle was found", long)
	}
}
