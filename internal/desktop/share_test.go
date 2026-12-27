package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"swoop/internal/platform"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// pair is a computer with two monitors: the user is on A, and B is swoop's. Typing lands in
// whatever has focus.
type pair struct {
	platform.Platform
	mu       sync.Mutex
	ws       []platform.Window
	x, y     int
	input    time.Time
	typed    map[string]string
	launches func(*pair)
	stuck    bool // windows cannot be moved
}

func newPair() *pair {
	return &pair{x: 10, y: 10, input: time.Now().Add(-time.Hour), typed: map[string]string{}, ws: []platform.Window{
		{ID: "mail", Class: "mail", Monitor: "A", Focused: true}, {ID: "notes", Class: "notes", Monitor: "B"}, {ID: "sheet", Class: "sheet", Monitor: "B"}}}
}

func (p *pair) lock() func() { p.mu.Lock(); return p.mu.Unlock }
func (p *pair) Monitors() []platform.Monitor {
	defer p.lock()()
	on := ""
	for _, w := range p.ws {
		if w.Focused {
			on = w.Monitor
		}
	}
	return []platform.Monitor{{Name: "A", At: image.Rect(0, 0, 640, 400), Focused: on == "A"}, {Name: "B", At: image.Rect(640, 0, 1280, 400), Focused: on == "B"}}
}
func (p *pair) Windows() ([]platform.Window, error) {
	defer p.lock()()
	return append([]platform.Window(nil), p.ws...), nil
}
func (p *pair) Cursor() (int, int, bool)    { defer p.lock()(); return p.x, p.y, true }
func (p *pair) MoveCursor(x, y int)         { defer p.lock()(); p.x, p.y = x, y }
func (p *pair) Idle() (time.Duration, bool) { defer p.lock()(); return time.Since(p.input), true }
func (p *pair) Focus(id string) error       { defer p.lock()(); p.focus(id); return nil }
func (p *pair) focus(id string) {
	for i := range p.ws {
		p.ws[i].Focused = p.ws[i].ID == id
	}
}
func (p *pair) FocusMonitor(string) error { return errors.New("no") }
func (p *pair) Programs() []platform.Program {
	return []platform.Program{{ID: "app", Name: "App"}, {ID: "brave-browser", Name: "Brave"}}
}
func (p *pair) Browser() string      { return "brave-browser" }
func (p *pair) OpenURL(string) error { return nil }
func (p *pair) Show(string) error    { return nil }
func (p *pair) Launch(string) error  { defer p.lock()(); p.launches(p); return nil }
func (p *pair) Status() []string     { return nil }
func (p *pair) Playing() string      { return "" }
func (p *pair) Ops() []string        { return []string{platform.ToMonitor} }
func (p *pair) Shortcuts([]platform.Shortcut, func(string)) (map[string]error, func()) {
	return nil, func() {}
}
func (p *pair) Shell(w platform.Window) bool { return w.Class == "foot" }
func (p *pair) Tools(func(...string) bool) []tool.Tool {
	return nil
}
func (p *pair) Arrange(_ context.Context, w platform.Window, _, to string) error {
	defer p.lock()()
	if p.stuck {
		return errors.New("no")
	}
	for i := range p.ws {
		if p.ws[i].ID == w.ID {
			p.ws[i].Monitor = to
		}
	}
	p.focus(w.ID)
	return nil
}
func (p *pair) Display(name string) (platform.Display, error) { return glass{p, name}, nil }

func (p *pair) focused() string {
	defer p.lock()()
	for _, w := range p.ws {
		if w.Focused {
			return w.ID
		}
	}
	return ""
}

type glass struct {
	p    *pair
	name string
}

func (g glass) Grab(context.Context) (*screen.Frame, error) {
	return &screen.Frame{Pix: make([]byte, 640*400*4), W: 640, H: 400, Stride: 640 * 4}, nil
}
func (g glass) Name() string      { return g.name }
func (g glass) Size() (int, int)  { return 640, 400 }
func (g glass) Units() (int, int) { return 640, 400 }
func (g glass) did()              { g.p.input = time.Now() }
func (g glass) Move(x, y, _, _ int) error {
	defer g.p.lock()()
	g.p.x, g.p.y = x+640, y
	g.did()
	return nil
}
func (g glass) Button(uint32, bool) error { defer g.p.lock()(); g.did(); return nil }
func (g glass) Wheel(int, bool) error     { return nil }
func (g glass) Hold(uint32) error         { return nil }
func (g glass) Key(uint32, bool) error    { return nil }
func (g glass) Sync()                     {}
func (g glass) Type(_ context.Context, s string) error {
	defer g.p.lock()()
	g.did()
	for _, w := range g.p.ws {
		if w.Focused {
			g.p.typed[w.ID] += s
		}
	}
	return nil
}

func beside(t *testing.T) (*pair, *Desktop, func(name, in string) error) {
	t.Helper()
	p := newPair()
	d, err := Open(Config{MaxLong: 640, Quality: 50, Takeover: true}, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Sharable()) != 2 || d.Share("B") != nil {
		t.Fatal("cannot share")
	}
	return p, d, func(name, in string) error {
		_, err := d.Do(context.Background(), name, json.RawMessage(in))
		return err
	}
}

func (p *pair) stir() { defer p.lock()(); p.input = time.Now() }

func TestTakesTurns(t *testing.T) {
	p, d, do := beside(t)
	if err := do("left_click", `{"coordinate":[100,100]}`); err != nil {
		t.Fatal(err)
	}
	if err := do("type", `{"text":"a text that is longer than what is typed in one piece"}`); err != nil {
		t.Fatal(err)
	}
	if p.typed["mail"] != "" || !strings.HasSuffix(p.typed["notes"], "one piece") {
		t.Errorf("typed %q", p.typed)
	}
	d.Leave()
	if x, y, _ := p.Cursor(); p.focused() != "mail" || x != 10 || y != 10 {
		t.Errorf("not given back: focus on %s, pointer at %d,%d", p.focused(), x, y)
	}
	if s := d.windows(); !strings.Contains(s, "notes [visible") || !strings.Contains(s, `FOCUSED ""`) || strings.Index(s, "notes") > strings.Index(s, "mail") {
		t.Errorf("swoop's window is not the first and focused for it:\n%s", s)
	}
}

func TestWaitsForTheUser(t *testing.T) {
	p, d, do := beside(t)
	p.stir()
	stop := time.Now().Add(400 * time.Millisecond)
	go func() {
		for time.Now().Before(stop) {
			p.stir()
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if err := do("type", `{"text":"x"}`); err != nil || time.Since(stop) < pausing-100*time.Millisecond {
		t.Errorf("did not wait: %v after they stopped, %v", time.Since(stop), err)
	}
	p.mu.Lock() // they take the mouse in the middle of the work
	p.x, p.y = 300, 300
	p.mu.Unlock()
	t0 := time.Now()
	if err := do("type", `{"text":"y"}`); err != nil || time.Since(t0) < pausing-100*time.Millisecond {
		t.Errorf("went on under the user's hands after %v, %v", time.Since(t0), err)
	}
	d.Leave()
	if x, y, _ := p.Cursor(); x != 300 || y != 300 || p.focused() != "mail" || p.typed["notes"] != "xy" {
		t.Errorf("pointer at %d,%d, focus on %s, typed %q", x, y, p.focused(), p.typed)
	}
	defer func(b time.Duration) { tooBusy = b }(tooBusy)
	tooBusy = 100 * time.Millisecond
	p.stir()
	time.Sleep(ownInput + 50*time.Millisecond)
	p.stir()
	if err := do("key", `{"text":"Return"}`); !errors.Is(err, ErrBusy) {
		t.Errorf("waits for ever: %v", err)
	}
}

func TestKeepsToItsScreen(t *testing.T) {
	p, d, do := beside(t)
	if err := do("focus_window", `{"id":"mail"}`); !errors.Is(err, errTheirs) {
		t.Errorf("took the user's window: %v", err)
	}
	p.launches = func(p *pair) { // it opens where the user is
		p.ws = append(p.ws, platform.Window{ID: "new", Class: "app", Monitor: "A"})
		p.focus("new")
	}
	if err := do("launch_app", `{"name":"app"}`); err != nil {
		t.Fatal(err)
	}
	if err := do("launch_app", `{"name":"app"}`); err != nil {
		t.Error(err)
	}
	if ws, _ := p.Windows(); len(ws) != 4 {
		t.Errorf("a program that is open was started again: %+v", ws)
	}
	d.Yield(context.Background())
	if ws, _ := p.Windows(); ws[3].Monitor != "B" || p.focused() != "mail" {
		t.Errorf("%+v, focus on %s", ws[3], p.focused())
	}
	if err := do("type", `{"text":"z"}`); err != nil || p.typed["new"] != "z" {
		t.Errorf("typed %q, %v", p.typed, err)
	}
	d.Leave()
	if err := d.Here(context.Background(), "type", []byte(`{"text":"mine"}`)); err != nil || p.typed["mail"] != "mine" {
		t.Errorf("typed %q, %v", p.typed, err)
	}
	if d.Interrupted() != nil {
		t.Error("the user's mouse stops it")
	}
}

// Focus stays while the user only reads, so that a menu stays open, and goes at once when
// they stir.
func TestLends(t *testing.T) {
	p, d, do := beside(t)
	if err := do("left_click", `{"coordinate":[100,100]}`); err != nil {
		t.Fatal(err)
	}
	d.lend()
	time.Sleep(ownInput + 100*time.Millisecond)
	if p.focused() != "notes" {
		t.Fatal("gave the focus back to somebody who does not need it")
	}
	p.stir()
	time.Sleep(150 * time.Millisecond)
	if p.focused() != "mail" {
		t.Error("kept the focus from the user")
	}
}

// With nothing on its own screen, what swoop types must not end up in the user's window.
func TestNothingToTypeInto(t *testing.T) {
	p, d, do := beside(t)
	p.ws = p.ws[:1]
	for name, in := range map[string]string{"type": `{"text":"x"}`, "key": `{"text":"Return"}`, "hold_key": `{"text":"a","duration":0.01}`} {
		if err := do(name, in); !errors.Is(err, errNoWindow) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(p.typed) != 0 || p.focused() != "mail" {
		t.Errorf("typed %q, focus on %s", p.typed, p.focused())
	}
	if err := do("left_click", `{"coordinate":[100,100]}`); err != nil {
		t.Errorf("the mouse needs no window: %v", err)
	}
	d.Leave()
}

// A window that cannot be moved is not on swoop's screen, whatever it was meant to be.
func TestClaimsOnlyWhatMoved(t *testing.T) {
	p, d, _ := beside(t)
	d.expect()
	p.ws = append(p.ws, platform.Window{ID: "new", Class: "app", Monitor: "A"})
	if p.stuck = true; d.claim(context.Background()) {
		t.Error("claimed a window that stayed where it was")
	}
	if p.stuck = false; !d.claim(context.Background()) {
		t.Error("did not try again")
	}
}

// An address goes to the user's usual browser. If only another one is open on swoop's
// monitor, that is no help: it would end up in the user's window.
func TestOpensPagesOnItsScreen(t *testing.T) {
	for _, own := range []bool{false, true} {
		p, d, do := beside(t)
		p.ws = append(p.ws, platform.Window{ID: "theirs", Class: "brave-browser", Monitor: "A"}, platform.Window{ID: "other", Class: "google-chrome", Monitor: "B"})
		launched := 0
		p.launches = func(p *pair) {
			launched++
			p.ws = append(p.ws, platform.Window{ID: "new", Class: "brave-browser", Monitor: "A"})
			p.focus("new")
		}
		want := "new"
		if own {
			want = "ours"
			p.ws = append(p.ws, platform.Window{ID: want, Class: "brave-browser", Monitor: "B"})
		}
		if err := do("open_url", `{"url":"https://example.com"}`); err != nil {
			t.Fatal(err)
		}
		if p.focused() != want || (launched == 1) == own {
			t.Errorf("own window %v: opened in %q after %d launches", own, p.focused(), launched)
		}
		for _, w := range p.ws {
			if w.ID == want && w.Monitor != "B" {
				t.Errorf("%s is on the user's screen", w.ID)
			}
		}
		d.Leave()
	}
}

func TestOpensTab(t *testing.T) {
	d := withPlugins(t, "")
	opens := tool.TraitsOf(tool.Find(d.Tools(), "browser")).Page
	if !opens([]byte(`{"op":"new_tab"}`)) || opens([]byte(`{"op":"click"}`)) {
		t.Error("a new tab opens a page, a click does not")
	}
}
