package studio

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// typeface is one font file, with the widths of its letters for size 1.
type typeface struct {
	font *sfnt.Font
	mu   sync.Mutex
	buf  sfnt.Buffer
	wide map[rune]float64 // negative: the font has no such letter
}

const em = 1000 // the size at which outlines and widths are taken

func parse(b []byte, index int) *typeface {
	if c, err := sfnt.ParseCollection(b); err == nil && index < c.NumFonts() {
		if f, err := c.Font(index); err == nil {
			return &typeface{font: f, wide: map[rune]float64{}}
		}
	}
	return nil
}

func (t *typeface) width(r rune) (float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w, ok := t.wide[r]
	if !ok {
		w = -1
		if i, err := t.font.GlyphIndex(&t.buf, r); err == nil && i != 0 {
			if a, err := t.font.GlyphAdvance(&t.buf, i, fixed.I(em), 0); err == nil {
				w = float64(a) / 64 / em
			}
		}
		t.wide[r] = w
	}
	return max(w, 0), w >= 0
}

// outline calls to for each piece of the letter's shape, for size 1 with the baseline at 0.
func (t *typeface) outline(r rune, to func(op byte, p [3]Pt)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	i, err := t.font.GlyphIndex(&t.buf, r)
	if err != nil || i == 0 {
		return
	}
	segs, err := t.font.LoadGlyph(&t.buf, i, fixed.I(em), nil)
	if err != nil {
		return
	}
	for _, s := range segs {
		var p [3]Pt
		for j, a := range s.Args {
			p[j] = Pt{float64(a.X) / 64 / em, float64(a.Y) / 64 / em}
		}
		to("MLQC"[s.Op], p)
	}
}

// file is where a font is, and what programs call it.
type file struct {
	family, path string
	index        int
}

// fonts are those one piece of work is set in. Their names go into files that others show,
// their shapes measure the text and draw the pictures.
type fonts struct {
	Head, Body, Mono string
	plain, strong    *typeface // for running text
	head             *typeface
	mono             *typeface
	heavy            bool // headings are bold
	serif            bool // and have serifs
}

var (
	fontMu   sync.Mutex
	loaded   = map[file]*typeface{}
	setIn    = map[string]*fonts{}
	standIns = map[rune]*typeface{}
)

func load(f file) *typeface {
	if t, ok := loaded[f]; ok {
		return t
	}
	var t *typeface
	if b, err := os.ReadFile(f.path); err == nil {
		t = parse(b, f.index)
	}
	loaded[f] = t
	return t
}

func theFonts(st *style, serif bool) *fonts {
	heads := st.head
	if serif {
		heads = book
	}
	return setWith(st.name+map[bool]string{true: " serif"}[serif], heads, st.body, st.heavy)
}

// fontsNamed are those that a template asks for. If this machine lacks them, others stand
// in to measure with, and the file still names the right ones.
func fontsNamed(head, body string, heavy bool) *fonts {
	f := *setWith(fmt.Sprint("of ", head, "|", body, heavy), []string{head}, []string{body}, heavy)
	if head != "" {
		f.Head = head
	}
	if body != "" {
		f.Body = body
	}
	return &f
}

func setWith(key string, heads, body []string, heavy bool) *fonts {
	fontMu.Lock()
	defer fontMu.Unlock()
	if f := setIn[key]; f != nil {
		return f
	}
	find := func(or *typeface, bold bool, families ...string) (*typeface, string) {
		for _, name := range families {
			if f, ok := findFont(name, bold); ok {
				if t := load(f); t != nil {
					return t, f.family
				}
			}
		}
		return or, families[0]
	}
	regular, bold := parse(goregular.TTF, 0), parse(gobold.TTF, 0)
	f := &fonts{heavy: heavy}
	f.plain, f.Body = find(regular, false, append(slices.Clone(body), sans...)...)
	f.strong, _ = find(bold, true, f.Body)
	or := regular
	if f.heavy {
		or = bold
	}
	f.head, f.Head = find(or, f.heavy, append(slices.Clone(heads), f.Body)...)
	f.serif = slices.Contains(book, f.Head)
	f.mono, f.Mono = find(regular, false, type_...)
	setIn[key] = f
	return f
}

// bold says whether a run is written in bold letters.
func (f *fonts) bold(p *para, r *run) bool {
	if p.head && !r.code {
		return f.heavy
	}
	return r.bold
}

func (f *fonts) of(p *para, r *run) *typeface {
	switch {
	case r.code:
		return f.mono
	case p.head:
		return f.head
	case r.bold:
		return f.strong
	}
	return f.plain
}

// letter is the font that has this one, which may be a stand-in for another script.
func letter(t *typeface, r rune) (*typeface, float64) {
	if w, ok := t.width(r); ok || r < 0x100 {
		return t, w
	}
	fontMu.Lock()
	defer fontMu.Unlock()
	s, known := standIns[r]
	if !known {
		for _, have := range standIns { // most likely it is from the same script
			if have != nil {
				if _, ok := have.width(r); ok {
					s = have
					break
				}
			}
		}
		if s == nil {
			for _, f := range fontsWith(r) {
				if c := load(f); c != nil {
					if _, ok := c.width(r); ok {
						s = c
						break
					}
				}
			}
		}
		standIns[r] = s
	}
	if s == nil {
		return t, 0.9
	}
	w, _ := s.width(r)
	return s, w
}

// piece is a stretch of one line in one style.
type piece struct {
	text string
	font *typeface
	run  *run
	x, w float64
}

type row struct {
	pieces  []piece
	w, size float64
	base    float64 // of the letters, from the top of the text
	para    *para
	first   bool // of its paragraph
}

const hang = 1.15 // how far a bullet's text is set in, in sizes

func wide(t *typeface, s string, size float64) (w float64) {
	for _, r := range s {
		_, a := letter(t, r)
		w += a
	}
	return w * size
}

// lay breaks paragraphs into lines no wider than width, and says how high they are.
func (f *fonts) lay(ps []para, width float64) (rows []row, height float64) {
	y := 0.0
	for i := range ps {
		p := &ps[i]
		lead := p.lead
		if lead == 0 {
			lead = 1.35
		}
		if i > 0 {
			y += p.gap
		}
		in := p.deep
		if p.bullet {
			in += hang * p.size
		}
		cur := row{size: p.size, para: p, first: true}
		x := 0.0
		flush := func() {
			for n := len(cur.pieces); n > 0; n = len(cur.pieces) { // spaces at the end do not count
				l := &cur.pieces[n-1]
				t := strings.TrimRight(l.text, " ")
				if t == l.text {
					break
				}
				l.w -= wide(l.font, l.text[len(t):], p.size)
				if l.text = t; t != "" {
					break
				}
				cur.pieces = cur.pieces[:n-1]
			}
			cur.w = 0
			if n := len(cur.pieces); n > 0 {
				cur.w = cur.pieces[n-1].x + cur.pieces[n-1].w
			}
			cur.base = y + p.size*(lead/2+0.36)
			rows = append(rows, cur)
			y += p.size * lead
			cur, x = row{size: p.size, para: p}, 0
		}
		for j := range p.runs {
			r := &p.runs[j]
			t := f.of(p, r)
			for _, w := range chunks(r.text) {
				if w == "\n" {
					flush()
					continue
				}
				bare := strings.TrimRight(w, " ")
				if a := wide(t, bare, p.size); x > 0 && x+a > width-in {
					flush()
				}
				for bare != "" && wide(t, bare, p.size) > width-in && len([]rune(bare)) > 1 { // longer than a line
					q := []rune(w)
					n := len(q)
					for n > 1 && wide(t, string(q[:n]), p.size) > width-in {
						n--
					}
					cur.pieces = append(cur.pieces, piece{string(q[:n]), t, r, in + x, wide(t, string(q[:n]), p.size)})
					flush()
					w = string(q[n:])
					bare = strings.TrimRight(w, " ")
				}
				if w == "" || x == 0 && bare == "" {
					continue
				}
				a := wide(t, w, p.size)
				if n := len(cur.pieces); n > 0 && cur.pieces[n-1].run == r {
					cur.pieces[n-1].text += w
					cur.pieces[n-1].w += a
				} else {
					cur.pieces = append(cur.pieces, piece{w, t, r, in + x, a})
				}
				x += a
			}
		}
		flush()
	}
	return rows, y
}

// chunks splits text where a line may end: after spaces, and between the characters of
// scripts that do not use them. A line break stands alone.
func chunks(s string) (out []string) {
	start, last := 0, rune(0)
	cut := func(i int) {
		if i > start {
			out = append(out, s[start:i])
			start = i
		}
	}
	for i, r := range s {
		switch {
		case r == '\n':
			cut(i)
			out = append(out, "\n")
			start = i + 1
		case last == ' ' && r != ' ', dense(r) && !unicode.IsPunct(r), dense(last) && !unicode.IsPunct(r):
			cut(i)
		}
		last = r
	}
	cut(len(s))
	return out
}

func dense(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai)
}

// widest is the length of the longest line if none is broken.
func (f *fonts) widest(ps []para) (w float64) {
	rows, _ := f.lay(ps, 1e9)
	for _, r := range rows {
		w = max(w, r.w)
	}
	return w
}

func (f *fonts) height(ps []para, width float64) float64 { _, h := f.lay(ps, width); return h }

func plain(ps []para) string {
	var s []string
	for _, p := range ps {
		t := ""
		for _, r := range p.runs {
			t += r.text
		}
		s = append(s, t)
	}
	return strings.Join(s, "\n")
}
