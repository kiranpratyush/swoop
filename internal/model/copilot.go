package model

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"swoop/internal/proc"
)

// copilotProc is one warm GitHub Copilot CLI, spoken to in the Agent Client Protocol: JSON
// lines over its standard input and output. Of its own many tools it is given none.
type copilotProc struct {
	cmd    *exec.Cmd
	events chan cliEvent
	errs   *tail
	model  string

	ready  chan struct{} // closed once there is a session, or never will be
	broken error         // why there is none

	mu      sync.Mutex // guards writing and the fields below
	stdin   io.WriteCloser
	next    int
	waiting map[int]func(json.RawMessage, error)
	session string
	keeps   string // where the CLI leaves its record of the session; empty if in a home that goes with us
	prompt  string // told with the first message: the protocol has no other place for it
	text    strings.Builder
}

// Copilot reports whether a model is one that GitHub's Copilot CLI is to run, written as
// copilot, for its own choice, or copilot/model.
func Copilot(model string) (name string, ok bool) {
	if model == "copilot" {
		return "", true
	}
	return strings.CutPrefix(model, "copilot/")
}

func startCopilot(dir, model, effort, prompt string, act *actor) (process, error) {
	if _, err := exec.LookPath("copilot"); err != nil {
		return nil, errors.New("GitHub's copilot CLI is not installed: npm install -g @github/copilot, then copilot login")
	}
	args := []string{"--acp", "--available-tools", "swoop-act", "--allow-tool", "swoop", "--disable-builtin-mcps",
		"--no-custom-instructions", "--no-ask-user", "--no-auto-update", "--log-level", "none"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--reasoning-effort", effort)
	}
	cmd := exec.Command("copilot", args...)
	env, keeps := copilotEnv(dir)
	cmd.Dir, cmd.Env = dir, env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &copilotProc{cmd: cmd, stdin: in, events: make(chan cliEvent, 1024), errs: &tail{}, model: "copilot/" + model,
		ready: make(chan struct{}), waiting: map[int]func(json.RawMessage, error){}, prompt: prompt, keeps: keeps}
	cmd.Stderr = p.errs
	if err := proc.Tether(cmd); err != nil {
		return nil, err
	}
	go p.read(out)
	servers := []any{}
	if act != nil {
		servers = append(servers, map[string]any{"type": "http", "name": "swoop", "url": act.url,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + act.token}}})
	}
	opened := func(r json.RawMessage, err error) {
		var s struct {
			SessionID     string
			ConfigOptions []copilotOption
		}
		if err == nil {
			err = json.Unmarshal(r, &s)
		}
		p.mu.Lock()
		p.session, p.broken = s.SessionID, err
		p.mu.Unlock()
		if id, least := leastEffort(s.ConfigOptions, act != nil); err == nil && effort == "" && id != "" {
			p.call("session/set_config_option", map[string]any{"sessionId": s.SessionID, "configId": id, "value": least},
				func(json.RawMessage, error) { close(p.ready) }) // if it will not, it is only slower
			return
		}
		close(p.ready)
	}
	p.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, func(_ json.RawMessage, err error) {
		if err != nil {
			opened(nil, err)
			return
		}
		p.call("session/new", map[string]any{"cwd": dir, "mcpServers": servers}, opened)
	})
	return p, nil
}

type copilotOption struct {
	ID, Category string
	Options      []struct{ Value string }
}

// leastEffort finds the setting for how much a model thinks, and the least that it offers:
// left to itself Copilot takes medium, which costs a second or more at every turn. A model
// that plans should think a little. Which levels there are differs by model, and some have
// none to choose from.
func leastEffort(all []copilotOption, acts bool) (id, value string) {
	levels := []string{"low"}
	if acts {
		levels = []string{"none", "minimal", "low"}
	}
	for _, o := range all {
		if o.Category != "thought_level" {
			continue
		}
		for _, l := range levels {
			for _, v := range o.Options {
				if v.Value == l {
					return o.ID, l
				}
			}
		}
	}
	return "", ""
}

// copilotEnv gives the CLI a home of its own where possible, so that it neither loads the
// user's extensions nor keeps a history with pictures of their screen. It is signed in with
// the GitHub CLI's account then; without that it needs its usual home, where its login is,
// and what it keeps there of our sessions is for us to clear away.
func copilotEnv(dir string) (env []string, keeps string) {
	env = os.Environ()
	token := os.Getenv("COPILOT_GITHUB_TOKEN")
	if token == "" {
		out, _ := exec.Command("gh", "auth", "token").Output()
		token = strings.TrimSpace(string(out))
	}
	if token != "" {
		return append(env, "COPILOT_GITHUB_TOKEN="+token, "COPILOT_HOME="+filepath.Join(dir, "copilot")), ""
	}
	home := os.Getenv("COPILOT_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return env, ""
		}
		home = filepath.Join(h, ".copilot")
	}
	return env, filepath.Join(home, "session-state")
}

var sessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// forget removes the pictures and words of a session that is over: this one and no other.
func (p *copilotProc) forget() {
	p.mu.Lock()
	id, in := p.session, p.keeps
	p.mu.Unlock()
	if in != "" && sessionID.MatchString(id) {
		os.RemoveAll(filepath.Join(in, id))
	}
}

func (p *copilotProc) write(v map[string]any) error {
	v["jsonrpc"] = "2.0"
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *copilotProc) call(method string, params any, then func(json.RawMessage, error)) error {
	p.mu.Lock()
	p.next++
	id := p.next
	p.waiting[id] = then
	p.mu.Unlock()
	return p.write(map[string]any{"id": id, "method": method, "params": params})
}

func (p *copilotProc) stream() <-chan cliEvent { return p.events }

func (p *copilotProc) say(jpeg []byte, texts ...string) error {
	<-p.ready
	p.mu.Lock()
	session, err := p.session, p.broken
	if p.prompt != "" {
		texts = append([]string{"<instructions>\n" + p.prompt + "\n</instructions>\n\n"}, texts...)
		p.prompt = ""
	}
	p.text.Reset()
	p.mu.Unlock()
	if err != nil {
		return err
	}
	var content []any
	if jpeg != nil {
		content = append(content, map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)})
	}
	for _, t := range texts {
		content = append(content, map[string]any{"type": "text", "text": t})
	}
	return p.call("session/prompt", map[string]any{"sessionId": session, "prompt": content}, func(r json.RawMessage, err error) {
		e := cliEvent{Type: "result"}
		p.mu.Lock()
		e.Result = strings.TrimSpace(p.text.String())
		p.mu.Unlock()
		if err != nil {
			e.IsError, e.Result = true, err.Error()
		}
		p.events <- e
	})
}

func (p *copilotProc) interrupt() error {
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	return p.write(map[string]any{"method": "session/cancel", "params": map[string]any{"sessionId": session}})
}

func (p *copilotProc) kill() {
	proc.Kill(p.cmd)
	go func() { // the reader must not be left blocked on a full channel
		for range p.events {
		}
	}()
	p.cmd.Wait()
	p.forget()
}

// read turns what Copilot says into the events of the Claude CLI.
func (p *copilotProc) read(out io.Reader) {
	defer close(p.events)
	br := bufio.NewReaderSize(out, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			p.mu.Lock()
			open := p.waiting
			p.waiting = map[int]func(json.RawMessage, error){}
			p.mu.Unlock()
			gone := fmt.Errorf("the copilot CLI exited: %s", p.errs)
			select {
			case <-p.ready:
				p.events <- cliEvent{err: gone}
			default:
				for _, f := range open { // it never got as far as a session
					f(nil, gone)
				}
			}
			return
		}
		var m struct {
			ID     json.RawMessage
			Method string
			Result json.RawMessage
			Error  *struct {
				Message string
				Data    json.RawMessage
			}
			Params struct {
				Update struct {
					SessionUpdate, MessageID string
					Content                  struct{ Type, Text string }
					Used                     int64
				}
				Options []struct{ OptionID, Kind string }
			}
		}
		// Content is a list in some updates, which do not matter here.
		if json.Unmarshal(line, &m); m.Method == "" && m.ID == nil {
			continue
		}
		switch u := m.Params.Update; {
		case m.Method == "":
			var id int
			json.Unmarshal(m.ID, &id)
			p.mu.Lock()
			f := p.waiting[id]
			delete(p.waiting, id)
			p.mu.Unlock()
			if f == nil {
				continue
			}
			if m.Error != nil {
				f(nil, fmt.Errorf("copilot: %s %s", m.Error.Message, clip(string(m.Error.Data), 200)))
			} else {
				f(m.Result, nil)
			}
		case m.Method == "session/request_permission": // only for what it was not given
			answer := map[string]any{"outcome": "cancelled"}
			for _, o := range m.Params.Options {
				if o.Kind == "reject_once" {
					answer = map[string]any{"outcome": "selected", "optionId": o.OptionID}
				}
			}
			p.write(map[string]any{"id": m.ID, "result": map[string]any{"outcome": answer}})
		case m.ID != nil:
			p.write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		case u.SessionUpdate == "agent_message_chunk" && u.MessageID != "": // without one it is a notice
			p.mu.Lock()
			first := p.text.Len() == 0
			p.text.WriteString(u.Content.Text)
			p.mu.Unlock()
			if first {
				p.began()
			}
		case u.SessionUpdate == "tool_call":
			p.mu.Lock()
			p.text.Reset() // what it said before acting is not the reply
			p.mu.Unlock()
			p.began()
		case u.SessionUpdate == "usage_update":
			var e cliEvent
			e.Type, e.Event.Type, e.Event.Usage.In = "stream_event", "message_delta", u.Used
			p.events <- e
		}
	}
}

func (p *copilotProc) began() {
	var e cliEvent
	e.Type, e.Event.Type = "stream_event", "content_block_start"
	p.events <- e
}
