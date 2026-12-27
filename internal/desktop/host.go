package desktop

import (
	"context"
	"errors"
	"fmt"

	"swoop/internal/keys"
	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// host is the desktop as plugins see it.
type host struct{ d *Desktop }

var (
	_ plugin.Host = host{}
	_ plugin.Pen  = host{}
)

func (h host) Size() (int, int)                                { return h.d.Size() }
func (h host) Grab(ctx context.Context) (*screen.Frame, error) { return h.d.eye.Grab(ctx) }
func (h host) Bare()                                           { h.d.ignore(h.d.cx, h.d.cy) }
func (h host) Pen() plugin.Pen                                 { return h }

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

func (h host) Taken() error {
	d := h.d
	x, y, ok := d.sys.Cursor()
	if !d.cfg.Takeover || !ok {
		return nil
	}
	for _, m := range d.sys.Monitors() {
		if m.Name == d.in.Name() {
			tx, ty := m.At.Min.X+d.cx*m.At.Dx()/d.w, m.At.Min.Y+d.cy*m.At.Dy()/d.h
			if max(x-tx, tx-x) > 40 || max(y-ty, ty-y) > 40 {
				return ErrTakeover
			}
		}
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

func (h host) Show(ctx context.Context, file string) error {
	d := h.d
	if d.apart() { // it may come up in front of what the user is doing
		if err := d.take(ctx, false); err != nil {
			return err
		}
		defer d.acted()
		defer d.awaitOpened(ctx)
	}
	d.opening = d.windows()
	d.expect()
	return d.sys.Show(file)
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
