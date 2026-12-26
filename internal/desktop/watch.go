package desktop

import (
	"context"
	"image"
	"time"

	"swoop/internal/loop"
	"swoop/internal/screen"
)

var _ loop.Watcher = (*Desktop)(nil)

const (
	glance  = 400 * time.Millisecond
	steady  = 1500 * time.Millisecond // a small change must last this long: a caret blinks
	handsUp = 3 * time.Second         // since the user last moved the mouse
)

// Watch compares the screen with what the model last saw, a few times a second, which
// takes next to no power and no model.
func (d *Desktop) Watch(ctx context.Context, earliest, latest time.Duration) (bool, error) {
	start := time.Now()
	seen := differs{base: d.seen, ignore: d.eye.Ignore}
	// What the model saw may have swoop's pointer in mid-flight, so its path is left out
	// there. Once it rests it hides nothing, and what is under it matters most: a button
	// just pressed.
	rest := differs{ignore: d.eye.Ignore[:min(ownCorners, len(d.eye.Ignore))]}
	var moved time.Time
	x, y, _ := d.sys.Cursor()
	changed := false
	for {
		if !changed {
			f, err := d.eye.Grab(ctx)
			if err != nil {
				return false, err
			}
			if rest.base == nil && time.Since(start) > glance {
				rest.base = f.Clone()
			}
			a, b := seen.from(f), rest.from(f)
			changed = a || b
		}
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

func (d *differs) from(f *screen.Frame) bool {
	if d.base == nil {
		return false
	}
	n := screen.Diff(d.base, f, d.ignore...)
	if n == 0 {
		d.small = time.Time{}
	} else if d.small.IsZero() {
		d.small = time.Now()
	}
	return n > screen.Noise || n > 0 && time.Since(d.small) > steady
}
