//go:build windows

package windows

import (
	"context"
	"sync"

	"swoop/internal/platform"
	"swoop/internal/screen"
)

// display is one monitor: pictures of it, and hands on it.
type display struct {
	*device
	mu   sync.Mutex
	desk uintptr // the whole desktop, to copy from
	bufs [3]*bitmap
	next int
}

func (*Windows) Display(name string) (platform.Display, error) {
	s, err := find(name)
	if err != nil {
		return nil, err
	}
	d := &display{device: &device{at: s}}
	dc, _, e := createDC.Call(ptr(wide("DISPLAY")), 0, 0, 0)
	if err := failed("CreateDC", dc, e); err != nil {
		return nil, err
	}
	d.desk = dc
	for i := range d.bufs {
		if d.bufs[i], err = newBitmap(s.at.Dx(), s.at.Dy()); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *display) Name() string     { return d.at.name }
func (d *display) Size() (int, int) { return d.at.at.Dx(), d.at.at.Dy() }
func (d *display) Units() (int, int) {
	return units(d.at)
}

func units(s screenAt) (int, int) {
	return int(float64(s.at.Dx())/s.scale() + 0.5), int(float64(s.at.Dy())/s.scale() + 0.5)
}

func (d *display) Grab(ctx context.Context) (*screen.Frame, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b := d.bufs[d.next]
	d.next = (d.next + 1) % len(d.bufs)
	const copyPixels = 0xCC0020
	r, _, err := bitBlt.Call(b.dc, 0, 0, uintptr(b.w), uintptr(b.h), d.desk, uintptr(d.at.at.Min.X), uintptr(d.at.at.Min.Y), copyPixels)
	if err := failed("screen capture", r, err); err != nil {
		return nil, err
	}
	gdiFlush.Call()
	return &screen.Frame{Pix: b.pix, W: b.w, H: b.h, Stride: b.w * 4}, nil
}
