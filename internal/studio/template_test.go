package studio

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"image"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func partsOf(t *testing.T, b []byte) map[string]string {
	t.Helper()
	files, err := unpack(b)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for n, c := range files {
		out[n] = string(c)
	}
	return out
}

func deckOf(t *testing.T, wish string, design []byte) *Work {
	t.Helper()
	dir := t.TempDir()
	text := strings.Replace(deck, "PIC", picture(t, dir), 1) + "\n\n---\n## Plain\n- one\n  - below it\n- two\n\n---\n## Words\nOnly a few.\n![](" + picture(t, dir) + ")"
	w, err := MakeIn(context.Background(), NewFinder(dir), text, wish, ".pptx", design)
	if err != nil {
		t.Fatal(wish, err)
	}
	return w
}

var (
	placed = regexp.MustCompile(`(?s)<p:sp>(?:(?:.)*?)</p:sp>`)
	ownInk = regexp.MustCompile(`<a:srgbClr val="(\w+)"`)
)

// The design is where a template can reach it: no slide has a background of its own, or a
// place that is empty, and colours are those of the theme.
func TestDesignIsNotInTheSlides(t *testing.T) {
	for _, wish := range append(everyLook("", " dark", " light #8c2f39"), "yellow", "gray", "navy dark") {
		parts := partsOf(t, deckOf(t, wish, nil).Files[""])
		used := map[string]bool{}
		for n, c := range parts {
			if !strings.HasPrefix(n, "ppt/slides/slide") {
				continue
			}
			if strings.Contains(c, "<p:bg>") {
				t.Errorf("%q: %s has a background of its own", wish, n)
			}
			if m := ownInk.FindAllString(c, -1); len(m) > 0 {
				t.Errorf("%q: %s has fixed colours: %v", wish, n, m)
			}
			for _, s := range placed.FindAllString(c, -1) {
				if strings.Contains(s, "<p:ph ") && !strings.Contains(s, "<a:t>") {
					t.Errorf("%q: %s has an empty place", wish, n)
				}
			}
			used[linked(bytesOf(parts), n, "slideLayout")] = true
		}
		if len(used) < 3 {
			t.Errorf("%q: all slides go by %v", wish, used)
		}
	}
}

func bytesOf(m map[string]string) map[string][]byte {
	out := map[string][]byte{}
	for n, c := range m {
		out[n] = []byte(c)
	}
	return out
}

// A colour written as one of the theme's is still the colour that was meant.
func TestToneIsTheSameColour(t *testing.T) {
	for _, wish := range everyLook("", " dark", " #ffcc00") {
		k := newLook(wish, Ink{})
		s := k.ours()
		p := palette{"lt1": k.ground, "dk1": k.ink}
		if k.dark {
			p["lt1"], p["dk1"] = k.ink, k.ground
		}
		for _, x := range s.slots {
			p[x.name] = x.ink
		}
		for i := range 8 {
			for _, c := range []Ink{k.ground, k.ink, k.card, k.dim, k.hair, k.deep, k.loud, k.accent, k.onAccent, k.tone(i), k.ground.mix(k.tone(i), 0.15), k.deep.mix(k.accent, 0.4), k.accent.thin(0.3)} {
				for _, by := range []use{opaque, area, thinLine} {
					n, err := tree([]byte(`<f>` + strings.ReplaceAll(s.tone(c, by), "a:", "") + `</f>`))
					if err != nil {
						t.Fatal(err)
					}
					got, ok := p.read(n, Ink{})
					if c.A == 1 {
						got = got.over(k.ground)
					}
					if !ok || !near(got, c, 13) || got.A-c.A > 0.01 || c.A-got.A > 0.01 {
						t.Errorf("%q: %v became %v by %s", wish, c, got, s.tone(c, by))
					}
				}
			}
		}
	}
}

// company is a template as somebody else would have it: with samples, a logo that says
// whose it is, macros' leftovers and a part that nothing of ours knows.
func company(t *testing.T, wish string) []byte {
	files, err := unpack(deckOf(t, wish, nil).Files[""])
	if err != nil {
		t.Fatal(err)
	}
	set := func(name, old, new string) {
		s := string(files[name])
		if !strings.Contains(s, old) {
			t.Fatalf("%s lacks %s", name, old)
		}
		files[name] = []byte(strings.ReplaceAll(s, old, new))
	}
	set("[Content_Types].xml", "presentationml.presentation.main+xml", "presentationml.template.main+xml")
	set("[Content_Types].xml", `<Default Extension="jpg" ContentType="image/jpeg"/>`, `<Default Extension="jpeg" ContentType="image/jpeg"/><Override PartName="/customXml/item1.xml" ContentType="application/xml"/>`)
	set("ppt/_rels/presentation.xml.rels", "</Relationships>", `<Relationship Id="rId77" Type="`+rels+`customXml" Target="../customXml/item1.xml"/></Relationships>`)
	set("ppt/presentation.xml", "</p:presentation>", `<p:extLst><p:ext uri="{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"><p14:sectionLst xmlns:p14="x"><p14:section name="S"><p14:sldIdLst><p14:sldId id="256"/></p14:sldIdLst></p14:section></p14:sectionLst></p:ext></p:extLst></p:presentation>`)
	files["customXml/item1.xml"] = []byte("<label/>")
	b, err := pack(files)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTemplate(t *testing.T) {
	for _, wish := range []string{"bold #b71c1c", "glow", "editorial 960x720", "minimal"} {
		design := company(t, wish)
		theirs := partsOf(t, design)
		w := deckOf(t, "clean blue", design)
		if len(w.Missing) > 0 {
			t.Errorf("%q: %v", wish, w.Missing)
		}
		if _, _, err := image.Decode(bytes.NewReader(w.Preview)); err != nil {
			t.Error(err)
		}
		got := partsOf(t, w.Files[""])
		slides := 0
		used := map[string]bool{}
		for n, c := range got {
			if strings.HasSuffix(n, ".xml") || strings.HasSuffix(n, ".rels") {
				for d := xml.NewDecoder(strings.NewReader(c)); ; {
					if _, err := d.Token(); err == io.EOF {
						break
					} else if err != nil {
						t.Fatalf("%q: %s: %v", wish, n, err)
					}
				}
			}
			for _, l := range refs(bytesOf(got), n) {
				if l.target != "" && got[l.target] == "" {
					t.Errorf("%q: %s leads to %s, which is not there", wish, n, l.target)
				}
			}
			if !strings.HasPrefix(n, "ppt/slides/slide") {
				continue
			}
			slides++
			l := linked(bytesOf(got), n, "slideLayout")
			if theirs[l] == "" {
				t.Errorf("%q: %s goes by %s, which is not theirs", wish, n, l)
			}
			used[l] = true
			if strings.Contains(c, "<p:bg>") || ownInk.MatchString(c) {
				t.Errorf("%q: %s has a background or colours of its own: %v", wish, n, ownInk.FindAllString(c, -1))
			}
			for _, s := range placed.FindAllString(c, -1) {
				if strings.Contains(s, "<p:ph ") && (!strings.Contains(s, "<a:t>") || strings.Contains(s, "<a:solidFill>") || strings.Contains(s, " sz=")) {
					t.Errorf("%q: %s has a place that is empty, or that says again how it looks: %s", wish, n, s)
				}
			}
		}
		if slides != 11 || strings.Count(got["ppt/presentation.xml"], "<p:sldId ") != 11 || len(used) < 3 {
			t.Errorf("%q: %d slides, by %v", wish, slides, used)
		}
		for n, c := range theirs { // the design is theirs to the letter
			if (strings.HasPrefix(n, "ppt/theme/theme1") || strings.HasPrefix(n, "ppt/slideMasters/") || strings.HasPrefix(n, "ppt/slideLayouts/") || strings.HasPrefix(n, "customXml/")) && got[n] != c {
				t.Errorf("%q: %s was changed", wish, n)
			}
		}
		if p := got["ppt/presentation.xml"]; strings.Contains(p, "sectionLst") || strings.Contains(p, "extLst") {
			t.Error("the samples' sections are still there")
		}
		if c := got["[Content_Types].xml"]; strings.Contains(c, "template") || !strings.Contains(c, `Extension="jpg"`) {
			t.Error(c)
		}
	}
}

// What somebody else made can be read, and made again in another design.
func TestReadsAnyDeck(t *testing.T) {
	text, about, err := readDeck(deckOf(t, "", nil).Files[""])
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"# The heart", "How it keeps you alive", "## Plain\n\n- one\n  - below it\n- two", "Notes: pause here"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q is missing in:\n%s", s, text)
		}
	}
	if !strings.HasPrefix(about, "11 slides. Of these, 0 have a background of their own, 0 have fixed colours and 0 have an empty") {
		t.Error(about)
	}
	for name, b := range map[string][]byte{"nothing": {}, "not a zip": []byte("hello"), "another zip": func() []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		z.Create("x")
		z.Close()
		return b.Bytes()
	}()} {
		if _, _, err := readDeck(b); err == nil {
			t.Error(name, "was read")
		}
		if _, err := MakeIn(context.Background(), NewFinder(t.TempDir()), "# A", "", ".pptx", append([]byte{}, b...)); err == nil {
			t.Error(name, "was used as a template")
		}
	}
}

func TestMakeTakesATemplate(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := &Studio{Finder: NewFinder(dir), State: filepath.Join(dir, "state"), Folder: dir, Later: true}
	os.WriteFile(filepath.Join(dir, "corp.potx"), company(t, "bold green"), 0o600)
	theirs := func(name string) bool {
		b, err := os.ReadFile(filepath.Join(dir, name))
		return err == nil && partsOf(t, b)["customXml/item1.xml"] != ""
	}
	do := func(name, text, look, design string, at int) string {
		t.Helper()
		r, err := s.make(ctx, name, text, look, design, at, false)
		if err != nil {
			t.Fatal(err)
		}
		return r.Text
	}
	do("a.pptx", "# A\nb\n\n---\n## C\n- d\n- e", "", "", 0)
	if theirs("a.pptx") {
		t.Error("a template was used without being asked for")
	}
	do("a.pptx", "", "", "corp.potx", 0) // what is made already goes into it without its text
	if !theirs("a.pptx") {
		t.Error("the template was not used")
	}
	do("a.pptx", "## F\n- g", "", "", 2)
	if !theirs("a.pptx") {
		t.Error("the template was forgotten when a page changed")
	}
	do("a.pptx", "", "", "none", 0)
	if theirs("a.pptx") {
		t.Error("the template is still there")
	}
	os.WriteFile(filepath.Join(dir, "other.pptx"), deckOf(t, "", nil).Files[""], 0o600)
	if say := do("other.pptx", "", "", "", 0); !strings.Contains(say, "11 slides") || !strings.Contains(say, "## Care") {
		t.Error(say)
	}
	os.MkdirAll(filepath.Join(dir, "work"), 0o700)
	os.Rename(filepath.Join(dir, "corp.potx"), filepath.Join(dir, "work", "Corp Template_2026.potx"))
	do("b.pptx", "# A\nb", "", "corp template", 0)
	if !theirs("b.pptx") {
		t.Error("a template was not found by what one would call it")
	}
	if _, err := s.make(ctx, "c.pptx", "# A", "", "sales template", 0, false); err == nil || !strings.Contains(err.Error(), "Corp Template_2026.potx") {
		t.Error("it is not said what there is:", err)
	}
	if say := do("other.pptx", "", "", "", 0); !strings.Contains(say, "- **") {
		t.Error("cards are not read as what they are:", say)
	}
	was, _ := os.ReadFile(filepath.Join(dir, "other.pptx"))
	say := do("other.pptx", "", "", "Corp Template_2026", 0) // somebody else's, in one step
	if now, _ := os.ReadFile(filepath.Join(dir, "other.pptx")); !bytes.Equal(was, now) || !theirs("other 2.pptx") || !strings.Contains(say, "## Care") {
		t.Error("another deck was not put into the template beside it:", say)
	}
	for _, bad := range []string{"gone.potx", "a.pptx.txt"} {
		if _, err := s.make(ctx, "b.pptx", "# A", "", bad, 0, false); err == nil {
			t.Error(bad, "was used")
		}
	}
}

func TestYearsAreNoValues(t *testing.T) {
	out, err := chart(newLook("", Ink{}), "column", "Region, 2024, 2025\nEurope, 12, 15\nAsia, 9, 17", Box{0, 0, 900, 500})
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, s := range out {
		all += plain(s.text) + "|"
	}
	if !strings.Contains(all, "2024") || !strings.Contains(all, "2025") || strings.Contains(all, "Region") {
		t.Error(all)
	}
}

// However broken the text is, it is made or refused; it never brings the program down.
func TestOddTextIsNoFault(t *testing.T) {
	dir := t.TempDir()
	f := NewFinder(dir)
	design := company(t, "bold")
	pages := split(strings.ReplaceAll(deck, "PIC", picture(t, dir)) + "\n\n---\n## :zap: x\n- ! :lock: **a**: b\n- :key:\n  **c d**: e\n\n---\n### a\n- **1** b\n### ! c\n```mermaid\ncycle\na: b\nc\nd\n```\n\n---\n```mermaid\nsequenceDiagram\nparticipant A as B\nA->>C: d\nloop x\nC-->>A: y\nend\nNote over A,C: z\n```\n\n---\n```mermaid\nmindmap\n root((M))\n  A\n   B\n  C\n```\n\n---\n```mermaid\nvenn\nA: b\nC: d\nA & C: e\n```\n\n---\n1. **2019**: a\n2. **2020**: b\n3. **2021**: c")
	r := rand.New(rand.NewSource(7))
	word := regexp.MustCompile(`\s+|\w+|[^\w\s]+`)
	looks := []string{"", "bold dark", "technical", "glow lively", "1080x1350 playful", "editorial serif", "minimal"}
	for range 400 {
		ts := word.FindAllString(pages[r.Intn(len(pages))], -1)
		for range 1 + r.Intn(5) {
			i, j := r.Intn(len(ts)), r.Intn(len(ts))
			switch r.Intn(3) {
			case 0:
				ts[i] = ""
			case 1:
				ts[i], ts[j] = ts[j], ts[i]
			case 2:
				ts[i] += ts[j]
			}
		}
		text := strings.Join(ts, "")
		func() {
			defer func() {
				if e := recover(); e != nil {
					t.Errorf("%v with:\n%s", e, text)
				}
			}()
			sheets := []sheetText{read(text)}
			w := &Work{}
			for _, on := range []*template{nil, must(readTemplate(design))} {
				k := newLook(looks[r.Intn(len(looks))], Ink{})
				if on != nil {
					k.dress(on)
				}
				c := &composer{k: k, f: k.fonts}
				if !strings.Contains(text, "https:") && !strings.Contains(text, "![") {
					c.pics = w.choose(context.Background(), f, sheets)
				}
				if p, err := c.page(sheets[0], 1, 3); err == nil {
					if _, err := pptx(k, []page{p}, ""); err != nil {
						t.Error(err)
					}
				}
			}
		}()
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Whatever the design, content slides made from it as a template get its text layout and
// keep a title that can be read there.
func TestOwnDesignsAreTemplates(t *testing.T) {
	f := NewFinder(t.TempDir())
	for _, look := range []string{"bold #00695c", "editorial", "technical dark", "playful", "minimal", "glow", "clean"} {
		m, err := Make(t.Context(), f, "# Title\nname\n\n---\n## Sample\n- text\n- text", look, ".pptx")
		if err != nil {
			t.Fatal(err)
		}
		w, err := MakeIn(t.Context(), f, "# A\nb\n\n---\n## C\n- d\n- e", "", ".pptx", m.Files[""])
		if err != nil {
			t.Fatal(err)
		}
		files, _ := unpack(w.Files[""])
		if s := string(files["ppt/slides/_rels/slide2.xml.rels"]); !strings.Contains(s, "slideLayout2.xml") {
			t.Errorf("%s: %s", look, s)
		}
		if made, _ := unpack(m.Files[""]); strings.Contains(string(made["ppt/slides/slide2.xml"]), `name="Band`) {
			t.Errorf("%s: the design is in the slide", look)
		}
	}
}
