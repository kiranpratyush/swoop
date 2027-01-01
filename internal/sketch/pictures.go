// Package sketch works out how to draw something by hand: which lines and patches of colour
// make a picture, or a drawing in SVG, and in which order a pen should follow them. It knows
// nothing of screens or mice.
package sketch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Picture is one to draw from.
type Picture struct {
	ID    string
	Title string `json:",omitempty"`
	Page  string `json:",omitempty"` // where it comes from
	W, H  int    // of the original
	path  string
	img   image.Image
	few   *fewTones // its colours, as last worked out, and for what size and number
	fewOf [3]float64
}

// Shot is a picture as a web page shows it.
type Shot struct {
	Data             []byte
	Title, From, URL string
}

// Album keeps the pictures that were drawn from.
type Album struct {
	Dir    string // where they are kept
	client *http.Client
	mu     sync.Mutex
	busy   map[string]time.Time // hosts that want to be left alone, and until when
}

func NewAlbum(dir string) *Album {
	os.MkdirAll(dir, 0o700)
	f := &Album{Dir: dir, busy: map[string]time.Time{}}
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
func (f *Album) rest(host string, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy[host] = time.Now().Add(min(max(d, 20*time.Second), 5*time.Minute))
	return fmt.Errorf("%s takes no more requests for now, so go on without it", host)
}

func (f *Album) get(ctx context.Context, u string, most int64) ([]byte, error) {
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

func id(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:4]) }

var isID = regexp.MustCompile(`^[0-9a-f]{8}$`)

// keep stores a picture with what is known of it, and gives it its id.
func (f *Album) keep(p *Picture, b []byte) error {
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
func (f *Album) Open(name string) (*Picture, error) {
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
	return nil
}

// Get gives a picture by its id, file or address.
func (f *Album) Get(ctx context.Context, name string) (*Picture, error) {
	if !strings.HasPrefix(name, "https://") {
		return f.Open(name)
	}
	p := &Picture{ID: id([]byte(name)), Page: name}
	p.path = filepath.Join(f.Dir, p.ID)
	if b, err := os.ReadFile(p.path); err == nil && p.read(b) == nil {
		return p, nil
	}
	b, err := f.get(ctx, name, 24<<20)
	if err != nil {
		return nil, err
	}
	if err := p.read(b); err != nil {
		return nil, err
	}
	return p, f.keep(p, b)
}

// Take keeps a picture that came from elsewhere, such as an open web page.
func (f *Album) Take(b []byte, title, from string) (*Picture, error) {
	p := &Picture{Title: clip(title, 90), Page: from}
	if err := p.read(b); err != nil {
		return nil, err
	}
	p.W, p.H = p.img.Bounds().Dx(), p.img.Bounds().Dy()
	return p, f.keep(p, b)
}

// All is the whole picture.
func (p *Picture) All() image.Image { return p.img }

// Small is an image to compare something with.
func Small(img image.Image) []byte { return jpg(shrink(img, 480, 400), 78) }

func shrink(img image.Image, w, h int) *image.RGBA {
	b := img.Bounds()
	s := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*s)), max(1, int(float64(b.Dy())*s))))
	xdraw.Draw(out, out.Bounds(), image.White, image.Point{}, xdraw.Src)
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, b, xdraw.Over, nil)
	return out
}

func drawOver(dst *image.RGBA, src image.Image, part image.Rectangle) {
	xdraw.Draw(dst, dst.Bounds(), src, part.Min, xdraw.Over)
}

func jpg(img image.Image, q int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, p[1:])
	}
	return p
}
