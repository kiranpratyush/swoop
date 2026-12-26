package studio

// style is a family of designs: which letters, what stands behind text, where the title
// goes, what the first page looks like. Colour and size are chosen apart from it, so any
// family goes with any of them.
type style struct {
	name       string
	head, body []string // fonts by preference; what a system lacks is passed over
	heavy      bool     // headings in bold letters
	light      bool     // or in thin ones
	title      float64  // size of headings, 1 being usual
	corner     float64  // of boxes
	box        boxKind
	top        topKind
	front      frontKind
	back       backKind
	curves     bool // connections swing instead of running square
	night      bool // dark unless said otherwise
}

type (
	boxKind   int // what holds a piece of text together
	topKind   int // how a title stands on its page
	frontKind int // what covers are made of
	backKind  int // what lies behind everything
)

const (
	filled  boxKind = iota
	ruled           // only a line above
	barred          // a square block with a thick edge
	drafted         // thin lines, marked corners
	tinted          // each in a colour of its own
	glassy          // a soft edge on a dark ground
)

const (
	above   topKind = iota
	beside_         // in a column of its own
	banner
	coded // numbered, over a thin line
	centred
)

const (
	discs frontKind = iota
	printed
	poster
	blueprint
	confetti
	quiet
	aurora
)

const (
	empty backKind = iota
	paper
	squares
	dusk
)

var (
	sans  = []string{"Segoe UI", "Noto Sans", "Open Sans", "Roboto", "DejaVu Sans", "Liberation Sans", "Arial"}
	book  = []string{"Georgia", "Noto Serif", "DejaVu Serif", "Liberation Serif", "Times New Roman"}
	type_ = []string{"Consolas", "Noto Sans Mono", "DejaVu Sans Mono", "Liberation Mono", "Courier New"}
)

// The first is what is used if none is named.
var styles = []style{
	{name: "clean", heavy: true, title: 1, corner: 16, box: filled, top: above, front: discs},
	{name: "editorial", head: book, title: 1.08, corner: 0, box: ruled, top: beside_, front: printed, back: paper},
	{name: "bold", head: []string{"Arial Black", "Segoe UI Black", "Noto Sans Black"}, heavy: true, title: 1.02, corner: 0, box: barred, top: banner, front: poster},
	{name: "technical", head: type_, heavy: true, title: 0.86, corner: 3, box: drafted, top: coded, front: blueprint, back: squares},
	{name: "playful", head: []string{"Trebuchet MS", "Nunito", "Quicksand"}, heavy: true, title: 1.04, corner: 28, box: tinted, top: centred, front: confetti, curves: true},
	{name: "minimal", head: []string{"Segoe UI Light", "Noto Sans Light"}, light: true, title: 1.06, corner: 0, box: ruled, top: above, front: quiet},
	{name: "glow", heavy: true, title: 1.04, corner: 20, box: glassy, top: above, front: aurora, back: dusk, night: true},
}

func styleOf(name string) *style {
	for i := range styles {
		if styles[i].name == name {
			return &styles[i]
		}
	}
	return nil
}

// plate is what stands behind a piece of text, and how text on it is coloured.
type plate struct {
	shapes          []shape
	ink, dim, loud  Ink
	mark, on        Ink // of small marks, and what is written on them
	accent, ground_ Ink
}

// pads is how far text stays from the edges of a plate.
func (k *look) pads() (x, y float64) {
	switch k.style.box {
	case ruled:
		return 0, 20
	case barred:
		return 24, 28
	case drafted:
		return 22, 22
	}
	return 26, 26
}

// plate draws the i-th of several. The key one stands out from the others.
func (k *look) plate(b Box, i int, key bool, step int, name string) plate {
	p := plate{ink: k.ink, dim: k.dim, loud: k.loud, mark: k.accent, on: k.onAccent, ground_: k.card}
	s := shape{kind: rect, Box: b, round: k.style.corner, fill: k.card, name: name, step: step}
	if key && k.style.box != ruled {
		s.fill = k.accent
		p.ink, p.dim, p.loud = k.onAccent, k.onAccent.mix(k.accent, 0.1), k.onAccent
		p.mark, p.on, p.ground_ = k.onAccent, k.accent, k.accent
		p.shapes = []shape{s}
		return p
	}
	switch k.style.box {
	case ruled:
		s.round, s.H, s.fill = 0, 2, k.ink
		if k.style.light {
			s.H, s.fill = 1.2, k.dim.mix(k.ground, 0.4)
		}
		p.ground_ = k.ground
		if key {
			s.H, s.fill = 7, k.accent
			p.ink = k.loud
		}
	case barred:
		p.shapes = []shape{s, {kind: rect, Box: Box{b.X, b.Y, b.W, 8}, fill: k.accent, name: "Edge", step: step}}
		return p
	case drafted:
		s.line, s.width = k.dim.mix(k.ground, 0.45), 1.3
		s.fill = k.ground
		p.ground_ = k.ground
		const l = 14.0
		r, d := b.right(), b.bottom()
		p.shapes = []shape{s, {kind: path, line: k.accent, width: 3, name: "Corners", step: step, segs: []seg{
			move(b.X, b.Y+l), line(b.X, b.Y), line(b.X+l, b.Y), move(r-l, d), line(r, d), line(r, d-l)}}}
		return p
	case tinted:
		c := k.tone(i)
		s.fill = k.ground.mix(c, map[bool]float64{true: 0.24, false: 0.15}[k.dark])
		p.mark, p.on, p.ground_ = c, readable(c), s.fill
		p.loud = legible(c, s.fill, k.dark)
		p.dim = k.dim.mix(k.ink, 0.35)
	case glassy:
		s.line, s.width = k.hair, 1.3
		to := k.card.mix(k.ground, 0.55)
		s.to, s.down = &to, true
	}
	p.shapes = []shape{s}
	return p
}

// on is the look for things that stand on a plate.
func (k *look) on(p plate, key bool) *look {
	n := *k
	n.dim, n.loud, n.ground = p.dim, p.loud, p.ground_
	if k.style.box != ruled {
		n.ink = p.ink
	}
	if key && k.style.box != ruled {
		n.accent, n.onAccent, n.hair = p.mark, p.on, p.mark.mix(p.ground_, 0.6)
		n.card = p.ground_.mix(p.mark, 0.12)
	}
	return &n
}

// tone is the colour of the i-th of several things that are to look different.
func (k *look) tone(i int) Ink {
	if i%len(k.series) == 0 {
		return k.accent
	}
	return k.apart[(i%len(k.series)-1)%len(k.apart)]
}

// badge is a small sign with an icon or a few letters in it.
func (k *look) badge(p plate, b Box, name, text string, step int) []shape {
	round, fill, ink := b.H/2, p.mark, p.on
	switch k.style.box {
	case barred, drafted, ruled:
		round = min(k.style.corner, 4)
	case filled, glassy:
		round = b.H * 0.28
	}
	bare := k.style.box == ruled || k.style.box == drafted
	if bare {
		fill, ink = Ink{}, p.mark
		if text != "" || !k.dark {
			ink = p.loud
		}
	}
	s := shape{kind: rect, Box: b, round: round, fill: fill, middle: true, name: "Badge", step: step}
	if text == "" {
		in := b.H * 0.24
		if bare {
			in = 0
		}
		q := b.in(in)
		if bare {
			q.X, q.Y, q.W, q.H = b.X, b.Y, b.H*0.9, b.H*0.9
		}
		i, ok := k.icon(name, q, ink, step)
		switch {
		case !ok:
			return nil
		case bare:
			return []shape{i}
		}
		return []shape{s, i}
	}
	size := b.H * 0.46
	if bare {
		size = b.H * 0.72
	}
	a := center
	if bare {
		a = left
	}
	s.text = []para{{size: size, lead: 1.1, ink: ink, align: a, head: true, runs: []run{{text: text, bold: true}}}}
	return []shape{s}
}

// behind puts what lies under a whole page there.
func (k *look) behind(p *page) {
	switch k.style.back {
	case squares:
		p.add(k.net(k.hair.thin(0.55)))
	case dusk:
		p.add(k.haze(Box{k.w * 0.45, -k.h * 0.7, k.w * 0.95, k.h * 1.4}, k.accent, 0.26), k.haze(Box{-k.w * 0.35, k.h * 0.45, k.w * 0.8, k.h * 1.1}, k.apart[1], 0.13))
	}
}

func (k *look) net(ink Ink) shape {
	const d = 40.0
	var s []seg
	for x := d; x < k.w; x += d {
		s = append(s, move(x, 0), line(x, k.h))
	}
	for y := d; y < k.h; y += d {
		s = append(s, move(0, y), line(k.w, y))
	}
	return shape{kind: path, segs: s, line: ink, width: 0.8, name: "Grid", still: true}
}

// haze is light that fades from the middle outwards.
func (k *look) haze(b Box, c Ink, strong float64) shape {
	to := c.thin(0)
	return shape{kind: oval, Box: b, fill: c.thin(strong), to: &to, radial: true, name: "Light", still: true}
}
