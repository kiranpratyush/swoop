package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"swoop/internal/loop"
)

// agyMind asks a Gemini model through Google's agy CLI. That is an agent of its own, with
// tools that cannot be removed, so every kind of action is denied to it and it lives in an
// empty directory. It takes text only; see sighted.
type agyMind struct {
	model, prompt, dir string
	turn               chan struct{} // held while a question is being answered

	mu     sync.Mutex
	proc   *agyProc
	size   int64    // tokens in the conversation
	recent []string // the last questions, in short, and answers
	fresh  bool     // the process has not been told anything yet
}

type agyProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   chan agyResult // one for each question, closed when the process ends
	errs  *tail
}

type agyResult struct {
	Status, Response, Error string
	size                    int64
}

const agyDenied = `{"permissions":{"allow":[],"ask":[],"deny":["command(*)","read_file(*)","write_file(*)","read_url(*)","execute_url(*)","mcp(*)","browser(*)"]}}`

func NewAgyMind(model, prompt string) (loop.Mind, error) {
	if _, err := exec.LookPath("agy"); err != nil {
		return nil, fmt.Errorf("model %q needs Google's agy CLI", model)
	}
	dir, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "swoop-")
	if err != nil {
		return nil, err
	}
	return &agyMind{model: model, prompt: prompt, dir: dir, turn: make(chan struct{}, 1)}, nil
}

func (m *agyMind) start() (*agyProc, error) {
	c := exec.Command("agy", "--model", m.model, "--sandbox", "--settings", agyDenied, "--disable-slash-commands",
		"--input-format", "stream-json", "--output-format", "stream-json", "-p=")
	c.Dir = m.dir
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &agyProc{cmd: c, stdin: in, out: make(chan agyResult, 16), errs: &tail{}}
	c.Stderr = p.errs
	if err := c.Start(); err != nil {
		return nil, err
	}
	go func() {
		defer close(p.out)
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 1<<24)
		size := int64(0)
		for lines.Scan() {
			var e struct {
				Event  string
				Result agyResult
				Step   struct {
					Usage struct {
						In     int64 `json:"input_tokens"`
						Cached int64 `json:"cache_read_tokens"`
					}
				} `json:"step_update"`
			}
			if json.Unmarshal(lines.Bytes(), &e) != nil {
				continue
			}
			if u := e.Step.Usage; u.In+u.Cached > 0 {
				size = u.In + u.Cached
			}
			if e.Event == "result" {
				e.Result.size = size
				p.out <- e.Result
			}
		}
	}()
	return p, nil
}

func (p *agyProc) kill() {
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	p.cmd.Wait()
}

func (m *agyMind) running() (*agyProc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc == nil {
		p, err := m.start()
		if err != nil {
			return nil, err
		}
		m.proc, m.fresh = p, true
	}
	return m.proc, nil
}

func (m *agyMind) drop(p *agyProc) {
	m.mu.Lock()
	mine := m.proc == p
	if mine {
		m.proc, m.size = nil, 0
	}
	m.mu.Unlock()
	if mine {
		p.kill()
	}
}

func (m *agyMind) Warm(context.Context) error {
	_, err := m.running()
	return err
}

func (m *agyMind) Close() {
	m.mu.Lock()
	p := m.proc
	m.mu.Unlock()
	if p != nil {
		m.drop(p)
	}
	os.RemoveAll(m.dir)
}

// Rest replaces a conversation that has grown long, between requests.
func (m *agyMind) Rest() {
	m.mu.Lock()
	p, long := m.proc, m.size > tooLong
	m.mu.Unlock()
	if long && len(m.turn) == 0 {
		m.drop(p)
		go m.running()
	}
}

func (m *agyMind) Ask(ctx context.Context, question string, _ []byte) (string, error) {
	select {
	case m.turn <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	p, err := m.running()
	if err != nil {
		<-m.turn
		return "", err
	}
	text := question
	m.mu.Lock()
	if m.fresh {
		text = m.prompt + "\n\nAnswer in text only, in the forms given above. Never use a tool: you have none.\n\n"
		if len(m.recent) > 0 {
			text += "(Earlier, for reference:\n" + strings.Join(m.recent, "\n") + ")\n\n"
		}
		text += question
		m.fresh = false
	}
	m.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]any{"role": "user", "content": text}})
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		m.drop(p)
		<-m.turn
		return "", fmt.Errorf("the agy CLI exited: %s", p.errs)
	}
	type answer struct {
		text string
		err  error
	}
	got := make(chan answer, 1)
	go func() { // reads to the end even if nobody is waiting, so answers never shift by one
		defer func() { <-m.turn }()
		select {
		case r, ok := <-p.out:
			switch {
			case !ok:
				m.drop(p)
				got <- answer{err: fmt.Errorf("the agy CLI exited: %s", p.errs)}
			case r.Error != "" || strings.TrimSpace(r.Response) == "":
				m.drop(p)
				got <- answer{err: fmt.Errorf("agy: %s %s", r.Status, clip(r.Error, 200))}
			default:
				m.mu.Lock()
				m.size = r.size
				m.recent = append(m.recent, clip(firstLine(question), 300)+" -> "+clip(strings.TrimSpace(r.Response), 300))
				m.recent = m.recent[max(0, len(m.recent)-8):]
				m.mu.Unlock()
				got <- answer{text: strings.TrimSpace(r.Response)}
			}
		case <-time.After(30 * time.Second): // it cannot be interrupted, only replaced
			m.drop(p)
			got <- answer{err: errors.New("agy did not answer")}
		}
	}()
	select {
	case a := <-got:
		return a.text, a.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// sighted lets a mind that only reads text work from a screenshot, by having another
// model write down what is on it. Pages and code come as text and need no such help.
type sighted struct {
	loop.Mind
	eyes loop.Mind
}

const eyesPrompt = `You are the eyes of a planner that cannot see. You get a screenshot and what the planner was asked. Write down what is on the screen, so that the planner can judge as if it saw it: the program, all text and numbers that could matter word for word, whole tables row by row, buttons and links with their labels, what is selected, ticked, greyed out or typed in, dialogs and error messages. Say what is cut off or needs scrolling. Do not answer the question, advise or guess. Plain text, no headings, at most 120 words plus any table that matters.`

// WithEyes gives a text-only mind another to look at screenshots for it.
func WithEyes(blind loop.Mind, look func(prompt string) (loop.Mind, error)) (loop.Mind, error) {
	eyes, err := look(eyesPrompt)
	if err != nil {
		blind.Close()
		return nil, err
	}
	return &sighted{blind, eyes}, nil
}

func (r *sighted) Warm(ctx context.Context) error {
	go r.eyes.Warm(ctx)
	return r.Mind.Warm(ctx)
}

func (r *sighted) Close() { r.eyes.Close(); r.Mind.Close() }

func (r *sighted) Rest() {
	for _, m := range []loop.Mind{r.Mind, r.eyes} {
		if x, ok := m.(loop.Rester); ok {
			x.Rest()
		}
	}
}

func (r *sighted) Ask(ctx context.Context, question string, jpeg []byte) (string, error) {
	if jpeg != nil {
		t0 := time.Now()
		seen, err := r.eyes.Ask(ctx, "The planner was asked: "+clip(question, 1500), jpeg)
		if err != nil {
			return "", fmt.Errorf("reading the screen for the planner: %w", err)
		}
		if os.Getenv("SWOOP_DEBUG") != "" { // how much of the wait is the reading
			fmt.Fprintf(os.Stderr, "  eyes: %.1fs, %d characters\n", time.Since(t0).Seconds(), len(seen))
		}
		question += "\n\nWhat the screenshot shows, written down by another model since you cannot see it:\n" + seen
	}
	return r.Mind.Ask(ctx, question, nil)
}
