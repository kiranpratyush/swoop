package tool

import (
	"context"
	"encoding/json"
)

// Traits say how a tool bears on what is around it, so that whoever runs tools need not
// know any by name. The zero value is a tool that needs nothing, such as one that looks
// something up.
type Traits struct {
	Changes  bool // the screen may change, and the next action could depend on that
	Hands    bool // needs the pointer or the focus, which the user may be using
	Writes   bool // goes to whatever window has the focus
	Quiet    bool // what it did shows in words, or not at all: no picture is needed for it
	Harmless bool // only looks, so it runs in a dry run too
	Exact    bool // its input is taken as it was written: {{kept}} and {{job 1}} are not filled in

	// Ask, if set, says what the user has to approve before this call; nil if nothing.
	Ask func(input json.RawMessage) (*Request, error)

	// Page, if set, reports that this call opens a page in the browser window used last.
	Page func(input json.RawMessage) bool
	// Again, if set, says what repeating this call later takes. Without it, a request in
	// which the tool was used is not repeated without a model.
	Again func(input json.RawMessage) (json.RawMessage, Repeat)
}

// Repeat is whether an action would do the same thing if it were done again.
type Repeat int

const (
	Never Repeat = iota
	Always
	Needless // it left nothing behind, so it can be left out
)

// AsIs is Again for tools that go by name rather than by place, and are cheap to take back.
func AsIs(in json.RawMessage) (json.RawMessage, Repeat) { return in, Always }

// Skip is Again for tools that only look or wait.
func Skip(in json.RawMessage) (json.RawMessage, Repeat) { return in, Needless }

type marked struct {
	Tool
	traits Traits
}

// With gives a tool its traits.
func With(t Tool, traits Traits) Tool { return marked{t, traits} }

// TraitsOf returns the traits given to a tool, also through what is wrapped around it.
func TraitsOf(t Tool) Traits {
	for {
		if m, ok := t.(marked); ok {
			return m.traits
		}
		w, ok := t.(wrapped)
		if !ok {
			return Traits{}
		}
		t = w.Tool
	}
}

type wrapped struct {
	Tool
	after func()
}

func (w wrapped) Do(ctx context.Context, in json.RawMessage) (Result, error) {
	defer w.after()
	return w.Tool.Do(ctx, in)
}

// Then calls after each time a tool was used.
func Then(t Tool, after func()) Tool { return wrapped{t, after} }
