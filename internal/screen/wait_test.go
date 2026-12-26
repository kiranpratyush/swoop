package screen

import (
	"context"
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
