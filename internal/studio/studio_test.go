package studio

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const deck = `# The heart
How it keeps you alive

---
## In numbers
- **100,000** beats a day
- **7,500 L** pumped daily
- **60-100** beats a minute

---
## Care
- **Move**: walk half an hour a day.
- **Sleep**: seven hours or more.
- **Eat**: more greens, less salt.

![](PIC)

Notes: pause here

---
## One beat
1. **Signal** The node fires.
2. **Atria** contract.
3. **Ventricles** squeeze.

---
## Flow
` + "```mermaid\nflowchart LR\n  B([Body]) -->|low oxygen| R[Right side] --> L{Lungs} --> F[Left side] --> B\n```" + `

---
## Causes
` + "```chart bar\nHeart disease, 9.0M\nStroke, 6.2M\n```" + `
Most of it can be prevented with movement, food and not smoking at all.

---
| | Arteries | Veins |
|---|---|---|
| Pressure | 120 | 8 |

---
> It has its reasons.
> — Pascal

---
# Thank you`

func picture(t *testing.T, dir string) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			c := color.RGBA{30, 60, 110, 255}
			if math.Hypot(float64(x-200), float64(y-150)) < 90 {
				c = color.RGBA{230, 90, 70, 255}
			}
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	f := filepath.Join(dir, "sun.png")
	if err := os.WriteFile(f, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(f)
}

// Every part of the file can be read, every part it refers to is there, and what was asked
// for is on the slides as text.
func TestDeck(t *testing.T) {
	dir := t.TempDir()
	text := strings.Replace(deck, "PIC", picture(t, dir), 1)
	for _, wish := range []string{"", "dark teal lively", "#ffee00 serif still", "1080x1350"} {
		w, err := Make(context.Background(), NewFinder(dir), text, wish, ".pptx")
		if err != nil {
			t.Fatal(wish, err)
		}
		if w.Pages != 9 || len(w.Missing) > 0 {
			t.Errorf("%q: %d pages, missing %v", wish, w.Pages, w.Missing)
		}
		if _, _, err := image.Decode(bytes.NewReader(w.Preview)); err != nil {
			t.Error("preview:", err)
		}
		b := w.Files[""]
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		parts := map[string]string{}
		for _, f := range z.File {
			r, _ := f.Open()
			c, _ := io.ReadAll(r)
			parts[f.Name] = string(c)
		}
		target := regexp.MustCompile(`Target="([^"]+)"`)
		id := regexp.MustCompile(` id="(\d+)" name=`)
		for n, c := range parts {
			if !strings.HasSuffix(n, ".xml") && !strings.HasSuffix(n, ".rels") {
				continue
			}
			for d := xml.NewDecoder(strings.NewReader(c)); ; {
				if _, err := d.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Fatalf("%q: %s: %v", wish, n, err)
				}
			}
			if strings.HasSuffix(n, ".rels") {
				for _, m := range target.FindAllStringSubmatch(c, -1) {
					if p := filepath.ToSlash(filepath.Join(filepath.Dir(filepath.Dir(n)), m[1])); parts[p] == "" {
						t.Errorf("%s leads to %s, which is not there", n, p)
					}
				}
			}
			seen := map[string]bool{}
			for _, m := range id.FindAllStringSubmatch(c, -1) {
				if seen[m[1]] {
					t.Errorf("%s: two shapes have the number %s", n, m[1])
				}
				seen[m[1]] = true
			}
			for _, m := range regexp.MustCompile(`spid="(\d+)"`).FindAllStringSubmatch(c, -1) {
				if !seen[m[1]] {
					t.Errorf("%s: moves %s, which is not there", n, m[1])
				}
			}
		}
		if s := parts["ppt/slides/slide3.xml"]; !strings.Contains(s, "walk half an hour") || !strings.Contains(s, "<p:pic>") {
			t.Error("slide 3 lacks its text or its picture")
		}
		if !strings.Contains(parts["ppt/notesSlides/notesSlide3.xml"], "pause here") {
			t.Error("the notes are gone")
		}
		if got := strings.Contains(parts["ppt/slides/slide2.xml"], "<p:timing>"); got != strings.Contains(wish, "lively") {
			t.Errorf("%q: animated: %v", wish, got)
		}
	}
}

// Whatever is on a page stays on it, and no text is too small to be read.
func TestNothingRunsOff(t *testing.T) {
	long := strings.Repeat("many words that say a lot about it ", 6)
	for name, s := range map[string]string{
		"cards":  "## " + long[:80] + "\n- **One**: " + long + "\n- **Two**: " + long + "\n- **Three**: " + long + "\n- **Four**: " + long + "\n- **Five**: " + long + "\n- **Six**: " + long,
		"points": "## Points\n- " + long + "\n- " + long + "\n- " + long + "\n- " + long + "\n- " + long,
		"steps":  "## Steps\n1. **A**: " + long[:120] + "\n2. **B**: " + long[:120] + "\n3. **C**: " + long[:120],
		"table":  "## Table\n|Name|What it is|Why|\n|--|--|--|\n|" + long + "|" + long + "|" + long + "|\n|a|b|c|",
		"word":   "# Donaudampfschifffahrtselektrizitätenhauptbetriebswerkbauunterbeamtengesellschaft",
		"both":   "## Both\nSome words on what it shows, enough to stand beside it.\n```chart column\nA,1\nB,2\n```",
		"tall":   "## Tall\n```mermaid\nflowchart TD\nA-->B-->C-->D-->E-->F-->G-->H\nA-->D\nC-->H\n```",
		"grid":   "## Grid\n```mermaid\nflowchart LR\nsubgraph One\nA-->B\nend\nsubgraph Two\nC-->D[(Store)]\nend\nA-->|x|C\nB-->D\nE-->A\n```",
	} {
		for _, wish := range []string{"", "1080x1350"} {
			k := newLook(wish, Ink{})
			c := &composer{k: k, f: k.fonts}
			p, err := c.page(read(s), 1, 3)
			if err != nil {
				t.Error(name, err)
				continue
			}
			for _, x := range p.shapes {
				b := x.Box
				if x.kind == path {
					b = bounds(x.segs)
				}
				if x.kind != oval && (b.X < -1 || b.Y < -1 || b.right() > p.w+1 || b.bottom() > p.h+1) {
					t.Errorf("%s %q: %s is at %v of %vx%v", name, wish, x.name, b, p.w, p.h)
				}
				if len(x.text) == 0 {
					continue
				}
				if h := k.fonts.height(x.text, x.W); h > x.H+2 && x.name != "Label" {
					t.Errorf("%s %q: %s needs %.0f and has %.0f", name, wish, x.name, h, x.H)
				}
				for _, q := range x.text {
					if q.size < 9 {
						t.Errorf("%s %q: %q is %.1f high", name, wish, plain(x.text), q.size)
					}
				}
			}
		}
	}
}

func TestGroupsDoNotOverlap(t *testing.T) {
	src := "flowchart TD\nU((User))-->LB\nsubgraph Services\nLB-->W1&W2\nW1&W2-->API\nAPI-->Q-.->WK\nend\nsubgraph Data\nAPI-->DB[(Pg)]\nAPI-->R[(Redis)]\nWK-->DB\nend\nAPI-->D{Hit?}\nD-->|yes|R\nD-->|no|DB\n"
	for _, wide := range []float64{0.4, 1, 2} {
		d, err := diagram(newLook("", Ink{}), src, wide)
		if err != nil {
			t.Fatal(err)
		}
		var groups, nodes []shape
		for _, s := range d.shapes {
			switch {
			case s.name == "Group":
				groups = append(groups, s)
			case s.kind == rect && s.line != (Ink{}) && s.name != "Label":
				nodes = append(nodes, s)
			}
		}
		meet := func(a, b Box) bool {
			return a.X < b.right()-1 && b.X < a.right()-1 && a.Y < b.bottom()-1 && b.Y < a.bottom()-1
		}
		if len(groups) != 2 || meet(groups[0].Box, groups[1].Box) {
			t.Errorf("groups: %+v", groups)
		}
		for i, a := range nodes {
			for _, b := range nodes[i+1:] {
				if meet(a.Box, b.Box) {
					t.Errorf("%s lies on %s", a.name, b.name)
				}
			}
		}
	}
}

func TestDiagramsThatCannotBeRead(t *testing.T) {
	k := newLook("", Ink{})
	for _, s := range []string{"", "pie\n a:3", "flowchart LR", "flowchart LR\nA -> B", "sequenceDiagram\nparticipant A", "flowchart LR\n[]-->("} {
		if _, err := diagram(k, s, 1); err == nil {
			t.Errorf("%q was drawn", s)
		}
	}
}

func TestLooksCanBeRead(t *testing.T) {
	for _, c := range []string{"", "yellow", "#ffffff", "#000000", "navy", "red", "lime", "gray", "hotpink"} {
		for _, d := range []string{"light", "dark"} {
			k := newLook(c+" "+d, Ink{})
			for what, r := range map[string]float64{"text": contrast(k.ink, k.ground) / 7, "small text": contrast(k.dim, k.card) / 4.5, "accent": contrast(k.loud, k.card) / 4.4, "on accent": contrast(k.onAccent, k.accent) / 3.3} {
				if r < 1 {
					t.Errorf("%s %s: %s has %.2f of the contrast it needs", c, d, what, r)
				}
			}
		}
	}
}

func TestSplit(t *testing.T) {
	for s, want := range map[string]int{
		"# A\nx\n## B\ny\n## C":                     3,
		"# A\n\n---\n\n## B\n\n---\n":               2,
		"---\n# A\n```mermaid\na\n---\nb\n```\nend": 1,
		"| a | b |\n|---|---|\n| 1 | 2 |":           1,
		"":                                          0,
	} {
		if got := len(split(s)); got != want {
			t.Errorf("%q has %d pages, want %d", s, got, want)
		}
	}
}

func TestNumbers(t *testing.T) {
	for s, want := range map[string]float64{"1,234.5": 1234.5, "12%": 12, "$4.2M": 4.2e6, "9.0M": 9e6, "-3": -3, "7 500": 7500, "3 km": 3} {
		if v, ok := number(s); !ok || v != want {
			t.Errorf("%q is %v", s, v)
		}
	}
	for _, s := range []string{"Europe", "Q1 2024 report", ""} {
		if v, ok := number(s); ok {
			t.Errorf("%q is %v", s, v)
		}
	}
	if c := columns("North America,1,234,567"); len(c) != 2 || c[1] != "1,234,567" {
		t.Errorf("%q", c)
	}
	if c := columns("Q1, 120, 180, 150"); len(c) != 4 {
		t.Errorf("%q", c)
	}
}

func TestStrokes(t *testing.T) {
	ls, err := Strokes(`<svg viewBox="0 0 100 100"><g transform="translate(10 0)"><line x1="0" y1="50" x2="80" y2="50"/></g><rect x="20" y="20" width="60" height="60" fill="red"/></svg>`, 200, 400)
	if err != nil {
		t.Fatal(err)
	}
	flat, hatch := false, 0
	for _, l := range ls {
		for _, p := range l {
			if p.X < 0 || p.X > 200 || p.Y < 100 || p.Y > 300 { // square, in the middle
				t.Errorf("%v is outside", p)
			}
		}
		a, b := l[0], l[len(l)-1]
		flat = flat || len(l) == 2 && a.Y == 200 && math.Abs(a.X-b.X) == 160
		hatch = max(hatch, len(l))
	}
	if !flat || hatch < 30 {
		t.Errorf("line %v, hatch of %d points", flat, hatch)
	}
	for _, s := range []string{"", "hello", "<svg></svg>", `<path d="M 1"/>`, `<path d="L5 5"/>`} {
		if _, err := Strokes(s, 100, 100); err == nil {
			t.Errorf("%q was drawn", s)
		}
	}
	p, err := NewFinder(t.TempDir()).Open(picture(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	long := 0.0
	for _, l := range p.Trace(400, 300, 1e10) {
		for i, q := range l {
			if d := math.Hypot(q.X-200, q.Y-150); d < 84 || d > 96 {
				t.Errorf("%v is not on the edge of the circle", q)
			}
			if i > 0 {
				long += dist(l[i-1], q)
			}
		}
	}
	if long < 500 {
		t.Errorf("only %.0f of the circle was found", long)
	}
}

// What someone else wrote or changed is never replaced; what is mine can be changed.
func TestFiles(t *testing.T) {
	dir := t.TempDir()
	shown := ""
	s := &Studio{Finder: NewFinder(dir), State: filepath.Join(dir, "state"), Folder: dir, Show: func(_ context.Context, f string) error { shown = filepath.Base(f); return nil }}
	do := func(name string, in map[string]any) (string, error) {
		b, _ := json.Marshal(in)
		for _, x := range s.Tools() {
			if x.Name() == name {
				r, err := x.Do(context.Background(), b)
				return r.Text, err
			}
		}
		return "", errors.New("no such tool")
	}
	must := func(want string, in map[string]any) string {
		t.Helper()
		r, err := do("make", in)
		s.Finish(context.Background())
		if err != nil || shown != want {
			t.Fatalf("%v: shown %q, want %q", err, shown, want)
		}
		return r
	}
	must("a.pptx", map[string]any{"file": "a", "text": "# One\n\n---\n## Two\n- x"})
	must("a.pptx", map[string]any{"file": "a.pptx", "page": 2, "text": "## Zwei\n- y"})
	must("a.pptx", map[string]any{"file": "a.pptx", "page": 3, "text": "## Three"})
	must("a.pptx", map[string]any{"file": "a.pptx", "look": "dark"})
	must("a.pptx", map[string]any{"file": "a.pptx", "page": 1, "text": ""})
	r, err := do("make", map[string]any{"file": "a.pptx"})
	if err != nil || !strings.Contains(r, "Zwei") || !strings.Contains(r, "Three") || strings.Contains(r, "Two") || strings.Contains(r, "One") || !strings.Contains(r, "dark") {
		t.Errorf("it says %q, %v", r, err)
	}
	f := filepath.Join(dir, "a.pptx")
	os.WriteFile(f, []byte("changed by hand"), 0o600)
	if r := must("a 2.pptx", map[string]any{"file": "a.pptx", "look": "red"}); !strings.Contains(r, "changed since") {
		t.Error(r)
	}
	if b, _ := os.ReadFile(f); string(b) != "changed by hand" {
		t.Error("the user's own work is gone")
	}
	// A program that has it open keeps it; the work goes on in the new one.
	os.WriteFile(filepath.Join(dir, ".~lock.b.pptx#"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "b.pptx"), []byte("x"), 0o600)
	b, _ := json.Marshal(made{Text: "# One\n\n---\n\n## Two\n- x", Sum: sum([]byte("x"))})
	os.WriteFile(s.record(filepath.Join(dir, "b.pptx")), b, 0o600)
	must("b 2.pptx", map[string]any{"file": "b.pptx", "page": 1, "text": "# Eins"})
	must("b 2.pptx", map[string]any{"file": "b.pptx", "page": 2, "text": "## Zwei\n- y"})
	if r, _ := do("make", map[string]any{"file": "b.pptx"}); !strings.Contains(r, "Eins") || !strings.Contains(r, "Zwei") {
		t.Errorf("not all changes are in the newest: %q", r)
	}
	shown = ""
	do("make", map[string]any{"file": "c.png", "text": "```mermaid\nflowchart LR\nA-->B\n```", "open": true})
	if shown != "c.png" {
		t.Error("not opened at once")
	}
	if r, _ := do("make", map[string]any{"file": "c.png"}); !strings.Contains(r, "A-->B") {
		t.Errorf("the text of a diagram is lost: %q", r)
	}
	if _, err := do("make", map[string]any{"file": "other.pptx", "page": 2, "text": "x"}); err == nil {
		t.Error("changed what it never made")
	}
	must("p 1.png", map[string]any{"file": "p.png", "text": "## A\nx\n\n---\n## B\ny"})
}

// SWOOP_WEB=1 looks for pictures on the real sites.
func TestFind(t *testing.T) {
	if os.Getenv("SWOOP_WEB") == "" {
		t.Skip("SWOOP_WEB not set")
	}
	for _, q := range []string{"sunflower field", "human heart anatomy", "Eiffel Tower at night"} {
		ps, err := NewFinder(t.TempDir()).Search(context.Background(), q, 6, false)
		if err != nil || len(ps) < 4 {
			t.Error(q, len(ps), err)
		}
		for _, p := range ps {
			t.Log(q, "|", p.Title, "|", p.By)
		}
	}
}

// SWOOP_LOOK="text.md|look|out.pptx;..." makes them, with a preview beside each.
func TestLook(t *testing.T) {
	for _, a := range strings.Split(os.Getenv("SWOOP_LOOK"), ";") {
		p := strings.Split(a, "|")
		if len(p) != 3 {
			continue
		}
		b, _ := os.ReadFile(p[0])
		w, err := Make(context.Background(), NewFinder(filepath.Join(filepath.Dir(p[0]), "cache")), string(b), p[1], Ext(p[2]))
		if err != nil {
			t.Error(p[0], err)
			continue
		}
		t.Log(w.Pictures, w.Missing)
		e := filepath.Ext(p[2])
		for n, b := range w.Files {
			os.WriteFile(strings.TrimSuffix(p[2], e)+n+e, b, 0o644)
		}
		os.WriteFile(p[2]+".jpg", w.Preview, 0o644)
	}
}
