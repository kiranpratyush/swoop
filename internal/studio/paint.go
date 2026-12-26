package studio

import (
	"image"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// canvas draws a page as a picture, k dots to a unit.
type canvas struct {
	img    *image.RGBA
	k      float64
	z      vector.Rasterizer
	ox, oy float64 // of the part being drawn
}

func newCanvas(w, h int, k float64, ground Ink) *canvas {
	c := &canvas{img: image.NewRGBA(image.Rect(0, 0, w, h)), k: k}
	xdraw.Draw(c.img, c.img.Bounds(), image.NewUniform(ground.rgba()), image.Point{}, xdraw.Src)
	return c
}

func (p *page) paint(f *fonts, w int) *image.RGBA {
	k := float64(w) / p.w
	c := newCanvas(w, int(math.Round(p.h*k)), k, p.ground)
	for i := range p.shapes {
		c.shape(f, &p.shapes[i])
	}
	return c.img
}

const round = 0.5522847498 // of a quarter circle drawn as a curve

func outline(b Box, r float64) []seg {
	r = min(r, b.W/2, b.H/2)
	x0, y0, x1, y1 := b.X, b.Y, b.right(), b.bottom()
	if r <= 0 {
		return []seg{move(x0, y0), line(x1, y0), line(x1, y1), line(x0, y1), shut}
	}
	q := r * (1 - round)
	return []seg{move(x0+r, y0), line(x1-r, y0), bend(Pt{x1 - q, y0}, Pt{x1, y0 + q}, Pt{x1, y0 + r}), line(x1, y1-r), bend(Pt{x1, y1 - q}, Pt{x1 - q, y1}, Pt{x1 - r, y1}),
		line(x0+r, y1), bend(Pt{x0 + q, y1}, Pt{x0, y1 - q}, Pt{x0, y1 - r}), line(x0, y0+r), bend(Pt{x0, y0 + q}, Pt{x0 + q, y0}, Pt{x0 + r, y0}), shut}
}

func ellipse(b Box) []seg {
	m, x, y := b.mid(), b.W/2*round, b.H/2*round
	return []seg{move(m.X, b.Y), bend(Pt{m.X + x, b.Y}, Pt{b.right(), m.Y - y}, Pt{b.right(), m.Y}), bend(Pt{b.right(), m.Y + y}, Pt{m.X + x, b.bottom()}, Pt{m.X, b.bottom()}),
		bend(Pt{m.X - x, b.bottom()}, Pt{b.X, m.Y + y}, Pt{b.X, m.Y}), bend(Pt{b.X, m.Y - y}, Pt{m.X - x, b.Y}, Pt{m.X, b.Y}), shut}
}

func (s *shape) outline() []seg {
	switch s.kind {
	case oval:
		return ellipse(s.Box)
	case path:
		return s.segs
	}
	return outline(s.Box, s.round)
}

// mask is what f covers, within b.
func (c *canvas) mask(b Box, f func()) (*image.Alpha, image.Rectangle) {
	r := image.Rect(int(math.Floor(b.X*c.k))-2, int(math.Floor(b.Y*c.k))-2, int(math.Ceil(b.right()*c.k))+2, int(math.Ceil(b.bottom()*c.k))+2).Intersect(c.img.Bounds())
	if r.Empty() {
		return nil, r
	}
	c.z.Reset(r.Dx(), r.Dy())
	c.z.DrawOp = xdraw.Src
	c.ox, c.oy = float64(r.Min.X), float64(r.Min.Y)
	f()
	m := image.NewAlpha(r)
	c.z.Draw(m, r, image.Opaque, image.Point{})
	return m, r
}

func (c *canvas) trace(s []seg) {
	f := func(p Pt) (float32, float32) { return float32(p.X*c.k - c.ox), float32(p.Y*c.k - c.oy) }
	open := false
	for _, g := range s {
		x, y := f(g.p[0])
		switch g.op {
		case 'M':
			if open {
				c.z.ClosePath()
			}
			c.z.MoveTo(x, y)
			open = true
		case 'L':
			c.z.LineTo(x, y)
		case 'C':
			a, b := f(g.p[1])
			d, e := f(g.p[2])
			c.z.CubeTo(x, y, a, b, d, e)
		case 'Z':
			c.z.ClosePath()
			open = false
		}
	}
	if open {
		c.z.ClosePath()
	}
}

func (c *canvas) fill(s []seg, ink func(x, y int) Ink, b Box) {
	m, r := c.mask(b, func() { c.trace(s) })
	if m == nil {
		return
	}
	c.lay(m, r, ink)
}

func (c *canvas) lay(m *image.Alpha, r image.Rectangle, ink func(x, y int) Ink) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			a := m.Pix[m.PixOffset(x, y)]
			if a == 0 {
				continue
			}
			i := ink(x, y)
			t := i.A * float64(a) / 255
			o := c.img.PixOffset(x, y)
			for j, v := range [3]uint8{i.R, i.G, i.B} {
				c.img.Pix[o+j] = uint8(float64(c.img.Pix[o+j])*(1-t) + float64(v)*t + 0.5)
			}
		}
	}
}

func solid(i Ink) func(int, int) Ink { return func(int, int) Ink { return i } }

// flat turns curves into short straight pieces.
func flat(s []seg, fine float64) (out [][]Pt) {
	var cur Pt
	for _, g := range s {
		n := len(out) - 1
		switch g.op {
		case 'M':
			out = append(out, []Pt{g.p[0]})
			cur = g.p[0]
		case 'L':
			out[n] = append(out[n], g.p[0])
			cur = g.p[0]
		case 'C':
			a, b, d := g.p[0], g.p[1], g.p[2]
			steps := min(60, 3+int((dist(cur, a)+dist(a, b)+dist(b, d))/fine))
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				u := 1 - t
				out[n] = append(out[n], Pt{u*u*u*cur.X + 3*u*u*t*a.X + 3*u*t*t*b.X + t*t*t*d.X, u*u*u*cur.Y + 3*u*u*t*a.Y + 3*u*t*t*b.Y + t*t*t*d.Y})
			}
			cur = d
		case 'Z':
			out[n] = append(out[n], out[n][0])
			cur = out[n][0]
		}
	}
	return out
}

func dashed(l []Pt, on, off float64) (out [][]Pt) {
	left, draw := on, true
	cur := []Pt{l[0]}
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		for d := dist(a, b); d > left; d = dist(a, b) {
			t := left / d
			a = Pt{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t}
			if draw {
				out = append(out, append(cur, a))
			}
			cur, draw = []Pt{a}, !draw
			left = map[bool]float64{true: on, false: off}[draw]
		}
		left -= dist(a, b)
		cur = append(cur, b)
	}
	if draw && len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

func (c *canvas) stroke(s []seg, w float64, dash, blunt bool, ink Ink) {
	lines := flat(s, 4/c.k)
	if dash {
		var d [][]Pt
		for _, l := range lines {
			d = append(d, dashed(l, w*4, w*3)...)
		}
		lines = d
	}
	b := bounds(s).in(-w)
	m, r := c.mask(b, func() {
		for _, l := range lines {
			c.trace(band(l, w/2))
			if a, z := l[0], l[len(l)-1]; blunt && dist(a, z) > 1e-3 {
				for _, p := range []Pt{a, z} {
					c.trace(ellipse(Box{p.X + w/2, p.Y - w/2, -w, w})) // round the same way as the band
				}
			}
		}
	})
	if m != nil {
		c.lay(m, r, solid(ink))
	}
}

// band is the outline of a line that is 2h wide. It is one area, so that thin lines are
// equally strong all along.
func band(l []Pt, h float64) (out []seg) {
	var p []Pt
	for _, q := range l {
		if n := len(p); n == 0 || dist(p[n-1], q) > 1e-3 {
			p = append(p, q)
		}
	}
	closed := len(p) > 3 && dist(p[0], p[len(p)-1]) < 1e-3
	if closed {
		p = p[:len(p)-1]
	}
	n := len(p)
	if n < 2 {
		return nil
	}
	normal := func(a, b Pt) Pt { d := dist(a, b); return Pt{-(b.Y - a.Y) / d, (b.X - a.X) / d} }
	side := make([]Pt, n)
	for i := range p {
		var u, v Pt
		if i > 0 || closed {
			u = normal(p[(i+n-1)%n], p[i])
		}
		if i < n-1 || closed {
			v = normal(p[i], p[(i+1)%n])
		}
		if i == 0 && !closed {
			u = v
		}
		if i == n-1 && !closed {
			v = u
		}
		m := Pt{u.X + v.X, u.Y + v.Y}
		k := 2 / max(m.X*m.X+m.Y*m.Y, 0.35) // how much further out a corner lies
		side[i] = Pt{m.X * k * h, m.Y * k * h}
	}
	ring := func(sign float64, back bool, start byte) {
		for i := range p {
			j := i
			if back {
				j = n - 1 - i
			}
			op := byte('L')
			if i == 0 {
				op = start
			}
			out = append(out, seg{op: op, p: [3]Pt{{p[j].X + sign*side[j].X, p[j].Y + sign*side[j].Y}}})
		}
	}
	ring(1, false, 'M')
	if closed {
		out = append(out, shut)
		ring(-1, true, 'M')
	} else {
		ring(-1, true, 'L')
	}
	return append(out, shut)
}

// tip is an arrow head at p, coming from q, for a line of width w.
func tip(p, q Pt, w float64) []seg {
	d := max(dist(p, q), 1e-6)
	x, y := (q.X-p.X)/d, (q.Y-p.Y)/d
	l, h := 4.6*w, 2.3*w
	return []seg{move(p.X, p.Y), line(p.X+x*l-y*h, p.Y+y*l+x*h), line(p.X+x*l+y*h, p.Y+y*l-x*h), shut}
}

func (c *canvas) shape(f *fonts, s *shape) {
	o := s.outline()
	b := s.Box
	if s.kind == path {
		b = bounds(o)
	}
	if s.shadow {
		for i := range 6 { // soft enough, and quick
			d := float64(6-i) * 1.6
			g := Box{b.X - d, b.Y - d + 5, b.W + 2*d, b.H + 2*d}
			c.fill(outline(g, s.round+d), solid(Ink{0, 0, 0, 0.018}), g)
		}
	}
	switch {
	case s.kind == photo && s.pic != nil:
		c.photo(s)
	case s.to != nil:
		c.fill(o, func(x, y int) Ink {
			if s.radial {
				m := b.mid()
				t := math.Hypot((float64(x)/c.k-m.X)*2/b.W, (float64(y)/c.k-m.Y)*2/b.H)
				return s.fill.mix(*s.to, min(t, 1))
			}
			t := (float64(x)/c.k - b.X) / b.W
			if s.down {
				t = (float64(y)/c.k - b.Y) / b.H
			}
			return s.fill.mix(*s.to, min(max(t, 0), 1))
		}, b)
	case !s.fill.none():
		c.fill(o, solid(s.fill), b)
	}
	if !s.line.none() && s.width > 0 {
		if s.from || s.at {
			a, an, bb, z := ends(o)
			short := append([]seg(nil), o...)
			pull := func(p, q Pt) Pt {
				d := max(dist(p, q), 1e-6)
				t := min(3*s.width/d, 0.9)
				return Pt{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t}
			}
			if s.at {
				c.fill(tip(z, bb, s.width), solid(s.line), bounds(tip(z, bb, s.width)))
				g := &short[len(short)-1]
				g.p[map[byte]int{'C': 2}[g.op]] = pull(z, bb)
			}
			if s.from {
				c.fill(tip(a, an, s.width), solid(s.line), bounds(tip(a, an, s.width)))
				short[0].p[0] = pull(a, an)
			}
			o = short
		}
		c.stroke(o, s.width, s.dash, s.blunt, s.line)
	}
	c.words(f, s)
}

// place says which part of the picture goes where in the shape.
func (s *shape) place() (dst Box, src image.Rectangle) {
	b := s.pic.img.Bounds()
	pw, ph := float64(b.Dx()), float64(b.Dy())
	if s.whole {
		k := min(s.W/pw, s.H/ph)
		return Box{s.X + (s.W-pw*k)/2, s.Y + (s.H-ph*k)/2, pw * k, ph * k}, b
	}
	k := max(s.W/pw, s.H/ph)
	w, h := s.W/k, s.H/k
	x, y := (pw-w)/2, (ph-h)*0.38 // what matters is more often above the middle
	return s.Box, image.Rect(b.Min.X+int(x), b.Min.Y+int(y), b.Min.X+int(math.Round(x+w)), b.Min.Y+int(math.Round(y+h)))
}

func (c *canvas) photo(s *shape) {
	d, src := s.place()
	r := image.Rect(int(math.Round(d.X*c.k)), int(math.Round(d.Y*c.k)), int(math.Round(d.right()*c.k)), int(math.Round(d.bottom()*c.k)))
	if r.Empty() {
		return
	}
	t := image.NewRGBA(r)
	xdraw.ApproxBiLinear.Scale(t, r, s.pic.img, src, xdraw.Src, nil)
	m, in := c.mask(d, func() { c.trace(outline(d, s.round)) })
	if m != nil {
		xdraw.DrawMask(c.img, in, t, in.Min, m, in.Min, xdraw.Over)
	}
}

func (c *canvas) words(f *fonts, s *shape) {
	if len(s.text) == 0 {
		return
	}
	rows, h := f.lay(s.text, s.W)
	y := s.Y
	if s.middle {
		y += (s.H - h) / 2
	} else if s.bottom {
		y += s.H - h
	}
	for i := range rows {
		r := &rows[i]
		x := s.X
		switch r.para.align {
		case center:
			x += (s.W - r.w) / 2
		case right:
			x += s.W - r.w
		}
		base := y + r.base
		if r.para.bullet && r.first {
			d := r.size * 0.3
			b := Box{x + r.para.deep + r.size*0.12, base - r.size*0.36 - d/2, d, d}
			c.fill(ellipse(b), solid(r.para.mark), b)
		}
		for _, p := range r.pieces {
			ink := p.run.ink
			if ink.none() {
				ink = r.para.ink
			}
			at := x + p.x
			b := Box{at - r.size, base - 1.3*r.size, p.w + 2*r.size, 2 * r.size}
			m, in := c.mask(b, func() {
				for _, l := range p.text {
					t, a := letter(p.font, l)
					t.outline(l, func(op byte, q [3]Pt) {
						v := func(p Pt) (float32, float32) {
							return float32((at+p.X*r.size)*c.k - c.ox), float32((base+p.Y*r.size)*c.k - c.oy)
						}
						x0, y0 := v(q[0])
						switch op {
						case 'M':
							c.z.ClosePath()
							c.z.MoveTo(x0, y0)
						case 'L':
							c.z.LineTo(x0, y0)
						case 'Q':
							x1, y1 := v(q[1])
							c.z.QuadTo(x0, y0, x1, y1)
						case 'C':
							x1, y1 := v(q[1])
							x2, y2 := v(q[2])
							c.z.CubeTo(x0, y0, x1, y1, x2, y2)
						}
					})
					c.z.ClosePath()
					at += a * r.size
				}
			})
			if m != nil {
				c.lay(m, in, solid(ink))
			}
		}
	}
}
