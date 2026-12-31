// Package acp speaks the Agent Client Protocol, in which a program talks to an agent such as
// Copilot, agy or OpenCode: JSON-RPC, one message to a line. It knows nothing of what the
// agent is wanted for. The models that run swoop use it, and so does work handed over.
package acp

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Lines carries JSON, one message to a line, to a program and back.
type Lines struct {
	mu  sync.Mutex
	in  io.Writer
	out *bufio.Reader
}

func NewLines(in io.Writer, out io.Reader) *Lines {
	return &Lines{in: in, out: bufio.NewReaderSize(out, 1<<20)}
}

func (l *Lines) Send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.in.Write(append(b, '\n'))
	return err
}

// Next reads a message into v, passing over lines that are none.
func (l *Lines) Next(v any) error {
	for {
		b, err := l.out.ReadBytes('\n')
		if json.Unmarshal(b, v) == nil {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Conn is a connection to an agent. Set the fields before it is used. Its functions are
// called by Next, one at a time.
type Conn struct {
	*Lines
	// Notices says that text without a message ID is a notice, not the model's.
	Notices bool
	// Permit decides whether the agent may use a tool that it asks for. Without it, none.
	Permit func(call json.RawMessage) bool
	// Began is told when the model begins to say something, and when it uses a tool.
	Began func()
	// Step is told what the agent calls each thing that it does.
	Step func(title string)
	// Usage is told what the conversation has come to.
	Usage func(Usage)

	mu      sync.Mutex
	last    int
	waiting map[int]func(json.RawMessage, error)
	text    strings.Builder // said since the last tool or Forget
}

type Usage struct {
	Used int64
	Meta struct {
		Antigravity struct { // only agy says how much of it was cached
			TurnUsage struct{ InputTokens, CachedReadTokens, OutputTokens int64 }
		}
	} `json:"_meta"`
}

type message struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  *struct {
		Message string
		Data    json.RawMessage
	}
}

// Call sends a request. Next calls then with the answer.
func (c *Conn) Call(method string, params any, then func(json.RawMessage, error)) error {
	c.mu.Lock()
	if c.waiting == nil {
		c.waiting = map[int]func(json.RawMessage, error){}
	}
	c.last++
	id := c.last
	c.waiting[id] = then
	c.mu.Unlock()
	return c.Send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// Do sends a request and sees to all that comes before its answer. Nothing else may call
// Next meanwhile.
func (c *Conn) Do(method string, params any) (answer json.RawMessage, err error) {
	done := false
	if err := c.Call(method, params, func(r json.RawMessage, e error) { answer, err, done = r, e, true }); err != nil {
		return nil, err
	}
	for !done {
		if err := c.Next(); err != nil {
			return nil, err
		}
	}
	return answer, err
}

// Next waits for a message and sees to it. An error means that there will be no more.
func (c *Conn) Next() error {
	var m message
	if err := c.Lines.Next(&m); err != nil {
		return err
	}
	switch {
	case m.Method == "session/update":
		c.update(m.Params)
	case m.Method != "" && m.ID != nil:
		answer := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if m.Method == "session/request_permission" {
			answer["result"] = map[string]any{"outcome": c.permit(m.Params)}
		} else {
			answer["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		c.Send(answer) // if it no longer listens, it will not say more either
	case m.Method == "" && m.ID != nil:
		var id int
		json.Unmarshal(m.ID, &id)
		c.mu.Lock()
		then := c.waiting[id]
		delete(c.waiting, id)
		c.mu.Unlock()
		switch {
		case then == nil:
		case m.Error != nil:
			data := string(m.Error.Data)
			if len(data) > 300 {
				data = strings.ToValidUTF8(data[:300], "") + "…"
			}
			then(nil, errors.New(strings.TrimSpace(m.Error.Message+" "+data)))
		default:
			then(m.Result, nil)
		}
	}
	return nil
}

func (c *Conn) permit(params json.RawMessage) map[string]any {
	var q struct {
		ToolCall json.RawMessage
		Options  []struct{ OptionID, Kind string }
	}
	json.Unmarshal(params, &q)
	kind := "reject_once"
	if c.Permit != nil && c.Permit(q.ToolCall) {
		kind = "allow_once"
	}
	for _, o := range q.Options {
		if o.Kind == kind {
			return map[string]any{"outcome": "selected", "optionId": o.OptionID}
		}
	}
	return map[string]any{"outcome": "cancelled"}
}

func (c *Conn) update(params json.RawMessage) {
	var q struct {
		Update struct {
			SessionUpdate, MessageID string
			Title                    string
			Content                  json.RawMessage // a list in some updates, which do not matter here
			Usage
		}
	}
	if json.Unmarshal(params, &q) != nil {
		return
	}
	began := false
	switch u := q.Update; u.SessionUpdate {
	case "agent_message_chunk":
		var says struct{ Text string }
		if json.Unmarshal(u.Content, &says); says.Text == "" || c.Notices && u.MessageID == "" {
			return
		}
		c.mu.Lock()
		began = c.text.Len() == 0
		c.text.WriteString(says.Text)
		c.mu.Unlock()
	case "tool_call":
		c.Forget() // what it said before acting is not the reply
		began = true
		if c.Step != nil && q.Update.Title != "" {
			c.Step(q.Update.Title)
		}
	case "usage_update":
		if c.Usage != nil {
			c.Usage(u.Usage)
		}
	}
	if began && c.Began != nil {
		c.Began()
	}
}

// Text is what the model has said since it last used a tool, or since Forget.
func (c *Conn) Text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.TrimSpace(c.text.String())
}

func (c *Conn) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.text.Reset()
}

// Session is a conversation with an agent.
type Session struct {
	ID      string `json:"sessionId"`
	Models  *struct{}
	Options []Option `json:"configOptions"`
	Listens bool     `json:"-"` // takes sound
	Sees    bool     `json:"-"` // takes pictures
}

// Option is a setting that the agent offers.
type Option struct {
	ID, Category string
	Options      []struct{ Value string }
}

// Open begins a session in a folder, or goes on with an earlier one. The agent gets the
// tools of the given MCP servers.
func (c *Conn) Open(folder, earlier string, servers ...any) (Session, error) {
	var s Session
	r, err := c.Do("initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]any{"name": "swoop", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
	})
	if err != nil {
		return s, err
	}
	var can struct {
		AgentCapabilities struct{ PromptCapabilities struct{ Audio, Image bool } }
	}
	json.Unmarshal(r, &can)
	method, params := "session/new", map[string]any{"cwd": folder, "mcpServers": append([]any{}, servers...)}
	if earlier != "" {
		method, params["sessionId"] = "session/load", earlier
	}
	if r, err = c.Do(method, params); err != nil {
		return s, err
	}
	if err := json.Unmarshal(r, &s); err != nil {
		return s, fmt.Errorf("its session cannot be read: %w", err)
	}
	if s.ID == "" {
		s.ID = earlier
	}
	s.Listens, s.Sees = can.AgentCapabilities.PromptCapabilities.Audio, can.AgentCapabilities.PromptCapabilities.Image
	return s, nil
}

// Set changes a setting of a session.
func (c *Conn) Set(session, option, value string) error {
	_, err := c.Do("session/set_config_option", map[string]any{"sessionId": session, "configId": option, "value": value})
	return err
}

// Prompt is what to send with session/prompt.
func Prompt(session string, content ...any) map[string]any {
	return map[string]any{"sessionId": session, "prompt": content}
}

func Text(s string) any { return map[string]any{"type": "text", "text": s} }

// Picture is a JPEG as part of a prompt.
func Picture(jpeg []byte) any {
	return map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)}
}

// Cancel tells the agent to stop what it is doing in a session.
func Cancel(session string) any {
	return map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": session}}
}
