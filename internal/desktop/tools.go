package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

type none struct{}

func seconds(s float64) time.Duration {
	return time.Duration(min(max(s, 0), 60) * float64(time.Second))
}

// makeTools lists everything a model can do here. Mouse and keyboard go by the names and
// arguments of Anthropic's own computer toolset, which Claude knows best.
func (d *Desktop) makeTools() []tool.Tool {
	type (
		point struct {
			Coordinate []int
			Text       string
		}
		drag struct {
			Start []int `json:"start_coordinate"`
			To    []int `json:"coordinate"`
			Text  string
		}
		scroll struct {
			Coordinate []int
			Direction  string `json:"scroll_direction"`
			Amount     int    `json:"scroll_amount"`
			Text       string
		}
		key struct {
			Text     string
			Repeat   int
			Duration float64
		}
		to  struct{ To string }
		op  struct{ Op string }
		id  struct{ ID string }
		one struct{ Name, URL string }
	)
	at := tool.Ints("coordinate", "[x, y] in the latest full screenshot")
	var ts []tool.Tool
	add := func(t tool.Tool, is tool.Traits) { ts = append(ts, tool.With(t, is)) }
	hands := tool.Traits{Changes: true, Hands: true}
	keyboard := tool.Traits{Changes: true, Hands: true, Writes: true, Ask: d.askKeys}
	paste := func(what string) tool.Traits { return tool.Traits{Changes: true, Hands: true, Ask: d.askMouse(what)} }

	click := func(name string, button uint32, times int, is tool.Traits) {
		about := strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "_", " ") + "."
		add(tool.New(name, about, "", func(_ context.Context, a point) (tool.Result, error) {
			mods, err := keys.ParseMods(a.Text)
			if err == nil {
				err = d.point(a.Coordinate)
			}
			if err != nil {
				return tool.Result{}, err
			}
			if d.OnPoint != nil {
				d.OnPoint(d.in.Name(), float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), true)
			}
			return tool.OK, d.in.Click(button, times, mods)
		}, at, tool.Str("text?", "modifiers held during the click, such as ctrl")), is)
	}
	click("left_click", keys.Left, 1, hands)
	click("right_click", keys.Right, 1, paste("Right click"))
	click("middle_click", keys.Middle, 1, paste("Middle click"))
	click("double_click", keys.Left, 2, hands)
	click("triple_click", keys.Left, 3, hands)
	add(tool.New("left_click_drag", "Drag with the left button.", `
- If something dragged lands a little beside where you dropped it, or does not move by a small distance, the program snaps it to a grid. Drag again with text "alt", which turns that off in office programs.`, func(ctx context.Context, a drag) (tool.Result, error) {
		mods, err := keys.ParseMods(a.Text)
		if err != nil {
			return tool.Result{}, err
		}
		before, blind := d.eye.Grab(ctx)
		if blind == nil {
			before = before.Clone()
		}
		if err := d.drag(a.Start, a.To, mods); err != nil || blind != nil {
			return tool.OK, err
		}
		if _, did, err := d.eye.WaitSettled(ctx, catchUp, before); err == nil && !did {
			return tool.Result{Text: "Dragged, but nothing on the screen changed, so it may not have been grabbed. Look before you go on."}, nil
		}
		return tool.OK, ctx.Err()
	}, tool.Ints("start_coordinate", "[x, y] where a drag starts"), at, tool.Str("text?", "modifiers held during the drag, such as alt")), paste("Drag and drop"))
	add(tool.New("mouse_move", "Move the pointer.", "", func(_ context.Context, a point) (tool.Result, error) {
		return tool.OK, d.point(a.Coordinate)
	}, at), tool.Traits{Hands: true, Again: tool.Skip})
	add(tool.New("left_mouse_down", "Press the left button and keep it down.", "", func(context.Context, none) (tool.Result, error) {
		time.Sleep(grip)
		return tool.OK, d.in.Button(keys.Left, true)
	}), tool.Traits{Hands: true})
	add(tool.New("left_mouse_up", "Let go of the left button.", "", func(context.Context, none) (tool.Result, error) {
		return tool.OK, d.in.Button(keys.Left, false)
	}), paste("Drop"))
	add(tool.New("scroll", "Turn the mouse wheel.", "", func(_ context.Context, a scroll) (tool.Result, error) {
		mods, err := keys.ParseMods(a.Text)
		if err == nil {
			err = d.point(a.Coordinate)
		}
		if err != nil {
			return tool.Result{}, err
		}
		n := min(max(a.Amount, 0), 100)
		switch a.Direction {
		case "up", "left":
			n = -n
		case "down", "right":
		default:
			return tool.Result{}, fmt.Errorf("unknown scroll_direction %q", a.Direction)
		}
		return tool.OK, d.in.Scroll(n, a.Direction == "left" || a.Direction == "right", mods)
	}, tool.Input{Name: "coordinate?", Schema: at.Schema}, tool.OneOf("scroll_direction", "", "up", "down", "left", "right"), tool.Int("scroll_amount", "wheel notches"), tool.Str("text?", "modifiers held meanwhile")), tool.Traits{Hands: true})
	add(tool.New("type", "Type text.", "", func(ctx context.Context, a key) (tool.Result, error) {
		seen, err := d.typeOut(ctx, a.Text)
		if err == nil && !seen {
			return tool.Result{Text: "Typed, but nothing on the screen changed, so it may not have arrived. Look whether the cursor is in the field before you go on."}, nil
		}
		return tool.OK, err
	}, tool.Str("text", "the text")), tool.Traits{Hands: true, Writes: true, Ask: d.askTyping})
	press := func(ctx context.Context, a key, hold time.Duration) (tool.Result, error) {
		c, err := keys.ParseCombo(a.Text)
		if err != nil {
			return tool.Result{}, err
		}
		for range min(max(a.Repeat, 1), 100) {
			if err := d.in.Press(ctx, c, hold); err != nil {
				return tool.Result{}, err
			}
		}
		return tool.OK, ctx.Err()
	}
	combo := tool.Str("text", "key or combination, such as Return or ctrl+s")
	add(tool.New("key", "Press a key or a combination.", "", func(ctx context.Context, a key) (tool.Result, error) {
		return press(ctx, a, 0)
	}, combo, tool.Int("repeat?", "times to press it")), keyboard)
	add(tool.New("hold_key", "Hold a key down.", "", func(ctx context.Context, a key) (tool.Result, error) {
		return press(ctx, a, seconds(a.Duration))
	}, combo, tool.Num("duration", "seconds")), keyboard)
	add(tool.New("wait", "Wait for something that is still loading.", "", func(ctx context.Context, a key) (tool.Result, error) {
		// A wait is a guess at how long something takes. Watching the screen instead ends it
		// as soon as things have settled; the guess only limits how long to watch.
		if t := seconds(a.Duration); d.before != nil && t <= 3*time.Second {
			d.landed = d.arrive(ctx, d.before)
		} else if d.since == 1 {
			// It has seen the screen and wants another. Cut short, it takes what is slow for dead.
			d.eye.WaitChanged(ctx, 250*time.Millisecond, t)
		} else if t <= 5*time.Second {
			d.eye.WaitSettled(ctx, screen.Settle{Quiet: 250 * time.Millisecond, NoReact: 700 * time.Millisecond, Max: t}, nil)
		} else {
			d.eye.WaitChanged(ctx, time.Second, t)
		}
		return tool.OK, ctx.Err()
	}, tool.Num("duration", "seconds")), tool.Traits{Again: tool.Skip})
	add(tool.New("zoom", "See part of the screen enlarged.", "", func(ctx context.Context, a struct{ Region []int }) (tool.Result, error) {
		return d.zoom(ctx, a.Region)
	}, tool.Ints("region", "[x0, y0, x1, y1] in the latest full screenshot")), tool.Traits{Harmless: true, Again: tool.Skip})
	add(tool.New("screenshot", "", "", func(context.Context, none) (tool.Result, error) { return tool.OK, nil }), tool.Traits{Again: tool.Skip}) // the caller attaches it
	add(tool.New("cursor_position", "", "", func(context.Context, none) (tool.Result, error) {
		return tool.Result{Text: fmt.Sprintf("%d,%d", d.cx, d.cy)}, nil
	}), tool.Traits{Harmless: true, Again: tool.Skip})

	add(tool.New("focus_window", "Bring an open window to the front, switching workspace or monitor if needed. Much faster than looking for it.", "", func(_ context.Context, a id) (tool.Result, error) {
		return d.focus(a.ID)
	}, tool.Str("id", "id from the window list")), tool.Traits{Changes: true, Hands: true, Again: d.byClass})
	type program struct {
		Name    string
		Another bool
	}
	add(tool.New("launch_app", "Start an installed application by its name from the list of installed apps.", "", func(_ context.Context, a program) (tool.Result, error) {
		if w, ok := d.started(a.Name); ok && !a.Another {
			return tool.Result{Text: fmt.Sprintf("Nothing was started: you opened %s before, and its window %s (%q) is still there. Go on in that one, or set another if a second window is really needed.", a.Name, w.ID, w.Title)}, nil
		}
		d.opening = d.windows()
		d.expect()
		began := start{strings.ToLower(a.Name), map[string]bool{}, time.Now()}
		ws, _ := d.sys.Windows()
		for _, w := range ws {
			began.before[w.ID] = true
		}
		err := d.launch(a.Name)
		if err == nil {
			d.start = began
		}
		return tool.OK, err
	}, tool.Str("name", "name from the list of installed apps"), tool.Bool("another?", "a further window, though it is open already")), tool.Traits{Changes: true, Hands: true, Again: tool.AsIs})
	add(tool.New("open_url", "Open an http or https address in the default browser. The fastest way to a website or a web search.", "", func(ctx context.Context, a one) (tool.Result, error) {
		d.opening = d.windows()
		d.expect()
		return tool.OK, d.openURL(ctx, a.URL)
	}, tool.Str("url", "full https address, opened in the default browser")), hands)

	if ops := d.sys.Ops(); len(ops) > 0 {
		add(tool.New("window", "Move, resize, float, fullscreen or close a window.", `
- window manages a window without the mouse. op is `+strings.Join(explain(ops), ", ")+`. For to_monitor, to also takes "laptop" and "external". id defaults to the focused window. Only close a window if the user asked.
- The Background and window lines are read from the system itself just now: trust them over the screenshot, and over what was said earlier. During a request you get them again only when they change. The same app can have several windows; if it matters which one the user means, take the one that makes their sentence true (told to move it to the laptop, it is one that is not there yet) and mention the other.`,
			d.window, tool.Str("op", "what to do"), tool.Str("to?", "the target"), tool.Str("id?", "id from the window list")), tool.Traits{Changes: true, Hands: true, Again: sameWindow})
		add(tool.New("workspace", "Switch workspace.", `
- workspace switches workspace (to: number, next, previous, back). monitor moves your view, pointer and focus to another monitor (to: its name, or "other"). Your screenshots show one monitor at a time.`,
			func(_ context.Context, a to) (tool.Result, error) {
				err := d.sys.Workspace(a.To)
				d.followFocus()
				return tool.OK, err
			}, tool.Str("to", "the target")), tool.Traits{Changes: true, Hands: true, Again: tool.AsIs})
		add(tool.New("monitor", "Look at and work on another monitor.", "", func(_ context.Context, a to) (tool.Result, error) {
			m, err := d.monitor(a.To)
			if err == nil && d.co.on == "" {
				err = d.sys.FocusMonitor(m.Name)
			}
			if err != nil {
				return tool.Result{}, err
			}
			return tool.OK, d.watch(m.Name)
		}, tool.Str("to", "the target")), tool.Traits{Changes: true, Again: tool.AsIs})
		add(tool.New("media", "Control whatever is playing.", `
- media controls whatever is playing, without its window (op: play, pause, toggle, next, previous). Always prefer it to clicking a player's buttons.`,
			func(ctx context.Context, a op) (tool.Result, error) {
				defer d.stale()
				s, err := d.sys.Media(ctx, a.Op)
				if errors.Is(err, platform.ErrUnsupported) {
					err = fmt.Errorf("unknown media op %q; have play, pause, toggle, next, previous", a.Op)
				}
				return tool.Result{Text: s}, err
			}, tool.Str("op", "what to do")), tool.Traits{Changes: true})
		add(tool.New("adjust", "Set the volume or the brightness.", `
- adjust sets what (volume or brightness) to a percentage, or changes it by a step (to: "40", up, down, mute).`,
			func(ctx context.Context, a struct{ What, To string }) (tool.Result, error) {
				defer d.stale()
				return tool.OK, d.sys.Adjust(ctx, a.What, a.To)
			}, tool.Str("what", "volume or brightness"), tool.Str("to", "the target")), tool.Traits{Changes: true, Again: tool.AsIs})
	}
	for _, t := range d.sys.Tools(d.asked) {
		ts = append(ts, tool.Then(t, d.stale))
	}
	add(d.AskPlanner(), tool.Traits{Quiet: true})
	return ts
}

func explain(ops []string) []string {
	needs := map[string]string{
		platform.ToMonitor: ` (to: a monitor name, or "other")`, platform.ToWorkspace: " (to: number)",
		platform.Swap: " (to: left/right/up/down)", platform.Resize: " (to: WIDTHxHEIGHT)",
	}
	out := make([]string, len(ops))
	for i, o := range ops {
		out[i] = o + needs[o]
	}
	return out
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
		low := d.Low != nil && d.Low()
		d.OnPoint(d.in.Name(), float64(d.cx)/float64(d.w), float64(d.cy)/float64(d.h), false)
		if d.Low != nil && d.Low() != low { // the panel steps aside, and its buttons must not get the click
			d.ignore(x0, y0)
			time.Sleep(120 * time.Millisecond)
		}
	}
	return d.in.Move(d.cx, d.cy, d.w, d.h)
}

// grip is how long the pointer rests on something before it is grabbed. Programs find out
// what is under it as it moves, and LibreOffice misses half of the grabs that come at once.
const grip = 80 * time.Millisecond

// stride is about how far a drag moves at a time, in the pixels of the screenshot.
const stride = 20

func (d *Desktop) drag(from, to []int, mods uint32) error {
	if len(from) != 2 || len(to) != 2 {
		return errors.New("left_click_drag needs start_coordinate and coordinate")
	}
	if err := d.point(from); err != nil {
		return err
	}
	x0, y0 := d.cx, d.cy
	time.Sleep(grip)
	if err := d.in.Button(keys.Left, true); err != nil {
		return err
	}
	defer d.in.Hold(0)
	defer d.in.Button(keys.Left, false)
	if mods != 0 { // held before the grab, they would mean something else, such as to select more
		time.Sleep(grip)
		if err := d.in.Hold(mods); err != nil {
			return err
		}
	}
	// Toolkits only start a drag after seeing motion, so move in steps, and short ones: what
	// is passed in a leap does not notice.
	steps := min(max(12, int(math.Hypot(float64(to[0]-x0), float64(to[1]-y0)))/stride), 60)
	for i := 1; i <= steps; i++ {
		time.Sleep(8 * time.Millisecond)
		if err := d.point([]int{x0 + (to[0]-x0)*i/steps, y0 + (to[1]-y0)*i/steps}); err != nil {
			return err
		}
	}
	time.Sleep(grip) // the target, too, has to notice before it is dropped
	return nil
}

func (d *Desktop) zoom(ctx context.Context, r []int) (tool.Result, error) {
	if len(r) != 4 {
		return tool.Result{}, errors.New("zoom needs region [x0, y0, x1, y1]")
	}
	f, err := d.eye.Grab(ctx)
	if err != nil {
		return tool.Result{}, err
	}
	rect := image.Rect(r[0]*f.W/d.w, r[1]*f.H/d.h, r[2]*f.W/d.w, r[3]*f.H/d.h).Intersect(image.Rect(0, 0, f.W, f.H))
	if rect.Dx() < 4 || rect.Dy() < 4 {
		return tool.Result{}, fmt.Errorf("zoom region %v is empty", r)
	}
	w, h := screen.FitSize(rect.Dx(), rect.Dy(), d.cfg.MaxLong)
	img, err := screen.Encode(f, rect, w, h, 85)
	return tool.Result{Text: "OK", Image: img}, err
}
