package handover

import (
	"os"
	"strings"
	"testing"
)

// With SWOOP_LIVE=1, whether the real programs still take and answer work as they did.
func TestLiveAgents(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to use the real agents")
	}
	for _, a := range installed() {
		if a.report {
			continue // it would open a window
		}
		t.Run(a.name, func(t *testing.T) {
			t.Parallel()
			p := New()
			defer p.Close()
			dir := folder(t)
			s, err := use(p, input{Agent: a.name, Task: "Write the word plum to a.txt. Remember the number 4711.", Folder: dir})
			if err != nil || !strings.Contains(s, "<answer>") || !strings.Contains(read(t, dir, "a.txt"), "plum") {
				t.Fatal(s, err)
			}
			if s, err = use(p, input{Task: "Which number were you to remember?", Job: 1}); err != nil || !strings.Contains(s, "4711") {
				t.Error("it does not go on where it was:", s, err)
			}
		})
	}
}
