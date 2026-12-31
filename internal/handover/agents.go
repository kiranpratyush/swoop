package handover

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// agent is a program with a harness of its own for coding and other long work. It uses the
// user's own settings, sign-in and rules there. None is ever told to skip its permissions:
// what it may not do by itself, it asks the user for, through swoop.
type agent struct {
	name    string
	title   string // as the user knows it
	command string
	args    func(o order) []string
	talk    func(w *wire, h host, o order) (reply string, err error)
	// halt is what to send so that it stops, if ending the program may not be enough: OpenCode
	// can leave the work to a server that goes on.
	halt func(session string) any
	open string // the command with which the user goes on with a session by themselves
}

// order is what an agent is to do.
type order struct {
	task    string
	folder  string
	session string // an earlier one to go on with; may be empty
	careful bool   // ask the user about everything, not only what seems risky
}

// host is what an agent can turn to while it works. Both wait for the user.
type host interface {
	// opened tells which session it is.
	opened(session string)
	// permit returns nil if the user allows it, else why not.
	permit(what, text string) error
	// ask returns the user's answer to a question.
	ask(question string) (string, error)
}

var errNobody = errors.New("nobody can answer now: decide it yourself, and say what you decided")

func speaksACP(o acpOptions, args ...string) (func(order) []string, func(*wire, host, order) (string, error)) {
	return func(order) []string { return args }, func(w *wire, h host, j order) (string, error) { return talkACP(w, h, j, o) }
}

var known = func() []agent {
	all := []agent{
		{name: "claude", title: "Claude Code", command: "claude", args: claudeArgs, talk: talkClaude, open: "claude --resume "},
		{name: "agy", title: "agy", command: "agy", open: "agy --conversation "},
		{name: "opencode", title: "OpenCode", command: "opencode", open: "opencode --session "},
		{name: "copilot", title: "Copilot", command: "copilot", open: "copilot --resume="},
	}
	all[1].args, all[1].talk = speaksACP(acpOptions{setting: "mode", usual: "auto", careful: "default"}, "acp")
	all[2].args, all[2].talk = speaksACP(acpOptions{}, "acp")
	all[3].args, all[3].talk = speaksACP(acpOptions{setting: "allow_all", usual: "auto", careful: "off", notices: true}, "--acp", "--no-auto-update")
	for i := range all[1:] {
		all[i+1].halt = func(session string) any {
			return map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": session}}
		}
	}
	return all
}()

func installed() (out []agent) {
	for _, a := range known {
		if _, err := exec.LookPath(a.command); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// wire carries JSON, one message to a line, to a program and back.
type wire struct {
	mu  sync.Mutex
	in  io.Writer
	out *bufio.Reader
}

func (w *wire) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.in.Write(append(b, '\n'))
	return err
}

// next reads a message into v, passing over lines that are none.
func (w *wire) next(v any) error {
	for {
		b, err := w.out.ReadBytes('\n')
		if json.Unmarshal(b, v) == nil {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// about words what an agent wants to do so that the user can judge it: a command as it is, for
// a file its name and how much is written, and anything else with all that is given to it.
func about(kind, name, folder string, input json.RawMessage) (what, text string) {
	var in struct {
		Command, CommandLine, Cwd                       string
		File_Path, FilePath, Path, TargetFile, FileName string
		Content, New_String                             string
	}
	json.Unmarshal(input, &in)
	if c := in.Command + in.CommandLine; c != "" && (kind == "execute" || kind == "") {
		if in.Cwd != "" && in.Cwd != folder {
			c = "in " + in.Cwd + ":\n" + c
		}
		return "run a command", c
	}
	for _, f := range []string{in.File_Path, in.FilePath, in.Path, in.TargetFile, in.FileName} {
		if f != "" && kind == "edit" {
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
