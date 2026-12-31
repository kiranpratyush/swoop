package sketch

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	xdraw "golang.org/x/image/draw"
)

// A Shade is one of the few flat colours that a picture is painted with.
type Shade struct {
	Hex    string
	Share  float64 // of the picture
	Behind bool    // it is the background
	lab    [3]float64
}

// fewTones is a picture made of few colours only.
type fewTones struct {
	w, h   int
	s      float64 // points to a cell
	x, y   float64 // where it begins
	of     []int   // the shade of each cell
	shades []Shade // in the order to paint them, the background first
}

// Shades says which colours to paint the picture with in a w by h area, and shows the result.
func (p *Picture) Shades(w, h float64, n int) ([]Shade, image.Image) {
	f := p.fewTones(w, h, n)
	m := image.NewRGBA(image.Rect(0, 0, f.w, f.h))
	for i, k := range f.of {
		r, g, b := unlab(f.shades[k].lab)
		m.SetRGBA(i%f.w, i/f.w, color.RGBA{r, g, b, 255})
	}
	return f.shades, m
}

// Loose is how near to its corners a brush that is so wide has to get.
func Loose(pen float64) float64 { return max(Near, 0.6*pen) }

// Paint gives the strokes that fill what has the k-th shade, for a pen that is so wide, and how
// many there was no time for. The
// shades go on in their order, like coats: the first one of the background covers all of it,
// and the first one of what is in front all of that, and each goes a little under those after it, so that no paper shows.
func (p *Picture) Paint(w, h float64, n, k int, pen float64, most time.Duration) (out [][]Pt, missed int) {
	return p.PaintGroup(w, h, n, []int{k}, pen, most)
}

// PaintGroup is Paint for one or more shades that share the same paint (such as swatches on
// a limited palette), painted together in one coat without overlapping strokes deep inside
// much larger later coats.
func (p *Picture) PaintGroup(w, h float64, n int, ks []int, pen float64, most time.Duration) (out [][]Pt, missed int) {
	f := p.fewTones(w, h, n)
	if len(ks) == 0 {
		return nil, 0
	}
	inGroup := make([]bool, len(f.shades))
	first := len(f.shades)
	for _, k := range ks {
		if k < 0 || k >= len(f.shades) {
			return nil, 0
		}
		inGroup[k] = true
		first = min(first, k)
	}
	mask := &toneMap{f.w, f.h, make([]float64, f.w*f.h)}
	mine := f.shades[first].Behind
	base := first == 0 || f.shades[first-1].Behind != mine
	for i, o := range f.of {
		if inGroup[o] || base && f.shades[o].Behind == mine {
			mask.v[i] = 1
		}
	}
	under := mask.reach(max(1, int(pen/f.s)), 1).reach(max(1, int(pen/f.s)), -1)
	for i, o := range f.of {
		if o > first && !inGroup[o] && under.v[i] > 0.5 {
			mask.v[i] = 1
		}
	}
	// The pen is as wide as it is, so its middle stays inside. It overlaps, as few pens are
	// equally wide everywhere.
	in := mask.reach(int(0.35*pen/f.s), -1)
	if base && mine {
		in = mask.reach(int(0.35*pen/f.s), 1) // goes under what is in front
	}
	for _, l := range hatch(f.w, f.h, 0, max(1, 0.6*pen/f.s), func(q Pt) bool { return in.at(int(q.X), int(q.Y)) > 0.5 }) {
		for i := range l {
			l[i] = Pt{f.x + (l[i].X+0.5)*f.s, f.y + (l[i].Y+0.5)*f.s}
		}
		out = append(out, thin(l, 0.3))
	}
	// If there is no time for all, the shortest strokes are left out. No stroke is so long
	// that much is missing without it.
	for i := 0; i < len(out); i++ {
		if l := out[i]; len(l) > 24 {
			out[i], out = l[:20], append(out, l[19:])
		}
	}
	long := func(l []Pt) (d float64) {
		for i := range l[1:] {
			d += dist(l[i], l[i+1])
		}
		return d
	}
	slices.SortStableFunc(out, func(a, b []Pt) int { return cmp.Compare(long(b), long(a)) })
	out = slices.DeleteFunc(out, func(l []Pt) bool {
		t := lasts(l, Loose(pen))
		if t > most {
			missed++
			return true
		}
		most -= t
		return false
	})
	return tidy(out, 0), missed
}

// Colour is the shade as a program shows it.
func (s Shade) Colour() color.RGBA {
	r, g, b := unlab(s.lab)
	return color.RGBA{r, g, b, 255}
}

// Unlike is how different two colours look: 0.02 is hardly seen, and 0.1 is another colour.
func Unlike(a, b color.RGBA) float64 { return apart(lab(a.R, a.G, a.B), lab(b.R, b.G, b.B)) }

// Strays is how badly a stands in for b. That it is too dark is seen less than that it is too
// light, or has a tint that does not belong there: shade on skin may be brown, but not red.
func Strays(a, b color.RGBA) float64 {
	p, q := lab(a.R, a.G, a.B), lab(b.R, b.G, b.B)
	return max(q[0]-p[0], 2*(p[0]-q[0])) + 3*math.Hypot(p[1]-q[1], p[2]-q[2])
}

// fewTones is worked out once for each size: every coat needs it.
func (p *Picture) fewTones(w, h float64, n int) *fewTones {
	if f := p.few; f != nil && p.fewOf == [3]float64{w, h, float64(n)} {
		return f
	}
	p.few, p.fewOf = p.reduce(w, h, n), [3]float64{w, h, float64(n)}
	return p.few
}

func (p *Picture) reduce(w, h float64, n int) *fewTones {
	b := p.img.Bounds()
	k := min(w/float64(b.Dx()), h/float64(b.Dy()))
	pw, ph := float64(b.Dx())*k, float64(b.Dy())*k
	// Always as fine, however large it is drawn: the colours and their order must not change.
	gw := max(8, int(320*min(1, pw/ph)))
	f := &fewTones{w: gw, s: pw / float64(gw), x: (w - pw) / 2, y: (h - ph) / 2}
	f.h = max(8, int(ph/f.s))
	small := image.NewRGBA(image.Rect(0, 0, f.w, f.h))
	xdraw.CatmullRom.Scale(small, small.Bounds(), p.img, b, xdraw.Src, nil)
	px := make([][3]float64, f.w*f.h)
	for i := range px {
		c := small.RGBAAt(i%f.w, i/f.w)
		px[i] = lab(c.R, c.G, c.B)
	}
	for range 3 {
		px = calm(px, f.w, f.h)
	}
	_, ts := tones(p.img, f.w, f.h)
	for i := range ts {
		ts[i] = ts[i].even().blur().blur()
	}
	_, mag := edges(ts, 0.13, 0.34)
	behind := outside(f.w, f.h, func(i int) bool { return mag[i] < 0.2 })
	var back, front []int
	for i := range px {
		if behind[i] {
			back = append(back, i)
		} else {
			front = append(front, i)
		}
	}
	f.of = make([]int, len(px))
	// A plain coat is as calm as a wall. Check top, left and right borders (above the floor
	// where subjects usually stand) so tall subjects touching the top edge still separate.
	if len(back) > len(px)/20 {
		f.group(px, back, 3, true)
		edge := make([]int, len(f.shades))
		strip := max(1, min(f.w, f.h)/50)
		floor := f.h * 9 / 10
		for _, i := range back {
			x, y := i%f.w, i/f.w
			if y < strip || y < floor && (x < strip || x >= f.w-strip) {
				edge[f.of[i]]++
			}
		}
		need := f.w * strip / 12
		for k := range f.shades {
			f.shades[k].Behind = slices.ContainsFunc(f.shades, func(s Shade) bool {
				j := slices.Index(f.shades, s)
				return edge[j] >= need && (j == k || apart(s.lab, f.shades[k].lab) < 0.12)
			})
		}
		// It goes on up to the contours, and across soft sky/cloud gradients into pockets
		// behind spires or trees.
		in := make([]bool, len(px))
		var todo []int
		for _, i := range back {
			if in[i] = f.shades[f.of[i]].Behind; in[i] {
				todo = append(todo, i)
			}
		}
		nearBack := func(v [3]float64) (int, bool) {
			best, at := 0.085, -1
			for k, s := range f.shades {
				if s.Behind {
					if d := apart(v, s.lab); d <= best {
						best, at = d, k
					}
				}
			}
			return at, at >= 0
		}
		for len(todo) > 0 {
			i := todo[0]
			todo = todo[1:]
			for _, j := range [4]int{i - 1, i + 1, i - f.w, i + f.w} {
				if j < 0 || j >= len(px) || in[j] || (j-i == 1 || i-j == 1) && j/f.w != i/f.w {
					continue
				}
				k, ok := nearBack(px[j])
				if !ok {
					continue
				}
				in[j], f.of[j] = true, k
				todo = append(todo, j)
			}
		}
		// What touches only the lower edge, or none, such as a tie as blue as the sky, is in front.
		open := outside(f.w, f.h, func(i int) bool { return in[i] && i < f.w*(f.h-max(2, f.h/20)) })
		for i := range in {
			if in[i] && i >= f.w*(f.h-max(2, f.h/20)) {
				open[i] = open[i-f.w]
			}
			in[i] = in[i] && open[i]
		}
		front = front[:0]
		for i := range px {
			if !in[i] {
				front = append(front, i)
			}
		}
	} else {
		front = append(front, back...)
	}
	f.group(px, front, n, false)
	f.few()
	// Crumbs and frayed borders go to what is around them.
	for range 3 {
		f.settle(1)
	}
	size := make([]int, len(f.shades))
	for _, o := range f.of {
		size[o]++
	}
	order := make([]int, len(size))
	for i := range order {
		order[i] = i
		f.shades[i].Share = float64(size[i]) / float64(len(px))
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if x, y := f.shades[a].Behind, f.shades[b].Behind; x != y {
			if x {
				return -1
			}
			return 1
		}
		return cmp.Compare(size[b], size[a])
	})
	// The first coat shows wherever something is too small to paint, so it is a middle one.
	if i := slices.IndexFunc(order, func(o int) bool { return !f.shades[o].Behind && size[o] > 0 }); i >= 0 {
		odd := func(o int) (d float64) {
			for q := range f.shades {
				if !f.shades[q].Behind {
					d += float64(size[q]) * apart(f.shades[o].lab, f.shades[q].lab)
				}
			}
			return d
		}
		at := i
		for j := i; j < len(order); j++ {
			if size[order[j]] > 0 && odd(order[j]) < odd(order[at]) {
				at = j
			}
		}
		o := order[at]
		order = slices.Insert(slices.Delete(order, at, at+1), i, o)
	}
	to, shades := make([]int, len(size)), []Shade{}
	order = slices.DeleteFunc(order, func(o int) bool { return size[o] == 0 })
	for i, o := range order {
		to[o] = i
		shades = append(shades, f.shades[o])
	}
	for i, o := range f.of {
		f.of[i] = to[o]
	}
	f.shades = shades
	return f
}

// group sorts cells into up to n colours that differ clearly.
func (f *fewTones) group(px [][3]float64, cells []int, n int, behind bool) {
	if len(cells) == 0 {
		return
	}
	// It begins with the average, and then what is least like all before. One odd spot does
	// not make a colour, so a few steps are looked over and not the farthest one taken.
	var mids [][3]float64
	var sum [3]float64
	for _, i := range cells {
		for c := range 3 {
			sum[c] += px[i][c] / float64(len(cells))
		}
	}
	mids = append(mids, sum)
	near := func(v [3]float64) (at int, d float64) {
		d = math.Inf(1)
		for j, m := range mids {
			if e := apart(v, m); e < d {
				at, d = j, e
			}
		}
		return at, d
	}
	mine := make([]int, len(cells))
	fit := func(rounds int) {
		for range rounds {
			sums, num := make([][3]float64, len(mids)), make([]float64, len(mids))
			for j, i := range cells {
				mine[j], _ = near(px[i])
				for c := range 3 {
					sums[mine[j]][c] += px[i][c]
				}
				num[mine[j]]++
			}
			for j := range mids {
				if num[j] > 0 {
					mids[j] = [3]float64{sums[j][0] / num[j], sums[j][1] / num[j], sums[j][2] / num[j]}
				}
			}
		}
	}
	for len(mids) < n {
		type far struct {
			d float64
			i int
		}
		var fs []far
		for _, i := range cells {
			_, d := near(px[i])
			fs = append(fs, far{d, i})
		}
		slices.SortStableFunc(fs, func(a, b far) int { return cmp.Compare(b.d, a.d) })
		x := fs[len(fs)/50]
		if x.d < 0.045 {
			break
		}
		mids = append(mids, px[x.i])
		fit(4)
	}
	fit(8)
	first := len(f.shades)
	for _, m := range mids {
		r, g, b := unlab(m)
		f.shades = append(f.shades, Shade{Hex: fmt.Sprintf("#%02x%02x%02x", r, g, b), Behind: behind, lab: m})
	}
	for j, i := range cells {
		f.of[i] = first + mine[j]
	}
}

// few gives up shades that are hardly there, such as those between two others at a border.
func (f *fewTones) few() {
	size := make([]int, len(f.shades))
	for _, o := range f.of {
		size[o]++
	}
	to := make([]int, len(size))
	for k := range to {
		to[k] = k
		if size[k]*100 >= len(f.of)*3/2 {
			continue
		}
		best := math.Inf(1)
		for j := range to {
			if d := apart(f.shades[k].lab, f.shades[j].lab); size[j]*100 >= len(f.of)*3/2 && f.shades[j].Behind == f.shades[k].Behind && d < best {
				best, to[k] = d, j
			}
		}
	}
	for i, o := range f.of {
		f.of[i] = to[o]
	}
}

// settle gives each cell the shade that most have around it.
func (f *fewTones) settle(r int) {
	out := make([]int, len(f.of))
	num := make([]int, len(f.shades))
	for y := range f.h {
		for x := range f.w {
			clear(num)
			for v := max(0, y-r); v <= min(f.h-1, y+r); v++ {
				for u := max(0, x-r); u <= min(f.w-1, x+r); u++ {
					num[f.of[v*f.w+u]]++
				}
			}
			best := f.of[y*f.w+x]
			for k, c := range num {
				if c > num[best] {
					best = k
				}
			}
			out[y*f.w+x] = best
		}
	}
	f.of = out
}

// calm evens out what is alike and keeps borders.
func calm(px [][3]float64, w, h int) [][3]float64 {
	out := make([][3]float64, len(px))
	const inv = 1.0 / (0.05 * 0.05)
	for y := range h {
		y0, y1 := max(0, y-2), min(h-1, y+2)
		for x := range w {
			i := y*w + x
			v := px[i]
			var s0, s1, s2, all float64
			x0, x1 := max(0, x-2), min(w-1, x+2)
			for ny := y0; ny <= y1; ny++ {
				row := ny * w
				for nx := x0; nx <= x1; nx++ {
					q := px[row+nx]
					d2 := apart2(v, q) * inv
					g := 1 / (1 + d2*d2)
					all += g
					s0 += g * q[0]
					s1 += g * q[1]
					s2 += g * q[2]
				}
			}
			out[i] = [3]float64{s0 / all, s1 / all, s2 / all}
		}
	}
	return out
}

func apart2(a, b [3]float64) float64 {
	x, y, z := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return x*x + 2*y*y + 2*z*z
}

func apart(a, b [3]float64) float64 { return math.Sqrt(apart2(a, b)) }

// lab gives a colour in Oklab, where equal steps look equal.
func lab(r, g, b uint8) [3]float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	x, y, z := lin(r), lin(g), lin(b)
	l := math.Cbrt(0.4122214708*x + 0.5363325363*y + 0.0514459929*z)
	m := math.Cbrt(0.2119034982*x + 0.6806995451*y + 0.1073969566*z)
	s := math.Cbrt(0.0883024619*x + 0.2817188376*y + 0.6299787005*z)
	return [3]float64{0.2104542553*l + 0.7936177850*m - 0.0040720468*s, 1.9779984951*l - 2.4285922050*m + 0.4505937099*s, 0.0259040371*l + 0.7827717662*m - 0.8086757660*s}
}

func unlab(c [3]float64) (r, g, b uint8) {
	l := math.Pow(c[0]+0.3963377774*c[1]+0.2158037573*c[2], 3)
	m := math.Pow(c[0]-0.1055613458*c[1]-0.0638541728*c[2], 3)
	s := math.Pow(c[0]-0.0894841775*c[1]-1.2914855480*c[2], 3)
	out := func(x float64) uint8 {
		if x <= 0.0031308 {
			x *= 12.92
		} else {
			x = 1.055*math.Pow(x, 1/2.4) - 0.055
		}
		return uint8(math.Round(255 * max(0, min(1, x))))
	}
	return out(4.0767416621*l - 3.3077115913*m + 0.2309699292*s), out(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s), out(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s)
}
