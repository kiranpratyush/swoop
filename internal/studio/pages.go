package studio

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func (c *composer) page(t sheetText, i, n int) (page, error) {
	k := c.k
	c.steps = 0
	if k.base != nil {
		return c.templated(t, i, n)
	}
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
	little := len(rest) == 0 || len(rest) == 1 && rest[0].kind == prose && len([]rune(said(rest[0].runs))) < 220
	photo1 := len(pics) == 1 && !pics[0].drawn
	switch {
	case t.title != "" && little && len(pics) <= 1 && (i == 0 && n > 1 || t.big || len(pics) == 0):
		c.cover(&p, t, rest, pics, i == 0 || i == n-1)
		return p, nil
	case len(rest) == 1 && rest[0].kind == quote && len(pics) == 0:
		c.quote(&p, t.title, rest[0].runs)
		return p, nil
	case len(rest) == 0 && len(pics) > 0:
		c.gallery(&p, t.title, pics, refs, nil)
		return p, nil
	case little && photo1 && t.title != "" && refs[0].caption == "" && k.w > k.h && wideEnough(pics[0]):
		c.gallery(&p, t.title, pics, refs, rest[0].runs)
		return p, nil
	}
	k.behind(&p)
	m := c.margin()
	area := Box{m, m * 0.8, k.w - 2*m, k.h - m*0.8 - 62}
	if n == 1 && t.title == "" {
		area = Box{m * 0.6, m * 0.6, k.w - 1.2*m, k.h - 1.2*m}
	}
	free := Box{0, 0, k.w, k.h}
	if len(pics) > 0 {
		area, free = c.beside(&p, pics, area, i, slices.ContainsFunc(rest, broad))
	}
	if n > 1 {
		c.foot(&p, t.title, area, i)
	}
	if t.title != "" {
		area = c.top(&p, t, area, free, i, len(pics) == 0 && !slices.ContainsFunc(rest, broad))
	}
	if len(pics) > 0 && len(rest) == 1 && rest[0].kind == quote {
		c.saying(&p, rest[0].runs, area, 34, k.ink, k.loud, k.loud)
		return p, nil
	}
	s, err := c.fill(rest, room{Box: area, narrow: len(pics) > 0, high: k.style.top == beside_})
	p.add(s...)
	return p, err
}

// broad is what needs the whole width.
func broad(b block) bool {
	return b.kind == graph || b.kind == plot || b.kind == table || b.kind == columns_
}

func wideEnough(p *Picture) bool {
	b := p.img.Bounds()
	return float64(b.Dx()) >= 1.25*float64(b.Dy())
}

func (c *composer) foot(p *page, title string, area Box, i int) {
	k := c.k
	at, name := strconv.Itoa(i+1), ""
	if c.name != "" && c.name != title {
		name = clip(c.name, 60)
	}
	a, runs := left, []run{{text: strings.TrimSpace(name + "   " + at)}}
	switch k.style.top {
	case centred:
		a = center
	case coded, beside_:
		a, runs = right, []run{{text: strings.TrimSpace(name + "  /  " + at)}}
		if name == "" {
			runs[0].text = at
		}
	}
	ps := []para{{size: 13.5, ink: k.dim, align: a, runs: runs}}
	p.add(shape{kind: words, Box: Box{area.X, k.h - 44, area.W, 20}, role: footer, name: "Footer", text: ps})
}

// top writes the title and returns the room below it, or beside it.
func (c *composer) top(p *page, t sheetText, area, free Box, i int, may bool) Box {
	k := c.k
	size := 40 * k.style.title
	if area.W < 700 {
		size *= 0.9
	}
	title := func(b Box, size float64, lines int, ink Ink, a align) float64 {
		ps := c.heading(t.title, size, b.W, lines, ink)
		ps[0].align = a
		b.H = c.f.height(ps, b.W)
		p.add(shape{kind: words, Box: b, text: ps, title: true, name: "Title"})
		return b.H
	}
	const sign = 46.0
	own := plate{mark: k.accent, on: k.onAccent, loud: k.loud}
	switch k.style.top {
	case beside_:
		rule := shape{kind: rect, Box: Box{area.X, area.Y, area.W, 2}, fill: k.ink, name: "Rule"}
		if may && area.W > 1000 && area.W > area.H {
			w := area.W * 0.27
			rule.W = w
			b := k.badge(own, Box{area.X, area.Y + 24, sign, sign}, t.icon, "", 0)
			y := area.Y + 20
			if b != nil {
				y += sign + 16
			}
			p.add(append(b, rule)...)
			title(Box{area.X, y, w, 0}, size*0.92, 6, k.ink, left)
			return Box{area.X + w + 48, area.Y, area.W - w - 48, area.H}
		}
		p.add(rule)
		h := title(Box{area.X, area.Y + 18, area.W, 0}, size, 2, k.ink, left)
		return below(area, h+18+28)
	case banner:
		b := Box{area.X, 26, area.W, 0}
		x := b.X
		if q := k.badge(plate{mark: k.onAccent, on: k.accent}, Box{x, 0, sign, sign}, t.icon, "", 0); q != nil {
			b.X, b.W = b.X+sign+18, b.W-sign-18
		}
		ps := c.heading(t.title, size*0.95, b.W, 2, k.onAccent)
		h := c.f.height(ps, b.W)
		// Behind everything, so that it goes into the layout.
		p.shapes = slices.Insert(p.shapes, 0, shape{kind: rect, Box: Box{free.X, free.Y, free.W, h + 52}, fill: k.accent, name: "Band", still: true})
		p.add(k.badge(plate{mark: k.onAccent, on: k.accent}, Box{x, free.Y + 26 + (h-sign)/2, sign, sign}, t.icon, "", 0)...)
		p.add(shape{kind: words, Box: Box{b.X, free.Y + 26, b.W, h}, text: ps, title: true, name: "Title"})
		end := free.Y + h + 52 + 36
		return Box{area.X, end, area.W, area.bottom() - end}
	case coded:
		y := area.Y - 6
		say := fmt.Sprintf("%02d", i+1)
		in := 0.0
		if q := k.badge(own, Box{area.X, y, 24, 24}, t.icon, "", 0); q != nil {
			p.add(q...)
			in = 34
		}
		p.add(shape{kind: words, Box: Box{area.X + in, y, area.W - in, 24}, name: "Number", text: []para{{size: 17, ink: k.loud, head: true, runs: []run{{text: say, bold: true}}}}})
		h := title(Box{area.X, y + 32, area.W, 0}, size, 2, k.ink, left)
		y += 32 + h + 16
		p.add(shape{kind: path, segs: []seg{move(area.X, y), line(area.right(), y)}, line: k.dim.mix(k.ground, 0.45), width: 1.3, name: "Rule"},
			shape{kind: rect, Box: Box{area.X, y - 2, 64, 4}, fill: k.accent, name: "Rule"})
		y += 28
		return Box{area.X, y, area.W, area.bottom() - y}
	case centred:
		y := area.Y - 8
		if q := k.badge(own, Box{area.mid().X - sign/2, y, sign, sign}, t.icon, "", 0); q != nil {
			p.add(q...)
			y += sign + 12
		}
		h := title(Box{area.X, y, area.W, 0}, size, 2, k.ink, center)
		y += h + 14
		for j := range 3 {
			p.add(shape{kind: oval, Box: Box{area.mid().X - 22 + float64(j)*18, y, 9, 9}, fill: k.tone(j), name: "Dot"})
		}
		y += 9 + 26
		return Box{area.X, y, area.W, area.bottom() - y}
	}
	x := area.X
	b := area
	if findIcon(t.icon) != nil {
		b.X, b.W = b.X+sign+18, b.W-sign-18
	}
	h := title(b, size, 2, k.ink, left)
	p.add(k.badge(own, Box{x, area.Y + (h-sign)/2, sign, sign}, t.icon, "", 0)...)
	return below(area, h+28)
}

func below(b Box, d float64) Box { return Box{b.X, b.Y + d, b.W, b.H - d} }

// cover is a page that is mostly its title: the first, the last, or one that opens a part.
func (c *composer) cover(p *page, t sheetText, rest []block, pics []*Picture, outer bool) {
	k, m := c.k, c.margin()
	p.cover = true
	tall := k.h > k.w
	text := Box{m, m, k.w - 2*m, k.h - 2*m} // where the words may stand
	ink, soft, sign := white, white.thin(0.86), white
	size, at := 66.0, 0.5 // how far down the words are
	a := left
	if !outer {
		size = 56
	}
	var pic *Picture
	if len(pics) == 1 {
		pic = pics[0]
	}
	// half gives one side to the picture and returns the other.
	half := func(share float64, inset float64) Box {
		if tall {
			b := Box{0, 0, k.w, k.h * 0.52}
			p.add(frameOf(k, pic, b.in(inset), 0, 0)...)
			return Box{m, b.bottom() + m*0.7, k.w - 2*m, k.h - b.bottom() - 1.7*m}
		}
		w := k.w * share
		p.add(frameOf(k, pic, Box{k.w - w, 0, w, k.h}.in(inset), 0, 0)...)
		return Box{m, m, k.w - w - 1.8*m, k.h - 2*m}
	}
	left62 := func() {
		if !tall {
			text.W *= 0.62
		}
	}
	plainly := func() { ink, soft, sign = k.ink, k.dim, k.accent }
	r := min(k.w, k.h)
	full := func() { // the picture is everywhere, darker where the words stand
		dark, clear := k.deep.thin(0.95), k.deep.thin(0.08)
		if tall {
			dark, clear = clear, dark
		}
		p.ground = k.deep
		p.add(shape{kind: photo, Box: Box{0, 0, k.w, k.h}, pic: pic, name: pic.Title},
			shape{kind: rect, Box: Box{0, 0, k.w, k.h}, fill: dark, to: &clear, down: tall, name: "Shade"})
		left62()
		if tall {
			at = 1
		}
	}
	front := k.style.front
	switch {
	case pic != nil && pic.drawn && front != printed && front != quiet:
		p.ground = k.deep
		text = half(0.46, 28)
	case front == discs:
		if pic != nil {
			full()
			break
		}
		if !outer {
			p.ground, ink, soft, sign = k.accent, k.onAccent, k.onAccent.thin(0.88), k.onAccent
			p.add(shape{kind: oval, Box: Box{k.w - r*0.55, k.h - r*0.6, r * 0.95, r * 0.95}, fill: k.onAccent.thin(0.1), name: "Circle", still: true})
			left62()
			break
		}
		p.ground = k.deep
		x, y := k.w-r*0.36, r*0.42
		if tall {
			y = r * 0.3
		}
		ring := func(d, a float64) shape {
			return shape{kind: oval, Box: Box{x - d/2, y - d/2, d, d}, line: k.accent.thin(a), width: 2, name: "Ring", still: true}
		}
		far := k.accent.mix(k.deep, 0.55)
		p.add(ring(r*1.42, 0.22), ring(r*1.16, 0.4),
			shape{kind: oval, Box: Box{x - r*0.44, y - r*0.44, r * 0.88, r * 0.88}, fill: k.accent, to: &far, down: true, name: "Circle", still: true})
		if s, ok := k.icon(t.icon, Box{x - r*0.17, y - r*0.17, r * 0.34, r * 0.34}, k.onAccent, 0); ok {
			s.width *= 0.6
			p.add(s)
			t.icon = ""
		}
		if tall {
			at = 1
		} else {
			text.W = k.w*0.58 - m
		}
	case front == printed:
		plainly()
		if pic != nil {
			text = half(0.44, 0)
		} else if !tall {
			w := k.w * 0.24
			p.add(shape{kind: rect, Box: Box{k.w - w, 0, w, k.h}, fill: k.accent, name: "Panel", still: true})
			if s, ok := k.icon(t.icon, Box{k.w - w*0.72, k.h/2 - w*0.22, w * 0.44, w * 0.44}, k.onAccent, 0); ok {
				p.add(s)
				t.icon = ""
			}
			text.W = k.w - w - 2*m
		}
		p.add(shape{kind: rect, Box: Box{text.X, text.Y, text.W, 2}, fill: k.ink, name: "Rule"},
			shape{kind: rect, Box: Box{text.X, text.bottom(), text.W, 2}, fill: k.ink, name: "Rule"})
		text = Box{text.X, text.Y + 28, text.W, text.H - 52}
		at, size = 0, size*1.12
	case front == poster:
		p.ground, ink, soft, sign = k.accent, k.onAccent, k.onAccent.mix(k.accent, 0.1), k.onAccent
		if pic != nil {
			text = half(0.46, 0)
		} else {
			d := r * 0.09
			p.add(shape{kind: path, name: "Steps", still: true, fill: k.onAccent.thin(0.14), segs: []seg{move(k.w, k.h), line(k.w-7*d, k.h), line(k.w-7*d, k.h-1.4*d), line(k.w-5*d, k.h-1.4*d),
				line(k.w-5*d, k.h-3.2*d), line(k.w-3*d, k.h-3.2*d), line(k.w-3*d, k.h-5.4*d), line(k.w-1.2*d, k.h-5.4*d), line(k.w-1.2*d, k.h-8*d), line(k.w, k.h-8*d), shut}})
			if !tall {
				text.W *= 0.82
			}
		}
		at, size = 1, size*1.1
	case front == blueprint:
		if pic != nil {
			full()
		} else {
			p.ground = k.deep
			p.add(k.net(white.thin(0.07)))
			left62()
			p.add(c.wires(text.right()+30, tall)...)
		}
		b := Box{m * 0.55, m * 0.55, k.w - 1.1*m, k.h - 1.1*m}
		const l = 34.0
		p.add(shape{kind: path, line: k.accent, width: 3, name: "Corners", still: true, segs: []seg{move(b.X, b.Y+l), line(b.X, b.Y), line(b.X+l, b.Y), move(b.right()-l, b.Y), line(b.right(), b.Y), line(b.right(), b.Y+l),
			move(b.right(), b.bottom()-l), line(b.right(), b.bottom()), line(b.right()-l, b.bottom()), move(b.X+l, b.bottom()), line(b.X, b.bottom()), line(b.X, b.bottom()-l)}})
		sign, size = k.accent, size*0.84
	case front == confetti:
		if pic != nil {
			full()
			break
		}
		plainly()
		p.ground = k.ground.mix(k.accent, map[bool]float64{true: 0.2, false: 0.12}[k.dark])
		soft = k.ink.mix(p.ground, 0.22)
		for j, b := range [][4]float64{{-0.12, -0.2, 0.42, 0.42}, {0.86, -0.12, 0.3, 0.3}, {0.9, 0.62, 0.5, 0.5}, {-0.06, 0.8, 0.34, 0.34}, {0.2, 0.9, 0.09, 0.09}, {0.76, 0.12, 0.06, 0.06}, {0.12, 0.62, 0.045, 0.045}} {
			p.add(shape{kind: oval, Box: Box{b[0] * k.w, b[1] * k.h, b[2] * r, b[3] * r}, fill: k.tone(j), name: "Dot", still: true})
		}
		text, a = Box{k.w * 0.17, k.h * 0.14, k.w * 0.66, k.h * 0.7}, center
	case front == quiet:
		plainly()
		if pic != nil {
			text = half(0.46, m*0.7)
		} else {
			text.W *= 0.8
		}
		at = 1
		if t.icon == "" {
			p.add(shape{kind: rect, Box: Box{text.X, text.Y, 30, 30}, fill: k.accent, name: "Mark", still: true})
		}
	case front == aurora:
		if pic != nil {
			full()
			break
		}
		p.ground = k.deep.mix(Ink{0, 0, 0, 1}, 0.4)
		p.add(k.haze(Box{k.w * 0.4, -k.h * 0.75, k.w * 0.95, k.h * 1.6}, k.accent, 0.62), k.haze(Box{-k.w * 0.3, k.h * 0.3, k.w * 0.95, k.h * 1.35}, k.apart[1], 0.36), k.haze(Box{k.w * 0.55, k.h * 0.55, k.w * 0.7, k.h * 0.9}, k.apart[0], 0.28))
		text, a = Box{k.w * 0.13, m, k.w * 0.74, k.h - 2*m}, center
	}
	var out []shape
	top := 0.0
	const d = 72.0
	own := plate{mark: sign, on: readable(sign), loud: sign}
	if b := k.badge(own, Box{0, 0, d, d}, t.icon, "", 0); b != nil {
		top = d + 26
	}
	ps := c.heading(t.title, size, text.W, 4, ink)
	ps[0].align = a
	h := c.f.height(ps, text.W)
	var sub []para
	sh := 0.0
	if len(rest) > 0 {
		sub = []para{{size: 25, lead: 1.4, ink: soft, align: a, runs: rest[0].runs}}
		sh = c.f.height(sub, text.W) + 24
	}
	y := text.Y + (text.H-top-h-sh)*at
	x := text.X
	if a == center {
		x = text.mid().X - d/2
	}
	out = append(out, k.badge(own, Box{x, y, d, d}, t.icon, "", 0)...)
	y += top
	p.add(append(out, shape{kind: words, Box: Box{text.X, y, text.W, h}, text: ps, title: true, name: "Title"})...)
	if sub != nil {
		if front == printed { // it stands at the foot of the column
			y = text.bottom() - sh - h + 8
		}
		p.add(shape{kind: words, Box: Box{text.X, y + h + 24, text.W, sh - 24}, text: sub, role: subtitle, name: "Subtitle", step: c.next()})
	}
}

// wires is a drawing of points and lines for a technical cover.
func (c *composer) wires(x0 float64, tall bool) (out []shape) {
	k := c.k
	if tall {
		return nil
	}
	w, h := k.w-x0-c.margin()*1.3, k.h*0.62
	at := func(x, y float64) Pt { return Pt{x0 + x*w, k.h*0.19 + y*h} }
	ps := []Pt{at(0.05, 0.5), at(0.42, 0.12), at(0.42, 0.88), at(0.95, 0.12), at(0.95, 0.88), at(0.68, 0.5)}
	var s []seg
	for _, e := range [][2]int{{0, 1}, {0, 2}, {1, 3}, {2, 4}, {1, 5}, {2, 5}, {5, 3}, {5, 4}} {
		a, b := ps[e[0]], ps[e[1]]
		s = append(s, move(a.X, a.Y), line(b.X, b.Y))
	}
	out = append(out, shape{kind: path, segs: s, line: k.accent.thin(0.6), width: 1.6, name: "Lines", still: true})
	for i, p := range ps {
		d := 15.0
		f := k.deep
		if i == 5 || i == 0 {
			d, f = 24, k.accent
		}
		out = append(out, shape{kind: oval, Box: Box{p.X - d/2, p.Y - d/2, d, d}, fill: f, line: k.accent, width: 2, name: "Point", still: true})
	}
	return out
}

func (c *composer) quote(p *page, title string, rs []run) {
	k, m := c.k, c.margin()
	p.ground = k.card
	ink, loud, dim := k.ink, k.loud, k.dim
	switch k.style.back {
	case dusk:
		p.ground = k.ground
		k.behind(p)
	case paper, squares:
		p.ground = k.ground
		k.behind(p)
	}
	if k.style.box == barred {
		p.ground, ink, loud, dim = k.accent, k.onAccent, k.onAccent, k.onAccent
	}
	w := min(k.w-2*m-60, 980)
	x := (k.w - w) / 2
	c.saying(p, rs, Box{x, m, w, k.h - 2*m}, 44, ink, loud, loud)
	if title != "" {
		p.add(shape{kind: words, Box: Box{x, m * 0.8, w, 30}, title: true, name: "Title", text: []para{{size: 19, ink: dim, runs: []run{{text: title, bold: true}}}}})
	}
}

// saying sets somebody's words large, with who said them below.
func (c *composer) saying(p *page, rs []run, b Box, size float64, ink, mark, loud Ink) {
	var by []run
	text := slices.Clone(rs)
	if i := slices.IndexFunc(text, func(r run) bool { return r.text == "\n" }); i >= 0 {
		if s := strings.TrimSpace(said(text[i:])); strings.HasPrefix(s, "—") || strings.HasPrefix(s, "–") || strings.HasPrefix(s, "-") {
			by, text = []run{{text: strings.TrimSpace(strings.TrimLeft(s, "—–- "))}}, text[:i]
		}
	}
	var ps []para
	for ; ; size -= 2 {
		ps = []para{{size: size, lead: 1.35, ink: ink, head: c.f.serif, runs: text}}
		if size < 20 || c.f.height(ps, b.W) < b.H*0.62 {
			break
		}
	}
	h := c.f.height(ps, b.W)
	d := size * 2.4
	y := b.Y + (b.H-h)/2 + d*0.2
	p.add(shape{kind: words, Box: Box{b.X - 4, y - d*0.94, d, d}, name: "Mark", text: []para{{size: size * 2.95, lead: 1, ink: mark, head: true, runs: []run{{text: "“", bold: true}}}}},
		shape{kind: words, Box: Box{b.X, y, b.W, h}, text: ps, name: "Quote"})
	if by != nil {
		p.add(shape{kind: rect, Box: Box{b.X, y + h + 24 + 15, 28, 2.5}, fill: mark, name: "Line", step: c.next()},
			shape{kind: words, Box: Box{b.X + 42, y + h + 24, b.W - 42, 32}, name: "By", step: c.steps, middle: true, text: []para{{size: 21, ink: loud, runs: strong(by)}}})
	}
}
