package model

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// acpProc is one warm CLI that is spoken to in the Agent Client Protocol: JSON-RPC, one
// message per line, over its standard input and output.
type acpProc struct {
	child
	dialect

	ready chan struct{} // closed once there is a session, or never will be
	once  sync.Once     // closes it

	mu      sync.Mutex // guards writing and the fields below
	broken  error      // why there is no session
	next    int
	waiting map[int]func(json.RawMessage, error)
	session string
	listens bool   // takes sound
	asked   int    // the message being answered
	halted  bool   // it was interrupted
	taken   func() // called once another message has taken its place; may be nil
	prompt  string // told with the first message: the protocol has no other place for it
	text    strings.Builder
}

// dialect is where one CLI differs from another. All but the name may be left out.
type dialect struct {
	name    string
	unseen  bool                                // the model gets no pictures from a tool's result
	notices bool                                // text without a message ID is a notice, not the model's
	tune    func(acpSession) *acpCall           // a setting to change before the first message
	allow   func(toolCall json.RawMessage) bool // whether it may use a tool it asks for; by default none
	over    func(session string)                // cleans up when it has ended
}

type acpSession struct {
	SessionID     string
	Models        *struct{}
	ConfigOptions []acpOption
}

type acpOption struct {
	ID, Category string
	Options      []struct{ Value string }
}

type acpCall struct {
	method string
	params map[string]any
	must   bool // there is no going on without it
}

func (s acpSession) option(id, value string, must bool) *acpCall {
	return &acpCall{"session/set_config_option", map[string]any{"sessionId": s.SessionID, "configId": id, "value": value}, must}
}

// startACP starts a CLI and, without waiting for it, a session.
func startACP(cmd *exec.Cmd, dir, model, prompt string, act *actor, d dialect) (process, error) {
	c, out, err := launch(cmd, dir, model)
	if err != nil {
		return nil, err
	}
	p := &acpProc{child: c, dialect: d, ready: make(chan struct{}), waiting: map[int]func(json.RawMessage, error){}, prompt: prompt}
	go p.read(out)
	servers := []any{}
	if act != nil {
		servers = append(servers, map[string]any{"type": "http", "name": "swoop", "url": act.url,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + act.token}}})
	}
	// Each step starts the next one; the first that fails ends it.
	step := func(method string, params map[string]any, then func(json.RawMessage)) {
		err := p.call(method, params, func(r json.RawMessage, err error) {
			if err != nil {
				p.opened(err)
				return
			}
			then(r)
		})
		if err != nil {
			p.opened(fmt.Errorf("the %s CLI does not listen: %w %s", p.name, err, p.errs))
		}
	}
	step("initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]any{"name": "swoop", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
	}, func(r json.RawMessage) {
		var can struct {
			AgentCapabilities struct{ PromptCapabilities struct{ Audio bool } }
		}
		json.Unmarshal(r, &can)
		p.mu.Lock()
		p.listens = can.AgentCapabilities.PromptCapabilities.Audio
		p.mu.Unlock()
		step("session/new", map[string]any{"cwd": dir, "mcpServers": servers}, func(r json.RawMessage) {
			var s acpSession
			if err := json.Unmarshal(r, &s); err != nil {
				p.opened(err)
				return
			}
			p.mu.Lock()
			p.session = s.SessionID
			p.mu.Unlock()
			var set *acpCall
			if p.tune != nil {
				set = p.tune(s)
			}
			if set == nil {
				p.opened(nil)
				return
			}
			err := p.call(set.method, set.params, func(_ json.RawMessage, err error) {
				if err != nil && set.must {
					p.opened(fmt.Errorf("model %q: %w", model, err))
					return
				}
				p.opened(nil)
			})
			if err != nil {
				p.opened(err)
			}
		})
	})
	return p, nil
}

// opened ends the wait for a session, with the reason if there is none.
func (p *acpProc) opened(err error) {
	p.once.Do(func() {
		p.mu.Lock()
		p.broken = err
		p.mu.Unlock()
		close(p.ready)
	})
}

func (p *acpProc) write(v map[string]any) error {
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

func (p *acpProc) call(method string, params any, then func(json.RawMessage, error)) error {
	return p.write(p.request(method, params, then))
}

func (p *acpProc) request(method string, params any, then func(json.RawMessage, error)) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next++
	p.waiting[p.next] = then
	return map[string]any{"id": p.next, "method": method, "params": params}
}

// soundHint goes with a recording. The transcript stays, for what the sound leaves open.
const soundHint = "(The recording is the user saying this. The transcript above was made by weaker recognisers: where they differ, trust what you hear.)"

func (p *acpProc) say(jpeg []byte, sounds [][]byte, texts ...string) error {
	<-p.ready
	p.mu.Lock()
	session, err, listens := p.session, p.broken, p.listens
	if p.prompt != "" {
		texts = append([]string{"<instructions>\n" + p.prompt + "\n</instructions>\n\n"}, texts...)
		p.prompt = ""
	}
	p.text.Reset()
	p.halted, p.taken = false, nil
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
	if len(sounds) > 0 && listens {
		for _, wav := range sounds {
			content = append(content, map[string]any{"type": "audio", "mimeType": "audio/wav", "data": base64.StdEncoding.EncodeToString(wav)})
		}
		content = append(content, map[string]any{"type": "text", "text": soundHint})
	}
	return p.write(p.prompting(session, content))
}

// prompting makes a message for the model. Only the latest one ends with a result: those
// before it end as soon as it takes their place.
func (p *acpProc) prompting(session string, content []any) map[string]any {
	id := 0
	m := p.request("session/prompt", map[string]any{"sessionId": session, "prompt": content}, func(r json.RawMessage, err error) {
		p.mu.Lock()
		old, taken := p.asked != id, p.taken
		p.mu.Unlock()
		if old {
			if taken != nil {
				taken()
			}
			return
		}
		var why struct{ StopReason string }
		json.Unmarshal(r, &why)
		e := cliEvent{Type: "result"}
		p.mu.Lock()
		e.Result = strings.TrimSpace(p.text.String())
		p.mu.Unlock()
		if err != nil {
			e.IsError, e.Result = true, err.Error()
		} else if why.StopReason == "cancelled" { // half a reply is none
			e.IsError, e.Result = true, "it was interrupted"
		}
		p.events <- e
	})
	id = m["id"].(int)
	p.mu.Lock()
	p.asked = id
	p.mu.Unlock()
	return m
}

// show gives the pictures in a message of their own, where a tool's result cannot carry
// them: agy puts those in a file and shows the model only its name. A message that comes
// while the tool runs joins the turn, provided that agy has taken it in before the tool
// returns; otherwise the model would see everything one step late.
func (p *acpProc) show(pics []picture) bool {
	if !p.unseen {
		return false
	}
	var content []any
	for _, x := range pics {
		content = append(content, map[string]any{"type": "text", "text": x.about},
			map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(x.jpeg)})
	}
	p.mu.Lock()
	if p.halted {
		p.mu.Unlock()
		return true // it would start the work again
	}
	session, in := p.session, make(chan struct{})
	p.taken = sync.OnceFunc(func() { close(in) })
	p.mu.Unlock()
	if p.write(p.prompting(session, content)) != nil {
		return false
	}
	select {
	case <-in:
	case <-time.After(2 * time.Second):
	}
	return true
}

func (p *acpProc) warm() bool {
	select {
	case <-p.ready:
		return true
	default:
		return false
	}
}

func (p *acpProc) interrupt() error {
	p.mu.Lock()
	session := p.session
	p.halted = true
	p.mu.Unlock()
	if session == "" {
		return nil
	}
	return p.write(map[string]any{"method": "session/cancel", "params": map[string]any{"sessionId": session}})
}

func (p *acpProc) kill() {
	p.child.kill()
	if p.over != nil {
		p.mu.Lock()
		session := p.session
		p.mu.Unlock()
		p.over(session)
	}
}

type acpMessage struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  *struct {
		Message string
		Data    json.RawMessage
	}
}

// read turns what the CLI says into the events of Claude Code.
func (p *acpProc) read(out io.Reader) {
	defer close(p.events)
	br := bufio.NewReaderSize(out, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			gone := fmt.Errorf("the %s CLI exited: %s", p.name, p.errs)
			select {
			case <-p.ready:
				p.events <- cliEvent{err: gone}
			default:
				p.opened(gone) // it never got as far as a session
			}
			return
		}
		var m acpMessage
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		switch {
		case m.Method == "session/update":
			p.update(m.Params)
		case m.Method == "session/request_permission":
			p.write(map[string]any{"id": m.ID, "result": map[string]any{"outcome": p.permit(m.Params)}})
		case m.Method != "" && m.ID != nil:
			p.write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		case m.Method == "" && m.ID != nil:
			var id int
			json.Unmarshal(m.ID, &id)
			p.mu.Lock()
			then := p.waiting[id]
			delete(p.waiting, id)
			p.mu.Unlock()
			switch {
			case then == nil:
			case m.Error != nil:
				then(nil, fmt.Errorf("%s: %s %s", p.name, m.Error.Message, clip(string(m.Error.Data), 200)))
			default:
				then(m.Result, nil)
			}
		}
	}
}

// permit answers a request to use a tool.
func (p *acpProc) permit(params json.RawMessage) map[string]any {
	var q struct {
		ToolCall json.RawMessage
		Options  []struct{ OptionID, Kind string }
	}
	json.Unmarshal(params, &q)
	kind := "reject_once"
	if p.allow != nil && p.allow(q.ToolCall) {
		kind = "allow_once"
	}
	for _, o := range q.Options {
		if o.Kind == kind {
			return map[string]any{"outcome": "selected", "optionId": o.OptionID}
		}
	}
	return map[string]any{"outcome": "cancelled"}
}

func (p *acpProc) update(params json.RawMessage) {
	var q struct {
		Update struct {
			SessionUpdate, MessageID string
			Content                  json.RawMessage // a list in some updates, which do not matter here
			Used                     int64
			Meta                     struct {
				Antigravity struct {
					TurnUsage struct{ InputTokens, CachedReadTokens, OutputTokens int64 }
				}
			} `json:"_meta"`
		}
	}
	if json.Unmarshal(params, &q) != nil {
		return
	}
	switch u := q.Update; u.SessionUpdate {
	case "agent_message_chunk":
		var c struct{ Text string }
		if json.Unmarshal(u.Content, &c); c.Text == "" || p.notices && u.MessageID == "" {
			return
		}
		p.mu.Lock()
		first := p.text.Len() == 0
		p.text.WriteString(c.Text)
		p.mu.Unlock()
		if first {
			p.began()
		}
	case "tool_call":
		p.mu.Lock()
		p.text.Reset() // what it said before acting is not the reply
		p.mu.Unlock()
		p.began()
	case "usage_update":
		t := u.Meta.Antigravity.TurnUsage // only agy says how much of it was cached
		cached := min(t.CachedReadTokens, u.Used)
		var e cliEvent
		e.Type, e.Event.Type = "stream_event", "message_delta"
		e.Event.Usage = cliUsage{In: u.Used - cached, Read: cached, Out: t.OutputTokens}
		if u.Used == 0 {
			e.Event.Usage.In, e.Event.Usage.Read = t.InputTokens, t.CachedReadTokens
		}
		p.events <- e
	}
}

func (p *acpProc) began() {
	var e cliEvent
	e.Type, e.Event.Type = "stream_event", "content_block_start"
	p.events <- e
}
