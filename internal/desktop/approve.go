package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"runtime"
	"slices"
	"time"

	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/tool"
)

type whose int

const (
	theirs whose = iota + 1
	replay
)

type whoseKey struct{}

// ByUser marks an action as the user's own words carried out as they are, such as "press
// enter". There is no model in between, so there is nothing to approve.
func ByUser(ctx context.Context) context.Context { return context.WithValue(ctx, whoseKey{}, theirs) }

// Replay marks an action as one that a model once chose, done again without it. If it needs
// approval, it fails, and the model is asked again.
func Replay(ctx context.Context) context.Context { return context.WithValue(ctx, whoseKey{}, replay) }

func own(ctx context.Context) bool { return ctx.Value(whoseKey{}) == theirs }

// approve asks the user, if this call of a tool is one that needs it, and sees to it that
// what they agreed to then happens in the same window: on the way to the button, the mouse
// may have moved the focus.
func (d *Desktop) approve(ctx context.Context, is tool.Traits, raw json.RawMessage) error {
	if !is.Exact { // the user is shown what it will be
		var err error
		if raw, err = d.expand(raw); err != nil {
			return err
		}
	}
	r, err := is.Ask(raw)
	if err != nil || r == nil {
		return err
	}
	if d.Gate.Passes(*r) {
		return nil
	}
	if ctx.Value(whoseKey{}) == replay {
		return errors.New("this needs the user's approval")
	}
	before, known := d.focusedWindow()
	d.mu.Lock()
	for _, v := range d.views {
		v.in.ReleaseAll()
	}
	d.mu.Unlock()
	d.resting = false // they need the mouse to answer, and do not take over with it
	began := time.Now()
	err = d.Gate.Ask(ctx, *r)
	d.allowed.Add(int64(time.Since(began)))
	if err != nil {
		return err
	}
	d.resting = false
	if !known {
		return nil
	}
	if now, ok := d.focusedWindow(); !d.apart() && (!ok || now.ID != before.ID) {
		if err := d.sys.Focus(before.ID); err != nil && is.Hands {
			return err
		}
	}
	if now, ok := d.focusedWindow(); is.Writes && (!ok || now.ID != before.ID) {
		return errors.New("the window this was meant for is no longer the one in front, so it was not done")
	}
	return nil
}

// Asked is how long the user has taken so far to allow what needs it, or to refuse.
func (d *Desktop) Asked() time.Duration { return time.Duration(d.allowed.Load()) }

// focusedWindow is the one that swoop's keys go to.
func (d *Desktop) focusedWindow() (platform.Window, bool) {
	ws, err := d.wins()
	if err != nil {
		return platform.Window{}, false
	}
	i := slices.IndexFunc(ws, func(w platform.Window) bool { return w.Focused })
	if i < 0 {
		return platform.Window{}, false
	}
	return ws[i], true
}

// shell says whether typing into a window may reach a shell. Only a yes is remembered: a
// no may be out of date as soon as the next key opens a terminal.
func (d *Desktop) shell(w platform.Window) bool {
	if slices.Contains(known(w.Class), "terminal") {
		return true
	}
	if w.PID > 0 {
		d.mu.Lock()
		if d.shellPID == w.PID && time.Since(d.shellAt) < 500*time.Millisecond {
			d.mu.Unlock()
			return true
		}
		d.mu.Unlock()
	}
	ok := d.sys.Shell(w)
	if ok && w.PID > 0 {
		d.mu.Lock()
		d.shellPID, d.shellAt = w.PID, time.Now()
		d.mu.Unlock()
	}
	return ok
}

// Keys that only move about or take something back, in any shell.
var harmlessKeys = codes("up", "down", "left", "right", "home", "end", "pageup", "pagedown", "escape", "backspace")

func codes(names ...string) (out []uint32) {
	for _, n := range names {
		if c, err := keys.ParseCombo(n); err == nil {
			out = append(out, c.Code)
		}
	}
	return out
}

// askTyping, askKeys and askMouse want approval for what a shell could carry out. A command
// has a tool of its own; this is so that it cannot be got around.
func (d *Desktop) askTyping(raw json.RawMessage) (*tool.Request, error) {
	var a struct{ Text string }
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	w, ok := d.focusedWindow()
	if !ok || !d.shell(w) {
		return nil, nil
	}
	return &tool.Request{Title: "Type into a program with a terminal", Text: a.Text, Place: clip(w.Title, 60)}, nil
}

func (d *Desktop) askKeys(raw json.RawMessage) (*tool.Request, error) {
	var a struct {
		Text   string
		Repeat int
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	c, err := keys.ParseCombo(a.Text)
	if err != nil {
		return nil, err
	}
	press := "Press " + keys.Label(a.Text)
	if a.Repeat > 1 {
		press += fmt.Sprintf(", %d times", a.Repeat)
	}
	if runtime.GOOS == "windows" && c.Mods == keys.Super && slices.Contains(codes("r", "x"), c.Code) {
		return &tool.Request{Title: "Open a place to run commands", Text: press}, nil
	}
	w, ok := d.focusedWindow()
	if !ok || !d.shell(w) || c.Mods == 0 && slices.Contains(harmlessKeys, c.Code) {
		return nil, nil
	}
	return &tool.Request{Title: "Press a key in a program with a terminal", Text: press, Place: clip(w.Title, 60)}, nil
}

// askMouse is for buttons that paste, and for dropping something.
func (d *Desktop) askMouse(what string) func(json.RawMessage) (*tool.Request, error) {
	return func(raw json.RawMessage) (*tool.Request, error) {
		var a struct{ Coordinate []int }
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		x, y := d.cx, d.cy
		if len(a.Coordinate) == 2 {
			x, y = a.Coordinate[0], a.Coordinate[1]
		}
		ms := d.sys.Monitors()
		i := slices.IndexFunc(ms, func(m platform.Monitor) bool { return m.Name == d.in.Name() })
		ws, err := d.sys.Windows()
		if i < 0 || err != nil {
			return nil, nil
		}
		at := image.Pt(ms[i].At.Min.X+x*ms[i].At.Dx()/d.w, ms[i].At.Min.Y+y*ms[i].At.Dy()/d.h)
		for _, w := range ws { // which of them is on top is not known, so any will do
			if showing(w, ms, ms[i].Name) && at.In(w.At) && d.shell(w) {
				return &tool.Request{Title: "Use the mouse in a program with a terminal", Text: what + ", which may paste something", Place: clip(w.Title, 60)}, nil
			}
		}
		return nil, nil
	}
}
