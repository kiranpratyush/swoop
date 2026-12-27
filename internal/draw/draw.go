// Package draw is a plugin with which a model draws and paints by hand, with the mouse, in
// whatever program is open.
package draw

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"swoop/internal/plugin"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// Draw is the plugin that draws by hand.
type Draw struct {
	plugin.Host
	pictures *studio.Finder
	// OnPage gives the pictures of the web page in front, the largest first. It may be nil.
	OnPage func(ctx context.Context) ([]studio.Shot, error)

	bare     bool // boxes for colours take the code without its #
	toldWide bool // and that the pen is too wide for lines
	thinOK   bool // the pen was already checked to be thin for lines
	saved    palette
	traceKey string
	traced   [][]studio.Pt
}

// New draws from pictures that f keeps.
func New(f *studio.Finder) *Draw { return &Draw{pictures: f} }

func (*Draw) Name() string { return "draw" }

// Start forgets what the model was told: it may be another program now.
func (d *Draw) Start() {
	d.toldWide, d.bare, d.thinOK, d.saved, d.traceKey, d.traced = false, false, false, palette{}, "", nil
}

func (d *Draw) Tools(h plugin.Host) []tool.Tool {
	d.Host = h
	type sketch struct {
		Region, Part, Crop []int
		SVG, Picture       string
		Paint, Background  bool
		Swatches, Dialog   []int
		Hex, OK            []int
		From               int
	}
	small := map[string]bool{} // pictures that were said to be too small
	return []tool.Tool{tool.With(tool.New("draw", "Draw by hand with the mouse in the program that is open.", `
- draw moves the mouse along lines, with the button held, in any program one can draw in: Paint, a whiteboard, a drawing game. If something with an empty canvas is open, draw there and start nothing else. region is where, inside the canvas on the latest screenshot; use most of the canvas, as more detail fits. There are two ways:
  picture: a photo to draw from, as the path of a file or an id; it is drawn as an artist would who looks at it, contours first, then details. For anything that exists, such as a person, an animal, a building or a product, this comes out far better than your own svg, so begin with a photo, unless a simple or cartoon drawing is wanted. Find it with an image search in the browser, such as https://www.google.com/search?udm=2&q=... with tbs=isz:l for large ones, for the thing itself ("horse"), not for an outline of it. Click the one that shows all of it, large and sharp, before a calm background, wait until it stands large beside the others, and call draw with picture: "page" alone: that draws nothing, but takes the largest picture on the page, shows it to you and gives you its id. Then go to the canvas and draw with this id. If it cannot be taken, save it with the right mouse button and give the path of the file. What is small on the canvas can have no detail, so fill it with what matters: crop is the part of the picture to draw, in percent, with a little space around the subject. For a portrait take head and shoulders. Leave crop out if the whole scene is wanted. Afterwards part, with the same picture, region and crop, looks closer at the places that make it what it is, and puts in fine lines and shades. Name up to six in one call, each tightly but with a little space around it: first the main one, such as the face, then the small ones in it, each eye by itself, the mouth; or the dial of a watch and its hands, or the middle of a flower. This makes the likeness, so do it once for every picture that has such places.
  In colour: 1. Call draw with paint, picture, region and crop. It draws nothing and lists the few colours the picture needs. 2. Choose a round brush in the program, about a fortieth of region wide, full opacity, no fill. 3. Find where the program takes the code of a colour: often a text box marked hex or #, in a dialog behind a button such as edit colours, or beside the colours; or else three boxes for red, green and blue. Open it once to see where things are, and close it again. 4. Call draw again with the same and hex: the place of that text box, or the three places of red, green and blue in one list, [x, y, x, y, x, y]. If a button has to be clicked first to open it, give it as dialog, and if one has to be clicked to confirm, as ok. It then sets each colour and paints all coats by itself, looks whether the colour and the width are right, and says what is wrong if something is. Never type the codes yourself. Only if there is no such box, give swatches instead: the places of all the colour buttons, [x, y, x, y, ...]. If it says that it is not done, call it again with from. 5. Only then the lines: a dark colour and the thinnest pen, and draw with picture, and then with part, as above. Paint covers lines, so to colour what has only lines, paint over it and draw the lines again. This is far better than your own coloured shapes, or a fill tool, which runs out through gaps in the lines. background: paint that too, which takes longer.
  svg: from memory, for what is simple, imagined or no picture was found of: path, line, polyline, polygon, rect, circle and ellipse, with a viewBox, fitted into region. Think of what makes the thing recognisable and of its true proportions, draw contours as few long smooth paths with curves rather than out of circles and boxes, then many small details. Shapes go from back to front, and one with a fill hides what is behind it. So put the far parts first, such as body, then head, then face, and give each closed shape fill="white"; any other fill is also hatched, which is for small dark parts. To correct it, add lines with the same region and viewBox, or choose the program's eraser and draw a filled shape over what is wrong.
  Choose the pen or brush first, thin for a picture, and a colour in the program before each draw: one call for each colour, with the same region and viewBox. Texts are typed, not drawn. If a drawing has to be done again, undo or clear it in the same window; the program need not be started again for that.`,
		func(ctx context.Context, a sketch) (tool.Result, error) {
			if a.Picture == "page" {
				return d.take(ctx)
			}
			if len(a.Region) != 4 || a.Region[2]-a.Region[0] < 8 || a.Region[3]-a.Region[1] < 8 {
				return tool.Result{}, errors.New("draw needs region [x0, y0, x1, y1]")
			}
			across, down := d.Size()
			for _, p := range [][]int{a.Region[:2], {a.Region[2] - 1, a.Region[3] - 1}} {
				if p[0] < 0 || p[1] < 0 || p[0] >= across || p[1] >= down {
					return tool.Result{}, fmt.Errorf("region %v is not inside the %dx%d screenshot", a.Region, across, down)
				}
			}
			w, h := float64(a.Region[2]-a.Region[0]-1), float64(a.Region[3]-a.Region[1]-1)
			var lines [][]studio.Pt
			from := ""
			var like []byte
			if a.Picture != "" {
				p, err := d.pictures.Get(ctx, a.Picture)
				if err != nil {
					return tool.Result{}, err
				}
				if len(a.Crop) > 0 {
					if len(a.Crop) != 4 {
						return tool.Result{}, errors.New("crop needs [left, top, right, bottom] in percent of the picture")
					}
					if p, err = p.Part(a.Crop[0], a.Crop[1], a.Crop[2], a.Crop[3]); err != nil {
						return tool.Result{}, err
					}
				}
				if b := p.All().Bounds(); min(b.Dx(), b.Dy()) < least && !small[a.Picture] {
					small[a.Picture] = true
					return tool.Result{}, fmt.Errorf("nothing was drawn: what is to be drawn is only %dx%d pixels in this picture, too few for details such as eyes. Look for a larger one with an image search in the browser. If there is none, draw this one again, and it will be drawn", b.Dx(), b.Dy())
				}
				if a.Paint || len(a.Swatches)+len(a.Hex) > 0 {
					if len(a.Part) > 0 {
						return tool.Result{}, errors.New("part is for lines: leave out paint and swatches there")
					}
					pal := palette{a.Swatches, a.Dialog, a.Hex, a.OK}
					if len(pal.swatches)+len(pal.hex) == 0 && a.From > 0 {
						pal = d.saved
					}
					return d.paint(ctx, p, a.Region, pal, a.From, a.Background)
				}
				key := fmt.Sprintf("%s:%v:%v", a.Picture, a.Region, a.Crop)
				like = studio.Small(p.All())
				from = " They are from the picture " + strconv.Quote(p.Title) + ", which is shown here."
				if len(a.Part) > 0 {
					if len(a.Part)%4 != 0 || len(a.Part) > 24 {
						return tool.Result{}, errors.New("part needs [x0, y0, x1, y1], or up to six of them in one list")
					}
					var parts []studio.Box
					for q := a.Part; len(q) > 0; q = q[4:] {
						if q[2]-q[0] < 8 || q[3]-q[1] < 8 {
							return tool.Result{}, fmt.Errorf("part %v is empty or too small", q[:4])
						}
						parts = append(parts, studio.Box{X: float64(q[0] - a.Region[0]), Y: float64(q[1] - a.Region[1]), W: float64(q[2] - q[0]), H: float64(q[3] - q[1])})
					}
					done := d.traced
					if d.traceKey != key {
						done = p.Trace(w, h, tracing)
						d.traceKey, d.traced = key, done
					}
					more, seen := p.Closer(w, h, parts, done, closer)
					if len(more) == 0 {
						return tool.Result{}, errors.New("there is nothing more to draw in this part: region and crop have to be those of the whole drawing, and part lie on the picture in it")
					}
					d.traced = append(d.traced, more...)
					lines, like = more, studio.Small(seen)
				} else {
					lines = p.Trace(w, h, tracing)
					d.traceKey, d.traced = key, slices.Clone(lines)
					from += " Now look closer with part at what makes it what it is, such as a face and each eye in it. If there is no such place, it is done."
				}
			} else {
				var err error
				if lines, err = studio.Strokes(a.SVG, w, h); err != nil {
					return tool.Result{}, err
				}
			}
			if a.Picture != "" && len(lines) > 0 {
				if len(a.Part) == 0 || !d.thinOK {
					if p := probe(lines, 20); len(p) >= 2 {
						if err := d.thinPen(ctx, p, a.Region[0], a.Region[1]); err != nil {
							return tool.Result{}, err
						}
						d.thinOK = true
					}
				}
				n, err := d.stroke(ctx, lines, a.Region[0], a.Region[1], studio.Near)
				return tool.Result{Text: fmt.Sprintf("Drew %d of %d lines.", n, len(lines)) + from, Image: like}, err
			}
			n, err := d.stroke(ctx, lines, a.Region[0], a.Region[1], studio.Near)
			return tool.Result{Text: fmt.Sprintf("Drew %d of %d lines.", n, len(lines)) + from, Image: like}, err
		}, tool.Ints("region?", "[x0, y0, x1, y1] in the latest full screenshot"), tool.Str("svg?", "what to draw"), tool.Str("picture?", "file or id of a photo, or page to take the one on the web page in front; instead of svg"), tool.Ints("crop?", "[left, top, right, bottom] in percent of the picture: draw only this part of it"), tool.Bool("paint?", "in colour: list the colours that are needed, or paint with swatches"), tool.Ints("swatches?", "[x, y, x, y, ...] the colour buttons of the program on the screenshot"), tool.Ints("hex?", "[x, y] the text box that takes the code of a colour, or [x, y, x, y, x, y] those for red, green and blue"), tool.Ints("dialog?", "[x, y] what opens the dialog with that box, if it is not always there"), tool.Ints("ok?", "[x, y] what confirms that dialog, if Return does not"), tool.Int("from?", "the coat to go on with"), tool.Bool("background?", "paint the background too"), tool.Ints("part?", "[x0, y0, x1, y1] on the screenshot, or several of these in one list: add detail only there")), tool.Traits{Changes: true, Hands: true})}
}

// take keeps the largest picture on the web page in front, to be drawn once the canvas is.
func (d *Draw) take(ctx context.Context) (tool.Result, error) {
	const how = ". Save the picture as a file instead, with the right mouse button, and give its path"
	if d.OnPage == nil {
		return tool.Result{}, errors.New("there is no browser to take a picture from" + how)
	}
	shots, err := d.OnPage(ctx)
	if err != nil {
		return tool.Result{}, fmt.Errorf("%w%s", err, how)
	}
	for _, s := range shots {
		var p *studio.Picture
		var err error
		if len(s.Data) > 0 {
			p, err = d.pictures.Take(s.Data, s.Title, s.From)
		} else if s.URL != "" {
			p, err = d.pictures.Get(ctx, s.URL)
			if err == nil && p.Title == "" {
				p.Title = s.Title
			}
		}
		if p == nil || err != nil {
			continue
		}
		b := p.All().Bounds()
		w, h := max(p.W, b.Dx()), max(p.H, b.Dy())
		say := fmt.Sprintf("Took the picture shown here: id %s, %q, %dx%d pixels. Nothing is drawn yet.", p.ID, p.Title, w, h)
		if min(w, h) < least {
			say += " It is too small for details: click a picture on the page so that it is shown large, wait for it, and take that one."
		}
		return tool.Result{Text: say, Image: studio.Small(p.All())}, nil
	}
	return tool.Result{}, errors.New("this page shows no picture that could be taken" + how)
}

const (
	tracing  = 36 * time.Second // at most, for the outlines of a picture
	closer   = 16 * time.Second // at most, for all the parts that it looks closer at in one call
	painting = 30 * time.Second // at most, for one colour
	colours  = 8                // of what is in front
	least    = 400              // pixels that a picture, or the crop of it, needs for fine details
)

// Pause is a variable for tests, whose programs are never slow.
var Pause = time.Sleep

// stroke draws lines and says how many were finished. It stops when the user takes the mouse.
func (d *Draw) stroke(ctx context.Context, lines [][]studio.Pt, x0, y0 int, near float64) (int, error) {
	pen := d.Pen()
	to := func(p studio.Pt) error { return pen.To(float64(x0)+p.X, float64(y0)+p.Y) }
	defer pen.Down(false)
	looked := time.Now()
	shown := looked
	for i, l := range lines {
		if len(l) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return i, err
		}
		if err := to(l[0]); err != nil {
			return i, err
		}
		if i == 0 || time.Since(shown) > 50*time.Millisecond {
			pen.Shown()
			shown = time.Now()
		}
		Pause(studio.Frame / 2)
		if err := pen.Down(true); err != nil {
			return i, err
		}
		Pause(studio.Frame)
		at := l[0]
		if len(l) == 1 { // a dot
			l = append(l, studio.Pt{X: at.X + 1, Y: at.Y})
		}
		for _, p := range studio.Firm(l, near)[1:] {
			n := 1 + int(max(p.X-at.X, at.X-p.X, p.Y-at.Y, at.Y-p.Y)/studio.Stride)
			for k := 1; k <= n; k++ {
				t := float64(k) / float64(n)
				if err := to(studio.Pt{X: at.X + (p.X-at.X)*t, Y: at.Y + (p.Y-at.Y)*t}); err != nil {
					return i, err
				}
				if k == n {
					Pause(studio.Pace)
				} else {
					Pause(studio.Pace / 4)
				}
			}
			at = p
			if ctx.Err() != nil {
				return i, ctx.Err()
			}
			if now := time.Now(); now.Sub(shown) > 50*time.Millisecond {
				pen.Shown()
				shown = now
			}
			if time.Since(looked) > 100*time.Millisecond { // a long line keeps the mouse for seconds
				looked = time.Now()
				pen.Sync()
				if err := pen.Taken(); err != nil {
					return i, err
				}
			}
		}
		if err := pen.Down(false); err != nil {
			return i, err
		}
		pen.Sync()
		if err := pen.Taken(); err != nil {
			return i, err
		}
	}
	return len(lines), nil
}
