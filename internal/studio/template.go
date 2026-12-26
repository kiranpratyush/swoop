package studio

import (
	"errors"
	"fmt"
	"math"
	slash "path"
	"regexp"
	"slices"
	"strings"
)

// template is somebody's own design, read from their file: what it says about colours,
// letters and places is what the pages are then made with, and the file they go into is
// the template itself, without its sample slides.
type template struct {
	files      map[string][]byte
	unit       float64 // of the file, for one of ours
	w, h       float64
	master     string
	colours    palette
	head, body string // fonts
	heavy      bool   // titles are bold
	layouts    []*layout
	seen       map[string]*Picture

	cover, section, text, only, bare *layout
}

// layout is one kind of page that a template offers.
type layout struct {
	path, kind string
	ground     Ink
	under      []shape // what it shows of itself
	places     []*hold
	used       int // by the sample slides
}

// hold is a place in a layout that a slide can fill.
type hold struct {
	Box
	kind, idx      string
	attr           string // as the file names it
	levels         []para // how text there is set
	inset          [4]float64
	middle, bottom bool
	text           string
	moved          bool    // the slide has it elsewhere
	scale          float64 // letters smaller than it says, to fit
}

func readTemplate(b []byte) (*template, error) {
	files, err := unpack(b)
	if err != nil {
		return nil, err
	}
	const main = "ppt/presentation.xml"
	pres, err := tree(files[main])
	if err != nil {
		return nil, err
	}
	if !strings.Contains(string(files[main]), "<p:presentation") || !strings.Contains(string(files[main]), "<p:sldMasterIdLst") {
		return nil, errors.New("this presentation is written in a way that I cannot use as a template; save it anew in PowerPoint")
	}
	t := &template{files: files, colours: palette{}, seen: map[string]*Picture{}}
	x, y := pres.at("sldSz").num("cx", 12192000), pres.at("sldSz").num("cy", 6858000)
	if x < 1e5 || y < 1e5 {
		return nil, errors.New("its slides have no size")
	}
	t.unit = math.Sqrt(x * y / (1280 * 720))
	t.w, t.h = x/t.unit, y/t.unit
	// Which of its designs is meant: the one that most of its slides are in.
	to := refs(files, main)
	used := map[string]int{}
	pres.at("sldIdLst").all("sldId", func(n *elem) {
		used[linked(files, to[n.get("r:id")].target, "slideLayout")]++
	})
	most := -1
	pres.at("sldMasterIdLst").all("sldMasterId", func(n *elem) {
		m := to[n.get("r:id")].target
		sum := 0
		for _, r := range refs(files, m) {
			if r.kind == "slideLayout" {
				sum += used[r.target]
			}
		}
		if files[m] != nil && sum > most {
			t.master, most = m, sum
		}
	})
	if t.master == "" {
		return nil, errors.New("it has no slide master")
	}
	master, err := tree(files[t.master])
	if err != nil {
		return nil, err
	}
	theme, err := tree(files[linked(files, t.master, "theme")])
	if err != nil {
		return nil, errors.New("it has no theme")
	}
	for _, c := range theme.at("themeElements", "clrScheme").within() {
		if i, ok := t.colours.read(c, Ink{}); ok {
			t.colours[c.name] = i
		}
	}
	for k, v := range master.at("clrMap").attrs() {
		if i, ok := t.colours[v]; ok {
			t.colours["map:"+k] = i
		}
	}
	for k, v := range t.colours {
		if n, ok := strings.CutPrefix(k, "map:"); ok {
			t.colours[n] = v
		}
	}
	for _, k := range []string{"bg1", "tx1", "accent1"} {
		if _, ok := t.colours[k]; !ok {
			return nil, errors.New("its theme lacks colours")
		}
	}
	fonts := theme.at("themeElements", "fontScheme")
	t.head, t.body = fonts.at("majorFont", "latin").get("typeface"), fonts.at("minorFont", "latin").get("typeface")
	t.heavy = master.at("txStyles", "titleStyle", "lvl1pPr", "defRPr").get("b") == "1"
	ids := refs(files, t.master)
	ofMaster := t.holds(master, nil, master)
	under := t.shapes(master.at("cSld", "spTree"), t.master, 0)
	ground, _ := t.ground(master, t.master)
	master.at("sldLayoutIdLst").all("sldLayoutId", func(n *elem) {
		p := ids[n.get("r:id")].target
		l, err := tree(files[p])
		if err != nil {
			return
		}
		o := &layout{path: p, kind: l.get("type"), ground: ground, used: used[p]}
		if g, ok := t.ground(l, p); ok {
			o.ground = g
			if s := t.backdrop(l, p); s != nil {
				o.under = append(o.under, *s)
			}
		} else if s := t.backdrop(master, t.master); s != nil {
			o.under = append(o.under, *s)
		}
		if v := l.get("showMasterSp"); v != "0" && v != "false" {
			o.under = append(o.under, under...)
		}
		o.under = append(o.under, t.shapes(l.at("cSld", "spTree"), p, 0)...)
		o.places = t.holds(l, ofMaster, master)
		t.layouts = append(t.layouts, o)
	})
	if len(t.layouts) == 0 {
		return nil, errors.New("it has no layouts")
	}
	t.choose()
	return t, nil
}

// within is what is directly in it.
func (n *elem) within() []*elem {
	if n == nil {
		return nil
	}
	return n.kids
}

func (n *elem) attrs() map[string]string {
	if n == nil {
		return nil
	}
	return n.attr
}

// content is a place for whatever a slide is about, unlike one for a title or a date.
func (h *hold) content() bool { return h.kind == "" || h.kind == "body" || h.kind == "obj" }
func (h *hold) heads() bool   { return h.kind == "title" || h.kind == "ctrTitle" }

func (l *layout) place(is func(*hold) bool) *hold {
	var best *hold
	for _, h := range l.places {
		if is(h) && (best == nil || h.W*h.H > best.W*best.H) {
			best = h
		}
	}
	return best
}

func (l *layout) count(is func(*hold) bool) (n int) {
	for _, h := range l.places {
		if is(h) {
			n++
		}
	}
	return n
}

func (l *layout) beneath() *hold {
	if h := l.place(func(h *hold) bool { return h.kind == "subTitle" }); h != nil {
		return h
	}
	return l.place((*hold).content)
}

// choose finds which layout is for what. Not all say so, so what they hold counts too, and
// of several that would do, the one the sample slides use most.
func (t *template) choose() {
	best := func(tests ...func(l *layout) bool) *layout {
		for _, f := range tests {
			var b *layout
			for _, l := range t.layouts {
				if f(l) && (b == nil || l.used > b.used) {
					b = l
				}
			}
			if b != nil {
				return b
			}
		}
		return nil
	}
	kind := func(names ...string) func(*layout) bool {
		return func(l *layout) bool { return slices.Contains(names, l.kind) && l.count((*hold).heads) > 0 }
	}
	picture := func(h *hold) bool { return h.kind == "pic" }
	large := func(l *layout) bool {
		h := l.place((*hold).content)
		return h != nil && h.W > t.w*0.5 && h.H > t.h*0.35
	}
	some := func(titles, contents int) func(*layout) bool {
		return func(l *layout) bool {
			return l.count((*hold).heads) == titles && l.count((*hold).content) == contents && l.count(picture) == 0 && l.count(func(h *hold) bool { return h.kind == "subTitle" || h.kind == "ctrTitle" }) == 0
		}
	}
	titled := func(l *layout) bool { return l.count((*hold).heads) > 0 }
	t.cover = best(kind("title"), func(l *layout) bool {
		return l.count(func(h *hold) bool { return h.kind == "ctrTitle" || h.kind == "subTitle" }) > 0 && titled(l)
	}, titled, func(*layout) bool { return true })
	t.text = best(func(l *layout) bool { return kind("obj", "tx")(l) && large(l) }, func(l *layout) bool { return some(1, 1)(l) && large(l) }, func(l *layout) bool { return titled(l) && large(l) && l != t.cover }, func(l *layout) bool { return kind("obj", "tx")(l) && l != t.cover && l.place((*hold).content) != nil })
	t.only = best(kind("titleOnly"), some(1, 0))
	if t.only == nil {
		t.only = t.text
	}
	if t.only == nil {
		t.only = t.cover
	}
	t.section = best(kind("secHead"))
	if t.section == nil {
		t.section = t.cover
	}
	t.bare = best(func(l *layout) bool { return l.kind == "blank" }, some(0, 0))
	if t.bare == nil {
		t.bare = t.only
	}
}

// room is where a page has space for its own.
func (t *template) room(l *layout, title *hold) Box {
	b := Box{t.w * 0.06, t.h * 0.2, t.w * 0.88, t.h * 0.66}
	if t.text != nil {
		b = t.text.place((*hold).content).Box
	}
	if title == nil { // the room for one is free as well
		if h := t.only.place((*hold).heads); h != nil {
			d := b.Y - h.Y
			if d > 0 {
				b.Y, b.H = b.Y-d, b.H+d
			}
		}
	} else if end := title.end() + 6; end > b.Y && end < b.bottom()-t.h*0.3 {
		b.Y, b.H = end, b.bottom()-end
	}
	if title != nil && title.Y > t.h*0.4 && title.Y < b.bottom() && title.end() > b.Y { // it stands below
		b.Y = t.h * 0.1
		b.H = title.Y - 12 - b.Y
	}
	// Not over the page number and what stands beside it.
	for _, h := range l.places {
		if (h.kind == "sldNum" || h.kind == "ftr" || h.kind == "dt") && h.Y > t.h*0.6 && h.Y < b.bottom() && h.X < b.right() && h.right() > b.X && h.W > 0 {
			b.H = h.Y - 6 - b.Y
		}
	}
	return b
}

func (h *hold) end() float64 { return h.Y + h.H }

func (t *template) where(sp *elem) (Box, bool) {
	x := sp.at("spPr", "xfrm")
	if x == nil {
		x = sp.at("grpSpPr", "xfrm")
	}
	if x.at("off") == nil || x.at("ext") == nil {
		return Box{}, false
	}
	return Box{x.at("off").num("x", 0) / t.unit, x.at("off").num("y", 0) / t.unit, x.at("ext").num("cx", 0) / t.unit, x.at("ext").num("cy", 0) / t.unit}, true
}

// holds reads the places of a layout. What it does not say, the master's place for the same
// thing says, and then the master's styles.
func (t *template) holds(part *elem, above []*hold, master *elem) (out []*hold) {
	of := func(kind string) string {
		switch kind {
		case "ctrTitle", "title":
			return "title"
		case "", "subTitle", "obj", "body", "tbl", "chart", "pic", "media", "dgm", "clipArt":
			return "body"
		}
		return kind
	}
	var walk func(n *elem)
	walk = func(n *elem) {
		for _, sp := range n.within() {
			if sp.name == "grpSp" {
				walk(sp)
			}
			ph := sp.at("nvSpPr", "nvPr", "ph")
			if sp.name != "sp" || ph == nil {
				continue
			}
			h := &hold{kind: ph.get("type"), idx: ph.get("idx"), scale: 1, text: strings.Join(paragraphs(sp.at("txBody")), " ")}
			for _, k := range []string{"type", "orient", "sz", "idx"} {
				if v := ph.get(k); v != "" {
					h.attr += k + `="` + esc(v) + `" `
				}
			}
			h.attr = strings.TrimSpace(h.attr)
			var up *hold
			if i := slices.IndexFunc(above, func(a *hold) bool { return of(a.kind) == of(h.kind) }); i >= 0 {
				up = above[i]
			}
			b, ok := t.where(sp)
			h.Box = b
			e := 91440 / t.unit
			h.inset = [4]float64{e, e / 2, e, e / 2}
			if up != nil {
				if !ok {
					h.Box = up.Box
				}
				h.inset, h.middle, h.bottom = up.inset, up.middle, up.bottom
			}
			in := sp.at("txBody", "bodyPr")
			for i, k := range []string{"lIns", "tIns", "rIns", "bIns"} {
				h.inset[i] = in.num(k, h.inset[i]*t.unit) / t.unit
			}
			if a := in.get("anchor"); a != "" {
				h.middle, h.bottom = a == "ctr", a == "b"
			}
			style := map[string]string{"title": "titleStyle", "body": "bodyStyle"}[of(h.kind)]
			if style == "" {
				style = "otherStyle"
			}
			for i := range 3 {
				p := para{size: 18 * 12700 / t.unit, lead: 1.2, ink: t.colours["tx1"], head: of(h.kind) == "title"}
				if up != nil && i < len(up.levels) {
					p = up.levels[i]
				} else {
					t.style(&p, master.at("txStyles", style, fmt.Sprintf("lvl%dpPr", i+1)))
				}
				t.style(&p, sp.at("txBody", "lstStyle", fmt.Sprintf("lvl%dpPr", i+1)))
				p.level = i
				h.levels = append(h.levels, p)
			}
			out = append(out, h)
		}
	}
	walk(part.at("cSld", "spTree"))
	return out
}

// style reads what is said about paragraphs into one.
func (t *template) style(p *para, n *elem) {
	if n == nil {
		return
	}
	switch n.get("algn") {
	case "l", "just":
		p.align = left
	case "ctr":
		p.align = center
	case "r":
		p.align = right
	}
	if c := n.at("lnSpc", "spcPct"); c != nil {
		p.lead = 1.2 * c.num("val", 100000) / 100000
	}
	d := n.at("defRPr")
	if v := d.num("sz", 0); v > 0 {
		p.size = v / 100 * 12700 / t.unit
	}
	if c, ok := t.colours.fill(d, Ink{}); ok && !c.none() {
		p.ink = c
	}
	if c := n.at("spcBef", "spcPts"); c != nil {
		p.gap = c.num("val", 0) / 100 * 12700 / t.unit
	} else if c := n.at("spcBef", "spcPct"); c != nil {
		p.gap = c.num("val", 0) / 100000 * p.size
	}
	if n.at("buNone") != nil {
		p.bullet = false
	} else if n.at("buChar") != nil || n.at("buAutoNum") != nil || n.at("buBlip") != nil {
		p.bullet = true
	}
	p.mark = p.ink
	if c, ok := t.colours.read(n.at("buClr"), Ink{}); ok {
		p.mark = c
	}
	if n.get("marL") != "" || n.get("indent") != "" {
		p.deep = max(0, (n.num("marL", 0)+n.num("indent", 0))/t.unit)
	}
}

func (t *template) picture(part, id string) *Picture {
	f := refs(t.files, part)[id].target
	if p, ok := t.seen[f]; ok {
		return p
	}
	var p *Picture
	if b := t.files[f]; b != nil {
		p = &Picture{}
		if p.read(b) != nil {
			p = nil
		}
	}
	t.seen[f] = p
	return p
}

// ground is the colour behind everything, or what a picture there comes to.
func (t *template) ground(n *elem, part string) (Ink, bool) {
	bg := n.at("cSld", "bg")
	if bg == nil {
		return t.colours["bg1"], false
	}
	if c, ok := t.colours.read(bg.at("bgRef"), Ink{}); ok {
		return c, true
	}
	if c, ok := t.colours.fill(bg.at("bgPr"), Ink{}); ok && !c.none() {
		return c.over(t.colours["bg1"]), true
	}
	if b := bg.at("bgPr", "blipFill", "blip"); b != nil {
		if p := t.picture(part, b.get("r:embed")); p != nil {
			s := shrink(p.img, 1, 1).RGBAAt(0, 0)
			return Ink{s.R, s.G, s.B, 1}, true
		}
	}
	return t.colours["bg1"], true
}

func (t *template) backdrop(n *elem, part string) *shape {
	if b := n.at("cSld", "bg", "bgPr", "blipFill", "blip"); b != nil {
		if p := t.picture(part, b.get("r:embed")); p != nil {
			return &shape{kind: photo, Box: Box{0, 0, t.w, t.h}, pic: p, given: true, still: true}
		}
	}
	return nil
}

// shapes reads what a layout shows of itself, as far as it is simple: areas, lines, logos.
// It is only for the preview and to know what is there; the file keeps the originals.
func (t *template) shapes(n *elem, part string, deep int) (out []shape) {
	if deep > 8 {
		return nil
	}
	for _, k := range n.within() {
		b, ok := t.where(k)
		switch k.name {
		case "grpSp":
			in := t.shapes(k, part, deep+1)
			x := k.at("grpSpPr", "xfrm")
			ext := x.at("chExt")
			if ok && ext != nil && ext.num("cx", 0) > 0 && ext.num("cy", 0) > 0 {
				ox, oy := x.at("chOff").num("x", 0)/t.unit, x.at("chOff").num("y", 0)/t.unit
				sx, sy := b.W*t.unit/ext.num("cx", 1), b.H*t.unit/ext.num("cy", 1)
				for i := range in {
					q := in[i].Box
					in[i].Box = Box{b.X + (q.X-ox)*sx, b.Y + (q.Y-oy)*sy, q.W * sx, q.H * sy}
				}
			}
			out = append(out, in...)
		case "pic":
			if p := t.picture(part, k.at("blipFill", "blip").get("r:embed")); ok && p != nil && k.at("nvPicPr", "nvPr", "ph") == nil {
				out = append(out, shape{kind: photo, Box: b, pic: p, given: true, still: true})
			}
		case "sp", "cxnSp":
			if !ok || k.at("nvSpPr", "nvPr", "ph") != nil {
				continue
			}
			s := shape{kind: rect, Box: b, given: true, still: true}
			pr := k.at("spPr")
			if c, ok := t.colours.fill(pr, Ink{}); ok {
				s.fill = c
			} else if c, ok := t.colours.read(k.at("style", "fillRef"), Ink{}); ok && k.at("style", "fillRef").get("idx") != "0" {
				s.fill = c
			}
			switch g := pr.at("prstGeom").get("prst"); g {
			case "ellipse":
				s.kind = oval
			case "rect", "line", "roundRect", "straightConnector1":
			default: // of a free form only its box is known, which would mislead
				s.fill = Ink{}
			}
			if ln := pr.at("ln"); ln != nil && pr.at("prstGeom") != nil {
				if c, ok := t.colours.fill(ln, Ink{}); ok && !c.none() {
					s.line, s.width = c, max(0.5, ln.num("w", 9525)/t.unit)
				}
			}
			if !s.fill.none() || !s.line.none() {
				out = append(out, s)
			}
		}
	}
	return out
}

// dress gives the look the colours and letters of the template.
func (k *look) dress(t *template) {
	k.base, k.w, k.h, k.pixels = t, t.w, t.h, [2]int{}
	k.ground, k.ink = t.only.ground, t.colours["tx1"]
	l, _, _ := k.ground.lch()
	k.dark = l < 0.55
	if contrast(k.ink, k.ground) < 3 { // this layout has a ground of its own
		k.ink = readable(k.ground)
	}
	k.card, k.hair, k.dim = k.ground.mix(k.ink, 0.05), k.ground.mix(k.ink, 0.16), legible(k.ink.mix(k.ground, 0.28), k.ground.mix(k.ink, 0.05), k.dark)
	var able []Ink
	for i := range 6 {
		if c, ok := t.colours[fmt.Sprintf("accent%d", i+1)]; ok && contrast(c, k.ground) >= 1.35 && !slices.ContainsFunc(able, func(o Ink) bool { return near(o, c, 14) }) {
			able = append(able, c.thin(1))
		}
	}
	if len(able) == 0 {
		able = []Ink{k.ink}
	}
	k.accent = able[0]
	for n := len(able); len(able) < 8; {
		able = append(able, able[len(able)-n].mix(k.ink, 0.35))
	}
	k.series, k.apart = able, able[1:]
	k.onAccent = readable(k.accent)
	k.loud = legible(legible(k.accent, k.ground, k.dark), k.card, k.dark)
	k.deep = k.accent.mix(Ink{0, 0, 0, 1}, 0.6)
	k.fonts = fontsNamed(t.head, t.body, t.heavy)
}

// theirs is the scheme of the template.
func (t *template) theirs() *scheme {
	s := &scheme{known: map[tint]mark{}}
	for _, n := range []string{"bg1", "tx1", "bg2", "tx2", "accent1", "accent2", "accent3", "accent4", "accent5", "accent6"} {
		if c, ok := t.colours[n]; ok {
			s.slots = append(s.slots, slot{n, c.thin(1)})
		}
	}
	return s
}

// put sets words in a place of the template, smaller only if they do not fit otherwise.
func (c *composer) put(p *page, h *hold, b Box, ps []para, title bool, name string) {
	o := *h
	o.moved = b != h.Box
	in := Box{b.X + h.inset[0], b.Y + h.inset[1], max(20, b.W-h.inset[0]-h.inset[2]), max(10, b.H-h.inset[1]-h.inset[3])}
	set := func(scale float64) []para {
		out := slices.Clone(ps)
		for i := range out {
			l := h.levels[min(out[i].level, len(h.levels)-1)]
			plain := !out[i].bullet
			runs := out[i].runs
			out[i] = l
			out[i].runs, out[i].size, out[i].gap = runs, l.size*scale, l.gap*scale
			if plain && l.bullet {
				out[i].bullet, out[i].deep = false, 0
			}
		}
		return out
	}
	now := set(1)
	for o.scale > 0.4 && c.f.height(now, in.W*0.98) > in.H {
		o.scale -= 0.05
		now = set(o.scale)
	}
	p.add(shape{kind: words, Box: in, text: now, middle: h.middle, bottom: h.bottom, title: title, hold: &o, name: name})
}

// templated makes a page of a template. Titles, texts and pictures go into its places; what
// it has no place for, such as cards and diagrams, is drawn in its colours and letters.
func (c *composer) templated(s sheetText, i, n int) (page, error) {
	k := c.k
	t := k.base
	p := page{w: k.w, h: k.h, notes: s.notes, title: s.title}
	var pics []*Picture
	var refs []pictureRef
	var rest []block
	for _, b := range s.blocks {
		if b.kind != image_ {
			rest = append(rest, b)
		} else if q := c.pics[b.pic]; q != nil {
			pics, refs = append(pics, q), append(refs, b.pic)
		}
	}
	use := func(l *layout) {
		p.on, p.ground = l, l.ground
		p.add(l.under...)
		for _, h := range l.places {
			if h.kind == "sldNum" && i > 0 || h.kind == "ftr" && h.text != "" {
				say := h.text
				if h.kind == "sldNum" {
					say = fmt.Sprint(i + 1)
				}
				c.put(&p, h, h.Box, []para{{runs: []run{{text: say}}}}, false, "Footer")
			}
		}
	}
	heading := []para{{runs: []run{{text: s.title}}}}
	little := len(rest) == 0 || len(rest) == 1 && rest[0].kind == prose && len([]rune(said(rest[0].runs))) < 220
	if s.title != "" && little && len(pics) <= 1 && (i == 0 && n > 1 || s.big || len(rest) == 0 && len(pics) == 0) {
		l := t.cover
		if i > 0 && i < n-1 {
			l = t.section
		}
		use(l)
		if h := l.place((*hold).heads); h != nil {
			c.put(&p, h, h.Box, heading, true, "Title")
		}
		if len(rest) > 0 {
			if h := l.beneath(); h != nil {
				c.put(&p, h, h.Box, []para{{runs: rest[0].runs}}, false, "Subtitle")
			} else {
				c.lost = append(c.lost, fmt.Sprintf("page %d: a line below the title, for which the template's title slide has no place", i+1))
			}
		}
		if len(pics) == 1 {
			if h := l.place(func(h *hold) bool { return h.kind == "pic" }); h != nil {
				p.add(shape{kind: photo, Box: h.Box, pic: pics[0], hold: h, name: pics[0].Title})
			} else {
				c.lost = append(c.lost, fmt.Sprintf("page %d: the picture, for which the template's title slide has no place", i+1))
			}
		}
		return p, nil
	}
	plain := len(rest) == 1 && t.text != nil && s.title != "" && (rest[0].kind == prose || rest[0].kind == list && c.form(rest[0], k.w) == points && !slices.ContainsFunc(rest[0].items, func(i item) bool { return i.key }))
	l := t.only
	switch {
	case plain:
		l = t.text
	case s.title == "":
		l = t.bare
	}
	use(l)
	title := l.place((*hold).heads)
	if s.title == "" {
		title = nil
	}
	if title != nil {
		c.put(&p, title, title.Box, heading, true, "Title")
	}
	area := t.room(l, title)
	if len(rest) == 0 {
		c.grid(&p, area, pics, refs)
		return p, nil
	}
	body := l.place((*hold).content)
	if len(pics) > 0 {
		share := 0.4
		if slices.ContainsFunc(rest, broad) {
			share = 0.28
		}
		pics = pics[:min(3, len(pics))]
		const gap = 14.0
		w, h := area.W*share, (area.H-gap*float64(len(pics)-1))/float64(len(pics))
		for j, q := range pics {
			p.add(frameOf(k, q, Box{area.right() - w, area.Y + float64(j)*(h+gap), w, h}, 0, c.next())...)
		}
		area.W -= w + 32
	}
	if plain && body != nil {
		b := body.Box
		if len(pics) > 0 {
			b.W = min(b.W, area.right()-b.X)
		}
		var ps []para
		if rest[0].kind == prose {
			ps = []para{{runs: rest[0].runs}}
		}
		for _, it := range rest[0].items {
			ps = append(ps, para{bullet: true, runs: it.all()})
			for _, kid := range it.kids {
				ps = append(ps, para{bullet: true, level: 1, runs: kid.all()})
			}
		}
		c.put(&p, body, b, ps, false, "Text")
		return p, nil
	}
	if len(rest) == 1 && rest[0].kind == quote {
		c.saying(&p, rest[0].runs, area, 40, k.ink, k.loud, k.loud)
		return p, nil
	}
	out, err := c.fill(rest, room{Box: area, narrow: len(pics) > 0})
	p.add(out...)
	return p, err
}

// fill writes what goes into a place of the template. How it looks and where it is, the
// template says; nothing of that is repeated.
func (w *slideWriter) fill(s *shape, head string) {
	h := s.hold
	if s.kind == photo {
		_, src := s.place()
		fmt.Fprintf(&w.b, `<p:pic><p:nvPicPr>%s descr="%s"/><p:cNvPicPr><a:picLocks noGrp="1" noChangeAspect="1"/></p:cNvPicPr><p:nvPr><p:ph %s/></p:nvPr></p:nvPicPr><p:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr/></p:pic>`,
			head, esc(s.pic.Title), h.attr, w.rel("image", "../media/"+w.d.image(s.pic, src)))
		return
	}
	where, fit := "", ""
	if h.moved {
		where = w.d.xfrm(Box{s.X - h.inset[0], s.Y - h.inset[1], s.W + h.inset[0] + h.inset[2], s.H + h.inset[1] + h.inset[3]})
	}
	if h.scale < 0.99 {
		fit = fmt.Sprintf(`<a:normAutofit fontScale="%d"/>`, int(math.Round(h.scale*100))*1000)
	}
	fmt.Fprintf(&w.b, `<p:sp><p:nvSpPr>%s/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph %s/></p:nvPr></p:nvSpPr><p:spPr>%s</p:spPr><p:txBody><a:bodyPr>%s</a:bodyPr><a:lstStyle/>`, head, h.attr, where, fit)
	for i := range s.text {
		p := &s.text[i]
		attr, in := "", ""
		if p.level > 0 {
			attr = fmt.Sprintf(` lvl="%d"`, p.level)
		}
		if h.levels[min(p.level, len(h.levels)-1)].bullet && !p.bullet {
			attr, in = attr+` marL="0" indent="0"`, `<a:buNone/>`
		}
		w.b.WriteString(`<a:p><a:pPr` + attr + `>` + in + `</a:pPr>`)
		for j := range p.runs {
			r := &p.runs[j]
			if h.kind == "sldNum" {
				w.b.WriteString(`<a:fld id="{B6F15528-21DE-4FAA-801E-634DDDAF4B2B}" type="slidenum"><a:rPr lang="en-US"/><a:t>` + esc(r.text) + `</a:t></a:fld>`)
				continue
			}
			a, in := "", ""
			if r.bold {
				a += ` b="1"`
			}
			if r.italic {
				a += ` i="1"`
			}
			if r.code {
				in = `<a:latin typeface="` + esc(w.d.k.fonts.Mono) + `"/>`
			}
			w.b.WriteString(w.said(r, a, in))
		}
		w.b.WriteString(`</a:p>`)
	}
	w.b.WriteString(`</p:txBody></p:sp>`)
}

var (
	slideList = regexp.MustCompile(`(?s)<p:sldIdLst\s*/>|<p:sldIdLst\b[^>]*>.*?</p:sldIdLst>`)
	shows     = regexp.MustCompile(`(?s)<p:custShowLst\b[^>]*>.*?</p:custShowLst>`)
	sections  = regexp.MustCompile(`(?s)<p:ext\b[^>]*uri="\{521415D9-36F7-43E2-AB2F-B90AF26B5E84\}"[^>]*>.*?</p:ext>`)
	noMore    = regexp.MustCompile(`(?s)<p:extLst\s*>\s*</p:extLst>`)
	afterThis = regexp.MustCompile(`(?s)</p:handoutMasterIdLst>|</p:notesMasterIdLst>|</p:sldMasterIdLst>`)
)

// intoTemplate puts the pages into the template's own file, in place of its samples.
func (d *deckWriter) intoTemplate(t *template, pages []page, title string) ([]byte, error) {
	d.on, d.unit, d.tones = t, t.unit, t.theirs()
	const main = "ppt/presentation.xml"
	// Everything stays that something else than a slide leads to.
	leave := map[string]bool{"slide": true, "viewProps": true, "extended-properties": true, "thumbnail": true, "vbaProject": true}
	known := map[string]map[string]rel{}
	keep := map[string]bool{"": true}
	var walk func(part string)
	walk = func(part string) {
		ls := refs(t.files, part)
		known[part] = ls
		for _, l := range ls {
			if !leave[l.kind] && !keep[l.target] && t.files[l.target] != nil {
				keep[l.target] = true
				walk(l.target)
			}
		}
	}
	walk("")
	if !keep[main] {
		return nil, errors.New("the template's parts are not where they belong")
	}
	for name, b := range t.files {
		of := slash.Join(slash.Dir(slash.Dir(name)), strings.TrimSuffix(slash.Base(name), ".rels"))
		if keep[name] || strings.HasSuffix(name, ".rels") && (keep[of] || name == relsOf("")) || name == "[Content_Types].xml" {
			d.files[name] = b
		}
	}
	over := ""
	part := func(name, kind string) {
		over += `<Override PartName="/` + name + `" ContentType="` + types + kind + `+xml"/>`
	}
	cut := func(name string, lose func(rel) bool, more string) { // relations go or come, the others stay word for word
		s := string(d.files[relsOf(name)])
		for id, l := range known[name] {
			if lose(l) {
				s = regexp.MustCompile(`<(?:\w+:)?Relationship\b[^>]*\bId="`+regexp.QuoteMeta(id)+`"[^>]*?(?:/>|>\s*</(?:\w+:)?Relationship>)`).ReplaceAllString(s, "")
			}
		}
		if i := strings.LastIndex(s, "</"); i >= 0 {
			s = s[:i] + more + s[i:]
		}
		d.files[relsOf(name)] = []byte(s)
	}
	pres := string(d.files[main])
	notes := linked(t.files, main, "notesMaster")
	add := ""
	link := func(id, kind, target string) {
		add += `<Relationship Id="` + id + `" Type="` + rels + kind + `" Target="` + target + `"/>`
	}
	if notes == "" && slices.ContainsFunc(pages, func(p page) bool { return p.notes != "" }) {
		notes = "ppt/notesMasters/notesMaster1.xml"
		d.notesMaster(part)
		link("rIdNotes", "notesMaster", "notesMasters/notesMaster1.xml")
		pres = strings.Replace(pres, "</p:sldMasterIdLst>", `</p:sldMasterIdLst><p:notesMasterIdLst><p:notesMasterId xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="rIdNotes"/></p:notesMasterIdLst>`, 1)
	}
	list := ""
	for i := range pages {
		d.page(&pages[i], i+1, strings.TrimPrefix(notes, "ppt/"), part)
		id := fmt.Sprintf("rIdPage%d", i+1)
		link(id, "slide", fmt.Sprintf("slides/slide%d.xml", i+1))
		list += fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 256+i, id)
	}
	list = `<p:sldIdLst xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` + list + `</p:sldIdLst>`
	pres = noMore.ReplaceAllString(sections.ReplaceAllString(shows.ReplaceAllString(slideList.ReplaceAllString(pres, ""), ""), ""), "")
	at := 0
	for _, m := range afterThis.FindAllStringIndex(pres, -1) {
		at = max(at, m[1])
	}
	d.files[main] = []byte(pres[:at] + list + pres[at:])
	gone := func(r rel) bool { return leave[r.kind] }
	cut(main, gone, add)
	cut("", gone, "")
	// What there is, by its kind. Macros do not come along.
	kinds := string(t.files["[Content_Types].xml"])
	kinds = regexp.MustCompile(`<(?:\w+:)?Override\b[^>]*\bPartName="/([^"]*)"[^>]*?(?:/>|>\s*</(?:\w+:)?Override>)`).ReplaceAllStringFunc(kinds, func(s string) string {
		name := s[strings.Index(s, `PartName="/`)+11:]
		if keep[name[:strings.Index(name, `"`)]] {
			return s
		}
		return ""
	})
	kinds = regexp.MustCompile(`application/vnd\.(?:openxmlformats-officedocument\.presentationml\.(?:template|slideshow)\.main|ms-powerpoint\.(?:presentation|template|slideshow)\.macroEnabled\.main)\+xml`).ReplaceAllString(kinds, types+"presentationml.presentation.main+xml")
	if !regexp.MustCompile(`(?i)Extension="jpg"`).MatchString(kinds) {
		over = `<Default Extension="jpg" ContentType="image/jpeg"/>` + over
	}
	i := strings.LastIndex(kinds, "</")
	if i < 0 {
		return nil, errors.New("the template does not say what its parts are")
	}
	d.files["[Content_Types].xml"] = []byte(kinds[:i] + over + kinds[i:])
	if s := string(d.files["docProps/core.xml"]); s != "" {
		d.files["docProps/core.xml"] = []byte(regexp.MustCompile(`(?s)<dc:title>.*?</dc:title>|<dc:title/>`).ReplaceAllLiteralString(s, `<dc:title>`+esc(title)+`</dc:title>`))
	}
	return pack(d.files)
}
