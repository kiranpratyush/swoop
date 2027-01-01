// Package desktop turns any platform into a place where a model can work: it sees one
// monitor at a time, through pictures or through programs that describe themselves, and
// gets mouse, keyboard, windows and those programs as tools.
package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"swoop/internal/apps"
	"swoop/internal/gate"
	"swoop/internal/loop"
	"swoop/internal/platform"
	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/tool"
	"swoop/internal/ui"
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
	tools []tool.Tool
	*view
	co sharing

	// Gate is where the user approves what a tool asks for.
	Gate *gate.Gate

	plugins []plugin.Plugin
	readers []plugin.Reader // those of them that can describe a program

	// OnAction, if set, is told of each action as it starts, and OnPoint of each place
	// the pointer goes, as fractions of the monitor. Neither may block.
	OnAction func(what string)
	OnPoint  func(monitor string, x, y float64, click bool)
	// Low, if set, reports whether the panel is at the bottom right rather than at the top.
	Low func() bool
	// Wait, if set, returns when the user does not have the keyboard for themselves.
	Wait func(ctx context.Context) error

	cx, cy int // pointer, in the screenshot

	restX, restY int // the system's pointer when we last looked
	resting      bool
	turn         chan struct{} // held by an action that uses the screen, or by a question of others
	aside        atomic.Bool   // the mouse was moved to answer such a question

	start   start
	came    map[string]string // the windows of what swoop launched, by the program's name
	opening string            // windows as they were before something was launched, until it appears
	seen    *screen.Frame     // the screen as last looked at
	since   int               // actions since then
	before  *screen.Frame     // the screen from before a click or key that may have asked for a page
	landed  bool              // the page it asked for is there already: a wait has seen it come
	did     string            // the last action, if all since the last look went well
	amiss   bool              // one of them did not, or had something to report
	noPaste map[string]bool   // programs in which pasting showed nothing
	touched time.Time         // when something was last clicked or pressed before another action
	sight   bool              // something was done since then that only the screen shows
	note    string            // how the focused app last described itself

	mu       sync.Mutex // guards what others read and write while actions run
	views    map[string]*view
	told     tool.Told
	heard    []string
	state    string // see system
	stateAt  time.Time
	shellPID int // a program found to have a shell in it, and when
	shellAt  time.Time
	targetID string // window swoop last acted in, for scoped watching

	allowed atomic.Int64 // nanoseconds that the user took to allow things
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

func Open(cfg Config, sys platform.Platform, with ...plugin.Plugin) (*Desktop, error) {
	d := &Desktop{Diary: tool.NewDiary(), cfg: cfg, sys: sys, Gate: &gate.Gate{}, views: map[string]*view{}, came: map[string]string{}, turn: make(chan struct{}, 1)}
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
	for _, p := range with {
		if err := d.add(p); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *Desktop) Close() { d.Leave() }

// Leave lets go of every button and key, on every monitor.
func (d *Desktop) Leave() {
	defer d.giveBack()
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
- Never run commands by typing them into a terminal. Typing or pressing keys in one needs the user's approval every time; swoop asks for that by itself.
- Use zoom only when text you need is too small to read.
- Do not type into the terminal running this assistant ("swoop"). Its panel at the right edge of the screen, its coloured pointer and the glow around the screen are only for the user: ignore them, and never click its buttons. If the panel covers something you need, such as a palette of colours, use mouse_move to go there: it steps aside to the other end of the screen, and the next screenshot shows what was under it.` + d.programs()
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
	hands := platform.NewHands(on)
	hands.Frozen = d.Gate.Frozen
	v = &view{in: hands, eye: &screen.Eye{Source: on}}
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
	d.told, d.did, d.amiss = nil, "", false
	for _, p := range d.plugins {
		if s, ok := p.(plugin.Starter); ok {
			s.Start()
		}
	}
}

var (
	betweenActions = plugin.Soon
	fieldOpens     = plugin.Opening
	catchUp        = screen.Settle{Quiet: 50 * time.Millisecond, NoReact: 200 * time.Millisecond, Max: 600 * time.Millisecond}
	pasted         = screen.Settle{Quiet: 150 * time.Millisecond, NoReact: 1500 * time.Millisecond, Max: 2 * time.Second}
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
	before := d.before
	if d.before = nil; acted && before != nil && !d.landed {
		d.arrive(ctx, before)
	}
	d.landed = false
	app, words := d.describe(ctx, d.at())
	if t, ok := app.(plugin.Teacher); ok {
		if how := t.Teach(); how != "" {
			defer func() { o.Note = how + "\n\n" + o.Note }()
		}
	}
	if app != nil && app.Private() {
		private = "\n(No screenshot: a password or similar is readable on screen.)"
	}
	if words != "" && (!look && !visual(app) || private != "") {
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
	if acted && before != nil { // it has come to rest already
		if f, err = d.eye.Grab(ctx); err == nil {
			o.Changed = screen.Diff(cmp.Or(d.seen, before), f, d.eye.Ignore...) > 0 || words != "" && words != d.note
		}
	} else if acted {
		// With one action since the last look, a difference from then is its effect. After
		// several, it may be an earlier one's, so the last is given its full time to react.
		base := d.seen
		if d.since != 1 {
			base = nil
		}
		if f, o.Changed, err = d.eye.WaitSettled(ctx, afterBatch, base); err == nil && d.seen != nil {
			o.Changed = o.Changed || screen.Diff(d.seen, f, d.eye.Ignore...) > 0
		}
		if words != "" && words != d.note {
			o.Changed = true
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
	if acted && o.Changed && d.did != "" && d.OnAction != nil { // it takes the model a second or more to say so
		d.OnAction("✓ " + d.did)
	}
	d.did, d.amiss = "", false
}

// Focused is the window with focus, or nothing where the platform cannot say.
func (d *Desktop) Focused() apps.Window {
	ws, err := d.sys.Windows()
	if err != nil || len(ws) == 0 || !ws[0].Focused {
		return apps.Window{Class: os.Getenv("SWOOP_FOCUS")} // for tests: some compositors do not say
	}
	return apps.Window{Class: ws[0].Class, Title: ws[0].Title}
}

func (d *Desktop) describe(ctx context.Context, w apps.Window) (plugin.Reader, string) {
	if len(d.sys.Monitors()) > 0 && w == (apps.Window{}) {
		return nil, "" // an empty workspace
	}
	for _, a := range d.readers {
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
	for _, a := range d.readers {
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

func visual(a plugin.Reader) bool {
	v, ok := a.(plugin.Visual)
	return ok && v.Visual()
}

// Look sees what there is to see now, without touching what Observe tracks.
func (d *Desktop) Look(ctx context.Context) (loop.View, error) {
	app, words := d.describe(ctx, d.at())
	if words != "" && (!visual(app) || app.Private()) {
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
	if words != "" {
		words += "\n\n"
	}
	return loop.View{JPEG: jpeg, Note: words + d.scene()}, err
}

func (d *Desktop) Settle(ctx context.Context, after string) {
	if t := tool.Find(d.tools, after); t != nil && tool.TraitsOf(t).Changes {
		defer func() { d.touched = time.Now() }()
		d.awaitOpened(ctx)
		if after == "left_click" || d.before == nil {
			d.eye.WaitSettled(ctx, betweenActions, nil)
		} else {
			d.arrive(ctx, d.before) // what comes next is meant for the new page
		}
	}
}

// arrive waits for the page that the last action may have asked for, and reports whether it
// is there.
func (d *Desktop) arrive(ctx context.Context, before *screen.Frame) bool {
	w, h := d.in.Size()
	bar := image.Rect(0, 0, w, h)
	ws, _ := d.wins()
	for _, m := range d.sys.Monitors() {
		if len(ws) > 0 && ws[0].Focused && m.Name == d.in.Name() && ws[0].Monitor == m.Name && m.At.Dx() > 0 {
			k := float64(w) / float64(m.At.Dx())
			at := ws[0].At.Sub(m.At.Min)
			bar = image.Rect(int(float64(at.Min.X)*k), int(float64(at.Min.Y)*k), int(float64(at.Max.X)*k), int(float64(at.Max.Y)*k)).Intersect(bar)
		}
	}
	lw, _ := d.in.Units()
	s := float64(w) / float64(max(lw, 1))
	bar.Max.Y = min(bar.Max.Y, bar.Min.Y+int(browserBar*s))
	bar = bar.Intersect(image.Rect(0, 0, w, h).Inset(int(glow * s)))
	if panel := d.panel(); panel.Overlaps(bar) {
		bar.Max.X = max(bar.Min.X, panel.Min.X)
	}
	there, err := d.eye.WaitArrived(ctx, screen.Arrival{Bar: bar, Start: 250 * time.Millisecond, Quiet: 120 * time.Millisecond, Late: 600 * time.Millisecond, Max: 3 * time.Second}, before)
	return there && err == nil
}

// browserBar is how high the tabs and the address bar are together.
const browserBar = 90

// glow is how far the light around the screen reaches in.
const glow = 20

// asks reports whether an action can make a browser load another page.
func asks(name string, raw json.RawMessage) bool {
	if name == "left_click" {
		return true
	}
	var a struct{ Text, Key string }
	json.Unmarshal(raw, &a)
	switch strings.ToLower(cmp.Or(a.Text, a.Key)) {
	case "return", "enter", "kp_enter", "alt+left", "alt+right", "f5", "ctrl+r":
		return name == "key"
	}
	return name == "type" && strings.HasSuffix(a.Text, "\n")
}

// mayLoad notes what the screen shows, if the action can bring a new page from afar.
func (d *Desktop) mayLoad(ctx context.Context, name string, raw json.RawMessage) {
	if d.before, d.landed = nil, false; !asks(name, raw) {
		return
	}
	for _, r := range d.readers {
		if l, ok := r.(plugin.Loader); ok && l.Loads(d.at()) {
			if f, err := d.eye.Grab(ctx); err == nil {
				d.before = f.Clone()
			}
			return
		}
	}
}

// Interrupted reports whether the pointer moved since the last observation.
func (d *Desktop) Interrupted() error {
	if d.aside.Swap(false) {
		d.resting = false
	}
	if !d.cfg.Takeover || !d.resting || d.co.on != "" || d.Gate.Open() { // on a screen of its own it waits instead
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
	res, err := d.do(ctx, name, raw)
	switch {
	case err != nil || res.Text != tool.OK.Text: // there is more to say than that it was done
		d.did, d.amiss = "", true
	case name != "wait" && !d.amiss:
		d.did = summary(name, raw)
	}
	return res, err
}

func (d *Desktop) do(ctx context.Context, name string, raw json.RawMessage) (tool.Result, error) {
	t := tool.Find(d.tools, name)
	if t == nil {
		return tool.Result{}, fmt.Errorf("unsupported action %q", name)
	}
	d.since++
	if d.OnAction != nil {
		d.OnAction(summary(name, raw))
	}
	is := tool.TraitsOf(t)
	d.sight = d.sight || !is.Quiet
	if d.cfg.DryRun && !is.Harmless {
		return tool.Result{Text: "OK (dry run, not performed)"}, nil
	}
	if d.Wait != nil {
		if err := d.Wait(ctx); err != nil {
			return tool.Result{}, err
		}
	}
	uses := !is.Quiet && !is.Harmless && name != "wait"
	asks := is.Ask != nil && !own(ctx)
	if uses || asks {
		done, err := d.still(ctx)
		if err != nil {
			return tool.Result{}, err
		}
		if uses {
			defer done()
		}
		if asks {
			err = d.approve(ctx, is, raw)
		}
		if !uses {
			done()
		}
		if err != nil {
			return tool.Result{}, err
		}
	}
	tab := d.apart() && is.Page != nil && is.Page(raw)
	if d.apart() && (is.Hands || tab) {
		if d.in.Name() != d.co.on {
			d.watch(d.co.on)
			return tool.Result{}, errTheirs
		}
		if err := d.take(ctx, is.Writes); err != nil {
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
	if name != "wait" { // which is for what came before it
		d.mayLoad(ctx, name, raw)
	}
	var res tool.Result
	var err error
	if is.Exact {
		res, err = t.Do(ctx, raw)
	} else {
		if raw, err = d.expand(raw); err != nil {
			return tool.Result{}, err
		}
		res, err = t.Do(ctx, raw)
	}
	if err == nil && (is.Hands || is.Changes || is.Page != nil) {
		d.noteTarget()
	}
	return res, err
}

// still waits until nothing else uses the screen, and keeps it so until done is called. If it
// had to wait and the user went to another window meanwhile, the screen is theirs.
func (d *Desktop) still(ctx context.Context) (done func(), err error) {
	done = func() { <-d.turn }
	select {
	case d.turn <- struct{}{}:
		return done, nil
	default:
	}
	before, _ := d.focusedWindow()
	select {
	case d.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	if now, _ := d.focusedWindow(); now.ID != before.ID {
		done()
		return nil, ErrTakeover
	}
	return done, nil
}

// Aside has the user asked something that is not about the work here, such as what another
// agent may do. It comes between two actions, and none follows until ask returns.
func (d *Desktop) Aside(ctx context.Context, ask func() error) error {
	select {
	case d.turn <- struct{}{}:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	defer func() { <-d.turn }()
	before, _ := d.focusedWindow()
	err := ask()
	if now, _ := d.focusedWindow(); now.ID == before.ID { // they moved the mouse only to answer
		d.aside.Store(true)
	}
	return err
}

// named is what a model can write instead of a long text: {{kept}} for what an app has
// remembered for it, and {{job 1 part 2}} for what another agent has answered.
var named = regexp.MustCompile(`\{\{(kept|job \d+(?: part \d+(?: inside)?)?)\}\}`)

// expand puts the texts there. They are put into the strings of the input, never into its
// JSON, so whatever they hold stays text.
func (d *Desktop) expand(raw json.RawMessage) (json.RawMessage, error) {
	if !named.Match(raw) {
		return raw, nil
	}
	return d.fill(raw)
}

func (d *Desktop) fill(raw json.RawMessage) (json.RawMessage, error) {
	var in any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	var failed error
	var walk func(any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case string:
			if !named.MatchString(v) {
				return v
			}
			if t := strings.TrimSpace(v); strings.HasPrefix(t, "{") && !strings.HasPrefix(t, "{{") && json.Valid([]byte(t)) {
				b, err := d.fill(json.RawMessage(t)) // some models write JSON in a string
				if err != nil {
					failed = err
				}
				return string(b)
			}
			return named.ReplaceAllStringFunc(v, func(ref string) string {
				s, err := d.quote(strings.Trim(ref, "{}"))
				if err != nil {
					failed = err
				}
				if s == "" {
					return ref
				}
				return s
			})
		}
		return v
	}
	in = walk(in)
	if failed != nil {
		return nil, failed
	}
	return json.Marshal(in)
}

func (d *Desktop) quote(ref string) (string, error) {
	for _, a := range d.plugins {
		if ref == "kept" {
			if h, ok := a.(plugin.Keeper); ok && h.Kept() != "" {
				return h.Kept(), nil
			}
		} else if q, ok := a.(plugin.Quoter); ok {
			return q.Quote(ref)
		}
	}
	return "", nil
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

// panel is where swoop's own is drawn, in the pixels of the screen.
func (d *Desktop) panel() image.Rectangle {
	w, h := d.in.Size()
	lw, _ := d.in.Units()
	s := float64(w) / float64(max(lw, 1))
	r := image.Rect(w-int(ui.Width*s), 0, w, int(ui.Height*s))
	if d.Low != nil && d.Low() {
		r = r.Add(image.Pt(0, h-r.Dy()))
	}
	return r
}

// ignore marks where swoop's own panel and pointer are drawn, so that they do not pass
// for the screen reacting: the corner of the panel, the glow at the edges, and the way
// the pointer glides.
func (d *Desktop) ignore(x0, y0 int) {
	w, h := d.in.Size()
	k := float64(w) / float64(d.w)
	lw, _ := d.in.Units()
	s := float64(w) / float64(max(lw, 1))
	g := int(glow * s)
	d.eye.Ignore = append(d.eye.Ignore[:0], d.panel(),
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
	d.mu.Lock()
	d.targetID = ""
	d.mu.Unlock()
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
		Op, Tool, Text, Name, Path, Query, URL, Command, What, To string
		Line                                                      int
		Fields                                                    []any
	}
	json.Unmarshal(raw, &a)
	what := strings.ReplaceAll(name, "_", " ")
	if op := cmp.Or(a.Op, a.Tool); op != "" {
		what += " " + strings.ReplaceAll(op, "_", " ")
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
