//go:build linux

package linux

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"swoop/internal/platform/linux/wl"
	"swoop/internal/platform/linux/xkb"
	"swoop/internal/ui"
)

// Keyboard turns the panel into something that can be typed into, and back.
func (w *wayland) Keyboard(typed func(ui.Stroke)) error {
	if typed == nil {
		return w.release()
	}
	if w.panel == nil {
		return errors.New("there is no panel")
	}
	w.mu.Lock()
	if !w.keys {
		w.mu.Unlock()
		return errors.New("there is no keyboard")
	}
	w.typed = typed
	if !w.keyboard {
		w.keyboard = true
		w.c.Send(w.seat, 1, nil, w.c.NewID(w.keystrokes()))
	}
	w.mu.Unlock()
	return w.interactive(w.panel, 1)
}

func (w *wayland) interactive(l *layer, on int) error {
	w.c.Send(l.role, 4, nil, on)
	w.c.Send(l.surface, 6, nil)
	return w.c.Sync()
}

func (w *wayland) release() error {
	w.mu.Lock()
	w.typed = nil
	left := make(chan struct{})
	if w.gone == nil {
		close(left) // it never came
	} else {
		left = w.gone
	}
	w.mu.Unlock()
	if w.panel == nil {
		return nil
	}
	err := w.interactive(w.panel, 0)
	select { // the window gets it back a moment later
	case <-left:
	case <-time.After(300 * time.Millisecond):
	}
	return err
}

func (w *wayland) Clipboard() string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "wl-paste", "--no-newline", "--type", "text").Output()
	return string(out)
}

// keystrokes follows the user's keyboard, which only tells us of itself while we have it.
func (w *wayland) keystrokes() func(*wl.Event) {
	var layout *xkb.Layout
	var rate, delay = 25, 400
	var held uint32
	var again chan struct{} // closed to end the repeating of a key that is held
	rest := func() {
		if again != nil {
			close(again)
			again = nil
		}
	}
	tell := func(k ui.Stroke) {
		w.mu.Lock()
		f := w.typed
		w.mu.Unlock()
		if f != nil && (k.Text != "" || k.Name != "") {
			f(k)
		}
	}
	return func(e *wl.Event) {
		switch e.Op {
		case 0: // keymap
			e.Uint()
			fd, err := w.c.TakeFD()
			if err != nil {
				return
			}
			defer syscall.Close(fd)
			size := int(e.Uint())
			mem, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ, syscall.MAP_PRIVATE)
			if err != nil {
				return
			}
			defer syscall.Munmap(mem)
			if l, err := xkb.New([]byte(strings.TrimRight(string(mem), "\x00"))); err == nil {
				layout.Close()
				layout = l
			}
		case 1: // enter
			w.mu.Lock()
			w.gone = make(chan struct{})
			w.mu.Unlock()
		case 2: // leave
			rest()
			w.mu.Lock()
			if w.gone != nil {
				close(w.gone)
				w.gone = nil
			}
			w.mu.Unlock()
		case 3: // key
			_, _ = e.Uint(), e.Uint()
			code, down := e.Uint(), e.Uint() == 1
			if !down {
				if code == held {
					rest()
				}
				return
			}
			rest()
			if layout == nil {
				return
			}
			name, text, ctrl := layout.Press(code)
			k := ui.Stroke{Name: name, Text: text, Ctrl: ctrl}
			tell(k)
			if rate > 0 && layout.Repeats(code) && name != "Return" && name != "Escape" {
				held = code
				first, every, stop := time.Duration(delay)*time.Millisecond, time.Second/time.Duration(rate), make(chan struct{})
				again = stop
				go func() {
					for wait := first; ; wait = every {
						select {
						case <-stop:
							return
						case <-time.After(wait):
							tell(k)
						}
					}
				}()
			}
		case 4: // modifiers
			e.Uint()
			if layout != nil {
				layout.Hold(e.Uint(), e.Uint(), e.Uint(), e.Uint())
			}
		case 5:
			rate, delay = int(e.Int()), int(e.Int())
		}
	}
}
