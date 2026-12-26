package studio

import (
	"fmt"
	"math"
	"strings"
)

// scheme writes colours as those of the theme, so that a deck changes with it when another
// template is laid over it. What cannot be had from the theme stays as it is.
type scheme struct {
	slots []slot
	known map[tint]mark
}

// mark is a colour as it is written, and how much of it covers.
type mark struct {
	xml string
	a   float64
}

// use is what a colour is for. An area may let what is behind it shine through, which text
// and the ground of a page may not.
type use int

const (
	opaque use = iota
	area
	thinLine
)

type tint struct {
	Ink
	use
}

type slot struct {
	name string
	ink  Ink
}

// ours is the scheme of a deck without a template. Its light colours are the light ones of
// the theme also where the ground is dark, as in any template.
func (k *look) ours() *scheme {
	s := &scheme{known: map[tint]mark{}, slots: []slot{{"bg1", k.ground}, {"tx1", k.ink}, {"bg2", k.card}, {"tx2", k.dim}, {"accent1", k.accent}}}
	for i, c := range k.series[1:6] {
		s.slots = append(s.slots, slot{fmt.Sprintf("accent%d", i+2), c})
	}
	return s
}

func near(a, b Ink, by int) bool {
	f := func(x, y uint8) bool { return max(int(x)-int(y), int(y)-int(x)) <= by }
	return f(a.R, b.R) && f(a.G, b.G) && f(a.B, b.B)
}

func srgb(i Ink) string { return `<a:srgbClr val="` + i.hex() + `"/>` }

func (s *scheme) slot(name string) Ink {
	for _, x := range s.slots {
		if x.name == name {
			return x.ink
		}
	}
	return Ink{}
}

func (s *scheme) tone(i Ink, by use) string {
	a := i.A
	i.A = 1
	m, ok := s.known[tint{i, by}]
	if !ok {
		m = s.find(i, by)
		s.known[tint{i, by}] = m
	}
	o := m.xml
	if a *= m.a; a >= 0.999 {
		return o
	}
	alpha := fmt.Sprintf(`<a:alpha val="%d"/>`, int(math.Round(a*100000)))
	if head, open := strings.CutSuffix(o, "/>"); open && strings.Count(o, "<") == 1 {
		tag, _, _ := strings.Cut(o[1:], " ")
		return head + ">" + alpha + "</" + tag + ">"
	}
	return o[:strings.LastIndex(o, "</")] + alpha + o[strings.LastIndex(o, "</"):]
}

func (s *scheme) find(i Ink, by use) mark {
	bare := func(n string) mark { return mark{`<a:schemeClr val="` + n + `"/>`, 1} }
	// What is white on a strong colour or on a photo stays light whatever the ground is.
	bg, tx := s.slot("bg1"), s.slot("tx1")
	const light, dark = "lt1", "dk1"
	lit := bg
	if l, _, _ := bg.lch(); l < 0.5 {
		lit = tx
	}
	if i == white && near(lit, white, 12) {
		return bare(light)
	}
	for _, x := range s.slots {
		if x.ink == i {
			return bare(x.name)
		}
	}
	// A tint is one of them over the ground, so that it suits whatever ground there will be.
	l, c, h := i.lch()
	best, off, most := mark{}, 3.0, 0.35
	if by == thinLine {
		off, most = 9, 0.75
	}
	for _, x := range s.slots {
		if by == opaque || strings.HasPrefix(x.name, "bg") || by == thinLine && (c > 0.028 || x.name != "tx1") {
			continue
		}
		if a, d := veil(bg, x.ink, i); a > 0.02 && a < most && d < off {
			best, off = bare(x.name), d
			best.a = a
		}
	}
	if best.xml != "" {
		return best
	}
	// Otherwise it is a lighter, darker or weaker cut of one of them.
	var from, last []slot
	if c > 0.012 {
		best, off := slot{}, math.Inf(1)
		for _, x := range s.slots {
			if _, xc, xh := x.ink.lch(); xc > 0.05 {
				if d := math.Abs(math.Remainder(h-xh, 2*math.Pi)); d < off-0.01 {
					best, off = x, d
				}
			}
		}
		switch {
		case best.name == "":
		case c > 0.028:
			from = append(from, best)
		default:
			last = append(last, best)
		}
	}
	bl, _, _ := bg.lch()
	tl, _, _ := tx.lch()
	ends := []slot{{"bg1", bg}, {"tx1", tx}}
	if math.Abs(l-tl) < math.Abs(l-bl) {
		ends[0], ends[1] = ends[1], ends[0]
	}
	if i == readable(white) { // on a light accent
		if bl > 0.5 {
			ends[0] = slot{dark, tx}
		} else {
			ends[0] = slot{dark, bg}
		}
	}
	if c <= 0.06 || len(from) == 0 { // a strong colour cannot come from a pale one
		from = append(from, ends...)
	}
	for _, x := range append(from, last...) {
		if o, ok := cut(x, i); ok {
			return mark{o, 1}
		}
	}
	return mark{srgb(i), 1}
}

// veil says how much of a colour over the ground comes to another, and how far it is off.
func veil(ground, over, i Ink) (a, off float64) {
	g := [3]float64{float64(ground.R), float64(ground.G), float64(ground.B)}
	o := [3]float64{float64(over.R), float64(over.G), float64(over.B)}
	w := [3]float64{float64(i.R), float64(i.G), float64(i.B)}
	up, down := 0.0, 0.0
	for n := range g {
		up += (w[n] - g[n]) * (o[n] - g[n])
		down += (o[n] - g[n]) * (o[n] - g[n])
	}
	if down == 0 {
		return 0, 0
	}
	a = math.Round(up/down*1000) / 1000
	for n := range g {
		off = max(off, math.Abs(g[n]+(o[n]-g[n])*a-w[n]))
	}
	return a, off
}

// cut says how a colour comes from another in the terms that Office has for it.
func cut(x slot, i Ink) (string, bool) {
	h, s, l := i.hsl()
	xh, xs, xl := x.ink.hsl()
	o := ""
	turn := math.Abs(math.Remainder(h-xh, 360))
	switch { // not all programs can turn a hue past its end, so it goes the way that stays within
	case xs < 0.01 || s < 0.01 || turn < 1:
	case strings.HasPrefix(x.name, "accent"):
		d := h - xh
		o += fmt.Sprintf(`<a:hueOff val="%d"/>`, int(d*60000))
		xh += d
	}
	switch {
	case xs < 0.01 && s >= 0.06 || xs >= 0.01 && s/xs > 4:
		return "", false
	case xs >= 0.01:
		m := math.Round(s/xs*1000) / 1000
		if math.Abs(m-1) > 0.02 {
			o += fmt.Sprintf(`<a:satMod val="%d"/>`, int(math.Round(m*100000)))
			xs *= m
		}
	}
	if l <= xl {
		m := math.Round(l/max(xl, 1e-9)*1000) / 1000
		o += fmt.Sprintf(`<a:lumMod val="%d"/>`, int(math.Round(m*100000)))
		xl *= m
	} else {
		m := math.Round((1-l)/(1-xl)*1000) / 1000
		o += fmt.Sprintf(`<a:lumMod val="%d"/><a:lumOff val="%d"/>`, int(math.Round(m*100000)), 100000-int(math.Round(m*100000)))
		xl = xl*m + 1 - m
	}
	if !near(fromHSL(xh, min(xs, 1), xl), i, 5) {
		return "", false
	}
	return `<a:schemeClr val="` + x.name + `">` + o + `</a:schemeClr>`, true
}

// hsl is how Office thinks of a colour: degrees, and two parts of one.
func (i Ink) hsl() (h, s, l float64) {
	r, g, b := float64(i.R)/255, float64(i.G)/255, float64(i.B)/255
	hi, lo := max(r, g, b), min(r, g, b)
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d+6, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60, s, l
}

func fromHSL(h, s, l float64) Ink {
	c := (1 - math.Abs(2*l-1)) * s
	h = math.Mod(math.Mod(h, 360)+360, 360) / 60
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	v := [6][3]float64{{c, x, 0}, {x, c, 0}, {0, c, x}, {0, x, c}, {x, 0, c}, {c, 0, x}}[int(h)%6]
	f := func(a float64) uint8 { return uint8(math.Round(min(max(a+l-c/2, 0), 1) * 255)) }
	return Ink{f(v[0]), f(v[1]), f(v[2]), 1}
}
