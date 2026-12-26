package studio

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// room is where blocks go, and how.
type room struct {
	Box
	narrow bool
	most   float64 // how large at most; 0 is as large as looks good
	high   bool    // they start at the very top
}

func visual(b block) bool { return b.kind == graph || b.kind == plot }

// tall is what takes whatever height there is.
func tall(b block) bool { return visual(b) || b.kind == columns_ }

const between = 28.0 // blocks

// fits is the largest size at which the blocks go into the room, with the height of each.
func (c *composer) fits(bs []block, r room) (s float64, heights []float64, free float64, err error) {
	start := c.steps
	defer func() { c.steps = start }()
	if s = r.most; s == 0 {
		s = 1.34
		if r.narrow {
			s = 1.16
		}
	}
	for ; ; s -= 0.03 {
		used, stretch := between*float64(len(bs)-1), 0
		heights = make([]float64, len(bs))
		for i, b := range bs {
			if tall(b) {
				stretch++
				continue
			}
			_, h, err := c.block(b, Box{r.X, 0, r.W, 0}, s, 0)
			if err != nil {
				return 0, nil, 0, err
			}
			heights[i] = h
			used += h
		}
		free = r.H - used
		if s < 0.5 || free >= 0 && free >= 230*float64(stretch) {
			return s, heights, free, nil
		}
	}
}

// fill puts the blocks into the room, as large as they fit.
func (c *composer) fill(bs []block, r room) (out []shape, err error) {
	if len(bs) == 0 {
		return nil, nil
	}
	// Something to look at and something to read stand side by side.
	if i := slices.IndexFunc(bs, visual); i >= 0 && !r.narrow && len(bs) > 1 && r.W > 900 && r.W > r.H {
		var text []block
		n := 0
		for _, b := range bs {
			if tall(b) {
				n++
			} else {
				text = append(text, b)
			}
		}
		if n == 1 && c.words(text) > 40 {
			w := r.W * 0.34
			if out, err = c.fill(text, room{Box: Box{r.X, r.Y, w, r.H}, narrow: true}); err != nil {
				return nil, err
			}
			more, err := c.fill(bs[i:i+1], room{Box: Box{r.X + w + 44, r.Y, r.W - w - 44, r.H}, narrow: true})
			return append(out, more...), err
		}
	}
	s, heights, free, err := c.fits(bs, r)
	if err != nil {
		return nil, err
	}
	stretch, grow := 0, 0
	for _, b := range bs {
		if tall(b) {
			stretch++
		} else if c.grows(b, r.W) {
			grow++
		}
	}
	y, more := r.Y, 0.0
	if stretch == 0 && free > 0 && !r.high {
		if grow > 0 {
			most := 0.0
			for i, b := range bs {
				if c.grows(b, r.W) {
					most = max(most, heights[i])
				}
			}
			more = min(free/float64(grow), r.H*0.3, most*0.25)
			free -= more * float64(grow)
		}
		if r.narrow {
			y += free * 0.42
		} else {
			y += min(free*0.4, 120)
		}
	}
	for i, b := range bs {
		h := heights[i]
		var v []shape
		switch {
		case b.kind == columns_:
			h = free / float64(stretch)
			v, err = c.columns(b, Box{r.X, y, r.W, h})
		case visual(b):
			h = free / float64(stretch)
			v, err = c.visual(b, Box{r.X, y, r.W, h})
		default:
			e := 0.0
			if c.grows(b, r.W) {
				e = more
			}
			v, _, err = c.block(b, Box{r.X, y, r.W, h}, s, e)
			h += e
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v...)
		y += h + between
	}
	return out, nil
}

// columns stand side by side, or below each other where it is narrow, all in one size.
func (c *composer) columns(b block, box Box) (out []shape, err error) {
	k := c.k
	n := float64(len(b.parts))
	const gap = 24
	px, py := k.pads()
	upright := box.W < 700
	w, h := (box.W-gap*(n-1))/n, box.H
	if upright {
		w, h = box.W, (box.H-gap*(n-1))/n
	}
	head := func(p block, ink Ink) ([]para, float64) {
		in := 0.0
		if findIcon(p.icon) != nil {
			in = 58
		}
		ps := c.heading(said(p.runs), 27, w-2*px-in, 2, ink)
		return ps, in
	}
	top := 0.0
	for _, p := range b.parts {
		ps, in := head(p, k.ink)
		top = max(top, c.f.height(ps, w-2*px-in), map[bool]float64{true: 44}[in > 0])
	}
	s, used := 1.16, 0.0
	if w > 430 {
		s = 1.32
	}
	for _, p := range b.parts {
		f, _, _, err := c.fits(p.parts, room{Box: Box{0, 0, w - 2*px, h - top - 18 - 2*py}, narrow: true, most: s})
		if err != nil {
			return nil, err
		}
		s = min(s, f)
	}
	for _, p := range b.parts { // no taller than what is in them, give or take
		_, hs, _, _ := c.fits(p.parts, room{Box: Box{0, 0, w - 2*px, h - top - 18 - 2*py}, narrow: true, most: s})
		sum := between * float64(len(hs)-1)
		for i, x := range hs {
			if tall(p.parts[i]) {
				x = h
			}
			sum += x
		}
		used = max(used, sum+top+18+2*py)
	}
	h = min(h, max(used*1.12, h*0.66))
	if !upright && k.style.box != ruled {
		box.Y += (box.H - h) * 0.36
	}
	for i, p := range b.parts {
		q := Box{box.X + float64(i)*(w+gap), box.Y, w, h}
		if upright {
			q.X, q.Y = box.X, box.Y+float64(i)*(h+gap)
		}
		st := c.next()
		at := k.plate(q, i, p.key, st, "Part")
		out = append(out, at.shapes...)
		ps, in := head(p, at.ink)
		out = append(out, k.badge(at, Box{q.X + px, q.Y + py + (top-44)/2, 44, 44}, p.icon, "", st)...)
		out = append(out, shape{kind: words, Box: Box{q.X + px + in, q.Y + py, w - 2*px - in, top}, text: ps, middle: true, name: "Heading", step: st})
		d := *c
		d.k = k.on(at, p.key)
		v, err := d.fill(p.parts, room{Box: Box{q.X + px, q.Y + py + top + 18, w - 2*px, h - top - 18 - 2*py}, narrow: true, most: s, high: true})
		if err != nil {
			return nil, err
		}
		c.steps = d.steps
		out = append(out, v...)
	}
	return out, nil
}

type form int

const (
	points form = iota
	hero        // one figure, as large as it goes
	tiles       // figures
	cards
	steps
	rows
	dates // dates along a line
	agenda
)

var isYear = regexp.MustCompile(`(?:^|[\s./–-])((?:1\d|20|21)\d\d)s?$`)

func year(i item) int {
	if m := isYear.FindStringSubmatch(strings.TrimSpace(said(i.lead))); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func (c *composer) form(b block, w float64) form {
	n := len(b.items)
	leads, both, kids, figures, long, dated, last := 0, 0, 0, 0, 0, 0, 0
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
			if y := year(i); y > 0 && y >= last {
				dated++
				last = y
			}
		}
		if len(i.kids) > 0 {
			kids++
		}
		long = max(long, len([]rune(said(i.runs))))
	}
	switch {
	case kids > 0:
	case n == 1 && figures == 1 && both == 1 && long < 160 && w >= 420:
		return hero
	case n < 2:
	case (dated == n || b.dated) && n >= 3 && n <= 9:
		return dates
	case figures == n && both == n && n <= 6 && long < 110:
		return tiles
	case b.ordered && w >= 760 && n <= 5 && long < 150 && (both > 0 || n < 4):
		return steps
	case b.ordered && leads == 0 && w >= 760 && n <= 10 && long < 70:
		return agenda
	case !b.ordered && both == n && w >= 760 && n <= 8 && long < 230:
		return cards
	}
	iconic := slices.ContainsFunc(b.items, func(i item) bool { return i.icon != "" })
	if both > 0 && both*2 >= n || b.ordered || iconic {
		return rows
	}
	return points
}

func (c *composer) grows(b block, w float64) bool {
	if b.kind != list {
		return false
	}
	switch c.form(b, w) {
	case tiles, cards, steps, dates:
		return true
	}
	return false
}

// lit is what the one that matters most in a list stands on.
func (c *composer) lit(b Box, step int) shape {
	k := c.k
	return shape{kind: rect, Box: Box{b.X - 14, b.Y - 9, b.W + 28, b.H + 18}, round: min(k.style.corner, 12), fill: k.ground.mix(k.accent, 0.15), name: "Highlight", step: step}
}

func (c *composer) points(b block, box Box, s float64) (out []shape, y float64, _ error) {
	k := c.k
	var ps []para
	for _, it := range b.items {
		rs := it.all()
		if it.key {
			rs = strong(slices.Clone(rs))
		}
		ps = append(ps, para{size: 24 * s, lead: 1.35, gap: 15 * s, ink: k.ink, bullet: true, mark: k.accent, runs: rs})
		for _, kid := range it.kids {
			ps = append(ps, para{size: 19.5 * s, lead: 1.35, gap: 6 * s, ink: k.dim, bullet: true, mark: k.dim, level: 1, deep: 28 * s, runs: kid.all()})
		}
	}
	h := c.f.height(ps, box.W)
	if !slices.ContainsFunc(b.items, func(i item) bool { return i.key }) && k.motion < 2 {
		return []shape{{kind: words, Box: Box{box.X, box.Y, box.W, h}, text: ps, role: mainText, name: "Text", step: c.next()}}, h, nil
	}
	// Each on its own, as one stands out or as they appear one after the other.
	n := 0
	for i, it := range b.items {
		own := ps[n : n+1+len(it.kids)]
		n += len(own)
		if i > 0 {
			y += own[0].gap
		}
		h := c.f.height(own, box.W)
		st := c.next()
		if it.key {
			out = append(out, c.lit(Box{box.X, box.Y + y, box.W, c.f.height(own[:1], box.W)}, st))
		}
		out = append(out, shape{kind: words, Box: Box{box.X, box.Y + y, box.W, h}, text: own, name: "Point", step: st})
		y += h
	}
	return out, y, nil
}

func (i item) all() []run {
	if len(i.lead) == 0 {
		return i.runs
	}
	return append(append(slices.Clone(i.lead), run{text: "  "}), i.runs...)
}

// rows are points with something in bold above each, or with a number or an icon beside it.
func (c *composer) rows(b block, box Box, s float64) (out []shape, y float64, _ error) {
	k := c.k
	own := plate{mark: k.accent, on: k.onAccent, loud: k.loud}
	iconic := slices.ContainsFunc(b.items, func(i item) bool { return findIcon(i.icon) != nil })
	for i, it := range b.items {
		st := c.next()
		in, d := 22*s, 0.0
		switch {
		case iconic:
			in, d = 60*s, 42*s
		case b.ordered:
			in, d = 54*s, 36*s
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
			ps = append(ps, para{size: 18 * s, lead: 1.35, gap: 4 * s, ink: k.dim, bullet: true, mark: k.dim, runs: kid.all()})
		}
		if i > 0 {
			y += 20 * s
		}
		h := max(c.f.height(ps, box.W-in), d)
		if it.key {
			out = append(out, c.lit(Box{box.X, box.Y + y, box.W, h}, st))
			for j := range ps {
				if ps[j].ink == k.dim {
					ps[j].ink = k.ink
				}
			}
		}
		if d > 0 {
			top := 0.0
			if len(ps) == 1 {
				top = (ps[0].size*ps[0].leading() - d) / 2
			}
			at := Box{box.X, box.Y + y + max(top, -4), d, d}
			sign := k.badge(own, at, it.icon, "", st)
			if sign == nil && b.ordered {
				sign = k.badge(own, at, "", strconv.Itoa(i+1), st)
			}
			out = append(out, sign...)
		} else {
			out = append(out, shape{kind: rect, Box: Box{box.X, box.Y + y + 4*s, 4, h - 8*s}, round: min(2, k.style.corner), fill: k.accent, name: "Mark", step: st})
		}
		out = append(out, shape{kind: words, Box: Box{box.X + in, box.Y + y, box.W - in, h}, text: ps, name: "Point", step: st, middle: d > 0 && len(ps) > 0 && c.f.height(ps, box.W-in) < d})
		y += h
	}
	return out, y, nil
}

func (c *composer) agenda(b block, box Box, s float64) (out []shape, _ float64, _ error) {
	k := c.k
	half := (len(b.items) + 1) / 2
	const gap = 56
	w := (box.W - gap) / 2
	in := 70 * s
	h := 0.0
	text := func(it item) []para { return []para{{size: 23 * s, lead: 1.3, ink: k.ink, runs: it.runs}} }
	for _, it := range b.items {
		h = max(h, c.f.height(text(it), w-in)+38*s)
	}
	for i, it := range b.items {
		st := c.next()
		q := Box{box.X + float64(i/half)*(w+gap), box.Y + float64(i%half)*h, w, h}
		ps := text(it)
		if it.key {
			q := q
			q.Y, q.H = q.Y+9, q.H-18
			out = append(out, c.lit(q, st))
			ps[0].runs = strong(slices.Clone(ps[0].runs))
		}
		sign := shape{kind: words, Box: Box{q.X, q.Y, in - 12, h}, middle: true, name: "Number", step: st, text: []para{{size: 34 * s, lead: 1.1, ink: k.loud, head: true, runs: []run{{text: strconv.Itoa(i + 1), bold: true}}}}}
		if v, ok := k.icon(it.icon, Box{q.X, q.Y + h/2 - 19*s, 38 * s, 38 * s}, k.loud, st); ok {
			sign = v
		}
		out = append(out, sign, shape{kind: words, Box: Box{q.X + in, q.Y, w - in, h}, text: ps, middle: true, name: "Item", step: st})
		if i%half < half-1 && i < len(b.items)-1 {
			out = append(out, shape{kind: path, segs: []seg{move(q.X, q.bottom()), line(q.right(), q.bottom())}, line: k.hair, width: 1.3, name: "Line", step: st})
		}
	}
	return out, float64(half) * h, nil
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

// hero is a single figure with what it means.
func (c *composer) hero(b block, box Box, s float64) (out []shape, _ float64, _ error) {
	k := c.k
	it := b.items[0]
	size := 210 * s
	if l := wide(c.f.head, said(it.lead), size); l > box.W*0.9 {
		size *= box.W * 0.9 / l
	}
	num := []para{{size: size, lead: 1.02, ink: k.loud, head: true, runs: it.lead}}
	say := []para{{size: 29 * s, lead: 1.38, ink: k.ink, runs: it.runs}}
	st := c.next()
	h := c.f.height(num, box.W)
	w := min(box.W, 860)
	h2 := c.f.height(say, w)
	out = []shape{{kind: words, Box: Box{box.X, box.Y, box.W, h}, text: num, name: "Figure", step: st},
		{kind: words, Box: Box{box.X, box.Y + h + 10*s, w, h2}, text: say, name: "Text", step: st}}
	if k.style.top == centred {
		out[0].text[0].align, out[1].text[0].align = center, center
		out[1].X = box.X + (box.W-w)/2
	} else if i, ok := k.icon(it.icon, Box{box.right() - size*0.8, box.Y + size*0.12, size * 0.8, size * 0.8}, k.ground.mix(k.accent, 0.3), st); ok && c.f.widest(num) < box.W-size*0.9 {
		out = append([]shape{i}, out...)
	}
	return out, h + 10*s + h2, nil
}

func (c *composer) tiles(b block, box Box, s, more float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := len(b.items)
	cols := grid(n, box.W)
	rows := (n + cols - 1) / cols
	const gap = 20
	px, py := k.pads()
	if k.style.box == ruled {
		px = 0
	}
	w := (box.W - gap*float64(cols-1)) / float64(cols)
	in := w - 2*px
	size := 58 * s
	iconic := false
	for _, it := range b.items { // all figures in one size
		size = min(size, size*in/max(1, wide(c.f.head, said(it.lead), size)))
		iconic = iconic || findIcon(it.icon) != nil
	}
	sign := map[bool]float64{true: 46 * s}[iconic]
	text := func(it item, p plate) []para {
		return []para{{size: size, lead: 1.12, ink: p.loud, head: true, runs: it.lead}, {size: 18.5 * s, lead: 1.35, gap: 8 * s, ink: p.dim, runs: it.runs}}
	}
	h := 0.0
	for _, it := range b.items {
		h = max(h, c.f.height(text(it, plate{}), in)+2*py)
	}
	tallest := h - 2*py
	if iconic {
		h += sign + 16*s
	}
	h += more / float64(rows)
	for i, it := range b.items {
		st := c.next()
		q := Box{box.X + float64(i%cols)*(w+gap), box.Y + float64(i/cols)*(h+gap), w, h}
		p := k.plate(q, i, it.key, st, "Figure")
		out = append(out, p.shapes...)
		t := Box{q.X + px, q.Y + py, in, h - 2*py}
		if iconic {
			out = append(out, k.badge(p, Box{t.X, t.Y, sign, sign}, it.icon, "", st)...)
			t.Y, t.H = t.Y+sign+16*s, t.H-sign-16*s
		}
		if !iconic && k.style.box != ruled { // as high as the highest, so that the figures line up
			t.Y += (t.H - tallest) / 2
			t.H = tallest
		}
		out = append(out, shape{kind: words, Box: t, text: text(it, p), bottom: iconic, name: "Text", step: st})
	}
	return out, float64(rows)*h + gap*float64(rows-1) - more, nil
}

func (c *composer) cards(b block, box Box, s, more float64) ([]shape, float64, error) {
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
	return c.boxes(b, box, s, more, cols, 20)
}

// steppers are cards in a row, numbered, one leading to the next.
func (c *composer) steppers(b block, box Box, s, more float64) ([]shape, float64, error) {
	return c.boxes(b, box, s, more, len(b.items), 40)
}

func (c *composer) boxes(b block, box Box, s, more float64, cols int, gap float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := len(b.items)
	rows := (n + cols - 1) / cols
	px, py := k.pads()
	if b.ordered && n > 3 {
		px = min(px, 20)
	}
	w := (box.W - gap*float64(cols-1)) / float64(cols)
	sign, before := 0.0, false
	iconic := slices.ContainsFunc(b.items, func(i item) bool { return findIcon(i.icon) != nil })
	if iconic || b.ordered {
		sign = 50 * s
		before = !b.ordered && w > 430 // beside the text rather than above it
	}
	in := w - 2*px
	if before {
		in -= sign + 18
	}
	text := func(it item, p plate) (ps []para) {
		if len(it.lead) > 0 {
			ps = append(ps, para{size: 23 * s, lead: 1.25, ink: p.ink, runs: it.lead})
		}
		if len(it.runs) > 0 {
			ps = append(ps, para{size: 18.5 * s, lead: 1.42, gap: 8 * s, ink: p.dim, runs: it.runs})
			if len(it.lead) == 0 {
				ps[0].size, ps[0].ink = 20.5*s, p.ink
			}
		}
		return ps
	}
	mark := k.style.box == filled || k.style.box == glassy || k.style.box == tinted
	top := 0.0 // what stands above the text
	switch {
	case sign > 0 && !before:
		top = sign + 18*s
	case sign == 0 && mark:
		top = 22
	}
	h := 0.0
	for _, it := range b.items {
		h = max(h, c.f.height(text(it, plate{}), in)+top+2*py, map[bool]float64{true: sign + 2*py}[before])
	}
	h += more / float64(rows)
	for i, it := range b.items {
		st := c.next()
		row := i / cols
		x := box.X + float64(i%cols)*(w+gap)
		if last := n - row*cols; last < cols { // the last row is centred if it is not full
			x += float64(cols-last) * (w + gap) / 2
			if k.style.box == ruled {
				x = box.X + float64(i%cols)*(w+gap)
			}
		}
		q := Box{x, box.Y + float64(row)*(h+gap), w, h}
		p := k.plate(q, i, it.key, st, "Card")
		out = append(out, p.shapes...)
		t := Box{q.X + px, q.Y + py + top, in, h - 2*py - top}
		at := Box{q.X + px, q.Y + py, sign, sign}
		switch {
		case b.ordered && findIcon(it.icon) != nil:
			out = append(out, k.badge(p, at, it.icon, "", st)...)
			out = append(out, shape{kind: words, Box: Box{q.right() - px - 60, at.Y, 60, sign}, middle: true, name: "Number", step: st, text: []para{{size: 26 * s, lead: 1.1, ink: p.dim, align: right, head: true, runs: []run{{text: strconv.Itoa(i + 1), bold: true}}}}})
		case b.ordered:
			out = append(out, k.badge(p, at, "", strconv.Itoa(i+1), st)...)
		case sign > 0:
			out = append(out, k.badge(p, at, it.icon, "", st)...)
			if before {
				t.X += sign + 18
			}
		case mark && k.style.box == tinted:
			out = append(out, shape{kind: oval, Box: Box{t.X, q.Y + py - 2, 14, 14}, fill: p.mark, name: "Mark", step: st})
		case mark:
			out = append(out, shape{kind: rect, Box: Box{t.X, q.Y + py - 2, 34, 6}, round: 3, fill: p.mark, name: "Mark", step: st})
		}
		out = append(out, shape{kind: words, Box: t, text: text(it, p), name: "Text", step: st, middle: before && h < 190*s})
		if b.ordered && i%cols < cols-1 && i < n-1 && k.style.box != ruled {
			m := q.Y + py + sign/2
			out = append(out, shape{kind: path, segs: []seg{move(q.right()+8, m), line(q.right()+gap-8, m)}, line: k.dim.mix(k.ground, 0.2), width: 2.2, at: true, name: "Arrow", step: st})
		}
	}
	return out, float64(rows)*h + gap*float64(rows-1) - more, nil
}

// timeline sets dates along a line: across the page if they fit, or else down.
func (c *composer) timeline(b block, box Box, s, more float64) (out []shape, _ float64, _ error) {
	k := c.k
	n := len(b.items)
	say := func(it item) []para { return []para{{size: 18.5 * s, lead: 1.38, ink: k.dim, runs: it.runs}} }
	date := func(it item, size float64) []para {
		return []para{{size: size, lead: 1.15, ink: k.loud, head: true, runs: it.lead}}
	}
	dot := func(m Pt, it item, st int) []shape {
		d := 18.0
		o := []shape{}
		if it.key {
			o = append(o, shape{kind: oval, Box: Box{m.X - 20, m.Y - 20, 40, 40}, fill: k.accent.thin(0.25), name: "Ring", step: st})
			d = 24
			if findIcon(it.icon) != nil {
				o[0].Box = Box{m.X - 31, m.Y - 31, 62, 62}
			}
		}
		if i, ok := k.icon(it.icon, Box{m.X - 12, m.Y - 12, 24, 24}, k.onAccent, st); ok {
			return append(o, shape{kind: oval, Box: Box{m.X - 22, m.Y - 22, 44, 44}, fill: k.accent, line: k.ground, width: 3, name: "Point", step: st}, i)
		}
		return append(o, shape{kind: oval, Box: Box{m.X - d/2, m.Y - d/2, d, d}, fill: k.accent, line: k.ground, width: 3, name: "Point", step: st})
	}
	rail := k.accent.mix(k.ground, 0.55)
	if box.W < 760 || n > 7 {
		size := 24 * s
		in := 0.0
		for _, it := range b.items {
			in = max(in, c.f.widest(date(it, size)))
		}
		line0 := len(out)
		out = append(out, shape{})
		x := box.X + in + 38
		y, first, last := 0.0, 0.0, 0.0
		for i, it := range b.items {
			st := c.next()
			ps := say(it)
			h := max(c.f.height(ps, box.right()-x-34), 34*s)
			m := box.Y + y + 14*s
			if first == 0 {
				first = m
			}
			last = m
			out = append(out, shape{kind: words, Box: Box{box.X, m - 20*s, in + 4, 40 * s}, text: date(it, size), middle: true, name: "Date", step: st})
			out = append(out, dot(Pt{x, m}, it, st)...)
			ps[0].ink = k.ink
			out = append(out, shape{kind: words, Box: Box{x + 34, box.Y + y, box.right() - x - 34, h}, text: ps, name: "Text", step: st})
			y += h + 18*s
			if i < n-1 {
				y += more / float64(n-1)
			}
		}
		out[line0] = shape{kind: path, segs: []seg{move(x, first), line(x, last)}, line: rail, width: 3, name: "Line"}
		return out, y - 18*s - more, nil
	}
	const gap = 24
	w := (box.W - gap*float64(n-1)) / float64(n)
	alt := n > 4 // above and below in turn, which gives each more room
	room := w
	if alt {
		room = min(1.75*w, 300, 1.5*w+gap-8) // the last one is moved to the left to stay on the page
	}
	size := 34 * s
	for _, it := range b.items {
		size = min(size, size*room/max(1, wide(c.f.head, said(it.lead), size)))
	}
	up, down := 0.0, 0.0
	hs := make([]float64, n)
	for i, it := range b.items {
		hs[i] = c.f.height(date(it, size), room) + 6*s + c.f.height(say(it), room)
		if alt && i%2 == 1 {
			up = max(up, hs[i]+34)
		} else {
			down = max(down, hs[i]+34)
		}
	}
	up = max(up, 22)
	y := box.Y + up + more*0.4
	if !alt {
		y = box.Y + up + more*0.2
	}
	out = append(out, shape{kind: path, segs: []seg{move(box.X, y), line(box.right(), y)}, line: rail, width: 3, name: "Line"})
	for i, it := range b.items {
		st := c.next()
		x := box.X + float64(i)*(w+gap)
		if alt {
			x = min(x, box.right()-room)
		}
		m := Pt{box.X + float64(i)*(w+gap) + 11, y}
		out = append(out, dot(m, it, st)...)
		t := y + 34
		if alt && i%2 == 1 {
			t = y - 34 - hs[i]
		}
		d := c.f.height(date(it, size), room)
		out = append(out, shape{kind: words, Box: Box{x, t, room, d}, text: date(it, size), name: "Date", step: st},
			shape{kind: words, Box: Box{x, t + d + 6*s, room, hs[i] - d - 6*s}, text: say(it), name: "Text", step: st})
	}
	return out, up + down, nil
}
