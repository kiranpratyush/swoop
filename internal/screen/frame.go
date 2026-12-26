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
	if a.W != b.W || a.H != b.H || a.Stride != b.Stride {
		return 1 << 20
	}
	n := 0
	for ty := 0; ty < a.H; ty += tile {
		for tx := 0; tx < a.W; tx += tile {
			if slices.ContainsFunc(ignore, image.Rect(tx, ty, tx+tile, ty+tile).Overlaps) {
				continue
			}
			w := min(tile, a.W-tx) * 4
			for y := ty; y < min(ty+tile, a.H); y++ {
				o := y*a.Stride + tx*4
				if !bytes.Equal(a.Pix[o:o+w], b.Pix[o:o+w]) {
					n++
					break
				}
			}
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
func (s *Eye) WaitSettled(ctx context.Context, p Settle, base *Frame) (*Frame, bool, error) {
	start := time.Now()
	prev, err := s.Grab(ctx)
	if err != nil {
		return nil, false, err
	}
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
		d := Diff(prev, cur, s.Ignore...)
		now := time.Now()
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
