//go:build linux

package linux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"swoop/internal/tool"
)

// omarchy is the tool that runs the system's own commands, as far as it is safe.
type omarchy struct {
	asked func(words ...string) bool
}

func (o *omarchy) tool() tool.Tool {
	type args struct{ Command string }
	return tool.With(tool.New("omarchy", "Run an allowed Omarchy system command and return its output.", `
- omarchy runs a system command and returns its output; much faster than menus or settings windows. Allowed: `+strings.Join(append(slices.Clone(omarchyExact), omarchyAllowed...), "; ")+`.
  find WORDS searches everything Omarchy can do, and COMMAND --help explains one; use them before saying that something is not possible.
  Arguments: audio output volume N%|raise|lower|mute-toggle; brightness display +N%|N%-|N%; theme set NAME (see theme list); powerprofiles set power-saver|balanced|performance; reminder MINUTES "text", reminder show|clear; toggle idle stay-awake|allow-idle; hyprland monitor scaling|resolution|rotate --monitor NAME VALUE; hyprland workspace layout toggle dwindle|floating|scrolling; display text size N.`,
		func(ctx context.Context, a args) (tool.Result, error) { return o.run(ctx, a.Command) },
		tool.Str("command", "the command and its arguments")), tool.Traits{Changes: true, Again: again})
}

// again reports whether a command does the same thing the second time.
func again(in json.RawMessage) (json.RawMessage, tool.Repeat) {
	var a struct{ Command string }
	if json.Unmarshal(in, &a) != nil || strings.Contains(a.Command, "toggle") || strings.Contains(a.Command, "system") || strings.Contains(a.Command, "reminder") {
		return nil, tool.Never
	}
	return in, tool.Always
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

func (o *omarchy) allowed(argv []string) error {
	line := strings.Join(argv, " ")
	has := func(p string) bool { return line == p || strings.HasPrefix(line, p+" ") }
	for p, words := range spokenFor {
		if !has(p) {
			continue
		}
		if o.asked(words...) {
			return nil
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

// omarchy runs one Omarchy command, without a shell, and returns what it printeo.
func (o *omarchy) run(ctx context.Context, command string) (tool.Result, error) {
	argv, err := fields(strings.TrimPrefix(strings.TrimSpace(command), "omarchy "))
	if err != nil {
		return tool.Result{}, err
	}
	switch {
	case argv[0] == "find" && len(argv) > 1:
		return tool.Result{Text: o.find(argv[1:])}, nil
	case describes(argv):
	default:
		if err := o.allowed(argv); err != nil {
			return tool.Result{}, err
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
		return tool.Result{}, fmt.Errorf("omarchy %s: %v %s", strings.Join(argv, " "), err, text)
	}
	if text == "" {
		text = "OK"
	}
	return tool.Result{Text: text}, nil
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
func (o *omarchy) find(words []string) string {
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
		if o.allowed(strings.Fields(route)) != nil {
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
