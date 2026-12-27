// Package desktop turns any platform into a place where a model can work: it sees one
// monitor at a time, through pictures or through programs that describe themselves, and
// gets mouse, keyboard, windows and those programs as tools.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
	"swoop/internal/loop"
	"swoop/internal/platform"
	"swoop/internal/screen"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// ErrTakeover means the person moved the mouse while the agent was thinking.
var ErrTakeover = errors.New("you moved the mouse, so I stopped")

type Config struct {
	Output   string // empty: the focused one
	MaxLong  int    // long edge of screenshots
	Quality  int
	Takeover bool
	DryRun   bool
}

// Desktop is the agent's eyes and hands, on one monitor at a time.
type Desktop struct {
	*tool.Diary
	cfg   Config
	sys   platform.Platform
	apps  []apps.App
	tools []tool.Tool
	*view
	co     sharing
	studio *studio.Studio

	// OnAction, if set, is told of each action as it starts, and OnPoint of each place
	// the pointer goes, as fractions of the monitor. Neither may block.
	OnAction func(what string)
	OnPoint  func(monitor string, x, y float64, click bool)
	// Wait, if set, returns when the user does not have the keyboard for themselves.
	Wait func(ctx context.Context) error

	cx, cy int // pointer, in the screenshot

	restX, restY int // the system's pointer when we last looked
	resting      bool

	makesDo  bool // was told once that the program lacks colours
	toldWide bool // and that the pen is too wide for lines

	start   start
	came    map[string]string // the windows of what swoop launched, by the program's name
	opening string            // windows as they were before something was launched, until it appears
	seen    *screen.Frame     // the screen as last looked at
	since   int               // actions since then
	touched time.Time         // when something was last clicked or pressed before another action
	sight   bool              // something was done since then that only the screen shows
	note    string            // how the focused app last described itself

	mu      sync.Mutex // guards what others read and write while actions run
	views   map[string]*view
	told    tool.Told
	heard   []string
	state   string // see system
	stateAt time.Time
}

var (
	_ tool.Env     = (*Desktop)(nil)
	_ loop.World   = (*Desktop)(nil)
	_ loop.Watcher = (*Desktop)(nil)
)

// view is swoop's eyes and hands on one monitor.
type view struct {
	in   *platform.Hands
	eye  *screen.Eye
	w, h int // screenshot size, which is the model's coordinate space
}

func Open(cfg Config, sys platform.Platform, with ...apps.App) (*Desktop, error) {
	d := &Desktop{Diary: tool.NewDiary(), cfg: cfg, sys: sys, apps: with, views: map[string]*view{}, came: map[string]string{}}
	name := cfg.Output
	if name == "" {
		name = d.focusedMonitor()
	}
	v, err := d.open(name)
	if err != nil {
		return nil, err
	}
	d.view = v
	d.tools = d.makeTools()
	return d, nil
}

func (d *Desktop) Close() { d.Leave() }

// Leave lets go of every button and key, on every monitor.
func (d *Desktop) Leave() {
	defer d.giveBack()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d.studio.Finish(ctx)
	d.opening = ""
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, v := range d.views {
		v.in.ReleaseAll()
	}
}

func (d *Desktop) Size() (int, int)   { return d.w, d.h }
func (d *Desktop) OutputName() string { return d.in.Name() }
func (d *Desktop) DryRun() bool       { return d.cfg.DryRun }
func (d *Desktop) Tools() []tool.Tool { return d.tools }

func (d *Desktop) About() string {
	return "You operate the user's real " + d.sys.About() + ` quickly and accurately.

- Prefer the fastest route: focus_window for an open window, launch_app for an installed application, open_url for a website or a web search (put the query in the address), keyboard shortcuts over menus.
- The window list says which windows are visible and which has focus. If what the user asked for is already so, say so and stop.
- Use zoom only when text you need is too small to read.
- Do not type into the terminal running this assistant ("swoop"). Its panel at the top right of the screen, its coloured pointer and the glow around the screen are only for the user: ignore them, and never click there.` + d.programs()
}

func (d *Desktop) focusedMonitor() string {
	for _, m := range d.sys.Monitors() {
		if m.Focused {
			return m.Name
		}
	}
	return ""
}

func (d *Desktop) open(name string) (*view, error) {
	d.mu.Lock()
	v := d.views[name]
	d.mu.Unlock()
	if v != nil {
		return v, nil
	}
	on, err := d.sys.Display(name)
	if err != nil {
		return nil, err
	}
	v = &view{in: platform.NewHands(on), eye: &screen.Eye{Source: on}}
	w, h := on.Size()
	v.w, v.h = screen.FitSize(w, h, d.cfg.MaxLong)
	d.mu.Lock()
	d.views[on.Name()] = v
	d.mu.Unlock()
	return v, nil
}

// watch switches eyes and hands to another monitor.
func (d *Desktop) watch(name string) error {
	if d.view != nil && d.in.Name() == name {
		return nil
	}
	v, err := d.open(name)
	if err != nil {
		return err
	}
	if d.view != nil {
		d.in.ReleaseAll()
	}
	d.mu.Lock()
	d.view, d.seen = v, nil
	d.mu.Unlock()
	return nil
}

func (d *Desktop) followFocus() {
	if d.co.on != "" { // swoop stays where it is
		return
	}
	if name := d.focusedMonitor(); name != "" {
		d.watch(name) // on failure the current one still works
	}
}

// Enter looks at the monitor the user is on, unless one was chosen with -output.
func (d *Desktop) Enter() {
	if d.co.on != "" {
		d.watch(d.co.on)
	} else if d.cfg.Output == "" {
		d.followFocus()
	}
	d.ignore(d.cx, d.cy)
	d.told, d.makesDo, d.toldWide = nil, false, false
}

var (
	betweenActions = screen.Settle{Quiet: 30 * time.Millisecond, NoReact: 60 * time.Millisecond, Max: 300 * time.Millisecond}
	fieldOpens     = screen.Settle{Quiet: 120 * time.Millisecond, NoReact: 250 * time.Millisecond, Max: 900 * time.Millisecond}
	catchUp        = screen.Settle{Quiet: 50 * time.Millisecond, NoReact: 200 * time.Millisecond, Max: 600 * time.Millisecond}
	afterBatch     = screen.Settle{Quiet: 60 * time.Millisecond, NoReact: 200 * time.Millisecond, Max: 900 * time.Millisecond}
)

// Observe reports what there is to see, first letting things settle if something was
// done. An app that can describe itself is not photographed unless look is set.
func (d *Desktop) Observe(ctx context.Context, acted, look bool) (*tool.Seen, error) {
	t0 := time.Now()
	o := &tool.Seen{}
	opened := d.opening != ""
	if acted {
		defer d.lend()
		d.awaitOpened(ctx)
		d.claim(ctx)
	}
	private := ""
	if acted && d.sight && !opened { // the app has not heard of a click or a key press yet
		d.eye.WaitSettled(ctx, betweenActions, nil)
	}
	app, words := d.describe(ctx, d.at())
	if app != nil && app.Private() {
		private = "\n(No screenshot: a password or similar is readable on screen.)"
	}
	if words != "" && (!look || private != "") {
		o.Settle = time.Since(t0)
		o.Changed = words != d.note
		d.note, d.seen, d.since, d.sight, d.resting = words, nil, 0, false, false
		d.finish(o, words+private+"\n\n", acted)
		return o, nil
	}
	if private != "" {
		return nil, errors.New("a password or similar is readable on screen, so I did not take a screenshot; hide it first")
	}
	var f *screen.Frame
	var err error
	if acted {
		// With one action since the last look, a difference from then is its effect. After
		// several, it may be an earlier one's, so the last is given its full time to react.
		base := d.seen
		if d.since != 1 {
			base = nil
		}
		if f, o.Changed, err = d.eye.WaitSettled(ctx, afterBatch, base); err == nil && d.seen != nil {
			o.Changed = o.Changed || screen.Diff(d.seen, f, d.eye.Ignore...) > 0
		}
	} else {
		f, err = d.eye.Grab(ctx)
	}
	if err != nil {
		return nil, err
	}
	o.Settle = time.Since(t0)
	d.seen, d.since, d.sight, d.note = f.Clone(), 0, false, words
	t1 := time.Now()
	o.JPEG, err = screen.Encode(f, image.Rect(0, 0, f.W, f.H), d.w, d.h, d.cfg.Quality)
	o.Encode = time.Since(t1)
	if words != "" {
		words += "\n\n"
	}
	d.restX, d.restY, d.resting = d.sys.Cursor()
	d.finish(o, words, acted)
	return o, err
}

func (d *Desktop) finish(o *tool.Seen, words string, acted bool) {
	o.Note = d.told.News(words, d.system(), d.windows())
	said := d.Viewing(loop.View{JPEG: o.JPEG, Note: words + d.scene()}, acted, o.Changed)
	o.Note, o.Told = said+o.Note, said != ""
}

// Focused is the window with focus, or nothing where the platform cannot say.
func (d *Desktop) Focused() apps.Window {
	ws, err := d.sys.Windows()
	if err != nil || len(ws) == 0 || !ws[0].Focused {
		return apps.Window{Class: os.Getenv("SWOOP_FOCUS")} // for tests: some compositors do not say
	}
	return apps.Window{Class: ws[0].Class, Title: ws[0].Title}
}

func (d *Desktop) describe(ctx context.Context, w apps.Window) (apps.App, string) {
	if len(d.sys.Monitors()) > 0 && w == (apps.Window{}) {
		return nil, "" // an empty workspace
	}
	for _, a := range d.apps {
		if s := a.Describe(ctx, w); s != "" {
			return a, s
		} else if a.Private() {
			return a, ""
		}
	}
	return nil, ""
}

// Names are the names on show that speech recognition should expect.
func (d *Desktop) Names(ctx context.Context) []string {
	d.describe(ctx, d.Focused())
	var out []string
	for _, a := range d.apps {
		out = append(out, a.Words()...)
	}
	return out
}

// awaitOpened gives a launched app a moment to show up. Apps take far longer to react
// than a click does, and a screenshot from before that reads as a failed launch.
func (d *Desktop) awaitOpened(ctx context.Context) {
	defer d.arrived()
	before := d.opening
	d.opening = ""
	if before == "" {
		return
	}
	for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(15 * time.Millisecond) {
		if d.windows() != before {
			d.claim(ctx)
			// The window exists before its contents do.
			d.eye.WaitSettled(ctx, screen.Settle{Quiet: 150 * time.Millisecond, NoReact: 300 * time.Millisecond, Max: 1200 * time.Millisecond}, nil)
			return
		}
	}
}

// Look sees what there is to see now, without touching what Observe tracks.
func (d *Desktop) Look(ctx context.Context) (loop.View, error) {
	app, words := d.describe(ctx, d.at())
	if words != "" {
		return loop.View{Note: words + "\n\n" + d.scene()}, nil
	}
	if app != nil && app.Private() {
		return loop.View{}, errors.New("a password is readable on screen")
	}
	f, err := d.eye.Grab(ctx)
	if err != nil {
		return loop.View{}, err
	}
	jpeg, err := screen.Encode(f, image.Rect(0, 0, f.W, f.H), d.w, d.h, d.cfg.Quality)
	return loop.View{JPEG: jpeg, Note: d.scene()}, err
}

// touches lists actions that later actions in a batch may depend on visually.
var touches = map[string]bool{
	"left_click": true, "right_click": true, "middle_click": true, "double_click": true, "triple_click": true,
	"left_click_drag": true, "left_mouse_up": true, "key": true, "hold_key": true, "launch_app": true, "open_url": true, "focus_window": true,
	"window": true, "workspace": true, "monitor": true, "omarchy": true, "media": true, "adjust": true, "make": true, "draw": true,
}

func (d *Desktop) Settle(ctx context.Context, after string) {
	if touches[after] {
		defer func() { d.touched = time.Now() }()
		d.awaitOpened(ctx)
		d.eye.WaitSettled(ctx, betweenActions, nil)
	}
}

// Interrupted reports whether the pointer moved since the last observation.
func (d *Desktop) Interrupted() error {
	if !d.cfg.Takeover || !d.resting || d.co.on != "" { // on a screen of its own it waits instead
		return nil
	}
	x, y, ok := d.sys.Cursor()
	if ok && (max(x-d.restX, d.restX-x) > 25 || max(y-d.restY, d.restY-y) > 25) {
		return ErrTakeover
	}
	return nil
}

func (d *Desktop) CheckTakeover() error { return d.Interrupted() }

// Do runs one action.
func (d *Desktop) Do(ctx context.Context, name string, raw json.RawMessage) (tool.Result, error) {
	t := tool.Find(d.tools, name)
	if t == nil {
		return tool.Result{}, fmt.Errorf("unsupported action %q", name)
	}
	d.since++
	if d.OnAction != nil {
		d.OnAction(summary(name, raw))
	}
	_, app := t.(appTool)
	d.sight = d.sight || !app && name != "ask_planner"
	if d.cfg.DryRun && name != "zoom" && name != "cursor_position" {
		return tool.Result{Text: "OK (dry run, not performed)"}, nil
	}
	if d.Wait != nil {
		if err := d.Wait(ctx); err != nil {
			return tool.Result{}, err
		}
	}
	tab := d.apart() && opensTab(name, raw)
	if d.apart() && (shared[name] || tab) {
		if d.in.Name() != d.co.on {
			d.watch(d.co.on)
			return tool.Result{}, errTheirs
		}
		if err := d.take(ctx, written[name]); err != nil {
			return tool.Result{}, err
		}
		defer d.acted()
	}
	if tab { // like an address, it goes to the window used last
		d.opening = d.windows()
		d.expect()
		if err := d.browse(ctx); err != nil {
			return tool.Result{}, err
		}
	}
	return t.Do(ctx, d.expand(raw))
}

func opensTab(name string, raw json.RawMessage) bool {
	var a struct{ Op string }
	return name == "browser" && json.Unmarshal(raw, &a) == nil && a.Op == "new_tab"
}

// kept stands for what an app has remembered for the model, which need not repeat it.
const kept = "{{kept}}"

func (d *Desktop) expand(raw json.RawMessage) json.RawMessage {
	if !strings.Contains(string(raw), kept) {
		return raw
	}
	for _, a := range d.apps {
		if h, ok := a.(interface{ Kept() string }); ok {
			if s := h.Kept(); s != "" {
				b, _ := json.Marshal(s)
				return json.RawMessage(strings.ReplaceAll(string(raw), kept, string(b[1:len(b)-1])))
			}
		}
	}
	return raw
}

// appTool offers a program with an interface of its own as a tool.
type appTool struct{ apps.App }

func (a appTool) About() string      { return "See the instructions about " + a.Name() + "." }
func (a appTool) Required() []string { return nil }
func (a appTool) Do(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	text, err := a.App.Do(ctx, raw)
	if text == "" {
		text = "OK"
	}
	return tool.Result{Text: text}, err
}

// Heard records the user's own words, for commands that need them.
func (d *Desktop) Heard(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.heard = append(d.heard, strings.ToLower(s))
	d.heard = d.heard[max(0, len(d.heard)-3):] // enough for "shut down" ... "are you sure?" ... "yes"
}

func (d *Desktop) asked(words ...string) bool {
	d.mu.Lock()
	said := strings.Join(d.heard, "\n")
	d.mu.Unlock()
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(said, w) })
}

// ownCorners is how many of the areas that ignore marks are fixed: the panel and the edges.
const ownCorners = 5

// ignore marks where swoop's own panel and pointer are drawn, so that they do not pass
// for the screen reacting: the corner of the panel, the glow at the edges, and the way
// the pointer glides.
func (d *Desktop) ignore(x0, y0 int) {
	w, h := d.in.Size()
	k := float64(w) / float64(d.w)
	lw, _ := d.in.Units()
	s := float64(w) / float64(max(lw, 1))
	g := int(20 * s)
	d.eye.Ignore = append(d.eye.Ignore[:0], image.Rect(w-int(440*s), 0, w, int(210*s)),
		image.Rect(0, 0, w, g), image.Rect(0, h-g, w, h), image.Rect(0, 0, g, h), image.Rect(w-g, 0, w, h))
	if x0 == d.cx && y0 == d.cy {
		return
	}
	const steps = 12
	for i := 0; i <= steps; i++ {
		x, y := float64(x0)+float64(d.cx-x0)*float64(i)/steps, float64(y0)+float64(d.cy-y0)*float64(i)/steps
		r := int(40 * s)
		p := image.Pt(int(x*k), int(y*k))
		d.eye.Ignore = append(d.eye.Ignore, image.Rect(p.X-r, p.Y-r, p.X+r, p.Y+r))
	}
}

// Home remembers where the user's pointer is; the function it returns puts it back once
// swoop is done, unless they moved it meanwhile or it would land on another window and
// take the focus with it.
func (d *Desktop) Home() func() {
	if d.co.on != "" {
		return func() {} // it does so after every turn
	}
	x, y, ok := d.sys.Cursor()
	return func() {
		nx, ny, _ := d.sys.Cursor()
		if !ok || (nx == x && ny == y) || !d.resting || d.Interrupted() != nil {
			return
		}
		ws, _ := d.sys.Windows()
		if len(ws) == 0 || !ws[0].Focused || !image.Pt(x, y).In(ws[0].At) {
			return
		}
		d.sys.MoveCursor(x, y)
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// summary is an action in a few words, for the user.
func summary(name string, raw json.RawMessage) string {
	var a struct {
		Op, Text, Name, Path, Query, URL, Command, What, To string
		Line                                                int
		Fields                                              []any
	}
	json.Unmarshal(raw, &a)
	what := strings.ReplaceAll(name, "_", " ")
	if a.Op != "" {
		what += " " + strings.ReplaceAll(a.Op, "_", " ")
	}
	if len(a.Fields) > 0 {
		what += fmt.Sprintf(" %d fields", len(a.Fields))
	}
	if a.Line > 0 {
		what += fmt.Sprintf(" line %d", a.Line)
	}
	for _, s := range []string{a.Name, a.Path, a.Query, a.Command, a.URL, strings.TrimSpace(a.What + " " + a.To), a.Text} {
		if s != "" {
			return what + ": " + clip(strings.Join(strings.Fields(s), " "), 60)
		}
	}
	return what
}
