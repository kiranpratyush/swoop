package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"swoop/internal/hypr"
	"swoop/internal/input"
	"swoop/internal/screen"
	"swoop/internal/wl"
)

// view is swoop's eyes and hands on one monitor.
type view struct {
	out  *wl.Output
	cap  *screen.Capturer
	in   *input.Device
	w, h int // screenshot size, which is the model's coordinate space
}

func (d *Desktop) open(name string) (*view, error) {
	d.mu.Lock()
	v := d.views[name]
	d.mu.Unlock()
	if v != nil {
		return v, nil
	}
	var names []string
	for _, o := range d.conn.Outputs {
		names = append(names, o.Name)
		if name != "" && o.Name != name {
			continue
		}
		cap, err := screen.New(d.conn, o)
		if err != nil {
			return nil, err
		}
		in, err := input.New(d.conn, o)
		if err != nil {
			return nil, err
		}
		v := &view{out: o, cap: cap, in: in}
		v.w, v.h = screen.FitSize(o.W, o.H, d.cfg.MaxLong)
		d.mu.Lock()
		d.views[o.Name] = v
		d.mu.Unlock()
		return v, nil
	}
	return nil, fmt.Errorf("no monitor %q (have %s)", name, strings.Join(names, ", "))
}

// watch switches eyes and hands to another monitor.
func (d *Desktop) watch(name string) error {
	if d.view != nil && d.out.Name == name {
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

// Follow looks at the monitor the user is on, unless one was chosen with -output.
func (d *Desktop) Follow() {
	defer func() { d.ignore(d.cx, d.cy) }()
	if d.cfg.Output != "" {
		return
	}
	if name := d.hypr.FocusedOutput(); name != "" {
		d.watch(name) // on failure the current one still works
	}
}

// monitor resolves what the model calls a monitor.
func (d *Desktop) monitor(to string) (hypr.Monitor, error) {
	ms, err := d.hypr.Monitors()
	if err != nil {
		return hypr.Monitor{}, err
	}
	var names []string
	for i, m := range ms {
		names = append(names, m.Name)
		if strings.EqualFold(m.Name, to) || (to == "other" && len(ms) == 2 && ms[1-i].Name == d.out.Name) {
			return m, nil
		}
	}
	return hypr.Monitor{}, fmt.Errorf("no monitor %q (have %s)", to, strings.Join(names, ", "))
}

var directions = map[string]string{"left": "l", "right": "r", "up": "u", "down": "d"}

// window manages one window; without an id, the focused one.
func (d *Desktop) window(ctx context.Context, a args) (Result, error) {
	ok := Result{Text: "OK"}
	ws, err := d.hypr.Windows()
	if err != nil {
		return ok, err
	}
	var w *hypr.Window
	for i := range ws {
		if ws[i].Address == a.ID || (a.ID == "" && ws[i].Focus == 0) {
			w = &ws[i]
		}
	}
	if w == nil {
		return ok, fmt.Errorf("no window with id %q", a.ID)
	}
	do := func(call, params string) error {
		sep := ", "
		if params == "" {
			sep = ""
		}
		return d.hypr.Lua(fmt.Sprintf(`hl.dsp.window.%s({ %s%swindow = "address:%s" })`, call, params, sep, w.Address))
	}
	switch a.Op {
	case "to_monitor":
		m, found := d.Screen(a.To, *w)
		if !found {
			if m, err = d.monitor(a.To); err != nil {
				return ok, err
			}
		}
		if m.ID == w.Monitor && w.Workspace.Name != minimised {
			return Result{Text: "It is already on " + m.Name + "."}, nil
		}
		if err := do("move", fmt.Sprintf(`monitor = "%s"`, m.Name)); err != nil {
			return ok, err
		}
		d.hypr.Focus(w.Address)
		d.followFocus() // look where it went
		return Result{Text: "Moved to " + m.Name + ", which is what you see now."}, nil
	case "to_workspace":
		n, err := strconv.Atoi(a.To)
		if err != nil || n < 1 || n > 99 {
			return ok, fmt.Errorf("workspace must be a number, not %q", a.To)
		}
		return ok, do("move", fmt.Sprintf(`workspace = "%d"`, n))
	case "swap":
		dir := directions[a.To]
		if dir == "" {
			return ok, errors.New(`swap needs "to": left, right, up or down`)
		}
		return ok, do("swap", fmt.Sprintf(`direction = "%s"`, dir))
	case "resize": // to is "WxH" in screenshot pixels
		x, y, found := strings.Cut(strings.ToLower(a.To), "x")
		tw, e1 := strconv.Atoi(x)
		th, e2 := strconv.Atoi(y)
		if !found || e1 != nil || e2 != nil || tw < 40 || th < 40 || tw > d.w || th > d.h {
			return ok, errors.New(`resize needs "to" as WIDTHxHEIGHT in screenshot pixels`)
		}
		for _, m := range d.monitors() {
			if m.ID == w.Monitor && m.Scale > 0 {
				k := float64(m.Width) / m.Scale / float64(d.w)
				return ok, do("resize", fmt.Sprintf("x = %d, y = %d", int(float64(tw)*k), int(float64(th)*k)))
			}
		}
		return ok, errors.New("unknown monitor")
	case "fullscreen":
		return ok, do("fullscreen", `mode = "fullscreen", action = "set"`)
	case "maximize":
		return ok, do("fullscreen", `mode = "maximized", action = "set"`)
	case "restore":
		mode := map[int]string{1: "maximized"}[w.Fullscreen]
		if mode == "" {
			mode = "fullscreen"
		}
		return ok, do("fullscreen", fmt.Sprintf(`mode = "%s", action = "unset"`, mode))
	case "float":
		return ok, do("float", `action = "on"`)
	case "tile":
		return ok, do("float", `action = "off"`)
	case "center":
		return ok, do("center", "")
	case "close":
		if err := do("close", ""); err != nil {
			return ok, err
		}
		for range 14 {
			if !d.exists(w.Address) {
				return Result{Text: "Closed."}, nil
			}
			select {
			case <-ctx.Done():
				return ok, ctx.Err()
			case <-time.After(60 * time.Millisecond):
			}
		}
		d.hypr.Focus(w.Address) // it is asking something, and the user should see what
		d.followFocus()
		return Result{}, errors.New("the window is still open. Programs do that to ask something first, such as whether to save. It has focus now: look for a question in it, and tell the user; do not just try again")
	case "minimize", "minimise":
		if err := exec.CommandContext(ctx, "omarchy", "hyprland", "window", "minimize", w.Address).Run(); err != nil {
			return Result{}, fmt.Errorf("minimising: %w", err)
		}
		return Result{Text: "Minimised. focus_window brings it back."}, nil
	}
	return ok, fmt.Errorf("unknown window op %q", a.Op)
}

func (d *Desktop) exists(address string) bool {
	ws, err := d.hypr.Windows()
	return err != nil || slices.ContainsFunc(ws, func(w hypr.Window) bool { return w.Address == address })
}

func (d *Desktop) monitors() []hypr.Monitor {
	ms, _ := d.hypr.Monitors()
	return ms
}

func (d *Desktop) workspace(to string) error {
	id := map[string]string{"next": "m+1", "previous": "m-1", "back": "previous_per_monitor"}[to]
	if id == "" {
		n, err := strconv.Atoi(to)
		if err != nil || n < 1 || n > 99 {
			return fmt.Errorf("workspace must be a number, next, previous or back, not %q", to)
		}
		id = strconv.Itoa(n)
	}
	if err := d.hypr.Lua(fmt.Sprintf(`hl.dsp.focus({ workspace = "%s" })`, id)); err != nil {
		return err
	}
	d.followFocus()
	return nil
}

func (d *Desktop) followFocus() {
	if name := d.hypr.FocusedOutput(); name != "" {
		d.watch(name)
	}
}

func (d *Desktop) lookAt(to string) error {
	m, err := d.monitor(to)
	if err != nil {
		return err
	}
	if err := d.hypr.Lua(fmt.Sprintf(`hl.dsp.focus({ monitor = "%s" })`, m.Name)); err != nil {
		return err
	}
	return d.watch(m.Name)
}

// omarchyAllowed lists what the omarchy tool may run, by prefix. Left out on purpose:
// anything that installs, removes, resets, reveals a password, waits for a person, or
// takes a command line of its own.
var omarchyAllowed = []string{
	"audio input mute", "audio output switch", "audio output volume", "audio source switch",
	"bar position", "bar background", "battery status", "battery limit",
	"bluetooth status", "bluetooth on", "bluetooth off", "bluetooth toggle", "bluetooth list", "bluetooth connect", "bluetooth disconnect",
	"brightness display", "brightness keyboard",
	"capture screenshot fullscreen", "capture screenrecording", "clipboard",
	"device touchpad", "device touchscreen", "display text size", "dock position", "dock visibility", "dock pin", "dock unpin",
	"font list", "font current", "font set", "icons list", "icons current", "icons set",
	"hyprland corners", "hyprland monitor internal", "hyprland monitor scaling", "hyprland monitor resolution", "hyprland monitor rotate",
	"hyprland window gaps toggle", "hyprland window transparency", "hyprland window minimize", "hyprland window pop", "hyprland window tile", "hyprland workspace layout", "monitor state",
	"menu toggle", "menu summon", "menu close", "menu keybindings", "menu clipboard", "menu emoji",
	"network status", "network speedtest", "network wifi status", "network wifi on", "network wifi off", "network wifi toggle", "network wifi list",
	"notification time", "notification weather", "notification battery",
	"powerprofiles list", "powerprofiles set", "reminder",
	"system lock", "system stats", "system logout", "system reboot", "system shutdown",
	"theme list", "theme current", "theme set", "theme bg next", "theme bg current", "theme switcher", "theme bg-switcher",
	"toggle animations", "toggle bar", "toggle fullscreen desktop", "toggle idle", "toggle nightlight", "toggle notification silencing", "toggle screensaver",
	"version", "weather status",
}

// omarchyExact may run only without arguments, which for most would be a command line.
var omarchyExact = []string{"launch about", "launch browser", "launch files", "launch manual", "launch spotify", "launch terminal", "launch signal"}

// spokenFor names commands that end the session. The model's word is not enough for
// these: the user must have said one of the words themselves.
var spokenFor = map[string][]string{
	"system logout":   {"log out", "logout", "log off", "sign out", "end the session"},
	"system reboot":   {"reboot", "restart"},
	"system shutdown": {"shut down", "shutdown", "shut it down", "shut the", "power off", "turn off the computer", "turn off the laptop", "turn off my"},
}

// Heard records the user's own words, for commands that need them.
func (d *Desktop) Heard(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.heard = append(d.heard, strings.ToLower(s))
	d.heard = d.heard[max(0, len(d.heard)-3):] // enough for "shut down" ... "are you sure?" ... "yes"
}

func (d *Desktop) allowed(argv []string) error {
	line := strings.Join(argv, " ")
	has := func(p string) bool { return line == p || strings.HasPrefix(line, p+" ") }
	for p, words := range spokenFor {
		if !has(p) {
			continue
		}
		d.mu.Lock()
		said := strings.Join(d.heard, "\n")
		d.mu.Unlock()
		for _, w := range words {
			if strings.Contains(said, w) {
				return nil
			}
		}
		return fmt.Errorf("%q needs the user to ask for it in their own words", p)
	}
	for _, p := range omarchyExact {
		if line == p {
			return nil
		}
	}
	for _, p := range omarchyAllowed {
		if has(p) {
			return nil
		}
	}
	return fmt.Errorf("%q is not something this tool may run", line)
}

// omarchy runs one Omarchy command, without a shell, and returns what it printed.
func (d *Desktop) omarchy(ctx context.Context, command string) (Result, error) {
	argv, err := fields(strings.TrimPrefix(strings.TrimSpace(command), "omarchy "))
	if err != nil {
		return Result{}, err
	}
	switch {
	case argv[0] == "find" && len(argv) > 1:
		return Result{Text: d.find(argv[1:])}, nil
	case describes(argv):
	default:
		if err := d.allowed(argv); err != nil {
			return Result{}, err
		}
	}
	argv = exactVolume(argv)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "omarchy", argv...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.WaitDelay = 200 * time.Millisecond // some leave helpers holding the pipe
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err = c.Run()
	text := clip(strings.TrimSpace(out.String()), 1500)
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return Result{}, fmt.Errorf("omarchy %s: %v %s", strings.Join(argv, " "), err, text)
	}
	if text == "" {
		text = "OK"
	}
	return Result{Text: text}, nil
}

// fields splits a command line on spaces, honouring quotes and nothing else.
func fields(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'' && !started:
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unbalanced quote")
	}
	if started {
		out = append(out, cur.String())
	}
	if len(out) == 0 {
		return nil, errors.New("empty command")
	}
	return out, nil
}

// ControlHint teaches the desktop's own controls, when it has them.
func (d *Desktop) ControlHint() string {
	s := ""
	for _, a := range d.apps {
		s += a.Hint()
	}
	if d.hypr == nil {
		return s
	}
	s += `
- window manages a window without the mouse. op is to_monitor (to: a monitor name, or "other"), to_workspace (to: number), swap (to: left/right/up/down), resize (to: WIDTHxHEIGHT), fullscreen, maximize, restore, float, tile, center, minimize or close; to also takes "laptop" and "external". id defaults to the focused window. Only close a window if the user asked.
- The System and window lines are read from the system itself just now: trust them over the screenshot, and over what was said earlier. The same app can have several windows; if it matters which one the user means, take the one that makes their sentence true (told to move it to the laptop, it is one that is not there yet) and mention the other.
- media controls whatever is playing, without its window (op: play, pause, toggle, next, previous). Always prefer it to clicking a player's buttons.
- workspace switches workspace (to: number, next, previous, back). monitor moves your view, pointer and focus to another monitor (to: its name, or "other"). Your screenshots show one monitor at a time.`
	if _, err := exec.LookPath("omarchy"); err == nil {
		s += `
- omarchy runs a system command and returns its output; much faster than menus or settings windows. Allowed: ` + strings.Join(append(slices.Clone(omarchyExact), omarchyAllowed...), "; ") + `.
  find WORDS searches everything Omarchy can do, and COMMAND --help explains one; use them before saying that something is not possible.
  Arguments: audio output volume N%|raise|lower|mute-toggle; brightness display +N%|N%-|N%; theme set NAME (see theme list); powerprofiles set power-saver|balanced|performance; reminder MINUTES "text", reminder show|clear; toggle idle stay-awake|allow-idle; hyprland monitor scaling|resolution|rotate --monitor NAME VALUE; hyprland workspace layout toggle dwindle|floating|scrolling; display text size N.`
	}
	return s
}
