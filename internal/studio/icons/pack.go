//go:build ignore

// Pack turns the Lucide icons into the one small file that the studio carries:
//
//	npm pack lucide-static && tar xzf lucide-static-*.tgz
//	go run ./internal/studio/icons/pack.go package internal/studio/icons/icons.gz
//
// Every line is "names|tags|path". Paths have only M, L, C and Z, in twentieths of a unit.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type pt struct{ x, y float64 }

type pen struct {
	b       strings.Builder
	at, was pt // where it is, and the last control point
	start   pt
}

func (p *pen) put(op byte, ps ...pt) {
	p.b.WriteByte(op)
	for i, q := range ps {
		x, y := int(math.Round(q.x*20)), int(math.Round(q.y*20))
		if op == 'L' && x == int(math.Round(p.at.x*20)) && y == int(math.Round(p.at.y*20)) {
			x++ // a dot, which only its round ends make visible
		}
		if i > 0 {
			p.b.WriteByte(' ')
		}
		fmt.Fprintf(&p.b, "%d %d", x, y)
	}
	if n := len(ps); n > 0 {
		p.at = ps[n-1]
	}
}

func (p *pen) arc(rx, ry, turn float64, large, sweep bool, to pt) {
	from := p.at
	if from == to {
		return
	}
	if rx == 0 || ry == 0 {
		p.put('L', to)
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	s, c := math.Sincos(turn * math.Pi / 180)
	dx, dy := (from.x-to.x)/2, (from.y-to.y)/2
	x, y := c*dx+s*dy, -s*dx+c*dy
	if l := x*x/(rx*rx) + y*y/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	k := math.Sqrt(max(0, (rx*rx*ry*ry-rx*rx*y*y-ry*ry*x*x)/(rx*rx*y*y+ry*ry*x*x)))
	if large == sweep {
		k = -k
	}
	mx, my := k*rx*y/ry, -k*ry*x/rx
	cx, cy := c*mx-s*my+(from.x+to.x)/2, s*mx+c*my+(from.y+to.y)/2
	a := math.Atan2((y-my)/ry, (x-mx)/rx)
	d := math.Atan2((-y-my)/ry, (-x-mx)/rx) - a
	if sweep && d < 0 {
		d += 2 * math.Pi
	} else if !sweep && d > 0 {
		d -= 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(d)/(math.Pi/2) - 1e-6))
	step := d / float64(n)
	h := 4.0 / 3 * math.Tan(step/4)
	on := func(x, y float64) pt { return pt{cx + c*rx*x - s*ry*y, cy + s*rx*x + c*ry*y} }
	for range n {
		s0, c0 := math.Sincos(a)
		s1, c1 := math.Sincos(a + step)
		p.put('C', on(c0-h*s0, s0+h*c0), on(c1+h*s1, s1-h*c1), on(c1, s1))
		a += step
	}
	p.at = to
}

var token = regexp.MustCompile(`[A-Za-z]|[-+]?(?:\d*\.\d+|\d+\.?)(?:[eE][-+]?\d+)?`)

func (p *pen) path(d string) {
	var f []string
	// The flags of an arc may be written without spaces, so they are read one by one.
	for i := 0; i < len(d); {
		m := token.FindStringIndex(d[i:])
		if m == nil {
			break
		}
		s := d[i+m[0] : i+m[1]]
		if n := len(f); n > 0 {
			k := 0
			for j := n - 1; j >= 0 && !strings.ContainsAny(f[j], "aAbcdfghijklmnopqrstuvwxyzCHLMQSTVZ"); j-- {
				k++
			}
			if n > k && (f[n-k-1] == "a" || f[n-k-1] == "A") && (k%7 == 3 || k%7 == 4) {
				s = s[:1]
				m[1] = m[0] + 1
			}
		}
		f = append(f, s)
		i += m[1]
	}
	p.at = pt{}
	i := 0
	num := func() float64 {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			panic(fmt.Sprint(d, " at ", f[i]))
		}
		i++
		return v
	}
	op := byte('M')
	last := byte(0)
	for i < len(f) {
		if c := f[i][0]; c >= 'A' && c <= 'z' {
			op = c
			i++
		}
		rel := op >= 'a'
		up := op &^ 32
		o := pt{}
		if rel {
			o = p.at
		}
		point := func() pt { x := num(); return pt{o.x + x, o.y + num()} }
		mirror := func(of string) pt {
			if strings.IndexByte(of, last) >= 0 {
				return pt{2*p.at.x - p.was.x, 2*p.at.y - p.was.y}
			}
			return p.at
		}
		quad := func(a, b pt) {
			s := p.at
			p.was = a
			p.put('C', pt{s.x + 2*(a.x-s.x)/3, s.y + 2*(a.y-s.y)/3}, pt{b.x + 2*(a.x-b.x)/3, b.y + 2*(a.y-b.y)/3}, b)
		}
		switch up {
		case 'M':
			q := point()
			p.put('M', q)
			p.start = q
			op = 'L' | op&32
		case 'L':
			p.put('L', point())
		case 'H':
			p.put('L', pt{o.x + num(), p.at.y})
		case 'V':
			p.put('L', pt{p.at.x, o.y + num()})
		case 'C':
			a, b, c := point(), point(), point()
			p.was = b
			p.put('C', a, b, c)
		case 'S':
			a := mirror("CS")
			b, c := point(), point()
			p.was = b
			p.put('C', a, b, c)
		case 'Q':
			a, b := point(), point()
			quad(a, b)
		case 'T':
			quad(mirror("QT"), point())
		case 'A':
			rx, ry, turn, large, sweep := num(), num(), num(), num() != 0, num() != 0
			p.arc(rx, ry, turn, large, sweep, point())
		case 'Z':
			p.put('Z')
			p.at = p.start
		default:
			panic(string(op))
		}
		last = up
	}
}

func main() {
	dir := os.Args[1]
	var tags map[string][]string
	b, err := os.ReadFile(filepath.Join(dir, "tags.json"))
	if err != nil || json.Unmarshal(b, &tags) != nil {
		panic(err)
	}
	element := regexp.MustCompile(`<(path|circle|ellipse|line|rect|polyline|polygon)\s([^>]*)/>`)
	attr := regexp.MustCompile(`([\w-]+)="([^"]*)"`)
	files, _ := filepath.Glob(filepath.Join(dir, "icons", "*.svg"))
	names := map[string][]string{} // by path; the same icon may have several names
	for _, f := range files {
		b, _ := os.ReadFile(f)
		p := &pen{}
		for _, m := range element.FindAllStringSubmatch(string(b), -1) {
			a := map[string]float64{}
			s := map[string]string{}
			for _, x := range attr.FindAllStringSubmatch(m[2], -1) {
				s[x[1]] = x[2]
				a[x[1]], _ = strconv.ParseFloat(x[2], 64)
			}
			switch m[1] {
			case "path":
				p.path(s["d"])
			case "line":
				p.put('M', pt{a["x1"], a["y1"]})
				p.put('L', pt{a["x2"], a["y2"]})
			case "polyline", "polygon":
				p.path("M" + s["points"])
				if m[1] == "polygon" {
					p.put('Z')
				}
			case "circle", "ellipse":
				if m[1] == "circle" {
					a["rx"], a["ry"] = a["r"], a["r"]
				}
				l, r := pt{a["cx"] - a["rx"], a["cy"]}, pt{a["cx"] + a["rx"], a["cy"]}
				p.put('M', l)
				p.arc(a["rx"], a["ry"], 0, false, true, r)
				p.arc(a["rx"], a["ry"], 0, false, true, l)
				p.put('Z')
			case "rect":
				x, y, w, h, r := a["x"], a["y"], a["width"], a["height"], a["rx"]
				if s["rx"] == "" {
					r = a["ry"]
				}
				r = min(r, w/2, h/2)
				p.put('M', pt{x + r, y})
				p.put('L', pt{x + w - r, y})
				p.arc(r, r, 0, false, true, pt{x + w, y + r})
				p.put('L', pt{x + w, y + h - r})
				p.arc(r, r, 0, false, true, pt{x + w - r, y + h})
				p.put('L', pt{x + r, y + h})
				p.arc(r, r, 0, false, true, pt{x, y + h - r})
				p.put('L', pt{x, y + r})
				p.arc(r, r, 0, false, true, pt{x + r, y})
				p.put('Z')
			}
		}
		if s := p.b.String(); s != "" {
			names[s] = append(names[s], strings.TrimSuffix(filepath.Base(f), ".svg"))
		}
	}
	var lines []string
	for path, ns := range names {
		var ts []string
		for _, n := range ns {
			for _, t := range tags[n] {
				if t = strings.ToLower(t); !slices.Contains(ts, t) && !strings.ContainsAny(t, "|,\n") {
					ts = append(ts, t)
				}
			}
		}
		lines = append(lines, strings.Join(ns, " ")+"|"+strings.Join(ts, ",")+"|"+path)
	}
	slices.Sort(lines)
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	z.Write([]byte(strings.Join(lines, "\n")))
	z.Close()
	if err := os.WriteFile(os.Args[2], out.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Println(len(lines), "icons,", out.Len(), "bytes")
}
