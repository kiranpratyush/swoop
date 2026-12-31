package handover

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"swoop/internal/acp"
)

// acpOptions is where agents that speak the Agent Client Protocol differ.
type acpOptions struct {
	setting        string // how much it may do unasked, and what that is set to
	usual, careful string
	notices        bool // text without a message ID is a notice, not the model's
}

// The protocol has no way to put a question, so that is agreed on in words.
const (
	mark    = "QUESTION:"
	acpAsks = "If something is the user's to decide and a wrong guess would be hard to undo or waste the work, stop and end your answer with a line that begins with " + mark + " and asks it in one sentence. You will get the answer and can go on. What is a matter of taste, decide yourself."
)

func talkACP(l *acp.Lines, h host, o order, opt acpOptions) (string, error) {
	var refused []string // what the user said when refusing something, which the protocol cannot carry
	c := &acp.Conn{Lines: l, Notices: opt.notices, Step: h.step, Permit: func(call json.RawMessage) bool {
		var t struct {
			Title, Kind string
			RawInput    json.RawMessage
		}
		json.Unmarshal(call, &t)
		err := h.permit(about(t.Kind, t.Title, o.folder, t.RawInput))
		var r Refusal
		if errors.As(err, &r) && r.Said != "" {
			refused = append(refused, r.Said)
		}
		return err == nil
	}}
	s, err := c.Open(o.folder, o.session)
	if err != nil {
		return "", err
	}
	h.opened(s.ID)
	for _, x := range s.Options {
		if x.ID == opt.setting {
			value := opt.usual
			if o.careful {
				value = opt.careful
			}
			c.Set(s.ID, x.ID, value) // if it will not, it asks as often as the user has set it to
		}
	}
	t := &turn{conn: c, session: s.ID}
	h.tells(t.tell)
	defer h.tells(nil)
	content := []any{acp.Text(o.task + "\n\n" + acpAsks)}
	if o.picture != nil && s.Sees {
		content = append(content, acp.Picture(o.picture))
	}
	for {
		c.Forget() // an earlier session is told again when it is loaded
		reply, why, err := t.take(content...)
		if err != nil {
			return "", err
		}
		next := ""
		last := reply[strings.LastIndex(reply, "\n")+1:]
		q, asks := strings.CutPrefix(strings.Trim(last, "*_ "), mark)
		switch held := t.held(); {
		case len(refused) > 0:
			next, refused = "The user refused something you wanted to do, and said: "+strings.Join(refused, "; ")+"\nTake that into account and go on.", nil
			if held != "" {
				next += "\n\n" + held
			}
		case held != "":
			next = held
		case asks:
			said, err := h.ask(strings.Trim(q, "*_ "))
			if err != nil {
				if !errors.Is(err, errNobody) {
					return "", err
				}
				said = err.Error()
			}
			next = "The answer to your question: " + said
		case reply == "":
			return "", fmt.Errorf("it ended without an answer (%s)", why)
		case t.end():
			return reply, nil
		default: // something was said just now
			next = t.held()
		}
		content = []any{acp.Text(next)}
	}
}

// turn is the agent's work on what it was last told. More can be said meanwhile: the agent
// takes that into account at its next step, or, if it cannot, gets it when it is through.
type turn struct {
	conn    *acp.Conn
	session string

	mu    sync.Mutex
	open  int      // prompts that have no answer yet
	later []string // what could not be said in between
	over  bool
	why   string
	err   error
}

func added(text string) string {
	return "While you were at it, the user has said this. Take it into account, and go on with the task; your final answer is still to be the whole answer: " + text
}

func (t *turn) prompt(more string, content ...any) error {
	t.mu.Lock()
	t.open++
	t.mu.Unlock()
	return t.conn.Call("session/prompt", acp.Prompt(t.session, content...), func(r json.RawMessage, err error) {
		var a struct{ StopReason string }
		json.Unmarshal(r, &a)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.open--
		switch {
		case err != nil && more != "":
			t.later = append(t.later, more)
		case err != nil:
			t.err = err
		case t.open > 0 && a.StopReason != "cancelled": // answered; the next thing has its own turn
			t.conn.Forget()
		default:
			t.why = a.StopReason
		}
	})
}

// take says something and waits until all of it has been answered.
func (t *turn) take(content ...any) (reply, why string, err error) {
	if err := t.prompt("", content...); err != nil {
		return "", "", err
	}
	for {
		t.mu.Lock()
		open, err := t.open, t.err
		t.mu.Unlock()
		if err != nil {
			return "", "", err
		}
		if open == 0 {
			return t.conn.Text(), t.why, nil
		}
		if err := t.conn.Next(); err != nil {
			return "", "", err
		}
	}
}

// tell is called by others than whoever waits in take.
func (t *turn) tell(text string) error {
	t.mu.Lock()
	switch {
	case t.over:
		t.mu.Unlock()
		return errThrough
	case t.open == 0:
		t.later = append(t.later, text)
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()
	return t.prompt(text, acp.Text(added(text)))
}

func (t *turn) held() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.later) == 0 {
		return ""
	}
	s := added(strings.Join(t.later, "\n"))
	t.later = nil
	return s
}

// end reports whether nothing is left to be said, and if so ends the talk.
func (t *turn) end() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.over = len(t.later) == 0
	return t.over
}
