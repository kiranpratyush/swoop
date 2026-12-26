package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
	"swoop/internal/hypr"
	"swoop/internal/input"
	"swoop/internal/loop"
	"swoop/internal/screen"
	"swoop/internal/wl"
)

// ErrTakeover means the person moved the mouse while the agent was thinking.
var ErrTakeover = errors.New("you moved the mouse, so I stopped")

type DesktopConfig struct {
	Output   string // empty: the focused one
	MaxLong  int    // long edge of screenshots
	Quality  int
	Takeover bool
	DryRun   bool
}

// Desktop is the agent's eyes and hands, on one monitor at a time.
type Desktop struct {
	cfg  DesktopConfig
	conn *wl.Conn
	hypr *hypr.Client
	apps []apps.App
	*view

	// OnAction, if set, is told of each action as it starts, and OnPoint of each place
	// the pointer goes, as fractions of the monitor. Neither may block.
	OnAction func(what string)
	OnPoint  func(monitor string, x, y float64, click bool)

	cx, cy int // pointer, in the screenshot

	restX, restY int // compositor cursor when we last looked
	resting      bool

	opening string        // windows as they were before something was launched, until it appears
	seen    *screen.Frame // the screen as last looked at
	since   int           // actions since then
	sight   bool          // something was done since then that only the screen shows
	note    string        // how the focused app last described itself

	mu      sync.Mutex // guards what others read and write while actions run
	views   map[string]*view
	heard   []string
	advice  string
	state   string // see system
	stateAt time.Time
	last    loop.View
	log     []string
	turns   int
	still   int
	viewed  chan struct{}

	consult func(context.Context, string) (string, error)
	script  []Step // what was done for the current request
	spoilt  bool   // part of it failed
}

func OpenDesktop(cfg DesktopConfig, with ...apps.App) (*Desktop, error) {
	conn, err := wl.Connect()
	if err != nil {
		return nil, err
	}
	d := &Desktop{cfg: cfg, conn: conn, hypr: hypr.Connect(), apps: with, views: map[string]*view{}, viewed: make(chan struct{}, 1)}
	name := cfg.Output
	if name == "" {
		name = d.hypr.FocusedOutput()
	}
	v, err := d.open(name)
	if err != nil {
		return nil, err
	}
	d.view = v
	return d, nil
}

func (d *Desktop) Close() { d.Release(); d.conn.Close() }

// Release lets go of every button and key, on every monitor.
func (d *Desktop) Release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, v := range d.views {
		v.in.ReleaseAll()
	}
}

func (d *Desktop) Size() (int, int) { return d.w, d.h }
func (d *Desktop) OutputName() string {
	return d.out.Name
}

// Observation is what the model sees after acting.
type Observation struct {
	JPEG    []byte
	Note    string
	Settle  time.Duration
	Encode  time.Duration
	Changed bool
}

var (
	betweenActions = screen.Settle{Quiet: 30 * time.Millisecond, NoReact: 60 * time.Millisecond, Max: 300 * time.Millisecond}
	afterBatch     = screen.Settle{Quiet: 60 * time.Millisecond, NoReact: 200 * time.Millisecond, Max: 900 * time.Millisecond}
)

// Observe reports what there is to see, first letting things settle if something was
// done. An app that can describe itself is not photographed unless look is set.
func (d *Desktop) Observe(ctx context.Context, acted, look bool) (*Observation, error) {
	t0 := time.Now()
	o := &Observation{}
	opened := d.opening != ""
	if acted {
		d.awaitOpened(ctx)
	}
	private := ""
	if acted && d.sight && !opened { // the app has not heard of a click or a key press yet
		d.cap.WaitSettled(ctx, betweenActions, nil)
	}
	app, words := d.describe(ctx)
	if app != nil && app.Private() {
		private = "\n(No screenshot: a password or similar is readable on screen.)"
	}
	if words != "" && (!look || private != "") {
		o.Settle = time.Since(t0)
		o.Changed = words != d.note
		o.Note = words + private + "\n\n" + d.scene()
		d.note, d.seen, d.since, d.sight, d.resting = words, nil, 0, false, false
		d.finish(o, acted)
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
		if f, o.Changed, err = d.cap.WaitSettled(ctx, afterBatch, base); err == nil && d.seen != nil {
			o.Changed = o.Changed || screen.Diff(d.seen, f, d.cap.Ignore...) > 0
		}
	} else {
		f, err = d.cap.Grab(ctx)
	}
	if err != nil {
		return nil, err
	}
	o.Settle = time.Since(t0)
	d.seen, d.since, d.sight, d.note = f.Clone(), 0, false, words
	t1 := time.Now()
	o.JPEG, err = screen.Encode(f, image.Rect(0, 0, f.W, f.H), d.w, d.h, d.cfg.Quality)
	o.Encode = time.Since(t1)
	o.Note = d.scene()
	if words != "" {
		o.Note = words + "\n\n" + o.Note
	}
	d.restX, d.restY, d.resting = d.hypr.Cursor()
	d.finish(o, acted)
	return o, err
}

func (d *Desktop) finish(o *Observation, acted bool) {
	if advice := d.viewedAs(o, acted); advice != "" {
		o.Note = "Planner: " + advice + "\n\n" + o.Note
	}
}

// Focused is the window with focus, or nothing where the compositor cannot say.
func (d *Desktop) Focused() apps.Window {
	if c := os.Getenv("SWOOP_FOCUS"); c != "" && d.hypr == nil { // for tests: other compositors do not say
		return apps.Window{Class: c}
	}
	ws, err := d.hypr.Windows()
	if err != nil || len(ws) == 0 || ws[0].Focus != 0 {
		return apps.Window{}
	}
	return apps.Window{Class: ws[0].Class, Title: ws[0].Title}
}

func (d *Desktop) describe(ctx context.Context) (apps.App, string) {
	w := d.Focused()
	if d.hypr != nil && w == (apps.Window{}) {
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
	d.describe(ctx)
	var out []string
	for _, a := range d.apps {
		out = append(out, a.Words()...)
	}
	return out
}

// awaitOpened gives a launched app a moment to show up. Apps take far longer to react
// than a click does, and a screenshot from before that reads as a failed launch.
func (d *Desktop) awaitOpened(ctx context.Context) {
	before := d.opening
	d.opening = ""
	if before == "" {
		return
	}
	for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(15 * time.Millisecond) {
		if d.windows() != before {
			// The window exists before its contents do.
			d.cap.WaitSettled(ctx, screen.Settle{Quiet: 150 * time.Millisecond, NoReact: 300 * time.Millisecond, Max: 1200 * time.Millisecond}, nil)
			return
		}
	}
}

// Look sees what there is to see now, without touching what Observe tracks.
func (d *Desktop) Look(ctx context.Context) (loop.View, error) {
	app, words := d.describe(ctx)
	if words != "" {
		return loop.View{Note: words + "\n\n" + d.scene()}, nil
	}
	if app != nil && app.Private() {
		return loop.View{}, errors.New("a password is readable on screen")
	}
	f, err := d.cap.Grab(ctx)
	if err != nil {
		return loop.View{}, err
	}
	jpeg, err := screen.Encode(f, image.Rect(0, 0, f.W, f.H), d.w, d.h, d.cfg.Quality)
	return loop.View{JPEG: jpeg, Note: d.scene()}, err
}

// windows describes what is open and where, in screenshot coordinates. Without it the
// model cannot tell a window it can already see from one it still has to bring up.
func (d *Desktop) windows() string {
	ws, err := d.hypr.Windows()
	if err != nil || len(ws) == 0 {
		return ""
	}
	mons, _ := d.hypr.Monitors()
	covered := map[int]bool{} // workspaces where one window fills the screen
	for _, w := range ws {
		if w.Fullscreen != 0 {
			covered[w.Workspace.ID] = true
		}
	}
	var b strings.Builder
	for _, m := range mons {
		if len(mons) < 2 {
			break
		}
		fmt.Fprintf(&b, "Monitor %s", m.Name)
		if strings.HasPrefix(m.Name, "eDP") {
			b.WriteString(" (built-in laptop screen)")
		}
		fmt.Fprintf(&b, " at x=%d y=%d, workspace %s", m.X, m.Y, m.Active.Name)
		if m.Name == d.out.Name {
			b.WriteString(", shown in the screenshot")
		}
		b.WriteString("\n")
	}
	b.WriteString("Windows, most recently focused first, with their place in the screenshot:")
	for i, w := range ws {
		if i == 12 {
			fmt.Fprintf(&b, "\n(%d more)", len(ws)-i)
			break
		}
		title := []rune(w.Title)
		if len(title) > 70 {
			title = append(title[:70], '…')
		}
		class := w.Class
		if n := known(class); webApp.MatchString(class) && len(n) > 0 {
			class = strings.Join(n, " ") + " web app"
		}
		fmt.Fprintf(&b, "\n%s %s %s %q", w.Address, class, d.place(w, mons, covered[w.Workspace.ID]), string(title))
	}
	return b.String()
}

func (d *Desktop) place(w hypr.Window, mons []hypr.Monitor, covered bool) string {
	for _, m := range mons {
		if m.ID != w.Monitor {
			continue
		}
		switch {
		case w.Workspace.Name == minimised:
			return "[minimised; focus_window brings it back]"
		case m.Active.ID != w.Workspace.ID:
			return "[not visible: on workspace " + w.Workspace.Name + " of monitor " + m.Name + "]"
		case covered && w.Fullscreen == 0:
			return "[hidden behind a full-screen window on monitor " + m.Name + "]"
		}
		if m.Name != d.out.Name {
			return "[on monitor " + m.Name + ", outside the screenshot]"
		}
		if m.Scale <= 0 || m.Width == 0 {
			break
		}
		k := float64(d.w) * m.Scale / float64(m.Width)
		at := func(v, origin int) int { return int(float64(v-origin) * k) }
		s := fmt.Sprintf("[visible %d,%d-%d,%d]", at(w.At[0], m.X), at(w.At[1], m.Y), at(w.At[0]+w.Size[0], m.X), at(w.At[1]+w.Size[1], m.Y))
		if w.Focus == 0 {
			s += " FOCUSED"
		}
		return s
	}
	return "workspace=" + w.Workspace.Name
}

func (d *Desktop) focus(id string) (Result, error) {
	ws, _ := d.hypr.Windows()
	if len(ws) > 0 && ws[0].Address == id && ws[0].Focus == 0 {
		return Result{Text: "That window already had focus."}, nil
	}
	for _, w := range ws {
		if w.Address != id || w.Workspace.Name != minimised {
			continue
		}
		to := from(w)
		if to == "" { // nobody noted where it came from: here, then
			for _, m := range d.monitors() {
				if m.Focused {
					to = strconv.Itoa(m.Active.ID)
				}
			}
		}
		if err := d.hypr.Lua(fmt.Sprintf(`hl.dsp.window.move({ workspace = "%s", follow = false, window = "address:%s" })`, to, w.Address)); err != nil {
			return Result{}, err
		}
	}
	err := d.hypr.Focus(id)
	d.followFocus() // it may be on another monitor
	return Result{Text: "OK"}, err
}

func (d *Desktop) settleBetween(ctx context.Context) {
	d.awaitOpened(ctx)
	d.cap.WaitSettled(ctx, betweenActions, nil)
}

// CheckTakeover reports whether the pointer moved since the last observation.
func (d *Desktop) CheckTakeover() error {
	if !d.cfg.Takeover || !d.resting {
		return nil
	}
	x, y, ok := d.hypr.Cursor()
	if ok && (max(x-d.restX, d.restX-x) > 25 || max(y-d.restY, d.restY-y) > 25) {
		return ErrTakeover
	}
	return nil
}

type args struct {
	Coordinate []int   `json:"coordinate"`
	Start      []int   `json:"start_coordinate"`
	Region     []int   `json:"region"`
	Text       string  `json:"text"`
	Direction  string  `json:"scroll_direction"`
	Amount     int     `json:"scroll_amount"`
	Duration   float64 `json:"duration"`
	Repeat     int     `json:"repeat"`
	ID         string  `json:"id"`
	URL        string  `json:"url"`
	Name       string  `json:"name"`
	Op         string  `json:"op"`
	To         string  `json:"to"`
	Command    string  `json:"command"`
}

// Result is one action's outcome. Image is set only for zoom.
type Result struct {
	Text  string
	Image []byte
}

// touches lists actions that later actions in a batch may depend on visually.
var touches = map[string]bool{
	"left_click": true, "right_click": true, "middle_click": true, "double_click": true, "triple_click": true,
	"left_click_drag": true, "left_mouse_up": true, "key": true, "hold_key": true, "launch_app": true, "open_url": true, "focus_window": true,
	"window": true, "workspace": true, "monitor": true, "omarchy": true, "media": true,
}

func (d *Desktop) point(p []int) error {
	if p == nil {
		return nil
	}
	if len(p) != 2 || p[0] < 0 || p[1] < 0 || p[0] >= d.w || p[1] >= d.h {
		return fmt.Errorf("coordinate %v is outside the %dx%d screenshot", p, d.w, d.h)
	}
	x0, y0 := d.cx, d.cy
	d.cx, d.cy = p[0], p[1]
	if d.OnPoint != nil {
		d.ignore(x0, y0)
		d.OnPoint(d.out.Name, float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), false)
	}
	return d.in.Move(d.cx, d.cy, d.w, d.h)
}

var clicks = map[string]struct {
	btn uint32
	n   int
}{
	"left_click": {input.Left, 1}, "right_click": {input.Right, 1}, "middle_click": {input.Middle, 1},
	"double_click": {input.Left, 2}, "triple_click": {input.Left, 3},
}

// Do runs one action.
func (d *Desktop) Do(ctx context.Context, name string, raw json.RawMessage) (Result, error) {
	var a args
	if err := json.Unmarshal(raw, &a); err != nil {
		return Result{}, fmt.Errorf("invalid input: %w", err)
	}
	ok := Result{Text: "OK"}
	d.since++
	if d.OnAction != nil {
		d.OnAction(summary(name, raw))
	}
	for _, app := range d.apps {
		if app.Name() != name {
			continue
		}
		if d.cfg.DryRun {
			return Result{Text: "OK (dry run, not performed)"}, nil
		}
		text, err := app.Do(ctx, raw)
		if text == "" {
			text = "OK"
		}
		return Result{Text: text}, err
	}
	d.sight = d.sight || name != "ask_planner"
	if d.cfg.DryRun && name != "zoom" && name != "cursor_position" {
		return Result{Text: "OK (dry run, not performed)"}, nil
	}
	if c, is := clicks[name]; is {
		mods, err := input.ParseMods(a.Text)
		if err != nil {
			return Result{}, err
		}
		if err := d.point(a.Coordinate); err != nil {
			return Result{}, err
		}
		if d.OnPoint != nil {
			d.OnPoint(d.out.Name, float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), true)
		}
		return ok, d.in.Click(c.btn, c.n, mods)
	}
	switch name {
	case "ask_planner":
		d.mu.Lock()
		ask := d.consult
		d.mu.Unlock()
		if ask == nil {
			return Result{}, errors.New("no planner is available; use your own judgement")
		}
		s, err := ask(ctx, a.Text)
		return Result{Text: s}, err
	case "screenshot":
		return ok, nil // the caller attaches the image
	case "mouse_move":
		return ok, d.point(a.Coordinate)
	case "left_mouse_down":
		return ok, d.in.Button(input.Left, true)
	case "left_mouse_up":
		return ok, d.in.Button(input.Left, false)
	case "left_click_drag":
		return ok, d.drag(a)
	case "cursor_position":
		return Result{Text: fmt.Sprintf("%d,%d", d.cx, d.cy)}, nil
	case "scroll":
		mods, err := input.ParseMods(a.Text)
		if err != nil {
			return Result{}, err
		}
		if err := d.point(a.Coordinate); err != nil {
			return Result{}, err
		}
		n := min(max(a.Amount, 0), 100)
		switch a.Direction {
		case "up", "left":
			n = -n
		case "down", "right":
		default:
			return Result{}, fmt.Errorf("unknown scroll_direction %q", a.Direction)
		}
		return ok, d.in.Scroll(n, a.Direction == "left" || a.Direction == "right", mods)
	case "type":
		return ok, d.in.Type(ctx, a.Text)
	case "key", "hold_key":
		c, err := input.ParseCombo(a.Text)
		if err != nil {
			return Result{}, err
		}
		hold := time.Duration(0)
		if name == "hold_key" {
			hold = seconds(a.Duration)
		}
		for range min(max(a.Repeat, 1), 100) {
			if err := d.in.Press(ctx, c, hold); err != nil {
				return Result{}, err
			}
		}
		return ok, ctx.Err()
	case "wait":
		// A wait is a guess at how long something takes. Watching the screen instead ends
		// it as soon as things have settled; the guess only limits how long to watch.
		if t := seconds(a.Duration); t <= 5*time.Second {
			d.cap.WaitSettled(ctx, screen.Settle{Quiet: 250 * time.Millisecond, NoReact: 700 * time.Millisecond, Max: t}, nil)
		} else {
			select {
			case <-ctx.Done():
			case <-time.After(t):
			}
		}
		return ok, ctx.Err()
	case "zoom":
		return d.zoom(ctx, a.Region)
	case "focus_window":
		return d.focus(a.ID)
	case "window":
		return d.window(ctx, a)
	case "workspace":
		return ok, d.workspace(a.To)
	case "monitor":
		return ok, d.lookAt(a.To)
	case "media":
		return d.media(ctx, a.Op)
	case "omarchy":
		defer d.stale()
		return d.omarchy(ctx, a.Command)
	case "launch_app":
		d.opening = d.windows()
		return ok, launch(a.Name)
	case "open_url":
		d.opening = d.windows()
		return ok, openURL(a.URL)
	}
	return Result{}, fmt.Errorf("unsupported action %q", name)
}

func seconds(s float64) time.Duration {
	return time.Duration(min(max(s, 0), 60) * float64(time.Second))
}

func (d *Desktop) drag(a args) error {
	if len(a.Start) != 2 || len(a.Coordinate) != 2 {
		return errors.New("left_click_drag needs start_coordinate and coordinate")
	}
	if err := d.point(a.Start); err != nil {
		return err
	}
	x0, y0 := d.cx, d.cy
	d.in.Button(input.Left, true)
	defer d.in.Button(input.Left, false)
	// Toolkits only start a drag after seeing motion, so move in steps.
	const steps = 12
	for i := 1; i <= steps; i++ {
		time.Sleep(8 * time.Millisecond)
		p := []int{x0 + (a.Coordinate[0]-x0)*i/steps, y0 + (a.Coordinate[1]-y0)*i/steps}
		if err := d.point(p); err != nil {
			return err
		}
	}
	time.Sleep(16 * time.Millisecond)
	return nil
}

func (d *Desktop) zoom(ctx context.Context, r []int) (Result, error) {
	if len(r) != 4 {
		return Result{}, errors.New("zoom needs region [x0, y0, x1, y1]")
	}
	f, err := d.cap.Grab(ctx)
	if err != nil {
		return Result{}, err
	}
	rect := image.Rect(r[0]*f.W/d.w, r[1]*f.H/d.h, r[2]*f.W/d.w, r[3]*f.H/d.h).Intersect(image.Rect(0, 0, f.W, f.H))
	if rect.Dx() < 4 || rect.Dy() < 4 {
		return Result{}, fmt.Errorf("zoom region %v is empty", r)
	}
	w, h := screen.FitSize(rect.Dx(), rect.Dy(), d.cfg.MaxLong)
	img, err := screen.Encode(f, rect, w, h, 85)
	return Result{Text: "OK", Image: img}, err
}

// ownCorners is how many of the areas that ignore marks are fixed: the panel and the edges.
const ownCorners = 5

// ignore marks where swoop's own panel and pointer are drawn, so that they do not pass
// for the screen reacting: the corner of the panel, the glow at the edges, and the way
// the pointer glides.
func (d *Desktop) ignore(x0, y0 int) {
	k := float64(d.out.W) / float64(d.w)
	lw, _ := d.out.LogicalSize()
	s := float64(d.out.W) / float64(max(lw, 1))
	d.cap.Ignore = append(d.cap.Ignore[:0], image.Rect(d.out.W-int(440*s), 0, d.out.W, int(210*s)))
	g := int(20 * s)
	d.cap.Ignore = append(d.cap.Ignore, image.Rect(0, 0, d.out.W, g), image.Rect(0, d.out.H-g, d.out.W, d.out.H), image.Rect(0, 0, g, d.out.H), image.Rect(d.out.W-g, 0, d.out.W, d.out.H))
	if x0 == d.cx && y0 == d.cy {
		return
	}
	const steps = 12
	for i := 0; i <= steps; i++ {
		x, y := float64(x0)+float64(d.cx-x0)*float64(i)/steps, float64(y0)+float64(d.cy-y0)*float64(i)/steps
		r := int(40 * s)
		p := image.Pt(int(x*k), int(y*k))
		d.cap.Ignore = append(d.cap.Ignore, image.Rect(p.X-r, p.Y-r, p.X+r, p.Y+r))
	}
}

// Home remembers where the user's pointer is; the function it returns puts it back once
// swoop is done, unless they moved it meanwhile or it would land on another window and
// take the focus with it.
func (d *Desktop) Home() func() {
	x, y, ok := d.hypr.Cursor()
	return func() {
		nx, ny, _ := d.hypr.Cursor()
		if !ok || (nx == x && ny == y) || !d.resting || d.CheckTakeover() != nil {
			return
		}
		ws, _ := d.hypr.Windows()
		if len(ws) == 0 || ws[0].Focus != 0 || !image.Pt(x, y).In(image.Rect(ws[0].At[0], ws[0].At[1], ws[0].At[0]+ws[0].Size[0], ws[0].At[1]+ws[0].Size[1])) {
			return
		}
		d.hypr.Lua(fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", x, y))
	}
}

// summary is an action in a few words, for the user.
func summary(name string, raw json.RawMessage) string {
	var a struct {
		Op, Text, Name, Path, Query, URL, Command, To string
		Line                                          int
		Fields                                        []any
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
	for _, s := range []string{a.Name, a.Path, a.Query, a.Command, a.URL, a.To, a.Text} {
		if s != "" {
			return what + ": " + clip(strings.Join(strings.Fields(s), " "), 60)
		}
	}
	return what
}
