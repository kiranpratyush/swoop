package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"swoop/internal/agents"
	"swoop/internal/setup"
	"swoop/internal/voice"
	"swoop/vscode"
)

// agent is a program on this computer whose models swoop can use.
type agent struct {
	name, command string
	settings      map[string]string // what the settings file says to use it
	planner       string            // the model it offers to plan beside another that acts, if any
	signIn        string            // what the user does to sign in
	signedIn      func(ctx context.Context, path string) bool
	get           string // where it comes from
}

var models = []agent{
	{name: "Claude Code", command: "claude", signIn: "run: claude", get: "https://claude.com/claude-code",
		settings: map[string]string{"executor": "claude-haiku-5-5", "planner": "claude-sonnet-5-6", "triage": "claude-haiku-5-5", "advisor": "claude-opus-5-6"},
		signedIn: func(ctx context.Context, path string) bool {
			b, _ := exec.CommandContext(ctx, path, "auth", "status").Output()
			var s struct{ LoggedIn bool }
			return json.Unmarshal(b, &s) == nil && s.LoggedIn
		}},
	{name: "GitHub Copilot", command: "copilot", signIn: "run: copilot, then /login", get: "https://github.com/github/copilot-cli",
		settings: map[string]string{"executor": "copilot", "planner": "copilot", "triage": "copilot", "advisor": "off"},
		signedIn: func(ctx context.Context, _ string) bool {
			if os.Getenv("COPILOT_GITHUB_TOKEN") != "" || exec.CommandContext(ctx, "gh", "auth", "token").Run() == nil {
				return true
			}
			home, _ := os.UserHomeDir()
			_, err := os.Stat(filepath.Join(home, ".copilot", "config.json"))
			return err == nil
		}},
	{name: "Gemini, through Google's agy", command: "agy", signIn: "run: agy", get: "https://antigravity.google", planner: "gemini-helium-low",
		settings: map[string]string{"executor": "gemini-4-neon-low", "planner": "gemini-helium-low", "triage": "gemini-4-neon-low", "advisor": "off"}},
}

type found struct {
	agent
	ready bool
}

// locate has the user say where each agent is. What the settings say, or else what is in the
// PATH, is only offered. It returns those that can run swoop's models, and the settings.
func (g guide) locate() (out []found, set map[string]string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	set = map[string]string{}
	g.say("  swoop uses only the agents you name here. Enter takes what is in brackets; none leaves one out.")
	for _, a := range append(slices.Clone(models), agent{name: "OpenCode, for work you hand over", command: "opencode"}) {
		path, args := "none", ""
		if now, err := agents.Get(a.command); err == nil {
			path = now.Path
			for _, x := range now.Args {
				args += ` "` + x + `"`
			}
		} else if at, err := exec.LookPath(a.command); err == nil {
			if at, err = filepath.Abs(at); err == nil {
				path = at
			}
		}
		for {
			said := strings.Trim(g.ask(a.name+":", path), `"`)
			if said == "none" {
				break
			}
			line := `"` + said + `"` + args
			err := agents.Set(a.command + "=" + line)
			var is agents.Agent
			if err == nil {
				is, err = agents.Get(a.command)
			}
			if err != nil {
				g.say("  %v", err)
				if path = "none"; g.in == nil {
					break
				}
				continue
			}
			set["agent."+a.command] = line
			if a.settings != nil {
				out = append(out, found{a, a.signedIn == nil || a.signedIn(ctx, is.Path)})
			}
			break
		}
	}
	return out, set
}

// guide talks to the person in front of the terminal. Without one, every question gets
// its default answer.
type guide struct {
	in  *bufio.Reader // nil: nobody is there
	out io.Writer
}

func (g guide) say(format string, a ...any) { fmt.Fprintf(g.out, format+"\n", a...) }

func (g guide) ask(question, preset string) string {
	fmt.Fprintf(g.out, "  %s [%s] ", question, preset)
	if g.in == nil {
		fmt.Fprintln(g.out)
		return preset
	}
	s, _ := g.in.ReadString('\n')
	if s = strings.TrimSpace(s); s == "" {
		return preset
	}
	return s
}

func (g guide) yes(question string, preset bool) bool {
	shown := map[bool]string{true: "Y/n", false: "y/N"}[preset]
	a := g.ask(question, shown)
	return a == shown && preset || a != shown && strings.HasPrefix(strings.ToLower(a), "y")
}

// choose settles which agents do the work and returns the settings for it.
func (g guide) choose(all []found) map[string]string {
	for _, a := range all {
		state := "ready"
		if !a.ready {
			state = "not signed in yet; " + a.signIn
		}
		g.say("  %s: %s", a.name, state)
	}
	if len(all) == 0 {
		g.say("  swoop needs one of these to act. Install one, sign in, and run swoop setup again:")
		for _, a := range models {
			g.say("    %-28s %s", a.name, a.get)
		}
		return nil
	}
	n := 0
	for i, a := range all { // the first that is known to be ready
		if a.ready && a.signedIn != nil {
			n = i
			break
		}
	}
	if len(all) > 1 {
		for i, a := range all {
			g.say("    %d  %s", i+1, a.name)
		}
		if k, err := strconv.Atoi(g.ask("Which one should do the work?", strconv.Itoa(n+1))); err == nil && k >= 1 && k <= len(all) {
			n = k - 1
		}
	}
	set := map[string]string{}
	for k, v := range all[n].settings {
		set[k] = v
	}
	for i, a := range all {
		if i != n && a.planner != "" && g.yes("Let "+a.name+", do the planning? What is on your screen then goes to Google too.", false) {
			set["planner"] = a.planner
		}
	}
	g.say("  using %s", all[n].name)
	if !all[n].ready {
		g.say("  Sign in to it before you start swoop: %s", strings.TrimPrefix(all[n].signIn, "run: "))
	}
	return set
}

// configure writes settings into the file and leaves the rest of it alone.
func configure(path string, set map[string]string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		b, err = []byte(starter), os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err != nil {
		return err
	}
	s := string(b)
	keys := []string{"executor", "planner", "triage", "advisor"}
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		v, ok := set[k]
		if !ok {
			continue
		}
		line := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(k) + `[ \t]*=.*$`)
		if line.MatchString(s) {
			s = line.ReplaceAllLiteralString(s, k+" = "+v)
		} else {
			s = strings.TrimRight(s, "\n") + "\n" + k + " = " + v + "\n"
		}
	}
	return os.WriteFile(path, []byte(s), 0o600)
}

// prepare is swoop setup: all of it, guided, or one part.
func prepare(what string) error {
	switch what {
	case "voice":
		return setup.Voice(voice.ModelDir(), os.Stdout)
	case "vscode":
		return setup.Code(vscode.Files, os.Stdout)
	case "":
		return onboard()
	}
	return fmt.Errorf("no setup for %q: say voice, vscode, or nothing for all", what)
}

func terminal(f *os.File) bool {
	i, err := f.Stat()
	return err == nil && i.Mode()&os.ModeCharDevice != 0
}

func onboard() error {
	g := guide{out: os.Stdout}
	if terminal(os.Stdin) {
		g.in = bufio.NewReader(os.Stdin)
	}
	g.say("\n  swoop: talk to your computer, and it does the work.\n  It uses your real mouse and keyboard, and it makes mistakes: watch it work.\n")

	g.say("1/4  The agents on this computer")
	path := configPath()
	_, err := os.Stat(path)
	all, where := g.locate()
	if len(where) > 0 {
		if err := configure(path, where); err != nil {
			return err
		}
	}
	set := g.choose(all)
	if set != nil {
		if err == nil && !g.yes("You have settings already. Change the models in them?", true) {
			g.say("  left as they are")
		} else if err := configure(path, set); err != nil {
			return err
		} else {
			g.say("  settings: %s", path)
		}
	}

	g.say("\n2/4  Speech models, so that your voice stays on this computer (about 1 GB)")
	if err := setup.Voice(voice.ModelDir(), os.Stdout); err != nil {
		return err
	}

	g.say("\n3/4  Coding by voice")
	if _, err := exec.LookPath("code"); err != nil {
		g.say("  VS Code was not found. Later: swoop setup vscode")
	} else if g.yes("Add the swoop bridge to VS Code?", true) {
		if err := setup.Code(vscode.Files, os.Stdout); err != nil {
			g.say("  that did not work: %v", err)
		}
	}

	g.say("\n4/4  Your microphone")
	if g.in != nil {
		if err := mics(""); err != nil {
			g.say("  %v", err)
		}
	}

	g.say("\nGood to know")
	g.say("  Web pages: open brave://inspect/#remote-debugging (or chrome://, edge://) once and\n  switch it on. swoop then reads pages instead of looking at them.")
	g.say("  Ctrl+Alt+Enter types to it, Ctrl+Alt+M mutes the microphone, Ctrl+Alt+Backspace stops it.")
	g.say("  Say \"stop\" or move the mouse to halt it.")
	if set == nil {
		g.say("\nAlmost there: install an agent (see above), then start it with: swoop\n")
	} else {
		g.say("\nReady. Start it with: swoop\n")
	}
	return nil
}
