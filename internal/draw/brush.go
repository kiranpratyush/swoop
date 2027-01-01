package draw

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/sketch"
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

func shade(code string) color.RGBA {
	n, _ := strconv.ParseUint(strings.TrimPrefix(code, "#"), 16, 32)
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}

// mix gives the program a colour by its code.
func (d *Draw) mix(ctx context.Context, by palette, code string) error {
	click := func(at []int, then screen.Settle) error {
		if err := d.Click(at); err != nil {
			return err
		}
		d.Bare()
		return d.Rest(ctx, then)
	}
	if len(by.dialog) > 0 {
		if err := click(by.dialog, plugin.Opening); err != nil {
			return err
		}
	}
	parts := []string{code}
	if len(by.hex) == 6 { // red, green and blue each have a box
		c := shade(code)
		parts = []string{strconv.Itoa(int(c.R)), strconv.Itoa(int(c.G)), strconv.Itoa(int(c.B))}
	}
	for i, s := range parts {
		if err := click(by.hex[2*i:2*i+2], plugin.Opening); err != nil {
			return err
		}
		if err := d.Press(ctx, "ctrl+a"); err != nil { // the old code goes
			return err
		}
		if _, err := d.Type(ctx, s); err != nil {
			return err
		}
	}
	if len(by.ok) > 0 {
		return click(by.ok, plugin.Opening)
	}
	if err := d.Press(ctx, "Return"); err != nil {
		return err
	}
	return d.Rest(ctx, plugin.Opening)
}

// paint puts on the colours of a picture, one coat after the other. It picks them itself, and
// looks at the first stroke of each: only what is on the screen says how wide the brush is
// and whether the colour was taken.
func (d *Draw) paint(ctx context.Context, p *sketch.Picture, region []int, by palette, from int, background bool) (tool.Result, error) {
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
		if !slices.ContainsFunc(shades, func(s sketch.Shade) bool { return s.Behind }) {
			say += ". The subject does not stand out from its background in this picture, so the painting will be patchy: another one, before a plain background, comes out far better"
		}
		return tool.Result{Text: say + fmt.Sprintf(". Now choose a brush about %.0f pixels wide on the screenshot, find out where the program takes the code of a colour, and call draw again with hex, or with swatches if it takes none.", guess), Image: sketch.Small(flat)}, nil
	}
	if len(by.dialog) != 0 && len(by.dialog) != 2 || len(by.ok) != 0 && len(by.ok) != 2 || len(by.hex) != 0 && len(by.hex) != 2 && len(by.hex) != 6 {
		return tool.Result{}, errors.New("dialog, hex and ok are places on the screenshot: [x, y]; hex may also be three, for red, green and blue")
	}
	if len(swatches)%2 != 0 {
		return tool.Result{}, errors.New("swatches needs pairs: [x, y, x, y, ...]")
	}
	f, err := d.Grab(ctx)
	if err != nil {
		return tool.Result{}, err
	}
	across, down := d.Size()
	var has []color.RGBA
	for s := swatches; len(s) > 0; s = s[2:] {
		if s[0] < 0 || s[1] < 0 || s[0] >= across || s[1] >= down {
			return tool.Result{}, fmt.Errorf("swatch %v is outside the screenshot", s[:2])
		}
		has = append(has, d.around(f, float64(s[0]), float64(s[1])))
	}
	best := func(c color.RGBA) (at int) {
		for i := range has {
			if sketch.Strays(has[i], c) < sketch.Strays(has[at], c) {
				at = i
			}
		}
		return at
	}
	var lack []string
	for _, k := range coats {
		if typed {
			break // it can have any colour
		}
		if b := has[best(shades[k].Colour())]; sketch.Unlike(b, shades[k].Colour()) > other {
			lack = append(lack, fmt.Sprintf("%s (the nearest is %s)", shades[k].Hex, hex(b)))
		}
	}
	made := ""
	if len(lack) > 0 {
		made = " Among the swatches there is no colour like " + strings.Join(lack, ", ") + ", so the nearest were used, as one does with few paints. Only if the program also takes codes of colours, and the user wants it closer, paint again with hex."
	}
	d.saved = by
	d.thinOK = false // painting uses a broad brush; lines afterwards need a thin pen again
	type group struct {
		ks     []int
		want   color.RGBA
		swatch int
		behind bool
	}
	var groups []group
	for _, k := range coats {
		want := shades[k].Colour()
		if typed {
			groups = append(groups, group{ks: []int{k}, want: want, behind: shades[k].Behind})
			continue
		}
		at := best(want)
		merged := false
		for j := range groups {
			if groups[j].behind == shades[k].Behind && groups[j].swatch == at {
				groups[j].ks = append(groups[j].ks, k)
				merged = true
				break
			}
		}
		if !merged {
			groups = append(groups, group{ks: []int{k}, want: has[at], swatch: at, behind: shades[k].Behind})
		}
	}
	began, wide := time.Now(), guess
	if from > len(groups) {
		return tool.Result{Text: fmt.Sprintf("It is done already: there are only %d coats.", len(groups))}, nil
	}
	from = max(from, 1)
	measured := false
	for i := from - 1; i < len(groups); i++ {
		if time.Since(began) > perCall {
			return tool.Result{Text: fmt.Sprintf("Not done: %d of %d coats are on. Call this again with from: %d.%s", i, len(groups), i+1, made)}, nil
		}
		g := groups[i]
		want := g.want
		ls, _ := p.PaintGroup(w, h, colours, g.ks, wide, painting)
		if len(ls) == 0 {
			continue
		}
		var m mark
		codes := []string{hex(want), hex(want)[1:]} // some boxes want it without its #
		if len(by.hex) == 6 {
			codes = codes[:1] // red, green and blue numbers have no #
		} else if d.bare {
			codes = codes[1:]
		}
		for n, code := range codes {
			if typed {
				if err := d.mix(ctx, by, code); err != nil {
					return tool.Result{}, err
				}
			} else {
				want = has[g.swatch]
				if err := d.Click(swatches[2*g.swatch : 2*g.swatch+2]); err != nil {
					return tool.Result{}, err
				}
				d.Rest(ctx, plugin.Soon)
			}
			if m, err = d.try(ctx, probe(ls, 2*guess), region[0], region[1]); err != nil {
				return tool.Result{}, err
			}
			if !typed && m.ok && tint(m.got, want, m.was) { // its ink is not quite what the button shows
				want = m.got
				has[g.swatch] = m.got
			}
			if !typed || m.ok && sketch.Unlike(m.got, want) <= other || !m.ok && sketch.Unlike(m.was, want) <= other {
				if typed && len(by.hex) == 2 && m.ok && len(codes) == 2 {
					d.bare = n == 1
				}
				break
			}
			if m.ok { // that stroke was only to see
				if err := d.Press(ctx, "ctrl+z"); err != nil {
					return tool.Result{}, err
				}
				d.Rest(ctx, plugin.Soon)
			}
		}
		switch {
		case !m.ok && sketch.Unlike(m.was, want) > other:
			return tool.Result{}, errors.New("a stroke was made, but nothing new showed. Look at the screen: is a dialog still open, is a brush chosen, is region on the canvas, and does the program take the colour?")
		case m.ok && sketch.Unlike(m.got, want) > other:
			how := "the button that was clicked shows"
			if typed {
				how = "what was typed is"
			}
			return tool.Result{}, fmt.Errorf("coat %d was stopped after one stroke: it came out as %s, though %s %s. Look at the screen, choose a plain brush with full opacity, see that the places given are those for the colour of the brush, and call this again with from: %d", i+1, hex(m.got), how, hex(want), i+1)
		case m.ok && !measured && (m.wide < guess/2.5 || m.wide > 3*guess):
			return tool.Result{}, fmt.Errorf("stopped after one stroke, which may stay as it is: the brush is %.0f pixels wide on the screen, and about %.0f is needed. Set its size, and call this again with from: %d", m.wide, guess, i+1)
		}
		if m.ok && !measured {
			wide, measured = m.wide, true
			ls, _ = p.PaintGroup(w, h, colours, g.ks, wide, painting)
		}
		if n, err := d.stroke(ctx, ls, region[0], region[1], sketch.Loose(wide)); err != nil {
			return tool.Result{Text: fmt.Sprintf("Painted %d of %d strokes of coat %d.", n, len(ls), i+1)}, err
		}
	}
	// Switch back to a dark colour automatically so lines drawn over the paint do not end up
	// in the last coat's pale colour.
	darkSet := ""
	dark := color.RGBA{17, 17, 17, 255}
	if typed {
		code := hex(dark)
		if d.bare && len(by.hex) == 2 {
			code = code[1:]
		}
		if d.mix(ctx, by, code) == nil {
			darkSet = ", and a dark colour is set"
		}
	} else if len(has) > 0 {
		at := best(dark)
		if d.Click(swatches[2*at:2*at+2]) == nil {
			d.Rest(ctx, plugin.Soon)
			darkSet = ", and a dark colour is set"
		}
	}
	return tool.Result{Text: fmt.Sprintf("All %d coats are on%s. Now choose the thinnest pen, and draw the lines over it: draw with the same picture, region and crop, without paint, swatches and hex.%s", len(groups), darkSet, made)}, nil
}

// thinPen draws the first line of a picture, and says so if the pen is too wide for the rest.
func (d *Draw) thinPen(ctx context.Context, l []sketch.Pt, x0, y0 int) error {
	m, err := d.try(ctx, l, x0, y0)
	if err != nil || !m.ok || m.wide <= hair || d.toldWide {
		return err
	}
	d.toldWide = true
	return fmt.Errorf("stopped after one line: the pen is %.0f pixels wide on the screen, which would make blots of the details. Undo that line, choose the thinnest pen, and draw again. If this is the thinnest, draw again all the same", m.wide)
}

// tint reports whether got is a lighter or see-through form of ink on the ground that was.
func tint(got, ink, was color.RGBA) bool {
	for t := 0.3; t < 1.01; t += 0.1 {
		at := func(a, b uint8) uint8 { return uint8(float64(a)*(1-t) + float64(b)*t) }
		if sketch.Unlike(got, color.RGBA{at(was.R, ink.R), at(was.G, ink.G), at(was.B, ink.B), 255}) <= other {
			return true
		}
	}
	return false
}

// probe is a straight piece out of the middle of what will be drawn anyway, long enough to see
// how wide the pen is. Without one it is the longest there is.
func probe(ls [][]sketch.Pt, enough float64) (best []sketch.Pt) {
	most := -1.0
	for _, l := range ls {
		for i := range l[1:] {
			if n := math.Hypot(l[i+1].X-l[i].X, l[i+1].Y-l[i].Y); n > most {
				if best, most = l[i:i+2], n; n >= max(20, enough) {
					return best
				}
			}
		}
	}
	if len(best) == 0 && len(ls) > 0 {
		return ls[0]
	}
	return best
}

type mark struct {
	wide     float64 // in pixels of the screenshot
	got, was color.RGBA
	ok       bool // something showed
}

// try draws one line and looks what it left on the screen.
func (d *Draw) try(ctx context.Context, l []sketch.Pt, x0, y0 int) (m mark, err error) {
	if len(l) == 0 {
		return m, nil
	}
	before, err := d.Grab(ctx)
	if err != nil {
		return m, err
	}
	before = before.Clone()
	if _, err := d.stroke(ctx, [][]sketch.Pt{l}, x0, y0, sketch.Near); err != nil {
		return m, err
	}
	Pause(200 * time.Millisecond) // it may be shown late
	after, err := d.Grab(ctx)
	if err != nil || after.W != before.W || after.H != before.H {
		return m, err
	}
	at := func(p sketch.Pt) sketch.Pt { return sketch.Pt{X: p.X + float64(x0), Y: p.Y + float64(y0)} }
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
func (d *Draw) measure(before, after *screen.Frame, a, b sketch.Pt) (m mark) {
	long := math.Hypot(b.X-a.X, b.Y-a.Y)
	if long < 1 {
		return m
	}
	u, v := (b.X-a.X)/long, (b.Y-a.Y)/long
	const step = 0.5
	var wides []float64
	var got, was []color.RGBA
	for _, t := range []float64{0.3, 0.4, 0.5, 0.6, 0.7} {
		x, y := a.X+(b.X-a.X)*t, a.Y+(b.Y-a.Y)*t
		new := func(o float64) bool {
			return sketch.Unlike(d.colourAt(before, x-v*o, y+u*o), d.colourAt(after, x-v*o, y+u*o)) > 0.03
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
		got, was = append(got, d.colourAt(after, x, y)), append(was, d.colourAt(before, x, y))
	}
	if len(wides) < 3 {
		m.was = d.colourAt(before, (a.X+b.X)/2, (a.Y+b.Y)/2)
		return m
	}
	slices.Sort(wides)
	m.wide, m.ok, m.got, m.was = wides[len(wides)/2], true, typical(got), typical(was)
	return m
}

// typical is the one of some colours that is most like all others, so that a line which was
// there before, or the edge of a button, does not count.
func typical(cs []color.RGBA) (best color.RGBA) {
	least := math.Inf(1)
	for _, a := range cs {
		sum := 0.0
		for _, b := range cs {
			sum += sketch.Unlike(a, b)
		}
		if sum < least {
			best, least = a, sum
		}
	}
	return best
}

// around is the colour of a button at a place.
func (d *Draw) around(f *screen.Frame, x, y float64) color.RGBA {
	var cs []color.RGBA
	for v := -2.0; v <= 2; v += 2 {
		for u := -2.0; u <= 2; u += 2 {
			cs = append(cs, d.colourAt(f, x+u, y+v))
		}
	}
	return typical(cs)
}

// colourAt is the colour of a place on the screenshot.
func (d *Draw) colourAt(f *screen.Frame, x, y float64) color.RGBA {
	w, h := d.Size()
	px := min(max(int(x*float64(f.W)/float64(w)), 0), f.W-1)
	py := min(max(int(y*float64(f.H)/float64(h)), 0), f.H-1)
	q := f.Pix[py*f.Stride+4*px:]
	if f.RGB {
		return color.RGBA{q[0], q[1], q[2], 255}
	}
	return color.RGBA{q[2], q[1], q[0], 255}
}

func hex(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
