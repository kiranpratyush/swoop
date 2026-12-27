package studio

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// A dark coat with a red spot, before a wall: it is painted in few colours, and nothing is left out.
func TestPaintShades(t *testing.T) {
	const w, h, pen = 300, 300, 8.0
	wall, coat, spot := color.RGBA{120, 170, 230, 255}, color.RGBA{40, 40, 60, 255}, color.RGBA{220, 40, 40, 255}
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	at := func(x, y int) color.RGBA {
		switch q := (Pt{float64(x), float64(y)}); {
		case dist(q, Pt{150, 200}) < 40:
			return spot
		case y > 100 && x > 50 && x < 250:
			return coat
		}
		return wall
	}
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, at(x, y))
		}
	}
	p := &Picture{img: m}
	shades, _ := p.Shades(w, h, 6)
	if len(shades) != 3 || !shades[0].Behind || shades[1].Behind || shades[2].Behind {
		t.Fatalf("%+v", shades)
	}
	out := make([]int, w*h) // the last shade put on each spot
	const most = 40 * time.Second
	for k := range shades {
		took := time.Duration(0)
		ls, _ := p.Paint(w, h, 6, k, pen, most)
		for _, l := range ls {
			took += takes(l)
			for i := range l[1:] {
				n := 1 + int(dist(l[i], l[i+1]))
				for j := range n + 1 {
					c := float64(j) / float64(n)
					x, y := l[i].X+(l[i+1].X-l[i].X)*c, l[i].Y+(l[i+1].Y-l[i].Y)*c
					for v := max(0, int(y-pen/2)); v <= min(h-1, int(y+pen/2)); v++ {
						for u := max(0, int(x-pen/2)); u <= min(w-1, int(x+pen/2)); u++ {
							if dist(Pt{float64(u), float64(v)}, Pt{x, y}) <= pen/2 {
								out[v*w+u] = k + 1
							}
						}
					}
				}
			}
		}
		if took > most {
			t.Errorf("shade %d takes %v", k, took)
		}
	}
	if ls, missed := p.Paint(w, h, 6, 0, 2, 5*time.Second); missed == 0 || len(ls) == 0 {
		t.Errorf("a thin pen gets %d strokes done and misses %d", len(ls), missed)
	}
	wrong, bare := 0, 0
	for i, k := range out {
		if k == 0 {
			bare++
			continue
		}
		r, g, b := unlab(shades[k-1].lab)
		if c := at(i%w, i/w); apart(lab(r, g, b), lab(c.R, c.G, c.B)) > 0.1 {
			wrong++
		}
	}
	if bare > w*h/100 || wrong > w*h*5/100 {
		t.Errorf("%d spots are bare and %d wrong, of %d", bare, wrong, w*h)
	}
}

// hatch does not draw diagonal connectors across a hole in the middle of a dark region.
func TestHatchRespectsHoles(t *testing.T) {
	in := func(q Pt) bool {
		// A 100x100 square with a 24px vertical gap cutting through the upper half.
		if q.X < 10 || q.X > 90 || q.Y < 10 || q.Y > 90 {
			return false
		}
		return !(q.X > 48 && q.X < 52 && q.Y < 80)
	}
	for _, l := range hatch(100, 100, 0, 4, in) {
		for i := 1; i < len(l); i++ {
			mid := Pt{(l[i-1].X + l[i].X) / 2, (l[i-1].Y + l[i].Y) / 2}
			if !in(mid) {
				t.Fatalf("connector %v -> %v crosses hole at %v", l[i-1], l[i], mid)
			}
		}
	}
}

// PaintGroup merges shades that map to the same paint into one coat.
func TestPaintGroupMergesCoats(t *testing.T) {
	const w, h = 240, 240
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{240, 240, 240, 255}
			if x > 30 && x < 210 && y > 30 && y < 210 {
				if x < 120 {
					c = color.RGBA{120, 60, 40, 255}
				} else {
					c = color.RGBA{170, 90, 60, 255}
				}
			}
			m.SetRGBA(x, y, c)
		}
	}
	p := &Picture{img: m}
	shades, _ := p.Shades(w, h, 6)
	var fg []int
	for i, s := range shades {
		if !s.Behind {
			fg = append(fg, i)
		}
	}
	if len(fg) < 2 {
		t.Fatalf("expected >=2 foreground shades, got %+v", shades)
	}
	ls, _ := p.PaintGroup(w, h, 6, fg, 8, 30*time.Second)
	if len(ls) == 0 {
		t.Fatal("PaintGroup produced no strokes")
	}
}
