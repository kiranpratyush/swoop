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
	"strings"
	"testing"
	"time"

	"swoop/internal/loop"
	"swoop/internal/sim"
)

// fakeAgy speaks the protocol as version 1.6.4 of the real one does. At every message it
// asks to use a tool of its own and swoop's, and says what it was allowed. If it has swoop's
// it sets the alarm to the number of messages so far.
func fakeAgy() {
	if os.Getenv("SWOOP_FAKE_DIES") != "" {
		return
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	say := func(v map[string]any) {
		v["jsonrpc"] = "2.0"
		b, _ := json.Marshal(v)
		fmt.Printf("%s\n", b)
	}
	update := func(u map[string]any) {
		say(map[string]any{"method": "session/update", "params": map[string]any{"update": u}})
	}
	text := func(s string) {
		update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": s}})
	}
	may := func(call string) string {
		say(map[string]any{"id": 900, "method": "session/request_permission", "params": map[string]any{"toolCall": json.RawMessage(call),
			"options": json.RawMessage(`[{"optionId":"yes","kind":"allow_once"},{"optionId":"always","kind":"allow_always"},{"optionId":"no","kind":"reject_once"}]`)}})
		in.Scan()
		var a struct {
			Result struct{ Outcome struct{ OptionID string } }
		}
		json.Unmarshal(in.Bytes(), &a)
		return a.Result.Outcome.OptionID
	}
	var url, auth, model string
	// What it is told comes as an agent of swoop's own, in place of agy's.
	agent, _ := os.ReadFile(".agents/agents/swoop.md")
	told := strings.HasSuffix(strings.Join(os.Args, " "), "--agent swoop") && bytes.Contains(agent, []byte("excludeDefaultComponents: true")) && len(agent) > 200
	n := 0
	for in.Scan() {
		var q struct {
			ID     json.RawMessage
			Method string
			Params struct {
				McpServers []struct {
					URL     string
					Headers []struct{ Value string }
				}
				ModelID string
				Prompt  []struct{ Type, MimeType, Data, Text string }
			}
		}
		json.Unmarshal(in.Bytes(), &q)
		var result any = map[string]any{}
		switch q.Method {
		case "initialize":
			result = json.RawMessage(`{"agentCapabilities":{"promptCapabilities":{"audio":true}}}`)
		case "session/new":
			if s := q.Params.McpServers; len(s) > 0 {
				url, auth = s[0].URL, s[0].Headers[0].Value
			}
			result = json.RawMessage(`{"sessionId":"s","models":{"currentModelId":"default"},"configOptions":[{"id":"model"}]}`)
		case "session/set_model":
			model = q.Params.ModelID
		case "session/prompt":
			n++
			all, picture, sound := "", false, ""
			for _, p := range q.Params.Prompt {
				all += p.Text
				picture = picture || p.Type == "image" && p.MimeType == "image/jpeg" && p.Data != ""
				if p.Type == "audio" && p.MimeType == "audio/wav" {
					sound = " heard=" + p.Data
				}
			}
			if strings.Contains(all, "take your time") {
				text("Half a")
				if in.Scan(); !bytes.Contains(in.Bytes(), []byte("session/cancel")) {
					panic(in.Text())
				}
				say(map[string]any{"id": q.ID, "result": map[string]any{"stopReason": "cancelled"}})
				continue
			}
			text("Let me see.")
			shell := may(`{"name":"run_command","args":{"CommandLine":"ls"}}`)
			other := may(`{"name":"call_mcp_tool","args":{"ServerName":"other","ToolName":"act"}}`)
			act := may(`{"name":"call_mcp_tool","args":{"ServerName":"swoop","ToolName":"act"}}`)
			update(map[string]any{"sessionUpdate": "tool_call", "content": []any{}})
			acted := false
			if url != "" {
				r, _ := http.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"act","arguments":{"actions":[{"action":"set","name":"alarm","value":"%d"}]}}}`, n, n)))
				r.Header.Set("Authorization", auth)
				res, err := http.DefaultClient.Do(r)
				if err != nil {
					panic(err)
				}
				b, _ := io.ReadAll(res.Body)
				acted = bytes.Contains(b, []byte("Carried out: 1 of 1"))
			}
			update(map[string]any{"sessionUpdate": "usage_update", "used": 2000, "_meta": map[string]any{"antigravity": map[string]any{
				"turnUsage": map[string]any{"inputTokens": 9000, "cachedReadTokens": 1500, "outputTokens": 50}}}})
			text(fmt.Sprintf("%d %s told=%t picture=%t ", n, model, told, picture))
			text(fmt.Sprintf("shell=%s other=%s act=%s acted=%t%s", shell, other, act, acted, sound))
			result = map[string]any{"stopReason": "end_turn"}
		}
		say(map[string]any{"id": q.ID, "result": result})
	}
}

func TestAgyActs(t *testing.T) {
	fake(t, "agy")
	o := sim.New()
	c, err := NewCLI(Config{Model: "gemini-4-neon-low", MaxTurns: 5, Log: io.Discard}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i := range 2 {
		got, err := c.Run(context.Background(), "set the alarm", nil)
		want := fmt.Sprintf("%d gemini-4-neon-low told=true picture=false shell=no other=no act=yes acted=true", i+1)
		if err != nil || got != want || o.Settings["alarm"] != fmt.Sprint(i+1) {
			t.Errorf("%q %v, alarm %q, want %q", got, err, o.Settings["alarm"], want)
		}
	}
	if want := (cliUsage{In: 500, Read: 1500, Out: 50}); c.usage != want {
		t.Errorf("usage %+v", c.usage)
	}
}

// The recording goes to a model that can listen, once for each request.
func TestAgyListens(t *testing.T) {
	fake(t, "agy")
	c, err := NewCLI(Config{Model: "gemini-4-neon-low", MaxTurns: 5, Log: io.Discard}, sim.New())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := loop.WithSound(context.Background(), []byte("hello"))
	for i, want := range []bool{true, false, true} {
		if i == 2 { // the user has gone on
			loop.AddSound(ctx, []byte("hello"))
		}
		got, err := c.Run(ctx, "set the alarm", nil)
		if err != nil || strings.Contains(got, "heard=aGVsbG8=") != want {
			t.Errorf("message %d: %q %v, want sound: %t", i+1, got, err, want)
		}
	}
}

// A planner sees the screen and may use nothing, swoop's own tool included.
func TestAgyPlans(t *testing.T) {
	fake(t, "agy")
	m, err := NewCLIMind("gemini-helium-low", "", "You plan.")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ask := func(q, want string) {
		t.Helper()
		if got, err := m.Ask(context.Background(), q, []byte("a picture")); err != nil || got != want {
			t.Errorf("%q %v, want %q", got, err, want)
		}
	}
	ask("NEW: draw a horse", "1 gemini-helium-low told=true picture=true shell=no other=no act=no acted=false")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got, err := m.Ask(ctx, "take your time", nil); err == nil {
		t.Errorf("answered %q though nobody waited", got)
	}
	// It is still the same process, and the half answer is not taken for the next one.
	ask("NEW: and a cow", "3 gemini-helium-low told=true picture=true shell=no other=no act=no acted=false")
}

func TestAgyLive(t *testing.T) {
	if os.Getenv("SWOOP_LIVE_AGY") == "" {
		t.Skip("set SWOOP_LIVE_AGY=1 to run against the real agy")
	}
	t.Run("acts", func(t *testing.T) {
		t.Parallel()
		o := sim.New()
		c, err := NewCLI(Config{Model: "gemini-4-neon-low", MaxTurns: 6, Log: os.Stderr}, o)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		got, err := c.Run(ctx, "set alarm to 07:30", nil)
		if err != nil || o.Settings["alarm"] != "07:30" {
			t.Fatalf("%q %v, alarm %q", got, err, o.Settings["alarm"])
		}
	})
	t.Run("sees", func(t *testing.T) {
		t.Parallel()
		m, err := NewCLIMind("gemini-helium-low", "", aimPrompt)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		jpeg, _ := os.ReadFile("testdata/aim.jpg")
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		got, err := m.Ask(ctx, "the middle of the screen", jpeg)
		if err != nil || !strings.Contains(got, ",") {
			t.Fatalf("%q %v", got, err)
		}
		t.Log(got, m.(*cliMind).size, "tokens")
	})
}
