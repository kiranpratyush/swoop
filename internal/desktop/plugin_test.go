package desktop

import (
	"context"
	"encoding/json"
	"image"
	"slices"
	"strings"
	"testing"

	"swoop/internal/apps"
	"swoop/internal/apps/browser"
	"swoop/internal/apps/code"
	"swoop/internal/platform"
	"swoop/internal/plugin"
	"swoop/internal/plugins"
	"swoop/internal/tool"
)

func withPlugins(t *testing.T, off string) *Desktop {
	t.Helper()
	with, err := plugins.All(code.New(), browser.New(), nil, off)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, newPair(), with...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// What a tool says of itself decides whether swoop takes the mouse from the user for it, so
// a trait that goes missing would be noticed only at work.
func TestTraits(t *testing.T) {
	d := withPlugins(t, "handover") // which is only there with an agent installed
	having := func(is func(tool.Traits) bool) string {
		var out []string
		for _, x := range d.Tools() {
			if is(tool.TraitsOf(x)) {
				out = append(out, x.Name())
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	clicks := "double_click draw focus_window hold_key key launch_app left_click left_click_drag"
	for what, x := range map[string]struct{ got, want string }{
		"changes":  {having(func(t tool.Traits) bool { return t.Changes }), "adjust " + clicks + " left_mouse_up make media middle_click monitor open_url right_click run triple_click window workspace"},
		"hands":    {having(func(t tool.Traits) bool { return t.Hands }), clicks + " left_mouse_down left_mouse_up middle_click mouse_move open_url right_click scroll triple_click type window workspace"},
		"writes":   {having(func(t tool.Traits) bool { return t.Writes }), "hold_key key type"},
		"quiet":    {having(func(t tool.Traits) bool { return t.Quiet }), "ask_planner browser code run"},
		"harmless": {having(func(t tool.Traits) bool { return t.Harmless }), "cursor_position zoom"},
		"asks":     {having(func(t tool.Traits) bool { return t.Ask != nil }), "code hold_key key left_click_drag left_mouse_up middle_click right_click run type"},
		"page":     {having(func(t tool.Traits) bool { return t.Page != nil }), "browser"},
	} {
		if x.got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", what, x.got, x.want)
		}
	}
	if is := tool.TraitsOf(tool.Then(tool.With(tool.Find(d.Tools(), "wait"), tool.Traits{Hands: true}), func() {})); !is.Hands {
		t.Error("the traits are lost in what is wrapped around a tool")
	}
}

func TestAgain(t *testing.T) {
	d := withPlugins(t, "")
	for _, x := range []struct{ name, in, want string }{
		{"launch_app", `{"name":"Brave"}`, `{"name":"Brave"}`},
		{"focus_window", `{"id":"mail"}`, `{"action":"focus_window","class":"mail"}`},
		{"focus_window", `{"id":"gone"}`, ""},
		{"window", `{"op":"maximize"}`, `{"op":"maximize"}`},
		{"window", `{"op":"close"}`, ""},
		{"window", `{"op":"maximize","id":"mail"}`, ""},
		{"code", `{"op":"open","path":"a.go"}`, `{"op":"open","path":"a.go"}`},
		{"code", `{"op":"command","name":"zen"}`, ""},
		{"code", `{"op":"command","name":"save"}`, `{"op":"command","name":"save"}`},
		{"browser", `{"op":"click"}`, ""},
		{"left_click", `{"coordinate":[1,1]}`, ""},
		{"make", `{}`, ""},
	} {
		d.Begin()
		d.Did("zoom", json.RawMessage(`{}`), nil) // leaves nothing behind
		d.Did(x.name, json.RawMessage(x.in), nil)
		got := ""
		if s := d.Script(); len(s) == 1 {
			got = string(s[0].Input)
		}
		if got != x.want {
			t.Errorf("%s %s: repeated as %q, want %q", x.name, x.in, got, x.want)
		}
	}
}

type extra struct {
	tools             []tool.Tool
	started, finished int
}

func (*extra) Name() string                    { return "extra" }
func (e *extra) Tools(plugin.Host) []tool.Tool { return e.tools }
func (e *extra) Start()                        { e.started++ }
func (e *extra) Finish(context.Context)        { e.finished++ }

func TestPlugins(t *testing.T) {
	if d := withPlugins(t, "draw, browser"); tool.Find(d.Tools(), "draw") != nil || tool.Find(d.Tools(), "browser") != nil || tool.Find(d.Tools(), "make") == nil || tool.Find(d.Tools(), "code") == nil {
		t.Error("the wrong ones are left out")
	}
	if _, err := plugins.All(code.New(), browser.New(), nil, "drow"); err == nil || !strings.Contains(err.Error(), "draw") {
		t.Errorf("a mistake in the settings: %v", err)
	}
	greet := func(name string) *extra {
		return &extra{tools: []tool.Tool{tool.New(name, "Greet.", "", func(context.Context, none) (tool.Result, error) { return tool.Result{Text: "hello"}, nil })}}
	}
	if _, err := Open(Config{MaxLong: 640}, newPair(), greet("left_click")); err == nil {
		t.Error("a plugin took the place of a tool of swoop's own")
	}
	e := greet("greet")
	d, err := Open(Config{MaxLong: 640}, newPair(), e)
	if err != nil {
		t.Fatal(err)
	}
	d.Enter()
	if r, err := d.Do(context.Background(), "greet", json.RawMessage(`{}`)); err != nil || r.Text != "hello" {
		t.Error(r, err)
	}
	d.Leave()
	if e.started != 1 || e.finished != 1 {
		t.Errorf("started %d times, finished %d times", e.started, e.finished)
	}
}

type visualReader struct {
	text    string
	visual  bool
	private bool
}

func (*visualReader) Name() string                                   { return "canvas-app" }
func (*visualReader) Tools(plugin.Host) []tool.Tool                  { return nil }
func (v *visualReader) Describe(context.Context, apps.Window) string { return v.text }
func (*visualReader) Words() []string                                { return nil }
func (v *visualReader) Private() bool                                { return v.private }
func (v *visualReader) Visual() bool                                 { return v.visual }

func TestVisualReader(t *testing.T) {
	ctx := context.Background()
	r := &visualReader{text: "Canvas outline"}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, newPair(), r)
	if err != nil {
		t.Fatal(err)
	}
	// Plain text reader: no screenshot attached.
	obs, err := d.Observe(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if obs.JPEG != nil || !strings.Contains(obs.Note, "Canvas outline") {
		t.Fatalf("plain reader: jpeg=%v note=%q", obs.JPEG != nil, obs.Note)
	}
	// Visual reader: attaches both screenshot and text outline in Observe and Look.
	r.visual = true
	d.Enter()
	obs, err = d.Observe(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs.JPEG) == 0 || !strings.Contains(obs.Note, "Canvas outline") {
		t.Fatalf("visual Observe: jpeg=%d note=%q", len(obs.JPEG), obs.Note)
	}
	view, err := d.Look(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.JPEG) == 0 || !strings.Contains(view.Note, "Canvas outline") {
		t.Fatalf("visual Look: jpeg=%d note=%q", len(view.JPEG), view.Note)
	}
	// Private overrides Visual: never attach a screenshot.
	r.private = true
	obs, err = d.Observe(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if obs.JPEG != nil {
		t.Fatal("private visual reader still attached a screenshot")
	}
}

func TestWatchBoundsTargetWindow(t *testing.T) {
	sys := newPair()
	// Monitor "A" is (0,0)-(640,400); put a window on its right half.
	sys.ws = []platform.Window{{
		ID: "w1", Class: "brave-browser", Monitor: "A",
		At: image.Rect(320, 0, 640, 400), Focused: true,
	}}
	d, err := Open(Config{Output: "A", MaxLong: 640, Quality: 50}, sys)
	if err != nil {
		t.Fatal(err)
	}
	// Before acting: watchBounds is empty (whole monitor).
	if r := d.watchBounds(640, 400); !r.Empty() {
		t.Fatalf("before acting: got %v, want empty", r)
	}
	d.noteTarget()
	if r := d.watchBounds(640, 400); r != image.Rect(320, 0, 640, 400) {
		t.Fatalf("after acting: got %v, want (320,0)-(640,400)", r)
	}
	// If another window goes fullscreen on the same workspace, fall back to full monitor.
	sys.ws = append(sys.ws, platform.Window{
		ID: "w2", Class: "other", Monitor: "A",
		At: image.Rect(0, 0, 640, 400), Full: true,
	})
	if r := d.watchBounds(640, 400); !r.Empty() {
		t.Fatalf("behind fullscreen: got %v, want empty", r)
	}
}
