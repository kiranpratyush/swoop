package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/platform"
	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// pages is a plugin that knows that a click can bring another page.
type pages struct{}

func (pages) Name() string                                 { return "pages" }
func (pages) Tools(plugin.Host) []tool.Tool                { return nil }
func (pages) Describe(context.Context, apps.Window) string { return "" }
func (pages) Words() []string                              { return nil }
func (pages) Private() bool                                { return false }
func (pages) Loads(apps.Window) bool                       { return true }

// surfer is a browser in which a click brings another page after a while.
type surfer struct {
	*pair
	takes time.Duration // 0: the click asks for nothing
	at    time.Time     // when the page is there
}

func (s *surfer) Display(name string) (platform.Display, error) {
	return surferGlass{glass{s.pair, name}, s}, nil
}

type surferGlass struct {
	glass
	s *surfer
}

func (g surferGlass) Grab(context.Context) (*screen.Frame, error) {
	defer g.s.lock()()
	f := &screen.Frame{Pix: make([]byte, 640*400*4), W: 640, H: 400, Stride: 640 * 4}
	if !g.s.at.IsZero() && time.Now().After(g.s.at) {
		for i := range f.Pix {
			f.Pix[i] = 9
		}
	}
	return f, nil
}

func (g surferGlass) Button(_ uint32, down bool) error {
	defer g.s.lock()()
	if !down && g.s.takes > 0 {
		g.s.at = time.Now().Add(g.s.takes)
	}
	return nil
}

func surf(t *testing.T, takes time.Duration) (*surfer, *Desktop, func(string, string)) {
	t.Helper()
	s := &surfer{pair: newPair(), takes: takes}
	s.ws = []platform.Window{{ID: "web", Class: "brave-browser", Monitor: "A", Focused: true}}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, s, pages{})
	if err != nil {
		t.Fatal(err)
	}
	d.Enter()
	return s, d, func(name, in string) {
		t.Helper()
		if _, err := d.Do(context.Background(), name, json.RawMessage(in)); err != nil {
			t.Fatal(err)
		}
	}
}

const onLink, second = `{"coordinate":[100,300]}`, `{"duration":1}`

// A page that a wait has seen come is not waited for once more.
func TestArrivesOnce(t *testing.T) {
	look := func(known bool) time.Duration {
		_, d, do := surf(t, 100*time.Millisecond)
		do("left_click", onLink)
		do("wait", second)
		if !d.landed {
			t.Fatal("did not notice that the page came")
		}
		d.landed = known
		t0 := time.Now()
		o, err := d.Observe(context.Background(), true, false)
		took := time.Since(t0)
		if err != nil || !o.Changed {
			t.Errorf("changed %t, %v", o.Changed, err)
		}
		if d.landed {
			t.Error("the next page would not be waited for")
		}
		do("wait", second)
		if do("left_click", onLink); d.landed {
			t.Error("another click may bring another page")
		}
		return took
	}
	// To see that a page rests takes 120 ms.
	if once, twice := look(true), look(false); twice-once < 60*time.Millisecond {
		t.Errorf("took %v, and %v when it waits again", once, twice)
	} else {
		t.Logf("took %v, and %v when it waits again", once, twice)
	}
}

// If it had not come by the end of the wait, there is a further look for it as before.
func TestLatePageIsStillWaitedFor(t *testing.T) {
	_, d, do := surf(t, 400*time.Millisecond)
	do("left_click", onLink)
	do("wait", second) // ends after 250 ms: nothing seems to load
	if d.landed {
		t.Fatal("takes the old page for the new one")
	}
	if o, err := d.Observe(context.Background(), true, false); err != nil || !o.Changed {
		t.Errorf("showed the old page (%v)", err)
	}
}

// The panel says that something worked only if all of it did, and it can be seen.
func TestTicks(t *testing.T) {
	for name, x := range map[string]struct {
		takes time.Duration
		do    []string
		want  string
	}{
		"worked":        {time.Millisecond, []string{"left_click"}, "✓ left click"},
		"and a wait":    {time.Millisecond, []string{"left_click", "wait"}, "✓ left click"},
		"nothing came":  {0, []string{"left_click"}, "left click"},
		"one said more": {time.Millisecond, []string{"cursor_position", "left_click"}, "left click"},
		"one failed":    {time.Millisecond, []string{"left_click", "nonsense"}, "left click"},
	} {
		t.Run(name, func(t *testing.T) {
			_, d, _ := surf(t, x.takes)
			last := ""
			d.OnAction = func(s string) {
				if s != "wait" {
					last = s
				}
			}
			for _, a := range x.do {
				in := onLink
				if a == "wait" {
					in = second
				}
				d.Do(context.Background(), a, json.RawMessage(in))
			}
			if _, err := d.Observe(context.Background(), true, false); err != nil || last != x.want {
				t.Errorf("shows %q, want %q (%v)", last, x.want, err)
			}
		})
	}
}

// How long the user takes to decide is known, whatever they decide.
func TestAskedTime(t *testing.T) {
	yes := true
	_, d, _ := asked(t, func(*pair, *Desktop, tool.Request) bool { time.Sleep(60 * time.Millisecond); return yes })
	d.Do(context.Background(), "key", json.RawMessage(`{"text":"Return"}`))
	first := d.Asked()
	if yes = false; first < 60*time.Millisecond || first > time.Second {
		t.Errorf("%v", first)
	}
	if _, err := d.Do(context.Background(), "key", json.RawMessage(`{"text":"Return"}`)); err == nil || errors.Is(err, context.Canceled) || d.Asked() < first+60*time.Millisecond {
		t.Errorf("%v, then %v (%v)", first, d.Asked(), err)
	}
}
