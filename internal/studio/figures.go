package studio

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// entry is a line of a figure: a name, and what there is to say about it.
type entry struct {
	name, more, icon string
	key              bool
}

func entries(ls []string) (out []entry) {
	for _, l := range ls {
		t := strings.TrimSpace(l)
		if m := isItem.FindStringSubmatch(t); m != nil {
			t = m[3]
		}
		var e entry
		e.key, e.icon, t = marks(t)
		name, more, _ := strings.Cut(t, ":")
		e.name, e.more = bare(unquote(name)), bare(strings.TrimSpace(more))
		if e.name != "" && !(strings.EqualFold(e.name, "title") && len(out) == 0) {
			out = append(out, e)
		}
	}
	return out
}

// figure draws ideas that boxes and arrows do not show well.
func figure(k *look, kind string, ls []string, wide float64) (drawing, error) {
	es := entries(ls)
	least, most := 2, 8
	if kind == "venn" {
		es, both := overlaps(es)
		if len(es) < 2 || len(es) > 3 {
			return drawing{}, fmt.Errorf("a venn diagram has 2 or 3 sets, one on each line, and lines such as \"A & B: what they share\"")
		}
		return venn(k, es, both), nil
	}
	if kind == "cycle" {
		least = 3
	}
	if len(es) < least || len(es) > most {
		return drawing{}, fmt.Errorf("%s: give %d to %d lines such as \"Name: a few words\"", kind, least, most)
	}
	switch kind {
	case "cycle":
		g := &network{byID: map[string]int{}, groups: []string{""}}
		for i, e := range es {
			t := e.name
			if e.more != "" {
				t += "\n" + e.more
			}
			n := g.node(fmt.Sprint(i), t, "(", 0)
			g.nodes[n].key, g.nodes[n].icon = e.key, e.icon
			g.edges = append(g.edges, edge{a: i, b: (i + 1) % len(es), at: true})
		}
		d, _ := g.ring(k, wide)
		return d, nil
	case "layers":
		return layers(k, es), nil
	}
	return wedges(k, es, kind == "funnel"), nil
}

// shades are n steps of the accent, or the accent for the key one and quiet ones else.
func (k *look) shades(es []entry) []Ink {
	out := make([]Ink, len(es))
	chosen := slices.ContainsFunc(es, func(e entry) bool { return e.key })
	for i, e := range es {
		switch {
		case e.key:
			out[i] = k.accent
		case chosen:
			out[i] = k.ground.mix(k.accent, 0.24)
		case k.style.box == tinted:
			out[i] = k.tone(i)
		default:
			out[i] = k.accent.mix(k.ground, 0.62*float64(i)/float64(max(len(es)-1, 1)))
		}
	}
	return out
}

func (k *look) say(s string, size float64, b Box, a align, ink Ink, bold bool, step int) shape {
	return shape{kind: words, Box: b, middle: true, name: "Text", step: step, text: []para{{size: size, lead: 1.25, ink: ink, align: a, runs: []run{{text: s, bold: bold}}}}}
}

// wedges are the slices of a funnel, or of a pyramid.
func wedges(k *look, es []entry, funnel bool) drawing {
	const w, gap = 470.0, 5.0
	n := float64(len(es))
	h := min(max(76, 430/n), 118.0)
	full := h * n
	ink := k.shades(es)
	half := func(y float64) float64 { // the width at this height
		if funnel {
			return w / 2 * (1 - 0.66*y/full)
		}
		return w / 2 * y / full
	}
	var out []shape
	side := 0.0
	for i, e := range es {
		y0, y1 := float64(i)*h, float64(i+1)*h-gap
		a, b := half(y0), half(y1)
		st := i + 1
		s := shape{kind: path, fill: ink[i], step: st, name: e.name, segs: []seg{move(w/2-a, y0), line(w/2+a, y0), line(w/2+b, y1), line(w/2-b, y1), shut}}
		out = append(out, s)
		on := readable(ink[i])
		// The name stands inside if there is room for it, or else beside.
		x := w/2 + (a+b)/2 + 14
		if !funnel {
			x = w/2 + b + 16
		}
		room := 2 * min(a, b) * 0.86
		if !funnel {
			room = 2 * half((y0+2*y1)/3) * 0.8
		}
		sign := 0.0
		if findIcon(e.icon) != nil {
			sign = 36
		}
		size := 21.0
		tw := wide(k.fonts.strong, e.name, size)
		in := tw+sign <= room
		mid := (y0 + y1) / 2
		if !funnel {
			mid += h * 0.08
		}
		var beside []para
		if in {
			l := w/2 - (tw+sign)/2
			if v, ok := k.icon(e.icon, Box{l, mid - 14, 28, 28}, on, st); ok {
				out = append(out, v)
				l += sign
			}
			out = append(out, k.say(e.name, size, Box{l - 2, y0, tw + 6, 2*mid - 2*y0}, center, on, true, st))
		} else {
			if v, ok := k.icon(e.icon, Box{w/2 - 14, mid - 12, 28, 28}, on, st); ok && min(a, b) > 20 {
				out = append(out, v)
			}
			beside = append(beside, para{size: 20, lead: 1.25, ink: k.ink, runs: []run{{text: e.name, bold: true}}})
		}
		if e.more != "" {
			beside = append(beside, para{size: 18, lead: 1.32, gap: 2, ink: k.dim, runs: []run{{text: e.more}}})
		}
		if beside == nil {
			continue
		}
		const col = w + 34 // all of what stands beside begins here
		bw := min(k.fonts.widest(beside)+4, 330)
		side = max(side, bw)
		for k.fonts.height(beside, bw) > 2*mid-2*y0+8 && beside[0].size > 9 {
			for i := range beside {
				beside[i].size *= 0.95
			}
		}
		out = append(out, shape{kind: path, segs: []seg{move(x-8, mid), line(col-12, mid)}, line: k.dim.mix(k.ground, 0.45), width: 1.4, name: "Line", step: st},
			shape{kind: words, Box: Box{col, y0 - 4, bw, 2*mid - 2*y0 + 8}, middle: true, text: beside, name: "Text", step: st})
	}
	d := drawing{w: w, h: full - gap, shapes: out}
	if side > 0 {
		d.w = w + 34 + side
	}
	return d
}

// layers lie one on another, the first on top.
func layers(k *look, es []entry) drawing {
	const w, gap, h = 860.0, 10.0, 84.0
	ink := k.shades(es)
	names := 0.0
	for _, e := range es {
		names = max(names, wide(k.fonts.strong, e.name, 22))
	}
	names = min(names+10, w*0.42)
	var out []shape
	for i, e := range es {
		st := i + 1
		b := Box{0, float64(i) * (h + gap), w, h}
		on := readable(ink[i])
		out = append(out, shape{kind: rect, Box: b, round: min(k.style.corner, 14), fill: ink[i], name: e.name, step: st})
		x := 28.0
		if v, ok := k.icon(e.icon, Box{x, b.Y + h/2 - 16, 32, 32}, on, st); ok {
			out = append(out, v)
			x += 50
		}
		if e.more == "" {
			out = append(out, k.say(e.name, 22, Box{x, b.Y, w - x - 28, h}, left, on, true, st))
			continue
		}
		out = append(out, k.say(e.name, 22, Box{x, b.Y, names, h}, left, on, true, st),
			k.say(e.more, 18, Box{x + names + 28, b.Y, w - x - names - 56, h}, left, on, false, st))
	}
	return drawing{w: w, h: float64(len(es))*(h+gap) - gap, shapes: out}
}

// overlaps takes lines such as "A & B: both" out of the list.
func overlaps(es []entry) (sets []entry, both map[string]string) {
	both = map[string]string{}
	for _, e := range es {
		if strings.Contains(e.name, "&") {
			var at []string
			for _, p := range strings.Split(e.name, "&") {
				at = append(at, strings.ToLower(strings.TrimSpace(p)))
			}
			slices.Sort(at)
			both[strings.Join(at, "&")] = e.more
		} else {
			sets = append(sets, e)
		}
	}
	return sets, both
}

func venn(k *look, es []entry, both map[string]string) drawing {
	r := 170.0
	ms := []Pt{{r, r}, {r * 2.16, r}}
	if len(es) == 3 {
		ms = []Pt{{r, r}, {r * 2.1, r}, {r * 1.55, r * 1.95}}
	}
	mid := Pt{}
	for _, m := range ms {
		mid.X += m.X / float64(len(ms))
		mid.Y += m.Y / float64(len(ms))
	}
	d := drawing{w: r * 3.16, h: 2 * r}
	if len(es) == 3 {
		d.w, d.h = r*3.1, r*2.95
	}
	inks := []Ink{k.accent, k.apart[0], k.apart[1]}
	words_ := func(ps []para, m Pt, w float64, st int) {
		h := k.fonts.height(ps, w)
		d.shapes = append(d.shapes, shape{kind: words, Box: Box{m.X - w/2, m.Y - h/2, w, h}, text: ps, middle: true, name: "Text", step: st})
	}
	for i, m := range ms {
		d.shapes = append(d.shapes, shape{kind: oval, Box: Box{m.X - r, m.Y - r, 2 * r, 2 * r}, fill: inks[i].thin(0.26), line: inks[i], width: 2.2, name: es[i].name, step: i + 1})
	}
	names := make([]string, len(es))
	for i, e := range es {
		names[i] = strings.ToLower(e.name)
		m := ms[i]
		f := 0.42 // out from the middle of all
		if len(es) == 3 {
			f = 0.36
		}
		l := dist(m, mid)
		p := Pt{m.X + (m.X-mid.X)/l*r*f, m.Y + (m.Y-mid.Y)/l*r*f}
		ps := []para{{size: 21, lead: 1.22, ink: k.ink, align: center, runs: []run{{text: e.name, bold: true}}}}
		if e.more != "" {
			ps = append(ps, para{size: 15.5, lead: 1.3, gap: 3, ink: k.ink.mix(k.ground, 0.12), align: center, runs: []run{{text: e.more}}})
		}
		if v, ok := k.icon(e.icon, Box{p.X - 15, p.Y - k.fonts.height(ps, r*1.02)/2 - 36, 30, 30}, k.ink, i+1); ok {
			d.shapes = append(d.shapes, v)
		}
		words_(ps, p, r*1.02, i+1)
	}
	st := len(es)
	for key, say := range both {
		in := strings.Split(key, "&")
		var c Pt
		n := 0.0
		for i, m := range ms {
			if slices.Contains(in, names[i]) {
				c.X, c.Y, n = c.X+m.X, c.Y+m.Y, n+1
			}
		}
		if n < 2 || say == "" {
			continue
		}
		c.X, c.Y = c.X/n, c.Y/n
		w := r * 0.72
		if len(es) == 3 {
			w = r * 0.56
			if n == 2 { // clear of the part that all three share
				l := dist(c, mid)
				c.X, c.Y = c.X+(c.X-mid.X)/l*r*0.2, c.Y+(c.Y-mid.Y)/l*r*0.2
			}
		}
		words_([]para{{size: 16, lead: 1.22, ink: k.ink, align: center, runs: []run{{text: say, bold: true}}}}, c, w, st+1)
	}
	return d
}

var (
	axis    = regexp.MustCompile(`(?i)^([xy])-axis\s+(.*?)(?:\s*--+>\s*(.*))?$`)
	quarter = regexp.MustCompile(`(?i)^quadrant-([1-4])\s+(.*)$`)
	spot    = regexp.MustCompile(`^(.+?)(?::::\w+)?\s*:\s*\[\s*([\d.]+)\s*,\s*([\d.]+)\s*\]`)
)

// quadrant sets things into a square by two measures.
func quadrant(k *look, ls []string, wide float64) (drawing, error) {
	var names [4]string // right top, left top, left bottom, right bottom
	var ends [2][2]string
	type dot struct {
		entry
		x, y float64
	}
	var dots []dot
	for _, l := range ls {
		t := strings.TrimSpace(l)
		if m := axis.FindStringSubmatch(t); m != nil {
			i := map[string]int{"x": 0, "y": 1}[strings.ToLower(m[1])]
			ends[i] = [2]string{unquote(m[2]), unquote(m[3])}
		} else if m := quarter.FindStringSubmatch(t); m != nil {
			names[m[1][0]-'1'] = unquote(m[2])
		} else if m := spot.FindStringSubmatch(t); m != nil {
			var d dot
			d.key, d.icon, d.name = marks(m[1])
			d.name = unquote(d.name)
			d.x, _ = strconv.ParseFloat(m[2], 64)
			d.y, _ = strconv.ParseFloat(m[3], 64)
			d.x, d.y = min(max(d.x, 0), 1), min(max(d.y, 0), 1)
			dots = append(dots, d)
		}
	}
	if len(dots) == 0 && names == [4]string{} {
		return drawing{}, fmt.Errorf("a quadrantChart has lines such as \"x-axis Low --> High\", \"quadrant-1 Do now\" and \"Name: [0.3, 0.8]\"")
	}
	h := 470.0
	w := h * min(max(wide*0.95, 1), 1.75)
	const in, foot, gap = 34.0, 34.0, 6.0
	d := drawing{w: in + w, h: h + foot}
	for i, n := range names {
		b := Box{in, 0, (w - gap) / 2, (h - gap) / 2}
		if i == 0 || i == 3 {
			b.X += (w + gap) / 2
		}
		if i > 1 {
			b.Y += (h + gap) / 2
		}
		fill := k.card
		if i == 0 {
			fill = k.ground.mix(k.accent, 0.16)
		}
		d.shapes = append(d.shapes, shape{kind: rect, Box: b, round: min(k.style.corner, 14), fill: fill, name: "Quarter"})
		if n != "" {
			d.shapes = append(d.shapes, shape{kind: words, Box: Box{b.X + 16, b.Y + 12, b.W - 32, 26}, name: "Quarter title", text: []para{{size: 17, lead: 1.2, ink: k.dim, runs: []run{{text: n, bold: true}}}}})
		}
	}
	low, high := func(b Box) shape { return k.say(ends[0][0], 16, b, left, k.dim, false, 0) }, k.say(ends[0][1], 16, Box{in + w/2, h + 6, w / 2, 26}, right, k.dim, false, 0)
	if ends[0][0] != "" {
		d.shapes = append(d.shapes, low(Box{in, h + 6, w / 2, 26}))
	}
	if ends[0][1] != "" {
		d.shapes = append(d.shapes, high)
	}
	d.shapes = append(d.shapes, shape{kind: path, segs: []seg{move(in, h+4), line(in+w, h+4)}, line: k.dim, width: 1.6, at: true, name: "Axis"},
		shape{kind: path, segs: []seg{move(in-5, h), line(in-5, 0)}, line: k.dim, width: 1.6, at: true, name: "Axis"})
	// What the upright axis means stands beside its ends.
	side := 0.0
	for _, s := range ends[1] {
		side = max(side, k.fonts.widest([]para{{size: 16, runs: []run{{text: s}}}}))
	}
	if side = min(side, 120); side > 0 {
		for i := range d.shapes {
			d.shapes[i].shift(side-14, 0)
		}
		d.w += side - 14
		if ends[1][1] != "" {
			d.shapes = append(d.shapes, k.say(ends[1][1], 16, Box{0, 0, side + 2, 44}, right, k.dim, false, 0))
		}
		if ends[1][0] != "" {
			d.shapes = append(d.shapes, k.say(ends[1][0], 16, Box{0, h - 44, side + 2, 44}, right, k.dim, false, 0))
		}
	}
	x0 := d.w - w
	chosen := slices.ContainsFunc(dots, func(d dot) bool { return d.key })
	var taken []Box
	free := func(b Box) bool {
		return b.X > x0 && b.right() < d.w && b.Y > 0 && b.bottom() < h && !slices.ContainsFunc(taken, func(o Box) bool {
			return b.X < o.right() && o.X < b.right() && b.Y < o.bottom() && o.Y < b.bottom()
		})
	}
	at := func(p dot) Pt { return Pt{x0 + 14 + p.x*(w-28), 14 + (1-p.y)*(h-28)} }
	for _, p := range dots {
		m := at(p)
		taken = append(taken, Box{m.X - 11, m.Y - 11, 22, 22})
	}
	for _, s := range d.shapes {
		if s.name == "Quarter title" {
			s.W = min(s.W, k.fonts.widest(s.text))
			taken = append(taken, s.Box)
		}
	}
	for i, p := range dots {
		m := at(p)
		r, ink := 9.0, k.accent
		if chosen && !p.key {
			ink = k.dim
		} else if p.key {
			r = 12
		}
		d.shapes = append(d.shapes, shape{kind: oval, Box: Box{m.X - r, m.Y - r, 2 * r, 2 * r}, fill: ink, line: k.ground, width: 2, name: p.name, step: i + 1})
		t := k.say(p.name, 16, Box{}, left, k.ink, true, i+1)
		tw := min(k.fonts.widest(t.text)+4, w/2)
		where := []Box{{m.X + r + 6, m.Y - 11, tw, 22}, {m.X - r - 6 - tw, m.Y - 11, tw, 22}, {m.X - tw/2, m.Y - r - 25, tw, 22}, {m.X - tw/2, m.Y + r + 4, tw, 22}}
		t.Box = where[0]
		for _, b := range where {
			if free(b) {
				t.Box = b
				break
			}
		}
		t.X = math.Max(x0+4, math.Min(t.X, d.w-tw-4))
		taken = append(taken, t.Box)
		d.shapes = append(d.shapes, t)
	}
	return d, nil
}
