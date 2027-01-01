package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"swoop/internal/dirs"
)

func configPath() string {
	return filepath.Join(dirs.Config(), "swoop", "config")
}

const starter = `# swoop settings, read at every start. Any flag of swoop works here (see swoop -h),
# written as name = value. Flags on the command line win over this file.

# Where the agents are that swoop may use, by their full paths. "swoop setup" fills this in.
# claude, copilot and agy can run the models below, and take work that you hand over.
# agent.claude = ~/.local/bin/claude
# On Windows also in WSL, to hand over work on projects there:
# agent.claude-wsl = wsl: ~/.local/bin/claude
# Work can also go to opencode, or any agent that speaks ACP, started as it needs to be:
# agent.goose = ~/.local/bin/goose acp

# Acts on the screen. Speed matters most here.
executor = claude-haiku-5-5

# Plans and checks beside it, for requests that need judgement. The most expensive part:
# claude-haiku-5-5 is far cheaper but misses more; off is cheapest.
planner = claude-sonnet-5-6

# Any of these can also be copilot or copilot/MODEL, through GitHub's Copilot CLI, or a
# Gemini model such as gemini-4-neon-low, through Google's agy CLI.

# Decides whether the planner is needed at all. off: always ask the planner.
triage = claude-haiku-5-5

# Asked only when the other two are stuck.
advisor = claude-opus-5-6

# How long you may pause within a sentence before it counts as finished. Raise it if you
# are cut off while thinking. Known commands such as "next song" do not wait for it.
patience = 800ms

# true keeps recordings of what you say on this machine
# only: the last 500. They show which words are misheard. "swoop voice" lists them.
record = false

# true lets the model hear what you say instead of only reading it, which gets more of it
# right. It sends recordings of your voice to the provider, and only works if a Gemini model
# is the executor. One of them does it all, and fastest: planner, triage and advisor off.
# hear = true

# Leaves out tools you do not want: any of draw, code, browser, handover
# and commands, and the MCP servers named in mcp.json, which is beside this file.
# without = draw, handover

# true: swoop runs commands and types into terminals without asking you. "swoop trust"
# switches that while it runs.
# trust = true

# Shortcuts that work anywhere while swoop runs: open the line to type in, microphone off
# and on, and end what it is doing. off for none.
key-type = ctrl+alt+enter
key-mute = ctrl+alt+m
key-stop = ctrl+alt+backspace

# DeepSeek, for any of these, needs DEEPSEEK_API_KEY in the environment. Your screen
# is then sent to DeepSeek.
# planner = deepseek/deepseek-flash
`

// loadConfig sets flags from the file. A missing file is fine; a mistake in it is not.
func loadConfig(path string, flags *flag.FlagSet) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for i, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		name, value, ok := strings.Cut(l, "=")
		if !ok {
			return fmt.Errorf("%s:%d: want name = value", path, i+1)
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if who, ok := strings.CutPrefix(name, "agent."); ok {
			name, value = "agent", who+"="+value
		}
		if err := flags.Set(name, value); err != nil {
			return fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
	}
	return nil
}

func showConfig(w io.Writer, path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		b, err = []byte(starter), os.WriteFile(path, []byte(starter), 0o600)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n\n%s", path, b)
	return err
}
