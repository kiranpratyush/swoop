package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
	"swoop/internal/keys"
	"swoop/internal/platform"
)

// Sharing is how swoop and the user work at the same time, each on a monitor of their own.
// There is but one pointer and one keyboard focus, so they take turns: swoop acts when the
// user has paused, and gives both back when it is through, which is before it thinks.
type sharing struct {
	on   string // swoop's own monitor; empty: it works where the user is
	here bool   // but not for this one action, which the user wants done where they are
	in   *platform.Hands

	mu    sync.Mutex
	held  bool      // swoop has pointer and focus
	turn  int       // counts how often it took them
	ours  time.Time // when swoop last did something with them
	put   [2]int    // where it left the pointer
	user  time.Time // when the user last did something
	home  home
	win   string // the window swoop works in
	since time.Time
	known map[string]bool // the windows there were before it launched something, at since
}

// home is what is given back.
type home struct {
	x, y    int
	ok      bool
	window  string
	monitor string
}

const (
	pausing  = time.Second            // without input from the user before swoop takes its turn
	reading  = 10 * time.Second       // after which they are not typing, and may as well be waited for
	ownInput = 250 * time.Millisecond // how late swoop's own input may be reported
	appears  = 8 * time.Second        // within which a window belongs to what swoop launched
	bitOff   = 24                     // characters typed before looking whether they arrived, and the user is back
)

var tooBusy = 45 * time.Second // variable for tests

// ErrBusy means that the user did not pause for long enough.
var ErrBusy = errors.New("the user is busy with mouse and keyboard, which you share, so this was not done. Try again, or reply ONGOING 20 to wait for them")

var errNoWindow = errors.New("there is no window on your screen that could take the keyboard, so nothing was typed: it would have gone to the user's. Open what you need first, with launch_app or open_url")

var errTheirs = errors.New(`that is on the user's screen, where they are working. Open what you need on your own screen. Only if the request is about that very window, bring it over with window (op: to_monitor, to: your screen, id)`)

// Sharable lists the monitors to choose from, if swoop can work beside the user here: that
// takes two of them, and a system that says when the user is at work.
func (d *Desktop) Sharable() []platform.Monitor {
	ms := d.sys.Monitors()
	if _, ok := d.sys.Idle(); !ok || len(ms) < 2 {
		return nil
	}
	return ms
}

// Share gives swoop a monitor of its own; an empty name ends that. Not while it works.
func (d *Desktop) Share(name string) error {
	d.giveBack()
	if name != "" {
		if err := d.watch(name); err != nil {
			return err
		}
	}
	d.co.mu.Lock()
	d.co.on, d.co.in, d.co.win, d.co.known = name, d.in, "", nil
	d.co.mu.Unlock()
	return nil
}

// Shares names swoop's own monitor, if it has one.
func (d *Desktop) Shares() string { return d.co.on }

func (d *Desktop) apart() bool { return d.co.on != "" && !d.co.here }

// showing reports whether a window can be seen on a monitor.
func showing(w platform.Window, ms []platform.Monitor, on string) bool {
	if w.Monitor != on || w.Minimized {
		return false
	}
	i := slices.IndexFunc(ms, func(m platform.Monitor) bool { return m.Name == on })
	return i < 0 || ms[i].Workspace == w.Workspace
}

// own finds swoop's window: the one with focus if that is on its monitor, or else the one
// it worked in last.
func (d *Desktop) own(ws []platform.Window) int {
	ms := d.sys.Monitors()
	first := -1
	for i, w := range ws {
		switch {
		case !showing(w, ms, d.co.on):
		case w.Focused:
			return i
		case first < 0 || w.ID == d.co.win:
			first = i
		}
	}
	return first
}

// wins lists the windows as they are for swoop: when it works apart, the one that it works
// in counts as focused, whichever the user is in.
func (d *Desktop) wins() ([]platform.Window, error) {
	ws, err := d.sys.Windows()
	if err != nil || !d.apart() || d.in.Name() != d.co.on {
		return ws, err
	}
	d.co.mu.Lock()
	n := d.own(ws)
	d.co.mu.Unlock()
	out := make([]platform.Window, 0, len(ws))
	if n >= 0 {
		out = append(out, ws[n])
		out[0].Focused = true
	}
	for i, w := range ws {
		if i != n {
			w.Focused = false
			out = append(out, w)
		}
	}
	return out, nil
}

// at is the window that swoop has before it.
func (d *Desktop) at() apps.Window {
	if !d.apart() {
		return d.Focused()
	}
	if ws, _ := d.wins(); len(ws) > 0 && ws[0].Focused {
		return apps.Window{Class: ws[0].Class, Title: ws[0].Title}
	}
	return apps.Window{}
}

// stirred reports whether the user did something since swoop last did.
func (d *Desktop) stirred() bool {
	did := false
	if idle, ok := d.sys.Idle(); ok {
		if t := time.Now().Add(-idle); t.After(d.co.ours.Add(ownInput)) {
			d.co.user, did = t, true
		}
	}
	if x, y, ok := d.sys.Cursor(); ok && d.co.held && (max(x-d.co.put[0], d.co.put[0]-x) > 25 || max(y-d.co.put[1], d.co.put[1]-y) > 25) {
		d.co.user, did = time.Now(), true
	}
	return did
}

// mark notes that what happened up to now was swoop's doing.
func (d *Desktop) mark() {
	d.co.ours = time.Now()
	d.co.put[0], d.co.put[1], _ = d.sys.Cursor()
}

func (d *Desktop) acted() {
	d.co.mu.Lock()
	defer d.co.mu.Unlock()
	if d.co.held {
		d.mark()
	}
}

// take waits for its turn and takes pointer and focus. If it is to write, it must have the
// focus for certain: else the words end up with the user.
func (d *Desktop) take(ctx context.Context, writes bool) error {
	d.co.mu.Lock()
	defer d.co.mu.Unlock()
	d.co.turn++
	if d.co.held && d.stirred() {
		d.back()
	}
	if !d.co.held {
		told, began := false, time.Now()
		for d.stirred(); time.Since(d.co.user) < pausing; d.stirred() {
			d.co.mu.Unlock()
			if !told && time.Since(began) > 300*time.Millisecond && d.OnAction != nil {
				told = true
				d.OnAction("waiting for you to pause")
			}
			var err error
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(50 * time.Millisecond):
				if time.Since(began) > tooBusy {
					err = ErrBusy
				}
			}
			d.co.mu.Lock()
			if err != nil {
				return err
			}
		}
		h := home{}
		h.x, h.y, h.ok = d.sys.Cursor()
		for _, m := range d.sys.Monitors() {
			if m.Focused {
				h.monitor = m.Name
			}
		}
		ws, _ := d.sys.Windows()
		for _, w := range ws {
			if w.Focused {
				h.window = w.ID
			}
		}
		d.co.home, d.co.held = h, true
	}
	ws, _ := d.sys.Windows()
	if n := d.own(ws); n < 0 {
		// An empty one, which not every system can focus.
		if err := d.sys.FocusMonitor(d.co.on); err != nil && writes {
			d.back()
			return errNoWindow
		}
	} else if !ws[n].Focused {
		if err := d.sys.Focus(ws[n].ID); err != nil {
			d.back()
			return err
		}
	}
	d.mark()
	return nil
}

// giveBack ends swoop's turn.
func (d *Desktop) giveBack() {
	d.co.mu.Lock()
	defer d.co.mu.Unlock()
	d.back()
}

func (d *Desktop) back() {
	if !d.co.held {
		return
	}
	d.co.in.ReleaseAll()
	moved := d.stirred() // then the pointer is where they want it
	d.co.held = false
	ws, _ := d.sys.Windows()
	theirs, open := false, false
	for _, w := range ws {
		if w.Focused {
			if theirs = w.Monitor != d.co.on; !theirs {
				d.co.win = w.ID
			}
		}
		open = open || w.ID == d.co.home.window && !w.Minimized
	}
	switch h := d.co.home; {
	case theirs && d.known(ws, d.co.home): // they have moved on by themselves, or never lost it
	case open:
		d.sys.Focus(h.window)
	case h.monitor != "" && h.monitor != d.co.on:
		d.sys.FocusMonitor(h.monitor)
	}
	if h := d.co.home; h.ok && !moved {
		d.sys.MoveCursor(h.x, h.y)
	}
	d.mark()
}

// known reports whether the focused window is one that the user chose: not one that just
// came up because swoop launched something.
func (d *Desktop) known(ws []platform.Window, h home) bool {
	for _, w := range ws {
		if w.Focused {
			return w.ID == h.window || d.co.known == nil || time.Since(d.co.since) > appears
		}
	}
	return false
}

// lend ends swoop's turn for as long as it thinks. Focus that comes and goes closes menus,
// so if the user was only reading, it stays until they stir.
func (d *Desktop) lend() {
	d.co.mu.Lock()
	defer d.co.mu.Unlock()
	if !d.co.held {
		return
	}
	if d.stirred() || time.Since(d.co.user) < reading {
		d.back()
		return
	}
	turn := d.co.turn
	go func() {
		for {
			time.Sleep(40 * time.Millisecond)
			d.co.mu.Lock()
			over := !d.co.held || d.co.turn != turn
			if !over && d.stirred() {
				d.back()
				over = true
			}
			d.co.mu.Unlock()
			if over {
				return
			}
		}
	}()
}

// expect notes which windows there are before something is launched.
func (d *Desktop) expect() {
	if !d.apart() {
		return
	}
	known := map[string]bool{}
	ws, _ := d.sys.Windows()
	for _, w := range ws {
		known[w.ID] = true
	}
	d.co.mu.Lock()
	d.co.known, d.co.since = known, time.Now()
	d.co.mu.Unlock()
}

// claim brings windows that swoop opened to its own monitor, and reports whether it has any.
func (d *Desktop) claim(ctx context.Context) bool {
	if !d.apart() {
		return false
	}
	d.co.mu.Lock()
	defer d.co.mu.Unlock()
	if d.co.known == nil || time.Since(d.co.since) > appears {
		return false
	}
	any := false
	ws, _ := d.sys.Windows()
	for _, w := range ws {
		if d.co.known[w.ID] || w.Minimized {
			continue
		}
		if w.Monitor != d.co.on && d.sys.Arrange(ctx, w, platform.ToMonitor, d.co.on) != nil {
			continue // it may not be ready to be moved
		}
		any = true
		d.co.known[w.ID], d.co.win = true, w.ID
		if d.co.held {
			d.mark()
		}
	}
	return any
}

// browse sees to it that an address opens on swoop's monitor: browsers open it in the
// window used last, which may be the user's.
func (d *Desktop) browse(ctx context.Context) error {
	if !d.apart() {
		return nil
	}
	ws, _ := d.sys.Windows()
	ms := d.sys.Monitors()
	class := ""
	usual := bare(d.sys.Browser()) // another one on swoop's monitor would not get the address
	for _, w := range ws {
		if n := known(w.Class); !webApp.MatchString(w.Class) && slices.Contains(n, "browser") && (usual == "" || strings.Contains(usual, n[0])) {
			if showing(w, ms, d.co.on) {
				return d.sys.Focus(w.ID)
			}
			if class == "" {
				class = n[0]
			}
		}
	}
	if class == "" {
		return nil // the first window, which is new
	}
	for _, p := range d.sys.Programs() {
		if bare(p.ID) != class && bare(p.Name) != class {
			continue
		}
		if err := d.sys.Launch(p.ID); err != nil {
			return err
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.claim(ctx) {
				return nil
			}
		}
		break
	}
	return errors.New("the only browser window is the user's, and no other would open on your screen. Open one there first, with launch_app")
}

// worthPasting is how long a line must be to be pasted: typing it would take over a second.
const worthPasting = 60

// line is how much there is before the next Return or Tab. Those are always pressed as keys,
// since they may send a message or go on to the next field.
func line(r []rune) int {
	if n := slices.IndexFunc(r, func(c rune) bool { return c < ' ' }); n >= 0 {
		return n
	}
	return len(r)
}

// paste puts in text by way of the clipboard, which the user then gets back. It does not
// where they may be using it themselves, in terminals, where ctrl+v is something else, and in
// programs where nothing came of it before.
func (d *Desktop) paste(ctx context.Context, text string) (did, showed bool, err error) {
	l, can := d.in.Display.(platform.Lender)
	if !can || d.apart() {
		return false, false, nil
	}
	w, ok := d.focusedWindow()
	if !ok || d.noPaste[w.Class] || d.shell(w) {
		return false, false, nil
	}
	before, err := d.eye.Grab(ctx)
	if err != nil {
		return false, false, nil // it could not be seen to arrive
	}
	before = before.Clone()
	giveBack, ok := l.Lend(text)
	if !ok {
		return false, false, nil
	}
	defer giveBack()
	if err := d.in.Press(ctx, keys.Combo{Mods: keys.Ctrl, Code: codes("v")[0]}, 0); err != nil {
		return true, false, err
	}
	// The program reads the clipboard when it gets to it, so it has to show the text first.
	if _, showed, err = d.eye.WaitSettled(ctx, pasted, before); err == nil && !showed {
		if d.noPaste == nil {
			d.noPaste = map[string]bool{}
		}
		d.noPaste[w.Class] = true
	}
	return true, showed, err
}

// typeOut types in pieces and lets the program catch up after each. A program that is still
// busy opening a field loses the first characters or takes them for shortcuts, and one that
// lags has the next click arrive before the text. When the keyboard is shared, no more than a
// piece can go astray either when the user comes back. seen is whether anything showed.
func (d *Desktop) typeOut(ctx context.Context, text string) (seen bool, err error) {
	d.ignore(d.cx, d.cy) // a field opens, and text shows, just where the pointer is
	if time.Since(d.touched) < time.Second {
		d.eye.WaitSettled(ctx, fieldOpens, nil)
	}
	for r := []rune(text); len(r) > 0; {
		if n := line(r); n >= worthPasting {
			if did, showed, err := d.paste(ctx, string(r[:n])); err != nil {
				return seen, err
			} else if did {
				seen, r = seen || showed, r[n:]
				continue
			}
		}
		n := min(bitOff, len(r))
		before, err := d.eye.Grab(ctx)
		if err == nil {
			before = before.Clone()
		} else {
			before = nil // it can type without seeing
		}
		if err := d.in.Type(ctx, string(r[:n])); err != nil {
			return seen, err
		}
		if d.apart() {
			d.acted()
		}
		if _, did, err := d.eye.WaitSettled(ctx, catchUp, before); did || err != nil {
			seen = true
		}
		if r = r[n:]; len(r) > 0 && d.apart() {
			if err := d.take(ctx, true); err != nil {
				return seen, err
			}
		}
	}
	return seen || text == "", ctx.Err()
}

// Here does one action where the user is, though swoop may have a monitor of its own: for
// commands like "scroll down", which are about what they have before them.
func (d *Desktop) Here(ctx context.Context, name string, raw []byte) error {
	d.co.here = true
	defer func() { d.co.here = false }()
	_, err := d.Do(ByUser(ctx), name, raw)
	return err
}

// Yield ends an action that no model follows up.
func (d *Desktop) Yield(ctx context.Context) {
	if d.co.on != "" {
		d.awaitOpened(ctx)
		d.claim(ctx)
		d.giveBack()
	}
}
