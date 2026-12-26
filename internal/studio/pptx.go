package studio

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
)

// The file is written so that everything in it can be edited afterwards: text is text,
// boxes and arrows are shapes, colours are those of the theme.

const (
	spaces = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	rels   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	types  = "application/vnd.openxmlformats-officedocument."
	header = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	group0 = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>`
)

// emu are the units of the file for one of ours: there is no other size of slide than the
// template's, whatever we reckon with.
func (d *deckWriter) emu(v float64) int { return int(math.Round(v * d.unit)) }

// points is the size of letters, in hundredths.
func (d *deckWriter) points(v float64) int { return int(math.Round(v * 75 * d.unit / 9525)) }

func esc(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return strings.NewReplacer("&#xA;", " ", "&#x9;", " ", "\uFFFD", "").Replace(b.String())
}

type rel struct{ id, kind, target string }

func relations(rs []rel) string {
	s := header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	for _, r := range rs {
		k, mode := r.kind, ""
		if !strings.HasPrefix(k, "http") {
			k = rels + k
		}
		if r.kind == "hyperlink" {
			mode = ` TargetMode="External"`
		}
		s += fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s"%s/>`, r.id, k, esc(r.target), mode)
	}
	return s + `</Relationships>`
}

type deckWriter struct {
	k     *look
	unit  float64
	tones *scheme
	own   []*ownLayout      // made as the slides need them
	on    *template         // or those of a template
	media map[string]string // by picture and what it is cut to
	files map[string][]byte
}

// ownLayout is what slides have in common. It holds the ground, the decoration and how the
// title and the text are set, and the slides hold only what they say: a slide's own
// background and colours would stay when another template is chosen.
type ownLayout struct {
	key, kind          string
	ground             Ink
	deco               string
	title, under, main *shape
	foot               *shape
}

// slideWriter writes one page. Its shapes get ids as they come.
type slideWriter struct {
	d    *deckWriter
	b    strings.Builder
	id   int
	rels []rel
	lay  *ownLayout
}

func (d *deckWriter) paint(i Ink, by use) string {
	if i.none() {
		return `<a:noFill/>`
	}
	return `<a:solidFill>` + d.tones.tone(i, by) + `</a:solidFill>`
}

func (d *deckWriter) look(s *shape) string {
	tone, emu := func(i Ink) string { return d.tones.tone(i, opaque) }, d.emu
	o := ""
	switch {
	case s.to != nil && s.radial: // it ends in the corners of the box, so the edge of an oval is at 1/√2
		o = fmt.Sprintf(`<a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0">%s</a:gs><a:gs pos="70700">%[2]s</a:gs><a:gs pos="100000">%[2]s</a:gs></a:gsLst><a:path path="circle"><a:fillToRect l="50000" t="50000" r="50000" b="50000"/></a:path></a:gradFill>`, tone(s.fill), tone(*s.to))
	case s.to != nil:
		a := 0
		if s.down {
			a = 5400000
		}
		o = fmt.Sprintf(`<a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0">%s</a:gs><a:gs pos="100000">%s</a:gs></a:gsLst><a:lin ang="%d" scaled="0"/></a:gradFill>`, tone(s.fill), tone(*s.to), a)
	default:
		o = d.paint(s.fill, area)
	}
	if s.line.none() || s.width == 0 {
		return o + `<a:ln><a:noFill/></a:ln>`
	}
	o += fmt.Sprintf(`<a:ln w="%d" cap="%s">%s`, emu(s.width), map[bool]string{true: "rnd", false: "flat"}[s.blunt], d.paint(s.line, thinLine))
	if s.dash {
		o += `<a:prstDash val="dash"/>`
	}
	o += `<a:round/>`
	if s.from {
		o += `<a:headEnd type="triangle" w="med" len="med"/>`
	}
	if s.at {
		o += `<a:tailEnd type="triangle" w="med" len="med"/>`
	}
	return o + `</a:ln>`
}

func (d *deckWriter) xfrm(b Box) string {
	emu := d.emu
	return fmt.Sprintf(`<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, emu(b.X), emu(b.Y), max(0, emu(b.W)), max(0, emu(b.H)))
}

// frame is how a text sits in its box.
func (s *shape) frame() string {
	anchor := "t"
	if s.middle {
		anchor = "ctr"
	} else if s.bottom {
		anchor = "b"
	}
	return `<a:bodyPr wrap="square" lIns="0" tIns="0" rIns="0" bIns="0" anchor="` + anchor + `" rtlCol="0"><a:noAutofit/></a:bodyPr>`
}

// set writes how a paragraph is set, as attributes and as what is in it.
func (d *deckWriter) set(p *para, first bool) (attr, in string) {
	attr = ` algn="` + [...]string{"l", "ctr", "r"}[p.align] + `"`
	deep, hung := d.emu(p.deep), 0
	if p.bullet {
		hung = d.emu(p.size * hang)
	}
	attr += fmt.Sprintf(` marL="%d" indent="%d"`, deep+hung, -hung)
	gap := 0
	if !first {
		gap = d.points(p.gap)
	}
	in = fmt.Sprintf(`<a:lnSpc><a:spcPts val="%d"/></a:lnSpc><a:spcBef><a:spcPts val="%d"/></a:spcBef><a:spcAft><a:spcPts val="0"/></a:spcAft>`, d.points(p.size*p.leading()), gap)
	if p.bullet {
		return attr, in + `<a:buClr>` + d.tones.tone(p.mark, opaque) + `</a:buClr><a:buFont typeface="Arial"/><a:buChar char="•"/>`
	}
	return attr, in + `<a:buNone/>`
}

// letters writes how a run looks. Of what its layout says already, nothing is repeated.
func (d *deckWriter) letters(p *para, r *run, base *para) (attr, in string) {
	size := max(100, d.points(p.size))
	if base == nil || size != max(100, d.points(base.size)) {
		attr = fmt.Sprintf(` sz="%d"`, size)
	}
	f := d.k.fonts
	bold := f.bold(p, r)
	if base == nil || bold != f.bold(base, &run{bold: base.head}) {
		attr += map[bool]string{true: ` b="1"`, false: ` b="0"`}[bold]
	}
	if r.italic {
		attr += ` i="1"`
	}
	ink := r.ink
	if ink.none() {
		ink = p.ink
	}
	if base == nil || ink != base.ink {
		in = d.paint(ink, opaque)
	}
	switch {
	case r.code:
		in += `<a:latin typeface="` + esc(f.Mono) + `"/>`
	case base != nil && base.head == p.head:
	case p.head:
		in += `<a:latin typeface="+mj-lt"/>`
	default:
		in += `<a:latin typeface="+mn-lt"/>`
	}
	return attr, in
}

// body writes a text. like is the same text in the layout, if it takes a place there.
func (w *slideWriter) body(s, like *shape) string {
	d := w.d
	o := `<p:txBody>` + s.frame() + `<a:lstStyle/>`
	if like != nil && s.middle == like.middle && s.bottom == like.bottom {
		o = `<p:txBody><a:bodyPr/><a:lstStyle/>`
	}
	if len(s.text) == 0 {
		return o + `<a:p><a:endParaRPr lang="en-US"/></a:p></p:txBody>`
	}
	for i := range s.text {
		p := &s.text[i]
		var base *para
		if like != nil && (i == 0 || !s.title) {
			base = like.level(p.level)
		}
		attr, in := d.set(p, i == 0 && base == nil)
		if base != nil {
			if a, b := d.set(base, false); a == attr && b == in {
				attr, in = "", ""
			}
		}
		if p.level > 0 {
			attr = fmt.Sprintf(` lvl="%d"`, p.level) + attr
		}
		// The attributes have an order only for the eye; what is inside has one for the format.
		o += `<a:p><a:pPr` + attr + `>` + in + `</a:pPr>`
		for j := range p.runs {
			r := &p.runs[j]
			attr, in := d.letters(p, r, base)
			o += w.said(r, attr, in)
		}
		o += `</a:p>`
	}
	return o + `</p:txBody>`
}

// level is the first paragraph that is so far below the others.
func (s *shape) level(n int) *para {
	for i := range s.text {
		if s.text[i].level == n {
			return &s.text[i]
		}
	}
	return nil
}

// said writes the words of a run.
func (w *slideWriter) said(r *run, attr, in string) (o string) {
	attr = ` lang="en-US"` + attr
	if r.link != "" {
		in += `<a:hlinkClick r:id="` + w.rel("hyperlink", r.link) + `"/>`
	}
	for j, t := range strings.Split(r.text, "\n") {
		if j > 0 {
			o += `<a:br><a:rPr` + attr + `/></a:br>`
		}
		if t != "" {
			o += `<a:r><a:rPr` + attr + ` dirty="0">` + in + `</a:rPr><a:t>` + esc(t) + `</a:t></a:r>`
		}
	}
	return o
}

func (w *slideWriter) rel(kind, target string) string {
	for _, r := range w.rels {
		if r.kind == kind && r.target == target {
			return r.id
		}
	}
	id := fmt.Sprintf("rId%d", len(w.rels)+1)
	w.rels = append(w.rels, rel{id, kind, target})
	return id
}

func (w *slideWriter) shape(s *shape) (id int) {
	w.id++
	id = w.id
	name := esc(clip(s.name, 60))
	if name == "" {
		name = "Shape"
	}
	head := fmt.Sprintf(`<p:cNvPr id="%d" name="%s %d"`, id, name, id)
	if s.hold != nil {
		w.fill(s, head)
		return id
	}
	if s.kind == photo {
		dst, src := s.place()
		target := w.d.image(s.pic, src)
		say := s.pic.Title
		if s.pic.By != "" {
			say += " (" + s.pic.By + ")"
		}
		geo := `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
		if s.round > 0 && !s.whole {
			geo = fmt.Sprintf(`<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val %d"/></a:avLst></a:prstGeom>`, adjust(s.round, dst))
		}
		fmt.Fprintf(&w.b, `<p:pic><p:nvPicPr>%s descr="%s"/><p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr>%s%s</p:spPr></p:pic>`,
			head, esc(say), w.rel("image", "../media/"+target), w.d.xfrm(dst), geo)
		return id
	}
	box, geo := s.Box, `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
	switch {
	case s.kind == oval:
		geo = `<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom>`
	case s.kind == rect && s.round > 0:
		geo = fmt.Sprintf(`<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val %d"/></a:avLst></a:prstGeom>`, adjust(s.round, s.Box))
	case s.kind == path:
		box = bounds(s.segs)
		geo = w.d.custom(s, box)
	}
	kindOf := `<p:cNvSpPr/>`
	if s.still {
		kindOf = `<p:cNvSpPr><a:spLocks noSelect="1" noMove="1" noResize="1"/></p:cNvSpPr>`
	}
	if like, ph := w.lay.place(s); like != nil {
		where := ""
		if near := func(a, b float64) bool { return math.Abs(a-b) < 0.5 }; !near(like.X, box.X) || !near(like.Y, box.Y) || !near(like.W, box.W) {
			where = w.d.xfrm(box)
		}
		fmt.Fprintf(&w.b, `<p:sp><p:nvSpPr>%s/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph %s/></p:nvPr></p:nvSpPr><p:spPr>%s</p:spPr>%s</p:sp>`, head, ph, where, w.body(s, like))
		return id
	}
	if s.kind == words {
		kindOf = `<p:cNvSpPr txBox="1"/>`
	}
	if s.kind == words && len(s.text) > 0 { // the one who shows it may have letters a little wider
		switch grow := box.W * 0.02; s.text[0].align {
		case left:
			box.W += grow
		case center:
			box.X, box.W = box.X-grow, box.W+2*grow
		case right:
			box.X, box.W = box.X-grow, box.W+grow
		}
	}
	fmt.Fprintf(&w.b, `<p:sp><p:nvSpPr>%s/>%s<p:nvPr/></p:nvSpPr><p:spPr>%s%s%s</p:spPr>%s</p:sp>`, head, kindOf, w.d.xfrm(box), geo, w.d.look(s), w.body(s, nil))
	return id
}

// place says which text of the layout this one stands for, and what the format calls it.
func (l *ownLayout) place(s *shape) (like *shape, ph string) {
	switch {
	case l == nil || s.kind != words || len(s.text) == 0:
	case s.title && l.title != nil:
		if l.kind == "title" {
			return l.title, `type="ctrTitle"`
		}
		return l.title, `type="title"`
	case s.role == subtitle && l.under != nil:
		return l.under, `type="subTitle" idx="1"`
	case s.role == mainText && l.main != nil:
		return l.main, `idx="1"`
	case s.role == footer && l.foot != nil:
		return l.foot, `type="ftr" sz="quarter" idx="11"`
	}
	return nil, ""
}

// layout finds the one that a page goes by, or makes it. The first stands for all that
// are like it. ahead is how many shapes are its decoration.
func (d *deckWriter) layout(p *page) (l *ownLayout, n, ahead int) {
	deco := &slideWriter{d: d, id: 100}
	for ahead < len(p.shapes) && p.shapes[ahead].still {
		deco.shape(&p.shapes[ahead])
		ahead++
	}
	l = &ownLayout{ground: p.ground, deco: deco.b.String(), kind: "blank"}
	texts := 0
	for i := range p.shapes {
		s := &p.shapes[i]
		if s.kind != words || len(s.text) == 0 {
			continue
		}
		switch {
		case s.title:
			c := *s
			l.title = &c
		case s.role == subtitle:
			l.under = s
		case s.role == mainText:
			c := *s
			l.main = &c
			texts++
		case s.role == footer:
			l.foot = s
		}
	}
	if texts > 1 { // one of several is not the text of the slide
		l.main = nil
	}
	switch {
	case l.title != nil && p.cover:
		l.kind, l.main = "title", nil
	case l.title != nil && l.main != nil:
		l.kind = "obj"
		if t := l.title; t.Y+t.H < 150 { // room for more than this slide says
			l.main.Box = Box{t.X, 150, d.k.w - 2*t.X, d.k.h - 230}
		}
	case l.title != nil:
		l.kind = "titleOnly"
	default:
		l.main = nil
	}
	if t := l.title; t != nil {
		l.key = fmt.Sprintf("%.0f %.0f %.0f %v %v", t.X, t.Y, t.W, t.middle, t.bottom)
	}
	l.key += fmt.Sprint(l.kind, l.ground, l.deco)
	for i, o := range d.own {
		if o.key == l.key {
			if l.title != nil {
				o.title.H = max(o.title.H, l.title.H)
			}
			if o.under == nil {
				o.under = l.under
			}
			if o.foot == nil {
				o.foot = l.foot
			}
			return o, i + 1, ahead
		}
	}
	d.own = append(d.own, l)
	return l, len(d.own), ahead
}

// holder writes a place for text on a layout or a master.
func (d *deckWriter) holder(id int, ph, name string, b Box, frame, lists, say string) string {
	return fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph %s/></p:nvPr></p:nvSpPr><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr><p:txBody>%s<a:lstStyle>%s</a:lstStyle><a:p><a:r><a:rPr lang="en-US"/><a:t>%s</a:t></a:r></a:p></p:txBody></p:sp>`, id, name, ph, d.xfrm(b), frame, lists, say)
}

var kinds = map[string]string{"title": "Title Slide", "titleOnly": "Title Only", "obj": "Title and Content", "blank": "Blank"}

func (d *deckWriter) layoutXML(l *ownLayout, n int) string {
	lists := func(s *shape) (o string) {
		for i := range 2 {
			if p := s.level(i); p != nil {
				attr, in := d.set(p, false)
				a, b := d.letters(p, &run{bold: p.head}, nil)
				o += fmt.Sprintf(`<a:lvl%dpPr%s>%s<a:defRPr%s>%s</a:defRPr></a:lvl%[1]dpPr>`, i+1, attr, in, a, b)
			}
		}
		return o
	}
	in := l.deco
	for i, x := range []struct {
		s         *shape
		name, say string
	}{{l.title, "Title", "Title"}, {l.under, "Subtitle", "Subtitle"}, {l.main, "Text", "Text"}, {l.foot, "Footer", ""}} {
		if x.s != nil {
			_, ph := l.place(x.s)
			in += d.holder(i+2, ph, x.name, x.s.Box, x.s.frame(), lists(x.s), x.say)
		}
	}
	// A tinted ground is a tint over the plain one, as the ground itself cannot be seen through.
	ground := d.paint(l.ground, area)
	if strings.Contains(ground, "<a:alpha") {
		tint := &slideWriter{d: d, id: 90}
		tint.shape(&shape{kind: rect, Box: Box{0, 0, d.k.w, d.k.h}, fill: l.ground, still: true, name: "Ground"})
		in, ground = tint.b.String()+in, d.paint(d.k.ground, opaque)
	}
	name := kinds[l.kind]
	for _, o := range d.own[:n] {
		if o.kind == l.kind {
			name = fmt.Sprintf("%s %d", kinds[l.kind], n+1)
		}
	}
	return header + `<p:sldLayout ` + spaces + ` type="` + l.kind + `" preserve="1"><p:cSld name="` + name + `"><p:bg><p:bgPr>` + ground + `<a:effectLst/></p:bgPr></p:bg><p:spTree>` + group0 + in + `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`
}

func adjust(r float64, b Box) int { return min(50000, int(r/max(1, min(b.W, b.H))*100000)) }

func (d *deckWriter) custom(s *shape, b Box) string {
	emu := d.emu
	fill, stroke := "norm", "1"
	if s.fill.none() {
		fill = "none"
	}
	if s.line.none() {
		stroke = "0"
	}
	o := fmt.Sprintf(`<a:custGeom><a:avLst/><a:gdLst/><a:ahLst/><a:cxnLst/><a:rect l="0" t="0" r="r" b="b"/><a:pathLst><a:path w="%d" h="%d" fill="%s" stroke="%s">`, max(1, emu(b.W)), max(1, emu(b.H)), fill, stroke)
	pt := func(p Pt) string { return fmt.Sprintf(`<a:pt x="%d" y="%d"/>`, emu(p.X-b.X), emu(p.Y-b.Y)) }
	for _, g := range s.segs {
		switch g.op {
		case 'M':
			o += `<a:moveTo>` + pt(g.p[0]) + `</a:moveTo>`
		case 'L':
			o += `<a:lnTo>` + pt(g.p[0]) + `</a:lnTo>`
		case 'C':
			o += `<a:cubicBezTo>` + pt(g.p[0]) + pt(g.p[1]) + pt(g.p[2]) + `</a:cubicBezTo>`
		case 'Z':
			o += `<a:close/>`
		}
	}
	return o + `</a:path></a:pathLst></a:custGeom>`
}

// image stores the part of a picture that is shown.
func (d *deckWriter) image(p *Picture, src image.Rectangle) string {
	key := fmt.Sprintf("%s%p%v", p.ID, p, src)
	if n := d.media[key]; n != "" {
		return n
	}
	part := image.NewRGBA(image.Rect(0, 0, src.Dx(), src.Dy()))
	for i := range part.Pix {
		part.Pix[i] = 255
	}
	drawOver(part, p.img, src)
	n := fmt.Sprintf("image%d.jpg", len(d.media)+1)
	q := 86
	if p.drawn {
		q = 92
	}
	d.media[key] = n
	d.files["ppt/media/"+n] = jpg(part, q)
	return n
}

func (d *deckWriter) slide(p *page, n int) (string, []rel) {
	w := &slideWriter{d: d, id: 1}
	from := 0
	if d.on != nil {
		for from < len(p.shapes) && p.shapes[from].given {
			from++
		}
		w.rel("slideLayout", "../"+strings.TrimPrefix(p.on.path, "ppt/"))
	} else {
		l, at, ahead := d.layout(p)
		w.lay, from = l, ahead
		w.rel("slideLayout", fmt.Sprintf("../slideLayouts/slideLayout%d.xml", at))
	}
	emu := d.emu
	motion := d.k.motion
	var order []int        // the steps as they come
	ids := map[int][]int{} // and what appears with each
	for i := from; i < len(p.shapes); {
		s := &p.shapes[i]
		if motion < 2 || s.step == 0 {
			w.shape(s)
			i++
			continue
		}
		j := i
		for j < len(p.shapes) && p.shapes[j].step == s.step {
			j++
		}
		id := 0
		if j-i == 1 {
			id = w.shape(s)
		} else {
			w.id++
			id = w.id
			b := surround(p.shapes[i:j])
			x := fmt.Sprintf(`<a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/>`, emu(b.X), emu(b.Y), emu(b.W), emu(b.H))
			fmt.Fprintf(&w.b, `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="%d" name="Part %d"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm>%s%s</a:xfrm></p:grpSpPr>`, id, id, x, strings.NewReplacer("a:off", "a:chOff", "a:ext", "a:chExt").Replace(x))
			for ; i < j; i++ {
				w.shape(&p.shapes[i])
			}
			w.b.WriteString(`</p:grpSp>`)
		}
		if ids[s.step] == nil {
			order = append(order, s.step)
		}
		ids[s.step] = append(ids[s.step], id)
		i = j
	}
	o := header + `<p:sld ` + spaces + `><p:cSld><p:spTree>` + group0 + w.b.String() + `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>`
	if motion > 0 {
		o += `<p:transition spd="med"><p:fade/></p:transition>`
	}
	if len(order) > 0 {
		o += timing(order, ids)
	}
	rs := w.rels
	if p.notes != "" {
		rs = append(rs, rel{fmt.Sprintf("rId%d", len(rs)+1), "notesSlide", fmt.Sprintf("../notesSlides/notesSlide%d.xml", n)})
	}
	return o + `</p:sld>`, rs
}

func surround(ss []shape) Box {
	var g []seg
	for i := range ss {
		b := ss[i].Box
		if ss[i].kind == path {
			b = bounds(ss[i].segs)
		}
		g = append(g, move(b.X, b.Y), line(b.right(), b.bottom()))
	}
	return bounds(g)
}

// timing lets things fade in and rise a little, one after the other, by themselves.
func timing(order []int, ids map[int][]int) string {
	id := 4
	n := func() int { id++; return id }
	gap := min(420, 4200/len(order))
	in := ""
	for i, st := range order {
		for j, sp := range ids[st] {
			node := "withEffect"
			if i+j == 0 {
				node = "afterEffect"
			}
			tgt := fmt.Sprintf(`<p:tgtEl><p:spTgt spid="%d"/></p:tgtEl>`, sp)
			in += fmt.Sprintf(`<p:par><p:cTn id="%d" presetID="42" presetClass="entr" presetSubtype="0" fill="hold" nodeType="%s"><p:stCondLst><p:cond delay="%d"/></p:stCondLst><p:childTnLst>`, n(), node, 150+i*gap)
			in += fmt.Sprintf(`<p:set><p:cBhvr><p:cTn id="%d" dur="1" fill="hold"><p:stCondLst><p:cond delay="0"/></p:stCondLst></p:cTn>%s<p:attrNameLst><p:attrName>style.visibility</p:attrName></p:attrNameLst></p:cBhvr><p:to><p:strVal val="visible"/></p:to></p:set>`, n(), tgt)
			in += fmt.Sprintf(`<p:animEffect transition="in" filter="fade"><p:cBhvr><p:cTn id="%d" dur="600"/>%s</p:cBhvr></p:animEffect>`, n(), tgt)
			for _, a := range [][2]string{{"ppt_x", "#ppt_x"}, {"ppt_y", "#ppt_y+.04"}} {
				in += fmt.Sprintf(`<p:anim calcmode="lin" valueType="num"><p:cBhvr additive="base"><p:cTn id="%d" dur="600" fill="hold"/>%s<p:attrNameLst><p:attrName>%s</p:attrName></p:attrNameLst></p:cBhvr><p:tavLst><p:tav tm="0"><p:val><p:strVal val="%s"/></p:val></p:tav><p:tav tm="100000"><p:val><p:strVal val="#%s"/></p:val></p:tav></p:tavLst></p:anim>`, n(), tgt, a[0], a[1], a[0])
			}
			in += `</p:childTnLst></p:cTn></p:par>`
		}
	}
	return `<p:timing><p:tnLst><p:par><p:cTn id="1" dur="indefinite" restart="never" nodeType="tmRoot"><p:childTnLst><p:seq concurrent="1" nextAc="seek"><p:cTn id="2" dur="indefinite" nodeType="mainSeq"><p:childTnLst>` +
		`<p:par><p:cTn id="3" fill="hold"><p:stCondLst><p:cond delay="indefinite"/><p:cond evt="onBegin" delay="0"><p:tn val="2"/></p:cond></p:stCondLst><p:childTnLst><p:par><p:cTn id="4" fill="hold"><p:stCondLst><p:cond delay="0"/></p:stCondLst><p:childTnLst>` +
		in + `</p:childTnLst></p:cTn></p:par></p:childTnLst></p:cTn></p:par></p:childTnLst></p:cTn><p:prevCondLst><p:cond evt="onPrev" delay="0"><p:tgtEl><p:sldTgt/></p:tgtEl></p:cond></p:prevCondLst><p:nextCondLst><p:cond evt="onNext" delay="0"><p:tgtEl><p:sldTgt/></p:tgtEl></p:cond></p:nextCondLst></p:seq></p:childTnLst></p:cTn></p:par></p:tnLst></p:timing>`
}

const (
	usualMap  = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
	notesPage = `<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>`
)

func pptx(k *look, pages []page, title string) ([]byte, error) {
	d := &deckWriter{k: k, unit: 9525, tones: k.ours(), media: map[string]string{}, files: map[string][]byte{}}
	if k.base != nil {
		return d.intoTemplate(k.base, pages, title)
	}
	put := func(name, s string) { d.files[name] = []byte(s) }
	over := ""
	part := func(name, kind string) {
		over += `<Override PartName="/` + name + `" ContentType="` + types + kind + `+xml"/>`
	}
	pres := []rel{{"rId1", "slideMaster", "slideMasters/slideMaster1.xml"}, {"rId2", "theme", "theme/theme1.xml"}, {"rId3", "notesMaster", "notesMasters/notesMaster1.xml"}, {"rId4", "presProps", "presProps.xml"}}
	list := ""
	for i := range pages {
		d.page(&pages[i], i+1, "notesMasters/notesMaster1.xml", part)
		id := fmt.Sprintf("rId%d", i+10)
		pres = append(pres, rel{id, "slide", fmt.Sprintf("slides/slide%d.xml", i+1)})
		list += fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 256+i, id)
	}
	put("ppt/presentation.xml", header+`<p:presentation `+spaces+` saveSubsetFonts="1"><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:notesMasterIdLst><p:notesMasterId r:id="rId3"/></p:notesMasterIdLst><p:sldIdLst>`+list+`</p:sldIdLst>`+
		fmt.Sprintf(`<p:sldSz cx="%d" cy="%d"/>`, d.emu(k.w), d.emu(k.h))+`<p:notesSz cx="6858000" cy="9144000"/></p:presentation>`)
	put("ppt/_rels/presentation.xml.rels", relations(pres))
	put("ppt/presProps.xml", header+`<p:presentationPr `+spaces+`/>`)
	put("ppt/theme/theme1.xml", theme(k))
	m := min(72, k.w*0.07)
	clrMap := usualMap
	if k.dark { // the theme's dark colour is the ground
		clrMap = strings.NewReplacer(`bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2"`, `bg1="dk1" tx1="lt1" bg2="dk2" tx2="lt2"`).Replace(clrMap)
	}
	style := func(tag string, size int, face string) string {
		return `<p:` + tag + `><a:lvl1pPr algn="l"><a:defRPr sz="` + fmt.Sprint(size) + `"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:latin typeface="` + face + `"/><a:ea typeface="+mn-ea"/><a:cs typeface="+mn-cs"/></a:defRPr></a:lvl1pPr></p:` + tag + `>`
	}
	// One to write in is always there, for whoever adds a slide.
	if !slices.ContainsFunc(d.own, func(l *ownLayout) bool { return l.kind == "obj" }) {
		text := func(size float64, head, bullet bool) []para {
			return []para{{size: size, ink: k.ink, head: head, bullet: bullet, mark: k.accent, gap: 12, lead: 1.35}}
		}
		d.own = append(d.own, &ownLayout{kind: "obj", ground: k.ground,
			title: &shape{kind: words, Box: Box{m, m * 0.8, k.w - 2*m, 60}, title: true, text: text(40*k.style.title, true, false)},
			main:  &shape{kind: words, Box: Box{m, 150, k.w - 2*m, k.h - 230}, role: mainText, text: text(24, false, true)}})
	}
	ids, master := "", []rel{{"rId1", "theme", "../theme/theme1.xml"}}
	for i, l := range d.own {
		name := fmt.Sprintf("slideLayout%d.xml", i+1)
		put("ppt/slideLayouts/"+name, d.layoutXML(l, i))
		put("ppt/slideLayouts/_rels/"+name+".rels", relations([]rel{{"rId1", "slideMaster", "../slideMasters/slideMaster1.xml"}}))
		part("ppt/slideLayouts/"+name, "presentationml.slideLayout")
		master = append(master, rel{fmt.Sprintf("rId%d", i+2), "slideLayout", "../slideLayouts/" + name})
		ids += fmt.Sprintf(`<p:sldLayoutId id="%d" r:id="rId%d"/>`, 2147483649+i, i+2)
	}
	put("ppt/slideMasters/slideMaster1.xml", header+`<p:sldMaster `+spaces+`><p:cSld><p:bg><p:bgPr><a:solidFill><a:schemeClr val="bg1"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>`+group0+
		d.holder(2, `type="title"`, "Title", Box{m, m * 0.8, k.w - 2*m, 60}, `<a:bodyPr/>`, "", "Title")+d.holder(3, `type="body" idx="1"`, "Text", Box{m, 150, k.w - 2*m, k.h - 230}, `<a:bodyPr/>`, "", "Text")+
		`</p:spTree></p:cSld>`+clrMap+`<p:sldLayoutIdLst>`+ids+`</p:sldLayoutIdLst><p:txStyles>`+
		style("titleStyle", 3000, "+mj-lt")+style("bodyStyle", 1800, "+mn-lt")+style("otherStyle", 1800, "+mn-lt")+`</p:txStyles></p:sldMaster>`)
	put("ppt/slideMasters/_rels/slideMaster1.xml.rels", relations(master))
	d.notesMaster(part)
	put("_rels/.rels", relations([]rel{{"rId1", "officeDocument", "ppt/presentation.xml"}, {"rId2", "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties", "docProps/core.xml"}}))
	put("docProps/core.xml", header+`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>`+esc(title)+`</dc:title></cp:coreProperties>`)
	part("ppt/slideMasters/slideMaster1.xml", "presentationml.slideMaster")
	part("ppt/theme/theme1.xml", "theme")
	part("ppt/presProps.xml", "presentationml.presProps")
	part("ppt/presentation.xml", "presentationml.presentation.main")
	over += `<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>`
	put("[Content_Types].xml", header+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="jpg" ContentType="image/jpeg"/>`+over+`</Types>`)
	return pack(d.files)
}

// page writes a slide with its notes.
func (d *deckWriter) page(p *page, n int, notes string, part func(name, kind string)) {
	put := func(name, s string) { d.files[name] = []byte(s) }
	s, rs := d.slide(p, n)
	name := fmt.Sprintf("slide%d.xml", n)
	put("ppt/slides/"+name, s)
	put("ppt/slides/_rels/"+name+".rels", relations(rs))
	part("ppt/slides/"+name, "presentationml.slide")
	if p.notes == "" {
		return
	}
	of := fmt.Sprintf("notesSlide%d.xml", n)
	ps := ""
	for _, l := range strings.Split(p.notes, "\n") {
		ps += `<a:p><a:r><a:rPr lang="en-US"/><a:t>` + esc(l) + `</a:t></a:r></a:p>`
	}
	put("ppt/notesSlides/"+of, header+`<p:notes `+spaces+`><p:cSld><p:spTree>`+group0+notesPage+`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/><p:txBody><a:bodyPr/><a:lstStyle/>`+ps+`</p:txBody></p:sp></p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:notes>`)
	put("ppt/notesSlides/_rels/"+of+".rels", relations([]rel{{"rId1", "notesMaster", "../" + notes}, {"rId2", "slide", "../slides/" + name}}))
	part("ppt/notesSlides/"+of, "presentationml.notesSlide")
}

// notesMaster is what the pages with notes go by: black on white, whatever the slides are.
func (d *deckWriter) notesMaster(part func(name, kind string)) {
	old := d.unit
	d.unit = 9525
	d.files["ppt/theme/theme99.xml"] = []byte(theme(d.k))
	d.files["ppt/notesMasters/notesMaster1.xml"] = []byte(header + `<p:notesMaster ` + spaces + `><p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>` + group0 +
		strings.Replace(notesPage, `<p:spPr/>`, `<p:spPr>`+d.xfrm(Box{60, 90, 600, 338})+`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>`, 1) + d.holder(3, `type="body" idx="1"`, "Notes", Box{60, 460, 600, 430}, `<a:bodyPr/>`, "", "Notes") + `</p:spTree></p:cSld>` + usualMap + `</p:notesMaster>`)
	d.files["ppt/notesMasters/_rels/notesMaster1.xml.rels"] = []byte(relations([]rel{{"rId1", "theme", "../theme/theme99.xml"}}))
	d.unit = old
	part("ppt/notesMasters/notesMaster1.xml", "presentationml.notesMaster")
	part("ppt/theme/theme99.xml", "theme")
}

// pack puts the parts of a deck into one file.
func pack(files map[string][]byte) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	names := []string{"[Content_Types].xml", "_rels/.rels", "ppt/presentation.xml"} // what readers look for first
	for _, n := range sortedKeys(files) {
		if n != names[0] && n != names[1] && n != names[2] {
			names = append(names, n)
		}
	}
	for _, n := range names {
		// Pictures too are compressed, though it gains nothing: LibreOffice cannot read a file
		// in which something is stored as it is with its length only after it.
		f, err := z.Create(n)
		if err == nil {
			_, err = f.Write(files[n])
		}
		if err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return b.Bytes(), err
}

func theme(k *look) string {
	c := func(name string, i Ink) string { return `<a:` + name + `>` + srgb(i.thin(1)) + `</a:` + name + `>` }
	accents := c("accent1", k.accent)
	for i := range 5 {
		accents += c(fmt.Sprintf("accent%d", i+2), k.series[i+1])
	}
	lt, dk, lt2, dk2 := k.ground, k.ink, k.card, k.dim
	if k.dark {
		lt, dk, lt2, dk2 = dk, lt, dk2, lt2
	}
	font := func(tag, f string) string {
		return `<a:` + tag + `><a:latin typeface="` + esc(f) + `"/><a:ea typeface=""/><a:cs typeface=""/></a:` + tag + `>`
	}
	fill := `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	ln := `<a:ln w="9525">` + fill + `</a:ln>`
	fx := `<a:effectStyle><a:effectLst/></a:effectStyle>`
	return header + `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="swoop"><a:themeElements><a:clrScheme name="swoop">` +
		c("dk1", dk) + c("lt1", lt) + c("dk2", dk2) + c("lt2", lt2) + accents + c("hlink", k.loud) + c("folHlink", k.dim) +
		`</a:clrScheme><a:fontScheme name="swoop">` + font("majorFont", k.fonts.Head) + font("minorFont", k.fonts.Body) + `</a:fontScheme><a:fmtScheme name="swoop"><a:fillStyleLst>` +
		strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` + strings.Repeat(ln, 3) + `</a:lnStyleLst><a:effectStyleLst>` + strings.Repeat(fx, 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) + `</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`
}
