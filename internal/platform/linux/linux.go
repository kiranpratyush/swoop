//go:build linux

// Package linux runs swoop on Hyprland, and with less comfort on other Wayland compositors
// of the wlroots kind. Omarchy's own commands are used where they exist.
package linux

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"swoop/internal/platform"
	"swoop/internal/platform/linux/hypr"
	"swoop/internal/platform/linux/wl"
	"swoop/internal/tool"
	"swoop/internal/ui"
)

type Linux struct {
	conn *wl.Conn
	hypr *hypr.Client // nil on other compositors
	rest *rest        // nil if the compositor does not tell
}

var _ platform.Platform = (*Linux)(nil)

func Open() (platform.Platform, error) {
	conn, err := wl.Connect()
	if err != nil {
		return nil, err
	}
	return &Linux{conn: conn, hypr: hypr.Connect(), rest: watchRest(conn)}, nil
}

func (l *Linux) Close() { l.conn.Close() }

func (l *Linux) About() string { return "Linux desktop (Hyprland, a tiling Wayland compositor)" }

func (l *Linux) Panel() (ui.Screen, error) { return newPanel() }

func (l *Linux) Display(name string) (platform.Display, error) {
	var names []string
	for _, o := range l.conn.Outputs {
		names = append(names, o.Name)
		if name != "" && o.Name != name {
			continue
		}
		cap, err := newCapturer(l.conn, o)
		if err != nil {
			return nil, err
		}
		in, err := newDevice(l.conn, o)
		if err != nil {
			return nil, err
		}
		return &display{in, cap, o}, nil
	}
	return nil, fmt.Errorf("no monitor %q (have %s)", name, strings.Join(names, ", "))
}

func (l *Linux) Monitors() []platform.Monitor {
	ms, _ := l.hypr.Monitors()
	var out []platform.Monitor
	for _, m := range ms {
		scale := m.Scale
		if scale <= 0 {
			scale = 1
		}
		out = append(out, platform.Monitor{Name: m.Name, Builtin: strings.HasPrefix(m.Name, "eDP"), Focused: m.Focused, Workspace: m.Active.Name,
			At: image.Rect(m.X, m.Y, m.X+int(float64(m.Width)/scale+0.5), m.Y+int(float64(m.Height)/scale+0.5))})
	}
	return out
}

func (l *Linux) Windows() ([]platform.Window, error) {
	ws, err := l.hypr.Windows()
	if err != nil {
		return nil, err
	}
	ms, _ := l.hypr.Monitors()
	names := map[int]string{}
	for _, m := range ms {
		names[m.ID] = m.Name
	}
	var out []platform.Window
	for _, w := range ws {
		out = append(out, platform.Window{ID: w.Address, Class: w.Class, PID: w.PID, Title: w.Title, Monitor: names[w.Monitor], Workspace: w.Workspace.Name,
			At: image.Rect(w.At[0], w.At[1], w.At[0]+w.Size[0], w.At[1]+w.Size[1]), Focused: w.Focus == 0,
			Minimized: w.Workspace.Name == minimised, Full: w.Fullscreen != 0})
	}
	return out, nil
}

func (l *Linux) Cursor() (x, y int, ok bool) { return l.hypr.Cursor() }
func (l *Linux) MoveCursor(x, y int) {
	l.hypr.Lua(fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", x, y))
}

const minimised = "special:minimized"

func (l *Linux) Focus(id string) error {
	ws, _ := l.hypr.Windows()
	for _, w := range ws {
		if w.Address != id || w.Workspace.Name != minimised {
			continue
		}
		to := from(w)
		if to == "" { // nobody noted where it came from: here, then
			ms, _ := l.hypr.Monitors()
			for _, m := range ms {
				if m.Focused {
					to = strconv.Itoa(m.Active.ID)
				}
			}
		}
		if err := l.hypr.Lua(fmt.Sprintf(`hl.dsp.window.move({ workspace = "%s", follow = false, window = "address:%s" })`, to, w.Address)); err != nil {
			return err
		}
	}
	return l.hypr.Focus(id)
}

func (l *Linux) FocusMonitor(name string) error {
	return l.hypr.Lua(fmt.Sprintf(`hl.dsp.focus({ monitor = "%s" })`, name))
}

func (l *Linux) Ops() []string {
	if l.hypr == nil {
		return nil
	}
	return []string{platform.ToMonitor, platform.ToWorkspace, platform.Swap, platform.Resize, platform.Fullscreen, platform.Maximize,
		platform.Restore, platform.Float, platform.Tile, platform.Center, platform.Minimize, platform.Close}
}

var directions = map[string]string{"left": "l", "right": "r", "up": "u", "down": "d"}

// Arrange builds its commands only from what it has checked: ids and targets come from a
// model.
func (l *Linux) Arrange(ctx context.Context, w platform.Window, op, to string) error {
	ws, err := l.hypr.Windows()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ws, func(x hypr.Window) bool { return x.Address == w.ID })
	if i < 0 {
		return fmt.Errorf("no window with id %q", w.ID)
	}
	do := func(call, params string) error {
		if params != "" {
			params += ", "
		}
		return l.hypr.Lua(fmt.Sprintf(`hl.dsp.window.%s({ %swindow = "address:%s" })`, call, params, w.ID))
	}
	switch op {
	case platform.ToMonitor:
		if !slices.ContainsFunc(l.Monitors(), func(m platform.Monitor) bool { return m.Name == to }) {
			return fmt.Errorf("no monitor %q", to)
		}
		if err := do("move", fmt.Sprintf(`monitor = "%s"`, to)); err != nil {
			return err
		}
		return l.hypr.Focus(w.ID)
	case platform.ToWorkspace:
		n, err := number(to)
		if err != nil {
			return err
		}
		return do("move", fmt.Sprintf(`workspace = "%s"`, n))
	case platform.Swap:
		if directions[to] == "" {
			return errors.New(`swap needs "to": left, right, up or down`)
		}
		return do("swap", fmt.Sprintf(`direction = "%s"`, directions[to]))
	case platform.Resize:
		var x, y int
		if _, err := fmt.Sscanf(to, "%dx%d", &x, &y); err != nil {
			return err
		}
		return do("resize", fmt.Sprintf("x = %d, y = %d", x, y))
	case platform.Fullscreen:
		return do("fullscreen", `mode = "fullscreen", action = "set"`)
	case platform.Maximize:
		return do("fullscreen", `mode = "maximized", action = "set"`)
	case platform.Restore:
		mode := "fullscreen"
		if ws[i].Fullscreen == 1 {
			mode = "maximized"
		}
		return do("fullscreen", fmt.Sprintf(`mode = "%s", action = "unset"`, mode))
	case platform.Float:
		return do("float", `action = "on"`)
	case platform.Tile:
		return do("float", `action = "off"`)
	case platform.Center:
		return do("center", "")
	case platform.Close:
		return do("close", "")
	case platform.Minimize:
		if err := exec.CommandContext(ctx, "omarchy", "hyprland", "window", "minimize", w.ID).Run(); err != nil {
			return fmt.Errorf("minimising: %w", err)
		}
		return nil
	}
	return platform.ErrUnsupported
}

func number(s string) (string, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 99 {
		return "", fmt.Errorf("workspace must be a number, not %q", s)
	}
	return strconv.Itoa(n), nil
}

func (l *Linux) Workspace(to string) error {
	id := map[string]string{"next": "m+1", "previous": "m-1", "back": "previous_per_monitor"}[to]
	if id == "" {
		var err error
		if id, err = number(to); err != nil {
			return err
		}
	}
	return l.hypr.Lua(fmt.Sprintf(`hl.dsp.focus({ workspace = "%s" })`, id))
}

func (l *Linux) Programs() []platform.Program { return installed() }
func (l *Linux) Launch(id string) error       { return launch(id) }
func (l *Linux) OpenURL(url string) error     { return start("xdg-open", url) }
func (l *Linux) Show(file string) error       { return start("xdg-open", file) }

func (l *Linux) Browser() string {
	// On Omarchy the usual answer is a script that looks up the real one.
	for _, c := range [][]string{{"omarchy-cmd-default-browser"}, {"xdg-settings", "get", "default-web-browser"}} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		out, err := exec.CommandContext(ctx, c[0], c[1:]...).Output()
		cancel()
		if s := strings.TrimSpace(string(out)); err == nil && s != "" {
			return strings.TrimSuffix(s, ".desktop")
		}
	}
	return ""
}

func (l *Linux) Adjust(ctx context.Context, what, to string) error {
	command := map[string]string{
		"volume up": "audio output volume raise", "volume down": "audio output volume lower", "volume mute": "audio output volume mute-toggle",
		"brightness up": "brightness display +10%", "brightness down": "brightness display 10%-",
	}[what+" "+to]
	if percent.MatchString(to) {
		command = map[string]string{"volume": "audio output volume ", "brightness": "brightness display "}[what] + strings.TrimSuffix(to, "%") + "%"
	}
	if command == "" {
		return platform.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := (&omarchy{}).run(ctx, command)
	return err
}

func (l *Linux) Tools(asked func(...string) bool) []tool.Tool {
	if _, err := exec.LookPath("omarchy"); err != nil || l.hypr == nil {
		return nil
	}
	return []tool.Tool{(&omarchy{asked}).tool()}
}

// from is the workspace a minimised window left, as Omarchy's dock noted it.
func from(w hypr.Window) string {
	for _, t := range w.Tags {
		if n, ok := strings.CutPrefix(strings.TrimSuffix(t, "*"), "omarchy-minimized-from-"); ok {
			if _, err := strconv.Atoi(n); err == nil {
				return n
			}
		}
	}
	return ""
}
