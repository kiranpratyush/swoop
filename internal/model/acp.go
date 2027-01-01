package model

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"swoop/internal/acp"
)

// acpProc is one warm CLI that is spoken to in the Agent Client Protocol. What it says is
// turned into the events of Claude Code.
type acpProc struct {
	child
	dialect
	conn *acp.Conn

	ready chan struct{} // closed once there is a session, or never will be

	mu      sync.Mutex // guards the fields below
	broken  error      // why there is no session
	session acp.Session
	asked   int    // the message being answered
	halted  bool   // it was interrupted
	taken   func() // called once another message has taken its place; may be nil
	prompt  string // told with the first message: the protocol has no other place for it
}

// dialect is where one CLI differs from another. All but the name may be left out.
type dialect struct {
	name    string
	unseen  bool                                // the model gets no pictures from a tool's result
	notices bool                                // text without a message ID is a notice, not the model's
	tune    func(*acp.Conn, acp.Session) error  // what to change before the first message
	allow   func(toolCall json.RawMessage) bool // whether it may use a tool it asks for; by default none
	over    func(session string)                // cleans up when it has ended
}

// startACP starts a CLI and, without waiting for it, a session.
func startACP(cmd *exec.Cmd, dir, model, prompt string, act *actor, d dialect) (process, error) {
	c, out, err := launch(cmd, dir, model)
	if err != nil {
		return nil, err
	}
	p := newACP(c, acp.NewLines(c.stdin, out), prompt, d)
	var servers []any
	if act != nil {
		servers = append(servers, map[string]any{"type": "http", "name": "swoop", "url": act.url,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + act.token}}})
	}
	go func() {
		p.opened(p.open(dir, servers))
		p.follow()
	}()
	return p, nil
}

func newACP(c child, l *acp.Lines, prompt string, d dialect) *acpProc {
	p := &acpProc{child: c, dialect: d, ready: make(chan struct{}), prompt: prompt}
	p.conn = &acp.Conn{Lines: l, Notices: d.notices, Permit: d.allow, Began: p.began, Usage: p.used}
	return p
}

func (p *acpProc) open(dir string, servers []any) (acp.Session, error) {
	s, err := p.conn.Open(dir, "", servers...)
	if err == nil && p.tune != nil {
		err = p.tune(p.conn, s)
	}
	if err != nil {
		err = fmt.Errorf("the %s CLI gives no session: %w %s", p.name, err, p.errs)
	}
	return s, err
}

// opened ends the wait for a session, with the reason if there is none.
func (p *acpProc) opened(s acp.Session, err error) {
	p.mu.Lock()
	p.session, p.broken = s, err
	p.mu.Unlock()
	close(p.ready)
}

// follow sees to all that the CLI says, until it ends.
func (p *acpProc) follow() {
	defer close(p.events)
	for p.conn.Next() == nil {
	}
	p.events <- cliEvent{err: fmt.Errorf("the %s CLI exited: %s", p.name, p.errs)}
}

// soundHint goes with a recording. The transcript stays, for what the sound leaves open.
const soundHint = "(The recording is the user saying this. The transcript above was made by weaker recognisers: where they differ, trust what you hear.)"

func jpegOf(b []byte) any {
	return map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(b)}
}

func (p *acpProc) say(jpeg []byte, sounds [][]byte, texts ...string) error {
	<-p.ready
	p.mu.Lock()
	if p.broken != nil {
		defer p.mu.Unlock()
		return p.broken
	}
	if p.prompt != "" {
		texts = append([]string{"<instructions>\n" + p.prompt + "\n</instructions>\n\n"}, texts...)
		p.prompt = ""
	}
	p.halted, p.taken = false, nil
	listens := p.session.Listens
	p.mu.Unlock()
	p.conn.Forget()
	var content []any
	if jpeg != nil {
		content = append(content, jpegOf(jpeg))
	}
	for _, t := range texts {
		content = append(content, acp.Text(t))
	}
	if len(sounds) > 0 && listens {
		for _, wav := range sounds {
			content = append(content, map[string]any{"type": "audio", "mimeType": "audio/wav", "data": base64.StdEncoding.EncodeToString(wav)})
		}
		content = append(content, acp.Text(soundHint))
	}
	return p.send(content)
}

// send gives the model a message. Only the latest one ends with a result: those before it
// end as soon as it takes their place.
func (p *acpProc) send(content []any) error {
	p.mu.Lock()
	p.asked++
	mine, session := p.asked, p.session.ID
	p.mu.Unlock()
	return p.conn.Call("session/prompt", acp.Prompt(session, content...), func(r json.RawMessage, err error) {
		p.mu.Lock()
		old, taken := p.asked != mine, p.taken
		p.mu.Unlock()
		if old {
			if taken != nil {
				taken()
			}
			return
		}
		var why struct{ StopReason string }
		json.Unmarshal(r, &why)
		e := cliEvent{Type: "result", Result: p.conn.Text()}
		if err != nil {
			e.IsError, e.Result = true, p.name+": "+err.Error()
		} else if why.StopReason == "cancelled" { // half a reply is none
			e.IsError, e.Result = true, "it was interrupted"
		}
		p.events <- e
	})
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
		content = append(content, acp.Text(x.about), jpegOf(x.jpeg))
	}
	p.mu.Lock()
	if p.halted {
		p.mu.Unlock()
		return true // it would start the work again
	}
	in := make(chan struct{})
	p.taken = sync.OnceFunc(func() { close(in) })
	p.mu.Unlock()
	if p.send(content) != nil {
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
	session := p.session.ID
	p.halted = true
	p.mu.Unlock()
	if session == "" {
		return nil
	}
	return p.conn.Send(acp.Cancel(session))
}

func (p *acpProc) kill() {
	p.child.kill()
	if p.over != nil {
		p.mu.Lock()
		session := p.session.ID
		p.mu.Unlock()
		p.over(session)
	}
}

func (p *acpProc) used(u acp.Usage) {
	t := u.Meta.Antigravity.TurnUsage
	cached := min(t.CachedReadTokens, u.Used)
	var e cliEvent
	e.Type, e.Event.Type = "stream_event", "message_delta"
	e.Event.Usage = cliUsage{In: u.Used - cached, Read: cached, Out: t.OutputTokens}
	if u.Used == 0 {
		e.Event.Usage.In, e.Event.Usage.Read = t.InputTokens, t.CachedReadTokens
	}
	p.events <- e
}

func (p *acpProc) began() {
	var e cliEvent
	e.Type, e.Event.Type = "stream_event", "content_block_start"
	p.events <- e
}
