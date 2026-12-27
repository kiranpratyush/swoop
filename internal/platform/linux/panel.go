//go:build linux

package linux

import (
	"fmt"
	"image"
	"sync"
	"syscall"

	"swoop/internal/platform/linux/wl"
	"swoop/internal/ui"
)

// wayland is a Screen for compositors with layer shell: Hyprland, sway and others.
type wayland struct {
	c            *wl.Conn
	comp, shell  uint32
	region       uint32 // empty, so every click passes through
	panel, arrow *layer
	edges        [ui.Sides]*layer

	shape  uint32
	shapes uint32 // for the look of the cursor; 0 if the compositor has none
	seat   uint32

	mu        sync.Mutex
	mice      bool // there is a mouse
	keys      bool // and a keyboard
	following bool // and we hear of it
	clicked   func(ui.Button)
	buttons   [ui.Buttons]*layer

	keyboard bool // we have asked for it
	typed    func(ui.Stroke)
	gone     chan struct{} // closed when the keyboard is no longer ours
}

// Namespace identifies swoop's surfaces to the compositor.
const Namespace = "swoop-panel"

func newPanel() (ui.Screen, error) {
	c, err := wl.Connect() // its own connection: a drawing fault must not stop the agent
	if err != nil {
		return nil, err
	}
	w := &wayland{c: c}
	if w.comp, err = c.Bind("wl_compositor", 4, nil); err == nil {
		w.shell, err = c.Bind("zwlr_layer_shell_v1", 1, nil)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	w.region = c.NewID(nil)
	c.Send(w.comp, 1, nil, w.region)
	w.shapes, _ = c.Bind("wp_cursor_shape_manager_v1", 1, nil)
	w.seat, err = c.Bind("wl_seat", 4, func(e *wl.Event) {
		if e.Op == 0 {
			w.mu.Lock()
			has := e.Uint()
			w.mice, w.keys = has&1 != 0, has&2 != 0
			w.mu.Unlock()
		}
	})
	if err != nil {
		w.seat = 0 // the button cannot be clicked, the rest works
	}
	return w, nil
}

// follow asks for the user's pointer once there is one: asking earlier is an error. It is called
// where surfaces are made, because the compositor wants new objects in the order of their numbers.
func (w *wayland) follow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.mice || w.following {
		return
	}
	w.following = true
	pointer := w.c.NewID(w.mouse())
	w.c.Send(w.seat, 0, nil, pointer)
	if w.shapes != 0 {
		w.shape = w.c.NewID(nil)
		w.c.Send(w.shapes, 1, nil, w.shape, pointer)
	}
}

func (w *wayland) Clicked(f func(ui.Button)) {
	w.mu.Lock()
	w.clicked = f
	w.mu.Unlock()
}

// mouse follows the user's pointer, which only ever tells us of itself over the button.
func (w *wayland) mouse() func(*wl.Event) {
	over := ui.Button(-1)
	return func(e *wl.Event) {
		w.mu.Lock()
		defer w.mu.Unlock()
		switch e.Op {
		case 0: // enter
			serial, surface := e.Uint(), e.Uint()
			over = -1
			for b, l := range w.buttons {
				if l != nil && l.surface == surface {
					over = ui.Button(b)
				}
			}
			if w.shape != 0 {
				const hand = 4
				w.c.Send(w.shape, 1, nil, serial, hand)
			}
		case 1:
			over = -1
		case 3: // button
			_, _, which, down := e.Uint(), e.Uint(), e.Uint(), e.Uint()
			const leftButton = 0x110
			if over >= 0 && which == leftButton && down == 1 && w.clicked != nil {
				w.clicked(over)
			}
		}
	}
}

func (w *wayland) Close() { w.c.Close() }

const (
	top, bottom, left, right = 1, 2, 4, 8
	margin                   = 14
)

func corner(low bool) int {
	if low {
		return bottom | right
	}
	return top | right
}

func (w *wayland) Panel(monitor string, img *image.RGBA, low bool) error {
	if img == nil {
		w.panel = w.panel.remove()
		return nil
	}
	if w.panel == nil {
		l, err := w.layer(monitor, corner(low), 0)
		if err != nil {
			return err
		}
		w.panel = l
	}
	return w.panel.show(img, margin, margin, margin, 0)
}

func (w *wayland) Button(b ui.Button, monitor string, img *image.RGBA, across, down int, low bool) error {
	if img != nil {
		w.follow()
	}
	w.mu.Lock()
	l := w.buttons[b]
	w.mu.Unlock()
	if img == nil || l == nil {
		l = l.remove()
	}
	if img != nil && l == nil {
		var err error
		if l, err = w.layer(monitor, corner(low), 0); err != nil {
			return err
		}
		w.c.Send(l.surface, 5, nil, 0) // no region of its own: all of it takes clicks
	}
	w.mu.Lock()
	w.buttons[b] = l
	w.mu.Unlock()
	if img == nil {
		return nil
	}
	return l.show(img, margin+down, margin+across, margin+down, 0)
}

func (w *wayland) Pointer(monitor string, img *image.RGBA, x, y float64) error {
	if img == nil {
		w.arrow = w.arrow.remove()
		return nil
	}
	if w.arrow == nil {
		l, err := w.layer(monitor, top|left, -1)
		if err != nil {
			return err
		}
		w.arrow = l
	}
	l := w.arrow
	return l.show(img, int(y*float64(l.h))-ui.Tip, 0, 0, int(x*float64(l.w))-ui.Tip)
}

func (w *wayland) Edge(monitor string, side ui.Side, img *image.RGBA) error {
	if img == nil {
		w.edges[side] = w.edges[side].remove()
		return nil
	}
	if w.edges[side] == nil {
		anchor := map[ui.Side]int{ui.Top: top | left, ui.Bottom: bottom | left, ui.Left: top | left, ui.Right: top | right}[side]
		l, err := w.layer(monitor, anchor, -1)
		if err != nil {
			return err
		}
		w.edges[side] = l
	}
	down := 0
	if side == ui.Left || side == ui.Right {
		down = ui.GlowWidth
	}
	return w.edges[side].show(img, down, 0, 0, 0)
}

func (w *wayland) Size(monitor string) (int, int) {
	for _, o := range w.c.Outputs {
		if o.Name == monitor || monitor == "" {
			return o.LogicalSize()
		}
	}
	return 0, 0
}

// layer is one surface. Its buffers are reused, so moving it allocates nothing.
type layer struct {
	own           *wayland
	surface, role uint32
	w, h          int // logical size of the monitor

	mu     sync.Mutex
	ready  chan struct{} // closed by the first configure
	closed bool
	gone   bool // removed by us: what the compositor still says about it needs no answer

	bufs [3]drawing
	img  *image.RGBA // what is attached
}

type drawing struct {
	id   uint32
	mem  []byte
	w, h int
	busy bool
}

func (w *wayland) layer(monitor string, anchor, zone int) (*layer, error) {
	l := &layer{own: w, ready: make(chan struct{})}
	var out *wl.Output
	for _, o := range w.c.Outputs {
		if o.Name == monitor || monitor == "" {
			out = o
			break
		}
	}
	if out == nil {
		return nil, fmt.Errorf("no monitor %q", monitor)
	}
	l.w, l.h = out.LogicalSize()
	l.surface = w.c.NewID(nil)
	w.c.Send(w.comp, 0, nil, l.surface)
	first := true
	l.role = w.c.NewID(func(e *wl.Event) {
		switch e.Op {
		case 0:
			l.mu.Lock()
			if !l.gone { // answering for a removed surface ends the connection
				w.c.Send(l.role, 6, nil, e.Uint())
			}
			l.mu.Unlock()
			if first {
				first = false
				close(l.ready)
			}
		case 1:
			l.mu.Lock()
			l.closed = true
			l.mu.Unlock()
		}
	})
	w.c.Send(w.shell, 0, nil, l.role, l.surface, out.ID, 3, Namespace) // 3: above everything
	w.c.Send(l.role, 1, nil, anchor)
	w.c.Send(l.role, 2, nil, zone)
	w.c.Send(l.surface, 5, nil, w.region)
	return l, nil
}

func (l *layer) remove() *layer {
	if l != nil {
		c := l.own.c
		l.mu.Lock()
		l.gone = true
		c.Send(l.role, 7, nil)
		l.mu.Unlock()
		c.Send(l.surface, 0, nil)
		for i := range l.bufs {
			l.free(&l.bufs[i])
		}
	}
	return nil
}

func (l *layer) free(b *drawing) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b.id != 0 {
		l.own.c.Send(b.id, 0, nil)
		syscall.Munmap(b.mem)
		*b = drawing{}
	}
}

func (l *layer) show(img *image.RGBA, mt, mr, mb, ml int) error {
	c := l.own.c
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return fmt.Errorf("the compositor closed the surface")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	c.Send(l.role, 3, nil, mt, mr, mb, ml)
	if img == l.img {
		return c.Send(l.surface, 6, nil)
	}
	c.Send(l.role, 0, nil, w, h)
	if l.img == nil {
		c.Send(l.surface, 6, nil) // the first commit asks to be configured
		select {
		case <-l.ready:
		case <-c.Done():
			return c.Err()
		}
	}
	b, err := l.buffer(w, h)
	if err != nil {
		return err
	}
	for y := range h {
		src, dst := img.Pix[y*img.Stride:], b.mem[y*w*4:]
		for x := 0; x < w*4; x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], src[x+3]
		}
	}
	c.Send(l.surface, 1, nil, b.id, 0, 0)
	c.Send(l.surface, 2, nil, 0, 0, w, h)
	l.img = img
	return c.Send(l.surface, 6, nil)
}

// buffer finds one the compositor is not reading.
func (l *layer) buffer(w, h int) (*drawing, error) {
	c := l.own.c
	pick := &l.bufs[0]
	l.mu.Lock()
	for i := range l.bufs {
		b := &l.bufs[i]
		if !b.busy {
			pick = b
			if b.w == w && b.h == h {
				break
			}
		}
	}
	pick.busy = true
	l.mu.Unlock()
	if pick.w == w && pick.h == h {
		return pick, nil
	}
	l.free(pick)
	fd, mem, err := wl.Memfd(w * h * 4)
	if err != nil {
		return nil, err
	}
	pool := c.NewID(nil)
	c.Send(c.Shm, 0, []int{fd}, pool, w*h*4)
	var id uint32
	id = c.NewID(func(*wl.Event) { // release
		l.mu.Lock()
		if pick.id == id { // not a late word about the buffer it replaced
			pick.busy = false
		}
		l.mu.Unlock()
	})
	c.Send(pool, 0, nil, id, 0, w, h, w*4, 0)
	c.Send(pool, 1, nil)
	syscall.Close(fd)
	l.mu.Lock()
	*pick = drawing{id: id, mem: mem, w: w, h: h, busy: true}
	l.mu.Unlock()
	return pick, nil
}
