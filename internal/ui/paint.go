package ui

import (
	"bufio"
	"image"
	"image/color"
	xdraw "image/draw"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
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
	pointer            []*image.RGBA // at rest, then the frames of a click
}

func newPainter() *painter {
	p := &painter{small: basicfont.Face7x13, body: basicfont.Face7x13, title: basicfont.Face7x13,
		back: rgb("#1c1d2e"), text: rgb("#eeedf3"), dim: rgb("#9a9cb5"), accent: rgb("#e0ab94"), good: rgb("#9db59a"), bad: rgb("#cc7f88")}
	p.theme()
	for _, f := range []struct {
		pattern string
		size    float64
		to      *font.Face
	}{{"sans", 13.5, &p.small}, {"sans", 17, &p.body}, {"sans:bold", 16, &p.title}} {
		out, err := exec.Command("fc-match", "-f", "%{file}", f.pattern).Output()
		if err != nil {
			continue
		}
		b, _ := os.ReadFile(string(out))
		if parsed, err := opentype.Parse(b); err == nil {
			if x, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: f.size, DPI: 72, Hinting: font.HintingFull}); err == nil {
				*f.to = x
			}
		}
	}
	p.vivid = vivid(p.accent)
	p.pointer = p.pointers()
	return p
}

// theme takes the desktop's colours where it has them (Omarchy).
func (p *painter) theme() {
	name, err := exec.Command("omarchy", "theme", "current").Output()
	if err != nil {
		return
	}
	dir, err := exec.Command("omarchy", "theme", "dir", strings.TrimSpace(string(name))).Output()
	if err != nil {
		return
	}
	f, err := os.Open(filepath.Join(strings.TrimSpace(string(dir)), "colors.toml"))
	if err != nil {
		return
	}
	defer f.Close()
	slots := map[string]*color.RGBA{"background": &p.back, "foreground": &p.text, "dark_foreground": &p.dim, "accent": &p.accent, "green": &p.good, "red": &p.bad}
	for s := bufio.NewScanner(f); s.Scan(); {
		k, v, _ := strings.Cut(s.Text(), "=")
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if c := slots[strings.TrimSpace(k)]; c != nil && len(v) == 7 {
			*c = rgb(v)
		}
	}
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

func (p *painter) panel(s state) *image.RGBA {
	label, tone, hint := "Listening", p.good, ""
	switch {
	case s.mode == Working:
		label, tone, hint = "Working", p.accent, "Say \u201cstop\u201d or move the mouse to take over"
	case s.muted:
		label, tone = "Muted", p.dim
	case s.mode == Hearing:
		label, tone = "Hearing you", p.accent
	case s.reply != "" && s.failed:
		tone = p.bad
	}
	var ls []line
	add := func(text string, face font.Face, col color.RGBA, limit, gap int) {
		for i, l := range wrap(face, text, panelWidth-2*pad, limit) {
			if i > 0 {
				gap = 0
			}
			ls = append(ls, line{l, face, col, gap})
		}
	}
	if s.heard != "" {
		limit := 4
		if s.mode == Working {
			limit = 2 // out of the way while there is something to see underneath
		}
		if s.reply != "" {
			add(s.heard, p.small, p.dim, 2, 10)
		} else {
			add(s.heard, p.body, p.text, limit, 10)
		}
	}
	if s.doing != "" && s.mode == Working {
		add(s.doing, p.small, p.accent, 1, 6)
	}
	if s.reply != "" {
		add(s.reply, p.body, map[bool]color.RGBA{true: p.bad, false: p.text}[s.failed], 10, 8)
	}
	if hint != "" {
		add(hint, p.small, p.dim, 1, 8)
	}
	const orb = 13 // radius
	head := 2 * orb
	w, h := panelWidth, 2*pad+head-6
	if len(ls) == 0 {
		w = pad + 2*orb + 12 + font.MeasureString(p.title, label).Ceil() + pad + 4
		if s.mic {
			w += 2*orb + 8
		}
	}
	for _, l := range ls {
		h += l.gap + lineHeight(l.face)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := float32(min(radius, h/2))
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, float32(w), float32(h), r) }, fade(mix(p.back, tone, 0.75), 1))
	draw(img, func(z *vector.Rasterizer) { rounded(z, 1.5, 1.5, float32(w)-1.5, float32(h)-1.5, r-1.5) }, p.back, xdraw.Over)
	y := pad - 3
	p.orb(img, float32(pad+orb-2), float32(y+orb), orb, tone, s)
	write(img, p.title, label, pad+2*orb+8, y+orb+p.title.Metrics().Ascent.Ceil()/2-2, p.text)
	y += head
	for _, l := range ls {
		y += l.gap + lineHeight(l.face)
		write(img, l.face, l.text, pad, y-descent(l.face), l.col)
	}
	return img
}

const (
	micSize  = 36 // a little more than is drawn, to be easy to hit
	micInset = 9
)

// mic is the button that mutes: a microphone, struck through and red while it is off.
func (p *painter) mic(off bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, micSize, micSize))
	const x, y, r = float32(micSize / 2), float32(micSize / 2), float32(14)
	ground, ink := mix(p.back, p.text, 0.14), p.text
	if off {
		ground, ink = p.bad, p.back
	}
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, micSize, micSize, micSize/2) }, p.back)
	bar := func(x0, y0, x1, y1, r float32, c color.RGBA) {
		fill(img, func(z *vector.Rasterizer) { rounded(z, x+x0, y+y0, x+x1, y+y1, r) }, c)
	}
	fill(img, circle(x, y, r), ground)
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

// tip is where the pointer points, within its image.
const (
	tip     = 26
	canvas  = 64
	ripples = 5
)

// pointers draws the pointer at rest, then with the ring of a click spreading from it.
func (p *painter) pointers() []*image.RGBA {
	shape := func(z *vector.Rasterizer) {
		blunt(z, 2.6, [][2]float32{{tip - 1, tip - 1}, {tip + 27, tip + 9.5}, {tip + 13.5, tip + 13.5}, {tip + 9.5, tip + 27}})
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
					d := math.Hypot(float64(x)+0.5-tip, float64(y)+0.5-tip)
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
		put(body, func(y int) color.RGBA { return mix(light, deep, min(1, max(0, float64(y-tip)/22))) }, 1)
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
