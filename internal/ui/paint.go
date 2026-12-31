package ui

import (
	"image"
	"image/color"
	xdraw "image/draw"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	panelWidth = 420
	pad        = 18
	radius     = 20
)

type painter struct {
	vivid              color.RGBA // the accent, strong enough to be seen on anything
	small, body, title font.Face
	back, text, dim    color.RGBA
	accent, good, bad  color.RGBA
	pointer            []*image.RGBA       // at rest, then the frames of a click
	font               *sfnt.Font          // what the text is written in; nil for the built-in one
	drawn              map[any]*image.RGBA // the buttons so far
}

// drawable leaves out the symbols that the font lacks: ticks and smileys say nothing as
// empty boxes. Letters stay, so that a script it lacks does not vanish without a trace.
func (p *painter) drawable(s string) string {
	var b sfnt.Buffer
	return strings.Map(func(r rune) rune {
		if r < 0x80 || !unicode.In(r, unicode.So, unicode.Sk, unicode.Variation_Selector) {
			return r
		}
		if p.font != nil {
			if i, err := p.font.GlyphIndex(&b, r); err == nil && i != 0 {
				return r
			}
		}
		return -1
	}, s)
}

// Look is how the user's desktop looks. What is empty keeps its default; colours are
// written as #rrggbb.
type Look struct {
	Font, Bold        string // files
	Back, Text, Dim   string
	Accent, Good, Bad string
}

func newPainter(k Look) *painter {
	or := func(hex, other string) color.RGBA {
		if len(hex) == 7 {
			return rgb(hex)
		}
		return rgb(other)
	}
	p := &painter{small: basicfont.Face7x13, body: basicfont.Face7x13, title: basicfont.Face7x13,
		back: or(k.Back, "#1c1d2e"), text: or(k.Text, "#eeedf3"), dim: or(k.Dim, "#9a9cb5"), accent: or(k.Accent, "#e0ab94"), good: or(k.Good, "#9db59a"), bad: or(k.Bad, "#cc7f88")}
	for _, f := range []struct {
		file string
		size float64
		to   *font.Face
	}{{k.Font, 13, &p.small}, {k.Font, 16.5, &p.body}, {k.Bold, 15.5, &p.title}} {
		b, _ := os.ReadFile(f.file)
		if parsed, err := opentype.Parse(b); err == nil {
			if x, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: f.size, DPI: 72, Hinting: font.HintingFull}); err == nil {
				*f.to = x
				if f.to == &p.body {
					p.font = parsed
				}
			}
		}
	}
	p.vivid = vivid(p.accent)
	p.pointer, p.drawn = p.pointers(), map[any]*image.RGBA{}
	return p
}

func rgb(hex string) color.RGBA {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}

type line struct {
	text string
	face font.Face
	col  color.RGBA
	gap  int // above
}

// status says in a word how things are, and in a colour whether that is well.
func (p *painter) status(s state) (label string, tone color.RGBA) {
	if s.trusted && s.ask == (Question{}) && !s.typing {
		defer func() { label += " \u00b7 trusted" }()
	}
	switch {
	case s.ask != Question{}:
		return "Allow this?", p.vivid
	case s.typing:
		return "Type a request", p.accent
	case s.mode == Working:
		return "Working", p.accent
	case s.deaf:
		return "Voice is off", p.bad
	case s.mic && s.muted:
		return "Muted", p.dim
	case s.mode == Hearing:
		return "Hearing you", p.accent
	case s.reply != "" && s.failed:
		return "Something went wrong", p.bad
	case !s.mic:
		return "Ready", p.good
	}
	return "Listening", p.good
}

// hint is the one thing worth knowing now.
func (p *painter) hint(s state) string {
	switch {
	case s.ask.note != "":
		return s.ask.note
	case s.ask != Question{}:
		return "Allows it once. Saying \u201cno\u201d refuses it."
	case s.typing:
		return "Enter sends  \u00b7  Esc closes"
	case s.mode == Working:
		if s.press.stop != "" {
			return s.press.stop + " or a move of the mouse stops it"
		}
		return "Say \u201cstop\u201d or move the mouse to take over"
	}
	return ""
}

func (p *painter) panel(s state) *image.RGBA {
	label, tone := p.status(s)
	var ls []line
	add := func(text string, face font.Face, col color.RGBA, limit, gap int) {
		for i, l := range wrap(face, p.drawable(text), panelWidth-2*pad, limit) {
			if i > 0 {
				gap = 0
			}
			ls = append(ls, line{l, face, col, gap})
		}
	}
	asks := s.ask != Question{}
	if asks {
		add(s.ask.Title, p.small, p.dim, 2, 12)
		add(s.ask.Place, p.small, p.dim, 4, 0)
		for i, l := range exact(p.body, s.ask.Text, panelWidth-2*pad) {
			ls = append(ls, line{l, p.body, p.text, 8 * max(0, 1-i)})
		}
	}
	if s.heard != "" && !asks {
		limit := 4
		if s.mode == Working {
			limit = 2 // out of the way while there is something to see underneath
		}
		if s.reply != "" {
			add(s.heard, p.small, p.dim, 2, 12)
		} else {
			add(s.heard, p.body, p.text, limit, 12)
		}
	}
	steps := -1 // the line with what it is doing
	if s.doing != "" && s.mode == Working && !asks {
		steps = len(ls)
		for i, l := range wrap(p.small, p.drawable(s.doing), panelWidth-2*pad-stepIn, 1) {
			ls = append(ls, line{l, p.small, p.accent, 8 * (1 - i)})
		}
	}
	if s.reply != "" && !asks {
		add(s.reply, p.body, p.text, 10, 6)
	}
	if s.beside != "" && !asks {
		for i, l := range strings.Split(s.beside, "\n") {
			add(l, p.small, p.accent, 4, 8*max(0, 1-i))
		}
	}
	hint := p.hint(s)
	if hint != "" {
		add(hint, p.small, p.dim, 1, 10)
	}
	buttons := 0
	for _, b := range p.buttons(s) {
		if b.img != nil {
			buttons = max(buttons, b.right+b.img.Rect.Dx()-micInset)
		}
	}
	const orb = 12 // radius
	w, h := panelWidth, headHeight
	if named := pad + 2*orb + 10 + font.MeasureString(p.title, label).Ceil() + 14 + buttons + micInset; len(ls) == 0 && !s.typing {
		w = named
	} else {
		w = max(w, named)
	}
	for _, l := range ls {
		h += l.gap + lineHeight(l.face)
	}
	if s.typing {
		h += p.fieldHeight(s.field)
	}
	body := len(ls) > 0 || s.typing
	if body {
		h += pad - 4
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	const r = radius
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, float32(w), float32(h), r) }, mix(p.back, p.text, 0.2))
	draw(img, func(z *vector.Rasterizer) { rounded(z, 1, 1, float32(w)-1, float32(h)-1, r-1) }, p.back, xdraw.Over)
	const mid = headHeight / 2
	p.orb(img, float32(pad+orb-4), mid, orb, tone, s)
	m := p.title.Metrics()
	write(img, p.title, label, pad+2*orb+6, mid+(m.Ascent-m.Descent).Ceil()/2, p.text)
	y := headHeight
	if s.typing {
		p.field(img, s.field, y)
		y += p.fieldHeight(s.field)
	} else if body { // sets apart what is said from what can be pressed
		fill(img, func(z *vector.Rasterizer) { rounded(z, pad, headHeight, float32(w-pad), headHeight+1, 0.5) }, mix(p.back, p.text, 0.1))
	}
	for i, l := range ls {
		y += l.gap + lineHeight(l.face)
		x := pad
		if i == steps {
			fill(img, circle(pad+4, float32(y-lineHeight(l.face)/2), 3), p.accent)
			x += stepIn
		}
		write(img, l.face, l.text, x, y-descent(l.face), l.col)
	}
	return img
}

const (
	headHeight = micSize + 2*micInset
	stepIn     = 16 // beside the dot of what it is doing
	micSize    = 36 // a little more than is drawn, to be easy to hit
	micInset   = 9
)

// placed is a button's picture, and how far from the panel's right edge it is.
type placed struct {
	img   *image.RGBA
	right int
}

// buttons are those of a state, from the right. A picture stays the same one for as long as
// it shows the same.
func (p *painter) buttons(s state) (out [Buttons]placed) {
	right := micInset
	put := func(b Button, what any, draw func() *image.RGBA) {
		if p.drawn[what] == nil {
			p.drawn[what] = draw()
		}
		out[b] = placed{p.drawn[what], right}
		right += p.drawn[what].Rect.Dx()
	}
	if s.ask != (Question{}) {
		// No is where the microphone or the keyboard was: a click that was on its way refuses.
		put(Deny, Deny, func() *image.RGBA { return p.chip(p.cross, "No", "", false) })
		put(Allow, Allow, func() *image.RGBA { return p.chip(p.tick, "Allow", "", true) })
		return out
	}
	type mic struct {
		off  bool
		keys string
	}
	type chip struct {
		b           Button
		label, keys string
		on          bool
	}
	unmute := ""
	if s.muted {
		unmute = s.press.mute
	}
	if s.mic {
		put(Mic, mic{s.muted, unmute}, func() *image.RGBA { return p.mic(s.muted, unmute) })
	}
	busy := s.mode == Working && s.stops && !s.typing
	if s.keys {
		c := chip{b: Keys, on: s.typing}
		if !s.typing && !busy {
			c.label = "Type"
			if !s.taught || s.deaf { // when it is needed, or not known yet
				c.keys = s.press.typing
			}
		}
		put(Keys, c, func() *image.RGBA { return p.chip(p.keyboard, c.label, c.keys, c.on) })
	}
	if busy {
		c := chip{b: Halt, label: "Stop"}
		put(Halt, c, func() *image.RGBA { return p.chip(p.square, c.label, "", false) })
	}
	return out
}

// chip is a button with a sign, and room for a word and the keys that do the same.
func (p *painter) chip(sign func(img *image.RGBA, x, y float32, ground, ink color.RGBA), label, keys string, on bool) *image.RGBA {
	const c, gap, end = float32(micSize / 2), 4, 12
	w := micSize
	if label != "" {
		w += font.MeasureString(p.small, label).Ceil() + end
	}
	if keys != "" {
		w += font.MeasureString(p.small, keys).Ceil() + 2*gap
	}
	img := image.NewRGBA(image.Rect(0, 0, w, micSize))
	ground, ink := mix(p.back, p.text, 0.12), p.text
	if on {
		ground, ink = p.accent, p.back
	}
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, float32(w), micSize, micSize/2) }, p.back)
	fill(img, func(z *vector.Rasterizer) { rounded(z, 4, 4, float32(w)-4, micSize-4, micSize/2-4) }, ground)
	sign(img, c, c, ground, ink)
	m := p.small.Metrics()
	y := micSize/2 + (m.Ascent-m.Descent).Ceil()/2
	write(img, p.small, label, micSize-1, y, ink)
	write(img, p.small, keys, micSize+font.MeasureString(p.small, label).Ceil()+2*gap-1, y, mix(ground, ink, 0.6))
	return img
}

func (p *painter) cross(img *image.RGBA, x, y float32, _, _ color.RGBA) {
	stroke(img, p.bad, x-4, y-4, x+4, y+4)
	stroke(img, p.bad, x+4, y-4, x-4, y+4)
}

func (p *painter) tick(img *image.RGBA, x, y float32, _, ink color.RGBA) {
	stroke(img, ink, x-5, y, x-1.5, y+3.8)
	stroke(img, ink, x-1.5, y+3.8, x+5, y-4)
}

func stroke(img *image.RGBA, c color.RGBA, x0, y0, x1, y1 float32) {
	n := float32(math.Hypot(float64(x1-x0), float64(y1-y0))) / 1.1 // half as wide as this
	dx, dy := (y0-y1)/n, (x1-x0)/n
	fill(img, func(z *vector.Rasterizer) {
		z.MoveTo(x0+dx, y0+dy)
		z.LineTo(x1+dx, y1+dy)
		z.LineTo(x1-dx, y1-dy)
		z.LineTo(x0-dx, y0-dy)
		z.ClosePath()
	}, c)
}

func (p *painter) square(img *image.RGBA, x, y float32, _, _ color.RGBA) {
	fill(img, func(z *vector.Rasterizer) { rounded(z, x-5, y-5, x+5, y+5, 2) }, p.bad)
}

func (p *painter) keyboard(img *image.RGBA, cx, cy float32, ground, ink color.RGBA) {
	bar := func(x0, y0, x1, y1, r float32, col color.RGBA) {
		fill(img, func(z *vector.Rasterizer) { rounded(z, cx+x0, cy+y0, cx+x1, cy+y1, r) }, col)
	}
	bar(-8.5, -5.5, 8.5, 5.5, 2, ink)
	for y := range 2 {
		for x := range 5 {
			bar(-6.9+float32(x)*3, -3.7+float32(y)*3, -5.1+float32(x)*3, -1.9+float32(y)*3, 0.4, ground)
		}
	}
	bar(-3.6, 2.2, 3.6, 3.7, 0.5, ground)
}

// mic is the button that mutes: a microphone, struck through and red while it is off, with
// the keys that switch it on again.
func (p *painter) mic(off bool, unmute string) *image.RGBA {
	w := micSize
	if unmute != "" {
		w += font.MeasureString(p.small, unmute).Ceil() + 12
	}
	img := image.NewRGBA(image.Rect(0, 0, w, micSize))
	const x, y, r = float32(micSize / 2), float32(micSize / 2), float32(14)
	ground, ink := mix(p.back, p.text, 0.12), p.text
	if off {
		ground, ink = p.bad, p.back
	}
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, float32(w), micSize, micSize/2) }, p.back)
	bar := func(x0, y0, x1, y1, r float32, c color.RGBA) {
		fill(img, func(z *vector.Rasterizer) { rounded(z, x+x0, y+y0, x+x1, y+y1, r) }, c)
	}
	fill(img, func(z *vector.Rasterizer) { rounded(z, x-r, y-r, float32(w)-x+r, y+r, r) }, ground)
	m := p.small.Metrics()
	write(img, p.small, unmute, micSize-1, micSize/2+(m.Ascent-m.Descent).Ceil()/2, ink)
	bar(-5, -5, 5, 4.6, 4.8, ink) // the bracket, hollowed out and open at the top
	bar(-3.7, -6, 3.7, 3.3, 3.6, ground)
	bar(-6, -8, 6, -1.2, 0.5, ground)
	bar(-2.5, -8, 2.5, 1.9, 2.5, ink)
	bar(-0.7, 4, 0.7, 7, 0.6, ink)
	bar(-3, 6.2, 3, 7.6, 0.7, ink)
	if off {
		slash := func(w float32, c color.RGBA) {
			fill(img, func(z *vector.Rasterizer) {
				z.MoveTo(x-7-w, y-7+w)
				z.LineTo(x-7+w, y-7-w)
				z.LineTo(x+7+w, y+7-w)
				z.LineTo(x+7-w, y+7+w)
				z.ClosePath()
			}, c)
		}
		slash(1.9, ground)
		slash(0.8, ink)
	}
	return img
}

// orb is swoop's mark: a lit disc with the bars of a voice on it.
func (p *painter) orb(img *image.RGBA, x, y, r float32, tone color.RGBA, s state) {
	fill(img, circle(x, y, r), fade(tone, 0.25))
	fill(img, circle(x, y, r-2.5), tone)
	bars := []float32{3, 6, 4}
	if s.mode == Hearing {
		bars = []float32{5, 8, 6}
	}
	if s.muted && s.mode != Working {
		bars = []float32{1.4, 1.4, 1.4}
	}
	for i, b := range bars {
		cx := x + float32(i-1)*4.6
		fill(img, func(z *vector.Rasterizer) { rounded(z, cx-1.3, y-b, cx+1.3, y+b, 1.3) }, p.back)
	}
}

// Tip is where the pointer points, within its image.
const (
	Tip     = 26
	canvas  = 64
	ripples = 5
)

// pointers draws the pointer at rest, then with the ring of a click spreading from it.
func (p *painter) pointers() []*image.RGBA {
	shape := func(z *vector.Rasterizer) {
		blunt(z, 2.6, [][2]float32{{Tip - 1, Tip - 1}, {Tip + 27, Tip + 9.5}, {Tip + 13.5, Tip + 13.5}, {Tip + 9.5, Tip + 27}})
	}
	mask := func(grow float64, blur int, dx, dy int) *image.Alpha {
		full := image.NewRGBA(image.Rect(0, 0, canvas, canvas))
		fill(full, shape, color.RGBA{255, 255, 255, 255})
		a := image.NewAlpha(full.Bounds())
		for y := range canvas {
			for x := range canvas {
				best := 0.0
				g := int(math.Ceil(grow))
				for v := -g; v <= g; v++ {
					for u := -g; u <= g; u++ {
						reach := min(1, grow+1-math.Hypot(float64(u), float64(v)))
						if reach > 0 {
							best = max(best, reach*float64(full.RGBAAt(x+u-dx, y+v-dy).A))
						}
					}
				}
				a.Pix[y*a.Stride+x] = uint8(best)
			}
		}
		for range 3 {
			a = soften(a, blur)
		}
		return a
	}
	shadow, edge, body := mask(1, 2, 1, 3), mask(1.5, 0, 0, 0), mask(0, 0, 0, 0)
	light, deep := mix(p.vivid, color.RGBA{255, 255, 255, 255}, 0.12), mix(p.vivid, color.RGBA{60, 0, 60, 255}, 0.22)
	var out []*image.RGBA
	for f := range ripples {
		img := image.NewRGBA(image.Rect(0, 0, canvas, canvas))
		if f > 0 {
			t := float64(f) / ripples
			for y := range canvas {
				for x := range canvas {
					d := math.Hypot(float64(x)+0.5-Tip, float64(y)+0.5-Tip)
					ring := max(0, 1-math.Abs(d-(6+18*t))/2.4)*0.9 + max(0, 1-d/(6+18*t))*0.35
					img.SetRGBA(x, y, fade(p.vivid, min(1, ring)*(1-t)))
				}
			}
		}
		put := func(m *image.Alpha, at func(y int) color.RGBA, k float64) {
			for y := range canvas {
				xdraw.DrawMask(img, image.Rect(0, y, canvas, y+1), image.NewUniform(fade(at(y), k)), image.Point{}, m, image.Pt(0, y), xdraw.Over)
			}
		}
		put(shadow, func(int) color.RGBA { return color.RGBA{0, 0, 0, 255} }, 0.55)
		put(edge, func(int) color.RGBA { return color.RGBA{255, 255, 255, 255} }, 1)
		put(body, func(y int) color.RGBA { return mix(light, deep, min(1, max(0, float64(y-Tip)/22))) }, 1)
		out = append(out, img)
	}
	return out
}

func soften(a *image.Alpha, r int) *image.Alpha {
	if r == 0 {
		return a
	}
	out := image.NewAlpha(a.Rect)
	for y := range a.Rect.Dy() {
		for x := range a.Rect.Dx() {
			sum := 0
			for v := -r; v <= r; v++ {
				for u := -r; u <= r; u++ {
					sum += int(a.AlphaAt(x+u, y+v).A)
				}
			}
			out.Pix[y*out.Stride+x] = uint8(sum / ((2*r + 1) * (2*r + 1)))
		}
	}
	return out
}

// blunt traces a polygon with its corners rounded.
func blunt(z *vector.Rasterizer, r float32, pts [][2]float32) {
	toward := func(a, b [2]float32) (float32, float32) {
		dx, dy := b[0]-a[0], b[1]-a[1]
		k := r / float32(math.Hypot(float64(dx), float64(dy)))
		return a[0] + dx*k, a[1] + dy*k
	}
	n := len(pts)
	for i, p := range pts {
		x0, y0 := toward(p, pts[(i+n-1)%n])
		x1, y1 := toward(p, pts[(i+1)%n])
		if i == 0 {
			z.MoveTo(x0, y0)
		} else {
			z.LineTo(x0, y0)
		}
		z.QuadTo(p[0], p[1], x1, y1)
	}
	z.ClosePath()
}

// GlowWidth is how far the light around the monitor reaches in. swoop's own screenshots
// contain it, so it is thin, and still while work is going on.
const GlowWidth = 18

// glow draws the light along one side of a w by h monitor.
func (p *painter) glow(side Side, w, h int, strength float64) *image.RGBA {
	r := image.Rect(0, 0, w, GlowWidth)
	ox, oy := 0, 0
	switch side {
	case Bottom:
		oy = h - GlowWidth
	case Left, Right:
		r = image.Rect(0, 0, GlowWidth, h-2*GlowWidth)
		if oy = GlowWidth; side == Right {
			ox = w - GlowWidth
		}
	}
	img := image.NewRGBA(r)
	other := mix(p.vivid, p.accent, 0.8)
	for y := range r.Dy() {
		for x := range r.Dx() {
			gx, gy := float64(x+ox)+0.5, float64(y+oy)+0.5
			d := min(gx, gy, float64(w)-gx, float64(h)-gy)
			// Near a corner the distance to both sides counts, which rounds it.
			ex, ey := max(0, GlowWidth-min(gx, float64(w)-gx)), max(0, GlowWidth-min(gy, float64(h)-gy))
			if e := math.Hypot(ex, ey); ex > 0 && ey > 0 {
				d = GlowWidth - e
			}
			t := min(1, max(0, 1-d/GlowWidth))
			a := 0.6 * t * t * t
			if d < 2.5 {
				a = 0.95
			}
			if a = a * strength; a > 0.004 {
				wave := 0.5 + 0.5*math.Sin((gx/float64(w)+gy/float64(h))*math.Pi*2)
				img.SetRGBA(x, y, fade(mix(p.vivid, other, wave), a))
			}
		}
	}
	return img
}

// vivid keeps the hue of a colour and makes it saturated and of middling brightness.
func vivid(c color.RGBA) color.RGBA {
	r, g, b := float64(c.R), float64(c.G), float64(c.B)
	hi, lo := max(r, g, b), min(r, g, b)
	if hi-lo < 12 { // a grey theme
		return color.RGBA{217, 104, 71, 255}
	}
	f := func(v float64) uint8 { return uint8(70 + 170*(v-lo)/(hi-lo)) }
	return color.RGBA{f(r), f(g), f(b), 255}
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	c := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{c(a.R, b.R), c(a.G, b.G), c(a.B, b.B), 255}
}

func fade(c color.RGBA, a float64) color.RGBA {
	return color.RGBA{uint8(float64(c.R) * a), uint8(float64(c.G) * a), uint8(float64(c.B) * a), uint8(255 * a)}
}

func fill(img *image.RGBA, shape func(*vector.Rasterizer), c color.RGBA) {
	draw(img, shape, c, xdraw.Over)
}

func draw(img *image.RGBA, shape func(*vector.Rasterizer), c color.RGBA, op xdraw.Op) {
	b := img.Bounds()
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	r.DrawOp = op
	shape(r)
	r.Draw(img, b, image.NewUniform(c), image.Point{})
}

func circle(x, y, r float32) func(*vector.Rasterizer) {
	return func(z *vector.Rasterizer) { rounded(z, x-r, y-r, x+r, y+r, r) }
}

func rounded(z *vector.Rasterizer, x0, y0, x1, y1, r float32) {
	const k = 0.4477 // 1 minus the usual circle constant
	z.MoveTo(x0+r, y0)
	z.LineTo(x1-r, y0)
	z.CubeTo(x1-r*k, y0, x1, y0+r*k, x1, y0+r)
	z.LineTo(x1, y1-r)
	z.CubeTo(x1, y1-r*k, x1-r*k, y1, x1-r, y1)
	z.LineTo(x0+r, y1)
	z.CubeTo(x0+r*k, y1, x0, y1-r*k, x0, y1-r)
	z.LineTo(x0, y0+r)
	z.CubeTo(x0, y0+r*k, x0+r*k, y0, x0+r, y0)
	z.ClosePath()
}

func lineHeight(f font.Face) int {
	m := f.Metrics()
	return (m.Ascent + m.Descent).Ceil() + 3
}
func descent(f font.Face) int { return f.Metrics().Descent.Ceil() + 1 }

func write(img *image.RGBA, f font.Face, s string, x, y int, c color.RGBA) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

// exact breaks text into lines without leaving out or joining anything, spaces included.
func exact(f font.Face, text string, width int) (out []string) {
	for l := range strings.SplitSeq(strings.ReplaceAll(text, "\t", "    "), "\n") {
		r := []rune(l)
		for {
			n := len(r)
			for n > 1 && font.MeasureString(f, string(r[:n])).Ceil() > width {
				n--
			}
			out = append(out, string(r[:n]))
			if r = r[n:]; len(r) == 0 {
				break
			}
		}
	}
	return out
}

// wrap breaks text into at most limit lines. What does not fit is cut from the front
// for a single line of speech in progress, from the end otherwise.
func wrap(f font.Face, text string, width, limit int) []string {
	fits := func(s string) bool { return font.MeasureString(f, s).Ceil() <= width }
	var out []string
	cur := ""
	for _, w := range strings.Fields(text) {
		for !fits(w) && len([]rune(w)) > 1 { // a long path or address
			r := []rune(w)
			n := len(r)
			for n > 1 && !fits(string(r[:n])) {
				n--
			}
			if cur != "" {
				out, cur = append(out, cur), ""
			}
			out, w = append(out, string(r[:n])), string(r[n:])
		}
		switch {
		case cur == "":
			cur = w
		case fits(cur + " " + w):
			cur += " " + w
		default:
			out, cur = append(out, cur), w
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	if len(out) > limit {
		out = out[:limit]
		last := []rune(out[limit-1])
		for len(last) > 0 && !fits(string(last)+"…") {
			last = last[:len(last)-1]
		}
		out[limit-1] = string(last) + "…"
	}
	return out
}
