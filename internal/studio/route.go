package studio

import (
	"math"
	"slices"
)

// hop is one stretch of a connection, from one row to the next.
type hop struct {
	a, b Pt
	lane float64 // where it goes sideways
}

// ports gives every connection its points. Several on one side of a box share it, in the
// order of where they go.
func (g *network) ports(square bool) {
	if square {
		g.straighten()
	}
	for i := range g.edges {
		e := &g.edges[i]
		if e.a == e.b {
			continue
		}
		a, b := &g.nodes[e.a], &g.nodes[e.b]
		if e.back {
			a, b = b, a
		}
		first, last := b.x, a.x
		if n := len(e.via); n > 0 {
			first, last = g.nodes[e.via[0]].x, g.nodes[e.via[n-1]].x
		}
		pts := []Pt{{g.port(a, first, true, square), a.y + a.h/2}}
		for _, v := range e.via {
			pts = append(pts, Pt{g.nodes[v].x, g.nodes[v].y})
		}
		pts = append(pts, Pt{g.port(b, last, false, square), b.y - b.h/2})
		n := len(pts)
		// The arrow stops just short of the box.
		if e.from || e.back {
			pts[0].Y += 3
		}
		pts[n-1].Y -= 3
		e.hops = nil
		for j := 1; j < n; j++ {
			e.hops = append(e.hops, hop{pts[j-1], pts[j], (pts[j-1].Y + pts[j].Y) / 2})
		}
	}
	if square {
		g.align()
		g.lanes()
	}
}

// align moves where connections leave and arrive so that they need no small step to the
// side, as long as they stay in order and apart.
func (g *network) align() {
	type side struct {
		node int
		down bool
	}
	at := map[side][]*float64{}
	ends := func(e *edge) (a, b side) {
		a, b = side{e.a, true}, side{e.b, false}
		if e.back {
			a, b = side{e.b, true}, side{e.a, false}
		}
		return a, b
	}
	for i := range g.edges {
		if e := &g.edges[i]; len(e.hops) > 0 {
			a, b := ends(e)
			at[a] = append(at[a], &e.hops[0].a.X)
			at[b] = append(at[b], &e.hops[len(e.hops)-1].b.X)
		}
	}
	try := func(s side, x *float64, to float64) bool {
		n := &g.nodes[s.node]
		if d := math.Abs(to - *x); d < 0.5 || d > 45 || n.shape == "{" || n.shape == "((" || math.Abs(to-n.x) > n.w*0.38 {
			return false
		}
		for _, o := range at[s] {
			if o != x && (math.Abs(*o-*x) < 1 || math.Abs(*o-to) < 14 || (*o < *x) != (*o < to)) {
				return false
			}
		}
		*x = to
		return true
	}
	for i := range g.edges {
		e := &g.edges[i]
		if len(e.hops) == 0 {
			continue
		}
		a, b := ends(e)
		first, last := &e.hops[0], &e.hops[len(e.hops)-1]
		if !try(b, &last.b.X, last.a.X) {
			try(a, &first.a.X, first.b.X)
		}
	}
}

// straighten takes small steps to the side out of long connections, where there is room.
func (g *network) straighten() {
	free := func(i int, x float64) bool {
		for j := range g.nodes {
			n := &g.nodes[j]
			if j != i && n.rank == g.nodes[i].rank && math.Abs(n.x-x) < n.w/2+12 {
				return false
			}
		}
		return true
	}
	for i := range g.edges {
		e := &g.edges[i]
		if len(e.via) == 0 {
			continue
		}
		a, b := e.a, e.b
		if e.back {
			a, b = b, a
		}
		way := append(append([]int{a}, e.via...), b)
		for range 2 {
			for j := 1; j < len(way)-1; j++ {
				n := &g.nodes[way[j]]
				for _, x := range []float64{g.nodes[way[j-1]].x, g.nodes[way[j+1]].x} {
					if d := math.Abs(n.x - x); d > 0.1 && d < 60 && free(way[j], x) {
						n.x = x
						break
					}
				}
			}
			slices.Reverse(way)
		}
	}
}

func (g *network) port(n *node, other float64, down, square bool) float64 {
	var xs []float64
	alike := true
	var like *edge
	for i := range g.edges {
		o := &g.edges[i]
		p, q := &g.nodes[o.a], &g.nodes[o.b]
		if o.a == o.b {
			continue
		}
		if o.back {
			p, q = q, p
		}
		at := p
		if down {
			if at = q; p != n {
				continue
			}
			if len(o.via) > 0 {
				at = &g.nodes[o.via[0]]
			}
		} else {
			if q != n {
				continue
			}
			if len(o.via) > 0 {
				at = &g.nodes[o.via[len(o.via)-1]]
			}
		}
		xs = append(xs, at.x)
		if like == nil {
			like = o
		}
		alike = alike && o.dash == like.dash && o.bold == like.bold && !o.from && !o.back
	}
	slices.Sort(xs)
	if n.shape == "{" || n.shape == "((" || len(xs) < 2 || square && down && alike { // one trunk that branches
		return n.x
	}
	step := min(n.w*0.6/float64(len(xs)-1), 34)
	middle := float64(len(xs)-1) / 2
	for i, x := range xs { // what lies straight ahead is reached straight
		if math.Abs(x-n.x) < 3 && math.Abs(float64(i)-middle) < 1.1 {
			middle = float64(i)
			step = min(step, n.w*0.42/max(middle, float64(len(xs)-1)-middle, 1))
			break
		}
	}
	return n.x + (float64(slices.Index(xs, other))-middle)*step
}

// lanes lets connections between two rows go sideways at different heights, in the order
// in which the fewest cross. None runs through the title of a group.
func (g *network) lanes() {
	type trunk struct {
		from   Pt
		to     []float64
		lo, hi float64
		hops   []*hop
		lane   int
		said   bool
	}
	rows := 0
	for _, n := range g.nodes {
		rows = max(rows, n.rank+1)
	}
	first, last := make([]int, len(g.groups)), make([]int, len(g.groups))
	for i := range first {
		first[i], last[i] = -1, -1
	}
	top, bottom := make([]float64, rows), make([]float64, rows)
	for i := range top {
		top[i], bottom[i] = math.Inf(1), math.Inf(-1)
	}
	for _, n := range g.nodes {
		top[n.rank], bottom[n.rank] = min(top[n.rank], n.y-n.h/2), max(bottom[n.rank], n.y+n.h/2)
		if n.group > 0 && !n.dummy {
			if first[n.group] < 0 || n.rank < first[n.group] {
				first[n.group] = n.rank
			}
			last[n.group] = max(last[n.group], n.rank)
		}
	}
	between := make([][]*trunk, rows)
	for i := range g.edges {
		e := &g.edges[i]
		if len(e.hops) == 0 {
			continue
		}
		r := min(g.nodes[e.a].rank, g.nodes[e.b].rank)
		for j := range e.hops {
			h := &e.hops[j]
			row := &between[r+j]
			if math.Abs(h.a.X-h.b.X) < 0.5 {
				continue
			}
			var t *trunk
			for _, o := range *row {
				if o.from == h.a {
					t = o
				}
			}
			if t == nil {
				t = &trunk{from: h.a, lo: h.a.X, hi: h.a.X}
				*row = append(*row, t)
			}
			t.to = append(t.to, h.b.X)
			t.lo, t.hi = min(t.lo, h.b.X), max(t.hi, h.b.X)
			t.hops = append(t.hops, h)
			t.said = t.said || e.text != "" && j == (len(e.hops)-1)/2
		}
	}
	for r, ts := range between {
		if len(ts) == 0 || r+1 >= rows {
			continue
		}
		// How often they cross if a runs above b.
		cross := func(a, b *trunk) (n int) {
			for _, x := range a.to {
				if x > b.lo && x < b.hi {
					n++
				}
			}
			if b.from.X > a.lo && b.from.X < a.hi {
				n++
			}
			return n
		}
		for range ts {
			for i := 1; i < len(ts); i++ {
				if cross(ts[i], ts[i-1]) < cross(ts[i-1], ts[i]) {
					ts[i], ts[i-1] = ts[i-1], ts[i]
				}
			}
		}
		most := 0
		for i, t := range ts {
			for _, o := range ts[:i] {
				if t.lo < o.hi+12 && o.lo < t.hi+12 {
					t.lane = max(t.lane, o.lane+1)
				}
			}
			most = max(most, t.lane)
		}
		lo, hi := bottom[r], top[r+1]
		var up, down float64
		for i := range first {
			if first[i] == r+1 {
				down = 38
			}
			if last[i] == r {
				up = 14
			}
		}
		if hi-down-lo-up > 16 {
			lo, hi = lo+up, hi-down
		}
		if g.across && slices.ContainsFunc(ts, func(t *trunk) bool { return t.said }) { // what is written there comes after the corner
			hi = min(hi, lo+18*float64(most+2))
		}
		for _, t := range ts {
			for _, h := range t.hops {
				h.lane = lo + (hi-lo)*float64(t.lane+1)/float64(most+2)
			}
		}
	}
}

// elbow goes down, across and down again, with round corners. It begins where the path is.
func elbow(a, b Pt, lane, r float64) []seg {
	d := b.X - a.X
	if math.Abs(d) < 0.5 {
		return []seg{line(b.X, b.Y)}
	}
	r = min(r, math.Abs(d)/2, math.Abs(lane-a.Y), math.Abs(b.Y-lane))
	s, u, v := math.Copysign(r, d), math.Copysign(r, lane-a.Y), math.Copysign(r, b.Y-lane)
	const q = 1 - round
	return []seg{line(a.X, lane-u), bend(Pt{a.X, lane - u*q}, Pt{a.X + s*q, lane}, Pt{a.X + s, lane}),
		line(b.X-s, lane), bend(Pt{b.X - s*q, lane}, Pt{b.X, lane + v*q}, Pt{b.X, lane + v}), line(b.X, b.Y)}
}

// swing goes the same way in one curve that leaves and arrives straight.
func (e *edge) swing(i int) []seg {
	h := e.hops[i]
	p, q := h.a, h.b
	d := (q.Y - p.Y) * 0.5
	c1, c2 := Pt{p.X, p.Y + d}, Pt{q.X, q.Y - d}
	if i > 0 { // pass through without a corner
		o := e.hops[i-1].a
		s := (q.X - o.X) / max(q.Y-o.Y, 1)
		c1 = Pt{p.X + s*d*0.7, p.Y + d*0.7}
	}
	if i < len(e.hops)-1 {
		o := e.hops[i+1].b
		s := (o.X - p.X) / max(o.Y-p.Y, 1)
		c2 = Pt{q.X - s*d*0.7, q.Y - d*0.7}
	}
	return []seg{bend(c1, c2, q)}
}

func (k *look) pen(e *edge) (Ink, float64) {
	if e.bold {
		return k.accent, 3.2
	}
	return k.ink.mix(k.ground, 0.42), 1.8
}

// tag is what is written on a connection.
func (k *look) tag(text string, c Pt) shape {
	ps := []para{{size: 15, lead: 1.2, ink: k.ink, align: center, runs: []run{{text: text}}}}
	w := min(k.fonts.widest(ps), 170) + 4
	h := k.fonts.height(ps, w)
	return shape{kind: rect, Box: Box{c.X - w/2 - 5, c.Y - h/2 - 2, w + 10, h + 4}, round: 6, fill: k.ground.thin(0.92), text: ps, middle: true, name: "Label"}
}

func (g *network) wire(k *look, e *edge, turn func(Pt) Pt, labels *[]shape) []shape {
	ink, w := k.pen(e)
	if e.a == e.b { // to itself
		a := &g.nodes[e.a]
		r, t := a.x+a.w/2, a.y
		p := []Pt{{r, t - 10}, {r + 46, t - 26}, {r + 46, t + 26}, {r, t + 10}}
		for i := range p {
			p[i] = turn(p[i])
		}
		return []shape{{kind: path, segs: []seg{move(p[0].X, p[0].Y), bend(p[1], p[2], p[3])}, line: ink, width: w, dash: e.dash, at: true, name: "Arrow"}}
	}
	segs := []seg{move(e.hops[0].a.X, e.hops[0].a.Y)}
	for i, h := range e.hops {
		if k.style.curves {
			segs = append(segs, e.swing(i)...)
		} else {
			segs = append(segs, elbow(h.a, h.b, h.lane, 9)...)
		}
	}
	for i := range segs {
		for j := range segs[i].p {
			segs[i].p[j] = turn(segs[i].p[j])
		}
	}
	s := shape{kind: path, segs: segs, line: ink, width: w, dash: e.dash, from: e.from, at: e.at, name: "Arrow"}
	if e.back {
		s.from, s.at = s.at, s.from
	}
	if e.text != "" {
		h := e.hops[(len(e.hops)-1)/2]
		c := Pt{(h.a.X + h.b.X) / 2, (h.a.Y + h.b.Y) / 2}
		if !k.style.curves && math.Abs(h.a.X-h.b.X) > 1 {
			if c.Y = h.lane; g.across { // in line with where it leads, past the corner
				c = Pt{h.b.X, (h.lane + h.b.Y) / 2}
			}
		}
		*labels = append(*labels, k.tag(e.text, turn(c)))
	}
	return []shape{s}
}

// ring draws steps that lead back to the first one in a circle.
func (g *network) ring(k *look, wide float64) (drawing, bool) {
	n := len(g.nodes)
	if n < 3 || n > 8 || len(g.edges) != n || len(g.groups) > 1 {
		return drawing{}, false
	}
	next := make([]*edge, n)
	for i := range g.edges {
		if e := &g.edges[i]; e.a == e.b || next[e.a] != nil {
			return drawing{}, false
		} else {
			next[e.a] = e
		}
	}
	order := []int{0}
	for i := next[0]; i != nil && i.b != 0 && len(order) <= n; i = next[i.b] {
		order = append(order, i.b)
	}
	if len(order) != n {
		return drawing{}, false
	}
	g.size(k)
	w, h := 0.0, 0.0
	for _, v := range g.nodes {
		w, h = max(w, v.w), max(h, v.h)
	}
	flat := min(max(wide*0.92, 1), 1.9)
	ry := 90.0
	at := func(t float64) Pt { return Pt{ry * flat * math.Cos(t), ry * math.Sin(t)} }
	step := 2 * math.Pi / float64(n)
	from := -math.Pi / 2
	if n == 4 && flat > 1.3 { // the corners use a wide room better
		from = -3 * math.Pi / 4
	}
	place := func(i int) Box {
		p, v := at(from+step*float64(i)), g.nodes[order[i%n]]
		return Box{p.X - v.w/2, p.Y - v.h/2, v.w, v.h}
	}
	inside := func(b Box, p Pt) bool { return p.X > b.X && p.X < b.right() && p.Y > b.Y && p.Y < b.bottom() }
	spans := make([][2]float64, n)
	for ; ; ry += 10 {
		ok := true
		for i := range n {
			a, b := place(i).in(-7), place(i+1).in(-9)
			t0 := from + step*float64(i)
			t, z := t0, t0+step
			for inside(a, at(t)) && t < z {
				t += 0.01
			}
			for inside(b, at(z)) && t < z {
				z -= 0.01
			}
			spans[i] = [2]float64{t, z}
			need := 46.0
			if e := next[order[i]]; e.text != "" {
				need += min(k.fonts.widest([]para{{size: 15, runs: []run{{text: e.text}}}}), 170) * 0.8
			}
			ok = ok && dist(at(t), at(z)) > need && t < z
		}
		if ok || ry > 900 {
			break
		}
	}
	var out []shape
	for i, s := range spans {
		e := next[order[i]]
		ink, w := k.pen(e)
		if !e.bold {
			ink, w = k.accent.mix(k.ground, 0.35), 2.6
		}
		p := at(s[0])
		segs := []seg{move(p.X, p.Y)}
		const parts = 3
		d := (s[1] - s[0]) / parts
		c := 4.0 / 3 * math.Tan(d/4)
		on := func(x, y float64) Pt { return Pt{ry * flat * x, ry * y} }
		for j := range parts {
			t, z := s[0]+d*float64(j), s[0]+d*float64(j+1)
			segs = append(segs, bend(on(math.Cos(t)-c*math.Sin(t), math.Sin(t)+c*math.Cos(t)), on(math.Cos(z)+c*math.Sin(z), math.Sin(z)-c*math.Cos(z)), at(z)))
		}
		out = append(out, shape{kind: path, segs: segs, line: ink, width: w, dash: e.dash, at: true, from: e.from, name: "Arrow", step: i + 1})
		if e.text != "" {
			l := k.tag(e.text, at((s[0]+s[1])/2))
			l.step = i + 1
			out = append(out, l)
		}
	}
	for i := range n {
		for _, s := range g.draw(k, &g.nodes[order[i]], place(i)) {
			s.step = i + 1
			out = append(out, s)
		}
	}
	all := surround(out)
	d := drawing{w: all.W + 8, h: all.H + 8, shapes: out}
	for i := range d.shapes {
		d.shapes[i].shift(4-all.X, 4-all.Y)
	}
	return d, true
}

func (s *shape) shift(x, y float64) {
	s.X, s.Y = s.X+x, s.Y+y
	for i := range s.segs {
		for j := range s.segs[i].p {
			s.segs[i].p[j].X += x
			s.segs[i].p[j].Y += y
		}
	}
}
