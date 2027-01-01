package handover

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"swoop/internal/agents"
)

// The test program plays the agents, if it is started as one. They speak as the real ones did
// on 31 December 2026. What the task says decides what they do.
func TestMain(m *testing.M) {
	switch os.Getenv("SWOOP_FAKE") {
	case "":
		os.Exit(m.Run())
	case "claude":
		playClaude()
	default:
		playACP(os.Getenv("SWOOP_FAKE"))
	}
}

func fake(t *testing.T, names ...string) *Plugin {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the pretend agents are started by shell scripts")
	}
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		s := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" >args\nSWOOP_FAKE=%s exec '%s'\n", n, self)
		if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	var with []agents.Agent
	for _, n := range names {
		with = append(with, agents.Agent{Name: n, Path: filepath.Join(dir, n)})
	}
	t.Cleanup(agents.Use(with...))
	p := New()
	t.Cleanup(p.Close)
	return p
}

type lineReader struct{ *bufio.Scanner }

func reader() lineReader {
	s := bufio.NewScanner(os.Stdin)
	s.Buffer(nil, 1<<20)
	return lineReader{s}
}

func (r lineReader) next() map[string]any {
	if !r.Scan() {
		os.Exit(0)
	}
	var m map[string]any
	json.Unmarshal(r.Bytes(), &m)
	return m
}

func put(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

// at is what lies at the end of a path of keys.
func at(v any, path ...string) any {
	for _, k := range path {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func common(task string) {
	if strings.Contains(task, "crash") {
		fmt.Fprintln(os.Stderr, "please sign in")
		os.Exit(2)
	}
	if strings.Contains(task, "slow") {
		c := exec.Command("sleep", "30")
		c.Start()
		os.WriteFile("child", []byte(fmt.Sprint(c.Process.Pid)), 0o600)
		time.Sleep(30 * time.Second)
	}
}

func playClaude() {
	in := reader()
	m := in.next()
	b, _ := json.Marshal(m)
	os.WriteFile("prompt", b, 0o600)
	task, ok := at(m, "message", "content").(string)
	if !ok { // with a picture
		task = at(at(m, "message", "content").([]any)[0], "text").(string)
	}
	task, _, _ = strings.Cut(task, "\n") // without what is told to every agent
	put(map[string]any{"type": "system", "subtype": "init", "session_id": "c-1"})
	common(task)
	ask := func(tool string, input any) any {
		put(map[string]any{"type": "control_request", "request_id": "r-1", "request": map[string]any{"subtype": "can_use_tool", "tool_name": tool, "input": input}})
		m := in.next()
		if at(m, "response", "request_id") != "r-1" {
			os.Exit(3)
		}
		return at(m, "response", "response")
	}
	reply := "Fixed it.\n\nDetails"
	if strings.Contains(task, "patient") {
		put(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": "Read", "input": map[string]any{"file_path": "/home/me/shop/look.go"}}}}})
		os.WriteFile("ready", nil, 0o600)
		for {
			if _, err := os.Stat("go"); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		put(map[string]any{"type": "result", "subtype": "success", "result": "alone", "session_id": "c-1"})
		reply = fmt.Sprint("then heard ", at(in.next(), "message", "content"))
	}
	if strings.Contains(task, "permit") {
		r := ask("Bash", map[string]any{"command": "make install"})
		reply = fmt.Sprint(at(r, "behavior"), ": ", at(r, "message"), at(r, "updatedInput", "command"))
	}
	if strings.Contains(task, "question") {
		r := ask("AskUserQuestion", map[string]any{"questions": []any{map[string]any{"question": "Which colour?", "options": []any{map[string]any{"label": "Red"}, map[string]any{"label": "Blue"}}}}})
		reply = fmt.Sprint("answer ", at(r, "updatedInput", "answers", "Which colour?"), at(r, "message"))
	}
	if strings.Contains(task, "limit") {
		put(map[string]any{"type": "result", "is_error": true, "result": "You have hit your limit", "session_id": "c-1"})
		os.Exit(1)
	}
	put(map[string]any{"type": "result", "subtype": "success", "result": reply, "session_id": "c-1"})
	in.next()
}

func playACP(name string) {
	in := reader()
	id := any(nil)
	note := func(u map[string]any) {
		put(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"update": u}})
	}
	say := func(s string) {
		note(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "m", "content": map[string]any{"type": "text", "text": s}})
	}
	log := ""
	for {
		m := in.next()
		id = m["id"]
		log += fmt.Sprint(m["method"], " ", at(m, "params", "sessionId"), " ", at(m, "params", "value"), "\n")
		os.WriteFile("log", []byte(log), 0o600)
		result := map[string]any{"agentCapabilities": map[string]any{"promptCapabilities": map[string]any{"image": true}}}
		switch m["method"] {
		case "session/new", "session/load":
			if m["method"] == "session/load" {
				say("What was said the last time.")
			} else {
				result["sessionId"] = name + "-1"
			}
			result["configOptions"] = []any{map[string]any{"id": "mode"}, map[string]any{"id": "allow_all"}}
		case "session/prompt":
			task := at(m["params"].(map[string]any)["prompt"].([]any)[0], "text").(string)
			b, _ := json.Marshal(m)
			os.WriteFile("prompt", b, 0o600)
			common(task)
			say("Let me look.")
			note(map[string]any{"sessionUpdate": "tool_call", "title": "look", "kind": "read"})
			switch {
			case strings.HasPrefix(task, "While you"): // it was said after the turn
				say("then heard " + task)
			case strings.HasPrefix(task, "patient"):
				os.WriteFile("ready", nil, 0o600)
				more := in.next()
				text := at(more["params"].(map[string]any)["prompt"].([]any)[0], "text")
				switch name {
				case "copilot": // takes it at its next step, as one turn
					say(fmt.Sprint("heard ", text))
					put(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "cancelled"}})
				case "agy": // one turn after the other
					say("the first answer")
					put(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
					say(fmt.Sprint("heard ", text))
				default: // not while it works
					put(map[string]any{"jsonrpc": "2.0", "id": more["id"], "error": map[string]any{"code": -1, "message": "busy"}})
					say("alone")
					put(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
					continue
				}
				id = more["id"]
			case strings.HasPrefix(task, "permit"):
				put(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "session/request_permission", "params": map[string]any{
					"toolCall": map[string]any{"title": "Install", "kind": "execute", "rawInput": map[string]any{"CommandLine": "make install"}},
					"options":  []any{map[string]any{"optionId": "always", "kind": "allow_always"}, map[string]any{"optionId": "yes", "kind": "allow_once"}, map[string]any{"optionId": "no", "kind": "reject_once"}}}})
				say(fmt.Sprint("chose ", at(in.next(), "result", "outcome", "optionId")))
			case strings.HasPrefix(task, "question"):
				say("Two ways.\n\n**QUESTION: Which colour?**")
			case strings.HasPrefix(task, "The answer"), strings.HasPrefix(task, "The user refused"):
				say("told " + task)
			default:
				say("Fixed it.\n\nDetails")
			}
			result["stopReason"] = "end_turn"
		}
		put(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
}
