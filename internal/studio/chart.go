package studio

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// chart draws rows of "name, value[, value...]". A first row without numbers names the
// series. kind is bar, column, line, area, pie or donut.
var aYear = regexp.MustCompile(`^\s*(?:! )?(?:19|20)\d\d\s*$`)

func chart(k *look, kind, src string, b Box) ([]shape, error) {
	var names, series []string
	var vals [][]float64
	unit := [2]string{}
	var keys []bool
	hot := -1 // the series that matters most
	lines := strings.Split(strings.TrimSpace(src), "\n")
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		key, _, l := marks(l)
		f := columns(l)
		if len(f) < 2 {
			return nil, fmt.Errorf("a line of a chart is a name and a number with a comma between, not %q", clip(l, 40))
		}
		var row []float64
		for _, c := range f[1:] {
			v, ok := number(c)
			if !ok {
				row = nil
				break
			}
			row = append(row, v)
			if unit == ([2]string{}) {
				unit = around(c)
			}
		}
		if i == 0 && len(lines) > 1 && len(f) > 2 && !slices.ContainsFunc(f[1:], func(c string) bool { return !aYear.MatchString(c) }) {
			row, unit = nil, [2]string{} // years are what the series are called
		}
		if row == nil {
			if len(vals) > 0 {
				return nil, fmt.Errorf("no number in %q", clip(l, 40))
			}
			series = f[1:]
			for i := range series {
				if k, _, s := marks(series[i]); k {
					hot, series[i] = i, s
				}
			}
			continue
		}
		names, vals, keys = append(names, f[0]), append(vals, row), append(keys, key)
	}
	n := 0
	for _, r := range vals {
		n = max(n, len(r))
	}
	if n == 0 {
		return nil, fmt.Errorf("the chart has no numbers")
	}
	for i := range vals {
		for len(vals[i]) < n {
			vals[i] = append(vals[i], 0)
		}
	}
	for len(series) < n {
		series = append(series, "")
	}
	if n > 6 || len(vals) > 60 {
		return nil, fmt.Errorf("too much for one chart: at most 6 series and 60 rows")
	}
	c := &charting{k: k, names: names, series: series[:n], vals: vals, unit: unit, hot: -1}
	c.ink = append([]Ink{k.accent}, k.apart...)
	switch {
	case n == 1:
		c.ink = []Ink{k.accent}
	case hot >= 0 && hot < n: // the others step back, and stay apart from each other
		c.ink = make([]Ink, n)
		for i := range n {
			c.ink[i] = k.dim.mix(k.ground, 0.3+0.4*float64(i)/float64(n))
		}
		c.ink[hot], c.hot = k.accent, hot
	}
	if slices.Contains(keys, true) {
		c.keys = keys
	}
	kind, _, _ = strings.Cut(kind, " ")
	switch kind {
	case "pie", "donut", "doughnut":
		if n > 1 {
			break
		}
		return c.donut(b), nil
	case "line", "area":
		return c.lines(b, kind == "area" || n == 1), nil
	}
	long := 0
	for _, s := range names {
		long = max(long, len([]rune(s)))
	}
	if kind == "bar" || kind != "column" && (long > 14 || len(names) > 12) {
		return c.bars(b), nil
	}
	return c.columns(b), nil
}

var comma = regexp.MustCompile(`\s*[,;|\t]\s*`)

// columns splits a row. A comma between digits belongs to the number.
func columns(l string) []string {
	l = strings.Trim(l, "| ")
	if strings.ContainsAny(l, "|;\t") {
		return regexp.MustCompile(`\s*[|;\t]\s*`).Split(l, -1)
	}
	if !strings.Contains(l, ",") {
		if a, b, ok := cutLast(l, ":"); ok {
			return []string{a, b}
		}
	}
	var out []string
	for _, f := range comma.Split(l, -1) {
		if n := len(out); n > 1 && len(f) >= 3 && isThousands.MatchString(f) && endsShort.MatchString(out[n-1]) && !strings.Contains(l, ", ") {
			out[n-1] += "," + f
			continue
		}
		out = append(out, f)
	}
	for i := range out {
		out[i] = strings.Trim(strings.TrimSpace(out[i]), `"`)
	}
	return out
}

var (
	isThousands = regexp.MustCompile(`^\d{3}\D*$`)
	endsShort   = regexp.MustCompile(`(^|\D)[1-9]\d{0,2}$`)
)

func cutLast(s, sep string) (a, b string, ok bool) {
	if i := strings.LastIndex(s, sep); i > 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+len(sep):]), true
	}
	return s, "", false
}

var core = regexp.MustCompile(`[-+−]?[\d,.  ]*\d\s*(bn|[kKmMbB]\b)?`)

// around is what is written before and after a number: $, % and so on.
func around(s string) [2]string {
	if i := core.FindStringIndex(s); i != nil {
		after := s[i[1]:]
		if len([]rune(strings.TrimSpace(after))) > 4 {
			after = ""
		}
		return [2]string{strings.TrimSpace(s[:i[0]]), after}
	}
	return [2]string{}
}

type charting struct {
	k             *look
	names, series []string
	vals          [][]float64
	unit          [2]string
	ink           []Ink
	hot           int    // the series that matters most, or -1
	keys          []bool // rows that matter most, nil if none is said to
}

// of is the colour of a value: quiet if it is another row that matters.
func (c *charting) of(row, series int) Ink {
	i := c.ink[series%len(c.ink)]
	if c.keys != nil && !c.keys[row] {
		return i.mix(c.k.ground, 0.68)
	}
	return i
}

func (c *charting) say(v float64) string {
	s, a := "", math.Abs(v)
	cut := func(x float64, digits int) string {
		t := strconv.FormatFloat(x, 'f', digits, 64)
		if strings.Contains(t, ".") {
			t = strings.TrimRight(strings.TrimRight(t, "0"), ".")
		}
		return t
	}
	switch {
	case a >= 1e9:
		s = cut(v/1e9, 1) + "B"
	case a >= 1e6:
		s = cut(v/1e6, 1) + "M"
	case a >= 1e4:
		s = cut(v/1e3, 1) + "K"
	case a >= 1000:
		s = cut(v, 0)
		i := len(s) - 3
		s = s[:i] + "," + s[i:]
	default:
		s = cut(v, 2)
	}
	return c.unit[0] + s + c.unit[1]
}

func (c *charting) label(s string, size float64, b Box, a align, ink Ink, bold bool) shape {
	return shape{kind: words, Box: b, middle: true, name: "Label", text: []para{{size: size, lead: 1.15, ink: ink, align: a, runs: []run{{text: s, bold: bold}}}}}
}

func (c *charting) width(s string, size float64) float64 { return wide(c.k.fonts.strong, s, size) + 4 }

// ticks are round numbers from a little below the least to a little above the most.
func (c *charting) ticks(zero bool, about int) (lo, hi float64, at []float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, r := range c.vals {
		for _, v := range r {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	if zero || lo > 0 && lo < hi*0.5 {
		lo, hi = min(lo, 0), max(hi, 0)
	}
	if hi == lo {
		hi++
	}
	raw := (hi - lo) / float64(about)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * p
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*p >= raw {
			step = m * p
			break
		}
	}
	lo, hi = math.Floor(lo/step+1e-9)*step, math.Ceil(hi/step-1e-9)*step
	for v := lo; v <= hi+step/2; v += step {
		at = append(at, math.Round(v/step)*step)
	}
	return lo, hi, at
}

// legend names the series above the chart, if there is more than one.
func (c *charting) legend(b Box) ([]shape, Box) {
	if len(c.series) < 2 {
		return nil, b
	}
	var out []shape
	x := b.X
	for i, s := range c.series {
		if s == "" {
			s = "Series " + strconv.Itoa(i+1)
		}
		w := c.width(s, 16)
		out = append(out, shape{kind: rect, Box: Box{x, b.Y + 5, 14, 14}, round: 4, fill: c.ink[i%len(c.ink)], name: "Key"},
			c.label(s, 16, Box{x + 22, b.Y, w, 24}, left, c.k.ink, false))
		x += 22 + w + 26
	}
	return out, Box{b.X, b.Y + 42, b.W, b.H - 42}
}

// grid draws the scale and returns where values go. Names go below.
func (c *charting) grid(b Box, zero bool) (out []shape, plot Box, y func(float64) float64) {
	lo, hi, at := c.ticks(zero, 5)
	in := 0.0
	for _, v := range at {
		in = max(in, c.width(c.say(v), 15))
	}
	in += 10
	plot = Box{b.X + in, b.Y + 14, b.W - in, b.H - 14 - 36}
	y = func(v float64) float64 { return plot.bottom() - (v-lo)/(hi-lo)*plot.H }
	for _, v := range at {
		ink := c.k.hair
		if v == 0 || v == lo && lo > 0 {
			ink = c.k.dim.mix(c.k.ground, 0.4)
		}
		out = append(out, shape{kind: path, segs: []seg{move(plot.X, y(v)), line(plot.right(), y(v))}, line: ink, width: 1, name: "Grid"},
			c.label(c.say(v), 15, Box{b.X, y(v) - 11, in - 10, 22}, right, c.k.dim, false))
	}
	return out, plot, y
}

func (c *charting) under(plot Box, x func(int) float64, slot float64) (out []shape) {
	every := 1
	most := 0.0
	for _, s := range c.names {
		most = max(most, c.width(s, 15))
	}
	size := 15.0
	for most*size/15 > slot*float64(every)-6 && size > 12.5 {
		size -= 0.5
	}
	for len(c.names) > 8 && most*size/15 > slot*float64(every)-6 {
		every++
	}
	w := slot*float64(every) - 4
	for i := 0; i < len(c.names); i += every {
		s := c.label(c.names[i], size, Box{x(i) - w/2, plot.bottom() + 8, w, 40}, center, c.k.dim, false)
		s.middle = false
		out = append(out, s)
	}
	return out
}

// tip is how round the ends of bars are.
func (k *look) tip() float64 { return min(k.style.corner, 7) }

// tipped is a bar whose far end is round and whose near end stands flat on the axis.
func tipped(b Box, r float64, up, across bool) []seg {
	r = min(r, b.W/2, b.H/2)
	if r < 0.5 {
		return outline(b, 0)
	}
	x0, y0, x1, y1, q := b.X, b.Y, b.right(), b.bottom(), r*(1-round)
	if across {
		return []seg{move(x0, y0), line(x1-r, y0), bend(Pt{x1 - q, y0}, Pt{x1, y0 + q}, Pt{x1, y0 + r}), line(x1, y1-r), bend(Pt{x1, y1 - q}, Pt{x1 - q, y1}, Pt{x1 - r, y1}), line(x0, y1), shut}
	}
	if !up {
		y0, y1, r, q = y1, y0, -r, -q
	}
	s := math.Abs(r)
	t := math.Abs(q)
	return []seg{move(x0, y1), line(x0, y0+r), bend(Pt{x0, y0 + q}, Pt{x0 + t, y0}, Pt{x0 + s, y0}), line(x1-s, y0), bend(Pt{x1 - t, y0}, Pt{x1, y0 + q}, Pt{x1, y0 + r}), line(x1, y1), shut}
}

func (c *charting) columns(b Box) []shape {
	out, b := c.legend(b)
	g, plot, y := c.grid(b, true)
	out = append(out, g...)
	n := float64(len(c.series))
	slot := plot.W / float64(len(c.vals))
	const gap = 2.0
	thick := min(slot*0.66/n-gap, 54)
	x := func(i int) float64 { return plot.X + slot*(float64(i)+0.5) }
	for i, r := range c.vals {
		for j, v := range r {
			l := x(i) + (float64(j)-n/2)*(thick+gap) + gap/2
			top, base := y(max(v, 0)), y(min(v, 0))
			if v < 0 {
				top = y(0)
			}
			out = append(out, shape{kind: path, segs: tipped(Box{l, top, thick, max(base-top, 1)}, c.k.tip(), v >= 0, false), fill: c.of(i, j), step: i + 1, name: c.names[i]})
			if s := c.say(v); n == 1 && c.width(s, 16) < slot+4 {
				at := top - 25
				if v < 0 {
					at = base + 3
				}
				l := c.label(s, 16, Box{x(i) - slot/2, at, slot, 22}, center, c.k.ink, true)
				l.step = i + 1
				out = append(out, l)
			}
		}
	}
	return append(out, c.under(plot, x, slot)...)
}

func (c *charting) bars(b Box) []shape {
	out, b := c.legend(b)
	_, hi, _ := c.ticks(true, 5)
	lo := 0.0
	most := 0.0
	in, say := 0.0, 0.0
	for i, r := range c.vals {
		in = max(in, c.width(c.names[i], 17))
		for _, v := range r {
			most = max(most, v)
			lo = min(lo, v)
			say = max(say, c.width(c.say(v), 16))
		}
	}
	in = min(in, b.W*0.36)
	if most > 0 && lo == 0 {
		hi = most
	}
	n := float64(len(c.series))
	slot := min(b.H/float64(len(c.vals)), 74*max(1, n*0.7))
	const gap = 2.0
	thick := min(slot*0.62/n-gap, 30)
	room := b.W - in - 16 - say - 10
	x := func(v float64) float64 { return b.X + in + 16 + (v-lo)/(hi-lo)*room }
	y0 := b.Y + (b.H-slot*float64(len(c.vals)))/2
	for i, r := range c.vals {
		m := y0 + slot*(float64(i)+0.5)
		l := c.label(c.names[i], 17, Box{b.X, m - slot/2, in, slot}, right, c.k.ink, false)
		out = append(out, l)
		for j, v := range r {
			t := m + (float64(j)-n/2)*(thick+gap) + gap/2
			a, z := x(min(v, 0)), x(max(v, 0))
			out = append(out, shape{kind: path, segs: tipped(Box{a, t, max(z-a, 1), thick}, c.k.tip(), true, true), fill: c.of(i, j), step: i + 1, name: c.names[i]})
			s := c.label(c.say(v), 16, Box{z + 8, t + thick/2 - 12, say + 6, 24}, left, c.k.ink, true)
			s.step = i + 1
			out = append(out, s)
		}
	}
	return out
}

func (c *charting) lines(b Box, wash bool) []shape {
	// Each line has its name where it ends, which is quicker to read than a legend.
	n := len(c.series)
	last := len(c.vals) - 1
	name := func(j int) string {
		if n == 1 {
			return ""
		}
		if c.series[j] == "" {
			return "Series " + strconv.Itoa(j+1)
		}
		return c.series[j]
	}
	named := 0.0
	if n > 1 {
		for j := range c.series {
			named = max(named, c.width(name(j)+"  "+c.say(c.vals[last][j]), 16))
		}
		named = min(named, b.W*0.3)
		b.W -= max(0, named+30-b.W/float64(2*len(c.vals)))
	}
	out, plot, y := c.grid(b, wash)
	slot := plot.W / float64(len(c.vals))
	x := func(i int) float64 { return plot.X + slot*(float64(i)+0.5) }
	order := make([]int, 0, n)
	for j := range n {
		if j != c.hot {
			order = append(order, j)
		}
	}
	if c.hot >= 0 { // in front of the others
		order = append(order, c.hot)
	}
	if n > 1 {
		ends := slices.Clone(order)
		slices.SortFunc(ends, func(a, b int) int { return cmp.Compare(y(c.vals[last][a]), y(c.vals[last][b])) })
		at := make([]float64, n)
		for i, j := range ends { // none covers another
			if at[i] = y(c.vals[last][j]); i > 0 {
				at[i] = max(at[i], at[i-1]+23)
			}
		}
		if n > 0 {
			at[n-1] = min(at[n-1], plot.bottom())
		}
		for i := n - 2; i >= 0; i-- {
			at[i] = min(at[i], at[i+1]-23)
		}
		for i, j := range ends {
			ink := c.ink[j%len(c.ink)]
			l := c.label(name(j), 16, Box{x(last) + 30, at[i] - 12, named, 24}, left, c.k.ink, j == c.hot)
			l.text[0].runs = append(l.text[0].runs, run{text: "  " + c.say(c.vals[last][j]), bold: true})
			l.step = j + 1
			out = append(out, shape{kind: path, segs: []seg{move(x(last)+8, y(c.vals[last][j])), line(x(last)+25, at[i])}, line: ink, width: 1.6, step: j + 1, name: "Line"}, l)
		}
	}
	for _, j := range order {
		ink := c.ink[j%len(c.ink)]
		var s []seg
		best := 0
		for i, r := range c.vals {
			op := byte('L')
			if i == 0 {
				op = 'M'
			}
			s = append(s, seg{op: op, p: [3]Pt{{x(i), y(r[j])}}})
			if r[j] > c.vals[best][j] {
				best = i
			}
		}
		if wash && len(c.series) == 1 && len(s) > 1 {
			a := append(append([]seg(nil), s...), line(x(len(c.vals)-1), y(0)), line(x(0), y(0)), shut)
			out = append(out, shape{kind: path, segs: a, fill: ink.thin(0.13), step: j + 1, name: "Area"})
		}
		out = append(out, shape{kind: path, segs: s, line: ink, width: map[bool]float64{true: 4.5, false: 3}[j == c.hot], step: j + 1, name: "Line " + c.series[j]})
		for i, r := range c.vals {
			last := i == len(c.vals)-1
			if !last && !(len(c.series) == 1 && i == best) && len(c.vals) > 12 {
				continue
			}
			const d = 11.0
			out = append(out, shape{kind: oval, Box: Box{x(i) - d/2, y(r[j]) - d/2, d, d}, fill: ink, line: c.k.ground, width: 2, step: j + 1, name: "Point"})
			if n == 1 && (last || i == best) {
				w := c.width(c.say(r[j]), 16)
				l := c.label(c.say(r[j]), 16, Box{min(x(i)-w/2, b.right()-w), y(r[j]) - 32, w, 22}, center, c.k.ink, true)
				l.step = j + 1
				out = append(out, l)
			}
		}
	}
	return append(out, c.under(plot, x, slot)...)
}

func (c *charting) donut(b Box) []shape {
	total := 0.0
	for i := range c.vals {
		c.vals[i][0] = max(c.vals[i][0], 0)
		total += c.vals[i][0]
	}
	if total == 0 {
		total = 1
	}
	if len(c.vals) > 8 { // more parts than colours that can be told apart
		rest := 0.0
		for _, v := range c.vals[7:] {
			rest += v[0]
		}
		c.vals, c.names = append(c.vals[:7:7], []float64{rest}), append(c.names[:7:7], "Other")
		if c.keys != nil {
			c.keys = append(c.keys[:7:7], false)
		}
	}
	list := 0.0
	for _, s := range c.names {
		list = max(list, c.width(s, 18))
	}
	list = min(list, b.W*0.4) + 30 + 80
	d := min(b.H, b.W-list-50, 420)
	x := b.X + (b.W-d-50-list)/2
	m := Pt{x + d/2, b.mid().Y}
	var out []shape
	a := -math.Pi / 2
	line0 := min(46, b.H/float64(len(c.vals)))
	y := m.Y - line0*float64(len(c.vals))/2
	for i, v := range c.vals {
		z := a + v[0]/total*2*math.Pi
		ink := c.k.tone(i)
		if c.keys != nil {
			if ink = c.k.accent.mix(c.k.ground, 0.55+0.3*float64(i)/float64(len(c.vals))); c.keys[i] {
				ink = c.k.accent
			}
		}
		out = append(out, shape{kind: path, segs: ringPart(m, d/2, d*0.31, a, z), fill: ink, line: c.k.ground, width: 2.5, step: i + 1, name: c.names[i]},
			shape{kind: rect, Box: Box{x + d + 50, y + line0/2 - 8, 16, 16}, round: 4, fill: ink, step: i + 1, name: "Key"},
			shape{kind: words, Box: Box{x + d + 78, y, list - 28, line0}, middle: true, step: i + 1, name: "Label", text: []para{{size: 18, lead: 1.15, ink: c.k.ink,
				runs: []run{{text: c.names[i] + "  "}, {text: strconv.Itoa(int(math.Round(100*v[0]/total))) + "%", bold: true}}}}})
		a, y = z, y+line0
	}
	return out
}

func ringPart(m Pt, out, in, a, z float64) []seg {
	at := func(r, t float64) Pt { return Pt{m.X + r*math.Cos(t), m.Y + r*math.Sin(t)} }
	arc := func(r, a, z float64) (s []seg) {
		n := max(1, int(math.Ceil(math.Abs(z-a)/(math.Pi/4))))
		d := (z - a) / float64(n)
		h := 4.0 / 3 * math.Tan(d/4) * r
		for i := range n {
			t, u := a+float64(i)*d, a+float64(i+1)*d
			p, q := at(r, t), at(r, u)
			s = append(s, bend(Pt{p.X - h*math.Sin(t), p.Y + h*math.Cos(t)}, Pt{q.X + h*math.Sin(u), q.Y - h*math.Cos(u)}, q))
		}
		return s
	}
	p, q := at(out, a), at(in, z)
	s := append([]seg{move(p.X, p.Y)}, arc(out, a, z)...)
	s = append(append(s, line(q.X, q.Y)), arc(in, z, a)...)
	return append(s, shut)
}
