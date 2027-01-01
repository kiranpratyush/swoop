package sketch

import (
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

type Pt struct{ X, Y float64 }

type Box struct{ X, Y, W, H float64 }

func (b Box) mid() Pt         { return Pt{b.X + b.W/2, b.Y + b.H/2} }
func (b Box) right() float64  { return b.X + b.W }
func (b Box) bottom() float64 { return b.Y + b.H }

func dist(a, b Pt) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// seg is one piece of a path: M and L use P[0], C all three, Z none.
type seg struct {
	op byte
	p  [3]Pt
}

func move(x, y float64) seg { return seg{'M', [3]Pt{{x, y}}} }
func line(x, y float64) seg { return seg{'L', [3]Pt{{x, y}}} }
func bend(a, b, c Pt) seg   { return seg{'C', [3]Pt{a, b, c}} }

var shut = seg{op: 'Z'}

func bounds(s []seg) Box {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, g := range s {
		n := map[byte]int{'M': 1, 'L': 1, 'C': 3}[g.op]
		for _, p := range g.p[:n] {
			x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
		}
	}
	return Box{x0, y0, x1 - x0, y1 - y0}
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

var isHex = regexp.MustCompile(`^#?([0-9a-fA-F]{6}|[0-9a-fA-F]{3})$`)

// colour reads the name or code of one.
func colour(s string) (color.RGBA, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if c, ok := colornames.Map[s]; ok {
		return c, true
	}
	m := isHex.FindStringSubmatch(s)
	if m == nil || s[0] != '#' && len(s) != 6 {
		return color.RGBA{}, false
	}
	h := m[1]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	n, _ := strconv.ParseUint(h, 16, 32)
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}, true
}
