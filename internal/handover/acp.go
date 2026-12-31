package handover

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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
	c := &acp.Conn{Lines: l, Notices: opt.notices, Permit: func(call json.RawMessage) bool {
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
	say := o.task + "\n\n" + acpAsks
	var more []any
	if o.picture != nil && s.Sees {
		more = []any{acp.Picture(o.picture)}
	}
	for {
		c.Forget() // an earlier session is told again when it is loaded
		r, err := c.Do("session/prompt", acp.Prompt(s.ID, append([]any{acp.Text(say)}, more...)...))
		more = nil
		if err != nil {
			return "", err
		}
		if len(refused) > 0 {
			say, refused = "The user refused something you wanted to do, and said: "+strings.Join(refused, "; ")+"\nTake that into account and go on.", nil
			continue
		}
		reply := c.Text()
		last := reply[strings.LastIndex(reply, "\n")+1:]
		if q, ok := strings.CutPrefix(strings.Trim(last, "*_ "), mark); ok {
			said, err := h.ask(strings.Trim(q, "*_ "))
			if err != nil {
				if !errors.Is(err, errNobody) {
					return "", err
				}
				said = err.Error()
			}
			say = "The answer to your question: " + said
			continue
		}
		if reply == "" {
			var why struct{ StopReason string }
			json.Unmarshal(r, &why)
			return "", fmt.Errorf("it ended without an answer (%s)", why.StopReason)
		}
		return reply, nil
	}
}
