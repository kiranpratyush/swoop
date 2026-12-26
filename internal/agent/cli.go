package agent

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

// cliProc is one warm Claude Code process that takes and returns JSON lines.
type cliProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan cliEvent
}

func startCLI(dir, model, effort, prompt string, extra ...string) (*cliProc, error) {
	args := append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--verbose",
		"--model", model, "--tools", "", "--strict-mcp-config", "--setting-sources", "", "--no-session-persistence", "--system-prompt", prompt}, extra...)
	env := append(os.Environ(), "CLAUDE_CODE_ENABLE_FINE_GRAINED_TOOL_STREAMING=1", "ENABLE_TOOL_SEARCH=false")
	if effort != "" {
		args = append(args, "--effort", effort)
	} else if strings.Contains(model, "haiku") {
		env = append(env, "MAX_THINKING_TOKENS=0")
	} else {
		args = append(args, "--effort", "low")
	}
	cmd := exec.Command("claude", args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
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
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &cliProc{cmd: cmd, stdin: in, events: make(chan cliEvent, 1024)}
	var raw io.Reader = out
	if path := os.Getenv("SWOOP_DEBUG"); path != "" { // the CLI's raw output, for bug hunting
		if f, err := os.OpenFile(path+"."+model, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			raw = io.TeeReader(out, f)
		}
	}
	go read(raw, errs, p.events)
	return p, nil
}

func (p *cliProc) kill() {
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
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
	for _, t := range texts {
		content = append(content, map[string]any{"type": "text", "text": t})
	}
	if jpeg != nil {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)}})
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

func read(r io.Reader, errs *tail, out chan<- cliEvent) {
	defer close(out)
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		var e cliEvent
		if json.Unmarshal(line, &e) == nil && (e.Type == "stream_event" || e.Type == "result") {
			out <- e
		}
		if err != nil {
			out <- cliEvent{err: fmt.Errorf("the claude CLI exited: %s", errs)}
			return
		}
	}
}
