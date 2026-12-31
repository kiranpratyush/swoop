package handover

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
)

// agent is a program with a harness of its own for coding and other long work. It uses the
// user's own settings, sign-in and rules there. None is ever told to skip its permissions:
// what it may not do by itself, it leaves, and says so.
type agent struct {
	name    string
	title   string // as the user knows it
	command string
	// start is how to run it on a task, going on with an earlier session if one is given.
	// What is returned as stdin is written to it, for a task must not pass for an option.
	start func(task, session string) (args []string, stdin string)
	read  func(out []byte) (reply, session string, err error)
	// report: it says nothing itself, but is asked to write its answer to a file.
	report bool
}

var known = []agent{
	{name: "claude", title: "Claude Code", command: "claude", start: func(task, session string) ([]string, string) {
		args := []string{"-p", "--output-format", "json", "--permission-mode", "auto"}
		if session != "" {
			args = append(args, "--resume", session)
		}
		return args, task
	}, read: readClaude},
	// Without a server of its own, what it does would go on after it was ended.
	{name: "agy", title: "agy", command: "agy", start: func(task, session string) ([]string, string) {
		args := []string{"--no-server", "--output-format", "json", "--mode", "auto"}
		if session != "" {
			args = append(args, "--conversation", session)
		}
		return append(args, "--print="+task), ""
	}, read: readAgy},
	{name: "opencode", title: "OpenCode", command: "opencode", start: func(task, session string) ([]string, string) {
		args := []string{"run", "--standalone", "--format", "json"}
		if session != "" {
			args = append(args, "--session", session)
		}
		return args, task
	}, read: readOpenCode},
	{name: "vscode", title: "the chat in VS Code", command: "code", report: true, start: func(task, _ string) ([]string, string) {
		return []string{"chat", "--mode", "agent", "Task: " + task}, ""
	}},
}

func installed() (out []agent) {
	for _, a := range known {
		if _, err := exec.LookPath(a.command); err == nil {
			out = append(out, a)
		}
	}
	return out
}

var errNoAnswer = errors.New("it ended without an answer")

func readClaude(out []byte) (reply, session string, err error) {
	var r struct {
		Result  string
		Session string `json:"session_id"`
		Failed  bool   `json:"is_error"`
		Subtype string
		Denied  []struct {
			Tool string `json:"tool_name"`
		} `json:"permission_denials"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &r) != nil {
		return "", "", errNoAnswer
	}
	if r.Failed || r.Result == "" {
		why := r.Result
		if why == "" {
			why = r.Subtype
		}
		return "", r.Session, errors.New(why)
	}
	if len(r.Denied) > 0 {
		var names []string
		for _, d := range r.Denied {
			names = append(names, d.Tool)
		}
		r.Result += "\n\n(It was not allowed to use: " + strings.Join(names, ", ") + ")"
	}
	return r.Result, r.Session, nil
}

func readAgy(out []byte) (reply, session string, err error) {
	var r struct{ Conversation_ID, Status, Response, Error string }
	if json.Unmarshal(bytes.TrimSpace(out), &r) != nil {
		return "", "", errNoAnswer
	}
	if r.Status != "SUCCESS" || strings.TrimSpace(r.Response) == "" {
		return "", r.Conversation_ID, errors.New(strings.TrimSpace("it ended with " + r.Status + " " + r.Error + r.Response))
	}
	return r.Response, r.Conversation_ID, nil
}

// readOpenCode takes what it said in its last step: before that it only says what it is doing.
func readOpenCode(out []byte) (reply, session string, err error) {
	s := bufio.NewScanner(bytes.NewReader(out))
	s.Buffer(nil, len(out)+1)
	for s.Scan() {
		var e struct {
			Type      string
			SessionID string
			Part      struct{ Text string }
			Error     json.RawMessage
		}
		if json.Unmarshal(s.Bytes(), &e) != nil {
			continue
		}
		if e.SessionID != "" {
			session = e.SessionID
		}
		switch e.Type {
		case "step_start":
			reply = ""
		case "text":
			reply += e.Part.Text
		case "error":
			err = errors.New(clip(string(e.Error), 400))
		}
	}
	if err == nil && strings.TrimSpace(reply) == "" {
		err = errNoAnswer
	}
	return reply, session, err
}
