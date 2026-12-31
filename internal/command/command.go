// Package command is the plugin that runs commands: directly, not by typing into a
// terminal, so that swoop knows what runs, the user is asked about exactly that, and the
// output comes back as text.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"swoop/internal/plugin"
	"swoop/internal/proc"
	"swoop/internal/tool"
)

type Plugin struct{}

func New() Plugin { return Plugin{} }

func (Plugin) Name() string { return "commands" }

type input struct {
	Command string
	Folder  string
	Seconds int
}

const (
	usual   = 60 * time.Second
	longest = 10 * time.Minute
)

func (Plugin) Tools(plugin.Host) []tool.Tool {
	return []tool.Tool{tool.With(tool.New("run", "Run a command and get its output.", `
- run carries out a command (`+shellName+`) without a terminal, and gives you its output and exit code. Use it whenever a command is the quickest way: files, search, git, builds, tests, system information. Never open a terminal and type into it for that.
  Every command is shown to the user, who allows or refuses it; swoop asks by itself, so do not ask first in words. Keep each one short and plain enough to judge at a glance, with full names rather than tricks, and put what belongs together into one. Do not repeat or rephrase what was refused.
  folder is where it runs: give it whenever the request is about a project, such as the folder VS Code has open. Nothing can be typed into a command, so use options that do not ask (--yes). It ends after `+fmt.Sprint(int(usual.Seconds()))+` seconds unless seconds says otherwise, and so does what it leaves running in the background.`,
		run, tool.Str("command", "the command"), tool.Str("folder?", "full path; the home folder if left out"), tool.Int("seconds?", "longest time it may take, up to 600")),
		tool.Traits{Changes: true, Quiet: true, Exact: true, Ask: ask})}
}

func ask(raw json.RawMessage) (*tool.Request, error) {
	var a input
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	dir, err := Folder(a.Folder)
	if err != nil {
		return nil, err
	}
	if err := (tool.Request{Text: dir}).Check(); err != nil {
		return nil, fmt.Errorf("the name of the folder: %w", err)
	}
	return &tool.Request{Title: "Run a command", Text: a.Command, Place: dir}, nil
}

// Folder is where a path the model gave really is; the home folder if it gave none.
func Folder(s string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch {
	case s == "" || s == "~":
		s = home
	case strings.HasPrefix(s, "~/"):
		s = filepath.Join(home, s[2:])
	case !filepath.IsAbs(s):
		return "", fmt.Errorf("folder needs a full path, not %q", s)
	}
	if s, err = filepath.EvalSymlinks(s); err != nil { // the user is shown where it really is
		return "", err
	}
	if i, err := os.Stat(s); err != nil || !i.IsDir() {
		return "", fmt.Errorf("%s is not a folder", s)
	}
	return s, nil
}

func run(ctx context.Context, a input) (tool.Result, error) {
	dir, err := Folder(a.Folder)
	if err != nil {
		return tool.Result{}, err
	}
	limit := usual
	if a.Seconds > 0 {
		limit = min(time.Duration(a.Seconds)*time.Second, longest)
	}
	name, args := shell(a.Command)
	c := exec.Command(name, args...)
	c.Dir, c.Env = dir, environment(os.Environ())
	c.WaitDelay = 500 * time.Millisecond // something it started may hold on to the output
	var out output
	c.Stdout, c.Stderr = &out, &out
	if err := proc.Tether(c); err != nil {
		return tool.Result{}, err
	}
	defer proc.Kill(c)
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err = <-done:
	case <-timer.C:
		proc.Kill(c)
		<-done
		return tool.Result{}, fmt.Errorf("ended after %v, before it was through. Its output so far:\n%s", limit, out.String())
	case <-ctx.Done():
		proc.Kill(c)
		<-done
		return tool.Result{}, context.Cause(ctx)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		return tool.Result{}, err
	}
	text := out.String()
	if text == "" {
		text = "(no output)"
	}
	return tool.Result{Text: fmt.Sprintf("exit code %d\n%s", c.ProcessState.ExitCode(), text)}, nil
}

// Variables that commonly hold a password or a key, and those that make a shell run
// something else first. A command that prints its environment would give the former to
// the model; the latter is not in what the user approved.
var withheld = regexp.MustCompile(`(?i)(key|token|secret|passw(or)?d|credentials?)$|^(BASH_ENV|ENV|PROMPT_COMMAND|BASH_FUNC_.*)$`)

func environment(all []string) []string {
	out := []string{"TERM=dumb", "PAGER=cat", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0"}
	for _, kv := range all {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == "TERM" || name == "PAGER" || name == "GIT_PAGER" || name == "GIT_TERMINAL_PROMPT":
		case withheld.MatchString(name):
		default:
			out = append(out, kv)
		}
	}
	return out
}

// output keeps the start and the end of what a command prints, however much that is.
type output struct {
	mu   sync.Mutex
	head []byte
	tail []byte
	lost int
}

const (
	headSize = 3000
	tailSize = 6000
)

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := len(p)
	if room := headSize - len(o.head); room > 0 {
		k := min(room, len(p))
		o.head, p = append(o.head, p[:k]...), p[k:]
	}
	o.tail = append(o.tail, p...)
	if over := len(o.tail) - tailSize; over > 0 {
		o.lost += over
		o.tail = append(o.tail[:0], o.tail[over:]...)
	}
	return n, nil
}

var escapes = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[@-_]|\r`)

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := string(o.head)
	if o.lost > 0 {
		s += fmt.Sprintf("\n… %d bytes left out …\n", o.lost)
	}
	return strings.ToValidUTF8(strings.TrimSpace(escapes.ReplaceAllString(s+string(o.tail), "")), "\uFFFD")
}
