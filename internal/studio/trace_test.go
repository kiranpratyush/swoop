package studio

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

// Seen close, what is dark between light is filled, such as an eye. The dark behind the
// subject is not, though it is just as dark.
func TestCloser(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			c := color.RGBA{230, 200, 180, 255}
			if x < 150 || dist(Pt{float64(x), float64(y)}, Pt{260, 200}) < 7 {
				c = color.RGBA{20, 20, 20, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	p := &Picture{img: m}
	// The area is twice as wide as the picture, which stands in the middle.
	ls, seen := p.Closer(800, 400, []Box{{300, 120, 240, 160}}, nil, 10*time.Second)
	if seen == nil || seen.Bounds().Dx() != 240 || len(ls) == 0 {
		t.Fatalf("%d lines", len(ls))
	}
	long := 0.0
	for _, l := range ls {
		for i, q := range l {
			if dist(q, Pt{460, 200}) > 10 {
				t.Fatalf("%v is not in the eye", q)
			}
			long += dist(l[max(0, i-1)], q)
		}
	}
	if long < 50 {
		t.Errorf("the eye is not filled: %.0f", long)
	}
	if ls, _ := p.Closer(800, 400, []Box{{0, 0, 90, 90}}, nil, time.Second); ls != nil {
		t.Error("something was found beside the picture")
	}
}

// Small places get a share of the time of their own, and are not drawn again with what is
// around them. Nor is a line that is there already.
func TestCloserParts(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			c, q := color.RGBA{230, 200, 180, 255}, Pt{float64(x), float64(y)}
			if dist(q, Pt{130, 150}) < 8 || dist(q, Pt{270, 150}) < 8 || y > 280 && y < 284 && x > 130 && x < 270 {
				c = color.RGBA{20, 20, 20, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	p := &Picture{img: m}
	face, left, right := Box{60, 80, 280, 260}, Box{100, 120, 60, 60}, Box{240, 120, 60, 60}
	in := func(b Box, q Pt) bool { return q.X >= b.X && q.X < b.right() && q.Y >= b.Y && q.Y < b.bottom() }
	count := func(ls [][]Pt) (l, r, mouth int, took time.Duration) {
		for _, x := range ls {
			took += takes(x)
			switch q := x[len(x)/2]; {
			case in(left, q):
				l++
			case in(right, q):
				r++
			case q.Y > 270 && q.Y < 295:
				mouth++
			}
		}
		return
	}
	const most = 6 * time.Second
	ls, _ := p.Closer(400, 400, []Box{face, left, right}, nil, most)
	l, r, mouth, took := count(ls)
	if l == 0 || r == 0 || mouth == 0 || took > most {
		t.Errorf("left %d, right %d, mouth %d, in %v", l, r, mouth, took)
	}
	again, _ := p.Closer(400, 400, []Box{{100, 250, 200, 60}}, [][]Pt{{{131, 282}, {269, 282}}}, most)
	for _, x := range again {
		if len(x) > 1 && dist(x[0], x[len(x)-1]) > 100 && len(x) < 4 {
			t.Errorf("the mouth is drawn twice: %v", x)
		}
	}
}

// A part of a picture is one itself.
func TestPart(t *testing.T) {
	p := &Picture{Title: "it", img: image.NewRGBA(image.Rect(10, 20, 210, 120))}
	q, err := p.Part(25, 50, 75, 100)
	if err != nil || q.img.Bounds() != image.Rect(0, 0, 100, 50) || q.Title != "it" {
		t.Fatalf("%v, %v", q, err)
	}
	for _, b := range [][4]int{{50, 0, 50, 100}, {90, 0, 10, 100}, {0, 0, 2, 100}, {120, 0, 150, 100}} {
		if _, err := p.Part(b[0], b[1], b[2], b[3]); err == nil {
			t.Errorf("%v is no part", b)
		}
	}
}

// A pen that trails behind the pointer, as on many whiteboards, still gets to the corners.
func TestFirm(t *testing.T) {
	l := []Pt{{0, 0}, {60, 0}, {60, 8}, {0, 8}, {0, 60}}
	far := func(l []Pt, c Pt) float64 {
		pen, d := l[0], math.Inf(1)
		for _, p := range l {
			pen = Pt{pen.X + (p.X-pen.X)*0.5, pen.Y + (p.Y-pen.Y)*0.5}
			d = min(d, dist(pen, c))
		}
		return d
	}
	for _, c := range l[1:] {
		if a, b := far(l, c), far(Firm(l, Near), c); b > 2.5 || a < b {
			t.Errorf("%v is missed by %.1f, and was by %.1f", c, b, a)
		}
	}
	if s := []Pt{{0, 0}, {20, 2}, {40, 6}}; len(Firm(s, Near)) > 8 {
		t.Errorf("a smooth line gets %d points", len(Firm(s, Near)))
	}
}

func TestNoOutline(t *testing.T) {
	const line = `<svg viewBox="0 0 100 100"><line x1="0" y1="50" x2="100" y2="50"/>`
	count := func(svg string) (n int, far float64) {
		ls, err := Strokes(line+svg+"</svg>", 100, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			for _, p := range l {
				far = max(far, math.Abs(p.Y-50))
			}
		}
		return len(ls), far
	}
	if n, far := count(`<rect x="40" y="40" width="20" height="20" fill="white" stroke="none"/>`); n != 2 || far > 1 {
		t.Errorf("a white shape without an outline leaves %d lines, up to %.0f off", n, far)
	}
	if n, _ := count(`<rect x="40" y="10" width="20" height="20" fill="none" stroke="none"/>`); n != 1 {
		t.Errorf("a shape that is not to be seen makes %d lines", n)
	}
}

// How long a line takes counts the steps in between, too.
func TestLasts(t *testing.T) {
	if a, b := lasts([]Pt{{0, 0}, {50, 0}}, 30), lasts([]Pt{{0, 0}, {900, 0}}, 1000); b < a-10*Pace || b < 2*Pace+15*Pace/4 {
		t.Error(a, b)
	}
}
