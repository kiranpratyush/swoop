package handover

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"swoop/internal/agents"
	"swoop/internal/tool"
)

// With SWOOP_LIVE=1, whether the real programs still take work, ask and answer as they did.
func TestLiveAgents(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to use the real agents")
	}
	for _, k := range known {
		if at, err := exec.LookPath(k.name); err == nil {
			agents.Set(k.name + "=" + at)
		}
	}
	for _, a := range configured() {
		t.Run(a.name, func(t *testing.T) {
			t.Parallel()
			p := New()
			defer p.Close()
			var asked atomic.Int32
			p.Permit = func(_ context.Context, r tool.Request) error {
				t.Logf("%s: %s", r.Title, r.Text)
				asked.Add(1)
				return nil
			}
			p.Asked = func(j Job) {
				t.Logf("asks: %s", j.Question)
				use(p, input{Op: "answer", Job: j.ID, Answer: "plum"})
			}
			dir := folder(t)
			s, err := use(p, input{Agent: a.name, Folder: dir, Ask_All: true,
				Task: "First ask me which word I want, as only I can know it. Then use your shell to run: echo THEWORD > a.txt, with my word. Remember the number 4711."})
			if err != nil || !strings.Contains(s, "<answer>") {
				t.Fatal(s, err)
			}
			if got := read(t, dir, "a.txt"); !strings.Contains(got, "plum") {
				t.Errorf("wrote %q", got)
			}
			if asked.Load() == 0 && a.name != "opencode" { // which asks as the user has set it up
				t.Error("it did not ask for permission")
			}
			if s, err = use(p, input{Task: "Which number were you to remember?", Job: 1}); err != nil || !strings.Contains(s, "4711") {
				t.Error("it does not go on where it was:", s, err)
			}
		})
	}
}
