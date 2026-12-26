package studio

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// composer arranges what a page says. Which arrangement it takes follows from what there
// is: a list of figures becomes tiles, numbered points become steps, a photo fills a side.
type composer struct {
	k     *look
	f     *fonts
	pics  map[pictureRef]*Picture
	name  string // of the whole
	steps int
}

func (c *composer) next() int { c.steps++; return c.steps }

func (c *composer) margin() float64 { return min(72, c.k.w*0.07) }

func (c *composer) page(t sheetText, i, n int) (page, error) {
	k := c.k
	c.steps = 0
	p := page{w: k.w, h: k.h, ground: k.ground, notes: t.notes, title: t.title}
	var pics []*Picture
	var refs []pictureRef
	var rest []block
	for _, b := range t.blocks {
		if b.kind != image_ {
			rest = append(rest, b)
		} else if q := c.pics[b.pic]; q != nil {
			pics, refs = append(pics, q), append(refs, b.pic)
		}
	}
	short := len(rest) == 0 || len(rest) == 1 && rest[0].kind == prose && len([]rune(said(rest[0].runs))) < 220
	switch {
	case t.title != "" && short && len(pics) <= 1 && (i == 0 && n > 1 || t.big || len(pics) == 0):
		c.cover(&p, t, rest, pics, i == 0 || i == n-1)
		return p, nil
	case len(rest) == 1 && rest[0].kind == quote && len(pics) == 0:
		c.quote(&p, t.title, rest[0].runs)
		return p, nil
	case len(rest) == 0 && len(pics) > 0:
		c.gallery(&p, t.title, pics, refs)
		return p, nil
	}
	m := c.margin()
	area := Box{m, m * 0.8, k.w - 2*m, k.h - m*0.8 - 62}
	if n == 1 && t.title == "" {
		area = Box{m * 0.6, m * 0.6, k.w - 1.2*m, k.h - 1.2*m}
	}
	if len(pics) > 0 {
		area = c.beside(&p, pics, area, i, slices.ContainsFunc(rest, func(b block) bool { return b.kind == graph || b.kind == plot || b.kind == table }))
	}
	if n > 1 {
		at := strconv.Itoa(i + 1)
		if c.name != "" && c.name != t.title {
			at = clip(c.name, 60) + "   " + at
		}
		p.add(shape{kind: words, Box: Box{area.X, k.h - 44, area.W, 20}, name: "Footer", text: []para{{size: 13.5, ink: k.dim, runs: []run{{text: at}}}}})
	}
	if t.title != "" {
		size := 40.0
		if area.W < 700 {
			size = 36
		}
		ps := c.heading(t.title, size, area.W, 2, k.ink)
		h := c.f.height(ps, area.W)
		p.add(shape{kind: words, Box: Box{area.X, area.Y, area.W, h}, text: ps, title: true, name: "Title"})
		area.Y += h + 26
		area.H -= h + 26
	}
	s, err := c.fill(rest, area, len(pics) > 0)
	p.add(s...)
	return p, err
}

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

func (c *composer) cover(p *page, t sheetText, rest []block, pics []*Picture, dark bool) {
	k, m := c.k, c.margin()
	w, ink, soft := k.w-2*m, white, white.thin(0.86)
	tall := k.h > k.w
	switch {
	case len(pics) == 1 && !pics[0].drawn:
		p.ground = k.deep
		shade := k.deep.thin(0.94)
		clear := k.deep.thin(0.12)
		if tall {
			shade, clear = clear, shade
		}
		p.add(shape{kind: photo, Box: Box{0, 0, k.w, k.h}, pic: pics[0], name: pics[0].Title},
			shape{kind: rect, Box: Box{0, 0, k.w, k.h}, fill: shade, to: &clear, down: tall, name: "Shade"})
		if !tall {
			w *= 0.62
		}
	case len(pics) == 1:
		p.ground = k.deep
		b := Box{k.w * 0.54, 0, k.w * 0.46, k.h}
		if tall {
			b = Box{0, 0, k.w, k.h * 0.5}
		} else {
			w = b.X - 2*m
		}
		p.add(shape{kind: rect, Box: b, fill: white, name: "Panel"}, shape{kind: photo, Box: b.in(34), pic: pics[0], whole: true, name: pics[0].Title})
	case dark:
		p.ground = k.deep
		r := min(k.w, k.h)
		far := k.accent.thin(0.55)
		p.add(shape{kind: oval, Box: Box{k.w - r*0.62, -r * 0.35, r * 1.05, r * 1.05}, fill: k.accent.thin(0.9), to: &far, down: true, name: "Circle"},
			shape{kind: oval, Box: Box{k.w - r*0.98, r * 0.52, r * 0.62, r * 0.62}, fill: k.accent.thin(0.28), name: "Circle"})
		if !tall {
			w *= 0.62
		}
	default:
		p.ground, ink, soft = k.accent, k.onAccent, k.onAccent.thin(0.88)
		w *= 0.8
	}
	size := 68.0
	if !dark && len(pics) == 0 {
		size = 58
	}
	ps := c.heading(t.title, size, w, 4, ink)
	h := c.f.height(ps, w)
	var sub []para
	sh := 0.0
	if len(rest) > 0 {
		sub = []para{{size: 25, lead: 1.4, ink: soft, runs: rest[0].runs}}
		sh = c.f.height(sub, w) + 24
	}
	y := (k.h - h - sh) / 2
	if tall {
		y = k.h - m - h - sh
	}
	p.add(shape{kind: words, Box: Box{m, y, w, h}, text: ps, title: true, name: "Title"})
	if sub != nil {
		p.add(shape{kind: words, Box: Box{m, y + h + 24, w, sh - 24}, text: sub, name: "Subtitle", step: c.next()})
	}
}

func (c *composer) quote(p *page, title string, rs []run) {
	k, m := c.k, c.margin()
	p.ground = k.card
	var by []run
	text := slices.Clone(rs)
	if i := slices.IndexFunc(text, func(r run) bool { return r.text == "\n" }); i >= 0 {
		if s := strings.TrimSpace(said(text[i:])); strings.HasPrefix(s, "—") || strings.HasPrefix(s, "–") || strings.HasPrefix(s, "-") {
			by, text = []run{{text: strings.TrimSpace(strings.TrimLeft(s, "—–- "))}}, text[:i]
		}
	}
	w := min(k.w-2*m-60, 980)
	size := 44.0
	var ps []para
	for ; ; size -= 2 {
		ps = []para{{size: size, lead: 1.35, ink: k.ink, head: k.serif, runs: text}}
		if size < 22 || c.f.height(ps, w) < k.h*0.52 {
			break
		}
	}
	h := c.f.height(ps, w)
	x, y := (k.w-w)/2, (k.h-h)/2-10
	p.add(shape{kind: words, Box: Box{x - 6, y - 104, 120, 110}, name: "Mark", text: []para{{size: 130, lead: 1, ink: k.accent, head: true, runs: []run{{text: "“", bold: true}}}}},
		shape{kind: words, Box: Box{x, y, w, h}, text: ps, name: "Quote", title: title == ""})
	if by != nil {
		p.add(shape{kind: words, Box: Box{x, y + h + 24, w, 32}, name: "By", step: c.next(), text: []para{{size: 21, ink: k.loud, runs: strong(by)}}})
	}
	if title != "" {
		p.add(shape{kind: words, Box: Box{x, m * 0.8, w, 30}, title: true, name: "Title", text: []para{{size: 19, ink: k.dim, runs: []run{{text: title, bold: true}}}}})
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
func (c *composer) gallery(p *page, title string, pics []*Picture, refs []pictureRef) {
	k, m := c.k, c.margin()
	if len(pics) == 1 && !pics[0].drawn {
		p.ground = k.deep
		clear, shade := k.deep.thin(0), k.deep.thin(0.9)
		p.add(shape{kind: photo, Box: Box{0, 0, k.w, k.h}, pic: pics[0], name: pics[0].Title})
		if title != "" {
			ps := c.heading(title, 44, k.w-2*m, 2, white)
			if s := refs[0].caption; s != "" {
				ps = append(ps, para{size: 20, gap: 8, ink: white.thin(0.88), runs: inline(s)})
			}
			h := c.f.height(ps, k.w-2*m)
			p.add(shape{kind: rect, Box: Box{0, k.h - h - 190, k.w, h + 190}, fill: clear, to: &shade, down: true, name: "Shade"},
				shape{kind: words, Box: Box{m, k.h - h - 52, k.w - 2*m, h}, text: ps, title: true, name: "Title"})
		}
		return
	}
	area := Box{m, m * 0.8, k.w - 2*m, k.h - 1.5*m}
	if title != "" {
		ps := c.heading(title, 40, area.W, 2, k.ink)
		h := c.f.height(ps, area.W)
		p.add(shape{kind: words, Box: Box{area.X, area.Y, area.W, h}, text: ps, title: true, name: "Title"})
		area.Y += h + 26
		area.H -= h + 26
	}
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
		p.add(frameOf(k, q, b, 14, st)...)
		if s := refs[i].caption; s != "" {
			p.add(shape{kind: words, Box: Box{b.X, b.bottom() + 10, w, say - 12}, name: "Caption", step: st, text: []para{{size: 16.5, lead: 1.3, ink: k.dim, align: center, runs: inline(s)}}})
		}
	}
}

// beside gives pictures one side of the page and returns what is left for the rest.
func (c *composer) beside(p *page, pics []*Picture, area Box, i int, busy bool) Box {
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
		return Box{area.X, h + m*0.7, area.W, k.h - h - m*0.7 - 62}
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
		return Box{w + inner, area.Y, k.w - w - inner - m, area.H}
	}
	return Box{area.X, area.Y, k.w - w - inner - area.X, area.H}
}

func visual(b block) bool { return b.kind == graph || b.kind == plot }

// fill puts the blocks into the area, as large as they fit.
func (c *composer) fill(bs []block, area Box, narrow bool) (out []shape, err error) {
	if len(bs) == 0 {
		return nil, nil
	}
	// Something to look at and something to read stand side by side.
	if i := slices.IndexFunc(bs, visual); i >= 0 && !narrow && len(bs) > 1 && area.W > 900 && area.W > area.H {
		var text []block
		n := 0
		for _, b := range bs {
			if visual(b) {
				n++
			} else {
				text = append(text, b)
			}
		}
		if n == 1 && c.words(text) > 40 {
			w := area.W * 0.36
			if out, err = c.fill(text, Box{area.X, area.Y, w, area.H}, true); err != nil {
				return nil, err
			}
			more, err := c.fill(bs[i:i+1], Box{area.X + w + 44, area.Y, area.W - w - 44, area.H}, true)
			return append(out, more...), err
		}
	}
	const gap = 28
	start := c.steps
	most := 1.25
	if narrow {
		most = 1.12
	}
	for s := most; ; s -= 0.04 {
		c.steps = start
		used, stretch := gap*float64(len(bs)-1), 0
		heights := make([]float64, len(bs))
		for i, b := range bs {
			if visual(b) {
				stretch++
				continue
			}
			_, h, err := c.block(b, Box{area.X, 0, area.W, 0}, s, 0)
			if err != nil {
				return nil, err
			}
			heights[i] = h
			used += h
		}
		free := area.H - used
		if s > 0.56 && (free < 0 || free < 230*float64(stretch)) {
			continue
		}
		c.steps = start
		y, more := area.Y, 0.0
		if stretch == 0 {
			grow := 0
			for _, b := range bs {
				if c.grows(b, area.W) {
					grow++
				}
			}
			if grow > 0 && free > 0 {
				more = min(free/float64(grow), area.H*0.16)
				free -= more * float64(grow)
			}
			if free > 0 {
				if narrow {
					y += free * 0.42
				} else {
					y += min(free*0.36, 110)
				}
			}
		}
		for i, b := range bs {
			h := heights[i]
			if visual(b) {
				h = free / float64(stretch)
				v, err := c.visual(b, Box{area.X, y, area.W, h})
				if err != nil {
					return nil, err
				}
				out = append(out, v...)
			} else {
				e := 0.0
				if c.grows(b, area.W) {
					e = more
				}
				v, _, _ := c.block(b, Box{area.X, y, area.W, h}, s, e)
				out = append(out, v...)
				h += e
			}
			y += h + gap
		}
		return out, nil
	}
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

type form int

const (
	points form = iota
	tiles       // figures
	cards
	steps
	rows
)

func (c *composer) form(b block, w float64) form {
	n := len(b.items)
	leads, both, kids, figures, long := 0, 0, 0, 0, 0
	for _, i := range b.items {
		l := said(i.lead)
		if l != "" {
			leads++
			if len(i.runs) > 0 {
				both++
			}
			if len([]rune(l)) <= 10 && strings.ContainsFunc(l, unicode.IsDigit) {
				figures++
			}
		}
		if len(i.kids) > 0 {
			kids++
		}
		long = max(long, len([]rune(said(i.runs))))
	}
	switch {
	case kids > 0 || n < 2:
	case figures == n && both == n && n <= 6 && long < 110:
		return tiles
	case b.ordered && w >= 760 && n <= 5 && long < 150:
		return steps
	case !b.ordered && both == n && w >= 760 && n <= 8 && long < 230:
		return cards
	}
	if both > 0 && both*2 >= n || b.ordered {
		return rows
	}
	return points
}

func (c *composer) grows(b block, w float64) bool {
	if b.kind != list {
		return false
	}
	f := c.form(b, w)
	return f == tiles || f == cards
}

// block draws one block from the top of the box and says how high it is.
func (c *composer) block(b block, box Box, s, more float64) ([]shape, float64, error) {
	k := c.k
	switch b.kind {
	case prose:
		ps := []para{{size: 23 * s, lead: 1.45, ink: k.ink, runs: b.runs}}
		h := c.f.height(ps, box.W)
		return []shape{{kind: words, Box: Box{box.X, box.Y, box.W, h}, text: ps, name: "Text", step: c.next()}}, h, nil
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
			return c.steppers(b, box, s)
		case rows:
			return c.rows(b, box, s)
		}
		return c.points(b, box, s)
	}
	return nil, 0, fmt.Errorf("nothing to draw")
}

func (c *composer) points(b block, box Box, s float64) (out []shape, y float64, _ error) {
	k := c.k
	for i, it := range b.items {
		var rs []run
		if len(it.lead) > 0 {
			rs = append(slices.Clone(it.lead), run{text: "  "})
		}
		ps := []para{{size: 24 * s, lead: 1.35, ink: k.ink, bullet: true, mark: k.accent, runs: append(rs, it.runs...)}}
		if i > 0 {
			y += 15 * s
		}
		h := c.f.height(ps, box.W)
		st := c.next()
		out = append(out, shape{kind: words, Box: Box{box.X, box.Y + y, box.W, h}, text: ps, name: "Point", step: st})
		y += h
		for _, kid := range it.kids {
			ps := []para{{size: 19.5 * s, lead: 1.35, ink: k.dim, bullet: true, mark: k.dim, runs: append(slices.Clone(kid.lead), append([]run{{text: map[bool]string{true: "  "}[len(kid.lead) > 0]}}, kid.runs...)...)}}
			in := 28 * s
			h := c.f.height(ps, box.W-in)
			y += 6 * s
			out = append(out, shape{kind: words, Box: Box{box.X + in, box.Y + y, box.W - in, h}, text: ps, name: "Detail", step: st})
			y += h
		}
	}
	return out, y, nil
}

// rows are points with something in bold above each, or with a number beside it.
func (c *composer) rows(b block, box Box, s float64) (out []shape, y float64, _ error) {
	k := c.k
	for i, it := range b.items {
		st := c.next()
		in := 0.0
		if b.ordered {
			in = 54 * s
		} else {
			in = 22 * s
		}
		var ps []para
		if len(it.lead) > 0 {
			ps = append(ps, para{size: 22.5 * s, lead: 1.28, ink: k.ink, runs: it.lead})
		}
		if len(it.runs) > 0 {
			p := para{size: 19 * s, lead: 1.4, gap: 3 * s, ink: k.dim, runs: it.runs}
			if len(it.lead) == 0 {
				p.size, p.ink = 22*s, k.ink
			}
			ps = append(ps, p)
		}
		for _, kid := range it.kids {
			ps = append(ps, para{size: 18 * s, lead: 1.35, gap: 4 * s, ink: k.dim, bullet: true, mark: k.dim, runs: append(slices.Clone(kid.lead), append([]run{{text: map[bool]string{true: "  "}[len(kid.lead) > 0]}}, kid.runs...)...)})
		}
		if i > 0 {
			y += 20 * s
		}
		h := max(c.f.height(ps, box.W-in), map[bool]float64{true: 38 * s}[b.ordered])
		if b.ordered {
			d := 36 * s
			top := 0.0
			if len(ps) == 1 {
				top = (ps[0].size*ps[0].leading() - d) / 2
			}
			out = append(out, shape{kind: oval, Box: Box{box.X, box.Y + y + max(top, -4), d, d}, fill: k.accent, middle: true, name: "Number", step: st,
				text: []para{{size: 17 * s, lead: 1.2, ink: k.onAccent, align: center, runs: []run{{text: strconv.Itoa(i + 1), bold: true}}}}})
		} else {
			out = append(out, shape{kind: rect, Box: Box{box.X, box.Y + y + 4*s, 4, h - 8*s}, round: 2, fill: k.accent, name: "Mark", step: st})
		}
		out = append(out, shape{kind: words, Box: Box{box.X + in, box.Y + y, box.W - in, h}, text: ps, name: "Point", step: st})
		y += h
	}
	return out, y, nil
}

func (p *para) leading() float64 {
	if p.lead == 0 {
		return 1.35
	}
	return p.lead
}

func grid(n int, w float64) int {
	switch {
	case w < 520:
		return min(n, 2)
	case w < 760:
		return min(n, 2+n%2)
	case n == 4 && w < 1000:
		return 2
	case n <= 4:
		return n
	case n <= 6:
		return 3
	}
	return 4
}

func (c *composer) tiles(b block, box Box, s, more float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := len(b.items)
	cols := grid(n, box.W)
	rows := (n + cols - 1) / cols
	const gap = 20
	w := (box.W - gap*float64(cols-1)) / float64(cols)
	size := 56 * s
	for _, it := range b.items { // all figures in one size
		size = min(size, size*(w-48)/max(1, wide(c.f.head, said(it.lead), size)))
	}
	text := func(it item) []para {
		return []para{{size: size, lead: 1.12, ink: k.loud, head: true, runs: it.lead}, {size: 18.5 * s, lead: 1.35, gap: 8 * s, ink: k.dim, runs: it.runs}}
	}
	h := 0.0
	for _, it := range b.items {
		h = max(h, c.f.height(text(it), w-48)+48*s)
	}
	h += more / float64(rows)
	for i, it := range b.items {
		st := c.next()
		out = append(out, shape{kind: rect, Box: Box{box.X + float64(i%cols)*(w+gap), box.Y + float64(i/cols)*(h+gap), w, h}, round: 16, fill: k.card, name: "Figure", step: st})
		in := out[len(out)-1].Box
		out = append(out, shape{kind: words, Box: Box{in.X + 24, in.Y + 16, w - 48, h - 32}, text: text(it), middle: true, name: "Text", step: st})
	}
	return out, float64(rows)*h + gap*float64(rows-1) - more, nil
}

func (c *composer) cards(b block, box Box, s, more float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := len(b.items)
	cols := grid(n, box.W)
	if n == 4 { // two by two reads better than four narrow ones, unless there is little to read
		long := 0
		for _, i := range b.items {
			long = max(long, len(said(i.runs)))
		}
		if long > 70 {
			cols = 2
		}
	}
	rows := (n + cols - 1) / cols
	const gap = 20
	pad := 26.0
	w := (box.W - gap*float64(cols-1)) / float64(cols)
	text := func(it item) []para {
		return []para{{size: 23 * s, lead: 1.25, ink: k.ink, runs: it.lead}, {size: 18.5 * s, lead: 1.42, gap: 8 * s, ink: k.dim, runs: it.runs}}
	}
	h := 0.0
	for _, it := range b.items {
		h = max(h, c.f.height(text(it), w-2*pad)+2*pad+16)
	}
	h += more / float64(rows)
	for i, it := range b.items {
		st := c.next()
		row, in := i/cols, i%cols
		x := box.X + float64(in)*(w+gap)
		if last := n - row*cols; last < cols { // the last row is centred if it is not full
			x += float64(cols-last) * (w + gap) / 2
		}
		q := Box{x, box.Y + float64(row)*(h+gap), w, h}
		out = append(out, shape{kind: rect, Box: q, round: 16, fill: k.card, name: "Card", step: st},
			shape{kind: rect, Box: Box{q.X + pad, q.Y + pad - 4, 34, 6}, round: 3, fill: k.accent, name: "Mark", step: st},
			shape{kind: words, Box: Box{q.X + pad, q.Y + pad + 14, w - 2*pad, h - 2*pad - 10}, text: text(it), name: "Text", step: st})
	}
	return out, float64(rows)*h + gap*float64(rows-1) - more, nil
}

func (c *composer) steppers(b block, box Box, s float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := float64(len(b.items))
	const gap = 28
	w := (box.W - gap*(n-1)) / n
	d := 54 * s
	h := 0.0
	for i, it := range b.items {
		st := c.next()
		x := box.X + float64(i)*(w+gap)
		var ps []para
		if len(it.lead) > 0 {
			ps = append(ps, para{size: 22.5 * s, lead: 1.25, ink: k.ink, runs: it.lead})
		}
		if len(it.runs) > 0 {
			p := para{size: 18.5 * s, lead: 1.42, gap: 7 * s, ink: k.dim, runs: it.runs}
			if len(it.lead) == 0 {
				p.size, p.ink = 20.5*s, k.ink
			}
			ps = append(ps, p)
		}
		t := c.f.height(ps, w)
		h = max(h, t)
		if i < len(b.items)-1 {
			out = append(out, shape{kind: path, segs: []seg{move(x+d+14, box.Y+d/2), line(x+w+gap-14, box.Y+d/2)}, line: k.hair.mix(k.accent, 0.35), width: 2, at: true, name: "Arrow", step: st})
		}
		out = append(out, shape{kind: oval, Box: Box{x, box.Y, d, d}, fill: k.accent, middle: true, name: "Number", step: st,
			text: []para{{size: 24 * s, lead: 1.2, ink: k.onAccent, align: center, runs: []run{{text: strconv.Itoa(i + 1), bold: true}}}}},
			shape{kind: words, Box: Box{x, box.Y + d + 20*s, w, t}, text: ps, name: "Step", step: st})
	}
	return out, d + 20*s + h, nil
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
	numeric := make([]bool, cols)
	for j := range cols {
		numeric[j] = len(b.cells) > 1
		for i, r := range b.cells {
			if j >= len(r) {
				continue
			}
			ps := []para{{size: size, runs: r[j]}}
			if i == 0 {
				ps[0].runs = strong(slices.Clone(r[j]))
			}
			want[j] = max(want[j], c.f.widest(ps)+2*pad+4)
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
		var in []shape
		x := box.X
		for j, cell := range r {
			ps := []para{{size: size, lead: 1.3, ink: k.ink, runs: slices.Clone(cell)}}
			if i == 0 {
				ps[0].ink, ps[0].runs = k.dim, strong(ps[0].runs)
			} else if j == 0 && !numeric[0] {
				ps[0].runs = strong(ps[0].runs)
			}
			if numeric[j] {
				ps[0].align = right
			}
			h = max(h, c.f.height(ps, want[j]-2*pad))
			in = append(in, shape{kind: words, Box: Box{x + pad, 0, want[j] - 2*pad, 0}, text: ps, middle: true, name: "Cell", step: st})
			x += want[j]
		}
		h += 24 * s
		for j := range in {
			in[j].Y, in[j].H = box.Y+y, h
		}
		out = append(out, in...)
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
