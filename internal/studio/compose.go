package studio

import (
	"fmt"
	"slices"
	"strings"
)

// composer arranges what a page says. Which arrangement it takes follows from what there
// is: a list of figures becomes tiles, numbered points become steps, a photo fills a side.
type composer struct {
	k     *look
	f     *fonts
	pics  map[pictureRef]*Picture
	name  string // of the whole
	steps int
	lost  []string // what a template has no place for
}

func (c *composer) next() int { c.steps++; return c.steps }

func (c *composer) margin() float64 { return min(72, c.k.w*0.07) }

// heading is a title made small enough for so many lines.
func (c *composer) heading(s string, size, width float64, lines int, ink Ink) []para {
	for {
		ps := []para{{size: size, lead: 1.14, ink: ink, head: true, runs: []run{{text: s, bold: true}}}}
		long := 0.0
		for _, w := range strings.Fields(s) {
			long = max(long, wide(c.f.head, w, size))
		}
		if rows, _ := c.f.lay(ps, width*0.97); size < 20 || len(rows) <= lines && long < width*0.97 {
			return ps
		}
		size *= 0.94
	}
}

// frame puts a picture into a box: a photo fills it, a drawing is shown whole on white.
func frameOf(k *look, q *Picture, b Box, round float64, step int) []shape {
	if !q.drawn {
		return []shape{{kind: photo, Box: b, pic: q, round: round, name: q.Title, step: step}}
	}
	s := []shape{{kind: rect, Box: b, round: round, fill: white, name: "Panel", step: step}, {kind: photo, Box: b.in(min(18, b.W*0.05)), pic: q, whole: true, name: q.Title, step: step}}
	if !k.dark {
		s[0].line, s[0].width = k.hair, 1.2
	}
	return s
}

// gallery shows pictures and little else.
func (c *composer) gallery(p *page, title string, pics []*Picture, refs []pictureRef, body []run) {
	k, m := c.k, c.margin()
	if len(pics) == 1 && !pics[0].drawn {
		p.ground = k.deep
		clear, shade := k.deep.thin(0), k.deep.thin(0.94)
		p.add(shape{kind: photo, Box: Box{0, 0, k.w, k.h}, pic: pics[0], name: pics[0].Title})
		if title != "" {
			w := min(k.w-2*m, 980)
			ps := c.heading(title, 46*k.style.title, w, 2, white)
			if s := refs[0].caption; s != "" {
				ps = append(ps, para{size: 20, gap: 8, ink: white.thin(0.88), runs: inline(s)})
			}
			if body != nil {
				ps = append(ps, para{size: 23, lead: 1.4, gap: 10, ink: white.thin(0.92), runs: body})
			}
			h := c.f.height(ps, w)
			p.add(shape{kind: rect, Box: Box{0, k.h - h - 190, k.w, h + 190}, fill: clear, to: &shade, down: true, name: "Shade"},
				shape{kind: words, Box: Box{m, k.h - h - 52, w, h}, text: ps, title: true, name: "Title"})
		}
		return
	}
	k.behind(p)
	area := Box{m, m * 0.8, k.w - 2*m, k.h - 1.5*m}
	if title != "" {
		ps := c.heading(title, 40*k.style.title, area.W, 2, k.ink)
		h := c.f.height(ps, area.W)
		p.add(shape{kind: words, Box: Box{area.X, area.Y, area.W, h}, text: ps, title: true, name: "Title"})
		area.Y += h + 26
		area.H -= h + 26
	}
	c.grid(p, area, pics, refs)
}

// grid shows pictures side by side, with what is said of each below it.
func (c *composer) grid(p *page, area Box, pics []*Picture, refs []pictureRef) {
	k := c.k
	pics = pics[:min(len(pics), 9)]
	n := len(pics)
	cols := map[int]int{1: 1, 2: 2, 3: 3, 4: 2, 5: 3, 6: 3}[n]
	if cols == 0 {
		cols = 4
	}
	if k.h > k.w {
		cols = min(cols, 2)
	}
	if n == 4 && k.w > k.h {
		cols = 4
	}
	rows := (n + cols - 1) / cols
	const gap = 22
	say := 0.0
	for _, r := range refs[:n] {
		if r.caption != "" {
			say = 58
		}
	}
	w, h := (area.W-gap*float64(cols-1))/float64(cols), (area.H-gap*float64(rows-1))/float64(rows)-say
	h = min(h, w*1.35)
	y0 := area.Y + (area.H-float64(rows)*(h+say)-gap*float64(rows-1))/2
	for i, q := range pics {
		last := n - i/cols*cols // in this row
		x := area.X + float64(i%cols)*(w+gap)
		if last < cols {
			x += float64(cols-last) * (w + gap) / 2
		}
		b := Box{x, y0 + float64(i/cols)*(h+say+gap), w, h}
		st := c.next()
		p.add(frameOf(k, q, b, min(k.style.corner, 18), st)...)
		if s := refs[i].caption; s != "" {
			p.add(shape{kind: words, Box: Box{b.X, b.bottom() + 10, w, say - 12}, name: "Caption", step: st, text: []para{{size: 16.5, lead: 1.3, ink: k.dim, align: center, runs: inline(s)}}})
		}
	}
}

// beside gives pictures one side of the page and returns what is left for the rest.
func (c *composer) beside(p *page, pics []*Picture, area Box, i int, busy bool) (rest, free Box) {
	k, m := c.k, c.margin()
	pics = pics[:min(3, len(pics))]
	if k.h > k.w {
		h := k.h * 0.38
		w := (k.w - 12*float64(len(pics)-1)) / float64(len(pics))
		for j, q := range pics {
			b := Box{float64(j) * (w + 12), 0, w, h}
			if q.drawn {
				b = b.in(18)
			}
			p.add(frameOf(k, q, b, map[bool]float64{true: 14}[q.drawn], c.next())...)
		}
		return Box{area.X, h + m*0.7, area.W, k.h - h - m*0.7 - 62}, Box{0, h, k.w, k.h - h}
	}
	share := 0.40
	if len(pics) == 1 {
		b := pics[0].img.Bounds()
		share = min(max(float64(b.Dx())/float64(b.Dy())*0.42, 0.34), 0.46)
	}
	if busy {
		share = 0.28
	}
	w := k.w * share
	leftSide := i%2 == 0
	x := k.w - w
	if leftSide {
		x = 0
	}
	drawn := slices.ContainsFunc(pics, func(q *Picture) bool { return q.drawn })
	b := Box{x, 0, w, k.h}
	gap, round := 6.0, 0.0
	if drawn {
		b, gap, round = Box{x + 14, 40, w - 54, k.h - 80}, 16, 14
		if leftSide {
			b.X = 40
		}
		if len(pics) == 1 { // no larger than the drawing needs
			q := pics[0].img.Bounds()
			if h := (b.W-36)*float64(q.Dy())/float64(q.Dx()) + 36; h < b.H {
				b.Y, b.H = b.Y+(b.H-h)/2, h
			}
		}
	}
	h := (b.H - gap*float64(len(pics)-1)) / float64(len(pics))
	for j, q := range pics {
		p.add(frameOf(k, q, Box{b.X, b.Y + float64(j)*(h+gap), b.W, h}, round, c.next())...)
	}
	inner := m * 0.75
	if leftSide {
		return Box{w + inner, area.Y, k.w - w - inner - m, area.H}, Box{w, 0, k.w - w, k.h}
	}
	return Box{area.X, area.Y, k.w - w - inner - area.X, area.H}, Box{0, 0, k.w - w, k.h}
}

func (c *composer) words(bs []block) (n int) {
	for _, b := range bs {
		n += len(said(b.runs)) + len(b.source)
		for _, i := range b.items {
			n += len(said(i.lead)) + len(said(i.runs))
		}
	}
	return n
}

func (c *composer) visual(b block, box Box) ([]shape, error) {
	st := c.steps
	var out []shape
	if b.kind == plot {
		s, err := chart(c.k, b.lang, b.source, box)
		if err != nil {
			return nil, err
		}
		out = s
	} else {
		d, err := diagram(c.k, b.source, box.W/box.H)
		if err != nil {
			return nil, err
		}
		out = d.into(box, 1.45)
	}
	most := 0
	for _, s := range out {
		most = max(most, s.step)
	}
	if most == 0 {
		c.next()
		for i := range out {
			out[i].step = c.steps
		}
		return out, nil
	}
	for i := range out {
		if out[i].step > 0 {
			out[i].step += st
		}
	}
	c.steps += most
	return out, nil
}

// block draws one block from the top of the box and says how high it is.
func (c *composer) block(b block, box Box, s, more float64) ([]shape, float64, error) {
	k := c.k
	switch b.kind {
	case prose:
		ps := []para{{size: 23 * s, lead: 1.45, ink: k.ink, runs: b.runs}}
		h := c.f.height(ps, box.W)
		return []shape{{kind: words, Box: Box{box.X, box.Y, box.W, h}, text: ps, role: mainText, name: "Text", step: c.next()}}, h, nil
	case quote:
		ps := []para{{size: 24 * s, lead: 1.45, ink: k.ink, runs: b.runs}}
		h := c.f.height(ps, box.W-60) + 36
		st := c.next()
		return []shape{{kind: rect, Box: Box{box.X, box.Y, box.W, h}, round: 12, fill: k.card, name: "Quote", step: st},
			{kind: words, Box: Box{box.X + 30, box.Y + 18, box.W - 60, h - 36}, text: ps, name: "Text", step: st}}, h, nil
	case code:
		var ps []para
		for _, l := range strings.Split(strings.ReplaceAll(b.source, "\t", "    "), "\n") {
			ps = append(ps, para{size: 17 * s, lead: 1.45, ink: k.ink, runs: []run{{text: l, code: true}}})
		}
		h := c.f.height(ps, box.W-48) + 40
		st := c.next()
		return []shape{{kind: rect, Box: Box{box.X, box.Y, box.W, h}, round: 12, fill: k.card, line: k.hair, width: 1.2, name: "Code", step: st},
			{kind: words, Box: Box{box.X + 24, box.Y + 20, box.W - 48, h - 40}, text: ps, name: "Text", step: st}}, h, nil
	case table:
		return c.table(b, box, s)
	case list:
		switch c.form(b, box.W) {
		case tiles:
			return c.tiles(b, box, s, more)
		case cards:
			return c.cards(b, box, s, more)
		case steps:
			return c.steppers(b, box, s, more)
		case hero:
			return c.hero(b, box, s)
		case dates:
			return c.timeline(b, box, s, more)
		case agenda:
			return c.agenda(b, box, s)
		case rows:
			return c.rows(b, box, s)
		}
		return c.points(b, box, s)
	}
	return nil, 0, fmt.Errorf("nothing to draw")
}

func (c *composer) table(b block, box Box, s float64) (out []shape, y float64, _ error) {
	k := c.k
	cols := 0
	for _, r := range b.cells {
		cols = max(cols, len(r))
	}
	const pad = 14
	size := 19 * s
	want, least := make([]float64, cols), make([]float64, cols)
	numeric, signs := make([]bool, cols), make([]bool, cols)
	sign := func(rs []run) string {
		if len(rs) > 0 && findIcon(rs[0].icon) != nil {
			return rs[0].icon
		}
		return ""
	}
	for j := range cols {
		numeric[j], signs[j] = len(b.cells) > 1, len(b.cells) > 1
		for i, r := range b.cells {
			if j >= len(r) {
				continue
			}
			if i > 0 && (sign(r[j]) == "" || said(r[j]) != "") {
				signs[j] = false
			}
			ps := []para{{size: size, runs: r[j]}}
			if i == 0 {
				ps[0].runs = strong(slices.Clone(r[j]))
			}
			want[j] = max(want[j], c.f.widest(ps)+2*pad+4)
			if sign(r[j]) != "" {
				want[j] += 1.5 * size
				least[j] = max(least[j], 1.5*size+2*pad)
				numeric[j] = false
			}
			for _, w := range strings.Fields(said(r[j])) {
				least[j] = max(least[j], wide(c.f.strong, w, size)+2*pad+4)
			}
			if _, ok := number(said(r[j])); i > 0 && !ok && said(r[j]) != "" {
				numeric[j] = false
			}
		}
	}
	sum, low := 0.0, 0.0
	for j := range want {
		sum += want[j]
		low += min(least[j], want[j])
	}
	for j := range want {
		switch m := min(least[j], want[j]); {
		case sum <= box.W:
			want[j] += (box.W - sum) / float64(cols)
		case low < box.W:
			want[j] = m + (want[j]-m)*(box.W-low)/(sum-low)
		default:
			want[j] = box.W * m / low
		}
	}
	for i, r := range b.cells {
		st := c.next()
		h := 0.0
		key := b.keys[i]
		var in []shape
		type placed struct {
			Box
			name string
			step int
		}
		var icons []placed
		x := box.X
		for j, cell := range r {
			ps := []para{{size: size, lead: 1.3, ink: k.ink, runs: slices.Clone(cell)}}
			if i == 0 {
				ps[0].ink, ps[0].runs = k.dim, strong(ps[0].runs)
			} else if j == 0 && !numeric[0] {
				ps[0].runs = strong(ps[0].runs)
			}
			switch {
			case numeric[j]:
				ps[0].align = right
			case signs[j]:
				ps[0].align = center
			}
			if key {
				ps[0].runs = strong(ps[0].runs)
			}
			h = max(h, c.f.height(ps, want[j]-2*pad))
			q := Box{x + pad, 0, want[j] - 2*pad, 0}
			if n := sign(cell); n != "" {
				d := 1.2 * size
				at := Box{q.X, 0, d, d}
				if signs[j] {
					at.X = q.mid().X - d/2
				}
				icons = append(icons, placed{at, n, st})
				q.X, q.W = q.X+1.5*size, q.W-1.5*size
			}
			if said(cell) != "" {
				in = append(in, shape{kind: words, Box: q, text: ps, middle: true, name: "Cell", step: st})
			}
			x += want[j]
		}
		h += 24 * s
		for j := range in {
			in[j].Y, in[j].H = box.Y+y, h
		}
		if key {
			out = append(out, shape{kind: rect, Box: Box{box.X, box.Y + y, box.W, h}, fill: k.ground.mix(k.accent, 0.16), round: min(k.style.corner, 8), name: "Highlight", step: st})
		}
		out = append(out, in...)
		for _, i := range icons {
			i.Y = box.Y + y + (h-i.H)/2
			if v, ok := k.icon(i.name, i.Box, k.loud, st); ok {
				out = append(out, v)
			}
		}
		y += h
		if i < len(b.cells)-1 {
			ink, w := k.hair, 1.2
			if i == 0 {
				ink, w = k.accent, 2.4
			}
			out = append(out, shape{kind: path, segs: []seg{move(box.X, box.Y+y), line(box.right(), box.Y+y)}, line: ink, width: w, name: "Line", step: st})
		}
	}
	return out, y, nil
}
