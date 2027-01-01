package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"

	"swoop/internal/keys"
	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// host is the desktop as plugins see it.
type host struct{ d *Desktop }

// pen caches the active monitor bounds for the duration of a stroke batch so Taken does not
// query the window manager over IPC on every line.
type pen struct {
	host
	at image.Rectangle
	ok bool
}

var (
	_ plugin.Host = host{}
	_ plugin.Pen  = pen{}
)

func (h host) Size() (int, int)                                { return h.d.Size() }
func (h host) Grab(ctx context.Context) (*screen.Frame, error) { return h.d.eye.Grab(ctx) }

func (h host) Windows() (titles []string) {
	ws, err := h.d.wins()
	if err != nil {
		return nil
	}
	shown := map[string]string{} // workspace by monitor
	for _, m := range h.d.sys.Monitors() {
		shown[m.Name] = m.Workspace
	}
	for _, w := range ws {
		switch {
		case w.Title == "" || w.Minimized || w.Workspace != shown[w.Monitor]:
		case w.Focused:
			titles = append([]string{w.Title}, titles...)
		default:
			titles = append(titles, w.Title)
		}
	}
	return titles
}

func (h host) Bare() { h.d.ignore(h.d.cx, h.d.cy) }

func (h host) Pen() plugin.Pen {
	p := pen{host: h}
	for _, m := range h.d.sys.Monitors() {
		if m.Name == h.d.in.Name() {
			p.at, p.ok = m.At, true
			break
		}
	}
	return p
}

func (h host) Rest(ctx context.Context, how screen.Settle) error {
	_, _, err := h.d.eye.WaitSettled(ctx, how, nil)
	return err
}

func (h host) Click(at []int) error {
	if at == nil {
		return errors.New("click needs a place")
	}
	if err := h.d.point(at); err != nil {
		return err
	}
	return h.d.in.Click(keys.Left, 1, 0)
}

func (h host) Press(ctx context.Context, combo string) error {
	c, err := keys.ParseCombo(combo)
	if err != nil {
		return err
	}
	return h.d.in.Press(ctx, c, 0)
}

func (h host) Type(ctx context.Context, text string) (bool, error) { return h.d.typeOut(ctx, text) }

func (h host) Watch() func() error {
	d := h.d
	was, wasY, _ := d.sys.Cursor()
	return func() error {
		if x, y, ok := d.sys.Cursor(); d.cfg.Takeover && ok && (max(x-was, was-x) > 25 || max(y-wasY, wasY-y) > 25) {
			return ErrTakeover
		}
		return nil
	}
}

func (h host) To(x, y float64) error {
	const fine = 8 // or curves get corners
	d := h.d
	d.cx, d.cy = int(x), int(y)
	return d.in.Move(int(x*fine), int(y*fine), d.w*fine, d.h*fine)
}

func (p pen) Taken() error {
	d := p.d
	x, y, ok := d.sys.Cursor()
	if !d.cfg.Takeover || !ok || !p.ok {
		return nil
	}
	tx, ty := p.at.Min.X+d.cx*p.at.Dx()/d.w, p.at.Min.Y+d.cy*p.at.Dy()/d.h
	if max(x-tx, tx-x) > 40 || max(y-ty, ty-y) > 40 {
		return ErrTakeover
	}
	return nil
}

func (h host) Down(down bool) error { return h.d.in.Button(keys.Left, down) }
func (h host) Sync()                { h.d.in.Sync() }

func (h host) Shown() {
	if d := h.d; d.OnPoint != nil {
		d.OnPoint(d.in.Name(), float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), false)
	}
}

// add takes in a plugin's tools. Two of the same name would leave the model with one that
// it did not mean.
func (d *Desktop) add(p plugin.Plugin) error {
	for _, t := range p.Tools(host{d}) {
		if tool.Find(d.tools, t.Name()) != nil {
			return fmt.Errorf("plugin %s: there already is a tool called %s", p.Name(), t.Name())
		}
		d.tools = append(d.tools, t)
	}
	d.plugins = append(d.plugins, p)
	if r, ok := p.(plugin.Reader); ok {
		d.readers = append(d.readers, r)
	}
	return nil
}
