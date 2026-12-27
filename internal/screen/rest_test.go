package screen

import (
	"context"
	"testing"
	"time"
)

// A window that slides open is not background animation: it must be seen where it ends.
func TestWaitSettledSeesTransitionsThrough(t *testing.T) {
	const slides = 250 * time.Millisecond
	began := time.Now()
	e := &Eye{Source: film{began, func(at time.Duration, p []byte) {
		for _, tx := range []int{0, 64, 128, 192} {
			p[tx*4] = byte(min(at, slides) / (4 * time.Millisecond))
		}
	}}}
	f, _, err := e.WaitSettled(context.Background(), Settle{Quiet: 60 * time.Millisecond, NoReact: 200 * time.Millisecond, Max: 900 * time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := byte(slides / (4 * time.Millisecond)); f.Pix[0] != want {
		t.Errorf("took the screen in the middle of a transition: at %d of %d", f.Pix[0], want)
	}
}

// What ran for a while and then stopped, such as the output of a build, counts again.
func TestAnimationThatEndsCounts(t *testing.T) {
	mk := func(v byte) *Frame {
		p := make([]byte, 64*64*4)
		p[0] = v
		return &Frame{Pix: p, W: 64, H: 64, Stride: 64 * 4}
	}
	streak, skip := make([]uint8, 1), make([]bool, 1)
	last := mk(0)
	for i := byte(1); i <= 20; i++ {
		next := mk(i)
		TrackAnimated(last, next, streak, skip, 4)
		last = next
	}
	TrackAnimated(last, last, streak, skip, 4)
	if !skip[0] {
		t.Error("one still moment ended it")
	}
	for range 3 {
		TrackAnimated(last, last, streak, skip, 4)
	}
	if skip[0] {
		t.Error("still skipped after it came to rest")
	}
}
