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
	script := "#!/bin/sh\ntouch started\nwhile [ ! -e go ]; do sleep 0.05; done\n" + `echo '{"result":"It is off by one.","session_id":"s"}'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	there := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	out, in := w.session("-via", "api", "-brain=off", "-voice=false")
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
