package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"swoop/internal/platform"
)

var (
	webApp    = regexp.MustCompile(`^(?:brave|chrome|chromium|google-chrome|msedge|vivaldi)-([a-zA-Z0-9.-]+?)__`)
	hostWords = map[string]bool{"www": true, "open": true, "app": true, "web": true, "com": true, "org": true, "net": true, "co": true, "io": true, "in": true, "ai": true}
	terminals = []string{"foot", "alacritty", "kitty", "ghostty", "wezterm", "windowsterminal"}
	browsers  = []string{"brave", "chrome", "chromium", "firefox", "vivaldi", "zen", "msedge"}
)

// known lists what people call the program behind a window class.
func known(class string) []string {
	if m := webApp.FindStringSubmatch(class); m != nil { // a website in a window of its own
		var out []string
		for _, l := range strings.Split(strings.ToLower(m[1]), ".") {
			if !hostWords[l] {
				out = append(out, bare(l))
			}
		}
		return out
	}
	b := bare(class)
	out := []string{b}
	if slices.Contains(terminals, b) {
		out = append(out, "terminal")
	}
	if slices.Contains(browsers, b) {
		out = append(out, "browser")
	}
	return out
}

// pickMonitor finds the monitor a spoken word stands for, seen from another. It does not guess.
func pickMonitor(ms []platform.Monitor, word, on string) (platform.Monitor, bool) {
	var fits []platform.Monitor
	for _, m := range ms {
		switch strings.ToLower(word) {
		case strings.ToLower(m.Name):
			return m, true
		case "laptop", "built in", "built-in", "internal", "small":
			if m.Builtin {
				fits = append(fits, m)
			}
		case "monitor", "external", "big", "bigger", "large", "desktop":
			if !m.Builtin {
				fits = append(fits, m)
			}
		case "other", "second", "next":
			if m.Name != on {
				fits = append(fits, m)
			}
		}
	}
	if len(fits) != 1 {
		return platform.Monitor{}, false
	}
	return fits[0], true
}

var nicknames = map[string]string{"vscode": "code", "visualstudiocode": "code", "vs": "code", "bravebrowser": "brave", "googlechrome": "chrome",
	"browsers": "browser", "webbrowser": "browser", "edge": "msedge", "microsoftedge": "msedge", "filemanager": "folio", "files": "folio"}

func bare(s string) string {
	s = strings.ToLower(s)
	s = s[strings.LastIndex(s, ".")+1:]
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' {
			return -1
		}
		return r
	}, s)
	if n := nicknames[s]; n != "" {
		s = n
	}
	if t := strings.TrimSuffix(s, "browser"); t != "" {
		s = t
	}
	return s
}

// Open lists the windows of what the user calls name, most recently used first. Without a
// name it is the focused window.
func (d *Desktop) Open(name string) []platform.Window {
	ws, _ := d.sys.Windows()
	var out []platform.Window
	for _, w := range ws {
		if name == "" && w.Focused || name != "" && slices.Contains(known(w.Class), bare(name)) {
			out = append(out, w)
		}
	}
	return out
}

// Screen names the monitor a spoken word stands for, seen from the window in question.
func (d *Desktop) Screen(word string, w platform.Window) (platform.Monitor, bool) {
	return pickMonitor(d.sys.Monitors(), word, w.Monitor)
}

// Called finds what the user means by an app's name: a window that is open, by id, or
// else an installed app to launch. Only a full match counts.
func (d *Desktop) Called(name string) (window, app string) {
	want := bare(name)
	if want == "" {
		return "", ""
	}
	if ws := d.Open(name); len(ws) > 0 {
		return ws[0].ID, ""
	}
	for _, a := range d.sys.Programs() {
		if bare(a.ID) == want || bare(a.Name) == want {
			return "", a.ID
		}
	}
	return "", ""
}

// launch starts an installed program by id or by name. Only something that is actually
// installed can match.
func (d *Desktop) launch(want string) error {
	all := d.sys.Programs()
	if i := slices.IndexFunc(all, func(a platform.Program) bool { return a.ID == want }); i >= 0 {
		return d.sys.Launch(want)
	}
	want = strings.ToLower(strings.TrimSuffix(want[strings.LastIndexAny(want, `/\`)+1:], ".desktop"))
	for _, match := range []func(platform.Program) bool{
		func(a platform.Program) bool { return strings.ToLower(a.ID) == want },
		func(a platform.Program) bool { return strings.ToLower(a.Name) == want },
	} {
		if i := slices.IndexFunc(all, match); i >= 0 {
			return d.sys.Launch(all[i].ID)
		}
	}
	return fmt.Errorf("no installed app is called %q", want)
}

// start is the launch of a program, and the window that came of it.
type start struct {
	name   string
	before map[string]bool // the windows there were already
	at     time.Time
}

// arrived finds the window that the last launch brought up. Its class need not resemble the
// name that was launched, so it is known by being new.
func (d *Desktop) arrived() {
	if d.start.name == "" {
		return
	}
	ws, _ := d.sys.Windows()
	for _, w := range ws {
		if !d.start.before[w.ID] {
			d.came[d.start.name] = w.ID
			d.start.name = ""
			return
		}
	}
	if time.Since(d.start.at) > 20*time.Second {
		d.start.name = ""
	}
}

// started gives the window of a program that swoop launched earlier, if it is still open.
func (d *Desktop) started(name string) (platform.Window, bool) {
	d.arrived()
	ws, _ := d.sys.Windows()
	i := slices.IndexFunc(ws, func(w platform.Window) bool { return w.ID == d.came[strings.ToLower(name)] })
	if i < 0 {
		return platform.Window{}, false
	}
	return ws[i], true
}

// programs tells the model what it can launch, so it does not have to guess names.
func (d *Desktop) programs() string {
	var ids []string
	for i, a := range d.sys.Programs() {
		if i == 150 {
			break
		}
		s := a.ID
		if !strings.Contains(strings.ToLower(a.ID), strings.ToLower(a.Name)) {
			s += " (" + a.Name + ")"
		}
		ids = append(ids, s)
	}
	if len(ids) == 0 {
		return ""
	}
	return "\n- Installed apps, by launch_app name: " + strings.Join(ids, ", ") + "."
}

func (d *Desktop) openURL(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("open_url needs a full http or https address")
	}
	if err := d.browse(ctx); err != nil {
		return err
	}
	return d.sys.OpenURL(u.String())
}
