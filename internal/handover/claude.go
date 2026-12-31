package handover

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"swoop/internal/acp"
)

func claudeArgs(o order) []string {
	mode := "auto"
	if o.careful {
		mode = "manual"
	}
	args := []string{"-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
		"--permission-mode", mode, "--permission-prompt-tool", "stdio"}
	if o.session != "" {
		args = append(args, "--resume", o.session)
	}
	return args
}

const claudeAsks = "If something is the user's to decide and a wrong guess would be hard to undo or waste the work, ask with AskUserQuestion, one short question at a time. What is a matter of taste, decide yourself."

type claudeMessage struct {
	Message   struct{ Content json.RawMessage }
	Type      string
	Session   string `json:"session_id"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype string
		Tool    string `json:"tool_name"`
		Input   json.RawMessage
	}
	Result  string
	Failed  bool `json:"is_error"`
	Subtype string
	Denied  []struct {
		Tool string `json:"tool_name"`
	} `json:"permission_denials"`
}

// talkClaude speaks the protocol of Claude Code's SDK. It asks for permission, and puts its
// questions, with a control_request, and waits until that is answered.
func talkClaude(l *acp.Lines, h host, o order) (string, error) {
	var say any = o.task + "\n\n" + claudeAsks
	if o.picture != nil {
		say = []any{acp.Text(o.task + "\n\n" + claudeAsks), map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(o.picture)}}}
	}
	err := l.Send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": say}})
	if err != nil {
		return "", err
	}
	// It may take what is said in between for a turn of its own, so that waits for the end.
	t := &turn{}
	h.tells(t.tell)
	defer h.tells(nil)
	for {
		var m claudeMessage
		if err := l.Next(&m); err != nil {
			return "", err
		}
		if m.Session != "" {
			h.opened(m.Session)
		}
		switch m.Type {
		case "assistant":
			var parts []struct {
				Type, Name string
				Input      struct{ Description, File_Path, Path, Pattern string }
			}
			json.Unmarshal(m.Message.Content, &parts)
			for _, p := range parts {
				if p.Type == "tool_use" {
					h.step(p.Name + " " + cmp.Or(p.Input.Description, p.Input.File_Path, p.Input.Path, p.Input.Pattern))
				}
			}
		case "control_request":
			answer := map[string]any{"subtype": "error", "request_id": m.RequestID, "error": "not supported"}
			if m.Request.Subtype == "can_use_tool" {
				answer = map[string]any{"subtype": "success", "request_id": m.RequestID, "response": decide(h, o, m.Request.Tool, m.Request.Input)}
			}
			if err := l.Send(map[string]any{"type": "control_response", "response": answer}); err != nil {
				return "", err
			}
		case "result":
			if m.Failed || m.Result == "" {
				why := m.Result
				if why == "" {
					why = "it ended without an answer: " + m.Subtype
				}
				return "", errors.New(why)
			}
			var names []string
			for _, d := range m.Denied {
				if d.Tool != "AskUserQuestion" {
					names = append(names, d.Tool)
				}
			}
			if len(names) > 0 {
				m.Result += "\n\n(It was not allowed to use: " + strings.Join(names, ", ") + ")"
			}
			if more := t.held(); more != "" || !t.end() {
				if more == "" {
					more = t.held()
				}
				if err := l.Send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": more}}); err != nil {
					return "", err
				}
				continue
			}
			return m.Result, nil
		}
	}
}

func decide(h host, o order, name string, input json.RawMessage) map[string]any {
	no := func(err error) map[string]any { return map[string]any{"behavior": "deny", "message": err.Error()} }
	if name != "AskUserQuestion" {
		kind := ""
		if name == "Edit" || name == "Write" || name == "NotebookEdit" {
			kind = "edit"
		}
		if err := h.permit(about(kind, name, o.folder, input)); err != nil {
			return no(err)
		}
		return map[string]any{"behavior": "allow", "updatedInput": input}
	}
	var asked struct {
		Questions []struct {
			Question string
			Options  []struct{ Label string }
		}
	}
	in := map[string]any{}
	json.Unmarshal(input, &asked)
	json.Unmarshal(input, &in)
	answers := map[string]string{}
	for _, q := range asked.Questions {
		text := q.Question
		var labels []string
		for _, l := range q.Options {
			labels = append(labels, l.Label)
		}
		if len(labels) > 0 {
			text += " (" + strings.Join(labels, " / ") + ")"
		}
		said, err := h.ask(text)
		if err != nil {
			return no(err)
		}
		answers[q.Question] = said
	}
	in["answers"] = answers
	return map[string]any{"behavior": "allow", "updatedInput": in}
}
