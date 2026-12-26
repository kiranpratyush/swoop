// Package input injects mouse and keyboard events through Wayland virtual devices.
// No root, no uinput, no helper processes.
package input

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"swoop/internal/wl"
)

//go:embed us.xkb
var usKeymap []byte

const (
	Left   = 0x110
	Right  = 0x111
	Middle = 0x112

	modShift = 1
	modCtrl  = 4
	modAlt   = 8
	modSuper = 64
)

type Device struct {
	c        *wl.Conn
	ptr, kbd uint32
	start    time.Time
	held     map[uint32]bool // buttons
	keys     map[uint32]bool
}

func New(c *wl.Conn, out *wl.Output) (*Device, error) {
	d := &Device{c: c, start: time.Now(), held: map[uint32]bool{}, keys: map[uint32]bool{}}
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

func (d *Device) now() uint32 { return uint32(time.Since(d.start).Milliseconds()) }

// Move places the pointer at (x, y) in a w×h view of the output.
func (d *Device) Move(x, y, w, h int) error {
	// Aim for the centre of the view pixel, so rounding never lands on a neighbour.
	d.c.Send(d.ptr, 1, nil, d.now(), 2*x+1, 2*y+1, 2*w, 2*h)
	return d.c.Send(d.ptr, 4, nil)
}

func (d *Device) Button(btn uint32, down bool) error {
	state := 0
	if down {
		state = 1
		d.held[btn] = true
	} else {
		delete(d.held, btn)
	}
	d.c.Send(d.ptr, 2, nil, d.now(), btn, state)
	return d.c.Send(d.ptr, 4, nil)
}

func (d *Device) Click(btn uint32, times int, mods uint32) error {
	d.mods(mods)
	defer d.mods(0)
	for i := range times {
		if i > 0 {
			time.Sleep(25 * time.Millisecond)
		}
		d.Button(btn, true)
		time.Sleep(8 * time.Millisecond)
		if err := d.Button(btn, false); err != nil {
			return err
		}
	}
	return nil
}

// Scroll turns the wheel by n notches; positive is down or right.
func (d *Device) Scroll(n int, horizontal bool, mods uint32) error {
	d.mods(mods)
	defer d.mods(0)
	axis, dir := 0, 1
	if horizontal {
		axis = 1
	}
	if n < 0 {
		n, dir = -n, -1
	}
	for range n {
		d.c.Send(d.ptr, 5, nil, 0)
		d.c.Send(d.ptr, 7, nil, d.now(), axis, dir*15*256, dir)
		if err := d.c.Send(d.ptr, 4, nil); err != nil {
			return err
		}
		time.Sleep(4 * time.Millisecond)
	}
	return nil
}

func (d *Device) mods(m uint32) error { return d.c.Send(d.kbd, 2, nil, m, 0, 0, 0) }

func (d *Device) key(code uint32, down bool) error {
	state := 0
	if down {
		state = 1
		d.keys[code] = true
	} else {
		delete(d.keys, code)
	}
	return d.c.Send(d.kbd, 1, nil, d.now(), code, state)
}

// Combo is a parsed "ctrl+shift+t".
type Combo struct {
	Mods uint32
	Code uint32 // 0 when only modifiers were named
}

func ParseCombo(s string) (Combo, error) {
	var c Combo
	parts := strings.Split(s, "+")
	if strings.HasSuffix(s, "+") { // "ctrl++" or "+"
		parts = append(strings.Split(strings.TrimRight(s, "+"), "+"), "plus")
	}
	for i, p := range parts {
		if p == "" {
			continue
		}
		if m, ok := modNames[strings.ToLower(p)]; ok {
			c.Mods |= m
			if i == len(parts)-1 {
				c.Code = modCodes[m]
			}
			continue
		}
		if i != len(parts)-1 {
			return c, fmt.Errorf("unknown modifier %q in %q", p, s)
		}
		if code, ok := keyNames[strings.ToLower(p)]; ok {
			c.Code = code
			continue
		}
		r := []rune(p)
		k, ok := usKeys[r[0]]
		if len(r) != 1 || !ok {
			return c, fmt.Errorf("unknown key %q", p)
		}
		c.Code = k.code
		// "ctrl+T" means ctrl+t; symbols such as "?" do need their shift.
		if k.shift && !(r[0] >= 'A' && r[0] <= 'Z' && c.Mods != 0) {
			c.Mods |= modShift
		}
	}
	return c, nil
}

// ParseMods parses modifiers alone, as used by clicks and scrolls.
func ParseMods(s string) (uint32, error) {
	var m uint32
	for _, p := range strings.Split(s, "+") {
		if p == "" {
			continue
		}
		v, ok := modNames[strings.ToLower(p)]
		if !ok {
			return 0, fmt.Errorf("unknown modifier %q", p)
		}
		m |= v
	}
	return m, nil
}

// Press holds a combo down for the given time, then releases it.
func (d *Device) Press(ctx context.Context, c Combo, hold time.Duration) error {
	mods := c.Mods
	d.mods(mods)
	defer d.mods(0)
	if c.Code == 0 {
		return nil
	}
	d.key(c.Code, true)
	select {
	case <-ctx.Done():
	case <-time.After(max(hold, 2*time.Millisecond)):
	}
	return d.key(c.Code, false)
}

func (d *Device) Type(ctx context.Context, text string) error {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		if _, ok := usKeys[r]; !ok {
			// Outside the US keymap (accents, emoji): wtype builds a keymap on the fly.
			if out, err := exec.CommandContext(ctx, "wtype", "--", text).CombinedOutput(); err != nil {
				return fmt.Errorf("typing non-US text needs wtype: %v %s", err, out)
			}
			return nil
		}
	}
	defer d.mods(0)
	shift := false
	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		k := usKeys[r]
		if k.shift != shift {
			shift = k.shift
			m := uint32(0)
			if shift {
				m = modShift
			}
			d.mods(m)
		}
		d.key(k.code, true)
		if err := d.key(k.code, false); err != nil {
			return err
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

// ReleaseAll lifts anything still held, so an aborted drag never leaves a stuck button.
func (d *Device) ReleaseAll() {
	for b := range d.held {
		d.Button(b, false)
	}
	for k := range d.keys {
		d.key(k, false)
	}
	d.mods(0)
	d.c.Sync()
}
