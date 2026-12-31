package model

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/agents"
	"swoop/internal/proc"
)

// process is a CLI that is kept warm and takes one message after another.
type process interface {
	say(jpeg []byte, sounds [][]byte, texts ...string) error // the sound is left out if it cannot listen
	interrupt() error                                        // the current message still ends with a result
	show(pics []picture) bool                                // while the tool runs; false if its result can hold them
	stream() <-chan cliEvent
	kill()
	warm() bool // ready to answer at once
}

// picture is one that the model gets to see after its actions.
type picture struct {
	about string
	jpeg  []byte
}

// actor is where a CLI finds its one tool; nil for one that only thinks.
type actor struct {
	url, token string
	schema     []byte // of the tool, for a CLI that does not show it to the model
}

// program is a CLI that swoop can run models through, on the user's own subscription. All
// that the rest of swoop has to know of it is here, so that one can be taken out by deleting
// its file and its place in programs.
type program struct {
	command, get string // what the settings call it, and how to come by it
	runs         func(model string) bool
	start        func(cli command, dir, model, effort, prompt string, act *actor) (process, error)
	room         int64    // tokens after which a conversation is worth restarting
	grid         bool     // its models see places on a grid, not in pixels
	listens      bool     // its models may take sound
	usage        []string // arguments with which it shows what is left of the plan
}

// command makes what starts the CLI, from where the settings say it is.
type command func(dir string, args ...string) *exec.Cmd

// programs are asked in this order; Claude Code takes what is left.
var programs = []program{copilot, agy, claudeCode}

var claudeCode = program{
	command: "claude", get: "https://claude.com/claude-code",
	runs: func(string) bool { return true }, start: startClaude, room: tooLong,
}

func programFor(model string) program {
	return programs[slices.IndexFunc(programs, func(p program) bool { return p.runs(model) })]
}

// Program names the CLI that runs a model. If only is set there is no other way to it;
// Claude's models can also be had from the API.
func Program(model string) (command string, only bool) {
	p := programFor(model)
	return p.command, p.command != "claude"
}

// Listens reports whether a model may take sound. Its CLI has the last word.
func Listens(model string) bool { return programFor(model).listens }

// Usage is the command that shows what is left of the plan a model runs on, if there is one.
func Usage(model string) (name string, c *exec.Cmd) {
	p := programFor(model)
	a, err := agents.Get(p.command)
	if p.usage == nil || err != nil || a.WSL {
		return "", nil
	}
	c, _ = a.Command("", p.usage...)
	return p.command, c
}

// startCLI starts the CLI that a model needs.
func startCLI(dir, model, effort, prompt string, act *actor) (process, error) {
	p := programFor(model)
	a, err := agents.Get(p.command)
	if err != nil {
		return nil, fmt.Errorf("model %q needs the %s CLI (%s): %w", model, p.command, p.get, err)
	}
	if a.WSL { // it would not reach swoop's tool, nor find the files made for it
		return nil, fmt.Errorf("model %q: agent.%s is in WSL, which works only for handing work over. Name it agent.%s-wsl, and give agent.%s one on Windows", model, a.Name, a.Name, a.Name)
	}
	return p.start(func(dir string, args ...string) *exec.Cmd {
		c, _ := a.Command(dir, args...)
		return c
	}, dir, model, effort, prompt, act)
}

// child is what all of them have in common: a process that is kept running, spoken to in
// JSON lines, and followed through events in the form that Claude Code gives them.
type child struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	errs   *tail
	events chan cliEvent
	born   time.Time
}

// launch starts cmd in dir and gives what it writes.
func launch(cmd *exec.Cmd, dir, model string) (c child, out io.Reader, err error) {
	cmd.Dir = dir
	c = child{cmd: cmd, errs: &tail{}, events: make(chan cliEvent, 1024), born: time.Now()}
	cmd.Stderr = c.errs
	if c.stdin, err = cmd.StdinPipe(); err != nil {
		return c, nil, err
	}
	if out, err = cmd.StdoutPipe(); err != nil {
		return c, nil, err
	}
	if err := proc.Tether(cmd); err != nil {
		return c, nil, err
	}
	if path := os.Getenv("SWOOP_DEBUG"); path != "" { // the CLI's raw output, for bug hunting
		if f, err := os.OpenFile(path+"."+strings.ReplaceAll(model, "/", "-"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			out = io.TeeReader(out, f)
		}
	}
	return c, out, nil
}

func (c *child) stream() <-chan cliEvent { return c.events }

// warm goes by the time: Claude Code does not say when it is ready.
func (c *child) warm() bool { return time.Since(c.born) > 3*time.Second }

func (c *child) show([]picture) bool { return false }

func (c *child) kill() {
	proc.Kill(c.cmd)
	go func() { // the reader must not be left blocked on a full channel
		for range c.events {
		}
	}()
	c.cmd.Wait()
}

// cliProc is one warm Claude Code process.
type cliProc struct{ child }

func startClaude(cli command, dir, model, effort, prompt string, act *actor) (process, error) {
	var extra []string
	if act != nil {
		// The token goes in a private file: command lines are visible to every process.
		conf, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"swoop": map[string]any{
			"type": "http", "url": act.url, "headers": map[string]string{"Authorization": "Bearer " + act.token},
		}}})
		path := filepath.Join(dir, "mcp.json")
		if err := os.WriteFile(path, conf, 0o600); err != nil {
			return nil, err
		}
		extra = []string{"--mcp-config", path, "--allowedTools", toolName}
	}
	args := append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--verbose",
		"--model", model, "--tools", "", "--strict-mcp-config", "--setting-sources", "", "--no-session-persistence", "--system-prompt", prompt}, extra...)
	env := append(os.Environ(), "CLAUDE_CODE_ENABLE_FINE_GRAINED_TOOL_STREAMING=1", "ENABLE_TOOL_SEARCH=false",
		"MCP_TOOL_TIMEOUT=1200000") // it gives up on a tool after a minute, but the user may be asked, and commands take time
	if effort != "" {
		args = append(args, "--effort", effort)
	} else if strings.Contains(model, "haiku") {
		env = append(env, "MAX_THINKING_TOKENS=0")
	} else {
		args = append(args, "--effort", "low")
	}
	cmd := cli(dir, args...)
	cmd.Env = env
	c, out, err := launch(cmd, dir, model)
	if err != nil {
		return nil, err
	}
	go read(out, c.errs, c.events, model)
	return &cliProc{c}, nil
}

func (p *cliProc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *cliProc) say(jpeg []byte, _ [][]byte, texts ...string) error {
	var content []map[string]any
	if jpeg != nil {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)}})
	}
	for _, t := range texts {
		content = append(content, map[string]any{"type": "text", "text": t})
	}
	return p.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}})
}

func (p *cliProc) interrupt() error {
	return p.send(map[string]any{"type": "control_request", "request_id": rand.Text(), "request": map[string]any{"subtype": "interrupt"}})
}

// tail keeps the end of stderr for error messages.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	t.b = t.b[max(0, len(t.b)-600):]
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

func read(r io.Reader, errs *tail, out chan<- cliEvent, model string) {
	defer close(out)
	paid := 0.0
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		var e cliEvent
		if bytes.Contains(line, []byte("rate_limit_event")) {
			var l struct {
				Info struct {
					Windows struct {
						Five struct{ Utilization float64 } `json:"five_hour"`
						Week struct{ Utilization float64 } `json:"seven_day"`
					} `json:"unifiedWindows"`
				} `json:"rate_limit_info"`
			}
			if w := &l.Info.Windows; json.Unmarshal(line, &l) == nil && w.Five.Utilization+w.Week.Utilization > 0 {
				spent.Lock()
				spent.limits = Limits{w.Five.Utilization, w.Week.Utilization}
				spent.Unlock()
			}
			continue
		}
		if json.Unmarshal(line, &e) == nil && (e.Type == "stream_event" || e.Type == "result") {
			if e.Type == "result" && e.Cost > paid {
				spend(model, e.Cost-paid)
				paid = e.Cost
			}
			out <- e
		}
		if err != nil {
			out <- cliEvent{err: fmt.Errorf("the claude CLI exited: %s", errs)}
			return
		}
	}
}
