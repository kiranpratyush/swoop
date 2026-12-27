package studio

import (
	"cmp"
	"errors"
	"image"
	"math"
	"slices"
	"time"
)

// Trace finds the lines somebody would draw a picture with who looks at it: its clearest
// edges, those of the subject first, and then hatching where it is black. They fit in a w by
// h area, and take no longer to draw than most.
func (p *Picture) Trace(w, h float64, most time.Duration) [][]Pt {
	return trace(p.img, w, h, most)
}

// Part is what lies between two corners of a picture, given in hundredths of its width and
// height, as a picture of its own.
func (p *Picture) Part(x0, y0, x1, y1 int) (*Picture, error) {
	b := p.img.Bounds()
	r := image.Rect(x0*b.Dx()/100, y0*b.Dy()/100, x1*b.Dx()/100, y1*b.Dy()/100).Add(b.Min).Intersect(b)
	if x0 >= x1 || y0 >= y1 || r.Dx() < 16 || r.Dy() < 16 {
		return nil, errors.New("this part of the picture is empty or too small: give [left, top, right, bottom] in percent of the picture")
	}
	q := *p
	q.img, q.few = clipped(p.img, r), nil
	return &q, nil
}

func clipped(img image.Image, r image.Rectangle) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	drawOver(m, img, r)
	return m
}

// Closer draws what is in some parts of the w by h area, and looks at each one larger. done
// is what Trace has drawn, which is not drawn again. Small parts come first, so that a large
// one around them leaves them alone. Each gets its share of the time, so that none goes short.
func (p *Picture) Closer(w, h float64, parts []Box, done [][]Pt, most time.Duration) (out [][]Pt, seen image.Image) {
	b := p.img.Bounds()
	k := min(w/float64(b.Dx()), h/float64(b.Dy()))
	x, y := (w-float64(b.Dx())*k)/2, (h-float64(b.Dy())*k)/2
	area := func(b Box) float64 { return b.W * b.H }
	parts = slices.Clone(parts)
	slices.SortStableFunc(parts, func(a, b Box) int { return cmp.Compare(area(a), area(b)) })
	var over []Box
	for i, part := range parts {
		r := image.Rect(int((part.X-x)/k), int((part.Y-y)/k), int((part.right()-x)/k), int((part.bottom()-y)/k)).Add(b.Min).Intersect(b)
		if r.Dx() < 8 || r.Dy() < 8 {
			continue
		}
		at := Pt{x + float64(r.Min.X-b.Min.X)*k, y + float64(r.Min.Y-b.Min.Y)*k}
		shift := func(b Box) Box { return Box{b.X - at.X, b.Y - at.Y, b.W, b.H} }
		var not []Box
		for _, o := range over {
			not = append(not, shift(o))
		}
		var old [][]Pt
		for _, l := range done {
			var m []Pt
			for _, q := range l {
				m = append(m, Pt{q.X - at.X, q.Y - at.Y})
			}
			old = append(old, m)
		}
		img := clipped(p.img, r)
		ls := detail(img, float64(r.Dx())*k, float64(r.Dy())*k, old, not, most/time.Duration(len(parts)-i))
		for _, l := range ls {
			most -= takes(l)
			for i := range l {
				l[i].X, l[i].Y = l[i].X+at.X, l[i].Y+at.Y
			}
		}
		out, seen = append(out, ls...), img // the largest is shown
		over = append(over, part)
	}
	return tidy(out, 0), seen
}

// detail draws one part as an artist would who bends over it: its darkest spots, such as
// pupils, nearly solid; the narrow dark lines, such as lids and lips; and what is half dark
// in grey. What is light stays paper, also a small glint. All sizes go by that of the part.
func detail(img image.Image, w, h float64, old [][]Pt, not []Box, most time.Duration) (out [][]Pt) {
	gw := int(min(max(w/0.5, 240), 640))
	s := w / float64(gw) // points to a cell
	gh := max(8, int(h/s))
	raw, _ := tones(img, gw, gh)
	size := float64(max(gw, gh))
	// Finer than the picture is, there is only noise, and finer than the pen nobody sees it.
	fine := max(0.8, size/float64(max(img.Bounds().Dx(), img.Bounds().Dy()))*0.6, 0.35/s)
	soft := raw.gauss(fine)
	r := max(2, int(size/16))
	filled := soft.reach(r, 1).reach(r, -1) // without what is dark between light
	mean := soft.wide(r)
	depth := &toneMap{gw, gh, make([]float64, gw*gh)}
	for i, v := range soft.v {
		q := Pt{float64(i % gw), float64(i / gw)}
		depth.v[i] = max(0, min(filled.v[i]-v, 2*(mean.v[i]-v))) * (1 - 0.6*offCentre(q, gw, gh))
	}
	taken := make([]bool, gw*gh) // where there is a line already, or somebody else draws
	mark := func(l []Pt, wide float64) {
		g := max(1, int(wide/s))
		for i := range l {
			a, b := l[max(0, i-1)], l[i]
			n := 1 + int(dist(a, b)/s)
			for k := range n + 1 {
				t := float64(k) / float64(n)
				cx, cy := int((a.X+(b.X-a.X)*t)/s), int((a.Y+(b.Y-a.Y)*t)/s)
				for y := max(0, cy-g); y <= min(gh-1, cy+g); y++ {
					for x := max(0, cx-g); x <= min(gw-1, cx+g); x++ {
						taken[y*gw+x] = true
					}
				}
			}
		}
	}
	mine := make([]bool, gw*gh)
	for i := range mine {
		q := Pt{(float64(i%gw) + 0.5) * s, (float64(i/gw) + 0.5) * s}
		mine[i] = !slices.ContainsFunc(not, func(b Box) bool {
			return q.X >= b.X && q.X < b.right() && q.Y >= b.Y && q.Y < b.bottom()
		})
	}
	for _, l := range old {
		mark(l, 1.6)
	}
	left := most
	// add takes lines, the most important first, until their share of the time is used.
	add := func(ls [][]Pt, share float64) {
		stop := left - time.Duration(float64(most)*share)
		for _, l := range ls {
			if t := takes(l); left-t >= max(0, stop) {
				left -= t
				out = append(out, l)
			}
		}
	}
	sorted := slices.Clone(depth.v)
	slices.Sort(sorted)
	top := func(share float64) float64 { return sorted[int(float64(len(sorted)-1)*(1-share))] }
	fill := func(from, to, gap float64, least int) [][]Pt {
		mask := &toneMap{gw, gh, make([]float64, gw*gh)}
		for i, d := range depth.v {
			if mine[i] && d > from && d <= to {
				mask.v[i] = 1
			}
		}
		cut := outside(gw, gh, func(i int) bool { return depth.v[i] > from }) // it goes on beyond the part
		for i := range cut {
			if cut[i] {
				mask.v[i] = 0
			}
		}
		in := areas(mask, 0.5, least)
		var hs [][]Pt
		for _, l := range hatch(gw, gh, 0, gap/s, func(q Pt) bool { return in[int(q.Y)*gw+int(q.X)] }) {
			for i := range l {
				l[i] = Pt{l[i].X * s, l[i].Y * s}
			}
			hs = append(hs, thin(l, 0.3))
		}
		middle := func(l []Pt) float64 {
			return offCentre(Pt{l[len(l)/2].X / s, l[len(l)/2].Y / s}, gw, gh)
		}
		slices.SortStableFunc(hs, func(a, b []Pt) int { return cmp.Compare(middle(a), middle(b)) })
		return hs
	}
	black := min(max(0.18, top(0.06)), 0.35)
	add(fill(black, 9, 1.6, int(5/s/s)), 0.4)

	type ranked struct {
		l []Pt
		v float64
	}
	var all []ranked
	// Where short lines lie all over, they are a texture, such as fur, seeds or cracks. A part
	// that is nothing else is looked at less finely, until only what stands out is left.
	var found [][]Pt
	many := &toneMap{gw, gh, make([]float64, gw*gh)}
	for wide := fine; ; wide *= 1.7 {
		found = valleys(raw, wide, 0.2, 0.45)
		n := 0
		clear(many.v)
		for _, l := range found {
			n += len(l)
			for _, q := range l {
				many.v[int(q.Y)*gw+int(q.X)] = 1
			}
		}
		if n < gw*gh*6/100 || wide > size/60 {
			break
		}
	}
	many = many.wide(max(4, int(size/12)))
	for _, l := range found {
		deep, free := 0.0, 0
		for _, q := range l {
			i := int(q.Y)*gw + int(q.X)
			deep += depth.v[i]
			if mine[i] && !taken[i] {
				free++
			}
		}
		n := float64(len(l))
		mid := l[len(l)/2]
		if deep /= n; deep < 0.035 || n*s < 3 || deep*n < 0.0028*size || 2*free < len(l) {
			continue
		}
		for range 3 {
			l = smooth(l)
		}
		for i := range l {
			l[i] = Pt{(l[i].X + 0.5) * s, (l[i].Y + 0.5) * s}
		}
		all = append(all, ranked{thin(l, 0.3), deep * math.Pow(n, 0.6) / (1 + math.Pow(many.at(int(mid.X), int(mid.Y))/0.07, 4))})
	}
	slices.SortStableFunc(all, func(a, b ranked) int { return cmp.Compare(b.v, a.v) })
	var ls [][]Pt
	for _, r := range all {
		n := 0
		for _, q := range r.l {
			if taken[min(gh-1, int(q.Y/s))*gw+min(gw-1, int(q.X/s))] {
				n++
			}
		}
		if 2*n < len(r.l)+1 { // not twice the same line
			mark(r.l, 1.2)
			ls = append(ls, r.l)
		}
	}
	add(ls, 0.45)
	add(fill(max(0.06, top(0.12)), black, 3.2, int(30/s/s)), 1)
	return out
}

// valleys finds the middle of narrow dark lines of several widths. Edges would give both
// sides of each.
func valleys(t *toneMap, fine, low, high float64) [][]Pt {
	w, h := t.w, t.h
	mean := t.wide(max(4, w/16))
	vary := &toneMap{w, h, make([]float64, w*h)}
	for i, v := range t.v {
		vary.v[i] = (v - mean.v[i]) * (v - mean.v[i])
	}
	vary = vary.wide(max(4, w/16))
	mag, dir := make([]float64, w*h), make([]int, w*h)
	for wide := fine; wide <= max(4, 2*fine); wide *= 1.6 {
		g := t.gauss(wide)
		for y := range h {
			for x := range w {
				c := g.at(x, y)
				xx, yy := g.at(x+1, y)+g.at(x-1, y)-2*c, g.at(x, y+1)+g.at(x, y-1)-2*c
				xy := (g.at(x+1, y+1) + g.at(x-1, y-1) - g.at(x+1, y-1) - g.at(x-1, y+1)) / 4
				m, d := (xx+yy)/2, math.Hypot((xx-yy)/2, xy)
				i := y*w + x
				// How much it bends across, seen against what is usual around it.
				if v := wide * wide * (m + d - max(0, d-m)/2) / (math.Sqrt(vary.v[i]) + 0.06); v > mag[i] {
					mag[i] = v
					dir[i] = (int(math.Round(math.Atan2(2*xy, xx-yy)/2/(math.Pi/4))) + 8) % 4
				}
			}
		}
	}
	return ridges(mag, dir, w, h, low, high, 5)
}

// gauss blurs with a bell of that width.
func (t *toneMap) gauss(wide float64) *toneMap {
	r := int(math.Ceil(3 * wide))
	bell, sum := make([]float64, 2*r+1), 0.0
	for i := range bell {
		d := float64(i-r) / wide
		bell[i] = math.Exp(-d * d / 2)
		sum += bell[i]
	}
	a, b := &toneMap{t.w, t.h, make([]float64, len(t.v))}, &toneMap{t.w, t.h, make([]float64, len(t.v))}
	for y := range t.h {
		for x := range t.w {
			v := 0.0
			for i, k := range bell {
				v += k * t.at(x+i-r, y)
			}
			a.v[y*t.w+x] = v / sum
		}
	}
	for y := range t.h {
		for x := range t.w {
			v := 0.0
			for i, k := range bell {
				v += k * a.at(x, y+i-r)
			}
			b.v[y*t.w+x] = v / sum
		}
	}
	return b
}

// trace does the work for the whole picture.
func trace(img image.Image, w, h float64, most time.Duration) [][]Pt {
	b := img.Bounds()
	k := min(w/float64(b.Dx()), h/float64(b.Dy()))
	pw, ph := float64(b.Dx())*k, float64(b.Dy())*k
	gw := int(min(max(pw/1.2, 60), 560))
	gh := max(8, int(float64(gw)*ph/pw))
	s := pw / float64(gw) // points to a cell
	raw, each := tones(img, gw, gh)
	broad := make([]*toneMap, len(each))
	for i, t := range each {
		t = t.even().blur().blur().blur()
		each[i] = t
		for range 7 {
			t = t.blur()
		}
		broad[i] = t
	}
	// The broad shapes first: they are whole where the details are only crumbs. Then the details,
	// as far as they are not the same edges again.
	ls, _ := edges(broad, 0.08, 0.2)
	ls = slices.DeleteFunc(joined(ls, 10), func(l []Pt) bool { return len(l) < gw/7 }) // eyes are details
	near := make([]bool, gw*gh)
	for _, l := range ls {
		for _, q := range l {
			for y := max(0, int(q.Y)-4); y <= min(gh-1, int(q.Y)+4); y++ {
				for x := max(0, int(q.X)-4); x <= min(gw-1, int(q.X)+4); x++ {
					near[y*gw+x] = true
				}
			}
		}
	}
	shapes := len(ls)
	small, mag := edges(each, 0.13, 0.34)
	for _, l := range small {
		n := 0
		for _, q := range l {
			if near[int(q.Y)*gw+int(q.X)] {
				n++
			}
		}
		if 2*n < len(l) {
			ls = append(ls, l)
		}
	}
	crumbs := &toneMap{gw, gh, make([]float64, gw*gh)}
	for _, l := range small {
		for _, q := range l {
			crumbs.v[int(q.Y)*gw+int(q.X)] = 1
		}
	}
	crumbs = crumbs.wide(max(4, gw/40))

	// Not everything in a photo is meant: what is long, clear and near the middle most likely is.
	photo := !raw.paper()
	aside := func(q Pt) float64 { return offCentre(q, gw, gh) }
	type ranked struct {
		l     []Pt
		v     float64
		broad bool
	}
	var all []ranked
	for i, l := range ls {
		n, clear := 0.0, 0.0
		for j, q := range l {
			if j > 0 {
				n += dist(l[j-1], q)
			}
			best := 0.0 // a broad line may be a little beside its edge
			for y := max(0, int(q.Y)-2); y <= min(gh-1, int(q.Y)+2); y++ {
				for x := max(0, int(q.X)-2); x <= min(gw-1, int(q.X)+2); x++ {
					best = max(best, mag[y*gw+x])
				}
			}
			clear += min(1, best)
		}
		sharp := clear / float64(len(l))
		if photo && sharp < 0.3 { // out of focus, so it is not what the photo is of
			continue
		}
		v := math.Pow(n, 0.8) * sharp
		if m := l[len(l)/2]; i < shapes {
			v *= 3
		} else { // where there is much, it is fur or leaves
			v /= 1 + 9*crumbs.at(int(m.X), int(m.Y))
		}
		if photo {
			v *= 1.25 - aside(l[len(l)/2])
		}
		all = append(all, ranked{l, v, i < shapes})
	}
	slices.SortStableFunc(all, func(a, b ranked) int {
		if a.v > b.v {
			return -1
		}
		return 1
	})

	x, y := (w-pw)/2, (h-ph)/2
	place := func(l []Pt) []Pt {
		for i := range l {
			l[i] = Pt{x + (l[i].X+0.5)*s, y + (l[i].Y+0.5)*s}
		}
		return l
	}
	var out, fine [][]Pt
	left := most * 4 / 5
	for _, r := range all {
		if r.v < all[0].v/200 {
			break // crumbs
		}
		l := place(r.l)
		for range 5 {
			l = smooth(l)
		}
		l = thin(l, 0.55)
		if left -= takes(l); left < 0 {
			break
		}
		if r.broad {
			out = append(out, l)
		} else {
			fine = append(fine, l)
		}
	}
	out = append(tidy(out, 0), tidy(fine, 0)...) // so that it is soon seen what it is

	// What is black, such as a tyre, is hatched. More of it would bury the lines. What
	// reaches the border without crossing an edge is background and stays paper.
	left = most / 5
	const gap = 6
	mask := &toneMap{gw, gh, make([]float64, gw*gh)}
	behind := make([]bool, gw*gh)
	if photo {
		behind = outside(gw, gh, func(i int) bool { return mag[i] < 0.2 })
	}
	for i, d := range raw.blur().blur().v {
		if photo {
			d += max(0, aside(Pt{float64(i % gw), float64(i / gw)})-0.7)
		}
		if !behind[i] && d < 0.17 {
			mask.v[i] = 1
		}
	}
	solid := areas(mask.wide(int(gap/2/s)), 0.62, int(40*gap/s/s)) // without fringes and spots
	for wide := gap / s; wide < 3*gap/s; wide *= 1.3 {             // rather wider than half done
		hs := hatch(gw, gh, -math.Pi/4, wide, func(q Pt) bool { return solid[int(q.Y)*gw+int(q.X)] })
		t := time.Duration(0)
		for i := range hs {
			t += takes(hs[i])
		}
		if t > left {
			continue
		}
		for i := range hs {
			hs[i] = place(hs[i])
		}
		return append(out, tidy(hs, 0)...)
	}
	return out
}

// offCentre is how far from the middle a cell is, from 0 to 1 in the corners.
func offCentre(q Pt, w, h int) float64 {
	u, v := 2*q.X/float64(w)-1, 2*q.Y/float64(h)-1
	return min(1, math.Pow((math.Pow(math.Abs(u), 3)+math.Pow(math.Abs(v), 3))/2, 1.0/3))
}

// takes is how long a line keeps the mouse.
func takes(l []Pt) time.Duration { return lasts(l, Near) }

func lasts(l []Pt, near float64) time.Duration {
	f, steps := Firm(l, near), 0
	for i := 1; i < len(f); i++ {
		steps += int(max(math.Abs(f[i].X-f[i-1].X), math.Abs(f[i].Y-f[i-1].Y)) / Stride)
	}
	return time.Duration(len(f))*Pace + time.Duration(steps)*Pace/4 + 3*Frame/2
}

// even brings out what is there in the dark and in the light parts alike.
func (t *toneMap) even() *toneMap {
	wide := t.wide(max(2, t.w/18))
	o := &toneMap{t.w, t.h, make([]float64, len(t.v))}
	for i, v := range t.v {
		o.v[i] = v + 0.3*(v-wide.v[i])
	}
	return o
}

// wide is the average of the cells up to r away.
func (t *toneMap) wide(r int) *toneMap {
	w, h := t.w+1, t.h+1
	sum := make([]float64, w*h)
	for y := range t.h {
		row := 0.0
		for x := range t.w {
			row += t.v[y*t.w+x]
			sum[(y+1)*w+x+1] = sum[y*w+x+1] + row
		}
	}
	o := &toneMap{t.w, t.h, make([]float64, len(t.v))}
	for y := range t.h {
		y0, y1 := max(0, y-r), min(t.h, y+r+1)
		for x := range t.w {
			x0, x1 := max(0, x-r), min(t.w, x+r+1)
			o.v[y*t.w+x] = (sum[y1*w+x1] - sum[y0*w+x1] - sum[y1*w+x0] + sum[y0*w+x0]) / float64((x1-x0)*(y1-y0))
		}
	}
	return o
}

// reach gives each cell the greatest value up to r away, or the least for a way of -1.
func (t *toneMap) reach(r int, way float64) *toneMap {
	line := func(from []float64, at, step, n int, to []float64) {
		var best []int // what may still be the greatest, falling
		for i := 0; i < n+r; i++ {
			if i < n {
				for len(best) > 0 && way*from[at+best[len(best)-1]*step] <= way*from[at+i*step] {
					best = best[:len(best)-1]
				}
				best = append(best, i)
			}
			if best[0] < i-2*r {
				best = best[1:]
			}
			if i >= r {
				to[at+(i-r)*step] = from[at+best[0]*step]
			}
		}
	}
	a, b := make([]float64, len(t.v)), make([]float64, len(t.v))
	for y := range t.h {
		line(t.v, y*t.w, 1, t.w, a)
	}
	for x := range t.w {
		line(a, x, t.w, t.h, b)
	}
	return &toneMap{t.w, t.h, b}
}

// paper reports whether the picture stands on white, as drawings do.
func (t *toneMap) paper() bool {
	n := 0
	for x := range t.w {
		for _, y := range []int{0, t.h - 1} {
			if t.at(x, y) > 0.92 {
				n++
			}
		}
	}
	for y := range t.h { // or it may be a bright sky, or snow
		for _, x := range []int{0, t.w - 1} {
			if t.at(x, y) > 0.92 {
				n++
			}
		}
	}
	return n >= t.w+t.h
}

// outside marks what can be reached from the border over cells that let through.
func outside(w, h int, through func(i int) bool) []bool {
	seen := make([]bool, w*h)
	var todo []int
	visit := func(x, y int) {
		if i := y*w + x; x >= 0 && y >= 0 && x < w && y < h && !seen[i] && through(i) {
			seen[i] = true
			todo = append(todo, i)
		}
	}
	for x := range w {
		visit(x, 0)
		visit(x, h-1)
	}
	for y := range h {
		visit(0, y)
		visit(w-1, y)
	}
	for len(todo) > 0 {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		x, y := i%w, i/w
		visit(x+1, y)
		visit(x-1, y)
		visit(x, y+1)
		visit(x, y-1)
	}
	return seen
}

// areas marks what is over a limit, where that is not just a spot.
func areas(t *toneMap, over float64, least int) []bool {
	out, seen := make([]bool, len(t.v)), make([]bool, len(t.v))
	for i := range t.v {
		if seen[i] || t.v[i] <= over {
			continue
		}
		seen[i] = true
		one := []int{i}
		for k := 0; k < len(one); k++ {
			x, y := one[k]%t.w, one[k]/t.w
			for _, a := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if x, y := x+a[0], y+a[1]; x >= 0 && y >= 0 && x < t.w && y < t.h && !seen[y*t.w+x] && t.v[y*t.w+x] > over {
					seen[y*t.w+x] = true
					one = append(one, y*t.w+x)
				}
			}
		}
		if len(one) >= least {
			for _, j := range one {
				out[j] = true
			}
		}
	}
	return out
}

// joined puts lines together where one goes on in the direction of another after a gap.
func joined(ls [][]Pt, gap float64) [][]Pt {
	way := func(l []Pt) Pt { // where a line is heading at its end
		a, b := l[max(0, len(l)-8)], l[len(l)-1]
		d := max(dist(a, b), 1e-6)
		return Pt{(b.X - a.X) / d, (b.Y - a.Y) / d}
	}
	slices.SortStableFunc(ls, func(a, b []Pt) int { return len(b) - len(a) })
	for i := 0; i < len(ls); i++ {
		for ends := 0; ends < 2; ends++ {
			for {
				l := ls[i]
				e, d := l[len(l)-1], way(l)
				best, at, turn := gap, -1, false
				for j := i + 1; j < len(ls); j++ {
					for _, t := range []bool{false, true} {
						m := ls[j]
						s := m[0]
						if t {
							s = m[len(m)-1]
						}
						far := dist(e, s)
						if far >= best || far > 1.5 && (s.X-e.X)*d.X+(s.Y-e.Y)*d.Y < 0.7*far {
							continue
						}
						o := m[min(7, len(m)-1)]
						if t {
							o = m[max(0, len(m)-8)]
						}
						if n := dist(s, o); (o.X-s.X)*d.X+(o.Y-s.Y)*d.Y < 0.5*n {
							continue
						}
						best, at, turn = far, j, t
					}
				}
				if at < 0 {
					break
				}
				if turn {
					slices.Reverse(ls[at])
				}
				ls[i] = append(l, ls[at]...)
				ls = slices.Delete(ls, at, at+1)
			}
			slices.Reverse(ls[i])
		}
	}
	return ls
}

// hatch covers what is dark with lines at an angle, going to and fro where it can.
func hatch(w, h int, angle, gap float64, dark func(Pt) bool) (out [][]Pt) {
	c, s := math.Cos(angle), math.Sin(angle)
	reach := math.Hypot(float64(w), float64(h)) / 2
	at := func(u, v float64) Pt { return Pt{float64(w)/2 + u*c - v*s, float64(h)/2 + u*s + v*c} }
	in := func(q Pt) bool { return q.X >= 0 && q.Y >= 0 && q.X < float64(w) && q.Y < float64(h) && dark(q) }
	var open [][]Pt
	for v := -reach; v < reach; v += gap {
		var runs [][2]Pt
		from := math.NaN()
		for u := -reach; u <= reach+1; u++ {
			if ok := u <= reach && in(at(u, v)); ok && math.IsNaN(from) {
				from = u
			} else if !ok && !math.IsNaN(from) {
				if u-1-from > 1.2*gap {
					runs = append(runs, [2]Pt{at(from, v), at(u-1, v)})
				}
				from = math.NaN()
			}
		}
		var next [][]Pt
		for _, l := range open {
			end := l[len(l)-1]
			best, to, turn := 1.35*gap, -1, false
			for i, r := range runs {
				if d := dist(end, r[0]); d < best && in(Pt{(end.X + r[0].X) / 2, (end.Y + r[0].Y) / 2}) {
					best, to, turn = d, i, false
				}
				if d := dist(end, r[1]); d < best && in(Pt{(end.X + r[1].X) / 2, (end.Y + r[1].Y) / 2}) {
					best, to, turn = d, i, true
				}
			}
			if to < 0 {
				out = append(out, l)
				continue
			}
			r := runs[to]
			runs = slices.Delete(runs, to, to+1)
			if turn {
				r[0], r[1] = r[1], r[0]
			}
			next = append(next, append(l, r[0], r[1]))
		}
		for _, r := range runs {
			next = append(next, []Pt{r[0], r[1]})
		}
		open = next
	}
	return append(out, open...)
}
