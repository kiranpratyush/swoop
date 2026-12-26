package studio

import (
	"regexp"
	"strconv"
	"strings"
)

// sheetText is one page as it was written.
type sheetText struct {
	title  string
	big    bool // a heading of the first level
	blocks []block
	notes  string
}

type blockKind int

const (
	prose blockKind = iota
	list
	quote
	table
	code
	graph
	plot
	image_
)

type block struct {
	kind    blockKind
	runs    []run // prose, quote
	items   []item
	ordered bool
	cells   [][][]run
	source  string // code, graph, plot
	lang    string // of code, and what a plot should be
	pic     pictureRef
}

type item struct {
	lead []run // what it starts with in bold
	runs []run
	kids []item
}

// pictureRef is a picture as the text names it: by what to look for, by id, file or address.
type pictureRef struct{ want, src, caption string }

var (
	isRule    = regexp.MustCompile(`^\s*(-{3,}|\*{3,}|_{3,})\s*$`)
	isHeading = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*$`)
	isItem    = regexp.MustCompile(`^(\s*)([-*+•]|\d{1,3}[.)])\s+(.*)$`)
	isPicture = regexp.MustCompile(`!\[([^\]]*)\](?:\(\s*<?([^)">]*?)>?\s*(?:"([^"]*)")?\s*\))?`)
	isDivider = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
	isNotes   = regexp.MustCompile(`(?i)^(speaker )?notes?:\s*(.*)$`)
	fence     = regexp.MustCompile("^\\s*(```+|~~~+)\\s*(.*)$")
)

// split cuts the text into pages: at rules, and at headings of the first two levels, since
// a page has one title.
func split(text string) (pages []string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var cur []string
	flush := func() {
		if s := strings.Trim(strings.Join(cur, "\n"), "\n"); strings.TrimSpace(s) != "" {
			pages = append(pages, s)
		}
		cur = nil
	}
	closing, titled := "", false
	for _, l := range strings.Split(text, "\n") {
		if m := fence.FindStringSubmatch(l); m != nil {
			if closing == "" {
				closing = m[1]
			} else if strings.HasPrefix(m[1], closing) && m[2] == "" {
				closing = ""
			}
		} else if closing == "" {
			if isRule.MatchString(l) {
				flush()
				titled = false
				continue
			}
			if m := isHeading.FindStringSubmatch(l); m != nil && len(m[1]) <= 2 {
				if titled && len(strings.TrimSpace(strings.Join(cur, ""))) > 0 {
					flush()
				}
				titled = true
			}
		}
		cur = append(cur, l)
	}
	flush()
	return pages
}

func read(text string) (p sheetText) {
	ls := strings.Split(text, "\n")
	var open *block // prose or quote that goes on
	add := func(b block) *block {
		p.blocks = append(p.blocks, b)
		return &p.blocks[len(p.blocks)-1]
	}
	pictures := func(s string) string {
		for _, m := range isPicture.FindAllStringSubmatch(s, -1) {
			add(block{kind: image_, pic: pictureRef{want: strings.TrimSpace(m[1]), src: strings.TrimSpace(m[2]), caption: m[3]}})
		}
		return strings.TrimSpace(isPicture.ReplaceAllString(s, ""))
	}
	inNotes := false
	for i := 0; i < len(ls); i++ {
		l := ls[i]
		if m := fence.FindStringSubmatch(l); m != nil {
			open = nil
			var in []string
			for i++; i < len(ls); i++ {
				if e := fence.FindStringSubmatch(ls[i]); e != nil && e[2] == "" {
					break
				}
				in = append(in, ls[i])
			}
			src := strings.Join(in, "\n")
			lang, rest, _ := strings.Cut(strings.TrimSpace(m[2]), " ")
			switch strings.ToLower(lang) {
			case "mermaid", "diagram", "flowchart", "graph":
				add(block{kind: graph, source: src})
			case "chart":
				add(block{kind: plot, source: src, lang: strings.ToLower(strings.TrimSpace(rest))})
			default:
				add(block{kind: code, source: src, lang: lang})
			}
			continue
		}
		t := strings.TrimSpace(l)
		if m := isNotes.FindStringSubmatch(t); m != nil {
			p.notes, inNotes, open = m[2], true, nil
			continue
		}
		if inNotes {
			if t != "" && !isHeading.MatchString(t) && !isPicture.MatchString(t) {
				p.notes += "\n" + t
				continue
			}
			inNotes = false
		}
		if t == "" {
			open = nil
			continue
		}
		if m := isHeading.FindStringSubmatch(t); m != nil {
			open = nil
			h := pictures(m[2])
			if p.title == "" {
				p.title, p.big = bare(h), len(m[1]) == 1
			} else if h != "" {
				add(block{kind: prose, runs: strong(inline(h))})
			}
			continue
		}
		if strings.Contains(t, "|") && i+1 < len(ls) && strings.Contains(ls[i+1], "-") && isDivider.MatchString(ls[i+1]) {
			open = nil
			b := block{kind: table, cells: [][][]run{cells(t)}}
			for i += 2; i < len(ls) && strings.Contains(ls[i], "|"); i++ {
				b.cells = append(b.cells, cells(strings.TrimSpace(ls[i])))
			}
			i--
			add(b)
			continue
		}
		if m := isItem.FindStringSubmatch(l); m != nil {
			open = nil
			body := pictures(m[3])
			if body == "" {
				continue
			}
			it := newItem(body)
			ordered := m[2][0] >= '0' && m[2][0] <= '9'
			n := len(p.blocks)
			for n > 0 && p.blocks[n-1].kind == image_ { // a picture between items does not end the list
				n--
			}
			deep := len(strings.ReplaceAll(m[1], "\t", "  ")) >= 2
			if n > 0 && p.blocks[n-1].kind == list && (deep || p.blocks[n-1].ordered == ordered) {
				b := &p.blocks[n-1]
				if deep {
					last := &b.items[len(b.items)-1]
					last.kids = append(last.kids, it)
				} else {
					b.items = append(b.items, it)
				}
			} else {
				add(block{kind: list, ordered: ordered, items: []item{it}})
			}
			continue
		}
		if strings.HasPrefix(t, ">") {
			t = strings.TrimSpace(strings.TrimLeft(t, "> "))
			if open == nil || open.kind != quote {
				open = add(block{kind: quote})
			} else {
				open.runs = append(open.runs, run{text: "\n"})
			}
			open.runs = append(open.runs, inline(t)...)
			continue
		}
		if t = pictures(l); t == "" {
			open = nil
			continue
		}
		if n := len(p.blocks); n > 0 && p.blocks[n-1].kind == list && strings.HasPrefix(l, "  ") { // the rest of an item
			its := p.blocks[n-1].items
			its[len(its)-1].runs = append(its[len(its)-1].runs, inline(" "+t)...)
			continue
		}
		if open == nil || open.kind != prose {
			open = add(block{kind: prose})
		} else {
			open.runs = append(open.runs, run{text: " "})
		}
		open.runs = append(open.runs, inline(t)...)
	}
	return p
}

func newItem(s string) item {
	rs := inline(s)
	if len(rs) == 0 || !rs[0].bold {
		return item{runs: rs}
	}
	it := item{lead: []run{rs[0]}, runs: rs[1:]}
	it.lead[0].text = strings.TrimRight(it.lead[0].text, ": ")
	if len(it.runs) > 0 {
		r := it.runs[0]
		r.text = strings.TrimLeft(r.text, " ")
		for _, s := range []string{":", "—", "–", "- "} {
			r.text = strings.TrimLeft(strings.TrimPrefix(r.text, s), " ")
		}
		it.runs = append([]run{r}, it.runs[1:]...)
		if r.text == "" {
			it.runs = it.runs[1:]
		}
	}
	return it
}

func cells(l string) (out [][]run) {
	l = strings.TrimSuffix(strings.TrimPrefix(l, "|"), "|")
	for _, c := range strings.Split(strings.ReplaceAll(l, `\|`, "\x00"), "|") {
		out = append(out, inline(strings.TrimSpace(strings.ReplaceAll(c, "\x00", "|"))))
	}
	return out
}

var spans = regexp.MustCompile("\\*\\*(.+?)\\*\\*|__(.+?)__|`([^`]+)`|\\[([^\\]]+)\\]\\((https?://[^)\\s]+)\\)|\\*([^*\\s][^*]*?)\\*|<br\\s*/?>")

func inline(s string) (out []run) {
	add := func(r run) {
		if r.text != "" {
			out = append(out, r)
		}
	}
	at := 0
	for _, m := range spans.FindAllStringSubmatchIndex(s, -1) {
		add(run{text: s[at:m[0]]})
		at = m[1]
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		switch {
		case g(1) != "":
			add(run{text: bare(g(1)), bold: true})
		case g(2) != "":
			add(run{text: bare(g(2)), bold: true})
		case g(3) != "":
			add(run{text: g(3), code: true})
		case g(4) != "":
			add(run{text: bare(g(4)), link: g(5)})
		case g(6) != "":
			add(run{text: g(6), italic: true})
		default:
			add(run{text: "\n"})
		}
	}
	add(run{text: s[at:]})
	return out
}

func bare(s string) string { return said(inline(s)) }

func said(rs []run) string {
	s := ""
	for _, r := range rs {
		s += r.text
	}
	return s
}

func strong(rs []run) []run {
	for i := range rs {
		rs[i].bold = true
	}
	return rs
}

// number reads 1,234.5, 12%, $4.2M and the like. Letters count only as a unit.
var isNumber = regexp.MustCompile(`^[^\d\-+.]{0,3}([-+−]?[\d,  ]*\.?\d+)(?:(\s?[KMB]|\s?bn|[kmb])(?:[^\p{L}]\S{0,3})?|\s*\S{0,4})$`)

func number(s string) (float64, bool) {
	m := isNumber.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.NewReplacer(",", "", " ", "", " ", "", "−", "-").Replace(m[1]), 64)
	switch strings.TrimSpace(m[2]) {
	case "k", "K":
		v *= 1e3
	case "m", "M":
		v *= 1e6
	case "b", "B", "bn":
		v *= 1e9
	}
	return v, err == nil
}
