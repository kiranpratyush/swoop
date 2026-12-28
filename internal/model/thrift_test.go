package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"swoop/internal/sim"
)

func TestForgetsOldPictures(t *testing.T) {
	a := &Agent{}
	count := func() int {
		b, _ := json.Marshal(a.msgs)
		return strings.Count(string(b), `"type":"image"`)
	}
	for i := range maxPictures + 1 {
		if i == maxPictures {
			if a.forget(); count() != maxPictures {
				t.Errorf("%d pictures, though there was room", count())
			}
		}
		a.msgs = append(a.msgs, anthropic.NewUserMessage(anthropic.ContentBlockParamUnion{OfToolResult: &anthropic.ToolResultBlockParam{
			ToolUseID: fmt.Sprint(i), Content: []anthropic.ToolResultBlockParamContentUnion{textPart("Carried out."), imagePart([]byte{byte(i)})}}}))
	}
	a.forget()
	b, _ := json.Marshal(a.msgs[len(a.msgs)-1])
	if count() != keepPictures || !strings.Contains(string(b), `"type":"image"`) {
		t.Errorf("%d pictures left, the latest message is %s", count(), b)
	}
	if b, _ := json.Marshal(a.msgs); strings.Count(string(b), "Carried out.") != maxPictures+1 {
		t.Error("forgot what was done")
	}
}

func TestTrouble(t *testing.T) {
	v := trouble{}
	click, wait := &runner{did: []string{"type", "left_click"}}, &runner{did: []string{"wait"}}
	failed := &runner{did: []string{"key", "browser"}, broke: "browser"}
	for i, c := range []struct {
		r       *runner
		changed bool
		want    string
	}{
		{click, false, ""}, {click, true, ""}, {wait, false, ""}, {failed, true, ""},
		{click, false, "left_click has come to nothing 2 times"}, {wait, false, "Do not wait again"}, {failed, true, "browser has come to nothing 2"},
	} {
		if got := v.word(c.r, c.changed); (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("%d: %q, want %q", i, got, c.want)
		}
	}
}

// A look that was asked for together with the actions before it shows nothing new.
func TestSameBreath(t *testing.T) {
	c, err := NewCLI(Config{MaxTurns: 9, Log: io.Discard}, sim.New())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	c.ctx, c.stop, c.batches, c.vain = ctx, stop, map[string]*batch{}, trouble{}
	do := func(id string, actions ...string) string {
		var raw []json.RawMessage
		for _, a := range actions {
			raw = append(raw, json.RawMessage(a))
		}
		got, err := c.act(ctx, id, raw)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(got)
	}
	do("1", `{"action":"open","name":"mail"}`)
	c.batch("2") // as the output stream does
	if got := do("2"); !strings.Contains(got, "shows it already") || c.turn != 1 {
		t.Errorf("looked again: %s, turn %d", got, c.turn)
	}
	select {
	case <-c.batch("2").done:
	case <-time.After(5 * time.Second):
		t.Fatal("the actions after it would wait for ever")
	}
	time.Sleep(sameBreath)
	if got := do("3"); !strings.Contains(got, "Page: mail") && !strings.Contains(got, "same as before") || c.turn != 2 {
		t.Errorf("did not look: %s, turn %d", got, c.turn)
	}
}

// An overlong conversation goes on until a fresh one is ready, which then knows what was said.
func TestTakesOver(t *testing.T) {
	fake(t, "agy")
	c, err := NewCLI(Config{Model: "gemini-4-neon-low", MaxTurns: 5, Context: 1000, Log: io.Discard}, sim.New())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	first, err := c.Run(t.Context(), "set the alarm", nil)
	if err != nil || c.spare == nil {
		t.Fatalf("%q %v, spare %v", first, err, c.spare)
	}
	old := c.proc
	for end := time.Now().Add(5 * time.Second); !c.spare.warm() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	got, err := c.Run(t.Context(), "and again", nil)
	if err != nil || c.proc == old || !strings.HasPrefix(got, "1 ") { // its first message
		t.Errorf("%q %v, the same process: %t", got, err, c.proc == old)
	}
}

// The history says for every model where the time went, and what was done in vain.
func TestWaited(t *testing.T) {
	Waited()
	note(Step{Model: 1, Acting: 0.5, Did: []string{"left_click"}, Same: true})
	note(Step{Model: 2, Acting: 1, Waiting: 0.7, Did: []string{"left_click", "wait"}})
	note(Step{Model: 3, Did: []string{"browser"}, Failed: "browser"})
	note(Step{Model: 1, Did: []string{"key"}, Asked: 0.31})
	w, steps := Waited()
	if want := (Waits{Model: 7, Worst: 3, Acting: 1.5, Waiting: 0.7, Asked: 0.3, Turns: 4, Failed: 1, Same: 1, Retried: 1}); w != want || len(steps) != 4 {
		t.Errorf("%+v, %d steps", w, len(steps))
	}
	if w, steps := Waited(); w.Turns != 0 || len(steps) != 0 {
		t.Errorf("counted twice: %+v", w)
	}
}
