package studio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Work is one finished piece: a file with all its pages, or a picture for each.
type Work struct {
	Files    map[string][]byte // by what to add to the name, before the extension
	Text     string            // what it was made of, with the pictures that were chosen
	Pages    int
	Preview  []byte   // all pages at a glance, as a JPEG
	Pictures []string // what was found for what
	Missing  []string
}

// Kinds are the files that can be made.
var Kinds = []string{".pptx", ".png", ".jpg", ".svg"}

// Make turns text into a piece of work. ext says which kind of file.
func Make(ctx context.Context, f *Finder, text, wish, ext string) (*Work, error) {
	return MakeIn(ctx, f, text, wish, ext, nil)
}

// MakeIn does so in the design of a presentation or template that somebody else made, if
// one is given.
func MakeIn(ctx context.Context, f *Finder, text, wish, ext string, design []byte) (*Work, error) {
	var on *template
	if design != nil {
		var err error
		if on, err = readTemplate(design); err != nil {
			return nil, fmt.Errorf("the template cannot be used: %w", err)
		}
	}
	if !slices.Contains(Kinds, ext) {
		return nil, fmt.Errorf("cannot make %q; the name must end in %s", ext, strings.Join(Kinds, ", "))
	}
	raw := split(text)
	if len(raw) == 0 {
		return nil, fmt.Errorf("there is no text to make it of")
	}
	if len(raw) > 80 {
		return nil, fmt.Errorf("%d pages are too many", len(raw))
	}
	sheets := make([]sheetText, len(raw))
	for i, r := range raw {
		sheets[i] = read(r)
	}
	w := &Work{Pages: len(raw), Files: map[string][]byte{}, Text: strings.Join(raw, "\n\n---\n\n")}
	pics := w.choose(ctx, f, sheets)
	var seen Ink
	for _, s := range sheets {
		for _, b := range s.blocks {
			if p := pics[b.pic]; b.kind == image_ && p != nil && seen.none() {
				seen = p.hue
			}
		}
	}
	k := newLook(wish, seen)
	if on != nil {
		k.dress(on)
	}
	w.Missing = append(w.Missing, noIcons(text)...)
	c := &composer{k: k, f: k.fonts, pics: pics, name: sheets[0].title}
	alone := on == nil && len(sheets) == 1 && sheets[0].title == "" && len(sheets[0].blocks) == 1 && k.pixels == [2]int{}
	if alone && ext != ".pptx" && sheets[0].blocks[0].kind == graph { // the drawing sets the size
		d, err := diagram(k, sheets[0].blocks[0].source, 1.6)
		if err != nil {
			return nil, err
		}
		s := max(1, 900/max(d.w, d.h))
		k.w, k.h = d.w*s+80, d.h*s+80
		p := page{w: k.w, h: k.h, ground: k.ground, shapes: d.into(Box{40, 40, d.w * s, d.h * s}, s)}
		return w, w.pictures(k, []page{p}, ext)
	}
	if on == nil && len(sheets) == 1 && ext != ".pptx" && k.pixels == [2]int{} { // what is tall gets a tall page
		for _, b := range sheets[0].blocks {
			if b.kind == graph && len(sheets[0].blocks) == 1 {
				if d, err := diagram(k, b.source, 1.6); err == nil {
					k.h = min(max(k.h, (k.w-2*c.margin())*0.8*d.h/d.w+190), 1.5*k.w)
				}
			}
		}
	}
	var pages []page
	for i, s := range sheets {
		p, err := c.page(s, i, len(sheets))
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", i+1, err)
		}
		for _, b := range s.blocks { // whose pictures these are stays with them
			if q := pics[b.pic]; b.kind == image_ && q != nil && q.By != "" {
				p.notes = strings.TrimSpace(p.notes + "\nPicture: " + q.Title + ", " + q.By + ", " + q.Page)
			}
		}
		pages = append(pages, p)
	}
	w.Missing = append(w.Missing, c.lost...)
	for ref, p := range pics {
		if ref.src == "" && p.ID != "" {
			w.Text = pin(w.Text, ref.want, p.ID)
		}
	}
	if ext != ".pptx" {
		return w, w.pictures(k, pages, ext)
	}
	b, err := pptx(k, pages, c.name)
	if err != nil {
		return nil, err
	}
	w.Files[""] = b
	w.Preview = glance(k, pages)
	return w, nil
}

// pin writes the id of the picture that was chosen into the text, so that it stays the same
// one when the piece is made again.
func pin(text, want, id string) string {
	return isPicture.ReplaceAllStringFunc(text, func(s string) string {
		m := isPicture.FindStringSubmatch(s)
		if strings.TrimSpace(m[1]) != want || strings.TrimSpace(m[2]) != "" {
			return s
		}
		out := "![" + m[1] + "](" + id
		if m[3] != "" {
			out += ` "` + m[3] + `"`
		}
		return out + ")"
	})
}

func (w *Work) pictures(k *look, pages []page, ext string) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var bad error
	for i := range pages {
		wg.Go(func() {
			p := &pages[i]
			wide := int(p.w * 2)
			if k.pixels != [2]int{} {
				wide = k.pixels[0]
			}
			var b []byte
			var err error
			switch ext {
			case ".svg":
				b = svg(k, p, wide/2, int(p.h*float64(wide/2)/p.w))
			case ".jpg":
				b = jpg(p.paint(k.fonts, wide), 92)
			default:
				var o bytes.Buffer
				err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&o, p.paint(k.fonts, wide))
				b = o.Bytes()
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				bad = err
			}
			name := ""
			if len(pages) > 1 {
				name = fmt.Sprintf(" %d", i+1)
			}
			w.Files[name] = b
		})
	}
	wg.Wait()
	w.Preview = glance(k, pages)
	return bad
}

// glance shows all pages side by side, as small as they can still be judged.
func glance(k *look, pages []page) []byte {
	n := len(pages)
	cols, wide := 3, 420
	switch {
	case n == 1:
		cols, wide = 1, 1000
	case n <= 4:
		cols, wide = 2, 560
	case n > 12:
		cols, wide = 4, 330
	}
	if k.h > k.w {
		cols, wide = min(n, 4), 380
	}
	high := int(k.h * float64(wide) / k.w)
	rows := (n + cols - 1) / cols
	const gap = 8
	out := newCanvas(cols*(wide+gap)+gap, rows*(high+gap)+gap, 1, Ink{128, 128, 132, 1})
	var wg sync.WaitGroup
	for i := range pages {
		wg.Go(func() {
			m := pages[i].paint(k.fonts, wide)
			at := image.Pt(gap+i%cols*(wide+gap), gap+i/cols*(high+gap))
			drawOver(out.img.SubImage(m.Bounds().Add(at)).(*image.RGBA), m, m.Bounds())
		})
	}
	wg.Wait()
	return jpg(out.img, 78)
}

// choose gets all the pictures that the pages ask for at the same time. None is used twice.
func (w *Work) choose(ctx context.Context, f *Finder, sheets []sheetText) map[pictureRef]*Picture {
	var refs []pictureRef
	on := map[pictureRef]int{}
	for i, s := range sheets {
		for _, b := range s.blocks {
			if b.kind == image_ && on[b.pic] == 0 {
				on[b.pic] = i + 1
				refs = append(refs, b.pic)
			}
		}
	}
	out := map[pictureRef]*Picture{}
	if len(refs) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	var mu sync.Mutex
	taken := map[string]bool{}
	var wg sync.WaitGroup
	gate := make(chan struct{}, 6)
	failed := make([]error, len(refs))
	for i, r := range refs {
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			if r.src != "" {
				p, err := f.load(ctx, r.src)
				if err == nil {
					mu.Lock()
					out[r] = p
					mu.Unlock()
					return
				}
				if r.want == "" {
					failed[i] = err
					return
				}
			}
			hits, err := f.find(ctx, r.want, 4)
			if err != nil {
				failed[i] = err
				return
			}
			failed[i] = fmt.Errorf("no picture of %q could be fetched", r.want)
			for _, h := range hits[:min(5, len(hits))] {
				mu.Lock()
				used := taken[h.Full]
				taken[h.Full] = true
				mu.Unlock()
				if used {
					continue
				}
				if p, err := f.fetch(ctx, h, true); err == nil {
					mu.Lock()
					out[r], failed[i] = p, nil
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	for i, r := range refs {
		if p := out[r]; p != nil {
			if r.src == "" {
				w.Pictures = append(w.Pictures, fmt.Sprintf("page %d: %q is %s (%s)", on[r], r.want, p.ID, clip(p.Title, 60)))
			}
		} else if failed[i] != nil {
			w.Missing = append(w.Missing, fmt.Sprintf("page %d: %v", on[r], failed[i]))
		}
	}
	return out
}

// Ext is the kind of file a name asks for, a presentation if it does not say.
func Ext(name string) string {
	switch e := strings.ToLower(filepath.Ext(name)); e {
	case ".jpeg":
		return ".jpg"
	case ".pptx", ".png", ".jpg", ".svg":
		return e
	}
	return ".pptx"
}

var asked = regexp.MustCompile(`(?m)(?:^|[-*+.)#|\[({"!>]\s*):([A-Za-z][A-Za-z0-9_-]+):`)

// noIcons names those that were asked for and do not exist.
func noIcons(text string) (out []string) {
	for _, m := range asked.FindAllStringSubmatch(text, -1) {
		if s := "icon " + m[1]; findIcon(m[1]) == nil && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
