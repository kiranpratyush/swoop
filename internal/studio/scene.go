// Package studio makes things to look at: presentations, diagrams, charts, posters. What it
// is given is plain text that any model can write (Markdown, with Mermaid for diagrams);
// arranging, colouring, finding pictures and writing the file is done here, in one go. It
// knows nothing of models or desktops.
package studio

import (
	"fmt"
	"image/color"
	"math"
)

type Pt struct{ X, Y float64 }

type Box struct{ X, Y, W, H float64 }

func (b Box) in(d float64) Box { return Box{b.X + d, b.Y + d, b.W - 2*d, b.H - 2*d} }
func (b Box) mid() Pt          { return Pt{b.X + b.W/2, b.Y + b.H/2} }
func (b Box) right() float64   { return b.X + b.W }
func (b Box) bottom() float64  { return b.Y + b.H }

// Ink is a colour and how much it covers.
type Ink struct {
	R, G, B uint8
	A       float64
}

func (i Ink) hex() string        { return fmt.Sprintf("%02X%02X%02X", i.R, i.G, i.B) }
func (i Ink) thin(a float64) Ink { i.A = a; return i }
func (i Ink) none() bool         { return i.A <= 0 }
func (i Ink) rgba() color.RGBA {
	a := i.A
	return color.RGBA{uint8(float64(i.R) * a), uint8(float64(i.G) * a), uint8(float64(i.B) * a), uint8(255 * a)}
}
func (i Ink) over(back Ink) Ink { return back.mix(i.thin(1), i.A) }
func (i Ink) mix(o Ink, t float64) Ink {
	f := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-t) + float64(b)*t)) }
	return Ink{f(i.R, o.R), f(i.G, o.G), f(i.B, o.B), i.A*(1-t) + o.A*t}
}

type kind int

const (
	rect kind = iota
	oval
	path // Segs, in the coordinates of the page
	words
	photo
)

// seg is one piece of a path: M and L use P[0], C all three, Z none.
type seg struct {
	op byte
	p  [3]Pt
}

type align int

const (
	left align = iota
	center
	right
)

// run is a piece of text in one style.
type run struct {
	text               string
	bold, italic, code bool
	ink                Ink // the paragraph's if it covers nothing
	link               string
	icon               string // instead of text
}

type para struct {
	runs   []run
	size   float64
	ink    Ink
	align  align
	lead   float64 // line height as a multiple of size
	gap    float64 // above, unless it is the first
	bullet bool
	mark   Ink     // of the bullet
	head   bool    // in the typeface of headings
	level  int     // below other points
	deep   float64 // how far it is set in for that
}

// shape is one thing on a page. There is one list of them for every kind of file.
type shape struct {
	kind
	Box
	round    float64
	fill     Ink
	to       *Ink // fades into this
	down     bool // from top to bottom rather than from left to right
	radial   bool // or from the middle outwards
	line     Ink
	width    float64
	dash     bool
	blunt    bool // lines end round
	still    bool // only decoration, not to be picked up by accident
	segs     []seg
	from, at bool // arrow heads at the start and at the end
	shadow   bool
	text     []para
	middle   bool // text centred from top to bottom
	bottom   bool // or at the bottom
	pic      *Picture
	whole    bool // show all of the picture instead of filling the box
	title    bool
	role     role  // what part of a layout it fills
	hold     *hold // which place of a template it fills
	given    bool  // it is the template's own, and only shown
	name     string
	step     int // things appear in this order; 0 is there from the start
}

// role is what a text is to its page, so that a layout can say how it looks and where it is.
type role int

const (
	loose role = iota
	subtitle
	mainText
	footer
)

type page struct {
	w, h   float64
	cover  bool
	on     *layout // of a template
	ground Ink
	shapes []shape
	notes  string
	title  string
}

func (p *page) add(s ...shape) { p.shapes = append(p.shapes, s...) }

func move(x, y float64) seg { return seg{'M', [3]Pt{{x, y}}} }
func line(x, y float64) seg { return seg{'L', [3]Pt{{x, y}}} }
func bend(a, b, c Pt) seg   { return seg{'C', [3]Pt{a, b, c}} }

var shut = seg{op: 'Z'}

// ends gives the two ends of a path and the points before them, for arrow heads.
func ends(s []seg) (from, next, before, to Pt) {
	var all []Pt
	for _, g := range s {
		switch g.op {
		case 'M', 'L':
			all = append(all, g.p[0])
		case 'C':
			all = append(all, g.p[0], g.p[1], g.p[2])
		}
	}
	if len(all) < 2 {
		return
	}
	n := len(all)
	next, before = all[1], all[n-2]
	for i := 1; i < n && dist(all[0], next) < 1; i++ {
		next = all[i]
	}
	for i := n - 2; i >= 0 && dist(all[n-1], before) < 1; i-- {
		before = all[i]
	}
	return all[0], next, before, all[n-1]
}

func dist(a, b Pt) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

func bounds(s []seg) Box {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, g := range s {
		n := map[byte]int{'M': 1, 'L': 1, 'C': 3}[g.op]
		for _, p := range g.p[:n] {
			x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
		}
	}
	return Box{x0, y0, x1 - x0, y1 - y0}
}
