package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"swoop/internal/sim"
)

func TestMain(m *testing.M) {
	if os.Getenv("SWOOP_FAKE_COPILOT") != "" {
		fakeCopilot()
		return
	}
	os.Exit(m.Run())
}

// fakeCopilot speaks the protocol as version 1.0.129 of the real one does. It sets the
// alarm to the number of messages so far, and repeats what it was told.
func fakeCopilot() {
	var url, auth string
	say := func(v any) { b, _ := json.Marshal(v); fmt.Printf("%s\n", b) }
	update := func(u map[string]any) {
		say(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s", "update": u}})
	}
	text := func(id, s string) {
		update(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": map[string]any{"type": "text", "text": s}})
	}
	n, effort := 0, ""
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var q struct {
			ID     json.RawMessage
			Method string
			Params struct {
				McpServers []struct {
					URL     string
					Headers []struct{ Value string }
				}
				Prompt          []struct{ Type, Text string }
				ConfigID, Value string
			}
		}
		json.Unmarshal(in.Bytes(), &q)
		var result any = map[string]any{}
		switch q.Method {
		case "session/new":
			url, auth = q.Params.McpServers[0].URL, q.Params.McpServers[0].Headers[0].Value
			result = json.RawMessage(`{"sessionId":"s","configOptions":[{"id":"reasoning_effort","category":"thought_level","currentValue":"medium","options":[{"value":"low"},{"value":"medium"}]}]}`)
		case "session/set_config_option":
			effort = q.Params.ConfigID + "=" + q.Params.Value
		case "session/prompt":
			n++
			all := ""
			for _, p := range q.Params.Prompt {
				all += p.Text
			}
			if effort != "reasoning_effort=low" {
				panic("asked to work at effort " + effort)
			}
			text("", "Info: a notice")
			text("a", "Let me see.")
			update(map[string]any{"sessionUpdate": "tool_call", "title": "swoop-act", "content": []any{}})
			more := ""
			if strings.Contains(all, "finish it") {
				more = `,{"action":"finish","text":"The alarm is set."}`
			}
			if strings.Contains(all, "finish badly") {
				more = `,{"action":"set","name":"nonsense","value":"1"},{"action":"finish","text":"All set."}`
			}
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"act","arguments":{"actions":[{"action":"set","name":"alarm","value":"%d"}%s]}}}`, n, n, more)
			r, _ := http.NewRequest("POST", url, strings.NewReader(body))
			r.Header.Set("Authorization", auth)
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				panic(err)
			}
			b, _ := io.ReadAll(res.Body)
			text("b", fmt.Sprintf("told=%t ", strings.Contains(all, "<instructions>")))
			text("b", fmt.Sprintf("asked=%t acted=%t", strings.Contains(all, "<request>"), bytes.Contains(b, []byte("Carried out: 1 of 1"))))
			result = map[string]any{"stopReason": "end_turn"}
		}
		say(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}
}

func fake(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	name := "copilot"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), self, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("SWOOP_FAKE_COPILOT", "1")
}

// A reply that comes with the actions ends the run, if they went well, and what the CLI
// still says afterwards is not taken for the next reply.
func TestFinish(t *testing.T) {
	fake(t)
	o := sim.New()
	c, err := NewCLI(Config{Model: "copilot/some-model", MaxTurns: 5, Log: io.Discard}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i, x := range []struct{ task, want string }{
		{"finish it", "The alarm is set."},
		{"set the alarm", "told=false asked=true acted=true"},
		{"finish it again", "The alarm is set."},
		{"finish it once more", "The alarm is set."},
		{"finish badly", "told=false asked=true acted=false"},
	} {
		r, err := c.Run(context.Background(), x.task, nil)
		if err != nil || r != x.want || o.Settings["alarm"] != fmt.Sprint(i+1) {
			t.Errorf("%s: %q %v, alarm %q", x.task, r, err, o.Settings["alarm"])
		}
	}
	o.Overheard("and the lights") // the model has to hear of that first
	if r, err := c.Run(context.Background(), "set the alarm", nil); err != nil || !strings.HasPrefix(r, "told=false") {
		t.Error(r, err)
	}
}

func TestLeastEffort(t *testing.T) {
	var all []copilotOption
	json.Unmarshal([]byte(`[{"id":"mode","category":"mode","options":[{"value":"low"}]},{"id":"e","category":"thought_level","options":[{"value":"none"},{"value":"low"},{"value":"medium"}]}]`), &all)
	if _, v := leastEffort(all, true); v != "none" {
		t.Error("acting:", v)
	}
	if _, v := leastEffort(all, false); v != "low" {
		t.Error("planning:", v)
	}
	if id, _ := leastEffort(all[:1], true); id != "" {
		t.Error("a model without levels:", id)
	}
}

func TestForgetsItsOwnSession(t *testing.T) {
	in := t.TempDir()
	mine, other := "0767e010-5c48-4a13-a10b-d610a876e01d", "80ed568e-fe2d-4244-9a1c-3e8de5594b17"
	for _, id := range []string{mine, other} {
		os.MkdirAll(filepath.Join(in, id), 0o700)
	}
	for _, id := range []string{"", "..", "s", mine} {
		(&copilotProc{keeps: in, session: id}).forget()
	}
	left, _ := os.ReadDir(in)
	if len(left) != 1 || left[0].Name() != other {
		t.Errorf("left %v", left)
	}
}

func TestCopilot(t *testing.T) {
	fake(t)
	o := sim.New()
	c, err := NewCLI(Config{Model: "copilot/some-model", MaxTurns: 5, Log: io.Discard}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i, want := range []string{"told=true asked=true acted=true", "told=false asked=true acted=true"} {
		r, err := c.Run(context.Background(), "set the alarm", nil)
		if err != nil || r != want || o.Settings["alarm"] != fmt.Sprint(i+1) {
			t.Errorf("%q %v, alarm %q", r, err, o.Settings["alarm"])
		}
	}
	c.kill() // the next message starts another
	if r, err := c.Run(context.Background(), "again", nil); err != nil || !strings.HasPrefix(r, "told=true") {
		t.Error(r, err)
	}
}
