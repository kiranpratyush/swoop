package studio

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

var (
	message = regexp.MustCompile(`^(.+?)\s*(<<-->>|<<->>|--?>>|--?>|--?x|--?\))\s*([+-]?)\s*(.+?)\s*:\s*(.*)$`)
	member  = regexp.MustCompile(`(?i)^(?:create\s+)?(participant|actor)\s+(.+?)(?:\s+as\s+(.+))?$`)
	aside   = regexp.MustCompile(`(?i)^note\s+(left of|right of|over)\s+([^:]+):\s*(.*)$`)
)

// sequence draws who tells whom what, one after the other.
func sequence(k *look, ls []string) (drawing, error) {
	type who struct {
		id, name string
		w, x     float64
	}
	var all []who
	find := func(id, name string) int {
		id = strings.TrimSpace(id)
		i := slices.IndexFunc(all, func(w who) bool { return w.id == id })
		if i < 0 {
			i = len(all)
			all = append(all, who{id: id, name: unquote(id)})
		}
		if name != "" {
			all[i].name = unquote(name)
		}
		return i
	}
	type event struct {
		kind     string // say, note, open, else, close
		a, b     int
		text     string
		dash     bool
		numbered int
	}
	var evs []event
	count, numbered := 0, false
	depth := 0
	for _, l := range ls {
		t := strings.TrimSuffix(strings.TrimSpace(l), ";")
		w, rest, _ := strings.Cut(t, " ")
		if m := member.FindStringSubmatch(t); m != nil {
			find(m[2], m[3])
			continue
		}
		if m := aside.FindStringSubmatch(t); m != nil {
			a, b, two := strings.Cut(m[2], ",")
			i := find(a, "")
			j := i
			if two {
				j = find(b, "")
			}
			evs = append(evs, event{kind: "note", a: min(i, j), b: max(i, j), text: unquote(m[3])})
			continue
		}
		switch strings.ToLower(w) {
		case "autonumber":
			numbered = true
			continue
		case "activate", "deactivate", "destroy", "box", "link", "links", "title", "title:":
			continue
		case "loop", "alt", "opt", "par", "critical", "break", "rect":
			depth++
			if strings.ToLower(w) == "opt" {
				w = "if"
			}
			evs = append(evs, event{kind: "open", text: strings.TrimSpace(w + "  " + unquote(rest))})
			continue
		case "else", "and", "option":
			evs = append(evs, event{kind: "else", text: strings.TrimSpace(w + "  " + unquote(rest))})
			continue
		case "end":
			if depth > 0 {
				depth--
				evs = append(evs, event{kind: "close"})
			}
			continue
		}
		m := message.FindStringSubmatch(t)
		if m == nil {
			return drawing{}, fmt.Errorf("cannot read %q", clip(t, 60))
		}
		count++
		evs = append(evs, event{kind: "say", a: find(m[1], ""), b: find(m[4], ""), text: unquote(m[5]), dash: strings.Contains(m[2], "--"), numbered: count})
	}
	for ; depth > 0; depth-- {
		evs = append(evs, event{kind: "close"})
	}
	if count == 0 {
		return drawing{}, fmt.Errorf("the diagram says nothing: write lines such as Client->>Server: Request")
	}
	f := k.fonts
	words1 := func(s string, size float64, b bool, ink Ink) []para {
		return []para{{size: size, lead: 1.25, ink: ink, align: center, runs: []run{{text: s, bold: b}}}}
	}
	const size, talk = 19.0, 17.0
	for i := range all {
		all[i].w = max(120, min(f.widest(words1(all[i].name, size, true, k.ink)), 190)+36)
	}
	// Neighbours stand as far apart as what they say needs.
	gap := make([]float64, len(all))
	for i := 1; i < len(all); i++ {
		gap[i] = (all[i-1].w+all[i].w)/2 + 36
	}
	for _, e := range evs {
		if e.kind == "say" && e.a != e.b {
			a, b := min(e.a, e.b), max(e.a, e.b)
			need := min(f.widest(words1(e.text, talk, false, k.ink)), 320) + 46
			if numbered {
				need += 24
			}
			have := 0.0
			for i := a + 1; i <= b; i++ {
				have += gap[i]
			}
			if need > have {
				for i := a + 1; i <= b; i++ {
					gap[i] += (need - have) / float64(b-a)
				}
			}
		}
	}
	for _, e := range evs { // what someone tells themselves stands beside their line
		if e.kind == "say" && e.a == e.b && e.a+1 < len(all) {
			gap[e.a+1] = max(gap[e.a+1], min(f.widest(words1(e.text, talk, false, k.ink)), 230)+70)
		}
	}
	x := all[0].w/2 + 24
	headH := 0.0
	for i := range all {
		x += gap[i]
		all[i].x = x
		headH = max(headH, f.height(words1(all[i].name, size, true, k.ink), all[i].w-30)+26)
	}
	width := x + all[len(all)-1].w/2 + 24
	var under, over, frames []shape
	y := headH + 30
	type opened struct {
		y     float64
		a, b  int
		text  string
		elses []shape
	}
	var stack []opened
	reach := func(a, b int) {
		for i := range stack {
			stack[i].a, stack[i].b = min(stack[i].a, a), max(stack[i].b, b)
		}
	}
	steps := 0
	quiet := k.ink.mix(k.ground, 0.35)
	number := func(x, y float64, n int) shape {
		const r = 12
		return shape{kind: oval, Box: Box{x - r, y - r, 2 * r, 2 * r}, fill: k.accent, middle: true, step: steps, name: "Number", text: words1(fmt.Sprint(n), 13, true, k.onAccent)}
	}
	// Conditions stand on the lines, on a piece of their frame's colour.
	condition := func(x, y float64, room float64, on Ink, ps []para) shape {
		w := min(f.widest(ps)+16, room)
		return shape{kind: rect, Box: Box{x, y, w, 24}, round: 6, fill: on, text: ps, middle: true, name: "Condition"}
	}
	var said []shape
	for _, e := range evs {
		switch e.kind {
		case "say":
			reach(min(e.a, e.b), max(e.a, e.b))
			steps++
			hue := k.accent
			if e.dash {
				hue = quiet
			}
			a, b := all[e.a].x, all[e.b].x
			if e.a == e.b {
				w := min(f.widest(words1(e.text, talk, false, k.ink)), 230) + 6
				ps := words1(e.text, talk, false, k.ink)
				ps[0].align = left
				h := max(f.height(ps, w), 34)
				over = append(over, shape{kind: path, segs: []seg{move(a, y+4), line(a+34, y+4), line(a+34, y+h), line(a+3, y+h)}, line: hue, width: 2, at: true, dash: e.dash, step: steps, name: "Arrow"},
					shape{kind: words, Box: Box{a + 44, y, w, h + 4}, text: ps, middle: true, step: steps, name: "Message"})
				if numbered {
					over = append(over, number(a, y+4, e.numbered))
				}
				width = max(width, a+44+w+10)
				y += h + 26
				continue
			}
			room := math.Abs(b-a) - 30
			if numbered {
				room -= 26
			}
			ps := words1(e.text, talk, false, k.ink)
			h := f.height(ps, room)
			off := 0.0
			if numbered {
				off = 13
			}
			over = append(over, shape{kind: words, Box: Box{(a+b)/2 - room/2 + off, y, room, h}, text: ps, step: steps, name: "Message"})
			y += h + 7
			end := b - 3
			if b < a {
				end = b + 3
			}
			over = append(over, shape{kind: path, segs: []seg{move(a, y), line(end, y)}, line: hue, width: 2.2, dash: e.dash, at: true, step: steps, name: "Arrow"})
			if numbered {
				over = append(over, number(a, y, e.numbered))
			}
			y += 30
		case "note":
			reach(e.a, e.b)
			steps++
			a, b := all[e.a].x-all[e.a].w/2, all[e.b].x+all[e.b].w/2
			ps := words1(e.text, 15.5, false, k.ink)
			if w := min(f.widest(ps)+28, 330); b-a < w {
				m := (a + b) / 2
				a, b = m-w/2, m+w/2
			}
			if a < 4 {
				a, b = 4, b+4-a
			}
			width = max(width, b+4)
			h := f.height(ps, b-a-22) + 18
			hue := k.series[3]
			over = append(over, shape{kind: rect, Box: Box{a, y - 4, b - a, h}, round: 6, fill: k.ground.mix(hue, 0.2), line: k.ground.mix(hue, 0.7), width: 1.2, text: ps, middle: true, step: steps, name: "Note"})
			y += h + 22
		case "open":
			stack = append(stack, opened{y: y, a: len(all), b: -1, text: e.text})
			y += 40
		case "else":
			if n := len(stack); n > 0 {
				stack[n-1].elses = append(stack[n-1].elses, shape{Box: Box{Y: y}, text: []para{{size: 14.5, ink: k.dim, align: center, runs: []run{{text: e.text, bold: true}}}}})
				y += 36
			}
		case "close":
			n := len(stack) - 1
			s := stack[n]
			stack = stack[:n]
			if s.b < 0 {
				s.a, s.b = 0, len(all)-1
			}
			in := 8 * float64(n)
			a, b := max(2, all[s.a].x-all[s.a].w/2-14+in), min(width-2, all[s.b].x+all[s.b].w/2+14-in)
			hue := k.series[n%2*6]
			mine := []shape{{kind: rect, Box: Box{a, s.y, b - a, y - s.y}, round: 10, fill: k.ground.mix(hue, 0.05), line: k.ground.mix(hue, 0.45), width: 1.3, name: "Frame"}}
			on := k.ground.mix(hue, 0.05)
			label := []para{{size: 14.5, ink: k.dim, align: center, runs: []run{{text: s.text, bold: true}}}}
			said = append(said, condition(a+8, s.y+7, b-a-16, on, label))
			for _, e := range s.elses {
				mine = append(mine, shape{kind: path, segs: []seg{move(a, e.Y), line(b, e.Y)}, line: k.ground.mix(hue, 0.45), width: 1.3, dash: true, name: "Else"})
				said = append(said, condition(a+8, e.Y+6, b-a-16, on, e.text))
			}
			frames = append(mine, frames...) // what holds others lies below them
			y += 18
		}
	}
	for i := range all {
		under = append(under, shape{kind: path, segs: []seg{move(all[i].x, headH), line(all[i].x, y)}, line: k.hair.mix(k.ink, 0.2), width: 1.5, dash: true, name: "Lifeline"})
	}
	for i := range all {
		hue := k.series[i%len(k.series)]
		under = append(under, shape{kind: rect, Box: Box{all[i].x - all[i].w/2, 2, all[i].w, headH - 2}, round: 10, fill: k.ground.mix(hue, map[bool]float64{true: 0.28, false: 0.14}[k.dark]), line: hue, width: 1.6,
			text: words1(all[i].name, size, true, k.ink), middle: true, name: all[i].name})
	}
	return drawing{w: width, h: y + 6, shapes: slices.Concat(frames, under, said, over)}, nil
}
