//go:build linux

package e2e

import (
	"cmp"
	"io"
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
	out, _ := w.swoop("-planner=off", "keep popping until the game is over")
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

// TestLiveInbox is an ordinary job that goes on, with what a voice session is like around
// it: words that were never said, impatience, and a wish that has to hold to the end.
func TestLiveInbox(t *testing.T) {
	for _, planner := range strings.Fields(cmp.Or(os.Getenv("SWOOP_PLANNERS"), "claude-sonnet-5-6")) {
		t.Run(planner, func(t *testing.T) {
			w := liveApp(t, "inbox.py")
			out, in := w.session("-via", "claude", "-voice=false", "-planner", planner, "-advisor", "off", "-triage", "claude-haiku-5-5")
			say := func(s string) { io.WriteString(in, s+"\n") }
			n := func(k int) func() bool { return func() bool { return len(w.events("save")) >= k } }
			say("Type each new item number into the field and save it, until it says closed")
			w.until("the first code", n(1))
			say("From family.")
			w.until("the second code", n(2))
			say("don't ask me anything, and from now on type them in lower case")
			time.Sleep(time.Second)
			say("check now")
			w.until("the fourth code", n(4))
			say("check now")
			w.until("the end", func() bool { return strings.Contains(out.String(), "  done in") })
			var got []string
			for _, e := range w.events("save") {
				got = append(got, e["text"].(string))
			}
			t.Logf("saved %q", got)
			if len(got) != 5 || got[0] != "4821" || got[3] != "tr88" || got[4] != "6062" {
				t.Error("not every item was saved as asked")
			}
		})
	}
}

// TestLiveCorrections: a remark on the last result must improve it, not raise a question,
// and what was done without a model is known to it.
func TestLiveCorrections(t *testing.T) {
	w := live(t)
	out, in := w.session("-via", "claude", "-voice=false", "-planner", cmp.Or(os.Getenv("SWOOP_PLANNER"), "claude-sonnet-5-6"), "-advisor", "off", "-triage", "claude-haiku-5-5")
	for i, a := range []string{"write a two line poem about rain in the text field, don't submit it", "No, that does not look good.", "make it funnier", "now press submit"} {
		io.WriteString(in, a+"\n")
		w.until("the reply to "+a, func() bool { return strings.Count(out.String(), "  done in") > i })
		if n := strings.Count(out.String(), `"action": "type"`) + strings.Count(out.String(), `"action":"type"`); n < min(i, 2)+1 {
			t.Errorf("%q changed nothing", a)
			break
		}
	}
	t.Log(w.events("submit"))
}
