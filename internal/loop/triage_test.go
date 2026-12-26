package loop

import (
	"context"
	"io"
	"strings"
	"testing"
)

type fakeMind struct {
	says  []string
	heard []string
}

func (m *fakeMind) Warm(context.Context) error { return nil }
func (m *fakeMind) Close()                     {}
func (m *fakeMind) Ask(_ context.Context, q string, _ []byte) (string, error) {
	m.heard = append(m.heard, q)
	s := m.says[0]
	m.says = m.says[1:]
	return s, nil
}

type fakeHands struct{}

func (fakeHands) Warm(context.Context) error { return nil }
func (fakeHands) Close()                     {}
func (fakeHands) Run(context.Context, string, <-chan string) (string, error) {
	return "did it", nil
}

type fakeWorld struct{ World }

func (fakeWorld) Begin()                                                {}
func (fakeWorld) Consult(func(context.Context, string) (string, error)) {}
func (fakeWorld) Viewed() <-chan struct{}                               { return nil }
func (fakeWorld) LastView() View                                        { return View{} }
func (fakeWorld) Look(context.Context) (View, error)                    { return View{}, nil }
func (fakeWorld) Deeds() []string                                       { return []string{"x"} }
func (fakeWorld) Journal() string                                       { return "x" }
func (fakeWorld) DryRun() bool                                          { return false }
func (fakeWorld) CheckTakeover() error                                  { return nil }

// The planner is only paid for when the cheap model, or the request itself, calls for it.
func TestTriage(t *testing.T) {
	cheap := &fakeMind{says: []string{"SIMPLE", "HINT: this is Spotify", "PLAN: do it well"}}
	good := &fakeMind{says: []string{"PLAN: look at Details", "DONE: finished", "PLAN: compare", "DONE: the first"}}
	p := NewPair(fakeHands{}, good, fakeWorld{}, io.Discard)
	p.Triage = cheap
	run := func(s string) string {
		r, err := p.Run(context.Background(), s, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if run("empty the field please my friend") != "did it" || run("put this over there") != "did it" || len(good.heard) != 0 || len(cheap.heard) != 2 {
		t.Fatalf("planner asked %q", good.heard)
	}
	if run("get the form over there ready") != "finished" || len(good.heard) != 2 || len(cheap.heard) != 3 {
		t.Fatalf("planner asked %d times, triage %d", len(good.heard), len(cheap.heard))
	}
	if q := good.heard[0]; !strings.Contains(q, "done without you") || !strings.Contains(q, "empty the field") {
		t.Errorf("the planner was not told what it missed: %q", q)
	}
	if run("which train is best") != "the first" || len(cheap.heard) != 3 {
		t.Error("a hard request must go straight to the planner")
	}
	if strings.Contains(good.heard[2], "done without you") {
		t.Error("told twice")
	}
}

// An answer that admits to being a guess is work to be done, not an answer.
func TestGuessIsNotAnAnswer(t *testing.T) {
	good := &fakeMind{says: []string{"ANSWER: The Humsafar. I haven't checked whether it runs.", "DONE: The Prashanti."}}
	r, err := NewPair(fakeHands{}, good, fakeWorld{}, io.Discard).Run(context.Background(), "which train", nil)
	if err != nil || r != "The Prashanti." {
		t.Error(r, err)
	}
	for s, want := range map[string]bool{"I haven\u2019t checked seats.": true, "Seats were not verified.": true, "It has not been confirmed yet": true, "Three trains are listed.": false, "The box is not ticked.": false, "Seat availability aren't shown, so I can check its details.": true, "Nothing has been submitted.": false} {
		if unchecked.MatchString(s) != want {
			t.Errorf("%q", s)
		}
	}
}
