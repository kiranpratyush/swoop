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
	cheap := &fakeMind{says: []string{"SIMPLE", "HINT: this is Spotify", "PLAN: do it well", "ANSWER: which one?"}}
	good := &fakeMind{says: []string{"PLAN: look at Details", "DONE: finished"}}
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
	if run("which train is best") != "did it" || len(cheap.heard) != 4 || len(good.heard) != 2 {
		t.Error("whether a request is hard is for triage to say")
	}
}
