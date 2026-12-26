package studio

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"math"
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

func emu(v float64) int { return int(math.Round(v * 9525)) }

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
	media map[string]string // by picture and what it is cut to
	files map[string][]byte
}

// slide writes one page. Its shapes get ids as they come.
type slideWriter struct {
	d    *deckWriter
	b    strings.Builder
	id   int
	rels []rel
}

func paint(i Ink) string {
	if i.none() {
		return `<a:noFill/>`
	}
	return `<a:solidFill>` + tone(i) + `</a:solidFill>`
}

func tone(i Ink) string {
	if i.A >= 0.999 {
		return `<a:srgbClr val="` + i.hex() + `"/>`
	}
	return fmt.Sprintf(`<a:srgbClr val="%s"><a:alpha val="%d"/></a:srgbClr>`, i.hex(), int(i.A*100000))
}

func (s *shape) look() string {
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
		o = paint(s.fill)
	}
	if s.line.none() || s.width == 0 {
		return o + `<a:ln><a:noFill/></a:ln>`
	}
	o += fmt.Sprintf(`<a:ln w="%d" cap="%s">%s`, emu(s.width), map[bool]string{true: "rnd", false: "flat"}[s.blunt], paint(s.line))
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

func xfrm(b Box) string {
	return fmt.Sprintf(`<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, emu(b.X), emu(b.Y), max(0, emu(b.W)), max(0, emu(b.H)))
}

func (w *slideWriter) body(s *shape) string {
	k := w.d.k
	anchor := "t"
	if s.middle {
		anchor = "ctr"
	} else if s.bottom {
		anchor = "b"
	}
	o := `<p:txBody><a:bodyPr wrap="square" lIns="0" tIns="0" rIns="0" bIns="0" anchor="` + anchor + `" rtlCol="0"><a:noAutofit/></a:bodyPr><a:lstStyle/>`
	if len(s.text) == 0 {
		return o + `<a:p><a:endParaRPr lang="en-US"/></a:p></p:txBody>`
	}
	for i := range s.text {
		p := &s.text[i]
		o += `<a:p><a:pPr algn="` + [...]string{"l", "ctr", "r"}[p.align] + `"`
		if p.bullet {
			in := emu(p.size * hang)
			o += fmt.Sprintf(` marL="%d" indent="-%d"`, in, in)
		} else {
			o += ` marL="0" indent="0"`
		}
		o += fmt.Sprintf(`><a:lnSpc><a:spcPts val="%d"/></a:lnSpc><a:spcBef><a:spcPts val="%d"/></a:spcBef><a:spcAft><a:spcPts val="0"/></a:spcAft>`,
			int(math.Round(p.size*p.leading()*75)), map[bool]int{true: int(p.gap * 75)}[i > 0])
		if p.bullet {
			o += `<a:buClr>` + tone(p.mark) + `</a:buClr><a:buFont typeface="Arial"/><a:buChar char="•"/>`
		} else {
			o += `<a:buNone/>`
		}
		o += `</a:pPr>`
		for _, r := range p.runs {
			ink := r.ink
			if ink.none() {
				ink = p.ink
			}
			face := "+mn-lt"
			if r.code {
				face = k.fonts.Mono
			} else if p.head {
				face = "+mj-lt"
			}
			pr := fmt.Sprintf(` lang="en-US" sz="%d"`, max(100, int(math.Round(p.size*75))))
			if k.fonts.bold(p, &r) {
				pr += ` b="1"`
			} else {
				pr += ` b="0"`
			}
			if r.italic {
				pr += ` i="1"`
			}
			in := paint(ink) + `<a:latin typeface="` + esc(face) + `"/>`
			if r.link != "" {
				id := w.rel("hyperlink", r.link)
				in += `<a:hlinkClick r:id="` + id + `"/>`
			}
			for j, t := range strings.Split(r.text, "\n") {
				if j > 0 {
					o += `<a:br><a:rPr` + pr + `/></a:br>`
				}
				if t != "" {
					o += `<a:r><a:rPr` + pr + ` dirty="0">` + in + `</a:rPr><a:t>` + esc(t) + `</a:t></a:r>`
				}
			}
		}
		o += `</a:p>`
	}
	return o + `</p:txBody>`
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
			head, esc(say), w.rel("image", "../media/"+target), xfrm(dst), geo)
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
		geo = custom(s, box)
	}
	kindOf, holder := `<p:cNvSpPr/>`, `<p:nvPr/>`
	if s.still {
		kindOf = `<p:cNvSpPr><a:spLocks noSelect="1" noMove="1" noResize="1"/></p:cNvSpPr>`
	}
	if s.title {
		kindOf, holder = `<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>`, `<p:nvPr><p:ph type="title"/></p:nvPr>`
	} else if s.kind == words {
		kindOf = `<p:cNvSpPr txBox="1"/>`
	}
	if s.kind == words && !s.title { // the one who shows it may have letters a little wider
		switch grow := box.W * 0.02; s.text[0].align {
		case left:
			box.W += grow
		case center:
			box.X, box.W = box.X-grow, box.W+2*grow
		case right:
			box.X, box.W = box.X-grow, box.W+grow
		}
	}
	fmt.Fprintf(&w.b, `<p:sp><p:nvSpPr>%s/>%s%s</p:nvSpPr><p:spPr>%s%s%s</p:spPr>%s</p:sp>`, head, kindOf, holder, xfrm(box), geo, s.look(), w.body(s))
	return id
}

func adjust(r float64, b Box) int { return min(50000, int(r/max(1, min(b.W, b.H))*100000)) }

func custom(s *shape, b Box) string {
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
	w := &slideWriter{d: d, id: 1, rels: []rel{{"rId1", "slideLayout", "../slideLayouts/slideLayout1.xml"}}}
	motion := d.k.motion
	var order []int        // the steps as they come
	ids := map[int][]int{} // and what appears with each
	for i := 0; i < len(p.shapes); {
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
	o := header + `<p:sld ` + spaces + `><p:cSld><p:bg><p:bgPr>` + paint(p.ground) + `<a:effectLst/></p:bgPr></p:bg><p:spTree>` + group0 + w.b.String() + `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>`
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

func pptx(k *look, pages []page, title string) ([]byte, error) {
	d := &deckWriter{k: k, media: map[string]string{}, files: map[string][]byte{}}
	put := func(name, s string) { d.files[name] = []byte(s) }
	over := ""
	part := func(name, kind string) {
		over += `<Override PartName="/` + name + `" ContentType="` + types + kind + `+xml"/>`
	}
	pres := []rel{{"rId1", "slideMaster", "slideMasters/slideMaster1.xml"}, {"rId2", "theme", "theme/theme1.xml"}, {"rId3", "notesMaster", "notesMasters/notesMaster1.xml"}, {"rId4", "presProps", "presProps.xml"}}
	list := ""
	for i := range pages {
		s, rs := d.slide(&pages[i], i+1)
		name := fmt.Sprintf("slide%d.xml", i+1)
		put("ppt/slides/"+name, s)
		put("ppt/slides/_rels/"+name+".rels", relations(rs))
		part("ppt/slides/"+name, "presentationml.slide")
		if pages[i].notes != "" {
			n := fmt.Sprintf("notesSlide%d.xml", i+1)
			ps := ""
			for _, l := range strings.Split(pages[i].notes, "\n") {
				ps += `<a:p><a:r><a:rPr lang="en-US"/><a:t>` + esc(l) + `</a:t></a:r></a:p>`
			}
			put("ppt/notesSlides/"+n, header+`<p:notes `+spaces+`><p:cSld><p:spTree>`+group0+`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp><p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/><p:txBody><a:bodyPr/><a:lstStyle/>`+ps+`</p:txBody></p:sp></p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:notes>`)
			put("ppt/notesSlides/_rels/"+n+".rels", relations([]rel{{"rId1", "notesMaster", "../notesMasters/notesMaster1.xml"}, {"rId2", "slide", "../slides/" + name}}))
			part("ppt/notesSlides/"+n, "presentationml.notesSlide")
		}
		id := fmt.Sprintf("rId%d", i+10)
		pres = append(pres, rel{id, "slide", "slides/" + name})
		list += fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 256+i, id)
	}
	put("ppt/presentation.xml", header+`<p:presentation `+spaces+` saveSubsetFonts="1"><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:notesMasterIdLst><p:notesMasterId r:id="rId3"/></p:notesMasterIdLst><p:sldIdLst>`+list+`</p:sldIdLst>`+
		fmt.Sprintf(`<p:sldSz cx="%d" cy="%d"/>`, emu(k.w), emu(k.h))+`<p:notesSz cx="6858000" cy="9144000"/></p:presentation>`)
	put("ppt/_rels/presentation.xml.rels", relations(pres))
	put("ppt/presProps.xml", header+`<p:presentationPr `+spaces+`/>`)
	put("ppt/theme/theme1.xml", theme(k))
	put("ppt/theme/theme2.xml", theme(k))
	ph := func(id int, kind, idx, name string, b Box, body string) string {
		return fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="%s"%s/></p:nvPr></p:nvSpPr><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>%s</p:sp>`, id, name, kind, idx, xfrm(b), body)
	}
	say := func(s string) string {
		return `<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="en-US"/><a:t>` + s + `</a:t></a:r></a:p></p:txBody>`
	}
	m := min(72, k.w*0.07)
	title1 := ph(2, "title", "", "Title", Box{m, m * 0.8, k.w - 2*m, 60}, say("Title"))
	clrMap := `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
	style := func(tag string, size int, face string) string {
		return `<p:` + tag + `><a:lvl1pPr algn="l"><a:defRPr sz="` + fmt.Sprint(size) + `"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:latin typeface="` + face + `"/><a:ea typeface="+mn-ea"/><a:cs typeface="+mn-cs"/></a:defRPr></a:lvl1pPr></p:` + tag + `>`
	}
	put("ppt/slideMasters/slideMaster1.xml", header+`<p:sldMaster `+spaces+`><p:cSld><p:bg><p:bgPr><a:solidFill><a:schemeClr val="bg1"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>`+group0+title1+
		ph(3, "body", ` idx="1"`, "Text", Box{m, 150, k.w - 2*m, k.h - 230}, say("Text"))+`</p:spTree></p:cSld>`+clrMap+`<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/><p:sldLayoutId id="2147483650" r:id="rId3"/></p:sldLayoutIdLst><p:txStyles>`+
		style("titleStyle", 3000, "+mj-lt")+style("bodyStyle", 1800, "+mn-lt")+style("otherStyle", 1800, "+mn-lt")+`</p:txStyles></p:sldMaster>`)
	put("ppt/slideMasters/_rels/slideMaster1.xml.rels", relations([]rel{{"rId1", "slideLayout", "../slideLayouts/slideLayout1.xml"}, {"rId2", "theme", "../theme/theme1.xml"}, {"rId3", "slideLayout", "../slideLayouts/slideLayout2.xml"}}))
	layout := func(kind, name, in string) string {
		return header + `<p:sldLayout ` + spaces + ` type="` + kind + `" preserve="1"><p:cSld name="` + name + `"><p:spTree>` + group0 + in + `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`
	}
	put("ppt/slideLayouts/slideLayout1.xml", layout("titleOnly", "Title only", title1))
	put("ppt/slideLayouts/slideLayout2.xml", layout("obj", "Title and text", title1+ph(3, "body", ` idx="1"`, "Text", Box{m, 150, k.w - 2*m, k.h - 230}, say("Text"))))
	for _, n := range []string{"1", "2"} {
		put("ppt/slideLayouts/_rels/slideLayout"+n+".xml.rels", relations([]rel{{"rId1", "slideMaster", "../slideMasters/slideMaster1.xml"}}))
		part("ppt/slideLayouts/slideLayout"+n+".xml", "presentationml.slideLayout")
	}
	put("ppt/notesMasters/notesMaster1.xml", header+`<p:notesMaster `+spaces+`><p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>`+group0+
		ph(2, "sldImg", ` idx="2"`, "Slide", Box{60, 90, 600, 338}, "")+ph(3, "body", ` idx="1"`, "Notes", Box{60, 460, 600, 430}, say("Notes"))+`</p:spTree></p:cSld>`+clrMap+`</p:notesMaster>`)
	put("ppt/notesMasters/_rels/notesMaster1.xml.rels", relations([]rel{{"rId1", "theme", "../theme/theme2.xml"}}))
	put("_rels/.rels", relations([]rel{{"rId1", "officeDocument", "ppt/presentation.xml"}, {"rId2", "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties", "docProps/core.xml"}}))
	put("docProps/core.xml", header+`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>`+esc(title)+`</dc:title></cp:coreProperties>`)
	part("ppt/slideMasters/slideMaster1.xml", "presentationml.slideMaster")
	part("ppt/notesMasters/notesMaster1.xml", "presentationml.notesMaster")
	part("ppt/theme/theme1.xml", "theme")
	part("ppt/theme/theme2.xml", "theme")
	part("ppt/presProps.xml", "presentationml.presProps")
	part("ppt/presentation.xml", "presentationml.presentation.main")
	over += `<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>`
	put("[Content_Types].xml", header+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="jpg" ContentType="image/jpeg"/>`+over+`</Types>`)

	var b bytes.Buffer
	z := zip.NewWriter(&b)
	write := func(n string) error {
		// Pictures too are compressed, though it gains nothing: LibreOffice cannot read a file
		// in which something is stored as it is with its length only after it.
		f, err := z.Create(n)
		if err == nil {
			_, err = f.Write(d.files[n])
		}
		return err
	}
	names := []string{"[Content_Types].xml", "_rels/.rels", "ppt/presentation.xml"} // what readers look for first
	for _, n := range sortedKeys(d.files) {
		if n != names[0] && n != names[1] && n != names[2] {
			names = append(names, n)
		}
	}
	for _, n := range names {
		if err := write(n); err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return b.Bytes(), err
}

func theme(k *look) string {
	c := func(name string, i Ink) string { return `<a:` + name + `>` + tone(i) + `</a:` + name + `>` }
	accents := c("accent1", k.accent)
	for i := range 5 {
		accents += c(fmt.Sprintf("accent%d", i+2), k.series[i+1])
	}
	font := func(tag, f string) string {
		return `<a:` + tag + `><a:latin typeface="` + esc(f) + `"/><a:ea typeface=""/><a:cs typeface=""/></a:` + tag + `>`
	}
	fill := `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	ln := `<a:ln w="9525">` + fill + `</a:ln>`
	fx := `<a:effectStyle><a:effectLst/></a:effectStyle>`
	return header + `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="swoop"><a:themeElements><a:clrScheme name="swoop">` +
		c("dk1", k.ink) + c("lt1", k.ground) + c("dk2", k.dim) + c("lt2", k.card) + accents + c("hlink", k.loud) + c("folHlink", k.dim) +
		`</a:clrScheme><a:fontScheme name="swoop">` + font("majorFont", k.fonts.Head) + font("minorFont", k.fonts.Body) + `</a:fontScheme><a:fmtScheme name="swoop"><a:fillStyleLst>` +
		strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` + strings.Repeat(ln, 3) + `</a:lnStyleLst><a:effectStyleLst>` + strings.Repeat(fx, 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) + `</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`
}
