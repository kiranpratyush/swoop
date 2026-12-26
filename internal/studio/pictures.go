package studio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Picture is one that was found, or that lies on the disk.
type Picture struct {
	ID     string
	Title  string `json:",omitempty"`
	By     string `json:",omitempty"` // whose it is and on what terms
	Page   string `json:",omitempty"` // where it is explained
	Full   string `json:",omitempty"` // address of a version large enough to fill a screen
	W, H   int    // of the original
	path   string
	img    image.Image
	drawn  bool // a drawing on white, of which nothing may be cut off
	bright float64
	hue    Ink
}

// found is a picture that a source knows of, not yet fetched.
type found struct {
	Picture
	small string
	words string // what it is about, in lower case
	rank  int
	score float64
}

// Finder looks for pictures in open collections. They need no key, and what they have may be
// used by anyone; the terms are kept with each picture.
type Finder struct {
	Dir    string // where fetched pictures are kept
	client *http.Client
	mu     sync.Mutex
	busy   map[string]time.Time // hosts that want to be left alone, and until when
}

func NewFinder(dir string) *Finder {
	os.MkdirAll(dir, 0o700)
	f := &Finder{Dir: dir, busy: map[string]time.Time{}}
	f.client = &http.Client{Timeout: 9 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second, Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || r.URL.Scheme != "https" {
				return errors.New("sent on too far")
			}
			return nil
		}}
	return f
}

// rest leaves a host alone for a while, so that nobody waits for it again and again.
func (f *Finder) rest(host string, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy[host] = time.Now().Add(min(max(d, 20*time.Second), 5*time.Minute))
	return fmt.Errorf("%s takes no more requests for now, so go on without it", host)
}

func (f *Finder) get(ctx context.Context, u string, most int64) ([]byte, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return nil, err
		}
		f.mu.Lock()
		wait := time.Until(f.busy[req.URL.Host])
		f.mu.Unlock()
		if wait > 0 {
			return nil, fmt.Errorf("%s takes no more requests for now, so go on without it", req.URL.Host)
		}
		req.Header.Set("User-Agent", "swoop/1.0 (desktop assistant)")
		r, err := f.client.Do(req)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, f.rest(req.URL.Host, 0)
		}
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, most+1))
		r.Body.Close()
		switch {
		case r.StatusCode == http.StatusTooManyRequests:
			s, _ := strconv.Atoi(r.Header.Get("Retry-After"))
			if s > 1 || try == 2 {
				return nil, f.rest(req.URL.Host, time.Duration(s)*time.Second)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(400*(try+1)) * time.Millisecond):
			}
			continue
		case r.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("%s says %s", req.URL.Host, r.Status)
		case int64(len(b)) > most:
			return nil, errors.New("too large")
		}
		return b, err
	}
}

func (f *Finder) ask(ctx context.Context, u string, q url.Values, out any) error {
	b, err := f.get(ctx, u+"?"+q.Encode(), 4<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

var tags = regexp.MustCompile(`<[^>]*>`)

func text(s string) string {
	return clip(strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(s, " "))), " "), 90)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func (f *Finder) commons(ctx context.Context, q string) (out []found, err error) {
	var r struct {
		Query struct {
			Pages []struct {
				Index     int
				Title     string
				Imageinfo []struct {
					Thumburl, Descriptionurl, Mime string
					Width, Height                  int
					Extmetadata                    map[string]struct{ Value any }
				}
			}
		}
	}
	err = f.ask(ctx, "https://commons.wikimedia.org/w/api.php", url.Values{"action": {"query"}, "format": {"json"}, "formatversion": {"2"},
		"generator": {"search"}, "gsrsearch": {q + " filetype:bitmap|drawing"}, "gsrnamespace": {"6"}, "gsrlimit": {"14"}, "prop": {"imageinfo"},
		"iiprop": {"url|mime|size|extmetadata"}, "iiextmetadatafilter": {"LicenseShortName|Artist|ImageDescription"}, "iiurlwidth": {"330"}}, &r)
	for _, p := range r.Query.Pages {
		if len(p.Imageinfo) == 0 || p.Imageinfo[0].Thumburl == "" {
			continue
		}
		i := p.Imageinfo[0]
		say := func(k string) string { s, _ := i.Extmetadata[k].Value.(string); return text(s) }
		title := strings.TrimPrefix(p.Title, "File:")
		title = strings.ReplaceAll(strings.TrimSuffix(title, filepath.Ext(title)), "_", " ")
		full := i.Thumburl
		if i.Width > 1280 || i.Mime == "image/svg+xml" {
			full = strings.Replace(full, "/330px-", "/1280px-", 1)
		} else if i.Width > 960 {
			full = strings.Replace(full, "/330px-", "/960px-", 1)
		}
		out = append(out, found{small: i.Thumburl, rank: p.Index, words: title + " " + say("ImageDescription"),
			Picture: Picture{Title: title, By: strings.Trim(say("Artist")+", "+say("LicenseShortName"), ", "), Page: i.Descriptionurl, Full: full, W: i.Width, H: i.Height}})
	}
	return out, err
}

func (f *Finder) wikipedia(ctx context.Context, q string) (out []found, err error) {
	var r struct {
		Query struct {
			Pages []struct {
				Index     int
				Title     string
				Thumbnail struct{ Source string }
				Original  struct{ Width, Height int }
			}
		}
	}
	err = f.ask(ctx, "https://en.wikipedia.org/w/api.php", url.Values{"action": {"query"}, "format": {"json"}, "formatversion": {"2"},
		"generator": {"search"}, "gsrsearch": {q}, "gsrlimit": {"6"}, "prop": {"pageimages"}, "piprop": {"thumbnail|original"}, "pilicense": {"free"}, "pithumbsize": {"330"}}, &r)
	for _, p := range r.Query.Pages {
		if u := p.Thumbnail.Source; u != "" {
			full := u
			if p.Original.Width > 1280 {
				full = strings.Replace(u, "/330px-", "/1280px-", 1)
			}
			out = append(out, found{small: u, rank: p.Index, words: p.Title,
				Picture: Picture{Title: p.Title, By: "Wikipedia", Page: "https://en.wikipedia.org/wiki/" + strings.ReplaceAll(p.Title, " ", "_"), Full: full, W: p.Original.Width, H: p.Original.Height}})
		}
	}
	return out, err
}

func (f *Finder) openverse(ctx context.Context, q string) (out []found, err error) {
	var r struct {
		Results []struct {
			Title, URL, Creator, License, Thumbnail string
			Version                                 string `json:"license_version"`
			Page                                    string `json:"foreign_landing_url"`
			Width, Height                           int
			Tags                                    []struct{ Name string }
		}
	}
	err = f.ask(ctx, "https://api.openverse.org/v1/images/", url.Values{"q": {q}, "page_size": {"14"}}, &r)
	for i, p := range r.Results {
		w := p.Title
		for _, t := range p.Tags {
			w += " " + t.Name
		}
		out = append(out, found{small: p.Thumbnail, rank: i + 1, words: w,
			Picture: Picture{Title: text(p.Title), By: strings.TrimSpace(p.Creator + ", CC " + strings.ToUpper(p.License) + " " + p.Version), Page: p.Page, Full: p.URL, W: p.Width, H: p.Height}})
	}
	return out, err
}

var notWord = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func wordsOf(s string) []string {
	return strings.Fields(notWord.ReplaceAllString(strings.ToLower(s), " "))
}

// judge says how well a picture fits what is looked for: what its words say counts most,
// then the place its source gave it, then whether it is large enough and of a usable shape.
func (c *found) judge(want []string) {
	have := wordsOf(c.words)
	hit := 0.0
	for _, w := range want {
		if slices.ContainsFunc(have, func(h string) bool {
			return h == w || len(w) > 3 && (strings.HasPrefix(h, w) || strings.HasPrefix(w, h) && len(h) > 3)
		}) {
			hit++
		}
	}
	// A title that says just this is a picture of just this.
	title, own := wordsOf(c.Title), 0.0
	for _, w := range title {
		if slices.Contains(want, w) {
			own++
		}
	}
	c.score = 3*hit/float64(max(1, len(want))) + 1.2*own/float64(max(2, len(title))) - 0.09*float64(c.rank)
	switch m := min(c.W, c.H); {
	case m < 300:
		c.score -= 2
	case m >= 700:
		c.score += 0.4
	}
	if r := float64(c.W) / float64(max(1, c.H)); r > 2.6 || r < 0.45 {
		c.score--
	}
}

// find asks all sources at once and gives the best pictures first. It does not wait for a
// slow source once there is enough to choose from.
func (f *Finder) find(ctx context.Context, query string, n int) ([]found, error) {
	query = strings.Join(strings.Fields(query), " ")
	want := wordsOf(query)
	if len(want) == 0 {
		return nil, errors.New("say what the picture should show")
	}
	key := filepath.Join(f.Dir, "q"+id([]byte(strings.ToLower(query)))+".json")
	if s, err := os.Stat(key); err == nil && time.Since(s.ModTime()) < 24*time.Hour {
		var keep []struct {
			P            Picture
			Small, Words string
			Rank         int
		}
		if b, err := os.ReadFile(key); err == nil && json.Unmarshal(b, &keep) == nil && len(keep) > 0 {
			var all []found
			for _, k := range keep {
				all = append(all, found{Picture: k.P, small: k.Small, words: k.Words, rank: k.Rank})
			}
			return best(all, want), nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	type answer struct {
		hits []found
		err  error
	}
	for {
		sources := []func(context.Context, string) ([]found, error){f.commons, f.openverse, f.wikipedia}
		ch := make(chan answer, len(sources))
		for _, s := range sources {
			go func() { h, err := s(ctx, query); ch <- answer{h, err} }()
		}
		var all []found
		var errs []error
		soft := time.NewTimer(1800 * time.Millisecond)
		late := false
		for got := 0; got < len(sources) && !(late && len(all) >= n+4); {
			select {
			case a := <-ch:
				got++
				all = append(all, a.hits...)
				if a.err != nil {
					errs = append(errs, a.err)
				}
			case <-soft.C:
				late = true
			}
		}
		soft.Stop()
		if len(all) > 0 {
			if !late && len(errs) == 0 {
				type keep struct {
					P            Picture
					Small, Words string
					Rank         int
				}
				var k []keep
				for _, c := range all {
					k = append(k, keep{c.Picture, c.small, c.words, c.rank})
				}
				b, _ := json.Marshal(k)
				os.WriteFile(key, b, 0o600)
			}
			return best(all, want), nil
		}
		w := strings.Fields(query)
		if len(w) < 3 || ctx.Err() != nil { // too much was asked for at once: look for less
			return nil, errors.Join(append([]error{fmt.Errorf("no picture of %q found", query)}, errs...)...)
		}
		query = strings.Join(w[:len(w)-1], " ")
	}
}

func best(all []found, want []string) []found {
	for i := range all {
		all[i].judge(want)
	}
	slices.SortStableFunc(all, func(a, b found) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(c found) bool {
		k := strings.ToLower(strings.TrimSpace(c.Title))
		dup := seen[k] || c.small == "" || !strings.HasPrefix(c.small, "https://") || !strings.HasPrefix(c.Full, "https://")
		seen[k] = true
		return dup
	})
}

func id(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:4]) }

var isID = regexp.MustCompile(`^[0-9a-f]{8}$`)

// keep stores a picture with what is known of it, and gives it its id.
func (f *Finder) keep(p *Picture, b []byte) error {
	if p.ID == "" {
		p.ID = id(b)
	}
	p.path = filepath.Join(f.Dir, p.ID)
	if err := os.WriteFile(p.path, b, 0o600); err != nil {
		return err
	}
	j, _ := json.Marshal(p)
	return os.WriteFile(p.path+".json", j, 0o600)
}

// Open gives the picture with that id, or in that file.
func (f *Finder) Open(name string) (*Picture, error) {
	p := &Picture{path: name}
	if isID.MatchString(name) {
		p.path = filepath.Join(f.Dir, name)
		if b, err := os.ReadFile(p.path + ".json"); err == nil {
			json.Unmarshal(b, p)
		}
	} else {
		p.path = expand(name)
		p.Title = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	}
	b, err := os.ReadFile(p.path)
	if err != nil {
		return nil, fmt.Errorf("there is no picture %q", name)
	}
	return p, p.read(b)
}

func (p *Picture) read(b []byte) (err error) {
	defer func() { // it comes from anywhere, and decoders have their faults
		if recover() != nil {
			err = errors.New("not a picture that can be used")
		}
	}()
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return errors.New("not a picture that can be used")
	}
	if c.Width < 16 || c.Height < 16 || c.Width*c.Height > 80e6 {
		return errors.New("too small or too large a picture")
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return err
	}
	const most = 1920
	if w, h := c.Width, c.Height; max(w, h) > most {
		s := float64(most) / float64(max(w, h))
		small := image.NewRGBA(image.Rect(0, 0, int(float64(w)*s), int(float64(h)*s)))
		xdraw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), xdraw.Src, nil)
		img = small
	}
	p.img = img
	p.study()
	return nil
}

// study finds out what matters for placing a picture: whether it is a drawing on white, how
// bright it is, and which colour stands out.
func (p *Picture) study() {
	b := p.img.Bounds()
	at := func(x, y int) (Ink, float64) {
		r, g, bl, a := p.img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		n := uint32(0xffff - a)
		return Ink{uint8((r + n) >> 8), uint8((g + n) >> 8), uint8((bl + n) >> 8), 1}, float64(a) / 0xffff
	}
	edge, pale := 0, 0
	const n = 48
	look := func(x, y int) {
		edge++
		if c, _ := at(x, y); c.R > 236 && c.G > 236 && c.B > 236 {
			pale++
		}
	}
	for i := range n {
		look(i*(b.Dx()-1)/(n-1), 1)
		look(i*(b.Dx()-1)/(n-1), b.Dy()-2)
		look(1, i*(b.Dy()-1)/(n-1))
		look(b.Dx()-2, i*(b.Dy()-1)/(n-1))
	}
	p.drawn = pale*100 > edge*55
	var sum float64
	var hues [24]float64
	var of [24]Ink
	var strong [24]float64
	for y := range n {
		for x := range n {
			c, _ := at(x*(b.Dx()-1)/(n-1), y*(b.Dy()-1)/(n-1))
			l, s, h := c.lch()
			sum += l
			if s > 0.05 && l > 0.25 && l < 0.9 {
				i := int((h+math.Pi)/(2*math.Pi)*24) % 24
				hues[i] += s
				if s > strong[i] {
					strong[i], of[i] = s, c
				}
			}
		}
	}
	p.bright = sum / n / n
	top := 0
	for i := range hues {
		if hues[i] > hues[top] {
			top = i
		}
	}
	if hues[top] > n*n*0.004 {
		p.hue = of[top]
	}
}

func shrink(img image.Image, w, h int) *image.RGBA {
	b := img.Bounds()
	s := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*s)), max(1, int(float64(b.Dy())*s))))
	xdraw.Draw(out, out.Bounds(), image.White, image.Point{}, xdraw.Src)
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, b, xdraw.Over, nil)
	return out
}

// fetch gets a picture that was found, large or small. A large one that cannot be had is
// replaced by the small one.
func (f *Finder) fetch(ctx context.Context, c found, large bool) (*Picture, error) {
	p := c.Picture
	p.ID = id([]byte(c.Full))
	p.path = filepath.Join(f.Dir, p.ID)
	if b, err := os.ReadFile(p.path); err == nil && p.read(b) == nil {
		return &p, nil
	}
	if large {
		if b, err := f.get(ctx, c.Full, 24<<20); err == nil && p.read(b) == nil {
			return &p, f.keep(&p, b)
		}
	}
	b, err := f.get(ctx, c.small, 8<<20)
	if err != nil {
		return nil, err
	}
	if err := p.read(b); err != nil {
		return nil, err
	}
	if !large { // the id leads to the large one, which is fetched when it is used
		b, _ := json.Marshal(struct {
			Picture
			Small, Words string
		}{p, c.small, c.words})
		return &p, os.WriteFile(p.path+".todo", b, 0o600)
	}
	return &p, f.keep(&p, b)
}

// load opens what a page names: an id, a file, or an address.
func (f *Finder) load(ctx context.Context, name string) (*Picture, error) {
	if strings.HasPrefix(name, "https://") {
		return f.fetch(ctx, found{Picture: Picture{Full: name, Page: name}, small: name}, true)
	}
	if isID.MatchString(name) {
		if _, err := os.Stat(filepath.Join(f.Dir, name)); err != nil {
			var t struct {
				Picture
				Small, Words string
			}
			b, err := os.ReadFile(filepath.Join(f.Dir, name+".todo"))
			if err != nil || json.Unmarshal(b, &t) != nil {
				return nil, fmt.Errorf("there is no picture %q", name)
			}
			return f.fetch(ctx, found{Picture: t.Picture, small: t.Small, words: t.Words}, true)
		}
	}
	return f.Open(name)
}

// Get gives a picture by its id, file or address.
func (f *Finder) Get(ctx context.Context, name string) (*Picture, error) { return f.load(ctx, name) }

// Search finds up to n pictures and fetches small versions to choose from.
func (f *Finder) Search(ctx context.Context, query string, n int, large bool) ([]*Picture, error) {
	hits, err := f.find(ctx, query, n)
	if err != nil {
		return nil, err
	}
	hits = hits[:min(len(hits), n+3)] // a few more, as some may not arrive
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	type one struct {
		i int
		p *Picture
	}
	ch := make(chan one, len(hits))
	for i, h := range hits {
		go func() { p, _ := f.fetch(ctx, h, large); ch <- one{i, p} }()
	}
	got := make([]*Picture, len(hits))
	soft := time.NewTimer(2500 * time.Millisecond)
	defer soft.Stop()
	late, ok := false, 0
	for k := 0; k < len(hits) && !(late && ok >= n) && !(ok >= n && full(got, n)); k++ {
		select {
		case o := <-ch:
			if got[o.i] = o.p; o.p != nil {
				ok++
			}
		case <-soft.C:
			late = true
			k--
		}
	}
	out := slices.DeleteFunc(got, func(p *Picture) bool { return p == nil })
	if len(out) == 0 {
		return nil, errors.New("the pictures found could not be fetched")
	}
	return out[:min(n, len(out))], nil
}

func full(got []*Picture, n int) bool { return !slices.Contains(got[:min(n, len(got))], nil) }

// Take keeps a picture that came from elsewhere, such as an open web page.
func (f *Finder) Take(b []byte, title, from string) (*Picture, error) {
	p := &Picture{Title: clip(title, 90), By: from, Page: from}
	if err := p.read(b); err != nil {
		return nil, err
	}
	p.W, p.H = p.img.Bounds().Dx(), p.img.Bounds().Dy()
	return p, f.keep(p, b)
}

// sheet shows pictures side by side with their numbers.
func sheet(ps []*Picture) []byte {
	const cw, ch, gap = 300, 220, 10
	cols := min(4, max(1, len(ps)))
	if len(ps) == 5 || len(ps) == 6 {
		cols = 3
	}
	rows := (len(ps) + cols - 1) / cols
	c := newCanvas(cols*(cw+gap)+gap, rows*(ch+gap)+gap, 1, Ink{236, 236, 238, 1})
	f := theFonts(&styles[0], false)
	for i, p := range ps {
		x, y := gap+(i%cols)*(cw+gap), gap+(i/cols)*(ch+gap)
		s := shrink(p.img, cw, ch)
		r := s.Bounds().Add(image.Pt(x+(cw-s.Rect.Dx())/2, y+(ch-s.Rect.Dy())/2))
		xdraw.Draw(c.img, r, s, image.Point{}, xdraw.Src)
		b := Box{float64(x), float64(y), 34, 30}
		c.shape(f, &shape{kind: rect, Box: b, round: 6, fill: Ink{20, 22, 28, 0.85}, middle: true,
			text: []para{{size: 18, ink: white, align: center, runs: []run{{text: strconv.Itoa(i + 1), bold: true}}}}})
	}
	return jpg(c.img, 80)
}

// Small is an image to compare something with.
func Small(img image.Image) []byte { return jpg(shrink(img, 480, 400), 78) }

func jpg(img image.Image, q int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, p[1:])
	}
	return p
}

// All is the whole picture.
func (p *Picture) All() image.Image { return p.img }
