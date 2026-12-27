package model

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"swoop/internal/proc"
)

// cliProc is one warm Claude Code process that takes and returns JSON lines.
type cliProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan cliEvent
}

// process is a CLI that is kept warm and takes one message after another.
type process interface {
	say(jpeg []byte, texts ...string) error
	interrupt() error // the current message still ends with a result
	stream() <-chan cliEvent
	kill()
}

// actor is where a CLI finds its one tool; nil for one that only thinks.
type actor struct{ url, token string }

// startCLI starts the CLI that a model needs.
func startCLI(dir, model, effort, prompt string, act *actor) (process, error) {
	if name, ok := Copilot(model); ok {
		return startCopilot(dir, name, effort, prompt, act)
	}
	return startClaude(dir, model, effort, prompt, act)
}

func startClaude(dir, model, effort, prompt string, act *actor) (process, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, errors.New("the claude CLI is not installed")
	}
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
	cmd := exec.Command("claude", args...)
	cmd.Dir, cmd.Env = dir, env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errs := &tail{}
	cmd.Stderr = errs
	if err := proc.Tether(cmd); err != nil {
		return nil, err
	}
	p := &cliProc{cmd: cmd, stdin: in, events: make(chan cliEvent, 1024)}
	var raw io.Reader = out
	if path := os.Getenv("SWOOP_DEBUG"); path != "" { // the CLI's raw output, for bug hunting
		if f, err := os.OpenFile(path+"."+model, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			raw = io.TeeReader(out, f)
		}
	}
	go read(raw, errs, p.events, model)
	return p, nil
}

func (p *cliProc) stream() <-chan cliEvent { return p.events }

func (p *cliProc) kill() {
	proc.Kill(p.cmd)
	go func() { // the reader must not be left blocked on a full channel
		for range p.events {
		}
	}()
	p.cmd.Wait()
}

func (p *cliProc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *cliProc) say(jpeg []byte, texts ...string) error {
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
