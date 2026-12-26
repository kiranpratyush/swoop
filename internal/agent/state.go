package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"swoop/internal/hypr"
)

// What a screenshot does not show, or shows only as a tiny icon: sound, power, music.

func ask(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out))
}

func readFile(pattern string) string {
	m, _ := filepath.Glob(pattern)
	if len(m) == 0 {
		return ""
	}
	b, _ := os.ReadFile(m[0])
	return strings.TrimSpace(string(b))
}

// system is one line on the state of the computer. It is gathered in some ten
// milliseconds and kept for two seconds, unless something may have changed it.
func (d *Desktop) system() string {
	if d.hypr == nil {
		return ""
	}
	d.mu.Lock()
	s, fresh := d.state, time.Since(d.stateAt) < 2*time.Second
	d.mu.Unlock()
	if fresh {
		return s
	}
	parts := make([]string, 6)
	var wg sync.WaitGroup
	for i, f := range []func() string{
		func() string { return time.Now().Format("Monday 2 January 2006 15:04") },
		func() string {
			return volumeText(ask(context.Background(), "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"))
		},
		func() string {
			now, _ := strconv.Atoi(readFile("/sys/class/backlight/*/brightness"))
			top, _ := strconv.Atoi(readFile("/sys/class/backlight/*/max_brightness"))
			if top == 0 {
				return ""
			}
			return fmt.Sprintf("laptop brightness %d%%", (now*100+top/2)/top)
		},
		func() string {
			c := readFile("/sys/class/power_supply/BAT*/capacity")
			if c == "" {
				return ""
			}
			return "battery " + c + "% " + strings.ToLower(readFile("/sys/class/power_supply/BAT*/status"))
		},
		func() string {
			if t := ask(context.Background(), "omarchy", "theme", "current"); t != "" {
				return "theme " + clip(t, 40)
			}
			return ""
		},
		func() string { return playing().String() },
	} {
		wg.Go(func() { parts[i] = f() })
	}
	wg.Wait()
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	s = "System: " + strings.Join(parts, "; ") + "."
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
func (d *Desktop) scene() string {
	w := d.windows()
	if s := d.system(); s != "" {
		return strings.TrimSpace(s + "\n" + w)
	}
	return w
}

func volumeText(s string) string { // "Volume: 0.30 [MUTED]"
	n, ok := volume(s)
	if !ok {
		return ""
	}
	if strings.Contains(s, "MUTED") {
		return fmt.Sprintf("volume %d%%, muted", n)
	}
	return fmt.Sprintf("volume %d%%", n)
}

func volume(s string) (int, bool) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[1], 64)
	return int(v*100 + 0.5), err == nil
}

// player is a program that plays media and lets others control it.
type player struct{ bus, app, status, title, artist string }

func (p player) String() string {
	if p.title == "" {
		return ""
	}
	s := fmt.Sprintf("media %s: %q", strings.ToLower(p.status), clip(p.title, 60))
	if p.artist != "" {
		s += " by " + clip(p.artist, 60)
	}
	return s + " (" + p.app + ")"
}

func property(bus, of string, into any) {
	iface, _, _ := strings.Cut(of, " ")
	name := of[len(iface)+1:]
	json.Unmarshal([]byte(ask(context.Background(), "busctl", "--user", "--json=short", "get-property", bus, "/org/mpris/MediaPlayer2", iface, name)), into)
}

// playing finds the player that is playing, or else one that could.
func playing() player {
	const mpris = "org.mpris.MediaPlayer2"
	var best player
	for _, l := range strings.Split(ask(context.Background(), "busctl", "--user", "list", "--no-legend"), "\n") {
		bus, _, _ := strings.Cut(l, " ")
		if !strings.HasPrefix(bus, mpris+".") {
			continue
		}
		var status, app struct{ Data string }
		var meta struct {
			Data map[string]struct{ Data json.RawMessage }
		}
		p := player{bus: bus}
		property(bus, mpris+".Player PlaybackStatus", &status)
		p.status = status.Data
		property(bus, mpris+" Identity", &app)
		p.app = app.Data
		property(bus, mpris+".Player Metadata", &meta)
		json.Unmarshal(meta.Data["xesam:title"].Data, &p.title)
		var by []string
		json.Unmarshal(meta.Data["xesam:artist"].Data, &by)
		p.artist = strings.Join(by, ", ")
		if best.bus == "" || p.status == "Playing" && best.status != "Playing" {
			best = p
		}
	}
	return best
}

var mediaOps = map[string]string{"play": "Play", "resume": "Play", "pause": "Pause", "toggle": "PlayPause", "next": "Next", "previous": "Previous"}

// media controls whatever plays, without its window, and says what came of it.
func (d *Desktop) media(ctx context.Context, op string) (Result, error) {
	call := mediaOps[op]
	if call == "" {
		return Result{}, fmt.Errorf("unknown media op %q; have play, pause, toggle, next, previous", op)
	}
	p := playing()
	if p.bus == "" {
		return Result{}, errors.New("nothing here plays media; open something that does first")
	}
	defer d.stale()
	c := exec.CommandContext(ctx, "busctl", "--user", "call", p.bus, "/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", call)
	if out, err := c.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("%s: %s", op, strings.TrimSpace(string(out)))
	}
	for range 12 { // until it has happened
		now := playing()
		switch {
		case call == "Play" && now.status == "Playing", call == "Pause" && now.status != "Playing",
			call == "PlayPause" && now.status != p.status, (call == "Next" || call == "Previous") && now.title != p.title:
			return Result{Text: "Now " + now.String()}, nil
		}
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return Result{}, fmt.Errorf("the player accepted %q but nothing changed: %s", op, playing())
}

var percent = regexp.MustCompile(`^(\d{1,3})%?$`)

// exactVolume turns "volume 30%" into the relative step that Omarchy knows.
func exactVolume(argv []string) []string {
	if len(argv) != 4 || strings.Join(argv[:3], " ") != "audio output volume" || !percent.MatchString(argv[3]) {
		return argv
	}
	want, _ := strconv.Atoi(strings.TrimSuffix(argv[3], "%"))
	now, ok := volume(ask(context.Background(), "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"))
	if !ok {
		return argv
	}
	return []string{argv[0], argv[1], argv[2], fmt.Sprintf("%+d", min(want, 100)-now)}
}

type omarchyCommand struct {
	Route, Summary, Args string
	Hidden               bool
}

var omarchyCommands = sync.OnceValue(func() []omarchyCommand {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "omarchy", "commands", "--json").Output()
	var cs []omarchyCommand
	json.Unmarshal(out, &cs)
	return cs
})

// describes reports a request for help on a command. It has to be a known command and
// nothing else, or "launch terminal rm --help" would run something.
func describes(argv []string) bool {
	n := len(argv) - 1
	if argv[n] != "--help" {
		return false
	}
	route := "omarchy " + strings.Join(argv[:n], " ")
	return n == 1 && !strings.HasPrefix(argv[0], "-") || slices.ContainsFunc(omarchyCommands(), func(c omarchyCommand) bool { return c.Route == route })
}

// find searches everything Omarchy can do. What it finds but may not run, the user can.
func (d *Desktop) find(words []string) string {
	type hit struct {
		line  string
		score int
	}
	var hits []hit
	for _, c := range omarchyCommands() {
		route := strings.TrimPrefix(c.Route, "omarchy ")
		score := 0
		for _, w := range words {
			w = strings.ToLower(strings.Trim(w, `"'`))
			switch {
			case w == "":
			case slices.Contains(strings.Fields(route), w):
				score += 3
			case strings.Contains(route, w):
				score += 2
			case strings.Contains(strings.ToLower(c.Summary), w):
				score++
			}
		}
		if score == 0 || c.Hidden {
			continue
		}
		may := ""
		if d.allowed(strings.Fields(route)) != nil {
			may = " (only the user may run this)"
		}
		hits = append(hits, hit{fmt.Sprintf("%s %s - %s%s", route, clip(c.Args, 100), clip(c.Summary, 100), may), score})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	if len(hits) == 0 {
		return "No Omarchy command matches."
	}
	var out []string
	for _, h := range hits[:min(len(hits), 12)] {
		out = append(out, h.line)
	}
	return strings.Join(out, "\n")
}

const minimised = "special:minimized"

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

var (
	webApp    = regexp.MustCompile(`^(?:brave|chrome|chromium|google-chrome|msedge|vivaldi)-([a-zA-Z0-9.-]+?)__`)
	hostWords = map[string]bool{"www": true, "open": true, "app": true, "web": true, "com": true, "org": true, "net": true, "co": true, "io": true, "in": true, "ai": true}
	terminals = []string{"foot", "alacritty", "kitty", "ghostty", "wezterm"}
	browsers  = []string{"brave", "chrome", "chromium", "firefox", "vivaldi", "zen"}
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

// Open lists the windows of what the user calls name, most recently used first. Without a
// name it is the focused window.
func (d *Desktop) Open(name string) []hypr.Window {
	ws, _ := d.hypr.Windows()
	var out []hypr.Window
	for _, w := range ws {
		if name == "" && w.Focus == 0 || name != "" && slices.Contains(known(w.Class), bare(name)) {
			out = append(out, w)
		}
	}
	return out
}

// Screen names the monitor a spoken word stands for, seen from the window in question.
func (d *Desktop) Screen(word string, w hypr.Window) (hypr.Monitor, bool) {
	return pickMonitor(d.monitors(), word, w.Monitor)
}

func pickMonitor(ms []hypr.Monitor, word string, on int) (hypr.Monitor, bool) {
	var fits []hypr.Monitor
	for _, m := range ms {
		laptop := strings.HasPrefix(m.Name, "eDP")
		switch strings.ToLower(word) {
		case strings.ToLower(m.Name):
			return m, true
		case "laptop", "built in", "built-in", "internal", "small":
			if laptop {
				fits = append(fits, m)
			}
		case "monitor", "external", "big", "bigger", "large", "desktop":
			if !laptop {
				fits = append(fits, m)
			}
		case "other", "second", "next":
			if m.ID != on {
				fits = append(fits, m)
			}
		}
	}
	if len(fits) != 1 {
		return hypr.Monitor{}, false
	}
	return fits[0], true
}
