package gate

import (
	"context"
	"errors"
	"testing"
	"time"

	"swoop/internal/tool"
)

func TestGate(t *testing.T) {
	defer func(d time.Duration) { Settle = d }(Settle)
	Settle = 40 * time.Millisecond
	r := tool.Request{Title: "Run a command", Text: "make"}
	if err := new(Gate).Ask(context.Background(), r); err != ErrNobody {
		t.Error("nobody to ask:", err)
	}
	asked := make(chan *tool.Request, 9)
	var notes []Entry
	g := &Gate{Show: func(r *tool.Request) bool { asked <- r; return true }, Note: func(e Entry) { notes = append(notes, e) }}
	if g.Answer(true) {
		t.Error("a yes with no question")
	}
	ask := func(ctx context.Context) chan error {
		c := make(chan error, 1)
		go func() { c <- g.Ask(ctx, r) }()
		if x := <-asked; x == nil || *x != r {
			t.Fatal("asked", x)
		}
		return c
	}

	c := ask(context.Background())
	if g.Answer(true) {
		t.Error("a yes that came too soon counted")
	}
	if g.Frozen() == nil {
		t.Error("the hands are free")
	}
	time.Sleep(2 * Settle)
	if !g.Answer(true) || <-c != nil {
		t.Error("not approved")
	}
	if <-asked != nil || g.Frozen() != nil {
		t.Error("the question stays")
	}

	c = ask(context.Background()) // once is once
	if !g.Answer(false) || !errors.Is(<-c, ErrNo) {
		t.Error("a no must count at once")
	}
	<-asked
	ctx, stop := context.WithCancel(context.Background())
	c = ask(ctx)
	if stop(); <-c == nil {
		t.Error("stopping approved it")
	}
	if len(notes) != 3 || notes[0].Decision != "yes" || notes[1].Decision != "no" || notes[2].Decision != "stopped" {
		t.Errorf("%+v", notes)
	}
	if g.Ask(context.Background(), tool.Request{Text: "a\u202eb"}) == nil {
		t.Error("asked about something the user cannot see")
	}
}

func TestNobodyThere(t *testing.T) {
	g := &Gate{Show: func(*tool.Request) bool { return false }}
	if err := g.Ask(context.Background(), tool.Request{Text: "make"}); err != ErrNobody || g.Open() {
		t.Error(err, g.Open())
	}
}
