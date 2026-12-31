package sketch

import (
	"encoding/xml"
	"errors"
	"image"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Strokes turns the shapes of an SVG drawing into lines for a pen, fitted into a w by h
// area without changing their proportions. What is filled is hatched, unless it is white,
// and hides what was drawn before it.
func Strokes(svg string, w, h float64) ([][]Pt, error) {
	if !strings.Contains(svg, "<") {
		svg = `<path d="` + svg + `"/>` // a bare path will do
	}
	d := xml.NewDecoder(strings.NewReader("<all>" + svg + "</all>"))
	d.Strict = false
	type state struct {
		m    [6]float64
		fill string
		none bool // the outline is not to be seen
	}
	at := []state{{m: [6]float64{1, 0, 0, 1, 0, 0}}}
	var out [][]Pt
	var view []float64
	type area struct {
		from, to int
		white    bool
		none     bool
	}
	var filled []area
	hidden := 0
	for {
		t, err := d.Token()
		if err != nil {
			if err.Error() != "EOF" && len(out) == 0 {
				return nil, errors.New("this is not an SVG drawing: " + err.Error())
			}
			break
		}
		switch e := t.(type) {
		case xml.EndElement:
			if len(at) > 1 {
				at = at[:len(at)-1]
			}
			if hidden > 0 {
				hidden--
			}
		case xml.StartElement:
			a := map[string]string{}
			for _, x := range e.Attr {
				a[x.Name.Local] = x.Value
				if x.Name.Local == "style" {
					for _, p := range strings.Split(x.Value, ";") {
						if k, v, ok := strings.Cut(p, ":"); ok {
							a[strings.TrimSpace(k)] = strings.TrimSpace(v)
						}
					}
				}
			}
			s := at[len(at)-1]
			s.m = times(s.m, transform(a["transform"]))
			if a["fill"] != "" {
				s.fill = a["fill"]
			}
			if v := a["stroke"]; v != "" {
				s.none = v == "none" || v == "transparent"
			}
			at = append(at, s)
			n := func(k string) float64 { v := numbers(a[k]); return append(v, 0)[0] }
			if hidden > 0 {
				hidden++
				continue
			}
			var segs []seg
			switch e.Name.Local {
			case "svg":
				if v := numbers(a["viewBox"]); len(v) == 4 && v[2] > 0 && v[3] > 0 {
					view = v
				} else if n("width") > 0 && n("height") > 0 {
					view = []float64{0, 0, n("width"), n("height")}
				}
			case "defs", "clipPath", "mask", "symbol":
				hidden = 1
			case "path":
				if segs, err = readPath(a["d"]); err != nil {
					return nil, err
				}
			case "rect":
				segs = outline(Box{n("x"), n("y"), n("width"), n("height")}, max(n("rx"), n("ry")))
			case "circle":
				r := n("r")
				segs = ellipse(Box{n("cx") - r, n("cy") - r, 2 * r, 2 * r})
			case "ellipse":
				segs = ellipse(Box{n("cx") - n("rx"), n("cy") - n("ry"), 2 * n("rx"), 2 * n("ry")})
			case "line":
				segs = []seg{move(n("x1"), n("y1")), line(n("x2"), n("y2"))}
			case "polyline", "polygon":
				v := numbers(a["points"])
				for i := 0; i+1 < len(v); i += 2 {
					g := line(v[i], v[i+1])
					if i == 0 {
						g.op = 'M'
					}
					segs = append(segs, g)
				}
				if e.Name.Local == "polygon" && segs != nil {
					segs = append(segs, shut)
				}
			}
			if segs == nil {
				continue
			}
			for i := range segs {
				for j := range segs[i].p {
					p := segs[i].p[j]
					segs[i].p[j] = Pt{s.m[0]*p.X + s.m[2]*p.Y + s.m[4], s.m[1]*p.X + s.m[3]*p.Y + s.m[5]}
				}
			}
			from := len(out)
			b := bounds(segs)
			out = append(out, flat(segs, max(0.05, max(b.W, b.H)/300))...)
			if s.fill != "" && s.fill != "none" && s.fill != "transparent" && e.Name.Local != "line" {
				c, ok := colour(strings.ToLower(s.fill))
				filled = append(filled, area{from, len(out), ok && c.R > 250 && c.G > 250 && c.B > 250, s.none})
			} else if s.none {
				out = out[:from]
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the drawing has no lines: use path, line, polyline, polygon, rect, circle or ellipse")
	}
	b := Box{}
	if view != nil {
		b = Box{view[0], view[1], view[2], view[3]}
	} else {
		var all []seg
		for _, l := range out {
			for _, p := range l {
				all = append(all, line(p.X, p.Y))
			}
		}
		b = bounds(all)
	}
	k := min(w/max(b.W, 1e-6), h/max(b.H, 1e-6))
	x, y := (w-b.W*k)/2, (h-b.H*k)/2
	for _, l := range out {
		for i := range l {
			l[i] = Pt{min(max(x+(l[i].X-b.X)*k, 0), w), min(max(y+(l[i].Y-b.Y)*k, 0), h)}
		}
	}
	var seen, hatch [][]Pt
	at0 := 0
	for i := 0; i <= len(filled); i++ { // each part is hidden by the filled shapes after it
		end := len(out)
		if i < len(filled) {
			end = filled[i].from
		}
		var later [][][]Pt
		for _, a := range filled[i:] {
			later = append(later, out[a.from:a.to])
		}
		seen = append(seen, uncovered(out[at0:end], later)...)
		if i < len(filled) {
			a := filled[i]
			if !a.white || !a.none { // a white shape without an outline only hides
				seen = append(seen, uncovered(out[a.from:a.to], later[1:])...)
			}
			if !a.white {
				hatch = append(hatch, uncovered(hatched(out[a.from:a.to], 5), later[1:])...)
			}
			at0 = a.to
		}
	}
	return tidy(append(seen, hatch...), 0.3), nil
}

// uncovered is what can be seen of lines that lie under shapes.
func uncovered(ls [][]Pt, shapes [][][]Pt) [][]Pt {
	for _, s := range shapes {
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, l := range s {
			for _, p := range l {
				x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
			}
		}
		inside := func(p Pt) bool {
			if p.X < x0 || p.X > x1 || p.Y < y0 || p.Y > y1 {
				return false
			}
			in := false
			for _, l := range s {
				for i := range l {
					a, b := l[i], l[(i+1)%len(l)]
					if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(p.Y-a.Y)/(b.Y-a.Y)*(b.X-a.X) {
						in = !in
					}
				}
			}
			return in
		}
		var out [][]Pt
		for _, l := range ls {
			var cur []Pt
			cut := false
			step := func(p Pt) {
				if inside(p) {
					if len(cur) > 1 {
						out = append(out, cur)
					}
					cur, cut = nil, true
				} else {
					cur = append(cur, p)
				}
			}
			step(l[0])
			for i := 1; i < len(l); i++ {
				a, b := l[i-1], l[i]
				n := 1
				if max(a.X, b.X) > x0 && min(a.X, b.X) < x1 && max(a.Y, b.Y) > y0 && min(a.Y, b.Y) < y1 {
					n += int(dist(a, b) / 2)
				}
				for k := 1; k <= n; k++ {
					t := float64(k) / float64(n)
					step(Pt{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t})
				}
			}
			if !cut {
				out = append(out, l)
			} else if len(cur) > 1 {
				out = append(out, cur)
			}
		}
		ls = out
	}
	return ls
}

// hatched fills closed lines with one line that goes to and fro.
func hatched(ls [][]Pt, gap float64) (out [][]Pt) {
	y0, y1 := math.Inf(1), math.Inf(-1)
	for _, l := range ls {
		for _, p := range l {
			y0, y1 = min(y0, p.Y), max(y1, p.Y)
		}
	}
	back := false
	var cur []Pt
	for y := y0 + gap/2; y < y1; y += gap {
		var xs []float64
		for _, l := range ls {
			for i := range l {
				a, b := l[i], l[(i+1)%len(l)]
				if (a.Y > y) != (b.Y > y) {
					xs = append(xs, a.X+(y-a.Y)/(b.Y-a.Y)*(b.X-a.X))
				}
			}
		}
		slices.Sort(xs)
		if len(xs) != 2 { // several parts: each gets lines of its own
			if cur != nil {
				out, cur = append(out, cur), nil
			}
			for i := 0; i+1 < len(xs); i += 2 {
				if xs[i+1]-xs[i] > 2 {
					out = append(out, []Pt{{xs[i] + 1, y}, {xs[i+1] - 1, y}})
				}
			}
			continue
		}
		a, b := Pt{xs[0] + 1, y}, Pt{xs[1] - 1, y}
		if back {
			a, b = b, a
		}
		cur = append(cur, a, b)
		back = !back
	}
	if cur != nil {
		out = append(out, cur)
	}
	return out
}

var aNumber = regexp.MustCompile(`[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`)

func numbers(s string) (out []float64) {
	for _, m := range aNumber.FindAllString(s, -1) {
		if v, err := strconv.ParseFloat(m, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func times(a, b [6]float64) [6]float64 {
	return [6]float64{a[0]*b[0] + a[2]*b[1], a[1]*b[0] + a[3]*b[1], a[0]*b[2] + a[2]*b[3], a[1]*b[2] + a[3]*b[3], a[0]*b[4] + a[2]*b[5] + a[4], a[1]*b[4] + a[3]*b[5] + a[5]}
}

var eachStep = regexp.MustCompile(`(\w+)\s*\(([^)]*)\)`)

func transform(s string) [6]float64 {
	m := [6]float64{1, 0, 0, 1, 0, 0}
	for _, f := range eachStep.FindAllStringSubmatch(s, -1) {
		v := numbers(f[2])
		get := func(i int, or float64) float64 {
			if i < len(v) {
				return v[i]
			}
			return or
		}
		switch f[1] {
		case "translate":
			m = times(m, [6]float64{1, 0, 0, 1, get(0, 0), get(1, 0)})
		case "scale":
			m = times(m, [6]float64{get(0, 1), 0, 0, get(1, get(0, 1)), 0, 0})
		case "rotate":
			c, s := math.Cos(get(0, 0)*math.Pi/180), math.Sin(get(0, 0)*math.Pi/180)
			x, y := get(1, 0), get(2, 0)
			m = times(m, [6]float64{c, s, -s, c, x - c*x + s*y, y - s*x - c*y})
		case "matrix":
			if len(v) == 6 {
				m = times(m, [6]float64(v))
			}
		}
	}
	return m
}

// readPath reads the d of an SVG path.
func readPath(d string) (out []seg, err error) {
	var cur, start, ctl Pt
	var cmd, prev byte
	i := 0
	skip := func() {
		for i < len(d) && strings.IndexByte(" ,\n\t\r", d[i]) >= 0 {
			i++
		}
	}
	bad := false
	num := func() float64 {
		skip()
		m := aNumber.FindStringIndex(d[i:])
		if m == nil || m[0] != 0 {
			bad = true
			return 0
		}
		v, _ := strconv.ParseFloat(d[i:i+m[1]], 64)
		i += m[1]
		return v
	}
	flag := func() bool {
		skip()
		if i >= len(d) || d[i] != '0' && d[i] != '1' {
			bad = true
			return false
		}
		i++
		return d[i-1] == '1'
	}
	for !bad {
		if skip(); i >= len(d) {
			break
		}
		if c := d[i]; c >= 'A' && c <= 'z' {
			cmd = c
			i++
		} else if cmd == 0 || cmd|32 == 'z' {
			bad = true
			break
		}
		var o Pt
		if cmd >= 'a' {
			o = cur
		}
		pt := func() Pt { x := num(); return Pt{o.X + x, o.Y + num()} }
		mirror := func(of string) Pt {
			if strings.IndexByte(of, prev|32) >= 0 {
				return Pt{2*cur.X - ctl.X, 2*cur.Y - ctl.Y}
			}
			return cur
		}
		to := func(p Pt) { out = append(out, line(p.X, p.Y)); cur = p }
		quad := func(q, e Pt) {
			out = append(out, bend(Pt{cur.X + 2*(q.X-cur.X)/3, cur.Y + 2*(q.Y-cur.Y)/3}, Pt{e.X + 2*(q.X-e.X)/3, e.Y + 2*(q.Y-e.Y)/3}, e))
			ctl, cur = q, e
		}
		if len(out) == 0 && cmd|32 != 'm' {
			bad = true
			break
		}
		was := cmd
		switch cmd | 32 {
		case 'm':
			cur = pt()
			start = cur
			out = append(out, move(cur.X, cur.Y))
			cmd = 'L' | cmd&32
		case 'l':
			to(pt())
		case 'h':
			to(Pt{o.X + num(), cur.Y})
		case 'v':
			to(Pt{cur.X, o.Y + num()})
		case 'c':
			a, b, e := pt(), pt(), pt()
			out = append(out, bend(a, b, e))
			ctl, cur = b, e
		case 's':
			a := mirror("cs")
			b, e := pt(), pt()
			out = append(out, bend(a, b, e))
			ctl, cur = b, e
		case 'q':
			q := pt()
			quad(q, pt())
		case 't':
			q := mirror("qt")
			quad(q, pt())
		case 'a':
			rx, ry, turn := num(), num(), num()
			large, sweep := flag(), flag()
			e := pt()
			out = append(out, arc(cur, e, rx, ry, turn*math.Pi/180, large, sweep)...)
			cur = e
		case 'z':
			out = append(out, shut)
			cur = start
		default:
			bad = true
		}
		prev = was
	}
	if bad {
		return nil, errors.New("cannot read the path near " + strconv.Quote(clip(d[min(max(0, i-12), len(d)):], 30)))
	}
	return out, nil
}

func arc(a, b Pt, rx, ry, turn float64, large, sweep bool) []seg {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || a == b {
		return []seg{line(b.X, b.Y)}
	}
	c, s := math.Cos(turn), math.Sin(turn)
	dx, dy := (a.X-b.X)/2, (a.Y-b.Y)/2
	x, y := c*dx+s*dy, -s*dx+c*dy
	if l := x*x/(rx*rx) + y*y/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	k := math.Sqrt(max(0, (rx*rx*ry*ry-rx*rx*y*y-ry*ry*x*x)/(rx*rx*y*y+ry*ry*x*x)))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*y/ry, -k*ry*x/rx
	mx, my := c*cx-s*cy+(a.X+b.X)/2, s*cx+c*cy+(a.Y+b.Y)/2
	t := math.Atan2((y-cy)/ry, (x-cx)/rx)
	d := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - t
	if sweep && d < 0 {
		d += 2 * math.Pi
	} else if !sweep && d > 0 {
		d -= 2 * math.Pi
	}
	n := 2 + int(math.Abs(d)/0.2)
	var out []seg
	for i := 1; i <= n; i++ {
		u := t + d*float64(i)/float64(n)
		p, q := rx*math.Cos(u), ry*math.Sin(u)
		out = append(out, line(mx+c*p-s*q, my+s*p+c*q))
	}
	return out
}

// thin leaves out points that lie on the way anyway.
func thin(p []Pt, off float64) []Pt {
	if len(p) < 3 {
		return p
	}
	a, b := p[0], p[len(p)-1]
	far, at := 0.0, 0
	for i := 1; i+1 < len(p); i++ {
		t := 0.0
		if l := (b.X-a.X)*(b.X-a.X) + (b.Y-a.Y)*(b.Y-a.Y); l > 0 {
			t = min(1, max(0, ((p[i].X-a.X)*(b.X-a.X)+(p[i].Y-a.Y)*(b.Y-a.Y))/l))
		}
		if d := dist(p[i], Pt{a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)}); d > far {
			far, at = d, i
		}
	}
	if far <= off {
		return []Pt{a, b}
	}
	l := thin(p[:at+1], off)
	return append(l[:len(l)-1:len(l)-1], thin(p[at:], off)...)
}

// tidy makes lines quick to draw: with few points, and each starting near where the one
// before ended.
func tidy(ls [][]Pt, off float64) (out [][]Pt) {
	for i := range ls {
		ls[i] = thin(ls[i], off)
	}
	ls = slices.DeleteFunc(ls, func(l []Pt) bool { return len(l) == 0 })
	pen := Pt{}
	for len(ls) > 0 {
		best, near, turn := 0, math.Inf(1), false
		for i, l := range ls {
			if d := dist(pen, l[0]); d < near {
				best, near, turn = i, d, false
			}
			if d := dist(pen, l[len(l)-1]); d < near {
				best, near, turn = i, d, true
			}
		}
		l := ls[best]
		ls = slices.Delete(ls, best, best+1)
		if turn {
			slices.Reverse(l)
		}
		pen = l[len(l)-1]
		out = append(out, l)
	}
	return out
}

func smooth(l []Pt) []Pt {
	o := slices.Clone(l)
	for i := 1; i+1 < len(l); i++ {
		o[i] = Pt{(l[i-1].X + 2*l[i].X + l[i+1].X) / 4, (l[i-1].Y + 2*l[i].Y + l[i+1].Y) / 4}
	}
	return o
}

// Frame is a little more than how often a program looks where the pointer is. What happens in between it never
// sees, and joins what it saw with straight lines.
const Frame = 17 * time.Millisecond

// Pace is how long to stay at each point of a line that has no more points than it needs:
// long enough for each to be seen.
const Pace = Frame

// Stride is the longest way in one step, so that it stays a movement.
const Stride = 60.0

// Near is a distance that is not seen.
const Near = 1.5

// trail is how much of the way to the pointer the pen of a program makes for each point that
// it gets. Many programs, above all whiteboards, smooth what is drawn by hand like that:
// Excalidraw makes about half of the way. A little less is reckoned with, to be safe.
const trail = 0.45

// Firm has the pointer wait where such a pen would miss the line: before corners, in tight
// curves and at the end. In between it may trail behind, as long as it keeps to the line.
// near is how far off it may be: for thin lines Near, and more with a broad brush.
func Firm(l []Pt, near float64) []Pt {
	out := make([]Pt, 0, len(l)+len(l)/2)
	if len(l) == 0 {
		return out
	}
	pen := l[0]
	for i, p := range l {
		pen.X, pen.Y = pen.X+(p.X-pen.X)*trail, pen.Y+(p.Y-pen.Y)*trail
		for k := 0; k < 14; k++ {
			dx, dy := pen.X-p.X, pen.Y-p.Y
			off := math.Hypot(dx, dy) // so much of the end would be missing
			if i+1 < len(l) {
				if n := dist(p, l[i+1]); n > 0 {
					x, y := (l[i+1].X-p.X)/n, (l[i+1].Y-p.Y)/n
					if dx*x+dy*y <= 0 { // it is still behind, so only what is beside the line counts
						off = math.Abs(dx*y - dy*x)
					}
				}
			}
			if off <= near {
				break
			}
			// A point just like the last one is none for most programs; 1.2px swing ensures
			// at least a 1px delta even on 1x displays where screenshot pixels equal screen pixels.
			q := p
			q.X += 0.6 - 1.2*float64(k%2)
			out = append(out, q)
			pen.X, pen.Y = pen.X+(p.X-pen.X)*trail, pen.Y+(p.Y-pen.Y)*trail
		}
		out = append(out, p)
	}
	return out
}

// tone is how light each spot is, from 0 to 1.
type toneMap struct {
	w, h int
	v    []float64
}

func (t *toneMap) at(x, y int) float64 {
	return t.v[min(max(y, 0), t.h-1)*t.w+min(max(x, 0), t.w-1)]
}

// tones gives how light a picture is, and how much red, green and blue it has.
func tones(img image.Image, w, h int) (light *toneMap, each []*toneMap) {
	s := shrink(img, w, h)
	for range 4 {
		each = append(each, &toneMap{w, h, make([]float64, w*h)})
	}
	lo, hi := 1.0, 0.0
	for y := range h {
		for x := range w {
			c := s.RGBAAt(min(x, s.Rect.Dx()-1), min(y, s.Rect.Dy()-1))
			r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
			v := 0.3*r + 0.59*g + 0.11*b
			lo, hi = min(lo, v), max(hi, v)
			for i, v := range [4]float64{v, r, g, b} {
				each[i].v[y*w+x] = v
			}
		}
	}
	for _, t := range each {
		for i := range t.v {
			t.v[i] = (t.v[i] - lo) / max(hi-lo, 0.05)
		}
	}
	return each[0], each[1:]
}

func (t *toneMap) blur() *toneMap {
	o := &toneMap{t.w, t.h, make([]float64, len(t.v))}
	for y := range t.h {
		for x := range t.w {
			s := 0.0
			for j, a := range [3]float64{1, 2, 1} {
				for i, b := range [3]float64{1, 2, 1} {
					s += a * b * t.at(x+i-1, y+j-1)
				}
			}
			o.v[y*t.w+x] = s / 16
		}
	}
	return o
}

// edges follows the ridges where light turns to dark, or one colour to another.
func edges(ts []*toneMap, low, high float64) (out [][]Pt, mag []float64) {
	w, h := ts[0].w, ts[0].h
	mag = make([]float64, w*h)
	dir := make([]int, w*h)
	for y := range h {
		for x := range w {
			for _, t := range ts { // the one that shows it best counts
				gx := t.at(x+1, y-1) + 2*t.at(x+1, y) + t.at(x+1, y+1) - t.at(x-1, y-1) - 2*t.at(x-1, y) - t.at(x-1, y+1)
				gy := t.at(x-1, y+1) + 2*t.at(x, y+1) + t.at(x+1, y+1) - t.at(x-1, y-1) - 2*t.at(x, y-1) - t.at(x+1, y-1)
				if m := math.Hypot(gx, gy); m > mag[y*w+x] {
					mag[y*w+x] = m
					dir[y*w+x] = (int(math.Round(math.Atan2(gy, gx)/(math.Pi/4))) + 8) % 4
				}
			}
		}
	}
	return ridges(mag, dir, w, h, low, high, max(7, w/40)), mag
}

// ridges follows where mag is highest across the direction dir, in eighths of a turn. A line
// begins over high and goes on over low; shorter ones than least are left out.
func ridges(mag []float64, dir []int, w, h int, low, high float64, least int) (out [][]Pt) {
	keep := make([]bool, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i, d := y*w+x, [4][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}}[dir[y*w+x]]
			keep[i] = mag[i] > low && mag[i] >= mag[i+d[1]*w+d[0]] && mag[i] > mag[i-d[1]*w-d[0]]
		}
	}
	follow := func(x, y int) (l []Pt) {
		px, py := 0, 0
		for {
			best, bx, by := math.Inf(-1), 0, 0
			for _, a := range [8][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}, {1, 1}, {-1, 1}, {-1, -1}, {1, -1}} {
				nx, ny := x+a[0], y+a[1]
				if nx < 0 || ny < 0 || nx >= w || ny >= h || !keep[ny*w+nx] {
					continue
				}
				if s := float64(a[0]*px+a[1]*py) + mag[ny*w+nx]; s > best {
					best, bx, by = s, a[0], a[1]
				}
			}
			if math.IsInf(best, -1) {
				return l
			}
			x, y, px, py = x+bx, y+by, bx, by
			keep[y*w+x] = false
			l = append(l, Pt{float64(x), float64(y)})
		}
	}
	for y := range h {
		for x := range w {
			if !keep[y*w+x] || mag[y*w+x] < high {
				continue
			}
			keep[y*w+x] = false
			l := follow(x, y)
			slices.Reverse(l)
			l = append(append(l, Pt{float64(x), float64(y)}), follow(x, y)...)
			if len(l) >= least {
				out = append(out, l)
			}
		}
	}
	return out
}
