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
	n := 0
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var q struct {
			ID     json.RawMessage
			Method string
			Params struct {
				McpServers []struct {
					URL     string
					Headers []struct{ Value string }
				}
				Prompt []struct{ Type, Text string }
			}
		}
		json.Unmarshal(in.Bytes(), &q)
		var result any = map[string]any{}
		switch q.Method {
		case "session/new":
			url, auth = q.Params.McpServers[0].URL, q.Params.McpServers[0].Headers[0].Value
			result = map[string]any{"sessionId": "s"}
		case "session/prompt":
			n++
			all := ""
			for _, p := range q.Params.Prompt {
				all += p.Text
			}
			text("", "Info: a notice")
			text("a", "Let me see.")
			update(map[string]any{"sessionUpdate": "tool_call", "title": "swoop-act", "content": []any{}})
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"act","arguments":{"actions":[{"action":"set","name":"alarm","value":"%d"}]}}}`, n, n)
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

func TestCopilot(t *testing.T) {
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
