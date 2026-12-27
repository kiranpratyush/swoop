package platform

import (
	"context"
	"sync"
	"time"

	"swoop/internal/keys"
)

// Hands makes gestures out of what a Display can do, and lets go of everything if they are
// broken off.
type Hands struct {
	Display
	// Frozen, if set, is an error for as long as nothing may be touched.
	Frozen func() error

	mu      sync.Mutex
	buttons map[uint32]bool
	keys    map[uint32]bool
}

func NewHands(d Display) *Hands {
	return &Hands{Display: d, buttons: map[uint32]bool{}, keys: map[uint32]bool{}}
}

func note(mu *sync.Mutex, in map[uint32]bool, k uint32, down bool) {
	mu.Lock()
	defer mu.Unlock()
	if down {
		in[k] = true
	} else {
		delete(in, k)
	}
}

func (h *Hands) still() error {
	if h.Frozen != nil {
		return h.Frozen()
	}
	return nil
}

func (h *Hands) Move(x, y, w, ht int) error {
	if err := h.still(); err != nil {
		return err
	}
	return h.Display.Move(x, y, w, ht)
}

func (h *Hands) Wheel(step int, horizontal bool) error {
	if err := h.still(); err != nil {
		return err
	}
	return h.Display.Wheel(step, horizontal)
}

func (h *Hands) Hold(mods uint32) error {
	if err := h.still(); err != nil && mods != 0 {
		return err
	}
	return h.Display.Hold(mods)
}

func (h *Hands) Key(code uint32, down bool) error {
	if err := h.still(); err != nil && down {
		return err
	}
	return h.Display.Key(code, down)
}

func (h *Hands) Type(ctx context.Context, text string) error {
	if err := h.still(); err != nil {
		return err
	}
	return h.Display.Type(ctx, text)
}

// Letting go is always possible.
func (h *Hands) Button(b uint32, down bool) error {
	if err := h.still(); err != nil && down {
		return err
	}
	note(&h.mu, h.buttons, b, down)
	return h.Display.Button(b, down)
}

func (h *Hands) Click(button uint32, times int, mods uint32) error {
	if err := h.Hold(mods); err != nil {
		return err
	}
	defer h.Hold(0)
	for i := range times {
		if i > 0 {
			time.Sleep(25 * time.Millisecond)
		}
		if err := h.Button(button, true); err != nil {
			return err
		}
		time.Sleep(8 * time.Millisecond)
		if err := h.Button(button, false); err != nil {
			return err
		}
	}
	return nil
}

// Scroll turns the wheel by n notches; positive is down or right.
func (h *Hands) Scroll(n int, horizontal bool, mods uint32) error {
	h.Hold(mods)
	defer h.Hold(0)
	step := 1
	if n < 0 {
		n, step = -n, -1
	}
	for range n {
		if err := h.Wheel(step, horizontal); err != nil {
			return err
		}
		time.Sleep(4 * time.Millisecond)
	}
	return nil
}

// Press holds a combo down for the given time, then releases it.
func (h *Hands) Press(ctx context.Context, c keys.Combo, hold time.Duration) error {
	if err := h.still(); err != nil {
		return err
	}
	h.Hold(c.Mods)
	defer h.Hold(0)
	if c.Code == 0 {
		return nil
	}
	note(&h.mu, h.keys, c.Code, true)
	if err := h.Key(c.Code, true); err != nil {
		note(&h.mu, h.keys, c.Code, false)
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(max(hold, 2*time.Millisecond)):
	}
	note(&h.mu, h.keys, c.Code, false)
	return h.Key(c.Code, false)
}

// ReleaseAll lifts anything still held, so an aborted drag never leaves a stuck button.
func (h *Hands) ReleaseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for b := range h.buttons {
		h.Display.Button(b, false)
		delete(h.buttons, b)
	}
	for k := range h.keys {
		h.Display.Key(k, false)
		delete(h.keys, k)
	}
	h.Hold(0)
	h.Sync()
}
