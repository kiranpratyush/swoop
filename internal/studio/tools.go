package studio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"swoop/internal/tool"
)

// Studio is the tools for making things to look at. They work on any system and with any
// program: what is made is a file, shown by whichever program the user has for it.
type Studio struct {
	Finder *Finder
	State  string   // where the text of what was made is kept, so that it can be changed
	Folder string   // where files go whose folder is not said
	Around []string // where else the user may have presentations
	// Later says that Finish will be called once the work is done.
	Later bool
	// Show opens a file in the user's program for it.
	Show func(ctx context.Context, file string) error
	// OnPage gives the pictures of the web page in front, if there is one.
	OnPage func(ctx context.Context) ([]Shot, error)

	made []string // what is still to be shown
}

// Finish shows what was made. It waits for the end of the work, since programs lock what
// they have open, and it could not be changed any more.
func (s *Studio) Finish(ctx context.Context) {
	for _, f := range s.made {
		s.Show(ctx, f)
	}
	s.made = nil
}

// Shot is a picture as a web page shows it.
type Shot struct {
	Data        []byte
	Title, From string
}

// made is what is remembered of a piece of work.
type made struct {
	Text, Look, Sum string
	Template        string // whose design it has
	Now             string // where it went on, if it could not stay in the same file
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (s *Studio) record(file string) string {
	return filepath.Join(s.State, sum([]byte(file))[:16]+".json")
}

func (s *Studio) recall(file string) (m made, ok bool) {
	b, err := os.ReadFile(s.record(file))
	return m, err == nil && json.Unmarshal(b, &m) == nil
}

func (s *Studio) remember(file string, m made) error {
	b, _ := json.Marshal(m)
	os.MkdirAll(s.State, 0o700)
	return os.WriteFile(s.record(file), b, 0o600)
}

func (s *Studio) show(ctx context.Context, file string, now bool) error {
	s.made = slices.DeleteFunc(s.made, func(f string) bool { return f == file })
	if !now {
		s.made = append(s.made, file)
		return nil
	}
	return s.Show(ctx, file)
}

const makeHint = `
- make turns text into a finished, well designed file in one call: a presentation (.pptx, editable in PowerPoint and the like), or a diagram, chart or poster (.png, .svg). Layout, colours, fonts, animations and pictures are taken care of, and you see the result. Use it for such things rather than clicking them together or writing scripts; look up facts first if you need them.
  text is Markdown, with --- between slides. The first slide is "# Title" and one line; others have a "## Title" and one idea each, and what you write decides the layout: points as "- **Term**: a short sentence" (2 to 6), steps as "1. **Step**: ...", figures as "- **85%** what it is" (a single one becomes huge), dates as "- **2019**: ..." (a timeline), two or three "### Heading" with a few points under each (side by side, for comparing), a table, a true quotation as "> words" with "> — who", a diagram as ` + "```mermaid" + `, or numbers as ` + "```chart" + ` with column, bar, line, area or donut behind it and lines of "name, number" (several series: first a line of names). Use a different one on every slide.
  Diagrams: flowchart, sequenceDiagram, stateDiagram, mindmap, quadrantChart, or cycle, funnel, pyramid, layers or venn followed by lines of "Name: a few words" (venn also "A & B: what they share").
  :name: before a point, step, heading, table cell or in a node, as in "- :shield: **Safety**: ..." or A[:database: Orders], sets an icon; the names are those of Lucide, or a plain English word. Give all points of a list one, or none. "! " before a point, heading, row or node, as in "- ! **Safety**: ...", makes that one stand out: at most one a slide, where one matters most.
  ![what it shows] alone finds and places a picture; give 2 to 4 concrete English words, and use them on many slides. ![](id) takes one from pictures, ![](path) a file. "Notes:" begins what the speaker says.
  look sets the style in a few words; always name a design that suits the subject (clean, editorial, bold, technical, playful, minimal, or glow, which is dark and vivid), a colour (name or #hex), dark or light, serif, still, calm or lively (things appear one by one), and a size such as 1080x1350 for a picture.
  template: a .pptx or .potx whose design it is to have, such as a company's: its layouts are filled, and what you make follows its colours and letters; look then hardly matters. It is found by its name alone in the user's folders for documents and downloads, so try that first, before looking for it on the screen or online. A deck that exists, whoever made it, is put into a template in one call with file and template and no text, never by hand: clicking through slides or changing the theme of a finished deck does not get there.
  To change what you made, give its file and page with the new text of that slide only (one past the last adds a slide, an empty text removes it), or a new look, or a whole new text. file alone, by path or name, gives you its text, also of a .pptx that somebody else made, and says how far it follows its template.`

// Hint tells any model or program how to write for make.
const Hint = makeHint

const picturesHint = `
- pictures finds free pictures (query: concrete English words) and shows them to you numbered, with ids for make and draw. save: a folder, to keep them there as files; count: how many. For well-known people, products or anything it lacks, open an image search or any page in the browser, and then use from: "page", which takes the pictures on that page.`

func (s *Studio) Tools() []tool.Tool {
	type what struct {
		File, Text, Look, Template string
		Page                       int
		Open                       bool
	}
	type which struct {
		Query, From, Save string
		Count             int
	}
	hint := makeHint
	if s.Later {
		hint += " It is opened for the user once you are done, so make changes before you reply."
	}
	return []tool.Tool{
		tool.New("make", "Make a presentation, diagram, chart or poster from text.", hint, func(ctx context.Context, a what) (tool.Result, error) {
			return s.make(ctx, a.File, a.Text, a.Look, a.Template, a.Page, a.Open)
		}, tool.Str("file", "name or full path, ending in .pptx, .png or .svg"), tool.Str("text?", "what it says, as Markdown"), tool.Str("look?", "such as: editorial dark #c0392b lively"), tool.Str("template?", "name or path of the .pptx or .potx to take the design from"), tool.Int("page?", "change only this slide"), tool.Bool("open?", "open it now, to go on in it yourself")),
		tool.New("pictures", "Find pictures.", picturesHint, func(ctx context.Context, a which) (tool.Result, error) {
			return s.pictures(ctx, a.Query, a.From, a.Save, a.Count)
		}, tool.Str("query?", "what they show"), tool.OneOf("from?", "", "web", "page"), tool.Str("save?", "folder"), tool.Int("count?", "how many, 6 if not said")),
	}
}

func (s *Studio) path(name string) string {
	name = expand(strings.TrimSpace(name))
	if !filepath.IsAbs(name) {
		name = filepath.Join(s.Folder, name)
	}
	if e := strings.ToLower(filepath.Ext(name)); e != ".jpeg" && Ext(name) != e {
		name += Ext(name)
	}
	return filepath.Clean(name)
}

// seek finds a presentation by its path, or by its name as somebody would say it, in the
// folders where such files are. If there is none, the answer says what there is.
func (s *Studio) seek(name string, exts ...string) (string, error) {
	full := expand(name)
	if filepath.IsAbs(full) {
		if _, err := os.Stat(full); err == nil {
			return full, nil
		}
	}
	type one struct {
		path string
		at   time.Time
	}
	var all []one
	for _, dir := range append([]string{s.Folder}, s.Around...) {
		if f := filepath.Join(dir, full); !filepath.IsAbs(full) {
			if i, err := os.Stat(f); err == nil && !i.IsDir() {
				return f, nil
			}
		}
		n := 0
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if n++; err != nil || n > 5000 {
				return filepath.SkipDir
			}
			if d.IsDir() {
				if r, _ := filepath.Rel(dir, p); r != "." && (strings.HasPrefix(d.Name(), ".") || strings.Count(r, string(filepath.Separator)) > 1) {
					return filepath.SkipDir
				}
				return nil
			}
			if i, err := d.Info(); err == nil && slices.Contains(exts, strings.ToLower(filepath.Ext(p))) && !strings.HasPrefix(d.Name(), "~$") && !slices.ContainsFunc(all, func(o one) bool { return o.path == p }) {
				all = append(all, one{p, i.ModTime()})
			}
			return nil
		})
	}
	slices.SortFunc(all, func(a, b one) int { return b.at.Compare(a.at) }) // the newest is most likely meant
	base := filepath.Base(filepath.ToSlash(full))
	want := wordsOf(strings.TrimSuffix(base, filepath.Ext(base)))
	best, much := "", 0
	for _, o := range all {
		have := wordsOf(strings.TrimSuffix(filepath.Base(o.path), filepath.Ext(o.path)))
		in := func(all []string) func(string) bool { return func(w string) bool { return !slices.Contains(all, w) } }
		if len(want) > 0 && !slices.ContainsFunc(want, in(have)) {
			return o.path, nil
		}
		// "the quarterly review deck" is called quarterly review
		if len(have) > much && 2*len(have) > len(want) && !slices.ContainsFunc(have, in(want)) {
			best, much = o.path, len(have)
		}
	}
	if best != "" && !filepath.IsAbs(full) {
		return best, nil
	}
	say := fmt.Sprintf("there is no %q", name)
	if len(all) > 0 {
		say += "; there are, newest first:"
		for _, o := range all[:min(12, len(all))] {
			say += "\n" + o.path
		}
	}
	return "", errors.New(say)
}

func (s *Studio) make(ctx context.Context, name, text, wish, design string, at int, open bool) (tool.Result, error) {
	if strings.TrimSpace(name) == "" {
		return tool.Result{}, errors.New("make needs a file name")
	}
	file := s.path(name)
	old, known := s.recall(file)
	for range 20 { // it is the newest that is meant
		if _, err := os.Stat(old.Now); old.Now == "" || err != nil {
			break
		}
		file = old.Now
		old, known = s.recall(file)
	}
	took := ""
	if !known && at == 0 && strings.TrimSpace(text) == "" && Ext(file) == ".pptx" { // somebody else's
		found, err := s.seek(name, ".pptx")
		if err != nil {
			return tool.Result{}, err
		}
		if _, mine := s.recall(found); mine && found != file {
			return s.make(ctx, found, text, wish, design, at, open)
		}
		file = found
		if b, err := os.ReadFile(file); err == nil {
			say, about, err := readDeck(b)
			if err != nil {
				return tool.Result{}, err
			}
			if design == "" {
				return tool.Result{Text: file + ": " + about + "\n" + say}, nil
			}
			// It is not replaced: write gives the new one a name of its own.
			text = say
			took = fmt.Sprintf("\nThis is what was read from %s, which stays as it is. Compare, and correct pages where something is missing. %s\n%s", file, about, say)
		}
	}
	if !known && (at > 0 || strings.TrimSpace(text) == "") {
		return tool.Result{}, fmt.Errorf("%s was not made with this tool, so it cannot be changed with it: give the whole text to make it anew", file)
	}
	if wish == "" {
		wish = old.Look
	}
	switch design = strings.TrimSpace(design); design {
	case "":
		design = old.Template
	case "none":
		design = ""
	default:
		var err error
		if design, err = s.seek(design, ".pptx", ".potx"); err != nil {
			return tool.Result{}, err
		}
	}
	same := wish == old.Look && design == old.Template
	switch {
	case at > 0:
		pages := split(old.Text)
		if at > len(pages)+1 {
			return tool.Result{}, fmt.Errorf("it has %d pages", len(pages))
		}
		text = strings.TrimSpace(text)
		if at > len(pages) {
			pages = append(pages, text)
		} else if text == "" {
			pages = append(pages[:at-1], pages[at:]...)
		} else {
			pages[at-1] = text
		}
		text = strings.Join(pages, "\n\n---\n\n")
	case strings.TrimSpace(text) == "" && same && open:
		if _, err := os.Stat(file); err == nil {
			return tool.Result{Text: "It is being opened."}, s.show(ctx, file, true)
		}
		text = old.Text
	case strings.TrimSpace(text) == "" && same:
		return tool.Result{Text: "The look is: " + old.Look + "\n" + old.Text}, nil
	case strings.TrimSpace(text) == "":
		text = old.Text
	}
	var base []byte
	if design != "" {
		var err error
		if base, err = os.ReadFile(design); err != nil {
			return tool.Result{}, fmt.Errorf("the template cannot be read: %w", err)
		}
	}
	w, err := MakeIn(ctx, s.Finder, text, wish, Ext(file), base)
	if err != nil {
		return tool.Result{}, err
	}
	was := file
	file, note, err := s.write(file, w)
	if err != nil {
		return tool.Result{}, err
	}
	say := fmt.Sprintf("Made %s (%d pages).", file, w.Pages)
	if w.Pages == 1 {
		say = "Made " + file + "."
	}
	say += note
	first := file
	if _, whole := w.Files[""]; !whole {
		e := filepath.Ext(file)
		first = strings.TrimSuffix(file, e) + " 1" + e
		say += " Each page is a file of its own, with its number at the end."
	}
	err = s.remember(file, made{Text: w.Text, Look: wish, Template: design, Sum: sum(w.Files[""])})
	if file != was && known && err == nil {
		old.Now = file
		err = s.remember(was, old)
	}
	if err != nil {
		say += " It cannot be changed later: " + err.Error()
	}
	if err := s.show(ctx, first, open); err != nil {
		say += " It could not be opened: " + err.Error()
	}
	if len(w.Pictures) > 0 {
		say += "\nPictures:\n" + strings.Join(w.Pictures, "\n")
	}
	if len(w.Missing) > 0 {
		say += "\nLeft out, as it was not found or has no place:\n" + strings.Join(w.Missing, "\n")
	}
	return tool.Result{Text: say + took + "\nThis is how it looks. If a picture does not fit or a slide is thin or crowded, change that page.", Image: w.Preview}, nil
}

// write saves the work. A file that someone else wrote or changed, or that a program holds
// open, is never replaced: the new one gets a number.
func (s *Studio) write(file string, w *Work) (string, string, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", "", err
	}
	e := filepath.Ext(file)
	base := strings.TrimSuffix(file, e)
	note := ""
	for n := 2; ; n++ {
		why := ""
		for add, b := range w.Files {
			f := base + add + e
			if old, err := os.ReadFile(f); err == nil {
				if m, ok := s.recall(base + e); !ok || add == "" && m.Sum != sum(old) {
					why = "was already there and is not mine, or was changed since"
				} else if _, err := os.Stat(filepath.Join(filepath.Dir(f), ".~lock."+filepath.Base(f)+"#")); err == nil {
					why = "is open in another program"
				}
			}
			if why == "" {
				if err := replace(f, b); err != nil {
					if _, there := os.Stat(f); there != nil || n > 20 {
						return "", "", err
					}
					why = "is held by another program"
				}
			}
			if why != "" {
				break
			}
		}
		if why == "" {
			return base + e, note, nil
		}
		if note == "" {
			note = fmt.Sprintf(" The name is new because %s %s.", filepath.Base(file), why)
		}
		base = fmt.Sprintf("%s %d", strings.TrimSuffix(file, e), n)
	}
}

func replace(file string, b []byte) error {
	t := file + ".part"
	if err := os.WriteFile(t, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(t, file); err != nil {
		os.Remove(t)
		return err
	}
	return nil
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N} ._()-]+`)

func (s *Studio) pictures(ctx context.Context, query, from, save string, n int) (tool.Result, error) {
	if n <= 0 {
		n = 6
	}
	n = min(n, 16)
	var ps []*Picture
	if from == "page" {
		if s.OnPage == nil {
			return tool.Result{}, errors.New("there is no browser to take pictures from")
		}
		shots, err := s.OnPage(ctx)
		if err != nil {
			return tool.Result{}, err
		}
		for _, x := range shots {
			if p, err := s.Finder.Take(x.Data, x.Title, x.From); err == nil && len(ps) < n {
				ps = append(ps, p)
			}
		}
		if len(ps) == 0 {
			return tool.Result{}, errors.New("this page shows no pictures that could be taken")
		}
	} else {
		var err error
		if ps, err = s.Finder.Search(ctx, query, n, save != ""); err != nil {
			return tool.Result{}, err
		}
	}
	say := ""
	for i, p := range ps {
		b := p.img.Bounds()
		say += fmt.Sprintf("%d. %s  %s, %dx%d", i+1, p.ID, clip(p.Title, 70), max(p.W, b.Dx()), max(p.H, b.Dy()))
		if p.By != "" {
			say += ", " + clip(p.By, 60)
		}
		say += "\n"
	}
	if save != "" {
		dir := expand(save)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(s.Folder, dir)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return tool.Result{}, err
		}
		for i, p := range ps {
			b, err := os.ReadFile(p.path)
			if err != nil {
				return tool.Result{}, err
			}
			e := map[byte]string{0x89: ".png", 'G': ".gif", 'R': ".webp"}[b[0]]
			if e == "" {
				e = ".jpg"
			}
			name := strings.TrimSpace(clip(strings.TrimSpace(unsafeName.ReplaceAllString(p.Title, " ")), 50))
			if name == "" || name[0] == '.' {
				name = "picture"
			}
			for k := i + 1; ; k++ {
				f := filepath.Join(dir, fmt.Sprintf("%s %d%s", strings.TrimSuffix(name, "…"), k, e))
				if _, err := os.Stat(f); err == nil {
					continue
				}
				if err := os.WriteFile(f, b, 0o644); err != nil {
					return tool.Result{}, err
				}
				break
			}
		}
		say += fmt.Sprintf("Saved %d in %s.", len(ps), dir)
	}
	return tool.Result{Text: say, Image: sheet(ps)}, nil
}
