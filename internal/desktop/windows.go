package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"swoop/internal/platform"
	"swoop/internal/plugin"
	"swoop/internal/tool"
)

// windows describes what is open and where, in screenshot coordinates. Without it the
// model cannot tell a window it can already see from one it still has to bring up.
func (d *Desktop) windows() string {
	ws, err := d.wins()
	if err != nil || len(ws) == 0 {
		return ""
	}
	mons := d.sys.Monitors()
	covered := map[string]bool{} // workspaces where one window fills the screen
	for _, w := range ws {
		if w.Full && !w.Minimized {
			covered[w.Monitor+"/"+w.Workspace] = true
		}
	}
	var b strings.Builder
	for _, m := range mons {
		if len(mons) < 2 {
			break
		}
		fmt.Fprintf(&b, "Monitor %s", m.Name)
		if m.Builtin {
			b.WriteString(" (built-in laptop screen)")
		}
		fmt.Fprintf(&b, " at x=%d y=%d", m.At.Min.X, m.At.Min.Y)
		if m.Workspace != "" {
			b.WriteString(", workspace " + m.Workspace)
		}
		if m.Name == d.in.Name() {
			b.WriteString(", shown in the screenshot")
		}
		b.WriteString("\n")
	}
	if d.apart() {
		fmt.Fprintf(&b, "You have monitor %s to yourself. The user is working on the other at the same time, and what is there is theirs: leave it alone unless the request is about it. Mouse and keyboard you share, and give back after every turn, so open a menu and choose from it in one turn. Say nothing of the windows on their screen.\n", d.co.on)
	}
	b.WriteString("Windows, most recently focused first, with their place in the screenshot:")
	for i, w := range ws {
		if i == 12 {
			fmt.Fprintf(&b, "\n(%d more)", len(ws)-i)
			break
		}
		class := w.Class
		if n := known(class); webApp.MatchString(class) && len(n) > 0 {
			class = strings.Join(n, " ") + " web app"
		}
		fmt.Fprintf(&b, "\n%s %s %s %q", w.ID, class, d.place(w, mons, covered[w.Monitor+"/"+w.Workspace]), clip(w.Title, 70))
	}
	return b.String()
}

func (d *Desktop) place(w platform.Window, mons []platform.Monitor, covered bool) string {
	for _, m := range mons {
		if m.Name != w.Monitor {
			continue
		}
		switch {
		case w.Minimized:
			return "[minimised; focus_window brings it back]"
		case m.Workspace != w.Workspace:
			return "[not visible: on workspace " + w.Workspace + " of monitor " + m.Name + "]"
		case covered && !w.Full:
			return "[hidden behind a full-screen window on monitor " + m.Name + "]"
		case m.Name != d.in.Name():
			return "[on monitor " + m.Name + ", outside the screenshot]"
		case m.At.Empty():
			return "workspace=" + w.Workspace
		}
		k := float64(d.w) / float64(m.At.Dx())
		at := func(v, origin int) int { return int(float64(v-origin) * k) }
		s := fmt.Sprintf("[visible %d,%d-%d,%d]", at(w.At.Min.X, m.At.Min.X), at(w.At.Min.Y, m.At.Min.Y), at(w.At.Max.X, m.At.Min.X), at(w.At.Max.Y, m.At.Min.Y))
		if w.Focused {
			s += " FOCUSED"
		}
		return s
	}
	return "workspace=" + w.Workspace
}

// system is one line on the state of the computer. It is kept for two seconds, unless
// something may have changed it.
func (d *Desktop) system() string {
	d.mu.Lock()
	s, fresh := d.state, time.Since(d.stateAt) < 2*time.Second
	d.mu.Unlock()
	if fresh {
		return s
	}
	playing := make(chan string, 1)
	go func() { playing <- d.sys.Playing() }()
	parts := d.sys.Status()
	var said []string
	for _, p := range d.plugins {
		if s, ok := p.(plugin.Stater); ok && s.State() != "" {
			said = append(said, s.State())
		}
	}
	if p := <-playing; p != "" {
		parts = append(parts, p)
	}
	if s = ""; len(parts) > 0 {
		s = "Background, which the user knows: " + strings.Join(append([]string{time.Now().Format("Monday 2 January 2006 15:04")}, parts...), "; ") + "."
	}
	s = strings.TrimSpace(strings.Join(append([]string{s}, said...), "\n"))
	d.mu.Lock()
	d.state, d.stateAt = s, time.Now()
	d.mu.Unlock()
	return s
}

func (d *Desktop) stale() {
	d.mu.Lock()
	d.stateAt = time.Time{}
	d.mu.Unlock()
}

// scene is everything known about the desktop without looking at it.
// The planner gets it whole each time, the hands only what is news to them.
func (d *Desktop) scene() string { return strings.TrimSpace(d.system() + "\n" + d.windows()) }

func (d *Desktop) focus(id string) (tool.Result, error) {
	ws, _ := d.wins()
	for _, w := range ws {
		if d.apart() && w.ID == id && w.Monitor != d.co.on {
			return tool.Result{}, errTheirs
		}
	}
	if len(ws) > 0 && ws[0].ID == id && ws[0].Focused {
		return tool.Result{Text: "That window already had focus."}, nil
	}
	err := d.sys.Focus(id)
	d.followFocus() // it may be on another monitor
	return tool.OK, err
}

// monitor resolves what the model calls a monitor.
func (d *Desktop) monitor(to string) (platform.Monitor, error) {
	ms := d.sys.Monitors()
	var names []string
	for i, m := range ms {
		names = append(names, m.Name)
		if strings.EqualFold(m.Name, to) || (to == "other" && len(ms) == 2 && ms[1-i].Name == d.in.Name()) {
			return m, nil
		}
	}
	return platform.Monitor{}, fmt.Errorf("no monitor %q (have %s)", to, strings.Join(names, ", "))
}

type windowArgs struct{ Op, To, ID string }

// window manages one window; without an id, the focused one.
func (d *Desktop) window(ctx context.Context, a windowArgs) (tool.Result, error) {
	ws, err := d.wins()
	if err != nil {
		return tool.Result{}, err
	}
	var w *platform.Window
	for i := range ws {
		if ws[i].ID == a.ID || (a.ID == "" && ws[i].Focused) {
			w = &ws[i]
		}
	}
	if w == nil {
		return tool.Result{}, fmt.Errorf("no window with id %q", a.ID)
	}
	switch a.Op {
	case "minimise":
		a.Op = platform.Minimize
	case platform.ToMonitor:
		m, found := d.Screen(a.To, *w)
		if !found {
			if m, err = d.monitor(a.To); err != nil {
				return tool.Result{}, err
			}
		}
		if m.Name == w.Monitor && !w.Minimized {
			return tool.Result{Text: "It is already on " + m.Name + "."}, nil
		}
		if err := d.sys.Arrange(ctx, *w, a.Op, m.Name); err != nil {
			return tool.Result{}, err
		}
		d.followFocus() // look where it went
		return tool.Result{Text: "Moved to " + m.Name + ", which is what you see now."}, nil
	case platform.Resize: // to is "WxH" in screenshot pixels
		x, y, found := strings.Cut(strings.ToLower(a.To), "x")
		tw, e1 := strconv.Atoi(x)
		th, e2 := strconv.Atoi(y)
		if !found || e1 != nil || e2 != nil || tw < 40 || th < 40 || tw > d.w || th > d.h {
			return tool.Result{}, errors.New(`resize needs "to" as WIDTHxHEIGHT in screenshot pixels`)
		}
		a.To = ""
		for _, m := range d.sys.Monitors() {
			if m.Name == w.Monitor {
				k := float64(m.At.Dx()) / float64(d.w)
				a.To = fmt.Sprintf("%dx%d", int(float64(tw)*k), int(float64(th)*k))
			}
		}
		if a.To == "" {
			return tool.Result{}, errors.New("unknown monitor")
		}
	}
	if err := d.sys.Arrange(ctx, *w, a.Op, a.To); err != nil {
		if errors.Is(err, platform.ErrUnsupported) {
			err = fmt.Errorf("unknown window op %q; have %s", a.Op, strings.Join(d.sys.Ops(), ", "))
		}
		return tool.Result{}, err
	}
	switch a.Op {
	case platform.Minimize:
		return tool.Result{Text: "Minimised. focus_window brings it back."}, nil
	case platform.Close:
		for range 14 {
			if !d.exists(w.ID) {
				return tool.Result{Text: "Closed."}, nil
			}
			select {
			case <-ctx.Done():
				return tool.Result{}, ctx.Err()
			case <-time.After(60 * time.Millisecond):
			}
		}
		d.sys.Focus(w.ID) // it is asking something, and the user should see what
		d.followFocus()
		return tool.Result{}, errors.New("the window is still open. Programs do that to ask something first, such as whether to save. It has focus now: look for a question in it, and tell the user; do not just try again")
	}
	return tool.OK, nil
}

func (d *Desktop) exists(id string) bool {
	ws, err := d.sys.Windows()
	if err != nil {
		return true
	}
	for _, w := range ws {
		if w.ID == id {
			return true
		}
	}
	return false
}
