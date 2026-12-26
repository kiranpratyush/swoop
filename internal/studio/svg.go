package studio

import (
	"encoding/base64"
	"fmt"
	"image"
	"maps"
	"slices"
	"strings"

	xdraw "golang.org/x/image/draw"
)

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func drawOver(dst *image.RGBA, src image.Image, part image.Rectangle) {
	xdraw.Draw(dst, dst.Bounds(), src, part.Min, xdraw.Over)
}

func tracePath(s []seg) string {
	var b strings.Builder
	for _, g := range s {
		b.WriteByte(g.op)
		for _, p := range g.p[:map[byte]int{'M': 1, 'L': 1, 'C': 3}[g.op]] {
			fmt.Fprintf(&b, "%.1f %.1f ", p.X, p.Y)
		}
	}
	return strings.TrimSpace(b.String())
}

// svg writes a page as a drawing with real text.
func svg(k *look, p *page, w, h int) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %.0f %.0f" font-family="%s, sans-serif">`+"\n", w, h, p.w, p.h, esc(k.fonts.Body))
	fmt.Fprintf(&b, `<title>%s</title><rect width="100%%" height="100%%" fill="#%s"/>`+"\n", esc(p.title), p.ground.hex())
	ink := func(what string, i Ink) string {
		if i.none() {
			return what + `="none"`
		}
		s := what + `="#` + i.hex() + `"`
		if i.A < 0.999 {
			s += fmt.Sprintf(` %s-opacity="%.2f"`, what, i.A)
		}
		return s
	}
	stop := func(i Ink) string { return fmt.Sprintf(`stop-color="#%s" stop-opacity="%.2f"`, i.hex(), i.A) }
	for n := range p.shapes {
		s := &p.shapes[n]
		if s.kind == photo {
			d, src := s.place()
			part := image.NewRGBA(image.Rect(0, 0, src.Dx(), src.Dy()))
			drawOver(part, s.pic.img, src)
			fmt.Fprintf(&b, `<clipPath id="c%d"><path d="%s"/></clipPath><image x="%.1f" y="%.1f" width="%.1f" height="%.1f" clip-path="url(#c%d)" href="data:image/jpeg;base64,%s"><title>%s</title></image>`+"\n",
				n, tracePath(outline(d, s.round)), d.X, d.Y, d.W, d.H, n, base64.StdEncoding.EncodeToString(jpg(part, 86)), esc(s.pic.Title+" ("+s.pic.By+")"))
			continue
		}
		o := s.outline()
		fill := ink("fill", s.fill)
		if s.to != nil {
			x, y := 1, 0
			if s.down {
				x, y = 0, 1
			}
			if s.radial {
				fmt.Fprintf(&b, `<radialGradient id="g%d"><stop %s/><stop offset="1" %s/></radialGradient>`, n, stop(s.fill), stop(*s.to))
			} else {
				fmt.Fprintf(&b, `<linearGradient id="g%d" x2="%d" y2="%d"><stop %s/><stop offset="1" %s/></linearGradient>`, n, x, y, stop(s.fill), stop(*s.to))
			}
			fill = fmt.Sprintf(`fill="url(#g%d)"`, n)
		}
		if s.kind != words && (!s.fill.none() || !s.line.none()) {
			extra := ""
			if s.dash {
				extra = fmt.Sprintf(` stroke-dasharray="%.1f %.1f"`, s.width*4, s.width*3)
			}
			if s.blunt {
				extra += ` stroke-linecap="round"`
			}
			var heads []seg
			if s.from || s.at {
				a, an, bb, z := ends(o)
				if s.at {
					heads = append(heads, tip(z, bb, s.width)...)
				}
				if s.from {
					heads = append(heads, tip(a, an, s.width)...)
				}
			}
			fmt.Fprintf(&b, `<path d="%s" %s %s stroke-width="%.1f" stroke-linejoin="round"%s/>`+"\n", tracePath(o), fill, ink("stroke", s.line), s.width, extra)
			if heads != nil {
				fmt.Fprintf(&b, `<path d="%s" %s/>`+"\n", tracePath(heads), ink("fill", s.line))
			}
		}
		if len(s.text) == 0 {
			continue
		}
		rows, h := k.fonts.lay(s.text, s.W)
		y := s.Y
		if s.middle {
			y += (s.H - h) / 2
		} else if s.bottom {
			y += s.H - h
		}
		for i := range rows {
			r := &rows[i]
			x, anchor := s.X, "start"
			switch r.para.align {
			case center:
				x, anchor = s.X+s.W/2, "middle"
			case right:
				x, anchor = s.right(), "end"
			}
			x += r.para.deep
			if r.para.bullet {
				if r.first {
					fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="%.1f" %s/>`, x+r.size*0.27, y+r.base-r.size*0.36, r.size*0.15, ink("fill", r.para.mark))
				}
				x += hang * r.size
			}
			face := ""
			if r.para.head {
				face = ` font-family="` + esc(k.fonts.Head) + `"`
			}
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" font-size="%.1f" text-anchor="%s" xml:space="preserve"%s %s>`, x, y+r.base, r.size, anchor, face, ink("fill", r.para.ink))
			for _, p := range r.pieces {
				a := ""
				if k.fonts.bold(r.para, p.run) {
					a += ` font-weight="700"`
				}
				if p.run.italic {
					a += ` font-style="italic"`
				}
				if p.run.code {
					a += ` font-family="` + esc(k.fonts.Mono) + `, monospace"`
				}
				if !p.run.ink.none() {
					a += " " + ink("fill", p.run.ink)
				}
				fmt.Fprintf(&b, `<tspan%s>%s</tspan>`, a, esc(p.text))
			}
			b.WriteString("</text>\n")
		}
	}
	b.WriteString("</svg>\n")
	return []byte(b.String())
}
