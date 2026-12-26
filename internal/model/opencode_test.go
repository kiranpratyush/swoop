package model

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// openMind asks a model through the OpenCode CLI, for comparison only. Its free models are
// meant for its own agent, so that one is used as it is, with every tool denied: 8,000
// tokens of its own instructions and some thinking are part of the times.
type openMind struct {
	dir, model, prompt, id string
	in, cached, out        int64
}

func newOpenMind(t *testing.T, model, prompt string) *openMind {
	if _, err := exec.LookPath("opencode"); err != nil {
		t.Skip("OpenCode is not installed")
	}
	dir := t.TempDir()
	os.WriteFile(dir+"/opencode.json", []byte(`{"permission":{"*":"deny"}}`), 0o600)
	return &openMind{dir: dir, model: model, prompt: prompt + "\n\nAnswer in text only. Never use a tool.\n\n"}
}

func (m *openMind) Warm(context.Context) error { return nil }
func (m *openMind) Close()                     {}

func (m *openMind) run(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "opencode", args...)
	c.Dir = m.dir
	return c.Output()
}

func (m *openMind) Ask(_ context.Context, q string, jpeg []byte) (string, error) {
	args := []string{"run", "-m", m.model, "--format", "json"}
	if m.id != "" {
		args = append(args, "-s", m.id)
	}
	if jpeg != nil {
		os.WriteFile(m.dir+"/screen.jpg", jpeg, 0o600)
		args = append(args, "-f", m.dir+"/screen.jpg")
	}
	out, err := m.run(append(args, "--", m.prompt+q)...)
	m.prompt = ""
	var said strings.Builder
	for _, l := range strings.Split(string(out), "\n") {
		var e struct {
			Type, SessionID string
			Part            struct {
				Text   string
				Tokens struct {
					Input, Output, Reasoning int64
					Cache                    struct{ Read int64 }
				}
			}
			Error struct{ Message string }
		}
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		m.id = e.SessionID
		switch e.Type {
		case "text":
			said.WriteString(e.Part.Text)
		case "error":
			return "", errors.New(e.Error.Message)
		case "step_finish":
			k := e.Part.Tokens
			m.in, m.cached, m.out = m.in+k.Input+k.Cache.Read, m.cached+k.Cache.Read, m.out+k.Output+k.Reasoning
		}
	}
	return strings.TrimSpace(said.String()), err
}

// took is how long the model needed for the last answer, without starting the CLI.
func (m *openMind) took() time.Duration {
	out, _ := m.run("session", "export", m.id)
	var s struct {
		Messages []struct {
			Type string
			Time struct{ Created, Completed int64 }
		}
	}
	json.Unmarshal(out, &s)
	d := time.Duration(0)
	for _, x := range s.Messages {
		if x.Type == "assistant" {
			d = time.Duration(x.Time.Completed-x.Time.Created) * time.Millisecond
		}
	}
	return d
}
