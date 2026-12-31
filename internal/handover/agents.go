package handover

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"swoop/internal/acp"
	"swoop/internal/agents"
)

// kind is a program with a harness of its own for coding and other long work. It uses the
// user's own settings, sign-in and rules there. None is ever told to skip its permissions:
// what it may not do by itself, it asks the user for, through swoop.
type kind struct {
	name  string // the settings' name for it begins with this
	title string // as the user knows it
	args  func(o order) []string
	talk  func(l *acp.Lines, h host, o order) (reply string, err error)
	// halt is what to send so that it stops, if ending the program may not be enough: OpenCode
	// can leave the work to a server that goes on.
	halt func(session string) any
	open string // the command with which the user goes on with a session by themselves
}

// agent is one of them, as the settings have it.
type agent struct {
	kind
	name string
	at   agents.Agent
}

// order is what an agent is to do.
type order struct {
	task    string
	folder  string
	session string // an earlier one to go on with; may be empty
	picture []byte // a JPEG of the user's screen; may be nil
	careful bool   // ask the user about everything, not only what seems risky
}

// host is what an agent can turn to while it works. Both wait for the user.
type host interface {
	// opened tells which session it is.
	opened(session string)
	// step notes what it is doing, for the user to see.
	step(what string)
	// tells sets how the agent is told more while it works; nil when it no longer can be.
	tells(func(text string) error)
	// permit returns nil if the user allows it, else why not.
	permit(what, text string) error
	// ask returns the user's answer to a question.
	ask(question string) (string, error)
}

var errNobody = errors.New("nobody can answer now: decide it yourself, and say what you decided")

func speaksACP(o acpOptions, args ...string) (func(order) []string, func(*acp.Lines, host, order) (string, error)) {
	return func(order) []string { return args }, func(l *acp.Lines, h host, j order) (string, error) { return talkACP(l, h, j, o) }
}

var known = func() []kind {
	all := []kind{
		{name: "claude", title: "Claude Code", args: claudeArgs, talk: talkClaude, open: "claude --resume "},
		{name: "agy", title: "agy", open: "agy --conversation "},
		{name: "opencode", title: "OpenCode", open: "opencode --session "},
		{name: "copilot", title: "Copilot", open: "copilot --resume="},
	}
	all[1].args, all[1].talk = speaksACP(acpOptions{setting: "mode", usual: "auto", careful: "default"}, "acp")
	all[2].args, all[2].talk = speaksACP(acpOptions{}, "acp")
	all[3].args, all[3].talk = speaksACP(acpOptions{setting: "allow_all", usual: "auto", careful: "off", notices: true}, "--acp", "--no-auto-update")
	for i := range all[1:] {
		all[i+1].halt = acp.Cancel
	}
	return all
}()

// configured is the agents that the settings name: one of those above, or such a one with more
// to its name, as copilot-wsl, or any other that speaks ACP once it is started.
func configured() (out []agent) {
	for _, a := range agents.All() {
		first, more, _ := strings.Cut(a.Name, "-")
		i := slices.IndexFunc(known, func(k kind) bool { return k.name == first })
		k := kind{name: a.Name, title: a.Name, halt: acp.Cancel}
		if i >= 0 {
			if k = known[i]; more != "" {
				k.title += " (" + more + ")"
			}
		} else {
			k.args, k.talk = speaksACP(acpOptions{})
		}
		out = append(out, agent{kind: k, name: a.Name, at: a})
	}
	return out
}

// pick is the agent for a folder if the user named none: one in WSL for a folder there.
func pick(all []agent, folder string) agent {
	distro, _ := agents.Inside(folder)
	for _, a := range all {
		if a.at.WSL == (distro != "") {
			return a
		}
	}
	return all[0]
}

// roaming is the agent for a project that is somewhere: the one the user named, or the first.
// If there is the same in WSL, that one, as it sees the disks of Windows too.
func roaming(all []agent, name string) (agent, error) {
	i := 0
	if name != "" {
		if i = slices.IndexFunc(all, func(a agent) bool { return a.name == name }); i < 0 {
			return agent{}, fmt.Errorf("the settings have no agent called %s", name)
		}
	}
	if k := slices.IndexFunc(all, func(a agent) bool { return a.at.WSL && a.kind.name == all[i].kind.name }); k >= 0 && !all[i].at.WSL {
		i = k
	}
	return all[i], nil
}

// about words what an agent wants to do so that the user can judge it: a command as it is, for
// a file its name and how much is written, and anything else with all that is given to it.
func about(sort, name, folder string, input json.RawMessage) (what, text string) {
	var in struct {
		Command, CommandLine, Cwd                       string
		File_Path, FilePath, Path, TargetFile, FileName string
		Content, New_String                             string
	}
	json.Unmarshal(input, &in)
	if c := in.Command + in.CommandLine; c != "" && (sort == "execute" || sort == "") {
		if in.Cwd != "" && in.Cwd != folder {
			c = "in " + in.Cwd + ":\n" + c
		}
		return "run a command", c
	}
	for _, f := range []string{in.File_Path, in.FilePath, in.Path, in.TargetFile, in.FileName} {
		if f != "" && sort == "edit" {
			f = strings.TrimPrefix(f, folder+"/")
			if s := in.Content + in.New_String; s != "" {
				f += fmt.Sprintf(" (%d lines)", strings.Count(strings.TrimRight(s, "\n"), "\n")+1)
			}
			return "change a file", f
		}
	}
	text = name
	if s := strings.TrimSpace(string(input)); s != "" && s != "null" && s != "{}" {
		text += "\n" + s
	}
	return "do this", text
}
