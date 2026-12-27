package desktop

import (
	"context"
	"image"
	"slices"
	"time"

	"swoop/internal/loop"
	"swoop/internal/platform"
	"swoop/internal/screen"
)

var _ loop.Watcher = (*Desktop)(nil)

const (
	glance       = 400 * time.Millisecond
	steady       = 1500 * time.Millisecond // a small change must last this long: a caret blinks
	handsUp      = 3 * time.Second         // since the user last moved the mouse
	watchAnimate = 4                       // consecutive ticking frames before a tile counts as background animation
)

// noteTarget remembers which visible window swoop just acted in so Watch can ignore
// unrelated motion in other windows on the same monitor.
func (d *Desktop) noteTarget() {
	w, ok := d.focusedWindow()
	if !ok || w.Monitor != d.in.Name() || w.At.Empty() {
		return
	}
	d.mu.Lock()
	d.targetID = w.ID
	d.mu.Unlock()
}

// watchBounds returns the frame-pixel rectangle of the window swoop last acted in, if it
// is still visible and uncovered on the watched monitor; empty means watch the whole monitor.
func (d *Desktop) watchBounds(fw, fh int) image.Rectangle {
	d.mu.Lock()
	id := d.targetID
	d.mu.Unlock()
	if id == "" || fw <= 0 || fh <= 0 {
		return image.Rectangle{}
	}
	ws, err := d.sys.Windows()
	if err != nil {
		return image.Rectangle{}
	}
	ms := d.sys.Monitors()
	mi := slices.IndexFunc(ms, func(m platform.Monitor) bool { return m.Name == d.in.Name() })
	if mi < 0 || ms[mi].At.Empty() {
		return image.Rectangle{}
	}
	m := ms[mi]
	wi := slices.IndexFunc(ws, func(w platform.Window) bool { return w.ID == id })
	if wi < 0 {
		return image.Rectangle{}
	}
	w := ws[wi]
	if w.Monitor != m.Name || w.Minimized || w.Workspace != m.Workspace || w.At.Empty() {
		return image.Rectangle{}
	}
	// If another window is fullscreen on this workspace, our target is hidden behind it.
	if !w.Full && slices.ContainsFunc(ws, func(o platform.Window) bool {
		return o.ID != w.ID && o.Full && !o.Minimized && o.Monitor == m.Name && o.Workspace == m.Workspace
	}) {
		return image.Rectangle{}
	}
	sx := func(x int) int { return (x - m.At.Min.X) * fw / m.At.Dx() }
	sy := func(y int) int { return (y - m.At.Min.Y) * fh / m.At.Dy() }
	r := image.Rect(sx(w.At.Min.X), sy(w.At.Min.Y), sx(w.At.Max.X), sy(w.At.Max.Y)).Intersect(image.Rect(0, 0, fw, fh))
	if r.Dx() < 64 || r.Dy() < 64 {
		return image.Rectangle{}
	}
	return r
}

// Watch compares the screen with what the model last saw, a few times a second, which
// takes next to no power and no model. Continuously animating tiles (spinners, clocks,
// video) and unrelated windows outside the target window are ignored.
func (d *Desktop) Watch(ctx context.Context, earliest, latest time.Duration) (bool, error) {
	start := time.Now()
	seen := differs{base: d.seen, ignore: d.eye.Ignore}
	// What the model saw may have swoop's pointer in mid-flight, so its path is left out
	// there. Once it rests it hides nothing, and what is under it matters most: a button
	// just pressed.
	rest := differs{ignore: d.eye.Ignore[:min(ownCorners, len(d.eye.Ignore))]}
	var (
		moved  time.Time
		prev   *screen.Frame
		streak []uint8
		skip   []bool
	)
	x, y, _ := d.sys.Cursor()
	changed := false
	for {
		f, err := d.eye.Grab(ctx)
		if err != nil {
			return false, err
		}
		if len(streak) != screen.TileCount(f.W, f.H) {
			n := screen.TileCount(f.W, f.H)
			streak, skip = make([]uint8, n), make([]bool, n)
			prev = nil
		}
		if prev != nil {
			screen.TrackAnimated(prev, f, streak, skip, watchAnimate)
		}
		prev = f.Clone()
		if rest.base == nil && time.Since(start) > glance {
			rest.base = prev
		}
		within := d.watchBounds(f.W, f.H)
		a, b := seen.from(f, within, skip), rest.from(f, within, skip)
		changed = a || b
		if nx, ny, ok := d.sys.Cursor(); ok && (nx != x || ny != y) {
			x, y, moved = nx, ny, time.Now()
		}
		t := time.Since(start)
		if (changed && t >= earliest || t >= latest) && (d.co.on != "" || time.Since(moved) > handsUp) {
			return changed, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(glance):
		}
	}
}

// differs tells a change that matters from a blinking caret.
type differs struct {
	base   *screen.Frame
	ignore []image.Rectangle
	small  time.Time // since when there is a small difference
}

func (d *differs) from(f *screen.Frame, within image.Rectangle, skip []bool) bool {
	if d.base == nil {
		return false
	}
	n := screen.DiffIn(d.base, f, within, skip, d.ignore...)
	if n == 0 {
		d.small = time.Time{}
	} else if d.small.IsZero() {
		d.small = time.Now()
	}
	return n > screen.Noise || n > 0 && time.Since(d.small) > steady
}
