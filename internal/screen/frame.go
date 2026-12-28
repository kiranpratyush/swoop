// Package screen works on pictures of a screen: whether two differ, whether it has stopped
// changing, and turning them into JPEGs for a model. Taking them is up to the platform.
package screen

import (
	"bytes"
	"context"
	"image"
	"slices"
	"time"
)

// Frame is raw 32-bit pixels, top-down. Pix is shared memory that gets recycled:
// a frame is valid until two more captures have happened.
type Frame struct {
	Pix    []byte
	W, H   int
	Stride int
	RGB    bool // bytes are R,G,B,X rather than B,G,R,X
}

// Clone copies a frame out of the recycled memory.
func (f *Frame) Clone() *Frame {
	c := *f
	c.Pix = bytes.Clone(f.Pix)
	return &c
}

// Source takes pictures of one monitor.
type Source interface {
	Grab(ctx context.Context) (*Frame, error)
}

// Eye watches one monitor.
type Eye struct {
	Source
	// Ignore lists areas whose changes do not count: swoop draws there itself.
	Ignore []image.Rectangle
}

const tile = 64

// Diff counts the 64px tiles that differ between two frames.
func Diff(a, b *Frame, ignore ...image.Rectangle) int {
	return diffMask(a, b, image.Rectangle{}, nil, 0, nil, ignore...)
}

// DiffIn counts differing 64px tiles overlapping within (or the whole frame when within is
// empty), excluding tiles overlapping ignore or marked in skip.
func DiffIn(a, b *Frame, within image.Rectangle, skip []bool, ignore ...image.Rectangle) int {
	return diffMask(a, b, within, nil, 0, skip, ignore...)
}

// TrackAnimated updates per-tile consecutive change streaks between prev and cur, marking
// tiles that have flipped at least limit consecutive ticks in skip. One that comes to rest
// for as long counts again: output that scrolled by and ended is what may be waited for.
func TrackAnimated(prev, cur *Frame, streak []uint8, skip []bool, limit uint8) {
	if prev == nil || cur == nil || prev.W != cur.W || prev.H != cur.H || prev.Stride != cur.Stride {
		return
	}
	cols := (prev.W + tile - 1) / tile
	for ty, row := 0, 0; ty < prev.H; ty, row = ty+tile, row+1 {
		for tx, col := 0, 0; tx < prev.W; tx, col = tx+tile, col+1 {
			idx := row*cols + col
			if idx >= len(streak) || idx >= len(skip) {
				return
			}
			w := min(tile, prev.W-tx) * 4
			changed := false
			for y := ty; y < min(ty+tile, prev.H); y++ {
				o := y*prev.Stride + tx*4
				if !bytes.Equal(prev.Pix[o:o+w], cur.Pix[o:o+w]) {
					changed = true
					break
				}
			}
			if changed {
				streak[idx] = min(streak[idx]+1, limit)
				if streak[idx] == limit {
					skip[idx] = true
				}
			} else if !skip[idx] {
				streak[idx] = 0
			} else if streak[idx]--; streak[idx] == 0 {
				skip[idx] = false
			}
		}
	}
}

// TileCount returns the number of 64px tiles covering a w×h frame.
func TileCount(w, h int) int {
	if w <= 0 || h <= 0 {
		return 0
	}
	return ((w + tile - 1) / tile) * ((h + tile - 1) / tile)
}

// diffMask counts differing 64px tiles. When hits is non-nil, each differing tile's hit count
// is incremented and tiles that have already flipped at least limit times (persistent video,
// GIFs, spinners) are excluded from the returned count.
func diffMask(a, b *Frame, within image.Rectangle, hits []uint8, limit uint8, skip []bool, ignore ...image.Rectangle) int {
	if a.W != b.W || a.H != b.H || a.Stride != b.Stride {
		return 1 << 20
	}
	cols := (a.W + tile - 1) / tile
	n := 0
	for ty, row := 0, 0; ty < a.H; ty, row = ty+tile, row+1 {
		for tx, col := 0, 0; tx < a.W; tx, col = tx+tile, col+1 {
			r := image.Rect(tx, ty, tx+tile, ty+tile)
			if !within.Empty() && !r.Overlaps(within) {
				continue
			}
			if slices.ContainsFunc(ignore, r.Overlaps) {
				continue
			}
			idx := row*cols + col
			if idx < len(skip) && skip[idx] {
				continue
			}
			w := min(tile, a.W-tx) * 4
			changed := false
			for y := ty; y < min(ty+tile, a.H); y++ {
				o := y*a.Stride + tx*4
				if !bytes.Equal(a.Pix[o:o+w], b.Pix[o:o+w]) {
					changed = true
					break
				}
			}
			if !changed {
				continue
			}
			if hits != nil {
				if hits[idx] < 255 {
					hits[idx]++
				}
				if limit > 0 && hits[idx] >= limit {
					continue
				}
			}
			n++
		}
	}
	return n
}

// Settle says when a screen counts as finished reacting.
type Settle struct {
	Quiet   time.Duration // unchanged for this long after reacting: done
	NoReact time.Duration // nothing changed at all by now: assume it won't
	Max     time.Duration // give up waiting (video, spinners)
}

// Noise is how many changing tiles still count as quiet: a blinking caret, a clock.
const Noise = 2

// WaitChanged waits for something slow: until a good part of the screen is another and has
// come to rest, or for as long as max. A spinner or a progress bar is not enough.
func (s *Eye) WaitChanged(ctx context.Context, quiet, max time.Duration) error {
	first, err := s.Grab(ctx)
	if err != nil {
		return err
	}
	base := first.Clone()
	prev := base
	much := base.W*base.H/(tile*tile)/50 + Noise
	start := time.Now()
	for last := start; time.Since(start) < max; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(100*time.Millisecond, quiet)):
		}
		cur, err := s.Grab(ctx)
		if err != nil {
			return err
		}
		if Diff(prev, cur, s.Ignore...) > Noise {
			last = time.Now()
		}
		prev = cur
		if time.Since(last) >= quiet && Diff(base, cur, s.Ignore...) > much {
			return nil
		}
	}
	return nil
}

// WaitSettled captures frames until the screen reacts and then stops changing,
// and returns the last one, so observing costs nothing extra after settling.
// If base is given, a difference from it counts as the reaction having started already.
// Tiles that still flip after longer than any transition takes (videos, animated GIFs,
// spinners) are ignored, so they do not force every turn to wait until Max.
func (s *Eye) WaitSettled(ctx context.Context, p Settle, base *Frame) (*Frame, bool, error) {
	start := time.Now()
	prev, err := s.Grab(ctx)
	if err != nil {
		return nil, false, err
	}
	const (
		animated   = 6                      // changes that make a tile background animation,
		transition = 300 * time.Millisecond // but not before this: windows slide and fade in
	)
	hits := make([]uint8, ((prev.W+tile-1)/tile)*((prev.H+tile-1)/tile))
	reacted, last := base != nil && Diff(base, prev, s.Ignore...) > 0, time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(8 * time.Millisecond):
		}
		cur, err := s.Grab(ctx)
		if err != nil {
			return nil, false, err
		}
		if cur.W != prev.W || cur.H != prev.H {
			hits = make([]uint8, ((cur.W+tile-1)/tile)*((cur.H+tile-1)/tile))
		}
		now := time.Now()
		limit := uint8(0)
		if now.Sub(start) > transition {
			limit = animated
		}
		d := diffMask(prev, cur, image.Rectangle{}, hits, limit, nil, s.Ignore...)
		if d > 0 && !reacted {
			reacted, last = true, now
		} else if d > Noise {
			last = now
		}
		prev = cur
		switch {
		case reacted && now.Sub(last) >= p.Quiet,
			!reacted && now.Sub(start) >= p.NoReact,
			now.Sub(start) >= p.Max:
			return cur, reacted, nil
		}
	}
}

// differ compares a part of two frames exactly: what moves there may be as small as 8 pixels.
func differ(a, b *Frame, r image.Rectangle) bool {
	if r = r.Intersect(image.Rect(0, 0, a.W, a.H)); r.Empty() || a.Stride != b.Stride {
		return false
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i, j := y*a.Stride+r.Min.X*4, y*a.Stride+r.Max.X*4
		if !bytes.Equal(a.Pix[i:j], b.Pix[i:j]) {
			return true
		}
	}
	return false
}

// Arrival says how long to wait for a page that a click or a key may have asked for.
type Arrival struct {
	Bar   image.Rectangle // the tabs and buttons of the browser, which move while a page loads; nothing of swoop's own
	Start time.Duration   // by now they move, or nothing was asked for
	Quiet time.Duration   // unchanged for this long: the page is there
	Late  time.Duration   // the same while the bar still moves: usable, though something is loading
	Max   time.Duration
}

// spins is longer than the sign that a page is loading ever stands still.
const spins = 250 * time.Millisecond

// WaitArrived waits for a page to take the place of another. The old one stays on show,
// quite still, until the new one has come from afar, so looking for a calm screen would end
// too soon. What gives it away is the browser itself, which shows that it is loading.
// before is the screen from before the click. It reports whether another page came and has
// come to rest, rather than that it gave up or that nothing was asked for.
func (s *Eye) WaitArrived(ctx context.Context, a Arrival, before *Frame) (arrived bool, err error) {
	start := time.Now()
	prev := before
	much := before.W*before.H/(tile*tile)/70 + Noise
	last, moved := start, time.Time{} // when the page changed, and the bar
	tiles := ((before.W + tile - 1) / tile) * ((before.H + tile - 1) / tile)
	streak, skip := make([]uint8, tiles), make([]bool, tiles) // a video never rests
	there := false
	for {
		cur, err := s.Grab(ctx)
		if err != nil {
			return false, err
		}
		if cur.W != before.W || cur.H != before.H {
			return false, nil
		}
		now := time.Now()
		if prev != before && differ(prev, cur, a.Bar) { // the click itself may show there too
			moved = now
		}
		if now.Sub(start) > 300*time.Millisecond {
			TrackAnimated(prev, cur, streak, skip, 6)
		}
		if DiffIn(prev, cur, image.Rectangle{}, skip, s.Ignore...) > Noise {
			last = now
		}
		there = there || Diff(before, cur, s.Ignore...) > much
		prev = cur
		loading := !moved.IsZero() && now.Sub(moved) < spins
		switch {
		case there && now.Sub(last) >= a.Quiet && (!loading || now.Sub(last) >= a.Late):
			return true, nil
		case now.Sub(start) >= a.Max, !there && !loading && now.Sub(start) >= a.Start:
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
}
