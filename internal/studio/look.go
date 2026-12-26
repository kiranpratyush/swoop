package studio

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

// look is how everything in one piece of work is coloured and set. All of it follows from
// one colour and from whether it is dark, so that whatever is asked for goes together.
type look struct {
	base              *template // or nil
	style             *style
	dark, serif       bool
	motion            int // 0 still, 1 pages fade, 2 things appear one by one
	w, h              float64
	pixels            [2]int // asked for; zero if not
	accent            Ink    // strong, for areas
	onAccent          Ink    // text on it
	loud              Ink    // the accent as text on the ground
	ground, card, ink Ink
	dim, hair, deep   Ink // deep is a dark ground in the accent's hue
	series            []Ink
	apart             []Ink // of the series, those that are not much like the accent
	fonts             *fonts
}

var (
	white  = Ink{255, 255, 255, 1}
	isHex  = regexp.MustCompile(`^#?([0-9a-fA-F]{6}|[0-9a-fA-F]{3})$`)
	isSize = regexp.MustCompile(`^(\d{2,5})[x×](\d{2,5})$`)
)

// colour reads #rgb, #rrggbb or a name as CSS has it.
func colour(s string) (Ink, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if c, ok := colornames.Map[s]; ok {
		return Ink{c.R, c.G, c.B, 1}, true
	}
	m := isHex.FindStringSubmatch(s)
	if m == nil || s[0] != '#' && len(s) != 6 {
		return Ink{}, false
	}
	h := m[1]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	n, _ := strconv.ParseUint(h, 16, 32)
	return Ink{uint8(n >> 16), uint8(n >> 8), uint8(n), 1}, true
}

func shade(s string) Ink { i, _ := colour(s); return i }

// The colours that tell series apart, in an order in which neighbours stay distinct for
// colour-blind readers too.
var (
	onLight = []Ink{shade("#257de0"), shade("#f47230"), shade("#00b894"), shade("#f2a600"), shade("#ee7fac"), shade("#008a17"), shade("#6a4ce2"), shade("#ec4647")}
	onDark  = []Ink{shade("#338ced"), shade("#e76624"), shade("#00a888"), shade("#d28e05"), shade("#e24d8b"), shade("#0aac23"), shade("#9887ef"), shade("#eb6263")}
)

// newLook reads what is wished for, such as "dark #c0392b lively". Words it does not know
// are left alone. seen is the colour of the first picture, taken if none is named.
func newLook(wish string, seen Ink) *look {
	k := &look{motion: 1, w: 1280, h: 720, style: &styles[0]}
	pick, named, day := Ink{}, false, false
	for _, w := range strings.FieldsFunc(strings.ToLower(wish), func(r rune) bool { return r == ' ' || r == ',' || r == ';' }) {
		switch w {
		case "dark":
			k.dark = true
		case "light":
			k.dark, day = false, true
		case "serif":
			k.serif = true
		case "still":
			k.motion = 0
		case "calm":
			k.motion = 1
		case "lively":
			k.motion = 2
		default:
			if m := isSize.FindStringSubmatch(w); m != nil {
				a, _ := strconv.Atoi(m[1])
				b, _ := strconv.Atoi(m[2])
				if a >= 200 && b >= 200 && a <= 8000 && b <= 8000 {
					k.pixels = [2]int{a, b}
					s := math.Sqrt(1280 * 720 / float64(a*b))
					k.w, k.h = math.Round(float64(a)*s), math.Round(float64(b)*s)
				}
			} else if s := styleOf(w); s != nil {
				k.style = s
			} else if c, ok := colour(w); ok && !named {
				pick, named = c, true
			}
		}
	}
	k.dark = k.dark || k.style.night && !day
	if !named {
		if pick = seen; pick.none() {
			pick = shade("#3557d6")
		}
	}
	k.colours(pick)
	k.fonts = theFonts(k.style, k.serif)
	return k
}

func (k *look) colours(pick Ink) {
	l, c, h := pick.lch()
	tint := func(light, most float64) Ink { return lch(light, min(c, most), h) }
	k.deep = tint(0.24, 0.07)
	if k.dark {
		k.ground, k.card, k.ink, k.dim, k.hair = tint(0.18, 0.018), tint(0.245, 0.024), tint(0.965, 0.006), tint(0.76, 0.018), tint(0.36, 0.022)
		k.accent = lch(min(max(l, 0.62), 0.8), min(max(c, 0.02), 0.19), h)
		k.series = onDark
	} else {
		k.ground, k.card, k.ink, k.dim, k.hair = tint(0.995, 0.003), tint(0.962, 0.012), tint(0.24, 0.03), tint(0.49, 0.025), tint(0.89, 0.012)
		k.accent = lch(min(max(l, 0.38), 0.7), min(c, 0.2), h)
		k.series = onLight
	}
	if k.style.back == paper && !k.dark { // paper is warm whatever is printed on it
		k.ground, k.card, k.hair = lch(0.978, 0.011, 1.45), lch(0.945, 0.018, 1.45), lch(0.87, 0.018, 1.45)
	}
	if k.style.back == dusk && k.dark {
		k.ground, k.card, k.hair = tint(0.15, 0.035), tint(0.235, 0.045), tint(0.37, 0.05)
	}
	k.apart = nil
	l, c, h = k.accent.lch()
	for _, s := range k.series {
		if x, y, z := s.lch(); c < 0.03 || math.Hypot(l-x, 2*math.Hypot(c*math.Cos(h)-y*math.Cos(z), c*math.Sin(h)-y*math.Sin(z))) > 0.2 {
			k.apart = append(k.apart, s)
		}
	}
	k.onAccent = readable(k.accent)
	// As text it must be read, whatever colour was asked for.
	k.loud = legible(legible(k.accent, k.ground, k.dark), k.card, k.dark)
}

// legible moves a colour away from what is behind it until text in it can be read.
func legible(c, on Ink, dark bool) Ink {
	for i := 0; i < 40 && contrast(c, on) < 4.5; i++ {
		x, y, z := c.lch()
		if dark {
			x += 0.015
		} else {
			x -= 0.015
		}
		c = lch(x, y, z)
	}
	return c
}

// readable is white or nearly black, whichever is easier to read on this.
func readable(on Ink) Ink {
	dark := Ink{20, 22, 28, 1}
	if contrast(white, on) >= 3.4 || contrast(white, on) >= contrast(dark, on) {
		return white
	}
	return dark
}

func (i Ink) linear() (r, g, b float64) {
	f := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return f(i.R), f(i.G), f(i.B)
}

func contrast(a, b Ink) float64 {
	f := func(i Ink) float64 { r, g, b := i.linear(); return 0.2126*r + 0.7152*g + 0.0722*b }
	x, y := f(a), f(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// lch gives lightness, strength and hue as the eye judges them (OKLCH).
func (i Ink) lch() (l, c, h float64) {
	r, g, b := i.linear()
	x := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	y := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	z := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	l = 0.2104542553*x + 0.7936177850*y - 0.0040720468*z
	p := 1.9779984951*x - 2.4285922050*y + 0.4505937099*z
	q := 0.0259040371*x + 0.7827717662*y - 0.8086757660*z
	return l, math.Hypot(p, q), math.Atan2(q, p)
}

// lch is the nearest colour a screen can show; one that is too strong becomes weaker.
func lch(l, c, h float64) Ink {
	for ; ; c -= 0.005 {
		p, q := c*math.Cos(h), c*math.Sin(h)
		x := l + 0.3963377774*p + 0.2158037573*q
		y := l - 0.1055613458*p - 0.0638541728*q
		z := l - 0.0894841775*p - 1.2914855480*q
		x, y, z = x*x*x, y*y*y, z*z*z
		v := [3]float64{4.0767416621*x - 3.3077115913*y + 0.2309699292*z, -1.2684380046*x + 2.6097574011*y - 0.3413193965*z, -0.0041960863*x - 0.7034186147*y + 1.7076147010*z}
		ok := true
		var out [3]uint8
		for i, f := range v {
			ok = ok && f > -0.0005 && f < 1.0005
			f = min(max(f, 0), 1)
			if f <= 0.0031308 {
				f *= 12.92
			} else {
				f = 1.055*math.Pow(f, 1/2.4) - 0.055
			}
			out[i] = uint8(math.Round(f * 255))
		}
		if ok || c <= 0 {
			return Ink{out[0], out[1], out[2], 1}
		}
	}
}
