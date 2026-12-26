package studio

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// drawing is something of a size of its own, that is scaled to where it goes.
type drawing struct {
	w, h   float64
	shapes []shape
}

// into moves and scales the drawing into the box, no larger than most times its size.
func (d drawing) into(b Box, most float64) []shape {
	k := min(b.W/d.w, b.H/d.h, most)
	x, y := b.X+(b.W-d.w*k)/2, b.Y+(b.H-d.h*k)/2
	out := make([]shape, len(d.shapes))
	for i, s := range d.shapes {
		s.Box = Box{x + s.X*k, y + s.Y*k, s.W * k, s.H * k}
		s.round *= k
		s.width *= k
		s.segs = slices.Clone(s.segs)
		for j := range s.segs {
			for n := range s.segs[j].p {
				p := &s.segs[j].p[n]
				*p = Pt{x + p.X*k, y + p.Y*k}
			}
		}
		s.text = slices.Clone(s.text)
		for j := range s.text {
			s.text[j].size *= k
			s.text[j].gap *= k
		}
		out[i] = s
	}
	return out
}

// diagram draws what is written in Mermaid. wide is the shape of the room there is: how
// many times wider than high.
func diagram(k *look, src string, wide float64) (drawing, error) {
	var ls []string
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "%%") && t != "---" {
			ls = append(ls, l)
		}
	}
	if len(ls) == 0 {
		return drawing{}, fmt.Errorf("the diagram is empty")
	}
	f := strings.Fields(ls[0])
	switch strings.ToLower(f[0]) {
	case "sequencediagram":
		return sequence(k, ls[1:])
	case "mindmap":
		return mind(k, ls[1:], wide)
	case "graph", "flowchart", "flowchart-elk":
		dir := "TB"
		if len(f) > 1 {
			dir = strings.ToUpper(strings.TrimSuffix(f[1], ";"))
		}
		return flow(k, ls[1:], dir, wide)
	case "statediagram", "statediagram-v2":
		return flow(k, states(ls[1:]), "TB", wide)
	}
	if strings.Contains(src, "--") || strings.Contains(src, "==") {
		return flow(k, ls, "LR", wide)
	}
	return drawing{}, fmt.Errorf("a diagram starts with flowchart LR, flowchart TD, sequenceDiagram, stateDiagram or mindmap, not with %q", clip(ls[0], 30))
}

func states(ls []string) (out []string) {
	n := 0
	for _, l := range ls {
		if a, b, ok := strings.Cut(l, "-->"); ok {
			b, say, has := strings.Cut(b, ":")
			mark := func(s, text string) string {
				if s = strings.TrimSpace(s); s == "[*]" {
					n++
					return fmt.Sprintf("state%d([%s])", n, text)
				}
				return s
			}
			arrow := "-->"
			if has {
				arrow = "-->|" + strings.TrimSpace(say) + "|"
			}
			l = mark(a, "Start") + " " + arrow + " " + mark(b, "End")
		} else if a, b, ok := strings.Cut(l, ":"); ok {
			l = strings.TrimSpace(a) + "[" + strings.TrimSpace(b) + "]"
		}
		out = append(out, l)
	}
	return out
}

type node struct {
	id, text   string
	shape      string // [ ( ([ [( { (( as written
	group      int    // 0: none
	rank       int
	w, h, x, y float64 // the middle; y goes from rank to rank
	left, top  float64 // of the finished box
	dummy      bool
	branch     int
}

type edge struct {
	a, b       int
	text       string
	dash, bold bool
	from, at   bool
	via        []int // dummies on the way
	back       bool  // turned round to get rid of a circle
}

type network struct {
	nodes  []node
	edges  []edge
	groups []string
	byID   map[string]int
	try    int     // which of several ways to arrange it
	cost   float64 // how long and how tangled the lines are
}

func (g *network) node(id, text, form string, group int) int {
	i, ok := g.byID[id]
	if !ok {
		i = len(g.nodes)
		g.byID[id] = i
		g.nodes = append(g.nodes, node{id: id, text: id, shape: "[", group: group})
	}
	if form != "" {
		g.nodes[i].text, g.nodes[i].shape = text, form
	}
	if g.nodes[i].group == 0 {
		g.nodes[i].group = group
	}
	return i
}

var (
	forms = [][2]string{{"(((", ")))"}, {"((", "))"}, {"([", "])"}, {"[(", ")]"}, {"[[", "]]"}, {"{{", "}}"}, {"[/", "/]"}, {"[\\", "\\]"}, {"[/", "\\]"}, {"[", "]"}, {"(", ")"}, {"{", "}"}, {">", "]"}}
	links = regexp.MustCompile(`^\s*(<|x|o)?(--+|-\.+-?|==+)(>|x\b|o\b)?`)
	named = regexp.MustCompile(`^\s*(<)?(--|==|-\.)\s+?([^|>]+?)\s*(--+|==+|\.+-)(>)?`)
	ident = regexp.MustCompile(`^\s*([\p{L}\p{N}_][\p{L}\p{N}_.]*(?:-[\p{L}\p{N}_]+)*)`)
)

func unquote(s string) string {
	s = strings.Trim(strings.TrimSpace(s), `"`)
	s = strings.NewReplacer("<br/>", "\n", "<br>", "\n", "<br />", "\n", `\n`, "\n", "#quot;", `"`, "&amp;", "&", "`", "").Replace(s)
	return strings.TrimSpace(tags.ReplaceAllString(s, ""))
}

// some reads nodes joined by &.
func (g *network) some(s string, group int) (ids []int, rest string, err error) {
	for {
		m := ident.FindString(s)
		if m == "" {
			return nil, s, fmt.Errorf("cannot read %q", clip(strings.TrimSpace(s), 40))
		}
		s = s[len(m):]
		text, form := "", ""
		for _, f := range forms {
			if !strings.HasPrefix(s, f[0]) {
				continue
			}
			in := s[len(f[0]):]
			end := strings.Index(in, f[1])
			if q := strings.TrimLeft(in, " "); strings.HasPrefix(q, `"`) {
				if e := strings.Index(q[1:], `"`); e >= 0 {
					e += len(in) - len(q) + 2
					if n := strings.Index(in[e:], f[1]); n >= 0 {
						end = e + n
					}
				}
			}
			if end < 0 {
				continue
			}
			text, form, s = unquote(in[:end]), f[0], in[end+len(f[1]):]
			break
		}
		if i := strings.Index(s, ":::"); i == 0 {
			s = strings.TrimLeft(s[3:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")
		}
		ids = append(ids, g.node(strings.TrimSpace(m), text, form, group))
		t := strings.TrimLeft(s, " \t")
		if !strings.HasPrefix(t, "&") {
			return ids, s, nil
		}
		s = t[1:]
	}
}

func (g *network) line(l string, group int) error {
	l = strings.TrimSuffix(strings.TrimSpace(l), ";")
	from, s, err := g.some(l, group)
	if err != nil {
		return err
	}
	for strings.TrimSpace(s) != "" {
		var e edge
		if m := named.FindStringSubmatch(s); m != nil {
			e = edge{text: unquote(m[3]), dash: m[2] == "-.", bold: m[2] == "==", from: m[1] != "", at: m[5] != ""}
			s = s[len(m[0]):]
		} else if m := links.FindStringSubmatch(s); m != nil {
			e = edge{dash: strings.Contains(m[2], "."), bold: m[2][0] == '=', from: m[1] == "<", at: m[3] != ""}
			s = s[len(m[0]):]
			if t := strings.TrimLeft(s, " "); strings.HasPrefix(t, "|") {
				say, rest, ok := strings.Cut(t[1:], "|")
				if ok {
					e.text, s = unquote(say), rest
				}
			}
		} else {
			return fmt.Errorf("cannot read %q in %q", clip(strings.TrimSpace(s), 30), clip(l, 60))
		}
		var to []int
		if to, s, err = g.some(s, group); err != nil {
			return err
		}
		for _, a := range from {
			for _, b := range to {
				e := e
				e.a, e.b = a, b
				g.edges = append(g.edges, e)
			}
		}
		from = to
	}
	return nil
}

func flow(k *look, ls []string, dir string, wide float64) (drawing, error) {
	g := &network{byID: map[string]int{}, groups: []string{""}}
	var in []int
	for _, l := range ls {
		t := strings.TrimSpace(l)
		w, rest, _ := strings.Cut(t, " ")
		switch strings.ToLower(strings.TrimSuffix(w, ";")) {
		case "subgraph":
			rest = strings.TrimSpace(rest)
			if i := strings.Index(rest, "["); i > 0 && strings.HasSuffix(rest, "]") {
				rest = rest[i+1 : len(rest)-1]
			}
			g.groups = append(g.groups, unquote(rest))
			in = append(in, len(g.groups)-1)
			continue
		case "end":
			if len(in) > 0 {
				in = in[:len(in)-1]
			}
			continue
		case "direction", "style", "classdef", "class", "linkstyle", "click", "acctitle:", "accdescr:":
			continue
		}
		group := 0
		if len(in) > 0 {
			group = in[len(in)-1]
		}
		for _, part := range strings.Split(t, ";") {
			if strings.TrimSpace(part) != "" {
				if err := g.line(part, group); err != nil {
					return drawing{}, err
				}
			}
		}
	}
	if len(g.nodes) == 0 {
		return drawing{}, fmt.Errorf("the diagram has no boxes")
	}
	if len(g.nodes) > 80 {
		return drawing{}, fmt.Errorf("%d boxes are too many for one diagram; show the 5 to 15 that matter", len(g.nodes))
	}
	return g.best(k, dir, wide), nil
}

// best lays the network out in the direction asked for, unless the other one fits the room
// so much better that it can be drawn a good deal larger.
func (g *network) best(k *look, dir string, wide float64) drawing {
	try := func(across bool) (d drawing, _ float64) {
		least := math.Inf(1)
		for i := range 8 {
			c := &network{groups: g.groups, nodes: slices.Clone(g.nodes), edges: slices.Clone(g.edges), try: i}
			if o := c.layout(k, across, dir == "RL" || dir == "BT"); c.cost < least-1 {
				d, least = o, c.cost
			}
		}
		return d, min(wide/d.w, 1/d.h)
	}
	across := dir == "LR" || dir == "RL"
	d, s := try(across)
	if o, t := try(!across); t > 1.35*s {
		d, s = o, t
	}
	if len(g.groups) < 2 { // a long chain is drawn like lines of writing, there and back
		for bands := 2; bands <= 4; bands++ {
			c := &network{groups: g.groups, nodes: slices.Clone(g.nodes), edges: slices.Clone(g.edges)}
			if o, ok := c.fold(k, bands); ok && min(wide/o.w, 1/o.h) > 1.25*s {
				d, s = o, min(wide/o.w, 1/o.h)
			}
		}
	}
	return d
}

// fold lays a chain out in so many bands, every other one running back. That works if
// connections stay within a band or lead from the end of one to the start of the next.
func (g *network) fold(k *look, bands int) (drawing, bool) {
	whole := &network{groups: g.groups, nodes: slices.Clone(g.nodes), edges: slices.Clone(g.edges)}
	n := len(g.nodes)
	whole.rank()
	ranks := 0
	for _, v := range whole.nodes[:n] {
		ranks = max(ranks, v.rank+1)
	}
	per := (ranks + bands - 1) / bands
	if per < 2 || ranks <= per*(bands-1) {
		return drawing{}, false
	}
	parts := make([]*network, bands)
	at := make([]int, n)
	for i := range parts {
		parts[i] = &network{groups: []string{""}}
	}
	for i, v := range g.nodes {
		p := parts[whole.nodes[i].rank/per]
		at[i] = len(p.nodes)
		p.nodes = append(p.nodes, v)
	}
	var between []edge
	for i, e := range g.edges {
		a, b := whole.nodes[e.a].rank, whole.nodes[e.b].rank
		if a/per == b/per {
			e.a, e.b = at[e.a], at[e.b]
			parts[a/per].edges = append(parts[a/per].edges, e)
			continue
		}
		if whole.edges[i].back {
			a, b = b, a
		}
		turns := a%per == per-1 && b == a+1
		around := bands == 2 && a == 0 && b == ranks-1
		if !turns && !around {
			return drawing{}, false
		}
		between = append(between, e)
	}
	var ds []drawing
	w := 0.0
	for _, p := range parts {
		for i := range p.nodes { // whatever leads out of the band does not hold a place in it
			p.nodes[i].rank = 0
		}
		ds = append(ds, p.layout(k, true, false))
		w = max(w, ds[len(ds)-1].w)
	}
	out := drawing{w: w}
	middle := make([]Box, n)
	const gap = 62
	for j, d := range ds {
		if j > 0 {
			out.h += gap
		}
		x := 0.0
		if j%2 == 1 { // it runs back: mirror where things are, not the things
			for i := range d.shapes {
				s := &d.shapes[i]
				s.X = d.w - s.X - s.W
				for q := range s.segs {
					for r := range s.segs[q].p {
						s.segs[q].p[r].X = d.w - s.segs[q].p[r].X
					}
				}
			}
			x = w - d.w
		}
		put := drawing{w: d.w, h: d.h, shapes: d.shapes}.into(Box{x, out.h, d.w, d.h}, 1)
		out.shapes = append(out.shapes, put...)
		for i := range g.nodes {
			if whole.nodes[i].rank/per != j {
				continue
			}
			v := parts[j].nodes[at[i]]
			b := Box{v.left, v.top, v.h, v.w} // it was laid out on its side
			if j%2 == 1 {
				b.X = d.w - b.X - b.W
			}
			b.X += x
			b.Y += out.h
			middle[i] = b
		}
		out.h += d.h
	}
	for _, e := range between {
		a, b := middle[e.a], middle[e.b]
		p, q := Pt{a.mid().X, a.bottom()}, Pt{b.mid().X, b.Y - 3}
		if a.Y > b.Y {
			p, q = Pt{a.mid().X, a.Y}, Pt{b.mid().X, b.bottom() + 3}
		}
		m := (q.Y - p.Y) / 2
		ink, w := k.ink.mix(k.ground, 0.42), 1.8
		if e.bold {
			ink, w = k.accent, 3.2
		}
		out.shapes = append(out.shapes, shape{kind: path, segs: []seg{move(p.X, p.Y), bend(Pt{p.X, p.Y + m}, Pt{q.X, q.Y - m}, q)}, line: ink, width: w, dash: e.dash, from: e.from, at: e.at, name: "Arrow"})
		if e.text != "" {
			ps := []para{{size: 15, lead: 1.2, ink: k.ink, align: center, runs: []run{{text: e.text}}}}
			w := min(k.fonts.widest(ps), 170) + 14
			out.shapes = append(out.shapes, shape{kind: rect, Box: Box{(p.X+q.X)/2 - w/2, (p.Y+q.Y)/2 - 12, w, 24}, round: 6, fill: k.ground.thin(0.92), text: ps, middle: true, name: "Label"})
		}
	}
	return out, true
}

const nodeText = 19

func (g *network) layout(k *look, across, reverse bool) drawing {
	for i := range g.nodes {
		n := &g.nodes[i]
		ps := []para{{size: nodeText, lead: 1.25, runs: []run{{text: n.text, bold: true}}}}
		w := min(k.fonts.widest(ps), 210)
		n.w, n.h = w+44, k.fonts.height(ps, w+2)+30
		switch n.shape {
		case "{":
			n.w, n.h = n.w*1.25+20, n.h*1.6+8
		case "((", "(((":
			n.w = max(n.w, n.h)
			n.h = n.w
		case "[(":
			n.h += 22
		}
		if across { // work as if ranks went down, and turn it at the end
			n.w, n.h = n.h, n.w
		}
	}
	g.rank()
	order := g.order()
	// Words on an edge need room between its ends.
	say := make([]float64, len(order)+1)
	for _, e := range g.edges {
		if e.text == "" || e.a == e.b {
			continue
		}
		ps := []para{{size: 15, runs: []run{{text: e.text}}}}
		need := k.fonts.height(ps, 172) + 46
		if across {
			need = min(k.fonts.widest(ps), 170) + 52
		}
		r := (g.nodes[e.a].rank + g.nodes[e.b].rank) / 2 // where the words will stand
		say[r] = max(say[r], need)
	}
	for i := range say {
		say[i] = max(say[i], 54)
	}
	if len(g.groups) > 2 && !across { // one frame above another, with its title
		for _, n := range g.nodes {
			if n.group > 0 && !n.dummy {
				say[n.rank] = max(say[n.rank], 70)
			}
		}
	}
	g.spread(order, say)
	room := 34.0
	if across { // the title stands beside the next one
		room = 60
	}
	g.part(order, room)
	g.cost = g.tangle()
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, n := range g.nodes {
		x0, y0, x1, y1 = min(x0, n.x-n.w/2), min(y0, n.y-n.h/2), max(x1, n.x+n.w/2), max(y1, n.y+n.h/2)
	}
	frames := g.frames(k, across, reverse)
	for _, f := range frames {
		x0, y0, x1, y1 = min(x0, f.X), min(y0, f.Y), max(x1, f.right()), max(y1, f.bottom())
	}
	const edgeRoom = 6
	x0, y0, x1, y1 = x0-edgeRoom, y0-edgeRoom, x1+edgeRoom, y1+edgeRoom
	turn := func(p Pt) Pt {
		if reverse {
			p.Y = y1 + y0 - p.Y
		}
		p = Pt{p.X - x0, p.Y - y0}
		if across {
			p.X, p.Y = p.Y, p.X
		}
		return p
	}
	box := func(b Box) Box {
		a, c := turn(Pt{b.X, b.Y}), turn(Pt{b.right(), b.bottom()})
		return Box{min(a.X, c.X), min(a.Y, c.Y), math.Abs(a.X - c.X), math.Abs(a.Y - c.Y)}
	}
	d := drawing{w: x1 - x0, h: y1 - y0}
	if across {
		d.w, d.h = d.h, d.w
	}
	for i, f := range frames {
		hue := k.series[(i)%len(k.series)]
		b := box(f.Box)
		d.shapes = append(d.shapes, shape{kind: rect, Box: b, round: 14, fill: k.ground.mix(hue, 0.07), line: k.ground.mix(hue, 0.4), width: 1.2, name: "Group"},
			shape{kind: words, Box: Box{b.X + 16, b.Y + 8, b.W - 32, 24}, name: "Group title", text: []para{{size: 15, ink: k.dim, runs: []run{{text: f.title, bold: true}}}}})
	}
	var labels []shape
	for _, e := range g.edges {
		d.shapes = append(d.shapes, g.wire(k, e, turn, across, &labels)...)
	}
	for i := range g.nodes {
		if n := &g.nodes[i]; !n.dummy {
			b := box(Box{n.x - n.w/2, n.y - n.h/2, n.w, n.h})
			n.left, n.top = b.X, b.Y
			d.shapes = append(d.shapes, g.draw(k, n, b)...)
		}
	}
	d.shapes = append(d.shapes, labels...)
	return d
}

// rank gives each node its row: below everything that leads to it. Circles are cut first.
func (g *network) rank() {
	state := make([]int, len(g.nodes))
	out := make([][]int, len(g.nodes))
	for i, e := range g.edges {
		out[e.a] = append(out[e.a], i)
	}
	var visit func(int)
	visit = func(n int) {
		state[n] = 1
		for _, i := range out[n] {
			if e := &g.edges[i]; state[e.b] == 1 {
				e.back = true
			} else if state[e.b] == 0 {
				visit(e.b)
			}
		}
		state[n] = 2
	}
	for n := range g.nodes {
		if state[n] == 0 {
			visit(n)
		}
	}
	ends := func(e edge) (int, int) {
		if e.back {
			return e.b, e.a
		}
		return e.a, e.b
	}
	for range g.nodes {
		changed := false
		for _, e := range g.edges {
			if a, b := ends(e); a != b && g.nodes[b].rank < g.nodes[a].rank+1 {
				g.nodes[b].rank = g.nodes[a].rank + 1
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	// What only leads somewhere belongs next to where it leads.
	for i := range g.nodes {
		least, starts := math.MaxInt, true
		for _, e := range g.edges {
			a, b := ends(e)
			if b == i && a != b {
				starts = false
			}
			if a == i && a != b {
				least = min(least, g.nodes[b].rank-1)
			}
		}
		if starts && least < math.MaxInt {
			g.nodes[i].rank = least
		}
	}
	for i := range g.edges {
		a, b := ends(g.edges[i])
		if a == b {
			continue
		}
		for r := g.nodes[a].rank + 1; r < g.nodes[b].rank; r++ {
			grp := 0
			if g.nodes[a].group == g.nodes[b].group {
				grp = g.nodes[a].group
			}
			g.nodes = append(g.nodes, node{dummy: true, rank: r, w: 14, h: 1, group: grp})
			g.edges[i].via = append(g.edges[i].via, len(g.nodes)-1)
		}
	}
}

func (g *network) links() (up, down [][]int) {
	up, down = make([][]int, len(g.nodes)), make([][]int, len(g.nodes))
	for _, e := range g.edges {
		a, b := e.a, e.b
		if e.back {
			a, b = b, a
		}
		if a == b {
			continue
		}
		for _, v := range append(slices.Clone(e.via), b) {
			down[a] = append(down[a], v)
			up[v] = append(up[v], a)
			a = v
		}
	}
	return up, down
}

// order puts each row into the order in which the fewest lines cross.
func (g *network) order() [][]int {
	rows := [][]int{}
	for i, n := range g.nodes {
		for len(rows) <= n.rank {
			rows = append(rows, nil)
		}
		rows[n.rank] = append(rows[n.rank], i)
	}
	up, down := g.links()
	pos := make([]float64, len(g.nodes))
	number := func() {
		for _, r := range rows {
			for i, n := range r {
				pos[n] = float64(i) - float64(len(r)-1)/2
			}
		}
	}
	if g.try&1 != 0 {
		for _, r := range rows {
			slices.Reverse(r)
		}
	}
	number()
	crossings := func() (c int) {
		for _, r := range rows {
			for i, a := range r {
				for _, b := range r[i+1:] {
					for _, x := range down[a] {
						for _, y := range down[b] {
							if pos[x] > pos[y] {
								c++
							}
						}
					}
				}
			}
		}
		return c
	}
	copyRows := func() (c [][]int) {
		for _, r := range rows {
			c = append(c, slices.Clone(r))
		}
		return c
	}
	bestRows, least := copyRows(), crossings()
	for sweep := range 24 {
		if least == 0 && sweep > 1 {
			break
		}
		next := up
		if sweep%2 == 1 {
			next = down
		}
		for i := range rows {
			r := rows[i]
			if sweep%2 == 1 {
				r = rows[len(rows)-1-i]
			}
			mean := map[int]float64{}
			group := map[int][2]float64{}
			for _, n := range r {
				m := pos[n]
				if len(next[n]) > 0 {
					m = 0
					for _, o := range next[n] {
						m += pos[o]
					}
					m /= float64(len(next[n]))
				}
				mean[n] = m
				s := group[g.nodes[n].group]
				group[g.nodes[n].group] = [2]float64{s[0] + m, s[1] + 1}
			}
			key := func(n int) float64 { // what belongs together stays together
				if j := g.nodes[n].group; j > 0 {
					return group[j][0] / group[j][1]
				}
				return mean[n]
			}
			slices.SortStableFunc(r, func(a, b int) int {
				d := key(a) - key(b)
				if g.nodes[a].group == g.nodes[b].group || d == 0 {
					d = mean[a] - mean[b]
				}
				switch {
				case d < 0:
					return -1
				case d > 0:
					return 1
				}
				return 0
			})
			for i, n := range r {
				pos[n] = float64(i) - float64(len(r)-1)/2
			}
		}
		if c := crossings(); c < least {
			bestRows, least = copyRows(), c
		}
	}
	return bestRows
}

// spread gives every node its place: rows one below the other, and in a row each as close
// as possible to what it is joined to.
func (g *network) spread(rows [][]int, gap []float64) {
	y := 0.0
	for i, r := range rows {
		h := 0.0
		for _, n := range r {
			h = max(h, g.nodes[n].h)
		}
		x := 0.0
		for j, n := range r {
			if j > 0 {
				x += g.apart(r[j-1], n)
			}
			g.nodes[n].x, g.nodes[n].y = x, y+h/2
		}
		for _, n := range r {
			g.nodes[n].x -= x / 2
		}
		y += h + gap[i]
	}
	up, down := g.links()
	for sweep := range 40 {
		for i := range rows {
			r := rows[i]
			if sweep%2 == 1 {
				r = rows[len(rows)-1-i]
			}
			want := make([]float64, len(r))
			for j, n := range r {
				near := up[n]
				if sweep%2 == 1 && len(down[n]) > 0 || len(near) == 0 {
					near = down[n]
				}
				if sweep > 30 {
					near = append(slices.Clone(up[n]), down[n]...)
				}
				if len(near) == 0 {
					want[j] = g.nodes[n].x
					continue
				}
				var xs, thin []float64 // a box counts, a line that passes only if there is no box
				for _, o := range near {
					if g.nodes[o].dummy && g.try&2 == 0 {
						thin = append(thin, g.nodes[o].x)
					} else {
						xs = append(xs, g.nodes[o].x)
					}
				}
				if len(xs) == 0 {
					xs = thin
				}
				slices.Sort(xs)
				m := len(xs) / 2
				want[j] = xs[m]
				if len(xs)%2 == 0 {
					want[j] = (xs[m-1] + xs[m]) / 2
				}
			}
			g.settle(r, want)
		}
	}
}

// tangle adds up how far lines go sideways, and a good deal for each that crosses another
// or runs behind a box.
func (g *network) tangle() (sum float64) {
	type piece struct{ a, b int }
	var ps []piece
	for _, e := range g.edges {
		a, b := e.a, e.b
		if e.back {
			a, b = b, a
		}
		if a == b {
			continue
		}
		for _, v := range append(slices.Clone(e.via), b) {
			ps = append(ps, piece{a, v})
			a = v
		}
	}
	for i, p := range ps {
		a, b := &g.nodes[p.a], &g.nodes[p.b]
		sum += math.Abs(a.x - b.x)
		for _, q := range ps[i+1:] {
			c, d := &g.nodes[q.a], &g.nodes[q.b]
			if c.rank == a.rank && (a.x-c.x)*(b.x-d.x) < 0 {
				sum += 150
			}
		}
		for j := range g.nodes {
			n := &g.nodes[j]
			if j == p.a || j == p.b || n.dummy || n.rank != a.rank && n.rank != b.rank {
				continue
			}
			top, bottom := n.y-n.h/2, n.y+n.h/2
			for t := 0.1; t < 1; t += 0.1 { // along the curve as it is drawn
				y0, y1 := a.y+a.h/2, b.y-b.h/2
				y := y0 + (y1-y0)*(t*t*t+3*t*t*(1-t)*0.5+3*t*(1-t)*(1-t)*0.5)
				x := a.x + (b.x-a.x)*(t*t*t+3*t*t*(1-t))
				if y > top-4 && y < bottom+4 && math.Abs(x-n.x) < n.w/2+4 {
					sum += 400
					break
				}
			}
		}
	}
	return sum
}

func (g *network) apart(a, b int) float64 {
	s := 26.0
	if g.nodes[a].group != g.nodes[b].group {
		s += 26
	}
	return (g.nodes[a].w+g.nodes[b].w)/2 + s
}

// part moves groups beside each other where they would overlap, and what does not belong
// to a group out of it.
func (g *network) part(rows [][]int, pad float64) {
	if len(g.groups) < 2 {
		return
	}
	type span struct {
		x0, x1 float64
		r0, r1 int
		n      int
	}
	for round := range 30 {
		spans := make([]span, len(g.groups))
		for i := range spans {
			spans[i] = span{math.Inf(1), math.Inf(-1), math.MaxInt, -1, 0}
		}
		for _, n := range g.nodes {
			if s := &spans[n.group]; n.group > 0 && !n.dummy {
				s.x0, s.x1, s.r0, s.r1 = min(s.x0, n.x-n.w/2), max(s.x1, n.x+n.w/2), min(s.r0, n.rank), max(s.r1, n.rank)
				s.n++
			}
		}
		moved := false
		push := make([]float64, len(spans))
		for i := 1; i < len(spans); i++ {
			for j := i + 1; j < len(spans); j++ {
				a, b := i, j
				if spans[i].x0+spans[i].x1 > spans[j].x0+spans[j].x1 {
					a, b = j, i
				}
				if g.try&4 != 0 && round == 0 { // the other way about
					a, b = b, a
				}
				p, q := spans[a], spans[b]
				if p.n == 0 || q.n == 0 || p.r0 > q.r1 || q.r0 > p.r1 {
					continue
				}
				if d := p.x1 + pad - q.x0; d > 0.5 {
					push[a] -= d / 2
					push[b] += d / 2
					moved = true
				}
			}
		}
		for i := range g.nodes {
			n := &g.nodes[i]
			n.x += push[n.group]
			for j, s := range spans {
				if j == 0 || j == n.group || s.n == 0 || n.dummy || n.rank < s.r0 || n.rank > s.r1 {
					continue
				}
				if l, r := s.x0-pad/2-n.w/2, s.x1+pad/2+n.w/2; n.group == 0 && n.x > l+0.5 && n.x < r-0.5 {
					if n.x-l < r-n.x {
						n.x = l
					} else {
						n.x = r
					}
					moved = true
				}
			}
		}
		if !moved {
			return
		}
		for _, r := range rows {
			slices.SortStableFunc(r, func(a, b int) int {
				switch d := g.nodes[a].x - g.nodes[b].x; {
				case d < 0:
					return -1
				case d > 0:
					return 1
				}
				return 0
			})
			want := make([]float64, len(r))
			for i, n := range r {
				want[i] = g.nodes[n].x
			}
			g.settle(r, want)
		}
	}
}

// settle moves a row to where its nodes want to be, keeping order and distance: those that
// push each other meet in the middle.
func (g *network) settle(r []int, want []float64) {
	type cluster struct {
		sum, n, x float64
		from      int
	}
	off := make([]float64, len(r)) // of each node if all stood as close as they may
	for i := 1; i < len(r); i++ {
		off[i] = off[i-1] + g.apart(r[i-1], r[i])
	}
	var cs []cluster
	for i := range r {
		cs = append(cs, cluster{want[i] - off[i], 1, want[i] - off[i], i})
		for n := len(cs); n > 1 && cs[n-1].x < cs[n-2].x; n = len(cs) {
			a, b := cs[n-2], cs[n-1]
			cs = append(cs[:n-2], cluster{a.sum + b.sum, a.n + b.n, (a.sum + b.sum) / (a.n + b.n), a.from})
		}
	}
	for i, c := range cs {
		end := len(r)
		if i+1 < len(cs) {
			end = cs[i+1].from
		}
		for j := c.from; j < end; j++ {
			g.nodes[r[j]].x = c.x + off[j]
		}
	}
}

type frame struct {
	Box
	title string
}

// frames are drawn around what belongs together.
func (g *network) frames(k *look, across, reverse bool) (out []frame) {
	for i, t := range g.groups[1:] {
		b := Box{X: math.Inf(1), Y: math.Inf(1)}
		x1, y1 := math.Inf(-1), math.Inf(-1)
		for _, n := range g.nodes {
			if n.group == i+1 && !n.dummy {
				b.X, b.Y, x1, y1 = min(b.X, n.x-n.w/2), min(b.Y, n.y-n.h/2), max(x1, n.x+n.w/2), max(y1, n.y+n.h/2)
			}
		}
		if math.IsInf(b.X, 1) {
			continue
		}
		const pad, head = 14, 24
		b = Box{b.X - pad, b.Y - pad, x1 - b.X + 2*pad, y1 - b.Y + 2*pad}
		if across {
			b.X -= head
			b.W += head
		} else {
			if !reverse {
				b.Y -= head
			}
			b.H += head
		}
		out = append(out, frame{b, t})
	}
	return out
}

// wire draws a connection as a curve that leaves and arrives straight.
func (g *network) wire(k *look, e edge, turn func(Pt) Pt, across bool, labels *[]shape) []shape {
	ink, w := k.ink.mix(k.ground, 0.42), 1.8
	if e.bold {
		ink, w = k.accent, 3.2
	}
	a, b := &g.nodes[e.a], &g.nodes[e.b]
	if e.a == e.b { // to itself
		r, t := a.x+a.w/2, a.y
		p := []Pt{{r, t - 10}, {r + 46, t - 26}, {r + 46, t + 26}, {r, t + 10}}
		for i := range p {
			p[i] = turn(p[i])
		}
		return []shape{{kind: path, segs: []seg{move(p[0].X, p[0].Y), bend(p[1], p[2], p[3])}, line: ink, width: w, dash: e.dash, at: true, name: "Arrow"}}
	}
	if e.back {
		a, b = b, a
	}
	// Several connections on one side of a box share it, in the order of where they go.
	port := func(n *node, other float64, down bool) float64 {
		type to struct{ x float64 }
		var xs []float64
		for _, o := range g.edges {
			p, q := &g.nodes[o.a], &g.nodes[o.b]
			if o.a == o.b {
				continue
			}
			if o.back {
				p, q = q, p
			}
			switch {
			case down && p == n:
				if len(o.via) > 0 {
					q = &g.nodes[o.via[0]]
				}
				xs = append(xs, q.x)
			case !down && q == n:
				if len(o.via) > 0 {
					p = &g.nodes[o.via[len(o.via)-1]]
				}
				xs = append(xs, p.x)
			}
		}
		slices.Sort(xs)
		if n.shape == "{" || n.shape == "((" || len(xs) < 2 {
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
	first, last := b.x, a.x
	if n := len(e.via); n > 0 {
		first, last = g.nodes[e.via[0]].x, g.nodes[e.via[n-1]].x
	}
	pts := []Pt{{port(a, first, true), a.y + a.h/2}}
	for _, v := range e.via {
		pts = append(pts, Pt{g.nodes[v].x, g.nodes[v].y})
	}
	pts = append(pts, Pt{port(b, last, false), b.y - b.h/2})
	n := len(pts)
	// The arrow stops just short of the box.
	if e.from || e.back {
		pts[0].Y += 3
	}
	pts[n-1].Y -= 3
	at := func(i int) Pt { return turn(pts[i]) }
	segs := []seg{move(at(0).X, at(0).Y)}
	for i := 1; i < n; i++ {
		p, q := pts[i-1], pts[i]
		d := (q.Y - p.Y) * 0.5
		c1, c2 := Pt{p.X, p.Y + d}, Pt{q.X, q.Y - d}
		if i > 1 { // pass through without a corner
			s := (pts[i].X - pts[i-2].X) / max(pts[i].Y-pts[i-2].Y, 1)
			c1 = Pt{p.X + s*d*0.7, p.Y + d*0.7}
		}
		if i < n-1 {
			s := (pts[i+1].X - pts[i-1].X) / max(pts[i+1].Y-pts[i-1].Y, 1)
			c2 = Pt{q.X - s*d*0.7, q.Y - d*0.7}
		}
		segs = append(segs, bend(turn(c1), turn(c2), at(i)))
	}
	s := shape{kind: path, segs: segs, line: ink, width: w, dash: e.dash, from: e.from, at: e.at, name: "Arrow"}
	if e.back {
		s.from, s.at = s.at, s.from
	}
	if e.text != "" {
		ps := []para{{size: 15, lead: 1.2, ink: k.ink, align: center, runs: []run{{text: e.text}}}}
		w := min(k.fonts.widest(ps), 170) + 4
		h := k.fonts.height(ps, w)
		i := (n - 1) / 2
		p, q := pts[i], pts[i+1]
		c := turn(Pt{(p.X + q.X) / 2, (p.Y + q.Y) / 2})
		*labels = append(*labels, shape{kind: rect, Box: Box{c.X - w/2 - 5, c.Y - h/2 - 2, w + 10, h + 4}, round: 6, fill: k.ground.thin(0.92), text: ps, middle: true, name: "Label"})
	}
	return []shape{s}
}

func (g *network) draw(k *look, n *node, b Box) []shape {
	fill, edgeInk, ink := k.card, k.accent.mix(k.ground, 0.25), k.ink
	tinted := func(c Ink) { fill, edgeInk = k.ground.mix(c, map[bool]float64{true: 0.28, false: 0.14}[k.dark]), c }
	switch {
	case n.shape == "([" || n.shape == "((":
		fill, edgeInk, ink = k.accent, k.accent, k.onAccent
	case n.shape == "{" || n.shape == "{{":
		tinted(k.series[3])
	case n.shape == "[(":
		tinted(k.series[2])
	case n.group > 0:
		tinted(k.series[(n.group-1)%len(k.series)])
	case n.branch > 0:
		tinted(k.series[(n.branch-1)%len(k.series)])
	}
	s := shape{kind: rect, Box: b, round: 10, fill: fill, line: edgeInk, width: 1.6, middle: true, name: clip(n.text, 40),
		text: []para{{size: nodeText, lead: 1.25, ink: ink, align: center, runs: []run{{text: n.text, bold: true}}}}}
	m := b.mid()
	switch n.shape {
	case "(", "([":
		s.round = b.H / 2
	case "((", "(((":
		s.kind = oval
	case "{":
		s.kind, s.segs = path, []seg{move(m.X, b.Y), line(b.right(), m.Y), line(m.X, b.bottom()), line(b.X, m.Y), shut}
	case "{{":
		q := b.H / 3
		s.kind, s.segs = path, []seg{move(b.X+q, b.Y), line(b.right()-q, b.Y), line(b.right(), m.Y), line(b.right()-q, b.bottom()), line(b.X+q, b.bottom()), line(b.X, m.Y), shut}
	case "[/", "[\\":
		q := b.H / 4
		s.kind, s.segs = path, []seg{move(b.X+q, b.Y), line(b.right(), b.Y), line(b.right()-q, b.bottom()), line(b.X, b.bottom()), shut}
	case "[(":
		const r = 9
		q := b.W / 2 * round
		wall := []seg{move(b.X, b.Y+r), bend(Pt{b.X, b.Y + r - r*round}, Pt{m.X - q, b.Y}, Pt{m.X, b.Y}), bend(Pt{m.X + q, b.Y}, Pt{b.right(), b.Y + r - r*round}, Pt{b.right(), b.Y + r}),
			line(b.right(), b.bottom()-r), bend(Pt{b.right(), b.bottom() - r + r*round}, Pt{m.X + q, b.bottom()}, Pt{m.X, b.bottom()}), bend(Pt{m.X - q, b.bottom()}, Pt{b.X, b.bottom() - r + r*round}, Pt{b.X, b.bottom() - r}), shut}
		lid := []seg{move(b.X, b.Y+r), bend(Pt{b.X, b.Y + r + r*round}, Pt{m.X - q, b.Y + 2*r}, Pt{m.X, b.Y + 2*r}), bend(Pt{m.X + q, b.Y + 2*r}, Pt{b.right(), b.Y + r + r*round}, Pt{b.right(), b.Y + r})}
		s.kind, s.segs = path, wall
		t := s
		t.kind, t.fill, t.line, t.Box, t.segs = words, Ink{}, Ink{}, Box{b.X, b.Y + r, b.W, b.H - r}, nil
		s.text = nil
		return []shape{s, {kind: path, segs: lid, line: edgeInk, width: 1.6, name: "Lid"}, t}
	}
	s.Box = b
	return []shape{s}
}

// mind draws a tree given by how far its lines are set in.
func mind(k *look, ls []string, wide float64) (drawing, error) {
	g := &network{byID: map[string]int{}, groups: []string{""}}
	type level struct{ in, node int }
	var above []level
	top := 0
	for _, l := range ls {
		in := len(l) - len(strings.TrimLeft(l, " \t"))
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "::") {
			continue
		}
		for _, f := range forms {
			if i := strings.Index(t, f[0]); i >= 0 && strings.HasSuffix(t, f[1]) && len(t) > i+len(f[0])+len(f[1]) {
				t = t[i+len(f[0]) : len(t)-len(f[1])]
				break
			}
		}
		for len(above) > 0 && above[len(above)-1].in >= in {
			above = above[:len(above)-1]
		}
		form := "("
		if len(g.nodes) == 0 {
			form = "(["
		}
		n := g.node(fmt.Sprint(len(g.nodes)), unquote(t), form, 0)
		if len(above) > 0 {
			up := above[len(above)-1].node
			if g.nodes[n].branch = g.nodes[up].branch; up == 0 {
				top++
				g.nodes[n].branch = top
			}
			g.edges = append(g.edges, edge{a: up, b: n})
		}
		above = append(above, level{in, n})
	}
	if len(g.nodes) == 0 {
		return drawing{}, fmt.Errorf("the diagram is empty")
	}
	return g.best(k, "LR", wide), nil
}
