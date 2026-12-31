package desktop

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/draw"
	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/screen"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// easel is a paint program: a row of colours at the top, and a canvas below it.
type easel struct {
	*pair
	pix     []byte
	w, h    int
	colours []color.RGBA
	brush   float64
	colour  color.RGBA
	stuck   bool // clicks on colours do nothing
	open    bool // the dialog with a text box for the code of a colour
	bare    bool // which takes it without its #
	in, all bool // the cursor is in the box, and what is there is selected
	ctrl    bool
	code    string
	box     int // of red, green and blue, from 1
	parts   [5]string
	x, y    float64
	down    bool
}

const (
	rowOfColours = 30
	other        = 0.1 // colours less alike than this are not the same one
)

func newEasel(w, h int, brush float64, colours ...color.RGBA) *easel {
	e := &easel{pair: newPair(), w: w, h: h, brush: brush, pix: make([]byte, w*h*4)}
	for i := range e.pix {
		e.pix[i] = 255
	}
	e.add(colours...)
	return e
}

func (e *easel) add(cs ...color.RGBA) {
	for _, c := range cs {
		for y := range 20 {
			for x := range 16 {
				e.set(len(e.colours)*20+x, 5+y, c)
			}
		}
		e.colours = append(e.colours, c)
	}
}

func (e *easel) swatches() (out []int) {
	for i := range e.colours {
		out = append(out, i*20+8, 15)
	}
	return out
}

func (e *easel) set(x, y int, c color.RGBA) {
	if x >= 0 && y >= 0 && x < e.w && y < e.h {
		copy(e.pix[(y*e.w+x)*4:], []byte{c.B, c.G, c.R, 255})
	}
}

func (e *easel) at(x, y int) color.RGBA {
	q := e.pix[(y*e.w+x)*4:]
	return color.RGBA{q[2], q[1], q[0], 255}
}

func (e *easel) Display(name string) (platform.Display, error) {
	return easelGlass{glass{e.pair, name}, e}, nil
}

type easelGlass struct {
	glass
	e *easel
}

func (g easelGlass) Size() (int, int)  { return g.e.w, g.e.h }
func (g easelGlass) Units() (int, int) { return g.e.w, g.e.h }
func (g easelGlass) Grab(context.Context) (*screen.Frame, error) {
	defer g.e.lock()()
	return (&screen.Frame{Pix: g.e.pix, W: g.e.w, H: g.e.h, Stride: g.e.w * 4}).Clone(), nil
}

func (g easelGlass) Move(x, y, w, h int) error {
	defer g.e.lock()()
	e := g.e
	ax, ay := e.x, e.y
	e.x, e.y = (float64(x)+0.5)*float64(e.w)/float64(w), (float64(y)+0.5)*float64(e.h)/float64(h)
	if !e.down {
		return nil
	}
	n := 1 + int(max(e.x-ax, ax-e.x, e.y-ay, ay-e.y))
	r := e.brush / 2
	for i := range n + 1 {
		t := float64(i) / float64(n)
		cx, cy := ax+(e.x-ax)*t, ay+(e.y-ay)*t
		for v := int(cy - r); v <= int(cy+r); v++ {
			for u := int(cx - r); u <= int(cx+r); u++ {
				if a, b := float64(u)+0.5-cx, float64(v)+0.5-cy; a*a+b*b <= r*r && v > rowOfColours {
					e.set(u, v, e.colour)
				}
			}
		}
	}
	return nil
}

func (g easelGlass) Button(b uint32, down bool) error {
	defer g.e.lock()()
	e := g.e
	on := func(x int) bool { return e.x >= float64(x) && e.x < float64(x+20) }
	switch row := e.y < rowOfColours; {
	case b != keys.Left || !down:
	case row && on(260): // opens the dialog, which covers the canvas
		e.open, e.in, e.code = true, false, "#123456"
		e.show()
		return nil
	case e.open && row && on(280):
		e.in, e.all = true, false
		return nil
	case e.open && e.y > 200: // three boxes, for red, green and blue
		e.box, e.in, e.all = 1+int(e.x)/100, true, false
		return nil
	case e.open && row && on(300):
		e.open = false
		e.show()
		code := e.code
		if e.bare && len(code) == 6 {
			code = "#" + code
		} else if e.bare {
			code = ""
		}
		if e.box > 0 {
			var c [3]uint8
			for i := range c {
				n, _ := strconv.Atoi(e.parts[i+1])
				c[i] = uint8(n)
			}
			e.colour, e.box = color.RGBA{c[0], c[1], c[2], 255}, 0
			return nil
		}
		if v, err := strconv.ParseUint(strings.TrimPrefix(code, "#"), 16, 32); err == nil && len(code) == 7 {
			e.colour = color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
		}
		return nil
	case e.open:
		return nil
	}
	if b == keys.Left && down && e.y < rowOfColours {
		if i := int(e.x) / 20; i < len(e.colours) && !e.stuck {
			e.colour = e.colours[i]
		}
		return nil
	}
	e.down = down
	return nil
}

// show draws or takes away the dialog.
func (e *easel) show() {
	c := color.RGBA{255, 255, 255, 255}
	if e.open {
		c = color.RGBA{90, 90, 90, 255}
	}
	for y := range 20 {
		for x := range 30 {
			e.set(285+x, 100+y, c)
		}
	}
}

func (g easelGlass) Hold(mods uint32) error {
	defer g.e.lock()()
	g.e.ctrl = mods&keys.Ctrl != 0
	return nil
}
func (g easelGlass) Key(_ uint32, down bool) error {
	defer g.e.lock()()
	if down && g.e.ctrl {
		g.e.all = true
	}
	return nil
}

func (g easelGlass) Type(_ context.Context, s string) error {
	defer g.e.lock()()
	if e := g.e; e.open && e.in && e.box > 0 {
		if e.all {
			e.parts[e.box], e.all = "", false
		}
		e.parts[e.box] += s
	} else if e.open && e.in {
		if e.all {
			e.code, e.all = "", false
		}
		if e.code += s; len(e.code) > 7 { // a full box takes no more
			e.code = e.code[:7]
		}
	}
	return nil
}

// use gives a way to call draw.
func (e *easel) use(t *testing.T) func(in map[string]any) (tool.Result, error) {
	t.Helper()
	d, err := Open(Config{MaxLong: e.w, Quality: 50}, e, draw.New(studio.NewFinder(filepath.Join(dirs.State(), "swoop", "pictures"))))
	if err != nil {
		t.Fatal(err)
	}
	d.Enter()
	return func(in map[string]any) (tool.Result, error) {
		b, _ := json.Marshal(in)
		return d.Do(context.Background(), "draw", b)
	}
}

func TestPaintsWhatIsOnTheScreen(t *testing.T) {
	defer func(p func(time.Duration)) { draw.Pause = p }(draw.Pause)
	took := time.Duration(0)
	draw.Pause = func(d time.Duration) { took += d }
	wall, coat, spot := color.RGBA{120, 170, 230, 255}, color.RGBA{40, 40, 60, 255}, color.RGBA{220, 40, 40, 255}
	m := image.NewRGBA(image.Rect(0, 0, 420, 420))
	for y := range 420 {
		for x := range 420 {
			c := wall
			if a, b := x-210, y-280; a*a+b*b < 60*60 {
				c = spot
			} else if y > 140 && x > 70 && x < 350 {
				c = coat
			}
			m.SetRGBA(x, y, c)
		}
	}
	file := filepath.Join(t.TempDir(), "p.png")
	f, _ := os.Create(file)
	png.Encode(f, m)
	f.Close()

	e := newEasel(320, 300, 2, color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}, color.RGBA{255, 200, 0, 255})
	draw := e.use(t)
	in := map[string]any{"picture": file, "region": []int{40, 40, 280, 280}, "paint": true, "background": true}
	says := func(want string) {
		t.Helper()
		r, err := draw(in)
		if s := r.Text; err == nil && !strings.Contains(s, want) || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("says %q, %v; want %q", s, err, want)
		}
	}
	says("#78aae6")
	in["swatches"] = e.swatches()
	says("the brush is 2 pixels wide")
	e.add(wall, coat, spot)
	in["swatches"] = e.swatches()
	says("the brush is 2 pixels wide")
	e.stuck = true
	e.brush, e.colour = 7, color.RGBA{0, 200, 0, 255}
	says("it came out as #00c800")
	e.stuck = false
	took = 0
	says("All 3 coats are on")
	wrong := 0
	for y := range 240 {
		for x := range 240 {
			if studio.Unlike(e.at(40+x, 40+y), m.RGBAAt(x*420/240, y*420/240)) > other {
				wrong++
			}
		}
	}
	if wrong > 240*240*6/100 {
		t.Errorf("%d of %d places are not as in the picture", wrong, 240*240)
	}
	if took > 60*time.Second {
		t.Errorf("takes %v", took)
	}
	t.Logf("%v, %d wrong", took, wrong)

	// The same by codes, in a dialog.
	for _, bare := range []bool{false, true} {
		e.bare = bare
		for y := 40; y < 280; y++ {
			for x := 40; x < 280; x++ {
				e.set(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
		delete(in, "swatches")
		in["dialog"], in["hex"], in["ok"] = []int{270, 15}, []int{290, 15}, []int{310, 15}
		says("All 3 coats are on")
		for _, q := range [][2]int{{50, 50}, {90, 240}, {160, 200}} {
			if c := m.RGBAAt((q[0]-40)*420/240, (q[1]-40)*420/240); studio.Unlike(e.at(q[0], q[1]), c) > other {
				t.Errorf("%v is %v, not %v", q, e.at(q[0], q[1]), c)
			}
		}
	}

	// The same by three numbers.
	for y := 40; y < 280; y++ {
		for x := 40; x < 280; x++ {
			e.set(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	e.parts = [5]string{"", "9", "9", "9"}
	in["hex"] = []int{50, 250, 150, 250, 250, 250, 1, 2}
	says("hex may also be three")
	in["hex"] = []int{50, 250, 150, 250, 250, 250}
	says("All 3 coats are on")
	if c := e.at(160, 200); studio.Unlike(c, spot) > other {
		t.Errorf("three numbers make %v, not %v", c, spot)
	}

	// Saved palette is reused on continuation calls (`from` without resending `hex`).
	delete(in, "hex")
	delete(in, "dialog")
	delete(in, "ok")
	in["from"] = 4
	says("done already")

	in = map[string]any{"picture": file, "region": []int{40, 40, 280, 280}}
	e.colour = color.RGBA{0, 200, 0, 255}
	says("would make blots")
	e.brush = 2
	says("Drew")
}
