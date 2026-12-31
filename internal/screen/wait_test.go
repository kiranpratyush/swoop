package screen

import (
	"context"
	"image"
	"testing"
	"time"
)

// film shows a frame for each moment since it began.
type film struct {
	start time.Time
	at    func(time.Duration, []byte)
}

func (f film) Grab(context.Context) (*Frame, error) {
	p := make([]byte, 1280*768*4)
	f.at(time.Since(f.start), p)
	return &Frame{Pix: p, W: 1280, H: 768, Stride: 1280 * 4}, nil
}

func TestWaitChanged(t *testing.T) {
	spin := func(d time.Duration, p []byte) { p[0] = byte(d / time.Millisecond) }
	for name, c := range map[string]struct {
		at    func(time.Duration, []byte)
		early bool
	}{
		"nothing happens": {func(time.Duration, []byte) {}, false},
		"only a spinner":  {spin, false},
		"the page is there": {func(d time.Duration, p []byte) {
			if spin(d, p); d > 100*time.Millisecond {
				for i := range len(p) / 2 {
					p[i] = 9
				}
			}
		}, true},
	} {
		e := &Eye{Source: film{time.Now(), c.at}}
		t0 := time.Now()
		if err := e.WaitChanged(context.Background(), 100*time.Millisecond, 1200*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if early := time.Since(t0) < time.Second; early != c.early {
			t.Errorf("%s: waited %v", name, time.Since(t0))
		}
	}
}

func TestWaitSettledIgnoresAnimation(t *testing.T) {
	// A 4-tile video/GIF keeps changing (> Noise=2), while the rest of the screen is still.
	// WaitSettled should auto-ignore the animated tiles instead of stalling for Max.
	var frame byte
	e := &Eye{Source: film{time.Now(), func(_ time.Duration, p []byte) {
		frame++
		for _, tx := range []int{0, 64, 128, 192} {
			p[tx*4] = frame
		}
	}}}
	t0 := time.Now()
	_, _, err := e.WaitSettled(context.Background(), Settle{Quiet: 50 * time.Millisecond, NoReact: 150 * time.Millisecond, Max: 900 * time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(t0); took > 450*time.Millisecond {
		t.Errorf("stalled on animated tiles: took %v (want well below 900ms Max)", took)
	}
}

func TestDiffInAndTrackAnimated(t *testing.T) {
	mk := func(mark func(p []byte)) *Frame {
		p := make([]byte, 256*128*4)
		if mark != nil {
			mark(p)
		}
		return &Frame{Pix: p, W: 256, H: 128, Stride: 256 * 4}
	}
	base := mk(nil)
	// Change one pixel in tile (0,0) and one pixel in tile (3,1) (x=200, y=70).
	cur := mk(func(p []byte) {
		p[0] = 1
		p[70*256*4+200*4] = 1
	})
	if n := DiffIn(base, cur, image.Rect(192, 64, 256, 128), nil); n != 1 {
		t.Fatalf("DiffIn target rect = %d, want 1", n)
	}
	if n := DiffIn(base, cur, image.Rect(64, 0, 192, 128), nil); n != 0 {
		t.Fatalf("DiffIn untouched rect = %d, want 0", n)
	}
	// Tile (0,0) flips for 4 consecutive frames -> TrackAnimated marks it in skip.
	streak := make([]uint8, TileCount(256, 128))
	skip := make([]bool, TileCount(256, 128))
	prev := base
	for i := byte(1); i <= 4; i++ {
		next := mk(func(p []byte) { p[0] = i })
		TrackAnimated(prev, next, streak, skip, 4)
		prev = next
	}
	if !skip[0] {
		t.Fatal("animated tile 0 was not marked in skip")
	}
	if n := DiffIn(base, cur, image.Rectangle{}, skip); n != 1 {
		t.Fatalf("DiffIn with animated tile skipped = %d, want 1 (only tile (3,1))", n)
	}
}

func TestWaitArrived(t *testing.T) {
	page := func(p []byte) {
		for i := range len(p) / 2 {
			p[len(p)-1-i] = 9
		}
	}
	bar := func(d time.Duration, p []byte) { p[0] = byte(d/(20*time.Millisecond)) + 1 }
	for name, c := range map[string]struct {
		at       func(time.Duration, []byte)
		from, to time.Duration
		arrived  bool
	}{
		"a click on nothing": {func(time.Duration, []byte) {}, 300, 900, false},
		"a page from afar, which the browser is loading": {func(d time.Duration, p []byte) {
			if d < 1200*time.Millisecond {
				bar(d, p)
			} else {
				page(p)
			}
		}, 1300, 1990, true},
		"a page that is there and goes on loading": {func(d time.Duration, p []byte) {
			if bar(d, p); d > 200*time.Millisecond {
				page(p)
			}
		}, 600, 1600, true},
		"never arrives": {bar, 1990, 2800, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			before := &Frame{Pix: make([]byte, 1280*768*4), W: 1280, H: 768, Stride: 1280 * 4}
			e := &Eye{Source: film{time.Now(), c.at}}
			t0 := time.Now()
			arrived, err := e.WaitArrived(context.Background(), Arrival{Bar: image.Rect(0, 0, 1280, 64), Start: 350 * time.Millisecond, Quiet: 120 * time.Millisecond,
				Late: 500 * time.Millisecond, Max: 2 * time.Second}, before)
			if took := time.Since(t0); err != nil || took < c.from*time.Millisecond || took > c.to*time.Millisecond {
				t.Errorf("waited %v, want %d to %d ms (%v)", took, c.from, c.to, err)
			}
			if arrived != c.arrived {
				t.Errorf("arrived: %t", arrived)
			}
		})
	}
}
