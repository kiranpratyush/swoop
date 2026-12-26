package e2e

import (
	"cmp"
	"os"
	"strings"
	"testing"
	"time"
)

// Between stretches nothing is sent to a model, and the change on screen wakes it.
func TestLongJobWakesOnChange(t *testing.T) {
	pop := reply{calls: []call{{name: "left_click", input: `{"coordinate":[600,333]}`}}}
	again := reply{text: "ONGOING 60: popped; waiting for the next"}
	w := setupApp(t, "pop.py", again, pop, again, pop, again, pop, reply{text: "Won."}, reply{text: "Won."})
	t0 := time.Now()
	out, _ := w.swoop("-brain=off", "keep popping until the game is over")
	if n := len(w.events("pop")); n != 3 || len(w.events("early")) != 0 || !strings.Contains(out, "\nWon.\n") {
		t.Errorf("%d pops, %d early\n%s", n, len(w.events("early")), out)
	}
	if n := len(w.requests()); n != 8 {
		t.Errorf("%d requests, want 8: nothing may be asked while waiting", n)
	}
	if took := time.Since(t0); took > 25*time.Second {
		t.Errorf("took %v", took)
	}
	if q := said(w.requests()[1]); !strings.Contains(q, "keep popping") || !strings.Contains(q, "The screen changed") {
		t.Errorf("woken without the job: %s", q)
	}
}

// TestLiveLong needs more rounds than a planner would push for by itself, and more than
// fit in one conversation.
func TestLiveLong(t *testing.T) {
	for _, planner := range strings.Fields(cmp.Or(os.Getenv("SWOOP_PLANNERS"), "off claude-sonnet-5-6")) {
		t.Run(planner, func(t *testing.T) {
			w := liveApp(t, "pop.py")
			out, _ := w.swoop("-via", "claude", "-planner", planner, "-advisor", "off", "-triage", "claude-haiku-5-5", "-context", "14000", "Play this game: press the button each time it says pop now, never while it says wait. Keep going until the game is over.")
			if a, b := len(w.events("pop")), len(w.events("early")); a != 8 || b > 0 || !strings.Contains(out, "  ongoing (") {
				t.Errorf("lost: %d pops, %d early", a, b)
			}
		})
	}
}
