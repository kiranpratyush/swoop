//go:build linux

package e2e

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A command runs only after a typed yes, and the model gets to see its output.
func TestCommandNeedsApproval(t *testing.T) {
	touch := func(name string) reply {
		return reply{calls: []call{{name: "run", input: fmt.Sprintf(`{"command":"touch %s && echo made-$((40+2))"}`, name)}}}
	}
	w := setupApp(t, "", touch("one"), reply{text: "Left it."}, touch("two"), reply{text: "Made it."})
	there := func(name string) bool { _, err := os.Stat(filepath.Join(filepath.Dir(w.log), name)); return err == nil }
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	asked := func(n int) func() bool {
		return func() bool { return strings.Count(out.String(), "Allow this?") == n }
	}
	last := func() string {
		r := w.requests()
		m := r[len(r)-1].Messages
		return fmt.Sprint(m[len(m)-1].Content)
	}

	io.WriteString(in, "please make the first file\n")
	w.until("the question", asked(1))
	if !strings.Contains(out.String(), "touch one && echo made-$((40+2))") {
		t.Error("the command is not shown as it is")
	}
	io.WriteString(in, "no\n")
	w.until("the refusal", func() bool { return strings.Contains(out.String(), "Left it.") })
	if there("one") || !strings.Contains(last(), "the user said no") {
		t.Errorf("made: %v, the model was told %s", there("one"), last())
	}

	io.WriteString(in, "please make the second file\n")
	w.until("the second question", asked(2))
	if there("two") {
		t.Error("it did not wait")
	}
	time.Sleep(time.Second) // a yes that comes at once is not meant for the question
	io.WriteString(in, "yes\n")
	w.until("the reply", func() bool { return strings.Contains(out.String(), "Made it.") })
	if !there("two") || !strings.Contains(last(), "made-42") {
		t.Errorf("made: %v, the model was told %s", there("two"), last())
	}
	log, _ := os.ReadFile(filepath.Join(filepath.Dir(w.log), "swoop", "approvals.jsonl"))
	if s := string(log); strings.Count(s, "\n") != 2 || !strings.Contains(s, `"decision":"no"`) || !strings.Contains(s, `"decision":"yes"`) {
		t.Errorf("the record: %s", s)
	}
}

// swoop trust lets a running swoop go ahead without asking, until it is told again.
func TestTrust(t *testing.T) {
	touch := func(name string) reply {
		return reply{calls: []call{{name: "run", input: fmt.Sprintf(`{"command":"touch %s"}`, name)}}}
	}
	w := setupApp(t, "", touch("one"), reply{text: "Made one."}, touch("two"), reply{text: "Left it."})
	there := func(name string) bool { _, err := os.Stat(filepath.Join(filepath.Dir(w.log), name)); return err == nil }
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	toggle := func(want string) {
		t.Helper()
		c := exec.Command(bin, "trust")
		c.Env = w.env
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("swoop trust: %v %s", err, b)
		}
		w.until(want, func() bool { return strings.Contains(out.String(), want) })
	}
	io.WriteString(in, "\n")
	w.until("the start", func() bool { return strings.Contains(out.String(), "via the API") })
	toggle("nothing needs your approval")
	io.WriteString(in, "please make the first file\n")
	w.until("the reply", func() bool { return strings.Contains(out.String(), "Made one.") })
	if !there("one") || strings.Contains(out.String(), "Allow this?") {
		t.Errorf("made: %v\n%s", there("one"), out.String())
	}
	toggle("asking for approval again")
	io.WriteString(in, "please make the second file\n")
	w.until("the question", func() bool { return strings.Contains(out.String(), "Allow this?") })
	io.WriteString(in, "no\n")
	w.until("the refusal", func() bool { return strings.Contains(out.String(), "Left it.") })
	if there("two") {
		t.Error("made though refused")
	}
}

func TestNobodyToApprove(t *testing.T) {
	w := setupApp(t, "", reply{calls: []call{{name: "run", input: `{"command":"touch one"}`, delay: time.Second}}}, reply{text: "Could not."})
	w.swoop("-via", "api", "-panel=false", "make a file")
	if _, err := os.Stat(filepath.Join(filepath.Dir(w.log), "one")); err == nil {
		t.Error("a command ran though nobody could be asked")
	}
}

// The user may think about it for longer than the CLI waits for a tool by itself.
func TestLiveSlowApproval(t *testing.T) {
	w := liveApp(t, "")
	out, in := w.session("-via", "claude", "-planner", "off", "-voice=false")
	io.WriteString(in, "use the run tool to do exactly this: echo pear-$((40+2)) and tell me what it printed\n")
	w.until("the question", func() bool { return strings.Contains(out.String(), "Allow this?") })
	time.Sleep(65 * time.Second)
	io.WriteString(in, "yes\n")
	w.until("the output", func() bool { return strings.Contains(out.String(), "pear-42") })
	if n := strings.Count(out.String(), "Allow this?"); n != 1 {
		t.Errorf("asked %d times", n)
	}
}
