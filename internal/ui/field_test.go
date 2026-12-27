package ui

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestField(t *testing.T) {
	f := field{}
	do := func(ks ...string) {
		for _, k := range ks {
			s := Stroke{Name: k}
			if c, ok := strings.CutPrefix(k, "ctrl+"); ok {
				s = Stroke{Name: c, Ctrl: true}
			} else if len([]rune(k)) == 1 {
				s.Text = k
			}
			f = f.press(s, func() string { return "two\nlines" })
		}
	}
	for _, x := range []struct{ keys, want string }{
		{"h é l l o", "héllo|"}, {"Left Left Left BackSpace e", "he|llo"}, {"Home Left BackSpace Delete", "|ello"},
		{"End ctrl+v", "ellotwo lines|"}, {"ctrl+BackSpace", "ellotwo |"}, {"ctrl+Left x ctrl+Right Right Delete", "xellotwo |"}, {"ctrl+w ctrl+u F5 Tab ctrl+c", "|"},
	} {
		do(strings.Fields(x.keys)...)
		if got := f.text[:f.caret] + "|" + f.text[f.caret:]; got != x.want {
			t.Errorf("%s: %q, want %q", x.keys, got, x.want)
		}
	}
	p := newPainter(Look{})
	long := field{strings.Repeat("some words and averyveryveryverylongone ", 30), 700}
	rows, at := long.rows(p.body, 300)
	if len(rows) != fieldLines || long.caret < rows[at][0] || long.caret > rows[at][1] {
		t.Error(rows, at)
	}
}

type fakeScreen struct {
	mu    sync.Mutex
	typed func(Stroke)
	log   []string
}

func (*fakeScreen) Panel(string, *image.RGBA, bool) error                    { return nil }
func (*fakeScreen) Button(Button, string, *image.RGBA, int, int, bool) error { return nil }
func (*fakeScreen) Clicked(func(Button))                                     {}
func (*fakeScreen) Look() Look                                               { return Look{} }
func (*fakeScreen) Clipboard() string                                        { return "" }
func (*fakeScreen) Pointer(string, *image.RGBA, float64, float64) error      { return nil }
func (*fakeScreen) Edge(string, Side, *image.RGBA) error                     { return nil }
func (*fakeScreen) Size(string) (int, int)                                   { return 0, 0 }
func (*fakeScreen) Close()                                                   {}
func (f *fakeScreen) Keyboard(typed func(Stroke)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed = typed
	f.log = append(f.log, map[bool]string{true: "take", false: "give back"}[typed != nil])
	return nil
}

// While the user types, swoop keeps its hands off the keyboard, and it gets the line only
// when the window has the keyboard back.
func TestTyping(t *testing.T) {
	f := &fakeScreen{}
	u := New(f, "")
	defer u.Close()
	got := make(chan string, 1)
	u.Typable(func(s string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		got <- strings.Join(append(f.log, s), ", ")
	})
	if err := u.Typed(context.Background()); err != nil {
		t.Fatal(err)
	}
	u.Type()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if u.Typed(ctx) == nil {
		t.Error("did not wait")
	}
	var key func(Stroke)
	for key == nil {
		time.Sleep(time.Millisecond)
		f.mu.Lock()
		key = f.typed
		f.mu.Unlock()
	}
	key(Stroke{Text: "h"})
	key(Stroke{Text: "i"})
	key(Stroke{Name: "Return"})
	if s := <-got; s != "take, give back, hi" {
		t.Error(s)
	}
	if err := u.Typed(context.Background()); err != nil {
		t.Error(err)
	}
}

// Each button is there only when it does something.
func TestButtons(t *testing.T) {
	p := newPainter(Look{})
	for _, c := range []struct {
		name string
		s    state
		want [Buttons]bool
	}{
		{"nothing to press", state{}, [Buttons]bool{}},
		{"listening", state{mic: true, keys: true, stops: true}, [Buttons]bool{Mic: true, Keys: true}},
		{"working", state{mic: true, keys: true, stops: true, mode: Working}, [Buttons]bool{Mic: true, Keys: true, Halt: true}},
		{"no microphone", state{keys: true, stops: true, deaf: true}, [Buttons]bool{Keys: true}},
	} {
		var got [Buttons]bool
		for b, x := range p.buttons(c.s) {
			got[b] = x.img != nil
		}
		if got != c.want {
			t.Errorf("%s: %v, not %v", c.name, got, c.want)
		}
	}
}

func TestClicked(t *testing.T) {
	u := New(&fakeScreen{}, "")
	defer u.Close()
	var got []string
	u.Mutable(func() { got = append(got, "mute") })
	u.Stoppable(func() { got = append(got, "stop") })
	u.clicked(Halt)
	u.clicked(Mic)
	if s := strings.Join(got, " "); s != "stop mute" {
		t.Error(s)
	}
}

func TestDrawable(t *testing.T) {
	p := newPainter(Look{})
	if s := p.drawable("✓ Größe 5 €, 日本 ❤️"); s != " Größe 5 €, 日本 " {
		t.Errorf("%q", s)
	}
}

// The panel makes way for swoop's own pointer, wherever it is, and comes back afterwards.
func TestStepsAside(t *testing.T) {
	const w, h = 1920, 1080
	for _, c := range []struct {
		x, y      float64
		low, over bool
	}{{0.95, 0.1, false, true}, {0.95, 0.9, false, false}, {0.95, 0.9, true, true}, {0.95, 0.1, true, false}, {0.5, 0.1, false, false}} {
		if over(w, h, c.x, c.y, c.low) != c.over {
			t.Errorf("%+v", c)
		}
	}
}
