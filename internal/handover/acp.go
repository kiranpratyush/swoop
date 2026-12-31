package handover

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

type acpTalk struct {
	w    *wire
	h    host
	o    order
	opt  acpOptions
	next int
	text strings.Builder // of the answer so far
	said []string        // what the user said when refusing something, which the protocol cannot carry
}

func talkACP(w *wire, h host, o order, opt acpOptions) (string, error) {
	t := &acpTalk{w: w, h: h, o: o, opt: opt}
	if _, err := t.call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]any{"name": "swoop", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
	}); err != nil {
		return "", err
	}
	method, params := "session/new", map[string]any{"cwd": o.folder, "mcpServers": []any{}}
	if o.session != "" {
		method, params["sessionId"] = "session/load", o.session
	}
	r, err := t.call(method, params)
	if err != nil {
		return "", err
	}
	var s struct {
		SessionID     string
		ConfigOptions []struct{ ID string }
	}
	json.Unmarshal(r, &s)
	if s.SessionID == "" {
		s.SessionID = o.session
	}
	h.opened(s.SessionID)
	for _, c := range s.ConfigOptions {
		if c.ID == opt.setting {
			value := opt.usual
			if o.careful {
				value = opt.careful
			}
			// If it will not, it asks as often as the user has set it to.
			t.call("session/set_config_option", map[string]any{"sessionId": s.SessionID, "configId": c.ID, "value": value})
		}
	}
	say := o.task + "\n\n" + acpAsks
	for {
		t.text.Reset() // an earlier session is told again when it is loaded
		r, err := t.call("session/prompt", map[string]any{"sessionId": s.SessionID, "prompt": []any{map[string]any{"type": "text", "text": say}}})
		if err != nil {
			return "", err
		}
		if len(t.said) > 0 {
			say, t.said = "The user refused something you wanted to do, and said: "+strings.Join(t.said, "; ")+"\nTake that into account and go on.", nil
			continue
		}
		reply := strings.TrimSpace(t.text.String())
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

// call sends a request and sees to all that comes before its result.
func (t *acpTalk) call(method string, params any) (json.RawMessage, error) {
	t.next++
	id := fmt.Sprint(t.next)
	if err := t.w.send(map[string]any{"jsonrpc": "2.0", "id": t.next, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		var m acpMessage
		if err := t.w.next(&m); err != nil {
			return nil, err
		}
		switch {
		case m.Method == "session/update":
			t.update(m.Params)
		case m.Method != "" && m.ID != nil:
			answer := map[string]any{"jsonrpc": "2.0", "id": m.ID}
			if m.Method == "session/request_permission" {
				answer["result"] = map[string]any{"outcome": t.permit(m.Params)}
			} else {
				answer["error"] = map[string]any{"code": -32601, "message": "method not found"}
			}
			if err := t.w.send(answer); err != nil {
				return nil, err
			}
		case m.Method == "" && string(m.ID) == id:
			if m.Error != nil {
				return nil, errors.New(strings.TrimSpace(m.Error.Message + " " + clip(string(m.Error.Data), 300)))
			}
			return m.Result, nil
		}
	}
}

func (t *acpTalk) permit(params json.RawMessage) map[string]any {
	var q struct {
		ToolCall struct {
			Title, Kind string
			RawInput    json.RawMessage
		}
		Options []struct{ OptionID, Kind string }
	}
	json.Unmarshal(params, &q)
	kind := "allow_once"
	if err := t.h.permit(about(q.ToolCall.Kind, q.ToolCall.Title, t.o.folder, q.ToolCall.RawInput)); err != nil {
		kind = "reject_once"
		var r Refusal
		if errors.As(err, &r) && r.Said != "" {
			t.said = append(t.said, r.Said)
		}
	}
	for _, o := range q.Options {
		if o.Kind == kind {
			return map[string]any{"outcome": "selected", "optionId": o.OptionID}
		}
	}
	return map[string]any{"outcome": "cancelled"}
}

func (t *acpTalk) update(params json.RawMessage) {
	var q struct {
		Update struct {
			SessionUpdate, MessageID string
			Content                  json.RawMessage // a list in some updates, which do not matter here
		}
	}
	if json.Unmarshal(params, &q) != nil {
		return
	}
	switch u := q.Update; u.SessionUpdate {
	case "agent_message_chunk":
		var c struct{ Text string }
		if json.Unmarshal(u.Content, &c); !t.opt.notices || u.MessageID != "" {
			t.text.WriteString(c.Text)
		}
	case "tool_call":
		t.text.Reset() // what it said before acting is not the answer
	}
}
