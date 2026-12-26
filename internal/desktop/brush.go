package desktop

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
	"time"

	"swoop/internal/keys"
	"swoop/internal/screen"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

const (
	other   = 0.1              // colours less alike than this are not the same one
	broad   = 45               // how many brushes fit side by side in what is painted
	hair    = 4.5              // the widest pen that lines of a picture can be drawn with
	perCall = 40 * time.Second // of painting, after which no further coat is begun
)

// palette is how the program takes a colour: by a click on one of its buttons, or by its
// code, typed into a text box. That may be in a dialog, with something that opens it and
// something that confirms.
type palette struct{ swatches, dialog, hex, ok []int }

// mix gives the program a colour by its code.
func (d *Desktop) mix(ctx context.Context, by palette, code string) error {
	click := func(at []int, then screen.Settle) error {
		if err := d.point(at); err != nil {
			return err
		}
		if err := d.in.Click(keys.Left, 1, 0); err != nil {
			return err
		}
		d.ignore(d.cx, d.cy)
		_, _, err := d.eye.WaitSettled(ctx, then, nil)
		return err
	}
	press := func(s string) error {
		c, err := keys.ParseCombo(s)
		if err != nil {
			return err
		}
		return d.in.Press(ctx, c, 0)
	}
	if len(by.dialog) > 0 {
		if err := click(by.dialog, fieldOpens); err != nil {
			return err
		}
	}
	if err := click(by.hex, fieldOpens); err != nil {
		return err
	}
	if err := press("ctrl+a"); err != nil { // the old code goes
		return err
	}
	if _, err := d.typeOut(ctx, code); err != nil {
		return err
	}
	if len(by.ok) > 0 {
		return click(by.ok, fieldOpens)
	}
	if err := press("Return"); err != nil {
		return err
	}
	_, _, err := d.eye.WaitSettled(ctx, fieldOpens, nil)
	return err
}

// paint puts on the colours of a picture, one coat after the other. It picks them itself, and
// looks at the first stroke of each: only what is on the screen says how wide the brush is
// and whether the colour was taken.
func (d *Desktop) paint(ctx context.Context, p *studio.Picture, region []int, by palette, from int, background bool) (tool.Result, error) {
	swatches := by.swatches
	w, h := float64(region[2]-region[0]-1), float64(region[3]-region[1]-1)
	shades, flat := p.Shades(w, h, colours)
	var coats []int
	for i, s := range shades {
		if !s.Behind || background {
			coats = append(coats, i)
		}
	}
	if len(coats) == 0 {
		for i := range shades {
			coats = append(coats, i)
		}
	}
	guess := max(4, w/broad)
	typed := len(by.hex) > 0
	if !typed && len(swatches) == 0 {
		say := "Nothing is drawn yet. The picture in few colours is shown here. These are needed:"
		for i, k := range coats {
			say += fmt.Sprintf(" %d: %s", i+1, shades[k].Hex)
		}
		if !slices.ContainsFunc(shades, func(s studio.Shade) bool { return s.Behind }) {
			say += ". The subject does not stand out from its background in this picture, so the painting will be patchy: another one, before a plain background, comes out far better"
		}
		return tool.Result{Text: say + fmt.Sprintf(". Now choose a brush about %.0f pixels wide on the screenshot, find out where the program takes the code of a colour, and call draw again with hex, or with swatches if it takes none.", guess), Image: studio.Small(flat)}, nil
	}
	for _, at := range [][]int{by.dialog, by.hex, by.ok} {
		if len(at) != 0 && len(at) != 2 {
			return tool.Result{}, errors.New("dialog, hex and ok are places on the screenshot: [x, y]")
		}
	}
	if len(swatches)%2 != 0 {
		return tool.Result{}, errors.New("swatches needs pairs: [x, y, x, y, ...]")
	}
	f, err := d.eye.Grab(ctx)
	if err != nil {
		return tool.Result{}, err
	}
	var has []color.RGBA
	for s := swatches; len(s) > 0; s = s[2:] {
		if s[0] < 0 || s[1] < 0 || s[0] >= d.w || s[1] >= d.h {
			return tool.Result{}, fmt.Errorf("swatch %v is outside the screenshot", s[:2])
		}
		has = append(has, d.colourAt(f, float64(s[0]), float64(s[1])))
	}
	best := func(c color.RGBA) (at int) {
		for i := range has {
			if studio.Strays(has[i], c) < studio.Strays(has[at], c) {
				at = i
			}
		}
		return at
	}
	var lack []string
	for _, k := range coats {
		if typed {
			break
		}
		if b := has[best(shades[k].Colour())]; studio.Unlike(b, shades[k].Colour()) > other {
			lack = append(lack, fmt.Sprintf("%s (the nearest is %s)", shades[k].Hex, hex(b)))
		}
	}
	if len(lack) > 0 && !d.makesDo {
		d.makesDo = true
		return tool.Result{}, fmt.Errorf("nothing was painted: among the swatches there is no colour like %s. If the program has a text box for the code of a colour, also in a dialog, call this with hex instead of swatches. If it has none, call this again as it was, and the nearest ones are used", strings.Join(lack, ", "))
	}
	began, wide := time.Now(), guess
	from = min(max(from, 1), len(coats))
	for i := from - 1; i < len(coats); i++ {
		if time.Since(began) > perCall {
			return tool.Result{Text: fmt.Sprintf("Not done: %d of %d coats are on. Call this again with from: %d.", i, len(coats), i+1)}, nil
		}
		want := shades[coats[i]].Colour()
		ls, _ := p.Paint(w, h, colours, coats[i], wide, painting)
		if len(ls) == 0 {
			continue
		}
		var m mark
		// Some boxes want the code without its #.
		for _, code := range []string{hex(want), hex(want)[1:]} {
			if typed {
				if err := d.mix(ctx, by, code); err != nil {
					return tool.Result{}, err
				}
			} else {
				at := best(want)
				want = has[at]
				if err := d.point(swatches[2*at : 2*at+2]); err != nil {
					return tool.Result{}, err
				}
				if err := d.in.Click(keys.Left, 1, 0); err != nil {
					return tool.Result{}, err
				}
				d.eye.WaitSettled(ctx, betweenActions, nil)
			}
			if m, err = d.try(ctx, ls[0][:2], region[0], region[1]); err != nil {
				return tool.Result{}, err
			}
			if !typed || m.ok && studio.Unlike(m.got, want) <= other || !m.ok && studio.Unlike(m.was, want) <= other {
				break
			}
		}
		switch {
		case !m.ok && studio.Unlike(m.was, want) > other:
			return tool.Result{}, errors.New("a stroke was made, but nothing new showed. Look at the screen: is a dialog still open, is a brush chosen, is region on the canvas, and does the program take the colour?")
		case m.ok && studio.Unlike(m.got, want) > other:
			how := "the button that was clicked shows"
			if typed {
				how = "what was typed is"
			}
			return tool.Result{}, fmt.Errorf("coat %d was stopped after one stroke: it came out as %s, though %s %s. Look at the screen, choose a plain brush with full opacity, see that the places given are those for the colour of the brush, and call this again with from: %d", i+1, hex(m.got), how, hex(want), i+1)
		case m.ok && i == from-1 && (m.wide < guess/2.5 || m.wide > 3*guess):
			return tool.Result{}, fmt.Errorf("stopped after one stroke, which may stay as it is: the brush is %.0f pixels wide on the screen, and about %.0f is needed. Set its size, and call this again with from: %d", m.wide, guess, i+1)
		}
		if m.ok && i == from-1 {
			wide = m.wide
			ls, _ = p.Paint(w, h, colours, coats[i], wide, painting)
		}
		if n, err := d.stroke(ctx, ls, region[0], region[1], studio.Loose(wide)); err != nil {
			return tool.Result{Text: fmt.Sprintf("Painted %d of %d strokes of coat %d.", n, len(ls), i+1)}, err
		}
	}
	return tool.Result{Text: fmt.Sprintf("All %d coats are on. Now choose a dark colour and the thinnest pen, and draw the lines over it: draw with the same picture, region and crop, without paint, swatches and hex.", len(coats))}, nil
}

// thinPen draws the first line of a picture, and says so if the pen is too wide for the rest.
func (d *Desktop) thinPen(ctx context.Context, l []studio.Pt, x0, y0 int) error {
	m, err := d.try(ctx, l, x0, y0)
	if err != nil || !m.ok || m.wide <= hair || d.toldWide {
		return err
	}
	d.toldWide = true
	return fmt.Errorf("stopped after one line: the pen is %.0f pixels wide on the screen, which would make blots of the details. Undo that line, choose the thinnest pen, and draw again. If this is the thinnest, draw again all the same", m.wide)
}

type mark struct {
	wide     float64 // in pixels of the screenshot
	got, was color.RGBA
	ok       bool // something showed
}

// try draws one line and looks what it left on the screen.
func (d *Desktop) try(ctx context.Context, l []studio.Pt, x0, y0 int) (m mark, err error) {
	before, err := d.eye.Grab(ctx)
	if err != nil {
		return m, err
	}
	before = before.Clone()
	if _, err := d.stroke(ctx, [][]studio.Pt{l}, x0, y0, studio.Near); err != nil {
		return m, err
	}
	pause(200 * time.Millisecond) // it may be shown late
	after, err := d.eye.Grab(ctx)
	if err != nil || after.W != before.W || after.H != before.H {
		return m, err
	}
	at := func(p studio.Pt) studio.Pt { return studio.Pt{X: p.X + float64(x0), Y: p.Y + float64(y0)} }
	a, b := at(l[0]), at(l[len(l)-1])
	long := 0.0
	for i := range l[1:] {
		if n := math.Hypot(l[i+1].X-l[i].X, l[i+1].Y-l[i].Y); n > long {
			a, b, long = at(l[i]), at(l[i+1]), n
		}
	}
	return d.measure(before, after, a, b), nil
}

// measure compares the screen before and after a stroke from a to b, across it in some places.
func (d *Desktop) measure(before, after *screen.Frame, a, b studio.Pt) (m mark) {
	long := math.Hypot(b.X-a.X, b.Y-a.Y)
	if long < 1 {
		return m
	}
	u, v := (b.X-a.X)/long, (b.Y-a.Y)/long
	const step = 0.5
	var wides []float64
	for _, t := range []float64{0.3, 0.4, 0.5, 0.6, 0.7} {
		x, y := a.X+(b.X-a.X)*t, a.Y+(b.Y-a.Y)*t
		new := func(o float64) bool {
			return studio.Unlike(d.colourAt(before, x-v*o, y+u*o), d.colourAt(after, x-v*o, y+u*o)) > 0.03
		}
		if !new(0) {
			continue
		}
		wide := step
		for _, way := range []float64{-step, step} {
			for o := way; math.Abs(o) < 150 && new(o); o += way {
				wide += step
			}
		}
		wides = append(wides, wide)
		m.got, m.was = d.colourAt(after, x, y), d.colourAt(before, x, y)
	}
	if len(wides) < 3 {
		m.was = d.colourAt(before, (a.X+b.X)/2, (a.Y+b.Y)/2)
		return m
	}
	slices.Sort(wides)
	m.wide, m.ok = wides[len(wides)/2], true
	return m
}

// colourAt is the colour of a place on the screenshot.
func (d *Desktop) colourAt(f *screen.Frame, x, y float64) color.RGBA {
	px := min(max(int(x*float64(f.W)/float64(d.w)), 0), f.W-1)
	py := min(max(int(y*float64(f.H)/float64(d.h)), 0), f.H-1)
	q := f.Pix[py*f.Stride+4*px:]
	if f.RGB {
		return color.RGBA{q[0], q[1], q[2], 255}
	}
	return color.RGBA{q[2], q[1], q[0], 255}
}

func hex(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
