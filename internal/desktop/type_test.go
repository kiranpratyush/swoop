package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"swoop/internal/platform"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// lazy is a program that opens a field some time after a click, and shows what is typed
// late. What comes before the field is open is lost.
type lazy struct {
	*pair
	opens time.Duration
	at    time.Time // when the field is open
	text  string
	shown []time.Time // when each character shows
	deaf  bool
}

func (l *lazy) Display(name string) (platform.Display, error) {
	return lazyGlass{glass{l.pair, name}, l}, nil
}

type lazyGlass struct {
	glass
	l *lazy
}

func (g lazyGlass) Grab(context.Context) (*screen.Frame, error) {
	defer g.l.lock()()
	f := &screen.Frame{Pix: make([]byte, 640*400*4), W: 640, H: 400, Stride: 640 * 4}
	if !g.l.at.IsZero() && time.Now().After(g.l.at) {
		f.Pix[100*f.Stride+4*100] = 1 // where the pointer is
	}
	for i, t := range g.l.shown {
		if time.Now().After(t) {
			f.Pix[101*f.Stride+4*(100+i)] = 1
		}
	}
	return f, nil
}

func (g lazyGlass) Button(_ uint32, down bool) error {
	defer g.l.lock()()
	if !down {
		g.l.at = time.Now().Add(g.l.opens)
	}
	return nil
}

func (g lazyGlass) Type(_ context.Context, s string) error {
	for _, r := range s {
		g.l.mu.Lock()
		if now := time.Now(); !g.l.deaf && !g.l.at.IsZero() && now.After(g.l.at) {
			g.l.text += string(r)
			g.l.shown = append(g.l.shown, now.Add(80*time.Millisecond))
		}
		g.l.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	return nil
}

func TestTypesWhenReady(t *testing.T) {
	const text = "a label for a box that is longer than one piece"
	for _, deaf := range []bool{false, true} {
		l := &lazy{pair: newPair(), opens: 180 * time.Millisecond, deaf: deaf}
		d, err := Open(Config{MaxLong: 640, Quality: 50}, l)
		if err != nil {
			t.Fatal(err)
		}
		d.OnPoint = func(string, float64, float64, bool) {} // swoop shows its pointer
		d.Enter()
		do := func(name string, in any) tool.Result {
			b, _ := json.Marshal(in)
			r, err := d.Do(context.Background(), name, b)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		do("double_click", map[string]any{"coordinate": []int{100, 100}})
		d.Settle(context.Background(), "double_click")
		r := do("type", map[string]any{"text": text})
		if deaf {
			if !strings.Contains(r.Text, "may not have arrived") {
				t.Errorf("does not say that nothing arrived: %q", r.Text)
			}
			continue
		}
		if l.text != text || strings.Contains(r.Text, "may not") {
			t.Errorf("typed %q, and said %q", l.text, r.Text)
		}
		if last := l.shown[len(l.shown)-1]; time.Now().Before(last) {
			t.Errorf("goes on %v before the last character shows", time.Until(last))
		}
	}
}
