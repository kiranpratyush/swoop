package ui

import (
	"bufio"
	"image"
	"image/color"
	xdraw "image/draw"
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
	panelWidth = 330
	pad        = 14
	radius     = 12
)

type painter struct {
	small, body            font.Face
	back, text, dim        color.RGBA
	accent, good, bad      color.RGBA
	pointerUp, pointerDown *image.RGBA
}

func newPainter() *painter {
	p := &painter{small: basicfont.Face7x13, body: basicfont.Face7x13,
		back: rgb("#1c1d2e"), text: rgb("#eeedf3"), dim: rgb("#9a9cb5"), accent: rgb("#e0ab94"), good: rgb("#9db59a"), bad: rgb("#cc7f88")}
	p.theme()
	if out, err := exec.Command("fc-match", "-f", "%{file}", "sans").Output(); err == nil {
		if b, err := os.ReadFile(string(out)); err == nil {
			if f, err := opentype.Parse(b); err == nil {
				face := func(size float64) font.Face {
					x, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
					if err != nil {
						return basicfont.Face7x13
					}
					return x
				}
				p.small, p.body = face(12), face(14.5)
			}
		}
	}
	p.pointerUp, p.pointerDown = p.arrow(false), p.arrow(true)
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
	label, dot := "Listening", p.good
	switch {
	case s.mode == Working:
		label, dot = "Working", p.accent
	case s.muted:
		label, dot = "Muted", p.dim
	case s.mode == Hearing:
		label, dot = "Hearing you", p.accent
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
		limit := 3
		if s.mode == Working {
			limit = 1 // out of the way while there is something to see underneath
		}
		add(s.heard, p.body, map[bool]color.RGBA{true: p.dim, false: p.text}[s.reply != ""], limit, 6)
	}
	if s.doing != "" && s.mode == Working {
		add(s.doing, p.small, p.dim, 1, 4)
	}
	if s.reply != "" {
		add(s.reply, p.body, map[bool]color.RGBA{true: p.bad, false: p.text}[s.failed], 9, 8)
	}
	w, h := panelWidth, 2*9+lineHeight(p.small)
	if len(ls) == 0 {
		w = 2*pad + 16 + font.MeasureString(p.small, label).Ceil()
	}
	for _, l := range ls {
		h += l.gap + lineHeight(l.face)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	back := p.back
	fill(img, func(z *vector.Rasterizer) { rounded(z, 0, 0, float32(w), float32(h), radius) }, fade(p.accent, 0.8))
	inner := func(z *vector.Rasterizer) { rounded(z, 1, 1, float32(w)-1, float32(h)-1, radius-1) }
	draw(img, inner, fade(back, 0.96), xdraw.Src)
	y := 9
	mid := float32(y) + float32(lineHeight(p.small))/2
	fill(img, circle(pad+4, mid, 4), dot)
	y += lineHeight(p.small)
	write(img, p.small, label, pad+16, y-descent(p.small), p.dim)
	for _, l := range ls {
		y += l.gap + lineHeight(l.face)
		write(img, l.face, l.text, pad, y-descent(l.face), l.col)
	}
	return img
}

func (p *painter) pointer(down bool) *image.RGBA {
	if down {
		return p.pointerDown
	}
	return p.pointerUp
}

// tip is where the arrow points, within its image.
const tip = 14

func (p *painter) arrow(down bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 44, 48))
	if down {
		fill(img, circle(tip, tip, 13), fade(p.accent, 0.35))
	}
	shape := func(grow float32) func(*vector.Rasterizer) {
		return func(r *vector.Rasterizer) {
			r.MoveTo(tip-grow, tip-grow*2)
			r.LineTo(tip+19+grow*2, tip+13+grow*0.6)
			r.LineTo(tip+9.5+grow, tip+15.5+grow)
			r.LineTo(tip+5+grow*0.6, tip+24+grow*2)
			r.ClosePath()
		}
	}
	fill(img, shape(1.6), color.RGBA{255, 255, 255, 255})
	fill(img, shape(0), p.accent)
	return img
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
