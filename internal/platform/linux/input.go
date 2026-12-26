//go:build linux

package linux

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"swoop/internal/keys"
	"swoop/internal/platform/linux/wl"
)

//go:embed us.xkb
var usKeymap []byte

// device injects mouse and keyboard events through Wayland virtual devices: no root, no
// uinput, no helper processes.
type device struct {
	c        *wl.Conn
	ptr, kbd uint32
	start    time.Time
}

func newDevice(c *wl.Conn, out *wl.Output) (*device, error) {
	d := &device{c: c, start: time.Now()}
	pm, err := c.Bind("zwlr_virtual_pointer_manager_v1", 2, nil)
	if err != nil {
		return nil, err
	}
	d.ptr = c.NewID(nil)
	c.Send(pm, 2, nil, c.Seat, out.ID, d.ptr)
	km, err := c.Bind("zwp_virtual_keyboard_manager_v1", 1, nil)
	if err != nil {
		return nil, err
	}
	d.kbd = c.NewID(nil)
	c.Send(km, 0, nil, c.Seat, d.kbd)
	keymap := append(bytes.Clone(usKeymap), 0)
	fd, mem, err := wl.Memfd(len(keymap))
	if err != nil {
		return nil, err
	}
	copy(mem, keymap)
	c.Send(d.kbd, 0, []int{fd}, 1, len(keymap))
	syscall.Close(fd)
	return d, c.Sync()
}

func (d *device) now() uint32 { return uint32(time.Since(d.start).Milliseconds()) }

// Move places the pointer at (x, y) in a w×h view of the output.
func (d *device) Move(x, y, w, h int) error {
	// Aim for the centre of the view pixel, so rounding never lands on a neighbour.
	d.c.Send(d.ptr, 1, nil, d.now(), 2*x+1, 2*y+1, 2*w, 2*h)
	return d.c.Send(d.ptr, 4, nil)
}

func (d *device) Button(btn uint32, down bool) error {
	state := 0
	if down {
		state = 1
	}
	d.c.Send(d.ptr, 2, nil, d.now(), btn, state)
	return d.c.Send(d.ptr, 4, nil)
}

func (d *device) Hold(m uint32) error { return d.c.Send(d.kbd, 2, nil, m, 0, 0, 0) }

func (d *device) Key(code uint32, down bool) error {
	state := 0
	if down {
		state = 1
	}
	return d.c.Send(d.kbd, 1, nil, d.now(), code, state)
}

func (d *device) Type(ctx context.Context, text string) error {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		if _, ok := keys.US[r]; !ok {
			// Outside the US keymap (accents, emoji): wtype builds a keymap on the fly.
			if out, err := exec.CommandContext(ctx, "wtype", "--", text).CombinedOutput(); err != nil {
				return fmt.Errorf("typing non-US text needs wtype: %v %s", err, out)
			}
			return nil
		}
	}
	defer d.Hold(0)
	shift := false
	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		k := keys.US[r]
		if k.Shift != shift {
			shift = k.Shift
			m := uint32(0)
			if shift {
				m = keys.Shift
			}
			d.Hold(m)
		}
		d.Key(k.Code, true)
		if err := d.Key(k.Code, false); err != nil {
			return err
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

// Wheel turns the wheel by one notch.
func (d *device) Wheel(step int, horizontal bool) error {
	axis := 0
	if horizontal {
		axis = 1
	}
	d.c.Send(d.ptr, 5, nil, 0)
	d.c.Send(d.ptr, 7, nil, d.now(), axis, step*15*256, step)
	return d.c.Send(d.ptr, 4, nil)
}

func (d *device) Sync() { d.c.Sync() }

// display is one monitor: pictures of it, and hands on it.
type display struct {
	*device
	*capturer
	out *wl.Output
}

func (d *display) Name() string      { return d.out.Name }
func (d *display) Size() (int, int)  { return d.out.W, d.out.H }
func (d *display) Units() (int, int) { return d.out.LogicalSize() }
