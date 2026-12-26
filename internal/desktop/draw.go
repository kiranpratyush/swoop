package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"swoop/internal/apps/browser"
	"swoop/internal/dirs"
	"swoop/internal/keys"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// workshop gives the tools for making things to look at, and for drawing by hand in
// whatever program is open.
func (d *Desktop) workshop() []tool.Tool {
	s := &studio.Studio{Finder: studio.NewFinder(filepath.Join(dirs.State(), "swoop", "pictures")), State: filepath.Join(dirs.State(), "swoop", "made"), Folder: dirs.Documents(), Around: dirs.Around(), Later: true}
	d.studio = s
	s.Show = func(ctx context.Context, file string) error {
		if d.apart() { // it may come up in front of what the user is doing
			if err := d.take(ctx, false); err != nil {
				return err
			}
			defer d.acted()
			defer d.awaitOpened(ctx)
		}
		d.opening = d.windows()
		d.expect()
		return d.sys.Show(file)
	}
	for _, a := range d.apps {
		if w, ok := a.(interface {
			Pictures(context.Context) ([]browser.Picture, error)
		}); ok {
			s.OnPage = func(ctx context.Context) (out []studio.Shot, _ error) {
				ps, err := w.Pictures(ctx)
				for _, p := range ps {
					out = append(out, studio.Shot(p))
				}
				return out, err
			}
		}
	}
	type sketch struct {
		Region       []int
		SVG, Picture string
	}
	return append(s.Tools(), tool.New("draw", "Draw by hand with the mouse in the program that is open.", `
- draw moves the mouse along lines, with the button held, in any program one can draw in: Paint, a whiteboard, a drawing game. region is where, inside the canvas on the latest screenshot; use most of the canvas, as more detail fits. There are two ways:
  picture: an id from pictures; it is drawn as an artist would who looks at it, contours first, then details. For anything that exists, such as a person, an animal, a building or a product, this comes out far better than your own svg, so begin with pictures, unless a simple or cartoon drawing is wanted. Ask for the thing itself ("horse"), not for an outline of it, and take the photo that shows all of it, large and sharp, before a calm background.
  svg: from memory, for what is simple, imagined or no picture was found of: path, line, polyline, polygon, rect, circle and ellipse, with a viewBox, fitted into region. Think of what makes the thing recognisable and of its true proportions, draw contours as few long smooth paths with curves rather than out of circles and boxes, then many small details. Shapes go from back to front, and one with a fill hides what is behind it. So put the far parts first, such as body, then head, then face, and give each closed shape fill="white"; any other fill is also hatched, which is for small dark parts.
  Choose the pen or brush first, thin for a picture, and a colour in the program before each draw: one call for each colour, with the same region and viewBox. Texts are typed, not drawn. If a drawing has to be done again, undo or clear it in the same window; the program need not be started again for that.`,
		func(ctx context.Context, a sketch) (tool.Result, error) {
			if len(a.Region) != 4 || a.Region[2]-a.Region[0] < 8 || a.Region[3]-a.Region[1] < 8 {
				return tool.Result{}, errors.New("draw needs region [x0, y0, x1, y1]")
			}
			for _, p := range [][]int{a.Region[:2], {a.Region[2] - 1, a.Region[3] - 1}} {
				if p[0] < 0 || p[1] < 0 || p[0] >= d.w || p[1] >= d.h {
					return tool.Result{}, fmt.Errorf("region %v is not inside the %dx%d screenshot", a.Region, d.w, d.h)
				}
			}
			w, h := float64(a.Region[2]-a.Region[0]-1), float64(a.Region[3]-a.Region[1]-1)
			var lines [][]studio.Pt
			from := ""
			if a.Picture != "" {
				p, err := s.Finder.Get(ctx, a.Picture)
				if err != nil {
					return tool.Result{}, err
				}
				lines = p.Trace(w, h, tracing)
				from = " They are from the picture " + strconv.Quote(p.Title) + "."
			} else {
				var err error
				if lines, err = studio.Strokes(a.SVG, w, h); err != nil {
					return tool.Result{}, err
				}
			}
			n, err := d.stroke(ctx, lines, a.Region[0], a.Region[1])
			return tool.Result{Text: fmt.Sprintf("Drew %d of %d lines.", n, len(lines)) + from}, err
		}, tool.Ints("region", "[x0, y0, x1, y1] in the latest full screenshot"), tool.Str("svg?", "what to draw"), tool.Str("picture?", "id from pictures, instead of svg")))
}

const (
	tracing = 22 * time.Second // at most, for the outlines of a picture
	stride  = 60.0             // the longest way in one step, so that it stays a movement
)

// stroke draws lines and says how many were finished. It stops when the user takes the mouse.
func (d *Desktop) stroke(ctx context.Context, lines [][]studio.Pt, x0, y0 int) (int, error) {
	// Finer than the screenshot, or curves get corners.
	const fine = 8
	to := func(p studio.Pt) error {
		d.cx, d.cy = x0+int(p.X), y0+int(p.Y)
		return d.in.Move(int((float64(x0)+p.X)*fine), int((float64(y0)+p.Y)*fine), d.w*fine, d.h*fine)
	}
	was, wasY, watched := 0, 0, false
	defer d.in.Button(keys.Left, false)
	for i, l := range lines {
		if err := ctx.Err(); err != nil {
			return i, err
		}
		if d.cfg.Takeover && watched {
			if x, y, ok := d.sys.Cursor(); ok && (max(x-was, was-x) > 25 || max(y-wasY, wasY-y) > 25) {
				return i, ErrTakeover
			}
		}
		if err := to(l[0]); err != nil {
			return i, err
		}
		if d.OnPoint != nil && i%4 == 0 {
			d.OnPoint(d.in.Name(), float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), false)
		}
		time.Sleep(studio.Frame / 2)
		if err := d.in.Button(keys.Left, true); err != nil {
			return i, err
		}
		time.Sleep(studio.Frame)
		at := l[0]
		if len(l) == 1 { // a dot
			l = append(l, studio.Pt{X: at.X + 1, Y: at.Y})
		}
		for _, p := range l[1:] {
			n := 1 + int(max(p.X-at.X, at.X-p.X, p.Y-at.Y, at.Y-p.Y)/stride)
			for k := 1; k <= n; k++ {
				t := float64(k) / float64(n)
				if err := to(studio.Pt{X: at.X + (p.X-at.X)*t, Y: at.Y + (p.Y-at.Y)*t}); err != nil {
					return i, err
				}
				if k == n {
					time.Sleep(studio.Pace)
				} else {
					time.Sleep(studio.Pace / 4)
				}
			}
			at = p
			if ctx.Err() != nil {
				return i, ctx.Err()
			}
		}
		if err := d.in.Button(keys.Left, false); err != nil {
			return i, err
		}
		d.in.Sync()
		was, wasY, watched = d.sys.Cursor()
	}
	return len(lines), nil
}
