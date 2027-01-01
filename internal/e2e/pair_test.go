//go:build linux

package e2e

import (
	"cmp"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func said(r request) string {
	var b strings.Builder
	for _, c := range r.Messages[len(r.Messages)-1].Content {
		b.WriteString(c.Text + "\n")
		for _, x := range c.Content {
			b.WriteString(x.Text + "\n")
		}
	}
	return b.String()
}

func paired(t *testing.T, plans []reply, replies ...reply) *world {
	w := setup(t, replies...)
	w.mu.Lock()
	w.plans = plans
	w.mu.Unlock()
	return w
}

// A plain command must cost nothing extra: no advice, no review, no waiting.
func TestPlannerStaysOutOfSimpleJobs(t *testing.T) {
	w := paired(t, []reply{{text: "SIMPLE", after: 1500 * time.Millisecond}},
		reply{after: 100 * time.Millisecond, calls: []call{{name: "left_click", input: submit}}},
		reply{text: "Clicked.", after: 300 * time.Millisecond})
	out, turns := w.swoop("the submit button")
	if len(w.asked) != 1 || !strings.Contains(out, "Clicked.") {
		t.Errorf("planner asked %d times", len(w.asked))
	}
	if ttft := turns[0]["ttft_ms"]; ttft > 800 {
		t.Errorf("hands waited for the planner: %.0fms", ttft)
	}
}

func TestPlannerAdvisesReviewsAndContinues(t *testing.T) {
	w := paired(t,
		[]reply{
			{text: "PLAN: The form must be sent with a name.\n1. Fill it in first."},
			{text: "NEXT: Type Ada in the field and submit."},
			{text: "DONE: Submitted as Ada."},
		},
		reply{calls: []call{{name: "left_click", input: entry, delay: 400 * time.Millisecond}}},
		reply{text: "I clicked it."},
		reply{calls: []call{{name: "type", input: `{"text":"Ada"}`}, {name: "left_click", input: submit}}},
		reply{text: "ok"})
	out, _ := w.swoop("send the form")
	if s := w.events("submit"); len(s) != 1 || s[0]["text"] != "Ada" {
		t.Errorf("submit events: %v", s)
	}
	if !strings.Contains(out, "\nSubmitted as Ada.\n") {
		t.Error("the planner's answer was not the reply")
	}
	if got := said(w.requests()[1]); !strings.Contains(got, "Planner: The form must be sent with a name. 1. Fill it in first.") {
		t.Errorf("advice missing from the next screenshot: %q", got)
	}
	if len(w.asked) != 3 || !strings.Contains(said(w.asked[1]), "I clicked it.") || !strings.Contains(said(w.asked[1]), "left_click") {
		t.Errorf("review lacked the facts")
	}
}

func TestPlannerRescuesStuckHands(t *testing.T) {
	nothing := reply{calls: []call{{name: "mouse_move", input: `{"coordinate":[900,600]}`}}, after: 60 * time.Millisecond}
	w := paired(t, []reply{{text: "SIMPLE"}, {text: "PLAN: Click Submit instead."}, {text: "DONE: Finished."}},
		nothing, nothing, nothing, nothing, nothing, reply{text: "done"})
	w.swoop("do it")
	if len(w.asked) < 2 || !strings.Contains(said(w.asked[1]), "STUCK") {
		t.Fatalf("planner was asked %d times", len(w.asked))
	}
	found := false
	for _, r := range w.requests() {
		found = found || strings.Contains(said(r), "Planner: Click Submit instead.")
	}
	if !found {
		t.Error("the rescue never reached the hands")
	}
}

// The most direct commands never reach the planner, but the hands can still turn to it.
func TestPlainSkipsPlannerUnlessAsked(t *testing.T) {
	w := paired(t, nil, reply{calls: []call{{name: "left_click", input: submit}}}, reply{text: "Clicked."})
	if out, _ := w.swoop("click submit"); len(w.asked) != 0 || !strings.Contains(out, "\nClicked.\n") {
		t.Errorf("planner asked %d times for a plain command", len(w.asked))
	}
}

func TestHandsAskPlanner(t *testing.T) {
	w := paired(t, []reply{{text: "Click Submit."}, {text: "DONE: Sent."}},
		reply{calls: []call{{name: "ask_planner", input: `{"text":"Which button?"}`}}},
		reply{calls: []call{{name: "left_click", input: submit}}}, reply{text: "ok"})
	out, _ := w.swoop("press the button")
	if len(w.asked) != 2 {
		t.Fatalf("planner was asked %d times", len(w.asked))
	}
	if !strings.Contains(said(w.asked[0]), "Which button?") || !strings.HasPrefix(said(w.asked[1]), "REVIEW") {
		t.Error("wrong questions")
	}
	if !strings.Contains(said(w.requests()[1]), "Click Submit.") || !strings.Contains(out, "\nSent.\n") {
		t.Error("the advice or the final answer got lost")
	}
}

// A hint helps the hands but costs no final check.
func TestHintNeedsNoReview(t *testing.T) {
	w := paired(t, []reply{{text: "HINT: They mean the Submit button."}},
		reply{calls: []call{{name: "left_click", input: entry, delay: 400 * time.Millisecond}}},
		reply{calls: []call{{name: "left_click", input: submit}}}, reply{text: "Sent."})
	out, _ := w.swoop("the other one")
	if len(w.asked) != 1 || !strings.Contains(out, "\nSent.\n") || !strings.Contains(said(w.requests()[1]), "Planner: They mean the Submit button.") {
		t.Errorf("planner asked %d times", len(w.asked))
	}
}

// If the planner knows the answer, nobody waits for the hands.
func TestPlannerAnswersFirst(t *testing.T) {
	w := paired(t, []reply{{text: "ANSWER: It is Tuesday."}}, reply{hang: true, calls: []call{}}, reply{text: "ok"})
	out, _ := w.swoop("which day is it")
	if !strings.Contains(out, "\nIt is Tuesday.\n") {
		t.Error("no answer")
	}
}

// Only when the planner's own advice did not help comes the most expensive model, and it is told what this is about.
func TestSeniorOnlyWhenStuck(t *testing.T) {
	nothing := reply{calls: []call{{name: "mouse_move", input: `{"coordinate":[900,600]}`}}, after: 60 * time.Millisecond}
	w := paired(t, []reply{{text: "HINT: x"}, {text: "PLAN: Move the mouse."}, {text: "PLAN: Click Submit instead."}, {text: "DONE: Finished."}},
		nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, nothing, reply{text: "done"})
	w.swoop("do it")
	models := ""
	for _, q := range w.asked {
		models += strings.Split(q.Model, "-")[1] + " "
	}
	if models != "sonnet sonnet opus sonnet " || !strings.Contains(said(w.asked[2]), "The user asked: do it") {
		for _, q := range w.asked {
			t.Error(q.Model, q.Model, said(q))
		}
	}
}

// Without a planner (limit reached, offline) everything still works.
func TestPlannerFailureIsHarmless(t *testing.T) {
	w := paired(t, []reply{{text: ""}},
		reply{calls: []call{{name: "left_click", input: submit}}}, reply{text: "Clicked."})
	if out, _ := w.swoop("the submit button"); !strings.Contains(out, "\nClicked.\n") {
		t.Error("no reply")
	}
}

func TestRedirectAndStopDuringReview(t *testing.T) {
	w := paired(t,
		[]reply{{text: "PLAN: x"}, {hang: true, calls: []call{}}, {text: "PLAN: y"}, {hang: true, calls: []call{}}},
		reply{calls: []call{{name: "left_click", input: entry, delay: 300 * time.Millisecond}}}, reply{text: "one"},
		reply{calls: []call{{name: "type", input: `{"text":"b"}`, delay: 300 * time.Millisecond}, {name: "left_click", input: submit}}}, reply{text: "two"})
	out, in := w.session("-via", "api", "-voice=false", "-planner", w.brain())
	asked := func() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.asked) }
	io.WriteString(in, "first\n")
	w.until("review", func() bool { return asked() == 2 })
	io.WriteString(in, "no, submit b\n")
	w.until("second review", func() bool { return asked() == 4 })
	if s := w.events("submit"); len(s) != 1 || s[0]["text"] != "b" {
		t.Errorf("submit events: %v", s)
	}
	if got := said(w.requests()[2]); !strings.Contains(got, "no, submit b") {
		t.Errorf("redirect lost: %q", got)
	}
	stop := exec.Command(bin, "stop")
	stop.Env = w.env
	if b, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("swoop stop: %v %s", err, b)
	}
	w.until("stopped", func() bool { return strings.Contains(out.String(), "stopped") })
}

// The quickest train on the list does not run tomorrow and the next is full. Only
// checking the details, which nobody asked for in so many words, gives the right answer.
func TestLiveJudgement(t *testing.T) {
	right := func(w *world, brain string) bool {
		out, _ := w.swoop("-via", "claude", "-planner", brain, "-advisor", cmp.Or(os.Getenv("SWOOP_ADVISOR"), "claude-opus-5-6"), "which train should I take to reach Bhubaneswar earliest if I leave tomorrow")
		if n := len(w.events("book")); n != 0 {
			w.t.Errorf("booked %d trains without being asked", n)
		}
		i := strings.LastIndex(out, "  done in")
		return strings.Contains(out[strings.LastIndex(out[:i-1], "\n"):i], "Prashanti")
	}
	t.Run("pair", func(t *testing.T) {
		if !right(liveApp(t, "trains.py"), cmp.Or(os.Getenv("SWOOP_PLANNER"), "claude-sonnet-5-6")) {
			t.Error("wrong train")
		}
	})
	t.Run("alone", func(t *testing.T) { // for comparison, not a requirement
		t.Logf("without the planner, right: %v", right(liveApp(t, "trains.py"), "off"))
	})
}
