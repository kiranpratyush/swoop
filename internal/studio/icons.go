package studio

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"strconv"
	"strings"
	"sync"
)

// The icons are from Lucide (ISC licence, see THIRD_PARTY.md), packed by icons/pack.go.
//
//go:embed icons/icons.gz
var packed []byte

type icon struct {
	names, tags []string
	path        string
}

var icons = sync.OnceValue(func() (all []icon) {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil
	}
	b, _ := io.ReadAll(z)
	for l := range strings.SplitSeq(string(b), "\n") {
		if f := strings.SplitN(l, "|", 3); len(f) == 3 {
			all = append(all, icon{strings.Fields(f[0]), strings.Split(f[1], ","), f[2]})
		}
	}
	return all
})

var iconFor sync.Map // what was asked for, to *icon

// findIcon takes a name or a word for what it should show.
func findIcon(want string) *icon {
	want = strings.Join(strings.FieldsFunc(strings.ToLower(want), func(r rune) bool { return r == ' ' || r == '_' || r == '-' }), "-")
	if want == "" {
		return nil
	}
	if i, ok := iconFor.Load(want); ok {
		return i.(*icon)
	}
	var best *icon
	most := 0
	all := icons()
	for i := range all {
		if n := all[i].fits(want); n > most {
			best, most = &all[i], n
		}
	}
	iconFor.Store(want, best)
	return best
}

func same(a, b string) bool {
	one := func(s string) string {
		if len(s) > 3 {
			s = strings.TrimSuffix(strings.TrimSuffix(s, "s"), "e")
		}
		return s
	}
	return a == b || one(a) == one(b)
}

// fits says how well an icon answers. All of what is asked for must be in it: a wrong
// picture is worse than none.
func (i *icon) fits(want string) int {
	best := 0
	for _, n := range i.names {
		if n == want {
			return 1000
		}
		if same(n, want) {
			best = max(best, 900)
		}
	}
	parts := strings.Split(want, "-")
	for _, n := range i.names {
		has := strings.Split(n, "-")
		hit := 0
		for _, p := range parts {
			for j, h := range has {
				if same(p, h) {
					hit += 2
					if j == 0 {
						hit++
					}
					break
				}
			}
		}
		if hit >= 2*len(parts) {
			best = max(best, 400+20*hit-30*len(has))
		}
	}
	for at, t := range i.tags {
		if same(strings.ReplaceAll(t, " ", "-"), want) {
			best = max(best, 300-5*min(at, 12)-20*strings.Count(i.names[0], "-"))
		}
	}
	return best
}

// segs reads the packed path, for a box of 24 by 24 put where it is wanted.
func (i *icon) segs(b Box) (out []seg) {
	k := min(b.W, b.H) / 24 / 20
	x, y := b.X+(b.W-480*k)/2, b.Y+(b.H-480*k)/2
	s := i.path
	for len(s) > 0 {
		g := seg{op: s[0]}
		n := strings.IndexAny(s[1:], "MLCZ")
		if n < 0 {
			n = len(s) - 1
		}
		f := strings.Fields(s[1 : 1+n])
		for j := 0; j+1 < len(f) && j < 6; j += 2 {
			a, _ := strconv.Atoi(f[j])
			b, _ := strconv.Atoi(f[j+1])
			g.p[j/2] = Pt{x + float64(a)*k, y + float64(b)*k}
		}
		out = append(out, g)
		s = s[1+n:]
	}
	return out
}

func (k *look) icon(want string, b Box, ink Ink, step int) (shape, bool) {
	i := findIcon(want)
	if i == nil {
		return shape{}, false
	}
	w := 2.0
	if k.style.light {
		w = 1.4
	} else if k.style.box == barred {
		w = 2.5
	}
	return shape{kind: path, segs: i.segs(b), line: ink, width: min(b.W, b.H) / 24 * w, blunt: true, name: "Icon " + i.names[0], step: step}, true
}
