package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// agyMind asks a model through Google's agy CLI, for comparison only: it takes text but
// no images, and it is an agent of its own with tools that cannot be switched off, so it
// runs sandboxed in an empty directory and nothing is ever approved for it.
type agyMind struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Scanner
	prompt string
	tokens [3]int64 // in, cached, out
}

func newAgyMind(t *testing.T, model, prompt string) *agyMind {
	if _, err := exec.LookPath("agy"); err != nil {
		t.Skip("agy is not installed")
	}
	c := exec.Command("agy", "--model", model, "--sandbox", "--input-format", "stream-json", "--output-format", "stream-json", "-p=")
	c.Dir = t.TempDir()
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	s := bufio.NewScanner(out)
	s.Buffer(nil, 1<<24)
	return &agyMind{cmd: c, in: in, out: s, prompt: prompt + "\n\nAnswer in text only. Never use a tool.\n\n"}
}

func (m *agyMind) Warm(context.Context) error { return nil }
func (m *agyMind) Close()                     { m.in.Close(); m.cmd.Process.Kill(); m.cmd.Wait() }

func (m *agyMind) Ask(_ context.Context, q string, _ []byte) (string, error) {
	b, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]any{"role": "user", "content": m.prompt + q}})
	m.prompt = ""
	if _, err := m.in.Write(append(b, '\n')); err != nil {
		return "", err
	}
	for m.out.Scan() {
		if os.Getenv("SWOOP_DEBUG") != "" {
			os.Stderr.WriteString(clip(m.out.Text(), 400) + "\n")
		}
		var e struct {
			Event  string
			Result struct {
				Status, Response, Error string
				Usage                   struct {
					In     int64 `json:"input_tokens"`
					Out    int64 `json:"output_tokens"`
					Think  int64 `json:"thinking_tokens"`
					Cached int64 `json:"cache_read_tokens"`
				}
			}
		}
		if json.Unmarshal(m.out.Bytes(), &e) != nil || e.Event != "result" {
			continue
		}
		u := e.Result.Usage
		m.tokens = [3]int64{m.tokens[0] + u.In, m.tokens[1] + u.Cached, m.tokens[2] + u.Out + u.Think}
		if e.Result.Error != "" {
			return "", errors.New(e.Result.Error)
		}
		return strings.TrimSpace(e.Result.Response), nil
	}
	return "", errors.New("agy ended")
}
