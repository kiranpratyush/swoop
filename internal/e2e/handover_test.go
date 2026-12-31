//go:build linux

package e2e

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Work given to another agent goes on beside swoop, and swoop goes on with what came of it.
func TestHandover(t *testing.T) {
	w := setupApp(t, "",
		reply{calls: []call{{name: "handover", input: `{"agent":"claude","task":"find the bug","folder":"~","then":"note the cause down"}`}}},
		reply{text: "Claude is at it."}, reply{text: "Four."}, reply{text: "Noted it."})
	dir := filepath.Dir(w.log)
	script := "#!/bin/sh\ntouch started\nwhile [ ! -e go ]; do sleep 0.05; done\n" + `echo '{"type":"result","result":"It is off by one.","session_id":"s"}'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	there := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	says := func(s string) func() bool { return func() bool { return strings.Contains(out.String(), s) } }

	io.WriteString(in, "have claude find the bug\n")
	w.until("the question", says("Allow this?"))
	if there("started") {
		t.Error("it did not wait for the user")
	}
	time.Sleep(time.Second) // a yes that comes at once is not meant for the question
	io.WriteString(in, "yes\n")
	w.until("the start", says("Claude is at it."))
	io.WriteString(in, "please tell me what two and two is\n")
	w.until("something else meanwhile", says("Four."))
	os.WriteFile(filepath.Join(dir, "go"), nil, 0o600)
	w.until("the rest", says("Noted it."))
	r := w.requests()
	m := r[len(r)-1].Messages
	if last := fmt.Sprint(m[len(m)-1].Content); !strings.Contains(last, "note the cause down") || !strings.Contains(last, "It is off by one.") {
		t.Errorf("the model was told %s", last)
	}
}

// What the agent may not do by itself, and what it wants to know, comes to the user through
// swoop, also while they have swoop do something else.
func TestHandoverAsks(t *testing.T) {
	w := setupApp(t, "",
		reply{calls: []call{{name: "handover", input: `{"agent":"claude","task":"install it","folder":"~"}`}}},
		reply{text: "Claude is at it."}, reply{text: "Four."},
		reply{calls: []call{{name: "handover", input: `{"op":"answer","answer":"the blue one"}`}}}, reply{text: "Told it."})
	dir := filepath.Dir(w.log)
	script := `#!/bin/sh
read task
echo '{"type":"control_request","request_id":"1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make install"}}}'
read a; echo "$a" >>heard
echo '{"type":"control_request","request_id":"2","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make clean"}}}'
read a; echo "$a" >>heard
echo '{"type":"control_request","request_id":"3","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which one?"}]}}}'
read a; echo "$a" >>heard
echo '{"type":"result","result":"All installed.","session_id":"s"}'
read end
`
	if err := os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	heard := func() []string {
		b, _ := os.ReadFile(filepath.Join(dir, "heard"))
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	says := func(s string, n int) func() bool {
		return func() bool { return strings.Count(out.String(), s) >= n }
	}
	yes := func() {
		time.Sleep(time.Second) // a yes that comes at once is not meant for the question
		io.WriteString(in, "yes\n")
	}
	io.WriteString(in, "have claude install it\n")
	w.until("the first question", says("Allow this?", 1))
	yes()
	w.until("claude's wish", says("make install", 1))
	w.until("the end of the request", says("done in", 1))
	io.WriteString(in, "please tell me what two and two is\n")
	w.until("something else meanwhile", says("Four.", 1))
	w.until("the wish again", says("make install", 2))
	yes()
	w.until("the next wish", says("make clean", 1))
	time.Sleep(time.Second)
	io.WriteString(in, "no, keep the old files\n")
	w.until("the question", says("Claude Code asks: Which one?", 1))
	io.WriteString(in, "the blue one please\n")
	w.until("the result", says("All installed.", 1))
	h := heard()
	if len(h) != 3 || !strings.Contains(h[0], `"allow"`) || !strings.Contains(h[1], `"deny"`) || !strings.Contains(h[1], "keep the old files") || !strings.Contains(h[2], "the blue one") {
		t.Errorf("claude heard %q", h)
	}
	r := w.requests()
	if all := fmt.Sprint(r[len(r)-1].Messages); !strings.Contains(all, "waits for the user's answer") {
		t.Error("the model did not know of the question")
	}
}

// swoop may wait for the agent in the middle of a request. The agent's wish is shown then too,
// or both would wait for ever, and its result is what swoop goes on with.
func TestHandoverWithin(t *testing.T) {
	w := setupApp(t, "",
		reply{calls: []call{{name: "handover", input: `{"agent":"claude","task":"find the name","folder":"~"}`}}},
		reply{text: "ONGOING 60: waiting for Claude"}, reply{text: "DONE: Opened lambda-7."})
	dir := filepath.Dir(w.log)
	script := `#!/bin/sh
read task
echo '{"type":"control_request","request_id":"1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make names"}}}'
read a; echo "$a" >>heard
echo '{"type":"result","result":"It is lambda-7.","session_id":"s"}'
read end
`
	if err := os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	says := func(s string) func() bool { return func() bool { return strings.Contains(out.String(), s) } }
	yes := func() {
		time.Sleep(time.Second) // a yes that comes at once is not meant for the question
		io.WriteString(in, "yes\n")
	}
	io.WriteString(in, "have claude find the name and then open it\n")
	w.until("the first question", says("Allow this?"))
	yes()
	w.until("claude's wish while swoop waits", says("make names"))
	yes()
	w.until("the rest of the request", says("Opened lambda-7."))
	r := w.requests()
	if last := fmt.Sprint(r[len(r)-1].Messages); !strings.Contains(last, "It is lambda-7.") {
		t.Errorf("the model was not told: %s", last)
	}
}
